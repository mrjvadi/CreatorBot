package store_test

import (
	"context"
	"testing"
	"time"

	"github.com/mrjvadi/groupwatch/internal/store"
	"github.com/mrjvadi/groupwatch/internal/store/storetest"
)

func TestMigrateTwiceIsHarmless(t *testing.T) {
	st := storetest.New(t)
	if err := store.Migrate(context.Background(), st.Pool()); err != nil {
		t.Fatal(err)
	}
}

func TestNoColumnCanHoldMessageText(t *testing.T) {
	st := storetest.New(t)
	rows, err := st.Pool().Query(context.Background(), `
select table_name, column_name from information_schema.columns
where table_schema='public' and data_type in ('text','character varying') order by 1,2`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	allowed := map[string]bool{ // names, ids and state words only
		"chats.title": true, "chats.username": true, "segments.": true, "asks.ask_id": true, "asks.state": true,
		"posts.key": true, "schema_migrations.version": true, "schema_migrations.checksum": true,
	}
	for rows.Next() {
		var table, col string
		if err := rows.Scan(&table, &col); err != nil {
			t.Fatal(err)
		}
		if !allowed[table+"."+col] {
			t.Errorf("unexpected free-text column %s.%s", table, col)
		}
	}
}

func TestSegmentRoundTripAndHashes(t *testing.T) {
	st := storetest.New(t)
	ctx := context.Background()
	now := time.Now().UTC()
	seg := store.Segment{ChatID: -100, Day: "2026-12-01", Senders: map[int64]int{1: 3, 2: 1}, Hashes: []uint64{1, 1 << 63}}
	seg.Summary.Messages = 4
	for i := 0; i < 2; i++ {
		if err := st.SaveSegment(ctx, seg, now); err != nil {
			t.Fatal(err)
		}
	}
	got, err := st.Segments(ctx, -100, "2026-12-01", "2026-12-01")
	if err != nil || len(got) != 2 || got[0].Messages != 4 {
		t.Fatalf("segments = %+v, %v", got, err)
	}
	totals, err := st.SenderTotals(ctx, -100, "2026-12-01", "2026-12-01")
	if err != nil || len(totals) != 2 {
		t.Fatalf("totals = %v, %v", totals, err)
	}
	hs, err := st.RecentHashes(ctx, -100, now)
	if err != nil || len(hs) != 2 {
		t.Fatalf("hashes = %v, %v", hs, err)
	}
	old, err := st.RecentHashes(ctx, -100, now.Add(49*time.Hour))
	if err != nil || len(old) != 0 {
		t.Fatalf("hashes older than 48h survived: %v", old)
	}
}

func TestCrossGroupCountsUsersSpeakingInThreeOfOurGroups(t *testing.T) {
	st := storetest.New(t)
	ctx := context.Background()
	now := time.Now().UTC()
	save := func(chat int64, users ...int64) {
		s := map[int64]int{}
		for _, u := range users {
			s[u] = 2
		}
		sg := store.Segment{ChatID: chat, Day: "2026-12-05", Senders: s}
		sg.Summary.Messages = 2 * len(users)
		if err := st.SaveSegment(ctx, sg, now); err != nil {
			t.Fatal(err)
		}
	}
	save(-1, 10, 11, 12, 13)
	save(-2, 10, 11, 14)
	save(-3, 10, 15)
	save(-4, 11) // user 11 is in -1, -2, -4: three groups
	day := "2026-12-05"
	from, to := time.Date(2026, 12, 5, 0, 0, 0, 0, time.UTC), time.Date(2026, 12, 6, 0, 0, 0, 0, time.UTC)
	f, err := st.Facts(ctx, -1, "2026-11-29", day, from, to)
	if err != nil {
		t.Fatal(err)
	}
	if f.CrossGroup != 2 { // users 10 (3 groups) and 11 (3 groups)
		t.Errorf("CrossGroup = %d, want 2", f.CrossGroup)
	}
	if f.Senders7d != 4 {
		t.Errorf("Senders7d = %d, want 4", f.Senders7d)
	}
	f2, err := st.Facts(ctx, -3, "2026-11-29", day, from, to)
	if err != nil {
		t.Fatal(err)
	}
	if f2.CrossGroup != 1 { // only user 10 is in three groups among this chat's senders
		t.Errorf("CrossGroup(-3) = %d, want 1", f2.CrossGroup)
	}
}

func TestMembershipFacts(t *testing.T) {
	st := storetest.New(t)
	ctx := context.Background()
	at := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	for i := int64(0); i < 12; i++ { // a wave: 12 joins in one minute
		at2 := at.Add(time.Duration(i) * time.Second)
		if err := st.RecordMember(ctx, store.Member{ChatID: -1, UserID: 100 + i, NewID: i < 6, IsBot: i == 0, JoinedAt: &at2}); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.RecordMember(ctx, store.Member{ChatID: -1, UserID: 500, Deleted: true}); err != nil {
		t.Fatal(err)
	}
	seg := store.Segment{ChatID: -1, Day: "2026-12-05", Senders: map[int64]int{101: 1}}
	seg.Summary.Messages = 1
	if err := st.SaveSegment(ctx, seg, at); err != nil {
		t.Fatal(err)
	}
	f, err := st.Facts(ctx, -1, "2026-11-29", "2026-12-05", at.Add(-time.Hour), at.Add(24*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if f.Joiners != 12 || f.NewIDs != 6 || f.JoinWaves != 1 || f.Bots != 1 || f.Deleted != 1 {
		t.Errorf("facts = %+v", f)
	}
	if f.NeverSpoke != 10 { // 12 joiners, minus the bot, minus user 101 who spoke
		t.Errorf("NeverSpoke = %d, want 10", f.NeverSpoke)
	}
	if err := st.MarkLeft(ctx, -1, 100, at); err != nil {
		t.Fatal(err)
	}
	if f, _ = st.Facts(ctx, -1, "2026-11-29", "2026-12-05", at.Add(-time.Hour), at.Add(24*time.Hour)); f.Bots != 0 {
		t.Errorf("a bot that left still counts: %+v", f)
	}
}

func TestAskAnsweredOnceByItsOwnerBeforeItLapses(t *testing.T) {
	st := storetest.New(t)
	ctx := context.Background()
	now := time.Now().UTC()
	a, err := st.CreateAsk(ctx, store.Ask{AskID: "x1", Campaign: 1, ChatID: -1, Owner: 7, ExpiresAt: now.Add(time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.Answer(ctx, a.ID, 8, now); !store.IsNotFound(err) {
		t.Errorf("another person answered: %v", err)
	}
	if _, err := st.Answer(ctx, a.ID, 7, now); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Answer(ctx, a.ID, 7, now); !store.IsNotFound(err) {
		t.Errorf("a second answer was accepted: %v", err)
	}
	b, _ := st.CreateAsk(ctx, store.Ask{AskID: "x2", Campaign: 1, ChatID: -1, Owner: 7, ExpiresAt: now.Add(-time.Minute)})
	if _, err := st.Answer(ctx, b.ID, 7, now); !store.IsNotFound(err) {
		t.Errorf("a lapsed ask was answered: %v", err)
	}
	expired, err := st.ExpireAsks(ctx, now)
	if err != nil || len(expired) != 1 || expired[0].AskID != "x2" {
		t.Errorf("expired = %+v, %v", expired, err)
	}
}
