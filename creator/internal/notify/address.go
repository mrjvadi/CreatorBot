package notify

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mrjvadi/creator/internal/lang"
	"github.com/mrjvadi/platform-sdk-go/botkit"
	"github.com/mrjvadi/platform-sdk-go/botkit/fa"
	"github.com/mrjvadi/platform-sdk-go/botkit/page"
)

// Address notices: when the address a bot's requests leave from changes, its
// owner is told the new one, to allow it on their panel. Only an address the
// bot's container really uses is announced, and each once: the row is claimed
// (told_address set) before the send.

// AddressCandidate is an owner who has not heard of their bot's address.
type AddressCandidate struct {
	Instance, User, Title, Username string
	Address, Told                   string
}

// AddressStore finds and claims them.
type AddressStore interface {
	Due(ctx context.Context, limit int) ([]AddressCandidate, error)
	// Claim records the address as told; false when another sweeper did.
	Claim(ctx context.Context, c AddressCandidate) (bool, error)
	// Release takes a claim back after a send that may work later.
	Release(ctx context.Context, c AddressCandidate) error
}

// AddressPG is the Postgres AddressStore.
type AddressPG struct{ Pool *pgxpool.Pool }

var _ AddressStore = AddressPG{}

// Due lists the restricted bots whose address is new to their owner.
func (s AddressPG) Due(ctx context.Context, limit int) ([]AddressCandidate, error) {
	rows, err := s.Pool.Query(ctx, `
		select x.instance_id, u.user_id, i.title, i.username,
		       coalesce(nullif(e.egress_ip, ''), e.address), x.told_address
		  from instance_edges x
		  join edge_servers e on e.id = x.edge_id
		  join instances i on i.id = x.instance_id
		  join subscriptions u on u.id = i.subscription_id
		 where i.egress <> '' and i.desired <> 'removed'
		   and x.told_address <> coalesce(nullif(e.egress_ip, ''), e.address)
		 order by x.instance_id limit $1`, limit)
	if err != nil {
		return nil, fmt.Errorf("notify: addresses due: %w", err)
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (AddressCandidate, error) {
		var c AddressCandidate
		err := row.Scan(&c.Instance, &c.User, &c.Title, &c.Username, &c.Address, &c.Told)
		return c, err
	})
}

// Claim records the address as told.
func (s AddressPG) Claim(ctx context.Context, c AddressCandidate) (bool, error) {
	tag, err := s.Pool.Exec(ctx, `update instance_edges set told_address = $3 where instance_id = $1 and told_address = $2`,
		c.Instance, c.Told, c.Address)
	if err != nil {
		return false, fmt.Errorf("notify: address claim: %w", err)
	}
	return tag.RowsAffected() == 1, nil
}

// Release takes a claim back.
func (s AddressPG) Release(ctx context.Context, c AddressCandidate) error {
	_, err := s.Pool.Exec(ctx, `update instance_edges set told_address = $3 where instance_id = $1 and told_address = $2`,
		c.Instance, c.Address, c.Told)
	return err
}

// AddressSweeper tells owners the new address.
type AddressSweeper struct {
	st    AddressStore
	send  Sender
	log   *slog.Logger
	pace  time.Duration
	batch int
}

// NewAddressSweeper builds a sweeper.
func NewAddressSweeper(st AddressStore, send Sender, log *slog.Logger) (*AddressSweeper, error) {
	if st == nil || send == nil {
		return nil, errors.New("notify: a store and a sender are required")
	}
	if log == nil {
		log = slog.Default()
	}
	return &AddressSweeper{st: st, send: send, log: log, pace: 50 * time.Millisecond, batch: 200}, nil
}

// Sweep runs one pass.
func (s *AddressSweeper) Sweep(ctx context.Context) (Result, error) {
	var res Result
	due, err := s.st.Due(ctx, s.batch)
	if err != nil {
		return res, err
	}
	for _, c := range due {
		chat, ok := chatID(c.User)
		if !ok {
			res.Skipped++
			continue
		}
		got, err := s.st.Claim(ctx, c)
		if err != nil {
			return res, err
		}
		if !got {
			continue
		}
		err = s.send.Send(ctx, chat, addressPage(c), nil)
		switch classify(err) {
		case outcomeOK:
			res.Sent++
		case outcomePermanent:
			res.GaveUp++
		default:
			if e := s.st.Release(ctx, c); e != nil {
				s.log.Error("address notice claim not released", "instance", c.Instance, "err", e)
			}
			s.log.Warn("address notice failed; will retry", "instance", c.Instance, "err", err)
			res.Retry++
		}
		sleepCtx(ctx, s.pace)
	}
	return res, ctx.Err()
}

func addressPage(c AddressCandidate) *page.Page {
	v := lang.V{"name": botkit.Esc(botName(c.Title, c.Username)), "address": botkit.Esc(c.Address)}
	p := page.New(fa.DotGrace, lang.T("notice.address")).TextHTML(lang.T("notice.address_text", v))
	p.Note(lang.T("notice.address_note"))
	return p
}
