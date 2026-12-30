package archivev1

import (
	"crypto/ed25519"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func key(t *testing.T) (ed25519.PublicKey, ed25519.PrivateKey) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	return pub, priv
}

var now = time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)

func item(cursor int64) Item {
	return Item{Asset: "a-1", State: StatePublished, Kind: KindSeries, Title: "عنوان", Season: 2, Episode: 4,
		Quality: "1080", GroupChatID: -1006025973267, MessageIDs: []int{7}, Cursor: cursor}
}

func page(items ...Item) Page {
	p := Page{Instance: "bot_1", Since: 0, Items: items, ExpiresAt: now.Add(time.Minute)}
	p.Next = 0
	if n := len(items); n > 0 {
		p.Next = items[n-1].Cursor
	}
	return p
}

func TestASignedPageVerifiesAfterAJSONRoundTrip(t *testing.T) {
	pub, priv := key(t)
	rep, err := Sign(priv, page(item(1), item(2)))
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(rep)
	var got PageReply
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatal(err)
	}
	p, err := Verify(pub, got, "bot_1", 0, now)
	if err != nil || len(p.Items) != 2 {
		t.Fatalf("verify: %v %v", p, err)
	}
}

func TestAnEmptyPageSurvivesNullVersusEmptyArray(t *testing.T) {
	pub, priv := key(t)
	rep, err := Sign(priv, page())
	if err != nil {
		t.Fatal(err)
	}
	rep.Page.Items = nil
	if _, err := Verify(pub, rep, "bot_1", 0, now); err != nil {
		t.Fatal(err)
	}
}

func TestAForgedOrAlteredPageIsRefused(t *testing.T) {
	pub, priv := key(t)
	_, other := key(t)
	good, _ := Sign(priv, page(item(1)))
	cases := map[string]func() PageReply{
		"another key": func() PageReply { r, _ := Sign(other, page(item(1))); return r },
		"swapped message id": func() PageReply {
			r := good
			r.Page.Items = []Item{item(1)}
			r.Page.Items[0].MessageIDs = []int{999}
			return r
		},
		"dropped item": func() PageReply { r := good; r.Page.Items = nil; r.Page.Next = 0; return r },
		"more flipped": func() PageReply { r := good; r.Page.More = true; return r },
		"unsigned":     func() PageReply { r := good; r.Signature = nil; return r },
	}
	for name, mk := range cases {
		if _, err := Verify(pub, mk(), "bot_1", 0, now); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestAPageIsBoundToItsInstanceCursorAndExpiry(t *testing.T) {
	pub, priv := key(t)
	rep, _ := Sign(priv, page(item(1)))
	if _, err := Verify(pub, rep, "bot_2", 0, now); err == nil || !strings.Contains(err.Error(), "instance") {
		t.Errorf("other instance: %v", err)
	}
	if _, err := Verify(pub, rep, "bot_1", 5, now); err == nil || !strings.Contains(err.Error(), "cursor") {
		t.Errorf("other cursor: %v", err)
	}
	if _, err := Verify(pub, rep, "bot_1", 0, now.Add(2*time.Minute)); err == nil || !strings.Contains(err.Error(), "expired") {
		t.Errorf("expired: %v", err)
	}
}

func TestItemsMustBeInCursorOrderAndDeliverable(t *testing.T) {
	_, priv := key(t)
	if _, err := Sign(priv, page(item(2), item(1))); err == nil {
		t.Error("out of order signed")
	}
	bad := item(1)
	bad.MessageIDs = make([]int, MaxMessageIDs+1)
	for i := range bad.MessageIDs {
		bad.MessageIDs[i] = i + 1
	}
	if err := bad.Validate(); err == nil {
		t.Error("11 message ids accepted")
	}
	bad = item(1)
	bad.Caption = strings.Repeat("ب", MaxCaption+1)
	if err := bad.Validate(); err == nil {
		t.Error("long caption accepted")
	}
}

func TestGoldenItemJSON(t *testing.T) {
	b, _ := json.Marshal(item(3))
	want := `{"asset":"a-1","state":"published","kind":"series","title":"عنوان","season":2,"episode":4,"quality":"1080","group_chat_id":-1006025973267,"message_ids":[7],"cursor":3}`
	if string(b) != want {
		t.Fatalf("wire shape changed:\n got %s\nwant %s", b, want)
	}
}

func TestEveryAdminRequestNeedsAnActor(t *testing.T) {
	reqs := []interface{ Validate() error }{
		SourcesRequest{}, SourceStateRequest{ID: 1, State: SourcePaused}, BackfillRequest{ID: 1},
		ItemsRequest{}, ItemRequest{ItemID: 1}, ReviewsRequest{}, AssetsRequest{}, StatsRequest{},
		WithdrawRequest{Asset: "a"}, SourceSaveRequest{Handle: "@x1", Account: "a", RatePerMin: 5},
		ReviewFixRequest{ItemID: 1, Meta: Metadata{Kind: KindFilm, Title: "t"}},
		ReviewGroupsRequest{}, GroupFixRequest{GroupKey: "k", Title: "t"}, GroupDecideRequest{GroupKey: "k", All: true},
		AssetGroupsRequest{},
	}
	for i, r := range reqs {
		if r.Validate() == nil {
			t.Errorf("request %d accepted without an actor", i)
		}
	}
}

func TestAdminSubjectsAreDistinctAndPrefixed(t *testing.T) {
	seen := map[string]bool{}
	for _, s := range AllSubjects() {
		if seen[s] || !strings.HasPrefix(s, "svc.v1.archive.") {
			t.Errorf("bad subject %q", s)
		}
		seen[s] = true
	}
	if len(AdminSubjects()) != 19 {
		t.Errorf("admin subjects: %d", len(AdminSubjects()))
	}
}

func TestCatalogRequestRules(t *testing.T) {
	for _, r := range []CatalogRequest{{}, {Instance: "x", Since: -1}, {Instance: "x", Limit: 201}} {
		if r.Validate() == nil {
			t.Errorf("%+v accepted", r)
		}
	}
	if err := (CatalogRequest{Instance: "x"}).Validate(); err != nil {
		t.Error(err)
	}
}

func TestAGroupFixNeedsAKeyAndSomethingToChange(t *testing.T) {
	ok := Admin{Actor: 1}
	good := GroupFixRequest{Admin: ok, GroupKey: "s|dark", Title: "Dark"}
	if err := good.Validate(); err != nil {
		t.Fatal(err)
	}
	bad := map[string]GroupFixRequest{
		"no key":      {Admin: ok, Title: "x"},
		"no change":   {Admin: ok, GroupKey: "k"},
		"blank title": {Admin: ok, GroupKey: "k", Title: "  "},
		"odd kind":    {Admin: ok, GroupKey: "k", Kind: "anime"},
		"year both":   {Admin: ok, GroupKey: "k", Year: 2000, ClearYear: true},
		"year range":  {Admin: ok, GroupKey: "k", Year: 3000},
	}
	for name, r := range bad {
		if r.Validate() == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestADecisionNamesItemsOrAllNeverBothNorNeither(t *testing.T) {
	ok := Admin{Actor: 1}
	good := []GroupDecideRequest{{Admin: ok, GroupKey: "k", All: true}, {Admin: ok, GroupKey: "k", ItemIDs: []int64{1, 2}}}
	for _, r := range good {
		if err := r.Validate(); err != nil {
			t.Errorf("%+v: %v", r, err)
		}
	}
	many := make([]int64, MaxDecide+1)
	for i := range many {
		many[i] = int64(i + 1)
	}
	bad := []GroupDecideRequest{
		{Admin: ok, GroupKey: "k"}, {Admin: ok, GroupKey: "k", All: true, ItemIDs: []int64{1}},
		{Admin: ok, ItemIDs: []int64{1}}, {Admin: ok, GroupKey: "k", ItemIDs: []int64{0}},
		{Admin: ok, GroupKey: "k", ItemIDs: many},
	}
	for i, r := range bad {
		if r.Validate() == nil {
			t.Errorf("case %d accepted", i)
		}
	}
}

func TestAGroupedItemCarriesItsGroupAndAnUngroupedOneKeepsTheGoldenShape(t *testing.T) {
	it := item(3)
	it.GroupKey, it.GroupTitle = "s|dark", "Dark"
	b, _ := json.Marshal(it)
	want := `{"asset":"a-1","state":"published","kind":"series","title":"عنوان","season":2,"episode":4,"quality":"1080","group_key":"s|dark","group_title":"Dark","group_chat_id":-1006025973267,"message_ids":[7],"cursor":3}`
	if string(b) != want {
		t.Fatalf("got %s", b)
	}
}

func TestAnItemWithoutAVariantSerializesExactlyAsBefore(t *testing.T) {
	b, _ := json.Marshal(item(1))
	if strings.Contains(string(b), "variant") {
		t.Fatalf("an empty variant must stay out of the signed bytes: %s", b)
	}
}

func TestAVariantIsSignedAndSurvivesTheRoundTrip(t *testing.T) {
	pub, priv := key(t)
	it := item(1)
	it.Variant = VariantDub
	rep, err := Sign(priv, page(it))
	if err != nil {
		t.Fatal(err)
	}
	rep.Page.Items[0].Variant = VariantSub
	if _, err := Verify(pub, rep, "bot_1", 0, now); err == nil {
		t.Fatal("changing the variant must break the signature")
	}
}
