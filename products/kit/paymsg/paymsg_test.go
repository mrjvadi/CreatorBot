package paymsg_test

import (
	"context"
	"errors"
	"testing"
	"testing/fstest"

	"github.com/mrjvadi/platform-sdk-go/tg"

	"github.com/mrjvadi/products/kit/paymsg"
	"github.com/mrjvadi/products/kit/pgstore"
	"github.com/mrjvadi/products/kit/pgstore/testdb"
)

const schema = `
do $$ begin if not exists (select 1 from pg_roles where rolname = 'pmtest_app') then create role pmtest_app nologin; end if; end $$;
create or replace function pmtest_current_instance() returns text language sql stable as $$ select nullif(current_setting('pmtest.instance', true), '') $$;
create table payment_messages (instance_id text not null default pmtest_current_instance(),
  payment_id bigint not null, chat_id bigint not null, message_id bigint not null,
  role text not null check (role in ('user','admin')), media boolean not null default false,
  created_at timestamptz not null default now(), primary key (instance_id, payment_id, chat_id, message_id));
alter table payment_messages enable row level security;
alter table payment_messages force row level security;
create policy t on payment_messages using (instance_id = pmtest_current_instance()) with check (instance_id = pmtest_current_instance());
grant select, insert on payment_messages to pmtest_app;`

type editor struct {
	texts, captions map[int64]string
	fail            map[int64]bool
	kbs             int
}

func (e *editor) EditMessageText(_ context.Context, _, id int64, text string, kb *tg.InlineKeyboardMarkup) error {
	if e.fail[id] {
		return errors.New("message to edit not found")
	}
	if kb != nil && len(kb.InlineKeyboard) == 0 {
		e.kbs++
	}
	e.texts[id] = text
	return nil
}

func (e *editor) EditMessageCaption(_ context.Context, _, id int64, c string, kb *tg.InlineKeyboardMarkup) error {
	if kb != nil && len(kb.InlineKeyboard) == 0 {
		e.kbs++
	}
	e.captions[id] = c
	return nil
}

func TestADecisionEditsThePayersAndEveryAdminsMessageEvenWhenOneCannotBeEdited(t *testing.T) {
	ctx := context.Background()
	db := testdb.New(t, testdb.Spec{Product: "pmtest", EnvOwner: "KIT_MIGRATE_TEST_DSN", AppRole: "pmtest_app",
		FS: fstest.MapFS{"0001_messages.sql": {Data: []byte(schema)}}})
	pool, err := pgstore.Open(ctx, db.AppDSN, pgstore.Tenant{Setting: "pmtest.instance", IdentityFunc: "pmtest_current_instance()", ID: "i", MaxConns: 2})
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	for _, m := range []paymsg.Message{
		{ChatID: 1, MessageID: 10, Role: paymsg.RoleUser},
		{ChatID: 1, MessageID: 10, Role: paymsg.RoleUser}, // twice: a no-op
		{ChatID: 2, MessageID: 20, Role: paymsg.RoleAdmin, Media: true},
		{ChatID: 3, MessageID: 30, Role: paymsg.RoleAdmin},
	} {
		if err := paymsg.Record(ctx, pool, 5, m); err != nil {
			t.Fatal(err)
		}
	}
	msgs, err := paymsg.List(ctx, pool, 5)
	if err != nil || len(msgs) != 3 {
		t.Fatalf("%+v %v", msgs, err)
	}
	ed := &editor{texts: map[int64]string{}, captions: map[int64]string{}, fail: map[int64]bool{10: true}}
	paymsg.EditAll(ctx, ed, msgs, func(m paymsg.Message) string { return "decided:" + m.Role }, nil)
	if ed.captions[20] != "decided:admin" || ed.texts[30] != "decided:admin" || ed.kbs != 2 {
		t.Fatalf("captions=%v texts=%v buttons removed=%d", ed.captions, ed.texts, ed.kbs)
	}
}
