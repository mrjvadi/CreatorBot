package publisherv1

import (
	"strings"
	"testing"
	"time"

	linkv1 "github.com/mrjvadi/platform-contracts/link/v1"
)

var now = time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)

func TestSubjectBuildersKeepKindsApart(t *testing.T) {
	if got := PostSubject(BotMember, "mb1"); got != "svc.v1.publisher.member.mb1.post" {
		t.Error(got)
	}
	if got := UnpostSubject(BotGroup, "gw"); got != "svc.v1.publisher.group.gw.unpost" {
		t.Error(got)
	}
	if got := AskSubject(BotGroup, "gw"); got != "svc.v1.publisher.group.gw.ask" {
		t.Error(got)
	}
	if PostPattern(BotMember) != "svc.v1.publisher.member.*.post" || UnpostPattern(BotGroup) != "svc.v1.publisher.group.*.unpost" ||
		AskPattern(BotMember) != "svc.v1.publisher.member.*.ask" {
		t.Error("pattern")
	}
	if PostPattern(BotMember) == PostPattern(BotGroup) {
		t.Error("a member-bot pattern must not match the group watcher")
	}
}

func TestValidBot(t *testing.T) {
	if ValidBot(BotMember, "mb1") != nil {
		t.Error("good bot refused")
	}
	for _, c := range [][2]string{{"x", "a"}, {BotMember, ""}, {BotMember, "a.b"}, {BotMember, "*"}, {BotGroup, "a b"}, {BotGroup, ">"}} {
		if ValidBot(c[0], c[1]) == nil {
			t.Errorf("%v accepted", c)
		}
	}
	k, b, err := SplitBot(JoinBot(BotGroup, "gw"))
	if err != nil || k != BotGroup || b != "gw" {
		t.Error(k, b, err)
	}
	if _, _, err := SplitBot("nokind"); err == nil {
		t.Error("split accepted")
	}
}

func goodChat() Chat {
	return Chat{ID: -1001, Kind: KindChannel, Title: "c", Owner: 7, Members: 1500, State: StateReview,
		Approval: ApprovalManual, DailyCap: 3, Q: 1, Score: 80, Bot: JoinBot(BotMember, "mb1"),
		Windows: []linkv1.Window{{Days: 0x7f, From: 600, To: 1200}}}
}

func TestChatValidate(t *testing.T) {
	if err := goodChat().Validate(); err != nil {
		t.Fatal(err)
	}
	for name, mut := range map[string]func(*Chat){
		"id":       func(c *Chat) { c.ID = 0 },
		"kind":     func(c *Chat) { c.Kind = "x" },
		"state":    func(c *Chat) { c.State = "x" },
		"owner":    func(c *Chat) { c.Owner = 0 },
		"members":  func(c *Chat) { c.Members = -1 },
		"rate":     func(c *Chat) { c.Rate.Minor = -1 },
		"score":    func(c *Chat) { c.Score = 101 },
		"q":        func(c *Chat) { c.Q = 1.2 },
		"approval": func(c *Chat) { c.Approval = "" },
		"cap":      func(c *Chat) { c.DailyCap = MaxDailyCap + 1 },
		"bot":      func(c *Chat) { c.Bot = "x" },
		"window":   func(c *Chat) { c.Windows = []linkv1.Window{{Days: 0, From: 1, To: 2}} },
		"windows":  func(c *Chat) { c.Windows = make([]linkv1.Window, 15) },
	} {
		c := goodChat()
		mut(&c)
		if c.Validate() == nil {
			t.Errorf("%s accepted", name)
		}
	}
}

func TestChatSeenAndMembers(t *testing.T) {
	good := ChatSeen{BotKind: BotGroup, Bot: "gw", ChatID: -5, Kind: KindGroup, Change: SeenAdded, Members: 300, At: now}
	if err := good.Validate(); err != nil {
		t.Fatal(err)
	}
	for name, mut := range map[string]func(*ChatSeen){
		"kind": func(e *ChatSeen) { e.BotKind = "" }, "chat": func(e *ChatSeen) { e.ChatID = 0 },
		"chatkind": func(e *ChatSeen) { e.Kind = "" }, "change": func(e *ChatSeen) { e.Change = "" },
		"members": func(e *ChatSeen) { e.Members = -1 }, "at": func(e *ChatSeen) { e.At = time.Time{} },
	} {
		e := good
		mut(&e)
		if e.Validate() == nil {
			t.Errorf("seen %s accepted", name)
		}
	}
	m := ChatMembers{BotKind: BotMember, Bot: "mb1", ChatID: -5, Members: 10, At: now}
	if m.Validate() != nil {
		t.Error("good sample refused")
	}
	for name, e := range map[string]ChatMembers{
		"bot": {BotKind: "x", Bot: "a", ChatID: 1, At: now}, "chat": {BotKind: BotMember, Bot: "a", At: now},
		"neg": {BotKind: BotMember, Bot: "a", ChatID: 1, Members: -1, At: now}, "at": {BotKind: BotMember, Bot: "a", ChatID: 1},
	} {
		if e.Validate() == nil {
			t.Errorf("members %s accepted", name)
		}
	}
}

func TestPostDone(t *testing.T) {
	good := PostDone{BotKind: BotMember, Bot: "mb1", Campaign: 4, ChatID: -5, MessageID: 9, At: now}
	if good.Validate() != nil {
		t.Fatal("good refused")
	}
	for name, mut := range map[string]func(*PostDone){
		"bot": func(e *PostDone) { e.Bot = "" }, "camp": func(e *PostDone) { e.Campaign = 0 },
		"chat": func(e *PostDone) { e.ChatID = 0 }, "msg": func(e *PostDone) { e.MessageID = 0 },
		"at": func(e *PostDone) { e.At = time.Time{} },
	} {
		e := good
		mut(&e)
		if e.Validate() == nil {
			t.Errorf("%s accepted", name)
		}
	}
}

func TestLinkNameRoundTrip(t *testing.T) {
	n := LinkName(12, -1001234)
	if n != "pub:12:-1001234" {
		t.Fatal(n)
	}
	c, ch, err := ParseLinkName(n)
	if err != nil || c != 12 || ch != -1001234 {
		t.Fatal(c, ch, err)
	}
	for _, bad := range []string{"", "x:1:2", "pub:1", "pub:a:2", "pub:0:2", "pub:1:0", "pub:1:b"} {
		if _, _, err := ParseLinkName(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestJoinValidate(t *testing.T) {
	good := Join{Bot: "mb1", AdvertiserChat: -77, Campaign: 12, Chat: -1001234, User: 5, Link: LinkName(12, -1001234), At: now}
	if good.Validate() != nil {
		t.Fatal("good refused")
	}
	left := good
	left.Left = true
	if left.Validate() != nil {
		t.Error("leave refused")
	}
	for name, mut := range map[string]func(*Join){
		"link": func(e *Join) { e.Link = "other" }, "bot": func(e *Join) { e.Bot = "" },
		"user": func(e *Join) { e.User = 0 }, "adv": func(e *Join) { e.AdvertiserChat = 0 },
		"campaign": func(e *Join) { e.Campaign = 13 }, "chat": func(e *Join) { e.Chat = -1 },
		"at": func(e *Join) { e.At = time.Time{} },
	} {
		e := good
		mut(&e)
		if e.Validate() == nil {
			t.Errorf("%s accepted", name)
		}
	}
}

func TestPostRequest(t *testing.T) {
	good := PostRequest{Key: "k", Campaign: 1, ChatID: -5, Link: "https://t.me/+abc", Title: "t", ExpiresAt: now}
	if good.Validate() != nil {
		t.Fatal("good refused")
	}
	for name, mut := range map[string]func(*PostRequest){
		"key": func(r *PostRequest) { r.Key = "" }, "camp": func(r *PostRequest) { r.Campaign = 0 },
		"chat": func(r *PostRequest) { r.ChatID = 0 }, "link": func(r *PostRequest) { r.Link = "https://evil.example" },
		"empty": func(r *PostRequest) { r.Title = " " }, "photo": func(r *PostRequest) { r.PhotoURL = "http://x" },
		"exp": func(r *PostRequest) { r.ExpiresAt = time.Time{} },
	} {
		r := good
		mut(&r)
		if r.Validate() == nil {
			t.Errorf("%s accepted", name)
		}
	}
}

func TestUnpostAndAsk(t *testing.T) {
	u := UnpostRequest{Campaign: 1, ChatID: -5, MessageID: 3}
	if u.Validate() != nil {
		t.Fatal("good unpost refused")
	}
	for _, r := range []UnpostRequest{{ChatID: -5, MessageID: 3}, {Campaign: 1, MessageID: 3}, {Campaign: 1, ChatID: -5}} {
		if r.Validate() == nil {
			t.Errorf("%+v accepted", r)
		}
	}
	a := AskRequest{AskID: "a1", Campaign: 1, ChatID: -5, Owner: 7, Title: "t", ExpiresAt: now.Add(AskTimeout)}
	if a.Validate() != nil {
		t.Fatal("good ask refused")
	}
	for name, mut := range map[string]func(*AskRequest){
		"id": func(r *AskRequest) { r.AskID = "" }, "camp": func(r *AskRequest) { r.Campaign = 0 },
		"chat": func(r *AskRequest) { r.ChatID = 0 }, "owner": func(r *AskRequest) { r.Owner = 0 },
		"empty": func(r *AskRequest) { r.Title = "" }, "exp": func(r *AskRequest) { r.ExpiresAt = time.Time{} },
	} {
		r := a
		mut(&r)
		if r.Validate() == nil {
			t.Errorf("ask %s accepted", name)
		}
	}
	ans := AskAnswer{BotKind: BotMember, Bot: "mb1", AskID: "a1", Answer: AnswerYes, At: now}
	if ans.Validate() != nil {
		t.Fatal("good answer refused")
	}
	for name, mut := range map[string]func(*AskAnswer){
		"bot": func(e *AskAnswer) { e.BotKind = "" }, "id": func(e *AskAnswer) { e.AskID = "" },
		"answer": func(e *AskAnswer) { e.Answer = "maybe" }, "at": func(e *AskAnswer) { e.At = time.Time{} },
	} {
		e := ans
		mut(&e)
		if e.Validate() == nil {
			t.Errorf("answer %s accepted", name)
		}
	}
}

func goodReport() GroupActivity {
	return GroupActivity{Bot: "gw", ChatID: -5, Day: "2026-12-18", Members: 300, Messages: 100, Senders7d: 40, Score: 62,
		DuplicateShare: 0.1, Factors: []Factor{{Key: ReasonActiveRatio, Points: 60, Weight: 0.6}, {Key: ReasonContent, Points: 65, Weight: 0.4, Reason: "duplicates"}}}
}

func TestGroupActivity(t *testing.T) {
	if err := goodReport().Validate(); err != nil {
		t.Fatal(err)
	}
	for name, mut := range map[string]func(*GroupActivity){
		"bot": func(r *GroupActivity) { r.Bot = "" }, "chat": func(r *GroupActivity) { r.ChatID = 0 },
		"day": func(r *GroupActivity) { r.Day = "18/12" }, "count": func(r *GroupActivity) { r.Messages = -1 },
		"score": func(r *GroupActivity) { r.Score = 101 }, "share": func(r *GroupActivity) { r.ReplyShare = 1.5 },
		"gini":    func(r *GroupActivity) { r.SenderGini = -0.1 },
		"factor":  func(r *GroupActivity) { r.Factors[0].Points = 101 },
		"weights": func(r *GroupActivity) { r.Factors[0].Weight = 0.2 },
		"nokey":   func(r *GroupActivity) { r.Factors[0].Key = "" },
	} {
		r := goodReport()
		r.Factors = append([]Factor(nil), r.Factors...)
		mut(&r)
		if r.Validate() == nil {
			t.Errorf("%s accepted", name)
		}
	}
	if strings.Contains(SubjGroupActivity, " ") {
		t.Error("subject")
	}
}

func TestEventSubjectsAreUnderEvt(t *testing.T) {
	for _, s := range []string{SubjChatSeen, SubjChatMembers, SubjPostDone, SubjJoin, SubjGroupActivity, SubjAskAnswer} {
		if !strings.HasPrefix(s, "evt.v1.publisher.") {
			t.Errorf("%s", s)
		}
	}
}
