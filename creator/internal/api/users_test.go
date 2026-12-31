package api_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/mrjvadi/creator/internal/api"
	"github.com/mrjvadi/creator/internal/auth"
	"github.com/mrjvadi/creator/internal/subscription"
	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
	moneyv1 "github.com/mrjvadi/platform-contracts/money/v1"
)

func TestAdminUsersReadCustomerRecordsAndAuthorizePanel(t *testing.T) {
	r := setup(t)
	ctx := context.Background()
	r.addInstance(t, "admin-users-test", "ver_1")
	pool := r.store.Pool()
	if _, err := pool.Exec(ctx, `update instances set admin_url = 'http://product:8081' where id = 'admin-users-test'`); err != nil {
		t.Fatal(err)
	}
	for _, user := range []string{"user:77", "user:901", "service:other"} {
		if _, err := r.store.RequestTopup(ctx, subscription.UserID(user), ton(1_000_000_000), "manual", "test"); err != nil {
			t.Fatal(err)
		}
	}
	list, err := r.api.AdminUsers(ctx, creatorv1.Page{Caller: r.hub, Limit: 1})
	if err != nil || list.Total != 2 || len(list.Items) != 1 {
		t.Fatalf("first page: %+v %v", list, err)
	}
	empty, err := r.api.AdminUsers(ctx, creatorv1.Page{Caller: r.hub, Offset: 9})
	if err != nil || empty.Total != 2 || len(empty.Items) != 0 {
		t.Fatalf("past last page: %+v %v", empty, err)
	}
	list, err = r.api.AdminUsers(ctx, creatorv1.Page{Caller: r.hub, Query: "901"})
	if err != nil || list.Total != 1 || len(list.Items) != 1 || list.Items[0].User != "user:901" {
		t.Fatalf("search: %+v %v", list, err)
	}
	detail, err := r.api.AdminUser(ctx, creatorv1.AdminUserRequest{Caller: r.hub, User: "user:77"})
	if err != nil || len(detail.Instances.Items) != 1 || detail.Instances.Items[0].AdminURL != "" {
		t.Fatalf("detail: %+v %v", detail, err)
	}
	_, err = r.api.AdminUser(ctx, creatorv1.AdminUserRequest{Caller: r.hub, User: "user:78"})
	if c, _ := code(err); c != api.CodeNotFound {
		t.Fatalf("unknown user: %v", err)
	}
	if _, err := r.api.AdminUsers(ctx, creatorv1.Page{Caller: r.ads}); err == nil {
		t.Fatal("non-operator service listed users")
	}

	check := creatorv1.AdminUserPanelRequest{Caller: r.hub, Operator: "user:23", Session: strings.Repeat("a", 64), Instance: "admin-users-test"}
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `delete from operator_panel_grants where instance_id = $1`, check.Instance)
	})
	grant := check
	grant.User, grant.Reason = "user:901", "Investigate a support request"
	if _, err := r.api.AdminUserPanel(ctx, check); err == nil {
		t.Fatal("plain lookup opened a panel")
	}
	if _, err := r.api.AdminUserPanel(ctx, grant); err == nil {
		t.Fatal("grant for mismatched owner")
	}
	grant.User = "user:77"
	if _, err := r.api.AdminUserPanel(ctx, grant); err != nil {
		t.Fatal(err)
	}
	var auditedReason string
	if err := pool.QueryRow(ctx, `select reason from operator_panel_grants where instance_id = $1 and operator_id = $2 and user_id = $3`,
		check.Instance, check.Operator, grant.User).Scan(&auditedReason); err != nil || auditedReason != grant.Reason {
		t.Fatalf("audit: %q, %v", auditedReason, err)
	}
	opened, err := r.api.AdminUserPanel(ctx, check)
	if err != nil || opened.User != grant.User || opened.AdminURL != "http://product:8081" {
		t.Fatalf("open: %+v %v", opened, err)
	}
	other := check
	other.Session = strings.Repeat("b", 64)
	if _, err := r.api.AdminUserPanel(ctx, other); err == nil {
		t.Fatal("another session used the grant")
	}
	_, err = pool.Exec(ctx, `update operator_panel_grants set expires_at = now() where instance_id = $1`, check.Instance)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.api.AdminUserPanel(ctx, check); err == nil {
		t.Fatal("expired grant opened a panel")
	}
}

type retryCreditWallet struct {
	t     *testing.T
	calls int
}

func (w *retryCreditWallet) Transfer(_ context.Context, key, from, to string, amount moneyv1.Positive, reason string) error {
	w.t.Helper()
	if key != "admin-credit:retry-credit-test" || from != "system:treasury" || to != "user:77" ||
		amount.Asset() != moneyv1.AssetTON || amount.Minor() != 1 || reason != "manual_credit" {
		w.t.Fatalf("unexpected wallet transfer: %s %s %s %s %s", key, from, to, amount, reason)
	}
	w.calls++
	if w.calls == 1 {
		return errors.New("wallet response lost")
	}
	return nil
}

func TestAdminUserCreditAuditsAndRetriesSameWalletKey(t *testing.T) {
	r := setup(t)
	ctx := context.Background()
	r.addInstance(t, "credit-test", "ver_1")
	wallet := &retryCreditWallet{t: t}
	az := auth.New("panel")
	svc, err := api.New(r.store, r.runner, wallet, az, func() time.Time { return start }, api.Config{Treasury: "system:treasury"}, quiet())
	if err != nil {
		t.Fatal(err)
	}
	req := creatorv1.AdminUserCreditRequest{
		AdminUserRequest: creatorv1.AdminUserRequest{Caller: r.hub, User: "user:77"},
		Operator:         "user:23", Key: "retry-credit-test", AmountTON: "0.000000001", Reason: "Support adjustment",
	}
	pool := r.store.Pool()
	t.Cleanup(func() { _, _ = pool.Exec(ctx, `delete from operator_user_credits where key = $1`, req.Key) })
	for _, invalid := range []string{"0", "-1", "0.0000000001", "1e2"} {
		bad := req
		bad.AmountTON = invalid
		if _, err := svc.AdminUserCredit(ctx, bad); err == nil || wallet.calls != 0 {
			t.Fatalf("invalid amount %s reached wallet: %v", invalid, err)
		}
	}
	if _, err := svc.AdminUserCredit(ctx, req); err == nil {
		t.Fatal("lost response was treated as successful")
	}
	var who, user, reason string
	var creditedAt *time.Time
	if err := pool.QueryRow(ctx, `select operator_id, user_id, reason, credited_at from operator_user_credits where key = $1`, req.Key).
		Scan(&who, &user, &reason, &creditedAt); err != nil || who != req.Operator || user != req.User || reason != req.Reason || creditedAt != nil {
		t.Fatalf("pending audit: %s %s %s %v %v", who, user, reason, creditedAt, err)
	}
	changed := req
	changed.Reason = "Different adjustment"
	if _, err := svc.AdminUserCredit(ctx, changed); err == nil || wallet.calls != 1 {
		t.Fatalf("changed payload reached wallet: %v", err)
	}
	ok, err := svc.AdminUserCredit(ctx, req)
	if err != nil || ok.CreditedAt.IsZero() {
		t.Fatalf("retry: %+v %v", ok, err)
	}
	replay, err := svc.AdminUserCredit(ctx, req)
	if err != nil || !replay.CreditedAt.Equal(ok.CreditedAt) || wallet.calls != 2 {
		t.Fatalf("completed replay: %+v %v, wallet calls: %d", replay, err, wallet.calls)
	}
}

func TestBotStartRegistersUserWithoutPurchase(t *testing.T) {
	r := setup(t)
	ctx := context.Background()
	caller := creatorv1.Caller{ServiceID: "creatorbot"}
	req := creatorv1.UserStartRequest{Caller: caller, User: "user:902",
		TelegramProfile: creatorv1.TelegramProfile{FirstName: "سارا", LastName: "محمدی", Username: "sara_m"}}
	if got, err := r.api.UserStart(ctx, req); err != nil || !got.Registered {
		t.Fatalf("first start: %+v %v", got, err)
	}
	first := r.now
	r.now = first.Add(time.Hour)
	// A later start carries the name as it is now; an empty field (here the
	// username, from a bot that saw none) must not erase what is stored.
	req.TelegramProfile = creatorv1.TelegramProfile{FirstName: "سارا", LastName: "رضایی"}
	if _, err := r.api.UserStart(ctx, req); err != nil {
		t.Fatal(err)
	}
	list, err := r.api.AdminUsers(ctx, creatorv1.Page{Caller: r.hub})
	if err != nil || list.Total != 1 || len(list.Items) != 1 || list.Items[0].User != req.User ||
		list.Items[0].FirstName != "سارا" || list.Items[0].LastName != "رضایی" || list.Items[0].Username != "sara_m" {
		t.Fatalf("users: %+v %v", list, err)
	}
	for _, q := range []string{"سارا", "رضایی", "سارا رضایی", "sara_m", "@sara_m", "902"} {
		found, err := r.api.AdminUsers(ctx, creatorv1.Page{Caller: r.hub, Query: q})
		if err != nil || found.Total != 1 || len(found.Items) != 1 || found.Items[0].User != req.User {
			t.Fatalf("search %q: %+v %v", q, found, err)
		}
	}
	detail, err := r.api.AdminUser(ctx, creatorv1.AdminUserRequest{Caller: r.hub, User: req.User})
	if err != nil || detail.FirstName != "سارا" || detail.LastName != "رضایی" || detail.Username != "sara_m" {
		t.Fatalf("detail: %+v %v", detail, err)
	}
	// A user recorded before names were kept stays listed by id alone.
	old := creatorv1.UserStartRequest{Caller: creatorv1.Caller{ServiceID: "walletbot"}, User: "user:903"}
	if _, err := r.api.UserStart(ctx, old); err != nil {
		t.Fatal(err)
	}
	detail, err = r.api.AdminUser(ctx, creatorv1.AdminUserRequest{Caller: r.hub, User: old.User})
	if err != nil || detail.FirstName != "" || detail.LastName != "" || detail.Username != "" {
		t.Fatalf("nameless detail: %+v %v", detail, err)
	}
	var firstSeen, lastSeen time.Time
	err = r.store.Pool().QueryRow(ctx, "select first_seen_at, last_seen_at from creatorbot_users where user_id = $1", req.User).Scan(&firstSeen, &lastSeen)
	if err != nil || !firstSeen.Equal(first) || !lastSeen.Equal(r.now) {
		t.Fatalf("timestamps: %v %v %v", firstSeen, lastSeen, err)
	}
	req.Caller = r.hub
	if _, err := r.api.UserStart(ctx, req); err == nil {
		t.Fatal("panel was allowed to register a start")
	}
}
