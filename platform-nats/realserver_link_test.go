package natsroles_test

import (
	"strings"
	"testing"
	"time"

	"github.com/nats-io/nats.go"

	linkv1 "github.com/mrjvadi/platform-contracts/link/v1"
	walletv1 "github.com/mrjvadi/platform-contracts/wallet/v1"
)

// These prove the link subjects on a real server: two product containers
// (one identity) can ask and answer, and nothing else about a product widened.

var linkSubject = linkv1.Subject(linkv1.Address("consumer"), linkv1.OpMemberCheck)

func TestOneProductCanAskAndAnotherAnswerOnTheLinkSubjects(t *testing.T) {
	b := startBus(t)
	answerer, ae := b.raw(t, "product")
	if _, err := answerer.QueueSubscribe(linkv1.SubjAll, linkv1.SubjQueue, func(m *nats.Msg) {
		_ = m.Respond([]byte("pong:" + m.Subject))
	}); err != nil {
		t.Fatal(err)
	}
	_ = answerer.Flush()

	asker, qe := b.raw(t, "product")
	msg, err := asker.Request(linkSubject, []byte("ping"), 2*time.Second)
	if err != nil {
		t.Fatalf("request: %v (asker %v, answerer %v)", err, qe.list, ae.list)
	}
	if string(msg.Data) != "pong:"+linkSubject {
		t.Fatalf("answer %q", msg.Data)
	}
	if !ae.none() || !qe.none() {
		t.Fatalf("unexpected permission errors: %v %v", ae.list, qe.list)
	}
}

func TestAProductCannotListenToTheLinkSubjectsOutsideTheQueue(t *testing.T) {
	b := startBus(t)
	nc, e := b.raw(t, "product")
	if _, err := nc.Subscribe(linkv1.SubjAll, func(*nats.Msg) {}); err != nil {
		t.Fatal(err)
	}
	_ = nc.Flush()
	if !e.violation(linkv1.SubjAll) {
		t.Fatalf("a plain subscribe to the link subjects was accepted: %v", e.list)
	}

	for _, c := range []struct{ subject, queue string }{
		{linkv1.SubjPrefix + ".>", linkv1.SubjQueue},
		{">", linkv1.SubjQueue},
		{linkSubject, "someone-else"},
		{walletv1.SubjBalance, linkv1.SubjQueue},
		{"_INBOX.creator.>", ""},
	} {
		e.reset()
		var err error
		if c.queue == "" {
			_, err = nc.Subscribe(c.subject, func(*nats.Msg) {})
		} else {
			_, err = nc.QueueSubscribe(c.subject, c.queue, func(*nats.Msg) {})
		}
		if err != nil {
			t.Fatal(err)
		}
		_ = nc.Flush()
		if !e.violation(strings.TrimSuffix(c.subject, ".>")) && !e.violation(c.subject) {
			t.Errorf("subscribe %q (queue %q) was accepted: %v", c.subject, c.queue, e.list)
		}
	}
}

func TestNoOtherRoleCanUseTheLinkSubjects(t *testing.T) {
	b := startBus(t)
	for _, role := range []string{
		"walletbot", "creatorbot", "adsbot", "ads", "edge", "creator", "wallet",
		"memberbot", "panel", "tgagent", "tgagent-client", "agent-s1",
	} {
		nc, e := b.raw(t, role)
		if _, err := nc.QueueSubscribe(linkv1.SubjAll, linkv1.SubjQueue, func(*nats.Msg) {}); err != nil {
			t.Fatal(err)
		}
		_ = nc.Flush()
		if !e.violation(linkv1.SubjAll) {
			t.Errorf("%s subscribed to the link subjects: %v", role, e.list)
		}
		e.reset()
		if err := nc.Publish(linkSubject, []byte("x")); err != nil {
			t.Fatal(err)
		}
		_ = nc.Flush()
		if !e.violation(linkSubject) {
			t.Errorf("%s published on a link subject: %v", role, e.list)
		}
	}
}
