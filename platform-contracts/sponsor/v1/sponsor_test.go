package sponsorv1

import (
	"crypto/ed25519"
	"strings"
	"testing"
	"time"
)

var now = time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)

func keys(t *testing.T) (ed25519.PublicKey, ed25519.PrivateKey) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	return pub, priv
}

func slots() Slots {
	return Slots{
		Instance:  "inst_1",
		ExpiresAt: now.Add(10 * time.Minute),
		Slots:     []Slot{{ChatID: -1001, JoinURL: "https://t.me/+abc", Title: "Join"}},
	}
}

func TestASignedAnswerVerifies(t *testing.T) {
	pub, priv := keys(t)
	reply, err := Sign(priv, slots())
	if err != nil {
		t.Fatal(err)
	}
	got, err := Verify(pub, reply, "inst_1", now)
	if err != nil {
		t.Fatalf("verify: %v", err)
	}
	if len(got.Slots) != 1 || got.Slots[0].ChatID != -1001 {
		t.Fatalf("got %+v", got)
	}
}

func TestAnAnswerFromAnotherKeyIsNotFromThePlatform(t *testing.T) {
	// This is the whole reason the signature exists: anyone on the bus can
	// answer a request, and a forged answer would point every free product's
	// users at an attacker's channel.
	pub, _ := keys(t)
	_, attacker := keys(t)
	reply, _ := Sign(attacker, slots())
	if _, err := Verify(pub, reply, "inst_1", now); err == nil {
		t.Fatal("an answer signed by someone else must not verify")
	}
}

func TestATamperedAnswerDoesNotVerify(t *testing.T) {
	pub, priv := keys(t)
	reply, _ := Sign(priv, slots())
	reply.Slots.Slots[0].JoinURL = "https://t.me/attacker"
	if _, err := Verify(pub, reply, "inst_1", now); err == nil {
		t.Fatal("changing the url after signing must break the signature")
	}
}

func TestAnAnswerForAnotherInstanceIsRefused(t *testing.T) {
	// Signed, genuine, and for someone else. Replaying one instance's answer
	// to another would let a single legitimate answer be reused everywhere.
	pub, priv := keys(t)
	reply, _ := Sign(priv, slots())
	if _, err := Verify(pub, reply, "inst_2", now); err == nil {
		t.Fatal("an answer for inst_1 must not verify for inst_2")
	}
}

func TestAnExpiredAnswerIsRefused(t *testing.T) {
	pub, priv := keys(t)
	reply, _ := Sign(priv, slots())
	if _, err := Verify(pub, reply, "inst_1", now.Add(11*time.Minute)); err == nil {
		t.Fatal("an expired answer must not verify")
	}
	if _, err := Verify(pub, reply, "inst_1", now.Add(10*time.Minute)); err == nil {
		t.Fatal("the expiry instant itself is expired")
	}
}

func TestAnUnsignedAnswerIsRefusedEvenIfItLooksFine(t *testing.T) {
	pub, _ := keys(t)
	if _, err := Verify(pub, SlotsReply{Slots: slots()}, "inst_1", now); err == nil {
		t.Fatal("no signature, no slots")
	}
}

func TestVerifyingWithNoKeyRefusesEverything(t *testing.T) {
	// A product that was not given the platform key must not fall back to
	// trusting unsigned answers. It shows nothing, and its health says why.
	_, priv := keys(t)
	reply, _ := Sign(priv, slots())
	if _, err := Verify(nil, reply, "inst_1", now); err == nil {
		t.Fatal("no key must mean no trust")
	}
}

func TestAJoinButtonOnlyOpensTelegram(t *testing.T) {
	// A button that opens anything else is a phishing button.
	for _, bad := range []string{"https://evil.example/join", "http://t.me/x", "", "javascript:alert(1)"} {
		s := Slot{ChatID: -1, JoinURL: bad, Title: "x"}
		if err := s.Validate(); err == nil {
			t.Errorf("url %q must be refused", bad)
		}
	}
	for _, good := range []string{"https://t.me/+abc", "https://t.me/channel", "tg://join?invite=abc"} {
		s := Slot{ChatID: -1, JoinURL: good, Title: "x"}
		if err := s.Validate(); err != nil {
			t.Errorf("url %q should be fine: %v", good, err)
		}
	}
}

func TestSigningNormalisesTheClockZoneSoVerifiersAgree(t *testing.T) {
	// A signer in one zone and a verifier in another must produce the same
	// bytes for one moment.
	pub, priv := keys(t)
	tehran := time.FixedZone("IRST", 3*3600+1800)
	s := slots()
	s.ExpiresAt = s.ExpiresAt.In(tehran)
	reply, _ := Sign(priv, s)
	// Simulate the wire: the verifier gets the time back in its own zone.
	reply.Slots.ExpiresAt = reply.Slots.ExpiresAt.In(time.UTC)
	if _, err := Verify(pub, reply, "inst_1", now); err != nil {
		t.Fatalf("a zone change on the wire broke verification: %v", err)
	}
}

func TestAnEmptyAnswerIsAValidAnswer(t *testing.T) {
	// A paid plan looks, from here, like no slots — and that must verify, or
	// a paid product would fall back to "show nothing" for the wrong reason
	// and its health would report a fault that is not there.
	pub, priv := keys(t)
	s := slots()
	s.Slots = nil
	reply, err := Sign(priv, s)
	if err != nil {
		t.Fatal(err)
	}
	got, err := Verify(pub, reply, "inst_1", now)
	if err != nil {
		t.Fatalf("no slots is a fine answer: %v", err)
	}
	if len(got.Slots) != 0 {
		t.Fatal("expected none")
	}
	if !strings.Contains(string(mustJSON(t, reply)), `"slots":null`) && !strings.Contains(string(mustJSON(t, reply)), `"slots":[]`) {
		t.Log("slots encoded as", string(mustJSON(t, reply)))
	}
}

func TestARequestSaysHowManySlotsTheRenterOffers(t *testing.T) {
	ok := SlotsRequest{Instance: "inst_1", Product: "uploader", OfferedSlots: 3}
	if err := ok.Validate(); err != nil {
		t.Fatal(err)
	}
	if err := (SlotsRequest{Instance: "i", Product: "p", OfferedSlots: -1}).Validate(); err == nil {
		t.Error("negative must be refused")
	}
	if err := (SlotsRequest{Instance: "i", Product: "p", OfferedSlots: MaxOfferedSlots + 1}).Validate(); err == nil {
		t.Error("more than a keyboard can carry must be refused")
	}
}

func TestSoldAndPlatformSlotsAreOneWireShape(t *testing.T) {
	// The product shows both the same way; only the admin panel tells them
	// apart. Both survive signing.
	pub, priv := keys(t)
	s := slots()
	s.Slots = append(s.Slots, Slot{ChatID: -2, JoinURL: "https://t.me/+renters", Title: "Renter's", Sold: true})
	reply, err := Sign(priv, s)
	if err != nil {
		t.Fatal(err)
	}
	got, err := Verify(pub, reply, "inst_1", now)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Slots) != 2 || got.Slots[0].Sold || !got.Slots[1].Sold {
		t.Fatalf("got %+v", got.Slots)
	}
	// Flipping Sold after signing is tampering, like anything else.
	reply.Slots.Slots[0].Sold = true
	if _, err := Verify(pub, reply, "inst_1", now); err == nil {
		t.Fatal("who is paid for a slot is part of what is signed")
	}
}

func TestTheSignedBytesAreUnchangedWhenThePassFlagIsOff(t *testing.T) {
	// Golden: products and ads built before the flag existed must still agree
	// on these bytes, so an unset flag must not appear in them.
	b, err := canonical(slots())
	if err != nil {
		t.Fatal(err)
	}
	const want = `{"instance":"inst_1","expires_at":"2026-03-01T12:10:00Z","slots":[{"chat_id":-1001,"join_url":"https://t.me/+abc","title":"Join"}]}`
	if string(b) != want {
		t.Fatalf("signed bytes changed:\n got %s\nwant %s", b, want)
	}
}

func TestThePassFlagIsPartOfWhatIsSigned(t *testing.T) {
	s := slots()
	s.Slots[0].PassIfUnverifiable = true
	b, err := canonical(s)
	if err != nil {
		t.Fatal(err)
	}
	const want = `{"instance":"inst_1","expires_at":"2026-03-01T12:10:00Z","slots":[{"chat_id":-1001,"join_url":"https://t.me/+abc","title":"Join","pass_if_unverifiable":true}]}`
	if string(b) != want {
		t.Fatalf("signed bytes:\n got %s\nwant %s", b, want)
	}
	pub, priv := keys(t)
	reply, _ := Sign(priv, s)
	reply.Slots.Slots[0].PassIfUnverifiable = false // an attacker clearing it, or setting it, is tampering
	if _, err := Verify(pub, reply, "inst_1", now); err == nil {
		t.Fatal("flipping the flag must break the signature")
	}
}

func viewSlot() Slot {
	return Slot{Kind: KindView, CampaignID: 7, Text: "hello", PhotoURL: "https://x.test/m/ads/abc.jpg",
		Entities: []MessageEntity{{Type: "bold", Offset: 0, Length: 5}},
		Buttons:  [][]Button{{{Text: "Open", URL: "https://t.me/x"}}}}
}

func TestAViewSlotIsSignedWithEveryField(t *testing.T) {
	pub, priv := keys(t)
	s := slots()
	s.Slots = append(s.Slots, viewSlot())
	reply, err := Sign(priv, s)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Verify(pub, reply, "inst_1", now); err != nil {
		t.Fatalf("verify: %v", err)
	}
	reply.Slots.Slots[1].Buttons[0][0].URL = "https://evil.test"
	if _, err := Verify(pub, reply, "inst_1", now); err == nil {
		t.Fatal("changing a view button must break the signature")
	}
	reply, _ = Sign(priv, s)
	reply.Slots.Slots[1].PhotoURL = "https://evil.test/a.jpg"
	if _, err := Verify(pub, reply, "inst_1", now); err == nil {
		t.Fatal("changing the photo must break the signature")
	}
}

func TestAViewSlotMustBeShowable(t *testing.T) {
	for name, mut := range map[string]func(*Slot){
		"no campaign":   func(s *Slot) { s.CampaignID = 0 },
		"empty":         func(s *Slot) { s.Text, s.PhotoURL = "", "" },
		"http photo":    func(s *Slot) { s.PhotoURL = "http://x.test/a.jpg" },
		"unsafe button": func(s *Slot) { s.Buttons = [][]Button{{{Text: "x", URL: "javascript:1"}}} },
		"four buttons": func(s *Slot) {
			s.Buttons = [][]Button{{{"a", "https://a.b"}, {"b", "https://a.b"}}, {{"c", "https://a.b"}, {"d", "https://a.b"}}}
		},
		"unknown kind": func(s *Slot) { s.Kind = "banner" },
	} {
		s := viewSlot()
		mut(&s)
		if s.Validate() == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if err := viewSlot().Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestAJoinSlotsSignedBytesIgnoreTheViewFields(t *testing.T) {
	b, _ := canonical(slots())
	if strings.Contains(string(b), "kind") || strings.Contains(string(b), "campaign_id") {
		t.Fatalf("view fields leaked into a join slot: %s", b)
	}
}

func TestAViewEventNamesEverything(t *testing.T) {
	ok := ViewEvent{Instance: "i", CampaignID: 1, UserID: 2, MessageID: 3, At: now}
	if err := ok.Validate(); err != nil {
		t.Fatal(err)
	}
	bad := ok
	bad.CampaignID = 0
	if bad.Validate() == nil {
		t.Fatal("campaign required")
	}
}
