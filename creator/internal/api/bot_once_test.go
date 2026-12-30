package api_test

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"testing"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"

	"github.com/mrjvadi/creator/internal/api"
	"github.com/mrjvadi/creator/internal/instance"
)

func buy(r *rig, user, plan, key, username string) (creatorv1.Purchase, error) {
	return r.api.Purchase(context.Background(), creatorv1.PurchaseRequest{
		Caller: r.hub, User: user, Plan: plan, Key: key, Username: username, Title: "t",
		Settings: json.RawMessage(`{"bot_token":"1:a"}`),
	})
}

func wantBotActive(t *testing.T, err error) {
	t.Helper()
	if err == nil {
		t.Fatal("the same bot was sold twice")
	}
	if c, reason := code(err); c != api.CodeFailedPrecondition || reason != creatorv1.ReasonBotAlreadyActive {
		t.Fatalf("want failed_precondition/bot_already_active, got %v", err)
	}
}

func TestTheSameBotCannotBeBoughtTwice(t *testing.T) {
	r := setup(t)
	ctx := context.Background()
	if _, err := buy(r, "user:7", "plan_pro", "k1", "@MyFilesBot"); err != nil {
		t.Fatal(err)
	}
	// In flight: another buyer, spelling it differently, is refused before the wallet is touched.
	holds := r.wallet.holds
	_, err := buy(r, "user:8", "plan_pro", "k2", "myfilesbot")
	wantBotActive(t, err)
	if r.wallet.holds != holds {
		t.Fatal("money was held for a refused purchase")
	}
	// The same buyer on another plan too.
	_, err = buy(r, "user:7", "plan_free", "k3", "MYFILESBOT")
	wantBotActive(t, err)

	// Live: still refused once the instance exists.
	r.sweep(t)
	r.sweep(t)
	list, _ := r.api.Instances(ctx, creatorv1.ForUser{Caller: r.hub, User: "user:7"})
	if len(list.Items) != 1 {
		t.Fatalf("instances: %+v", list)
	}
	_, err = buy(r, "user:8", "plan_pro", "k4", "myfilesbot")
	wantBotActive(t, err)

	// A different bot is fine.
	if _, err := buy(r, "user:8", "plan_pro", "k5", "otherbot"); err != nil {
		t.Fatal(err)
	}

	// Renewing the live instance is not buying the bot again.
	if _, err := r.api.Renew(ctx, creatorv1.RenewRequest{Caller: r.hub, User: "user:7", Instance: list.Items[0].ID, Key: "ren"}); err != nil {
		t.Fatalf("renewal blocked by the one-bot rule: %v", err)
	}

	// Expiry removes the instance and frees the name.
	if _, err := r.store.Want(ctx, instance.ID(list.Items[0].ID), instance.DesiredRemoved, r.now); err != nil {
		t.Fatal(err)
	}
	if _, err := buy(r, "user:9", "plan_pro", "k6", "myfilesbot"); err != nil {
		t.Fatalf("a removed instance should free its bot: %v", err)
	}
}

func TestARefusedOrRefundedPurchaseDoesNotBlockARetry(t *testing.T) {
	r := setup(t)
	r.wallet.broke = true
	p, err := buy(r, "user:7", "plan_pro", "k1", "retrybot")
	if err != nil || p.State != "refused" {
		t.Fatalf("%+v %v", p, err)
	}
	r.wallet.broke = false
	if _, err := buy(r, "user:7", "plan_pro", "k2", "retrybot"); err != nil {
		t.Fatalf("retry after a refusal was blocked: %v", err)
	}
}

func TestOnlyOneOfManyConcurrentBuyersGetsTheBot(t *testing.T) {
	r := setup(t)
	var wg sync.WaitGroup
	var mu sync.Mutex
	ok, refused := 0, 0
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, err := buy(r, fmt.Sprintf("user:%d", 100+i), "plan_pro", fmt.Sprintf("k%d", i), "racebot")
			mu.Lock()
			defer mu.Unlock()
			if err == nil {
				ok++
			} else if _, reason := code(err); reason == creatorv1.ReasonBotAlreadyActive {
				refused++
			} else {
				t.Errorf("unexpected: %v", err)
			}
		}(i)
	}
	wg.Wait()
	if ok != 1 || refused != 11 {
		t.Fatalf("ok=%d refused=%d", ok, refused)
	}
}

func TestNoUsernameIsNotCheckedAndNotBlocked(t *testing.T) {
	r := setup(t)
	if _, err := buy(r, "user:7", "plan_pro", "k1", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := buy(r, "user:8", "plan_pro", "k2", " @ "); err != nil {
		// " @ " trims to "@"->"": two products with no bot identity must not collide.
		t.Fatal(err)
	}
}
