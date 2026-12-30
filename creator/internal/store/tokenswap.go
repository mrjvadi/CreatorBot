package store

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
)

// «تعویض ربات» (migration 0023): the owner runs their bot under another
// Telegram token. The rule is the saga's: the change is RECORDED here, with
// the new settings sealed, before the agent is told anything; the agent's
// own journal and rollback do the dangerous part; creator learns the end from
// the agent's report and only then copies the new settings onto the purchase
// and the new username onto the instance, in one transaction. Until then the
// stored settings are the old ones, which is exactly what the agent puts back
// when the new container does not come up. The token is never in an error, a
// log line or a view.

// DefaultTokenChangesPerDay is the most token changes one bot may have in 24
// hours when the caller does not set a limit.
const DefaultTokenChangesPerDay = 3

// TokenSwapID is the id the change a (user, instance, key) names has: derived,
// so a repeated request names the change the first one made.
func TokenSwapID(user, instance, key string) string {
	sum := sha256.Sum256([]byte("token-swap\x00" + user + "\x00" + instance + "\x00" + key))
	return "ts_" + hex.EncodeToString(sum[:10])
}

// SwapAgentKey is the key of the agent command for a change: the change's own
// id, so a log line on a server and a row here share one string, and a re-send
// is the same key.
func SwapAgentKey(id string) string { return "ts:" + id }

// InstanceToken answers the owner's view of one instance's token changes.
// user must own the instance ("not yours" and "does not exist" are one answer).
func (s *Store) InstanceToken(ctx context.Context, user, instanceID string, now time.Time, maxPerDay int) (creatorv1.InstanceToken, error) {
	return tokenView(ctx, s.pool, user, instanceID, now, maxPerDay)
}

func tokenView(ctx context.Context, q db, user, instanceID string, now time.Time, maxPerDay int) (creatorv1.InstanceToken, error) {
	out := creatorv1.InstanceToken{Instance: instanceID, ChangesLimit: maxPerDay}
	var owner string
	err := q.QueryRow(ctx, `
		select s.user_id, i.username
		  from instances i join subscriptions s on s.id = i.subscription_id
		 where i.id = $1`, instanceID).Scan(&owner, &out.Username)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && user != "" && owner != user) {
		return out, refuse(codeNotFound, creatorv1.ReasonNotOwner, "instance %q not found", instanceID)
	}
	if err != nil {
		return out, wrap("read instance", err)
	}
	if err := q.QueryRow(ctx, `
		select count(*) from token_swaps where instance_id = $1 and created_at > $2::timestamptz - interval '24 hours'`,
		instanceID, now).Scan(&out.ChangesUsed); err != nil {
		return out, wrap("count token changes", err)
	}
	read := func(where string) (*creatorv1.TokenSwap, error) {
		var t creatorv1.TokenSwap
		var state string
		var fin *time.Time
		err := q.QueryRow(ctx, `
			select id, state, phase, reason, from_username, to_username, created_at, finished_at
			  from token_swaps where instance_id = $1 and `+where+`
			 order by created_at desc, id desc limit 1`, instanceID).
			Scan(&t.ID, &state, &t.Phase, &t.Reason, &t.FromUsername, &t.ToUsername, &t.StartedAt, &fin)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		if err != nil {
			return nil, wrap("read token change", err)
		}
		t.State, t.FinishedAt = creatorv1.TokenSwapState(state), timeOrZero(fin)
		return &t, nil
	}
	if out.InFlight, err = read(`state = 'swapping'`); err != nil {
		return out, err
	}
	if out.Last, err = read(`state <> 'swapping'`); err != nil {
		return out, err
	}
	return out, nil
}

// StartTokenSwap records the owner's change of token and answers the view with
// it in flight. A repeat with the same key (same user and instance) changes
// nothing and answers the current view. Every refusal carries one of
// creator/v1's reasons.
//
// token is the new bot's token, username its @username as Telegram said it.
func (s *Store) StartTokenSwap(ctx context.Context, user, instanceID, username, token, key string, now time.Time, maxPerDay int) (creatorv1.InstanceToken, error) {
	id := TokenSwapID(user, instanceID, key)
	username = strings.TrimPrefix(strings.TrimSpace(username), "@")
	var out creatorv1.InstanceToken
	err := s.inTx(ctx, func(tx pgx.Tx) error {
		var (
			owner, desired, observed, current, artifact, version string
			server                                               *string
			images                                               []string
		)
		err := tx.QueryRow(ctx, `
			select s.user_id, i.desired::text, i.observed::text, i.username, i.server_id,
			       pv.artifact_ref, pv.version, coalesce(srv.images, '{}')
			  from instances i
			  join subscriptions s on s.id = i.subscription_id
			  join product_versions pv on pv.id = i.version_id
			  left join servers srv on srv.id = i.server_id
			 where i.id = $1 for update of i`, instanceID).
			Scan(&owner, &desired, &observed, &current, &server, &artifact, &version, &images)
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && owner != user) {
			return refuse(codeNotFound, creatorv1.ReasonNotOwner, "instance %q not found", instanceID)
		}
		if err != nil {
			return wrap("read instance", err)
		}

		// The same key again is the same change.
		var seen bool
		if err := tx.QueryRow(ctx, `select exists (select 1 from token_swaps where id = $1)`, id).Scan(&seen); err != nil {
			return wrap("read token change", err)
		}
		if seen {
			out, err = tokenView(ctx, tx, user, instanceID, now, maxPerDay)
			return err
		}

		if desired != "running" || observed != "running" {
			return refuse(codeFailedPrecondition, creatorv1.ReasonInstanceNotRunning, "instance %q is not running", instanceID)
		}
		if server == nil || *server == "" {
			return refuse(codeFailedPrecondition, creatorv1.ReasonSwapUnavailable, "instance %q has no server", instanceID)
		}
		var open bool
		if err := tx.QueryRow(ctx, `select exists (select 1 from token_swaps where instance_id = $1 and state = 'swapping')`, instanceID).Scan(&open); err != nil {
			return wrap("check open token change", err)
		}
		if open {
			return refuse(codeFailedPrecondition, creatorv1.ReasonSwapInProgress, "a token change of %q is already running", instanceID)
		}
		var busy bool
		if err := tx.QueryRow(ctx, `
			select exists (select 1 from rollout_items ri join rollouts r on r.id = ri.rollout_id
			                where ri.instance_id = $1
			                  and (ri.state = 'upgrading'
			                       or (ri.state = 'pending' and r.kind <> 'fleet' and r.state in ('running', 'paused'))))`,
			instanceID).Scan(&busy); err != nil {
			return wrap("check release change", err)
		}
		if busy {
			return refuse(codeFailedPrecondition, creatorv1.ReasonChangeInProgress, "a release change of %q is running", instanceID)
		}
		var used int
		if err := tx.QueryRow(ctx, `select count(*) from token_swaps where instance_id = $1 and created_at > $2::timestamptz - interval '24 hours'`,
			instanceID, now).Scan(&used); err != nil {
			return wrap("count token changes", err)
		}
		if maxPerDay > 0 && used >= maxPerDay {
			return refuse(codeFailedPrecondition, creatorv1.ReasonSwapLimit, "the bot already changed token %d times in the last 24 hours", used)
		}
		held := false
		for _, img := range images {
			if img == artifact {
				held = true
			}
		}
		if !held {
			return refuse(codeFailedPrecondition, creatorv1.ReasonNotPreparedOnServer, "the server does not hold the bot's image right now")
		}

		// The one-bot rule (migration 0013), under the same advisory lock the
		// purchase path takes, so a buyer and this change cannot both take
		// the name. The bot the instance already serves is not "taken".
		if _, err := tx.Exec(ctx, `select pg_advisory_xact_lock(hashtext('creator-bot:' || lower($1)))`, username); err != nil {
			return wrap("lock bot name", err)
		}
		var taken bool
		if err := tx.QueryRow(ctx, `
			select exists (select 1 from instances where lower(username) = lower($1) and desired <> 'removed' and id <> $2)
			    or exists (select 1 from purchases where lower(username) = lower($1) and kind = 'new'
			                and state in ('requested', 'held', 'provisioning'))
			    or exists (select 1 from token_swaps where lower(to_username) = lower($1) and state = 'swapping')`,
			username, instanceID).Scan(&taken); err != nil {
			return wrap("check bot name", err)
		}
		if taken {
			return refuse(codeFailedPrecondition, creatorv1.ReasonBotAlreadyActive, "this bot already has a live instance or a purchase in flight")
		}

		// The new settings: the purchase's settings with the token replaced.
		var purchaseID string
		var sealed []byte
		err = tx.QueryRow(ctx, `
			select id, settings_enc from purchases
			 where instance_id = $1 and kind = 'new' order by created_at, id limit 1`, instanceID).Scan(&purchaseID, &sealed)
		if errors.Is(err, pgx.ErrNoRows) {
			return refuse(codeFailedPrecondition, creatorv1.ReasonSwapUnavailable, "the settings of %q cannot be found", instanceID)
		}
		if err != nil {
			return wrap("read purchase", err)
		}
		plain, err := s.open(purchaseID, sealed)
		if err != nil {
			// Never the cause: it can name key material.
			return refuse(codeFailedPrecondition, creatorv1.ReasonSwapUnavailable, "the settings of %q cannot be read", instanceID)
		}
		settings := map[string]json.RawMessage{}
		if len(plain) > 0 {
			if err := json.Unmarshal(plain, &settings); err != nil {
				return refuse(codeFailedPrecondition, creatorv1.ReasonSwapUnavailable, "the settings of %q cannot be read", instanceID)
			}
		}
		tok, _ := json.Marshal(token)
		settings[creatorv1.SettingBotToken] = tok
		merged, err := json.Marshal(settings) // keys sorted: the same input is the same bytes
		if err != nil {
			return fmt.Errorf("store: token change: %w", errors.New("could not encode settings"))
		}
		newSealed, err := s.seal(purchaseID, merged)
		if err != nil {
			return refuse(codeFailedPrecondition, creatorv1.ReasonSwapUnavailable, "the settings of %q cannot be stored", instanceID)
		}

		if _, err := tx.Exec(ctx, `
			insert into token_swaps (id, instance_id, purchase_id, user_id, from_username, to_username,
			                         server_id, artifact_ref, version, new_settings_enc, created_at, updated_at)
			values ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $11)`,
			id, instanceID, purchaseID, user, current, username, *server, artifact, version, newSealed, now); err != nil {
			return wrap("record token change", err)
		}
		out, err = tokenView(ctx, tx, user, instanceID, now, maxPerDay)
		return err
	})
	if errors.Is(err, ErrConflict) {
		// Two callers raced on one change: the other one's is the answer.
		return s.InstanceToken(ctx, user, instanceID, now, maxPerDay)
	}
	return out, err
}

// OpenSwap is a change the runner has to carry: what to send and what the
// agent has reported about its key.
type OpenSwap struct {
	ID, Instance, Server, ArtifactRef, Version string
	Desired                                    string
	Attempt                                    int
	StartedAt, LastSentAt                      time.Time
	Sent                                       bool // the command went out at least once

	// Settings are the new PRODUCT_SETTINGS, opened; the caller sends them to
	// the agent and keeps them nowhere else.
	Settings []byte

	// What the agent last reported for the instance's latest upgrade.
	ReportKey, ReportPhase, ReportOutcome, ReportReason string
}

// OpenSwaps lists the changes in flight, oldest first.
func (s *Store) OpenSwaps(ctx context.Context, limit int) ([]OpenSwap, error) {
	if limit <= 0 {
		limit = 200
	}
	rows, err := s.pool.Query(ctx, `
		select t.id, t.instance_id, t.server_id, t.artifact_ref, t.version, i.desired::text, t.attempt,
		       t.created_at, coalesce(t.last_sent_at, t.created_at), t.last_sent_at is not null, t.purchase_id, t.new_settings_enc,
		       coalesce(i.upgrade_key, ''), coalesce(i.upgrade_phase, ''), coalesce(i.upgrade_outcome, ''), coalesce(i.upgrade_reason, '')
		  from token_swaps t join instances i on i.id = t.instance_id
		 where t.state = 'swapping' order by t.created_at, t.id limit $1`, limit)
	if err != nil {
		return nil, wrap("list token changes", err)
	}
	defer rows.Close()
	var out []OpenSwap
	for rows.Next() {
		var o OpenSwap
		var purchase string
		var sealed []byte
		if err := rows.Scan(&o.ID, &o.Instance, &o.Server, &o.ArtifactRef, &o.Version, &o.Desired, &o.Attempt,
			&o.StartedAt, &o.LastSentAt, &o.Sent, &purchase, &sealed,
			&o.ReportKey, &o.ReportPhase, &o.ReportOutcome, &o.ReportReason); err != nil {
			return nil, wrap("list token changes", err)
		}
		plain, err := s.open(purchase, sealed)
		if err != nil {
			// A row that cannot be opened is never sent; the runner ends it.
			o.Settings = nil
		} else {
			o.Settings = plain
		}
		out = append(out, o)
	}
	return out, wrap("list token changes", rows.Err())
}

// SwapSent records that the command of a change is being sent again.
func (s *Store) SwapSent(ctx context.Context, id string, now time.Time) error {
	_, err := s.pool.Exec(ctx, `
		update token_swaps set attempt = attempt + 1, last_sent_at = $2, updated_at = $2
		 where id = $1 and state = 'swapping'`, id, now)
	return wrap("record token command", err)
}

// SetSwapPhase copies the agent's live phase onto the change, for the owner.
func (s *Store) SetSwapPhase(ctx context.Context, id, phase string) error {
	_, err := s.pool.Exec(ctx, `
		update token_swaps set phase = $2 where id = $1 and state = 'swapping' and phase is distinct from $2`, id, phase)
	return wrap("set token phase", err)
}

// SwapResult is how a change ended.
type SwapResult struct {
	State  creatorv1.TokenSwapState
	Reason string
}

// FinishSwap ends a change. For TokenDone the new settings become the
// purchase's and the new username the instance's, in the same transaction;
// for every ending the sealed token is erased. It reports whether this call
// ended it (false: it had already ended).
func (s *Store) FinishSwap(ctx context.Context, id string, res SwapResult, now time.Time) (bool, error) {
	if res.State == creatorv1.TokenSwapping || res.State == "" {
		return false, fmt.Errorf("store: finish token change: %q is not an ending", res.State)
	}
	ended := false
	err := s.inTx(ctx, func(tx pgx.Tx) error {
		var instanceID, purchaseID, to string
		var sealed []byte
		err := tx.QueryRow(ctx, `
			select instance_id, purchase_id, to_username, new_settings_enc
			  from token_swaps where id = $1 and state = 'swapping' for update`, id).Scan(&instanceID, &purchaseID, &to, &sealed)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return wrap("lock token change", err)
		}
		if res.State == creatorv1.TokenDone {
			if _, err := tx.Exec(ctx, `select pg_advisory_xact_lock(hashtext('creator-bot:' || lower($1)))`, to); err != nil {
				return wrap("lock bot name", err)
			}
			// Same AAD (the purchase id): the bytes move as they are.
			if _, err := tx.Exec(ctx, `update purchases set settings_enc = $2 where id = $1`, purchaseID, sealed); err != nil {
				return wrap("store new settings", err)
			}
			if _, err := tx.Exec(ctx, `update instances set username = $2 where id = $1`, instanceID, to); err != nil {
				return wrap("store new bot name", err)
			}
		}
		if _, err := tx.Exec(ctx, `
			update token_swaps
			   set state = $2, reason = $3, phase = '', new_settings_enc = null, finished_at = $4, updated_at = $4
			 where id = $1`, id, string(res.State), res.Reason, now); err != nil {
			return wrap("end token change", err)
		}
		ended = true
		return nil
	})
	return ended, err
}

// PurchaseForInstanceSettings opens the settings a re-provision of the
// instance would be given (the purchase's). For tests and for operators'
// tooling; no handler returns it.
func (s *Store) PurchaseForInstanceSettings(ctx context.Context, instanceID string) ([]byte, error) {
	var id string
	var sealed []byte
	if err := s.pool.QueryRow(ctx, `select id, settings_enc from purchases where instance_id = $1 and kind = 'new' order by created_at, id limit 1`, instanceID).Scan(&id, &sealed); err != nil {
		return nil, wrap("read purchase", err)
	}
	return s.open(id, sealed)
}
