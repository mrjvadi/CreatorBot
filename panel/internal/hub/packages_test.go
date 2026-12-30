package hub

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"

	"github.com/mrjvadi/panel/internal/session"
)

type packageConsole struct {
	*fakeConsole
	ops []string
}

func (c *packageConsole) PackageCatalog(context.Context) (creatorv1.PackageCatalog, error) {
	return creatorv1.PackageCatalog{}, nil
}
func (c *packageConsole) PackageBuy(_ context.Context, r creatorv1.PackageBuyRequest) (creatorv1.PackageOrder, error) {
	c.ops = append(c.ops, "buy:"+r.User+":"+r.Plan+":"+r.Key)
	return creatorv1.PackageOrder{}, nil
}
func (c *packageConsole) Packages(_ context.Context, u string) (creatorv1.PackageList, error) {
	c.ops = append(c.ops, "list:"+u)
	return creatorv1.PackageList{}, nil
}
func (c *packageConsole) PackageRenew(_ context.Context, r creatorv1.PackageRef) (creatorv1.PackageOrder, error) {
	c.ops = append(c.ops, "renew:"+r.User+":"+r.Package+":"+r.Key)
	return creatorv1.PackageOrder{}, nil
}
func (c *packageConsole) PackageRenewal(_ context.Context, r creatorv1.PackageRef, cancel bool) (creatorv1.Package, error) {
	c.ops = append(c.ops, "renewal:"+r.User+":"+r.Package+":"+map[bool]string{true: "cancel", false: "resume"}[cancel])
	return creatorv1.Package{}, nil
}
func (c *packageConsole) PackageBotCreate(_ context.Context, r creatorv1.PackageBotRequest) (creatorv1.Purchase, error) {
	c.ops = append(c.ops, "bot:"+r.User+":"+r.Package+":"+r.Product+":"+r.Username+":"+string(r.Settings))
	return creatorv1.Purchase{}, nil
}
func (c *packageConsole) PackageBotRemove(_ context.Context, r creatorv1.PackageBotRemoveRequest) (creatorv1.PackageBotRemoved, error) {
	c.ops = append(c.ops, "remove:"+r.User+":"+r.Instance+":"+r.Username)
	return creatorv1.PackageBotRemoved{}, nil
}
func (c *packageConsole) AdminPackagePlans(context.Context) (creatorv1.PackagePlanList, error) {
	return creatorv1.PackagePlanList{}, nil
}
func (c *packageConsole) AdminPackagePlanCreate(context.Context, creatorv1.AdminPackagePlanCreate) (creatorv1.CatalogChange, error) {
	return creatorv1.CatalogChange{}, nil
}
func (c *packageConsole) AdminUserPackages(_ context.Context, u string) (creatorv1.PackageList, error) {
	c.ops = append(c.ops, "admin:"+u)
	return creatorv1.PackageList{}, nil
}

// The routes must register (a pattern conflict panics the whole hub at start),
// take the person from the session, and keep the token out of the way.
func TestPackageRoutesUseTheSessionUser(t *testing.T) {
	_, priv, _ := ed25519.GenerateKey(rand.Reader)
	sessions, _ := session.New([]byte(strings.Repeat("s", 32)), true)
	pc := &packageConsole{fakeConsole: &fakeConsole{}}
	ft := &fakeTelegram{}
	var logs bytes.Buffer
	hs := &harness{t: t, now: time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC), up: upstream(t)}
	h, err := New(Config{PublicURL: public, BotToken: botToken, BotUsername: "hubbot", Key: priv,
		Console: pc, Telegram: ft, Admins: []int64{900}},
		sessions, &fakeDir{}, func() time.Time { return hs.now }, slog.New(slog.NewTextHandler(&logs, nil)))
	if err != nil {
		t.Fatal(err)
	}
	hs.h = h
	c := hs.login(100)

	expect(t, hs.do("GET", "/api/packages", nil, nil, ""), http.StatusUnauthorized)
	expect(t, hs.do("GET", "/api/packages", c, nil, ""), http.StatusOK)
	expect(t, hs.do("POST", "/api/packages", c, origin, `{"plan":"pp1","key":"k1","user":"user:900"}`), http.StatusOK)
	expect(t, hs.do("POST", "/api/packages", c, origin, `{"plan":"pp1"}`), http.StatusBadRequest)
	expect(t, hs.do("POST", "/api/packages/pk1/renew", c, origin, `{"key":"r1"}`), http.StatusOK)
	expect(t, hs.do("POST", "/api/packages/pk1/renewal/cancel", c, origin, `{}`), http.StatusOK)
	expect(t, hs.do("POST", "/api/packages/pk1/renewal/explode", c, origin, `{}`), http.StatusNotFound)
	expect(t, hs.do("POST", "/api/packages/pk1/bots", c, origin, `{"product":"uploader","key":"b1","bot_token":"nonsense"}`), http.StatusBadRequest)
	expect(t, hs.do("POST", "/api/packages/pk1/bots", c, origin, `{"product":"uploader","key":"b1","bot_token":"`+validToken+`"}`), http.StatusOK)
	expect(t, hs.do("POST", "/api/package-bots/inst-x/remove", c, origin, `{"username":"@mybot"}`), http.StatusOK)
	expect(t, hs.do("GET", "/api/admin/package-plans", c, nil, ""), http.StatusForbidden)
	admin := hs.login(900)
	expect(t, hs.do("GET", "/api/admin/package-plans", admin, nil, ""), http.StatusOK)
	expect(t, hs.do("GET", "/api/admin/users/100/packages", admin, nil, ""), http.StatusOK)

	got := strings.Join(pc.ops, ",")
	for _, want := range []string{"list:user:100", "buy:user:100:pp1:k1", "renew:user:100:pk1:r1", "renewal:user:100:pk1:cancel",
		"bot:user:100:pk1:uploader:myfilesbot:", "remove:user:100:inst-x:@mybot", "admin:user:100"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in %s", want, got)
		}
	}
	if strings.Contains(logs.String(), validToken) {
		t.Fatal("the bot token reached the logs")
	}
}
