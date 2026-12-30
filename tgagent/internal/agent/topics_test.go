package agent

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"

	"github.com/mrjvadi/tgagent/internal/toolerr"
)

const forumPolicy = `{"write_allow":["me","@news"]}`

func TestEnsureTopicCreatesThenFinds(t *testing.T) {
	e := newEnv(t, forumPolicy)
	out, errm := e.call(t, "ensure_topic", `{"peer":"@news","title":"پشتیبان‌ها"}`)
	if errm != nil || out["created"] != true || out["topic_id"].(float64) != 901 {
		t.Fatalf("%v %v", out, errm)
	}
	if len(e.f.forum.created) != 1 || e.f.forum.created[0].Title != "پشتیبان‌ها" {
		t.Fatalf("%v", e.f.forum.created)
	}
	out, errm = e.call(t, "ensure_topic", `{"peer":"@news","title":"پشتیبان‌ها"}`)
	if errm != nil || out["created"] != false || out["topic_id"].(float64) != 901 || len(e.f.forum.created) != 1 {
		t.Fatalf("%v %v", out, errm)
	}
}

func TestEnsureTopicPaginatesAndMatchesExactly(t *testing.T) {
	e := newEnv(t, forumPolicy)
	for i, title := range []string{"پشتیبان", "backups 2", "x", "پشتیبان‌ها", "z"} {
		e.f.forum.topics = append(e.f.forum.topics, &tg.ForumTopic{ID: 10 + i, Title: title, TopMessage: 10 + i})
	}
	out, errm := e.call(t, "ensure_topic", `{"peer":"@news","title":"پشتیبان‌ها"}`)
	if errm != nil || out["created"] != false || out["topic_id"].(float64) != 13 || e.f.forum.pages != 2 {
		t.Fatalf("%v %v pages=%d", out, errm, e.f.forum.pages)
	}
}

func TestEnsureTopicErrorsAndPolicy(t *testing.T) {
	e := newEnv(t, forumPolicy)
	e.f.forum.getErr = tgerr.New(400, "CHANNEL_FORUM_MISSING")
	_, errm := e.call(t, "ensure_topic", `{"peer":"@news","title":"t"}`)
	if code(errm) != toolerr.Unsupported || !strings.Contains(errm["message"].(string), "not a forum") {
		t.Fatalf("%v", errm)
	}
	e.f.forum.getErr, e.f.forum.crErr = nil, tgerr.New(400, "CHAT_ADMIN_REQUIRED")
	_, errm = e.call(t, "ensure_topic", `{"peer":"@news","title":"t"}`)
	if !strings.Contains(errm["message"].(string), "manage topics") {
		t.Fatalf("%v", errm)
	}
	e.f.forum.crErr = tgerr.New(400, "CHANNEL_PRIVATE")
	_, errm = e.call(t, "ensure_topic", `{"peer":"@news","title":"t"}`)
	if code(errm) != toolerr.NotFound || !strings.Contains(errm["message"].(string), "not a member") {
		t.Fatalf("%v", errm)
	}
	// Input validation and policy.
	for _, a := range []string{`{"peer":"@news","title":""}`, `{"peer":"@news","title":"` + strings.Repeat("a", 129) + `"}`, `{"peer":"@TestBot","title":"t"}`} {
		if _, errm := e.call(t, "ensure_topic", a); code(errm) != toolerr.InvalidInput {
			t.Fatalf("%s: %v", a, errm)
		}
	}
	e2 := newEnv(t, `{"write_allow":["me"]}`)
	_, errm = e2.call(t, "ensure_topic", `{"peer":"@news","title":"t"}`)
	if code(errm) != toolerr.PolicyRefused || e2.f.forum.pages != 0 || len(e2.f.writes()) != 0 {
		t.Fatalf("%v", errm)
	}
}

func TestSendMessageAndFileTopic(t *testing.T) {
	e := newEnv(t, forumPolicy)
	if _, errm := e.call(t, "send_message", `{"peer":"@news","text":"hi","topic":901}`); errm != nil {
		t.Fatal(errm)
	}
	r := e.f.sent[0].ReplyTo.(*tg.InputReplyToMessage)
	if r.ReplyToMsgID != 901 {
		t.Fatalf("%+v", r)
	}
	if _, errm := e.call(t, "send_message", `{"peer":"@news","text":"hi","topic":901,"reply_to":950}`); errm != nil {
		t.Fatal(errm)
	}
	r = e.f.sent[1].ReplyTo.(*tg.InputReplyToMessage)
	if top, _ := r.GetTopMsgID(); r.ReplyToMsgID != 950 || top != 901 {
		t.Fatalf("%+v", r)
	}
	// Unchanged without topic.
	if _, errm := e.call(t, "send_message", `{"peer":"@news","text":"hi"}`); errm != nil || e.f.sent[2].ReplyTo != nil {
		t.Fatal(errm)
	}
	// Validation.
	if _, errm := e.call(t, "send_message", `{"peer":"@news","text":"hi","topic":-1}`); code(errm) != toolerr.InvalidInput {
		t.Fatal(errm)
	}
	e3 := newEnv(t, `{"write_allow":["me","@TestBot"]}`)
	if _, errm := e3.call(t, "send_message", `{"peer":"@TestBot","text":"hi","topic":5}`); code(errm) != toolerr.InvalidInput {
		t.Fatal(errm)
	}
	// send_file with topic + silent.
	f := filepath.Join(e.home.Path("outbox"), "a.cms")
	_ = os.MkdirAll(filepath.Dir(f), 0o700)
	if err := os.WriteFile(f, []byte("data"), 0o600); err != nil {
		t.Fatal(err)
	}
	var got *tg.MessagesSendMediaRequest
	e.f.mediaHook = func(r *tg.MessagesSendMediaRequest) { got = r }
	if _, errm := e.call(t, "send_file", `{"peer":"@news","path":"`+f+`","topic":901,"silent":true,"caption":"c"}`); errm != nil {
		t.Fatal(errm)
	}
	if got == nil || !got.Silent || got.ReplyTo.(*tg.InputReplyToMessage).ReplyToMsgID != 901 {
		t.Fatalf("%+v", got)
	}
}
