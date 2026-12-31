package api

import (
	"context"
	"encoding/hex"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/mrjvadi/creator/internal/instance"
	"github.com/mrjvadi/creator/internal/store"
	"github.com/mrjvadi/creator/internal/subscription"
	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
	moneyv1 "github.com/mrjvadi/platform-contracts/money/v1"
)

var (
	creditKey   = regexp.MustCompile(`^[a-zA-Z0-9_-]{16,80}$`)
	creditMoney = moneyv1.NewRegistry()
)

func telegramUserID(user string) bool {
	raw, ok := strings.CutPrefix(user, "user:")
	id, err := strconv.ParseInt(raw, 10, 64)
	return ok && err == nil && id > 0 && id < 1<<52 && strconv.FormatInt(id, 10) == raw
}

func validOperatorReason(reason string) bool {
	return reason != "" && utf8.RuneCountInString(reason) <= 500 && !strings.ContainsRune(reason, 0)
}

func (a *API) AdminUsers(ctx context.Context, req creatorv1.Page) (creatorv1.AdminUserList, error) {
	if err := a.operator(ctx, req.Caller); err != nil {
		return creatorv1.AdminUserList{}, err
	}
	if utf8.RuneCountInString(req.Query) > 100 || strings.ContainsRune(req.Query, 0) {
		return creatorv1.AdminUserList{}, fault(CodeInvalidArgument, "invalid user search")
	}
	if req.Limit <= 0 {
		req.Limit = 50
	}
	out, err := a.store.AdminUsers(ctx, req.Query, min(req.Limit, 100), min(max(req.Offset, 0), 1_000_000))
	if err != nil {
		return out, a.storeErr("list users", err)
	}
	return out, nil
}

func (a *API) AdminUser(ctx context.Context, req creatorv1.AdminUserRequest) (creatorv1.AdminUserDetail, error) {
	if err := a.nilopsOr(ctx, req.Caller, a.operator); err != nil {
		return creatorv1.AdminUserDetail{}, err
	}
	if !telegramUserID(req.User) {
		return creatorv1.AdminUserDetail{}, fault(CodeInvalidArgument, "invalid Telegram user")
	}
	u, err := a.store.AdminUser(ctx, req.User)
	if err != nil {
		return creatorv1.AdminUserDetail{}, a.storeErr("read user", err)
	}
	bots, err := a.store.InstancesFor(ctx, subscription.UserID(req.User))
	if err != nil {
		return creatorv1.AdminUserDetail{}, a.storeErr("read user instances", err)
	}
	out := a.instanceList(bots, len(bots))
	for i := range out.Items {
		out.Items[i].AdminURL = ""
	}
	return creatorv1.AdminUserDetail{AdminUserSummary: u, Instances: out}, nil
}

func (a *API) AdminUserCredit(ctx context.Context, req creatorv1.AdminUserCreditRequest) (creatorv1.AdminUserCreditReply, error) {
	var out creatorv1.AdminUserCreditReply
	if err := a.operator(ctx, req.Caller); err != nil {
		return out, err
	}
	reason := strings.TrimSpace(req.Reason)
	if !telegramUserID(req.User) || !telegramUserID(req.Operator) || !creditKey.MatchString(req.Key) || !validOperatorReason(reason) {
		return out, fault(CodeInvalidArgument, "valid user, operator, reason and request key are required")
	}
	amount, err := moneyv1.ParsePositive(creditMoney, moneyv1.AssetTON, strings.TrimSpace(req.AmountTON))
	if err != nil {
		return out, fault(CodeInvalidArgument, "enter a positive TON amount with at most nine decimals")
	}
	if !strings.HasPrefix(a.cfg.Treasury, "system:") {
		return out, fault(CodeFailedPrecondition, "manual credit requires a system treasury account")
	}
	if _, err := a.store.AdminUser(ctx, req.User); err != nil {
		return out, a.storeErr("credit user", err)
	}
	c, err := a.store.RecordOperatorCredit(ctx, store.OperatorCredit{
		Key: req.Key, Operator: req.Operator, User: req.User, Minor: amount.Minor(),
		Reason: reason, Source: a.cfg.Treasury,
	})
	if err != nil {
		return out, a.storeErr("record operator credit", err)
	}
	if c.Operator != req.Operator || c.User != req.User || c.Minor != amount.Minor() || c.Reason != reason {
		return out, fault(CodeConflict, "credit request key is already in use")
	}
	if c.CreditedAt != nil {
		out.CreditedAt = *c.CreditedAt
		return out, nil
	}
	if err := a.wallet.Transfer(ctx, "admin-credit:"+c.Key, c.Source, c.User, amount, "manual_credit"); err != nil {
		a.log.Error("manual credit did not complete", "key", c.Key, "err", err)
		if permanentRefusal(err) {
			return out, because(CodeFailedPrecondition, ReasonWalletRefused, "the wallet refused the credit")
		}
		return out, fault(CodeUnavailable, "credit outcome is pending; retry the same request")
	}
	out.CreditedAt, err = a.store.FinishOperatorCredit(ctx, c.Key)
	if err != nil {
		a.log.Error("could not finish manual credit audit", "key", c.Key, "err", err)
		return out, fault(CodeUnavailable, "credit outcome is pending; retry the same request")
	}
	return out, nil
}

func (a *API) AdminUserPanel(ctx context.Context, req creatorv1.AdminUserPanelRequest) (creatorv1.AdminUserPanelReply, error) {
	var out creatorv1.AdminUserPanelReply
	if err := a.operator(ctx, req.Caller); err != nil {
		return out, err
	}
	digest, err := hex.DecodeString(req.Session)
	grant := req.User != "" || req.Reason != ""
	req.Reason = strings.TrimSpace(req.Reason)
	if !telegramUserID(req.Operator) || err != nil || len(digest) != 32 || req.Instance == "" ||
		(grant && (!telegramUserID(req.User) || !validOperatorReason(req.Reason))) {
		return out, fault(CodeInvalidArgument, "invalid operator panel request")
	}
	o, err := a.store.Owned(ctx, instance.ID(req.Instance))
	if err != nil {
		return out, a.storeErr("read operator panel", err)
	}
	owner := string(o.Subscription.User)
	if !telegramUserID(owner) || (grant && (req.User != owner || req.Operator == owner)) {
		return out, fault(CodeNotFound, "bot panel not found")
	}
	view := a.instanceView(o)
	target, err := url.Parse(view.AdminURL)
	if err != nil || target.Host == "" || target.User != nil ||
		(target.Scheme != "http" && target.Scheme != "https") || view.Health != "healthy" {
		return out, fault(CodeNotFound, "bot panel is unavailable")
	}
	req.User = owner
	if grant {
		if err := a.store.GrantOperatorPanel(ctx, req); err != nil {
			return out, a.storeErr("audit operator panel", err)
		}
		return out, nil
	}
	ok, err := a.store.HasOperatorPanelGrant(ctx, req)
	if err != nil {
		return out, a.storeErr("check operator panel grant", err)
	}
	if !ok {
		return out, fault(CodeNotFound, "bot panel not found")
	}
	return creatorv1.AdminUserPanelReply{User: owner, AdminURL: view.AdminURL}, nil
}

func (a *API) AdminServerPlacement(ctx context.Context, req creatorv1.SetServerPlacement) (creatorv1.ServerPlacement, error) {
	out := creatorv1.ServerPlacement{}
	if err := a.operator(ctx, req.Caller); err != nil {
		return out, err
	}
	reason := strings.TrimSpace(req.Reason)
	if strings.TrimSpace(req.Server) == "" || !telegramUserID(req.Operator) || !validOperatorReason(reason) {
		return out, fault(CodeInvalidArgument, "valid server, operator and reason are required")
	}
	tagsOnly := req.Tags != nil || req.AcceptUntagged != nil
	if req.Paused == nil && req.Capacity == nil && req.Role == nil && !tagsOnly || req.Capacity != nil && (*req.Capacity < 0 || *req.Capacity > 2147483647) {
		return out, fault(CodeInvalidArgument, "valid server policy is required")
	}
	if req.Role != nil {
		switch *req.Role {
		case "general", "free", "paid", "backup":
		default:
			return out, fault(CodeInvalidArgument, "unknown server role")
		}
	}
	if req.Tags != nil {
		clean := cleanTags(*req.Tags)
		if len(*req.Tags) > 12 || len(clean) != len(*req.Tags) {
			return out, fault(CodeInvalidArgument, "invalid server tags")
		}
		req.Tags = &clean
	}
	if req.Paused != nil || req.Capacity != nil || req.Role != nil {
		if err := a.store.SetServerPolicy(ctx, req.Server, req.Operator, req.Paused, req.Capacity, req.Role, reason); err != nil {
			return out, a.storeErr("set server placement", err)
		}
	}
	if tagsOnly {
		if err := a.store.SetServerTags(ctx, req.Server, req.Operator, req.Tags, req.AcceptUntagged, reason); err != nil {
			return out, a.storeErr("set server tags", err)
		}
	}
	return creatorv1.ServerPlacement{Saved: true}, nil
}

var telegramUsername = regexp.MustCompile(`^[A-Za-z0-9_]{1,32}$`)

// cleanProfile keeps what Telegram would put on an update and drops the rest:
// a name is trimmed, stripped of control characters and capped, and a
// username that is not one is left empty rather than stored as typed. A bad
// name never fails the start itself.
func cleanProfile(p creatorv1.TelegramProfile) creatorv1.TelegramProfile {
	name := func(s string) string {
		s = strings.Map(func(r rune) rune {
			if r < 0x20 || r == 0x7f {
				return -1
			}
			return r
		}, s)
		s = strings.TrimSpace(s)
		if r := []rune(s); len(r) > 128 {
			s = strings.TrimSpace(string(r[:128]))
		}
		return s
	}
	p.FirstName, p.LastName = name(p.FirstName), name(p.LastName)
	p.Username = strings.TrimPrefix(strings.TrimSpace(p.Username), "@")
	if !telegramUsername.MatchString(p.Username) {
		p.Username = ""
	}
	return p
}

func (a *API) UserStart(ctx context.Context, req creatorv1.UserStartRequest) (creatorv1.UserStarted, error) {
	out := creatorv1.UserStarted{}
	if err := a.service(ctx, req.Caller); err != nil {
		return out, err
	}
	if req.Caller.ServiceID != "creatorbot" && req.Caller.ServiceID != "walletbot" {
		return out, fault(CodePermissionDenied, "only platform bots may register starts")
	}
	if !telegramUserID(req.User) {
		return out, fault(CodeInvalidArgument, "valid Telegram user is required")
	}
	if err := a.store.RecordBotStart(ctx, req.User, cleanProfile(req.TelegramProfile), a.now()); err != nil {
		return out, a.storeErr("record bot start", err)
	}
	out.Registered = true
	return out, nil
}
