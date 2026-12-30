package search_test

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/nats-io/nats-server/v2/server"

	emojiv1 "github.com/mrjvadi/platform-contracts/emoji/v1"
	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"
	tgagentv1 "github.com/mrjvadi/platform-contracts/tgagent/v1"
	"github.com/mrjvadi/platform-sdk-go/natsx"

	"github.com/mrjvadi/emojisearch/internal/search"
)

type agent struct {
	calls []string
	raw   string
	err   error
}

func (a *agent) Call(_ context.Context, tool string, args any) (json.RawMessage, error) {
	b, _ := json.Marshal(args)
	a.calls = append(a.calls, tool+" "+string(b))
	return json.RawMessage(a.raw), a.err
}

var quiet = slog.New(slog.NewTextHandler(io.Discard, nil))

func ask(t *testing.T, s *search.Service, bot, kind, query string) (emojiv1.SearchReply, error) {
	t.Helper()
	body, _ := json.Marshal(emojiv1.SearchRequest{Instance: bot, Kind: kind, Query: query})
	out, err := s.Handle(context.Background(), body)
	if err != nil {
		t.Fatal(err)
	}
	reply := out.(errorsv1.Reply[emojiv1.SearchReply])
	if reply.Error != nil {
		return emojiv1.SearchReply{}, reply.Error
	}
	return *reply.Result, nil
}

func TestASearchIsCachedForADayAndCleaned(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	a := &agent{raw: `{"sets":[{"name":"Cats","title":"` + strings.Repeat("x", 90) + `","count":3,"cover":"7"},{"name":"../x","title":"bad"}],"ids":["5","nope"],"untrusted":true}`}
	s := search.New(a, search.DefaultLimits(), func() time.Time { return now }, quiet)
	reply, err := ask(t, s, "bot1", emojiv1.KindSets, " Cat ")
	if err != nil {
		t.Fatal(err)
	}
	if len(reply.Sets) != 1 || len(reply.Sets[0].Title) != 64 || len(reply.IDs) != 1 {
		t.Fatalf("not cleaned: %+v", reply)
	}
	if _, err := ask(t, s, "bot2", emojiv1.KindSets, "cat"); err != nil || len(a.calls) != 1 {
		t.Fatalf("the same words must come from the cache: %v %v", a.calls, err)
	}
	now = now.Add(25 * time.Hour)
	if _, err := ask(t, s, "bot1", emojiv1.KindSets, "cat"); err != nil || len(a.calls) != 2 {
		t.Fatalf("a day later it is asked again: %v %v", a.calls, err)
	}
	if a.calls[0] != `search_emoji_sets {"query":"cat"}` {
		t.Errorf("asked %q", a.calls[0])
	}
}

func TestOneBotIsLimitedAndSoIsTheAccount(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	a := &agent{raw: `{}`}
	s := search.New(a, search.Limits{PerBot: 2, Total: 3, Window: time.Minute}, func() time.Time { return now }, quiet)
	for i, c := range []struct {
		bot, query string
		limited    bool
	}{{"a", "1", false}, {"a", "2", false}, {"a", "3", true}, {"b", "4", false}, {"c", "5", true}, {"a", "1", false}} {
		_, err := ask(t, s, c.bot, emojiv1.KindSets, c.query)
		if got := errorsv1.Reason(err) == emojiv1.ReasonLimited; got != c.limited {
			t.Errorf("call %d: limited=%v, want %v (%v)", i, got, c.limited, err)
		}
	}
	now = now.Add(time.Minute)
	if _, err := ask(t, s, "a", emojiv1.KindSets, "6"); err != nil {
		t.Errorf("a new window: %v", err)
	}
}

func TestAnUnlistedAccountMeansSearchIsOff(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	a := &agent{err: errorsv1.New(errorsv1.CodePermissionDenied, "no").WithReason(tgagentv1.ReasonCallerNotAllowed)}
	s := search.New(a, search.Limits{PerBot: 2, Total: 2, Window: time.Hour}, func() time.Time { return now }, quiet)
	// More than the limits allow: it stays "off", never "too many".
	for range 5 {
		if _, err := ask(t, s, "bot", emojiv1.KindFeatured, ""); errorsv1.Reason(err) != emojiv1.ReasonOff {
			t.Fatalf("want off, got %v", err)
		}
	}
	if len(a.calls) != 1 {
		t.Errorf("off is remembered for a short while: %v", a.calls)
	}
	// The owner allows it: the next half minute asks again.
	now = now.Add(31 * time.Second)
	a.err, a.raw = nil, `{}`
	for _, q := range []string{"a", "b"} {
		if _, err := ask(t, s, "bot", emojiv1.KindSets, q); err != nil {
			t.Fatalf("the refused searches counted: %v", err)
		}
	}
	a.err = errorsv1.New(errorsv1.CodeInternal, "secret detail of the account")
	now = now.Add(time.Hour)
	_, err := ask(t, s, "bot", emojiv1.KindEmoji, "x")
	if err == nil || strings.Contains(err.Error(), "secret") {
		t.Errorf("a failure must say nothing of the account: %v", err)
	}
}

// Over a real bus: the daemon gets the emoji caller and no account.
func TestTheBusCallsTgagentAsTheEmojiCaller(t *testing.T) {
	srv, err := server.NewServer(&server.Options{Host: "127.0.0.1", Port: -1})
	if err != nil {
		t.Fatal(err)
	}
	go srv.Start()
	defer srv.Shutdown()
	if !srv.ReadyForConnections(5 * time.Second) {
		t.Fatal("no bus")
	}
	conn, err := natsx.Connect(srv.ClientURL(), "test", quiet)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	got := make(chan tgagentv1.CallRequest, 1)
	err = conn.QueueRespond(tgagentv1.SubjCall, "q", func(_ context.Context, body []byte) (any, error) {
		var req tgagentv1.CallRequest
		if err := json.Unmarshal(body, &req); err != nil {
			return nil, err
		}
		got <- req
		return errorsv1.Ok(tgagentv1.CallReply{Result: json.RawMessage(`{"ids":["9"]}`)}), nil
	})
	if err != nil {
		t.Fatal(err)
	}
	s := search.New(search.Bus{Conn: conn, Key: "k"}, search.DefaultLimits(), time.Now, quiet)
	reply, serr := ask(t, s, "bot", emojiv1.KindEmoji, "x")
	if serr != nil || len(reply.IDs) != 1 {
		t.Fatalf("%+v %v", reply, serr)
	}
	req := <-got
	if req.Validate() != nil || req.Caller.ServiceID != tgagentv1.CallerEmojiSearch || req.Account != "" || req.Tool != "search_custom_emoji" {
		t.Errorf("sent %+v", req)
	}
}
