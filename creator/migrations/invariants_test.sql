-- invariants_test.sql — proves the database refuses the states that would let
-- a customer pay for nothing, or hold something they did not pay for.
--
--   psql -d creator -v ON_ERROR_STOP=1 -f migrations/invariants_test.sql

\set ON_ERROR_STOP on
\set QUIET on

create or replace function must_fail(stmt text, what text)
returns void language plpgsql as $$
begin
    begin
        execute stmt;
        raise exception 'INVARIANT NOT ENFORCED: % was accepted', what;
    exception
        when check_violation or not_null_violation or unique_violation
          or foreign_key_violation or raise_exception then
            raise notice 'ok — refused: %', what;
    end;
end $$;

-- ── fixture ───────────────────────────────────────────────────────────────

insert into products (id, slug, title) values
    ('prod_up', 'uploader-bot', 'Uploader'),
    ('prod_vpn', 'vpn-bot', 'VPN');

insert into product_versions (id, product_id, version, artifact_ref, released) values
    ('ver_up_1',  'prod_up',  '1.0.0', 'registry/uploader@sha256:aaa', true),
    ('ver_vpn_1', 'prod_vpn', '1.0.0', 'registry/vpn@sha256:bbb',      true);

insert into plans (id, product_id, version_id, title, price_minor, price_asset,
                   term_days, renewable, grace_period_days) values
    ('plan_up_m', 'prod_up', 'ver_up_1', 'Monthly', 5000000000, 'TON', 30, true, 3);

insert into servers (id, region, capacity, memory_free_mb, last_seen) values
    ('srv_a', 'eu', 10, 8192, now());

insert into subscriptions (id, user_id, plan_id, version_id, started_at, expires_at, grace_until) values
    ('sub_1', 'user_1', 'plan_up_m', 'ver_up_1', now(), now() + interval '30 days', now() + interval '33 days');

-- ── catalogue ─────────────────────────────────────────────────────────────

select must_fail($$
    insert into plans (id, product_id, version_id, title, price_minor, price_asset, term_days)
        values ('plan_free', 'prod_up', 'ver_up_1', 'Free', 0, 'TON', 30);
$$, 'a plan priced at zero');

select must_fail($$
    insert into plans (id, product_id, version_id, title, price_minor, price_asset, term_days)
        values ('plan_neg', 'prod_up', 'ver_up_1', 'Negative', -5000000000, 'TON', 30);
$$, 'a plan priced below zero');

select must_fail($$
    insert into plans (id, product_id, version_id, title, price_minor, price_asset, term_days)
        values ('plan_bare', 'prod_up', 'ver_up_1', 'Bare', 5000000000, '', 30);
$$, 'a price with no asset');

select must_fail($$
    insert into plans (id, product_id, version_id, title, price_minor, price_asset, term_days)
        values ('plan_noterm', 'prod_up', 'ver_up_1', 'No term', 5000000000, 'TON', 0);
$$, 'a plan with no term');

select must_fail($$
    insert into plans (id, product_id, version_id, title, price_minor, price_asset, term_days)
        values ('plan_crossed', 'prod_up', 'ver_vpn_1', 'Crossed', 5000000000, 'TON', 30);
$$, 'a plan selling another product''s version');

select must_fail($$
    update plans set price_minor = 9000000000 where id = 'plan_up_m';
$$, 'editing a published price in place');

select must_fail($$
    insert into products (id, slug, title) values ('prod_x', 'Uploader Bot', 'X');
$$, 'a product slug with spaces and capitals');

select must_fail($$
    insert into product_versions (id, product_id, version, artifact_ref)
        values ('ver_x', 'prod_up', '2.0.0', '');
$$, 'a version with no artifact — creator sells a pinned build, not a moving tag');

-- ── subscriptions ─────────────────────────────────────────────────────────

select must_fail($$
    insert into subscriptions (id, user_id, plan_id, version_id, started_at, expires_at, grace_until)
        values ('sub_bad', 'user_2', 'plan_up_m', 'ver_up_1',
                now(), now() - interval '1 day', now());
$$, 'a term that runs backwards');

select must_fail($$
    insert into subscriptions (id, user_id, plan_id, version_id, started_at, expires_at, grace_until)
        values ('sub_bad2', 'user_2', 'plan_up_m', 'ver_up_1',
                now(), now() + interval '30 days', now() + interval '10 days');
$$, 'a grace period ending before the term does');

-- ── purchases: the state and its fields must arrive together ──────────────

select must_fail($$
    insert into purchases (id, user_id, plan_id, version_id, price_minor, price_asset, state, instance_id)
        values ('pur_x', 'user_2', 'plan_up_m', 'ver_up_1', 5000000000, 'TON', 'completed', 'inst_x');
$$, 'a completed purchase with no subscription — a customer who paid and holds nothing');

select must_fail($$
    insert into purchases (id, user_id, plan_id, version_id, price_minor, price_asset, state)
        values ('pur_y', 'user_2', 'plan_up_m', 'ver_up_1', 5000000000, 'TON', 'provisioning');
$$, 'a provisioning purchase with no instance');

select must_fail($$
    insert into purchases (id, user_id, plan_id, version_id, price_minor, price_asset, state, subscription_id)
        values ('pur_z', 'user_2', 'plan_up_m', 'ver_up_1', 5000000000, 'TON', 'held', 'sub_1');
$$, 'an unfinished purchase already holding a subscription');

select must_fail($$
    insert into purchases (id, user_id, plan_id, version_id, price_minor, price_asset, state)
        values ('pur_w', 'user_2', 'plan_up_m', 'ver_up_1', 5000000000, 'TON', 'failed');
$$, 'a failed purchase that does not say why');

select must_fail($$
    insert into purchases (id, user_id, plan_id, version_id, price_minor, price_asset, state) values
        ('pur_1', 'user_3', 'plan_up_m', 'ver_up_1', 5000000000, 'TON', 'held'),
        ('pur_2', 'user_3', 'plan_up_m', 'ver_up_1', 5000000000, 'TON', 'requested');
$$, 'two live purchases of the same plan by the same user — a double-tap opening two holds');

-- ── instances ─────────────────────────────────────────────────────────────

select must_fail($$
    insert into instances (id, subscription_id, product_id, version_id, server_id)
        values ('inst_ghost', 'sub_1', 'prod_up', 'ver_up_1', 'srv_nonexistent');
$$, 'an instance placed on a server that does not exist');

select must_fail($$
    insert into instances (id, subscription_id, product_id, version_id, observed, observed_at)
        values ('inst_t', 'sub_1', 'prod_up', 'ver_up_1', 'running', null);
$$, 'an observation with no time');

select must_fail($$
    insert into instances (id, subscription_id, product_id, version_id) values
        ('inst_a', 'sub_1', 'prod_up', 'ver_up_1'),
        ('inst_b', 'sub_1', 'prod_up', 'ver_up_1');
$$, 'two live instances for one subscription — two containers billed as one');

-- ── what must still succeed ───────────────────────────────────────────────

do $$
declare
    stuck int;
    used bigint;
    capacity bigint;
begin
    -- A purchase runs its course.
    insert into purchases (id, user_id, plan_id, version_id, price_minor, price_asset, state)
        values ('pur_ok', 'user_9', 'plan_up_m', 'ver_up_1', 5000000000, 'TON', 'requested');
    update purchases set state = 'held' where id = 'pur_ok';
    insert into instances (id, subscription_id, product_id, version_id, server_id, observed, observed_at)
        values ('inst_ok', 'sub_1', 'prod_up', 'ver_up_1', 'srv_a', 'running', now());
    update purchases set state = 'provisioning', instance_id = 'inst_ok', server_id = 'srv_a' where id = 'pur_ok';
    update purchases set state = 'completed', subscription_id = 'sub_1' where id = 'pur_ok';

    -- Archiving a plan is allowed; only its price and term are frozen.
    update plans set archived = true where id = 'plan_up_m';
    update plans set archived = false where id = 'plan_up_m';

    -- Nothing is stuck.
    select count(*) into stuck from stuck_purchases(interval '10 minutes');
    if stuck <> 0 then
        raise exception '% purchase(s) unexpectedly stuck', stuck;
    end if;

    -- The fleet reports one used slot out of ten.
    select f.used, f.capacity into used, capacity from fleet_utilisation(interval '2 minutes') f;
    if used <> 1 or capacity <> 10 then
        raise exception 'fleet utilisation = %/%, want 1/10', used, capacity;
    end if;

    raise notice 'ok — a purchase completed, a plan archived and unarchived, fleet reports 1/10';
end $$;

-- ── domains (0007) ────────────────────────────────────────────────────────

insert into instance_domains (host, instance_id, kind, state, canonical)
    values ('abc.examplebots.com', 'inst_ok', 'default', 'active', true);
insert into instance_domains (host, instance_id, kind, state, txt_value)
    values ('vpn.customer.com', 'inst_ok', 'custom', 'pending', 'pv1-x');

select must_fail($$insert into instance_domains (host, instance_id, kind, state, txt_value)
    values ('vpn.customer.com', 'inst_ok', 'custom', 'pending', 'pv1-y')$$,
    'a host live twice');
select must_fail($$insert into instance_domains (host, instance_id, kind, state, txt_value)
    values ('Mixed.Customer.com', 'inst_ok', 'custom', 'pending', 'pv1-y')$$,
    'a host that is not lowercase');
select must_fail($$insert into instance_domains (host, instance_id, kind, state, txt_value)
    values ('*.customer.com', 'inst_ok', 'custom', 'pending', 'pv1-y')$$,
    'a wildcard host');
select must_fail($$insert into instance_domains (host, instance_id, kind, state, txt_value)
    values ('customer.com.', 'inst_ok', 'custom', 'pending', 'pv1-y')$$,
    'a host with a trailing dot');
select must_fail($$insert into instance_domains (host, instance_id, kind, state)
    values ('notoken.customer.com', 'inst_ok', 'custom', 'pending')$$,
    'a custom host with no token');
select must_fail($$insert into instance_domains (host, instance_id, kind, state)
    values ('second.examplebots.com', 'inst_ok', 'default', 'active')$$,
    'a second default host for an instance');
select must_fail($$insert into instance_domains (host, instance_id, kind, state)
    values ('pending.examplebots.com', 'inst_ok', 'default', 'pending')$$,
    'a default host that is not active');
select must_fail($$insert into instance_domains (host, instance_id, kind, state, txt_value, canonical)
    values ('two.customer.com', 'inst_ok', 'custom', 'active', 'pv1-z', true)$$,
    'a second canonical host for an instance');
select must_fail($$update instance_domains set canonical = true where host = 'vpn.customer.com'$$,
    'a pending host being canonical');
select must_fail($$update instance_domains set state = 'dangling' where host = 'vpn.customer.com'$$,
    'dangling with no dangling_since');
select must_fail($$update instance_domains set dangling_since = now() where host = 'vpn.customer.com'$$,
    'dangling_since on a host that is not dangling');
select must_fail($$update instance_domains set state = 'bogus' where host = 'vpn.customer.com'$$,
    'an unknown state');
select must_fail($$insert into instance_domains (host, instance_id, kind, state, txt_value)
    values ('orphan.customer.com', 'no_such_instance', 'custom', 'pending', 'pv1-z')$$,
    'a host on an instance that does not exist');
select must_fail($$update instances set reconfigure_acked = 5 where id = 'inst_ok'$$,
    'acknowledging a reconfigure that was never asked for');

do $$
begin
    -- A removed host frees its name for anyone, and the history stays.
    update instance_domains set state = 'removed' where host = 'vpn.customer.com';
    insert into instance_domains (host, instance_id, kind, state, txt_value)
        values ('vpn.customer.com', 'inst_ok', 'custom', 'pending', 'pv1-again');
    if (select count(*) from instance_domains where host = 'vpn.customer.com') <> 2 then
        raise exception 'the removed row was not kept';
    end if;
    raise notice 'ok — a removed host can be added again, history kept';
end $$;

-- ── domain preference and plan limit (0008) ───────────────────────────────

update instance_domains set preferred = true where host = 'abc.examplebots.com';
select must_fail($$update instance_domains set preferred = true where host = 'vpn.customer.com' and state = 'pending'$$,
    'a second preferred host for an instance');
select must_fail($$update instance_domains set preferred = true
    where host = 'vpn.customer.com' and state = 'removed'$$,
    'a removed host being preferred');
select must_fail($$update plans set max_domains = -1 where id = 'plan_up_m'$$,
    'a negative domain limit');

do $$
begin
    update plans set max_domains = 0 where id = 'plan_up_m';
    update plans set max_domains = null where id = 'plan_up_m';
    update instance_domains set preferred = false where host = 'abc.examplebots.com';
    update instance_domains set preferred = true
        where host = 'vpn.customer.com' and state = 'pending';
    if (select count(*) from instance_domains where instance_id = 'inst_ok' and preferred) <> 1 then
        raise exception 'the preference did not move';
    end if;
    raise notice 'ok — one preferred host moves; max_domains is 0, a number or null';
end $$;

-- ── top-ups and TON deposits (0009–0011) ──────────────────────────────────

insert into topups (id, user_id, amount_minor, amount_asset, method, memo) overriding system value values
    (9001, 'user_1', 1000000000, 'TON', 'ton', 'TP-3f2b8c1e-5d4a-4e6f-9a7b-0c1d2e3f4a5b');

select must_fail($$insert into topups (user_id, amount_minor, amount_asset, method, memo)
    values ('user_1', 1, 'TON', 'ton', 'TP-3f2b8c1e-5d4a-4e6f-9a7b-0c1d2e3f4a5b')$$,
    'two top-ups with the same memo');
select must_fail($$insert into topups (user_id, amount_minor, amount_asset, method, memo)
    values ('user_1', 1, 'TON', 'ton', 'TP-17')$$,
    'a memo that is neither TP-<uuid> nor TP-<8 Crockford>');
select must_fail($$insert into topups (user_id, amount_minor, amount_asset, method, memo)
    values ('user_1', 1, 'TON', 'ton', 'tp-7k3q9mxa')$$, 'a lower-case short memo');
select must_fail($$insert into topups (user_id, amount_minor, amount_asset, method, memo)
    values ('user_1', 1, 'TON', 'ton', 'TP-7K3Q9MXI')$$, 'a short memo with a letter outside the alphabet');
insert into topups (user_id, amount_minor, amount_asset, method, memo)
    values ('user_1', 1, 'TON', 'ton', 'TP-7K3Q9MXA');
select must_fail($$insert into topups (user_id, amount_minor, amount_asset, method, memo)
    values ('user_1', 1, 'TON', 'ton', 'TP-7K3Q9MXA')$$, 'two top-ups with the same short memo');
delete from topups where memo = 'TP-7K3Q9MXA';
select must_fail($$insert into topups (user_id, amount_minor, amount_asset, method, memo)
    values ('user_1', 1, 'TON', 'ton', 'tp-3f2b8c1e-5d4a-4e6f-9a7b-0c1d2e3f4a5c')$$,
    'an upper/lower-case-wrong memo prefix');
select must_fail($$update topups set memo = null where id = 9001$$, 'a top-up without a memo');
select must_fail($$update topups set state = 'approved' where id = 9001$$,
    'an approved top-up with no decided_at');
select must_fail($$update topups set state = 'crediting', decided_at = now() where id = 9001$$,
    'a crediting top-up that carries a decision time');
select must_fail($$update topups set decided_at = now() where id = 9001$$,
    'a pending top-up that carries a decision time');

do $$
begin
    update topups set state = 'crediting' where id = 9001;
    update topups set state = 'pending' where id = 9001;
    update topups set state = 'crediting' where id = 9001;
    update topups set state = 'approved', decided_at = now() where id = 9001;
    raise notice 'ok — pending, crediting and approved are reachable with the right decided_at';
end $$;

insert into topups (id, user_id, amount_minor, amount_asset, method) overriding system value values
    (9002, 'user_1', 1000000000, 'TON', 'ton');
do $$
begin
    if (select memo from topups where id = 9002) !~ '^TP-[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$' then
        raise exception 'the default memo is not TP-<uuid>';
    end if;
    raise notice 'ok — an insert without a memo gets a TP-<uuid> default';
end $$;

select must_fail($$insert into ton_deposits (tx_hash, lt, utime, amount_nano, outcome)
    values ('XYZ', 1, 1, 1, 'no_memo')$$, 'a deposit with a malformed transaction hash');
select must_fail($$insert into ton_deposits (tx_hash, lt, utime, amount_nano, outcome)
    values (repeat('a', 64), 1, 1, 1, 'mystery')$$, 'a deposit with an unknown outcome');
select must_fail($$insert into ton_deposits (tx_hash, lt, utime, amount_nano, outcome)
    values (repeat('a', 64), 1, 1, -1, 'no_memo')$$, 'a deposit of negative value');
select must_fail($$insert into ton_deposits (tx_hash, lt, utime, amount_nano, topup_id, outcome)
    values (repeat('a', 64), 1, 1, 1, 424242, 'no_memo')$$, 'a deposit for a top-up that does not exist');
select must_fail($$insert into ton_cursor (account, lt) values ('', 1)$$, 'a cursor with no account');

insert into ton_deposits (tx_hash, lt, utime, amount_nano, topup_id, outcome)
    values (repeat('b', 64), 1, 1, 1, 9002, 'pending_credit');
select must_fail($$insert into ton_deposits (tx_hash, lt, utime, amount_nano, topup_id, outcome)
    values (repeat('c', 64), 2, 1, 1, 9002, 'credited')$$,
    'a second transaction paying the same top-up');
select must_fail($$insert into ton_deposits (tx_hash, lt, utime, amount_nano, outcome)
    values (repeat('b', 64), 3, 1, 1, 'no_memo')$$, 'the same transaction hash twice');
do $$
begin
    insert into ton_deposits (tx_hash, lt, utime, amount_nano, topup_id, outcome)
        values (repeat('d', 64), 4, 1, 1, 9002, 'already_decided'),
               (repeat('e', 64), 5, 1, 1, null, 'no_memo'),
               (repeat('f', 64), 6, 1, 1, null, 'wallet_refused');
    raise notice 'ok — unmatched deposits are recorded freely, only one pays a top-up';
end $$;

-- 0012: the source account of a credit and the reconciliation log.
select must_fail($$update topups set source_account = '' where id = 9002$$, 'an empty source account on a top-up');
select must_fail($$insert into ton_reconciliations (account, status) values ('0:x', 'fine')$$, 'a reconciliation with a status outside the list');
select must_fail($$insert into ton_reconciliations (account, status, shortfall_nano) values ('0:x', 'ok', -1)$$, 'a negative shortfall');
select must_fail($$insert into ton_reconciliations (account, status, tolerance_nano) values ('0:x', 'ok', -1)$$, 'a negative tolerance');
do $$
begin
    update topups set source_account = 'external:ton' where id = 9002;
    insert into ton_reconciliations (account, status, onchain_nano, credited_nano) values ('0:x', 'shortfall', 1, 2);
    raise notice 'ok — a source account and a reconciliation run are recorded';
end $$;

-- 0013: one Telegram bot, one live instance; 0014: one notice per point.
insert into subscriptions (id, user_id, plan_id, version_id, started_at, expires_at, grace_until) values
    ('sub_bot1', 'user_b1', 'plan_up_m', 'ver_up_1', now(), now() + interval '30 days', now() + interval '33 days'),
    ('sub_bot2', 'user_b2', 'plan_up_m', 'ver_up_1', now(), now() + interval '30 days', now() + interval '33 days');
insert into instances (id, subscription_id, product_id, version_id, username)
    values ('inst_bot1', 'sub_bot1', 'prod_up', 'ver_up_1', 'MyFilesBot');
select must_fail($$
    insert into instances (id, subscription_id, product_id, version_id, username)
        values ('inst_bot2', 'sub_bot2', 'prod_up', 'ver_up_1', 'myfilesbot');
$$, 'the same Telegram bot (any case) in two live instances');
do $$
begin
    update instances set desired = 'removed' where id = 'inst_bot1';
    insert into instances (id, subscription_id, product_id, version_id, username)
        values ('inst_bot2', 'sub_bot2', 'prod_up', 'ver_up_1', 'myfilesbot');
    raise notice 'ok — a removed instance frees its bot';
end $$;
insert into purchases (id, user_id, plan_id, version_id, price_minor, price_asset, state, username)
    values ('pur_n1', 'user_n1', 'plan_up_m', 'ver_up_1', 5000000000, 'TON', 'held', 'NewBot');
select must_fail($$
    insert into purchases (id, user_id, plan_id, version_id, price_minor, price_asset, state, username)
        values ('pur_n2', 'user_n2', 'plan_up_m', 'ver_up_1', 5000000000, 'TON', 'requested', 'newbot');
$$, 'two purchases in flight for the same Telegram bot');
do $$
begin
    update purchases set state = 'refused', failure = 'x' where id = 'pur_n1';
    insert into purchases (id, user_id, plan_id, version_id, price_minor, price_asset, state, username)
        values ('pur_n2', 'user_n2', 'plan_up_m', 'ver_up_1', 5000000000, 'TON', 'requested', 'newbot');
    raise notice 'ok — a refused purchase frees its bot for a retry';
end $$;
insert into instance_notices (instance_id, kind, expires_at, claimed_at)
    values ('inst_bot2', 'd7', now(), now());
select must_fail($$
    insert into instance_notices (instance_id, kind, expires_at, claimed_at)
        select instance_id, kind, expires_at, now() from instance_notices limit 1;
$$, 'a second claim of the same notice point');
select must_fail($$
    insert into instance_notices (instance_id, kind, expires_at, claimed_at)
        values ('inst_bot2', 'd5', now(), now());
$$, 'a notice point that does not exist');
select must_fail($$
    update instance_notices set sent_at = now(), gave_up_at = now();
$$, 'a notice both sent and given up');

-- 0017: version upgrades. An upgrade is a rollout of items; nothing about one
-- may be half-written, and a release that migrates the shared schema cannot be
-- sold before the migration ran.
-- (ver_up_2 is a security release: since 0018 only a security release may be
-- the target of a fleet rollout.)
insert into product_versions (id, product_id, version, artifact_ref, released, security, created_at)
    values ('ver_up_2', 'prod_up', '1.1.0', 'registry/uploader@sha256:ccc', true, true, now() + interval '1 hour');
insert into rollouts (id, key, kind, product_id, from_version_id, to_version_id, created_by)
    values ('ro_1', 'fleet:k1', 'fleet', 'prod_up', 'ver_up_1', 'ver_up_2', 'op1');

select must_fail($$
    insert into rollouts (id, key, kind, product_id, from_version_id, to_version_id, created_by)
        values ('ro_x', 'k', 'sideways', 'prod_up', 'ver_up_1', 'ver_up_2', 'op1');
$$, 'a rollout of a kind that does not exist');
select must_fail($$
    insert into rollouts (id, key, kind, product_id, from_version_id, to_version_id, created_by, batch_size)
        values ('ro_x', 'k', 'fleet', 'prod_vpn', 'ver_vpn_1', 'ver_up_2', 'op1', 0);
$$, 'a batch of zero');
select must_fail($$
    insert into rollouts (id, key, kind, product_id, from_version_id, to_version_id, created_by, batch_size)
        values ('ro_x', 'k', 'single', 'prod_up', 'ver_up_1', 'ver_up_2', 'op1', 51);
$$, 'a batch above fifty');
select must_fail($$
    insert into rollouts (id, key, kind, product_id, from_version_id, to_version_id, created_by)
        values ('ro_x', 'fleet:k1', 'single', 'prod_up', 'ver_up_1', 'ver_up_2', 'op1');
$$, 'a second rollout under the same key — a repeated form making two');
select must_fail($$
    insert into rollouts (id, key, kind, product_id, from_version_id, to_version_id, created_by)
        values ('ro_x', 'fleet:k2', 'fleet', 'prod_up', 'ver_up_1', 'ver_up_2', 'op1');
$$, 'two open fleet rollouts of one product');
select must_fail($$
    insert into rollouts (id, key, kind, product_id, from_version_id, to_version_id, created_by)
        values ('ro_x', 'single:k', 'single', 'prod_up', 'ver_up_2', 'ver_up_2', 'op1');
$$, 'a rollout from a release to itself');
select must_fail($$
    insert into rollouts (id, key, kind, product_id, to_version_id, created_by, state)
        values ('ro_x', 'single:k', 'single', 'prod_up', 'ver_up_2', 'op1', 'paused');
$$, 'a paused rollout that does not say why');
select must_fail($$
    insert into rollouts (id, key, kind, product_id, to_version_id, created_by, state)
        values ('ro_x', 'single:k', 'single', 'prod_up', 'ver_up_2', 'op1', 'completed');
$$, 'a finished rollout with no finish time');
select must_fail($$
    insert into rollouts (id, key, kind, product_id, to_version_id, created_by)
        values ('ro_x', 'single:k', 'single', 'prod_up', 'ver_up_2', '');
$$, 'a rollout nobody started');

do $$
begin
    -- One fleet open; single / renewal / rollback ones are free of that limit.
    insert into rollouts (id, key, kind, product_id, from_version_id, to_version_id, created_by)
        values ('ro_s1', 'single:a', 'single', 'prod_up', 'ver_up_1', 'ver_up_2', 'op1'),
               ('ro_s2', 'renewal:a', 'renewal', 'prod_up', 'ver_up_1', 'ver_up_2', 'renewal');
    -- A finished fleet rollout frees the product for the next.
    update rollouts set state = 'aborted', finished_at = now() where id = 'ro_1';
    insert into rollouts (id, key, kind, product_id, from_version_id, to_version_id, created_by)
        values ('ro_2', 'fleet:k2', 'fleet', 'prod_up', 'ver_up_1', 'ver_up_2', 'op1');
    raise notice 'ok — single/renewal rollouts coexist with a fleet one; an ended fleet rollout frees the product';
end $$;

select must_fail($$
    insert into rollout_items (id, rollout_id, instance_id, from_version_id, to_version_id, state)
        values ('it_x', 'ro_s1', 'inst_ok', 'ver_up_1', 'ver_up_2', 'upgrading');
$$, 'an upgrading item with no command key and no start time — the claim-before-send record');
select must_fail($$
    insert into rollout_items (id, rollout_id, instance_id, from_version_id, to_version_id, state)
        values ('it_x', 'ro_s1', 'inst_ok', 'ver_up_1', 'ver_up_2', 'done');
$$, 'a finished item with no finish time');
select must_fail($$
    insert into rollout_items (id, rollout_id, instance_id, from_version_id, to_version_id, state, finished_at)
        values ('it_x', 'ro_s1', 'inst_ok', 'ver_up_1', 'ver_up_2', 'pending', now());
$$, 'a pending item with a finish time');
select must_fail($$
    insert into rollout_items (id, rollout_id, instance_id, from_version_id, to_version_id, state)
        values ('it_x', 'ro_s1', 'inst_nobody', 'ver_up_1', 'ver_up_2', 'pending');
$$, 'an item for an instance that does not exist');

insert into rollout_items (id, rollout_id, instance_id, from_version_id, to_version_id, state, agent_key, started_at)
    values ('it_1', 'ro_s1', 'inst_ok', 'ver_up_1', 'ver_up_2', 'upgrading', 'up:it_1', now());
select must_fail($$
    insert into rollout_items (id, rollout_id, instance_id, from_version_id, to_version_id, state, agent_key, started_at)
        values ('it_2', 'ro_s2', 'inst_ok', 'ver_up_1', 'ver_up_2', 'upgrading', 'up:it_2', now());
$$, 'two upgrades of one instance in flight at once');
select must_fail($$
    insert into rollout_items (id, rollout_id, instance_id, from_version_id, to_version_id)
        values ('it_3', 'ro_s1', 'inst_ok', 'ver_up_1', 'ver_up_2');
$$, 'the same instance twice in one rollout');
do $$
begin
    -- The one in flight ends; the next may begin.
    update rollout_items set state = 'done', finished_at = now() where id = 'it_1';
    insert into rollout_items (id, rollout_id, instance_id, from_version_id, to_version_id, state, agent_key, started_at)
        values ('it_2', 'ro_s2', 'inst_ok', 'ver_up_2', 'ver_up_1', 'upgrading', 'up:it_2', now());
    raise notice 'ok — an instance can be upgraded again once the last upgrade ended';
end $$;

-- migration jobs
select must_fail($$
    insert into version_migrations (version_id, server_id, key, state) values ('ver_up_2', 'srv_a', 'mig:1', 'succeeded');
$$, 'a succeeded migration with no finish time');
select must_fail($$
    insert into version_migrations (version_id, server_id, key, state, finished_at) values ('ver_up_2', 'srv_a', 'mig:1', 'failed', now());
$$, 'a failed migration that does not say why');
select must_fail($$
    insert into version_migrations (version_id, server_id, key, state) values ('ver_up_2', 'srv_nowhere', 'mig:1', 'pending');
$$, 'a migration on a server that does not exist');
insert into version_migrations (version_id, server_id, key, state) values ('ver_up_2', 'srv_a', 'mig:ver_up_2:srv_a:1', 'pending');
select must_fail($$
    insert into version_migrations (version_id, server_id, key, state) values ('ver_up_2', 'srv_a', 'mig:other', 'pending');
$$, 'two migrations of one release on one server');
select must_fail($$
    insert into version_migrations (version_id, server_id, key, state) values ('ver_up_1', 'srv_a', 'mig:ver_up_2:srv_a:1', 'pending');
$$, 'two jobs sharing a command key');

-- upgrade notices
insert into upgrade_notices (item_id, claimed_at) values ('it_1', now());
select must_fail($$
    insert into upgrade_notices (item_id, claimed_at) values ('it_1', now());
$$, 'a second notice for the same upgrade');
select must_fail($$
    update upgrade_notices set sent_at = now(), gave_up_at = now();
$$, 'an upgrade notice both sent and given up');
select must_fail($$
    insert into upgrade_notices (item_id, claimed_at) values ('it_nobody', now());
$$, 'a notice for an upgrade that does not exist');

-- the release gate: a product that migrates the shared schema
update products set migrates = true where id = 'prod_up';
select must_fail($$
    insert into product_versions (id, product_id, version, artifact_ref, released)
        values ('ver_up_3', 'prod_up', '1.2.0', 'registry/uploader@sha256:ddd', true);
$$, 'releasing a version whose migration has not run on a server that hosts the product');
insert into product_versions (id, product_id, version, artifact_ref, released)
    values ('ver_up_3', 'prod_up', '1.2.0', 'registry/uploader@sha256:ddd', false);
select must_fail($$
    update product_versions set released = true where id = 'ver_up_3';
$$, 'marking an unprepared version released');
select must_fail($$
    update plans set version_id = 'ver_up_3' where id = 'plan_up_m';
$$, 'pointing a plan at an unprepared version');
do $$
begin
    -- Prepared on every server that hosts the product: both doors open.
    insert into version_migrations (version_id, server_id, key, state, finished_at)
        select 'ver_up_3', server_id, 'mig:ver_up_3:' || server_id || ':1', 'succeeded', now()
          from instances where product_id = 'prod_up' and desired <> 'removed' and server_id is not null
         group by server_id;
    update product_versions set released = true where id = 'ver_up_3';
    update plans set version_id = 'ver_up_3' where id = 'plan_up_m';
    update plans set version_id = 'ver_up_1' where id = 'plan_up_m';
    raise notice 'ok — a prepared release can be released and linked; a product that does not migrate is never gated';
end $$;
update products set migrates = false where id = 'prod_up';

-- 0018: customer-chosen versions (UPGRADE-CHOICE.md)
do $$
declare floor_id text;
begin
    -- Releasing stamps a time; a security release raised the floor to ver_up_2.
    if (select released_at from product_versions where id = 'ver_up_2') is null then
        raise exception 'INVARIANT NOT ENFORCED: a released version has no release time';
    end if;
    select security_floor_version_id into floor_id from products where id = 'prod_up';
    if floor_id is distinct from 'ver_up_2' then
        raise exception 'INVARIANT NOT ENFORCED: releasing a security version did not set the floor (got %)', floor_id;
    end if;
    -- A security release created EARLIER than the floor never lowers it.
    insert into product_versions (id, product_id, version, artifact_ref, released, security, created_at)
        values ('ver_up_oldsec', 'prod_up', '0.9.0', 'registry/uploader@sha256:old', true, true, now() - interval '1 day');
    select security_floor_version_id into floor_id from products where id = 'prod_up';
    if floor_id is distinct from 'ver_up_2' then
        raise exception 'INVARIANT NOT ENFORCED: an older security release lowered the floor (got %)', floor_id;
    end if;
    -- A draft security release does not touch it; releasing it does.
    insert into product_versions (id, product_id, version, artifact_ref, released, security, created_at)
        values ('ver_up_sec2', 'prod_up', '1.3.0', 'registry/uploader@sha256:sec2', false, true, now() + interval '2 hours');
    select security_floor_version_id into floor_id from products where id = 'prod_up';
    if floor_id is distinct from 'ver_up_2' then
        raise exception 'INVARIANT NOT ENFORCED: a draft moved the floor (got %)', floor_id;
    end if;
    update product_versions set released = true where id = 'ver_up_sec2';
    select security_floor_version_id into floor_id from products where id = 'prod_up';
    if floor_id is distinct from 'ver_up_sec2' then
        raise exception 'INVARIANT NOT ENFORCED: releasing a newer security version did not move the floor (got %)', floor_id;
    end if;
    raise notice 'ok — the security floor only moves forward, on release';
end $$;
select must_fail($$
    update products set security_floor_version_id = 'ver_vpn_1' where id = 'prod_up';
$$, 'a security floor that is another product''s version');
select must_fail($$
    update product_versions set released_at = null where id = 'ver_up_2';
$$, 'a released version with no release time');
select must_fail($$
    update product_versions set notes = repeat('x', 2001) where id = 'ver_up_2';
$$, 'release notes of two thousand characters and one');
select must_fail($$
    insert into rollouts (id, key, kind, product_id, from_version_id, to_version_id, created_by, state, finished_at)
        values ('ro_nsec', 'fleet:nonsec', 'fleet', 'prod_up', 'ver_up_1', 'ver_up_3', 'op1', 'aborted', now());
$$, 'a fleet rollout of a release that is not a security release');
select must_fail($$
    insert into rollouts (id, key, kind, product_id, from_version_id, to_version_id, created_by)
        values ('ro_cu', 'customer:a', 'customer', 'prod_up', 'ver_up_2', 'ver_up_1', 'op1');
$$, 'a customer rollout not made by a person');
do $$
begin
    insert into rollouts (id, key, kind, product_id, from_version_id, to_version_id, created_by, allow_downgrade)
        values ('ro_cu', 'customer:b', 'customer', 'prod_up', 'ver_up_2', 'ver_up_1', 'user:1', true);
    -- A non-fleet kind may target a non-security release.
    insert into rollouts (id, key, kind, product_id, from_version_id, to_version_id, created_by)
        values ('ro_cu2', 'customer:c', 'customer', 'prod_up', 'ver_up_1', 'ver_up_3', 'user:1');
    raise notice 'ok — a customer rollout is a person''s, and may move to any release';
end $$;
insert into version_notices (user_id, version_id, claimed_at) values ('user:1', 'ver_up_3', now());
select must_fail($$
    insert into version_notices (user_id, version_id, claimed_at) values ('user:1', 'ver_up_3', now());
$$, 'telling one person about one release twice');
select must_fail($$
    update version_notices set sent_at = now(), gave_up_at = now();
$$, 'a release notice both sent and given up');
select must_fail($$
    insert into version_notices (user_id, version_id, claimed_at) values ('user:2', 'ver_nowhere', now());
$$, 'a release notice for a release that does not exist');
select must_fail($$
    update upgrade_notices set kind = 'gossip';
$$, 'an upgrade notice of a kind that does not exist');

-- 0023: a token change is one at a time, and its secret does not outlive it.
insert into purchases (id, user_id, plan_id, version_id, price_minor, price_asset, state, failure, username, instance_id)
    values ('pur_ts1', 'user_b2', 'plan_up_m', 'ver_up_1', 5000000000, 'TON', 'refused', 'x', 'myfilesbot', 'inst_bot2');
insert into token_swaps (id, instance_id, purchase_id, user_id, from_username, to_username, server_id, artifact_ref, version, new_settings_enc)
    values ('ts_1', 'inst_bot2', 'pur_ts1', 'user_b2', 'myfilesbot', 'brandnewbot', 'srv_a', 'registry/uploader@sha256:aaa', '1.0.0', '\x01');
select must_fail($$
    insert into token_swaps (id, instance_id, purchase_id, user_id, from_username, to_username, server_id, artifact_ref, version, new_settings_enc)
        values ('ts_2', 'inst_bot2', 'pur_ts1', 'user_b2', 'myfilesbot', 'another', 'srv_a', 'registry/uploader@sha256:aaa', '1.0.0', '\x01');
$$, 'two token changes of one bot at the same time');
select must_fail($$
    insert into token_swaps (id, instance_id, purchase_id, user_id, from_username, to_username, server_id, artifact_ref, version, new_settings_enc)
        values ('ts_3', 'inst_bot2', 'pur_ts1', 'user_b2', 'x', 'BrandNewBot', 'srv_a', 'registry/uploader@sha256:aaa', '1.0.0', '\x01');
$$, 'two token changes aimed at the same new bot (any case)');
select must_fail($$
    update token_swaps set state = 'rolled_back', finished_at = now() where id = 'ts_1';
$$, 'a finished token change that still holds the sealed new token');
select must_fail($$
    update token_swaps set new_settings_enc = null where id = 'ts_1';
$$, 'a running token change with no settings to send');
select must_fail($$
    update token_swaps set state = 'done', new_settings_enc = null where id = 'ts_1';
$$, 'a finished token change with no end time');
select must_fail($$
    update token_swaps set state = 'on_fire' where id = 'ts_1';
$$, 'a token change in a state that does not exist');
do $$
begin
    update token_swaps set state = 'rolled_back', new_settings_enc = null, finished_at = now() where id = 'ts_1';
    insert into token_swaps (id, instance_id, purchase_id, user_id, from_username, to_username, server_id, artifact_ref, version, new_settings_enc)
        values ('ts_4', 'inst_bot2', 'pur_ts1', 'user_b2', 'myfilesbot', 'brandnewbot', 'srv_a', 'registry/uploader@sha256:aaa', '1.0.0', '\x02');
    raise notice 'ok — a finished change erases its token and frees the bot for another try';
end $$;

-- 0024: every instance has its own random public id, and it never changes.
do $$
declare n int; d int;
begin
    select count(*), count(distinct public_id) into n, d from instances;
    if n = 0 or n <> d then raise exception 'instances do not all have distinct public ids'; end if;
    raise notice 'ok — every instance has its own public id';
end $$;
select must_fail($$
    update instances set public_id = gen_random_uuid() where id = 'inst_bot2';
$$, 'changing an instance''s public id');
select must_fail($$
    update instances set public_id = (select public_id from instances where id <> 'inst_bot2' limit 1) where id = 'inst_bot2';
$$, 'giving two instances the same public id');
select must_fail($$
    insert into instances (id, subscription_id, product_id, version_id, public_id)
        select 'inst_dup', subscription_id, product_id, version_id, public_id from instances where id = 'inst_bot2';
$$, 'inserting an instance with an existing public id');

-- 0026: tags are clean words.
select must_fail($$ update servers set tags = array['free', ''] where id = 'srv_a'; $$, 'a server with an empty tag');
select must_fail($$ update plans set server_tags = array['']::text[] where id = 'plan_up_m'; $$, 'a plan with an empty tag');
select must_fail($$ update plans set max_per_user = 0 where id = 'plan_up_m'; $$, 'a per-user limit of zero');

-- 0027: packages.
insert into package_plans (id, title, free, price_minor, price_asset, term_days, max_bots, ram_mb, cpu_millis)
    values ('pp_1', 'Four bots', false, 2000000000, 'TON', 30, 2, 120, 200);
select must_fail($$ insert into package_plans (id, title, free, price_minor, price_asset, term_days, max_bots, ram_mb, cpu_millis)
    values ('pp_x', 'x', false, 0, 'TON', 30, 1, 60, 100); $$, 'a paid package priced at zero');
select must_fail($$ insert into package_plans (id, title, free, price_minor, price_asset, term_days, max_bots, ram_mb, cpu_millis)
    values ('pp_x', 'x', false, 5, 'USD', 30, 1, 60, 100); $$, 'a package priced in anything but TON');
select must_fail($$ insert into package_plans (id, title, free, price_minor, price_asset, term_days, max_bots, ram_mb, cpu_millis)
    values ('pp_x', 'x', true, 5, '-', 30, 1, 60, 100); $$, 'a free package carrying a price');
select must_fail($$ insert into package_plans (id, title, free, price_minor, price_asset, term_days, max_bots, ram_mb, cpu_millis)
    values ('pp_x', 'x', false, 5, 'TON', 30, 0, 60, 100); $$, 'a package with no bots');
select must_fail($$ update package_plans set price_minor = 1 where id = 'pp_1'; $$, 'repricing a published package');
select must_fail($$ update package_plans set max_bots = 9 where id = 'pp_1'; $$, 'raising the limits of a sold package');
select must_fail($$ update package_plans set ram_mb = 9999 where id = 'pp_1'; $$, 'raising the RAM of a sold package');
insert into packages (id, user_id, plan_id, started_at, expires_at, grace_until)
    values ('pk_1', 'user_pk', 'pp_1', now(), now() + interval '30 days', now() + interval '33 days');
select must_fail($$ insert into packages (id, user_id, plan_id, started_at, expires_at, grace_until)
    values ('pk_x', 'u', 'pp_1', now(), now() + interval '30 days', now() + interval '29 days'); $$, 'a package whose grace ends before its term');
select must_fail($$ insert into packages (id, user_id, plan_id, started_at, expires_at, grace_until)
    values ('pk_x', 'u', 'pp_none', now(), now() + interval '30 days', now() + interval '31 days'); $$, 'a package of a plan that does not exist');
select must_fail($$ insert into package_orders (id, user_id, plan_id, state, free, price_minor, price_asset)
    values ('po_x', 'u', 'pp_1', 'completed', false, 5, 'TON'); $$, 'a completed order with no package');
select must_fail($$ insert into package_orders (id, user_id, plan_id, state, free, price_minor, price_asset)
    values ('po_x', 'u', 'pp_1', 'failed', false, 5, 'TON'); $$, 'a failed order that says nothing');
insert into package_orders (id, user_id, plan_id, free, price_minor, price_asset) values ('po_1', 'user_pk', 'pp_1', false, 2000000000, 'TON');
select must_fail($$ insert into package_orders (id, user_id, plan_id, free, price_minor, price_asset)
    values ('po_2', 'user_pk', 'pp_1', false, 2000000000, 'TON'); $$, 'two open orders of one package plan by one user');
select must_fail($$ insert into package_orders (id, user_id, plan_id, kind, free, price_minor, price_asset, package_id)
    values ('po_3', 'user_pk', 'pp_1', 'renewal', false, 2000000000, 'TON', null); $$, 'a renewal that names no package');

-- a package bot's reservation obeys the package (2 bots, 120 MB, 200 millis).
insert into purchases (id, user_id, plan_id, version_id, price_minor, price_asset, free, state, kind, username, package_id, quota_mb, quota_cpu_millis)
    values ('pur_pk1', 'user_pk', 'plan_up_m', 'ver_up_1', 0, '-', true, 'requested', 'new', 'pkbotone', 'pk_1', 60, 100);
select must_fail($$ insert into purchases (id, user_id, plan_id, version_id, price_minor, price_asset, free, state, kind, username, package_id, quota_mb, quota_cpu_millis)
    values ('pur_pk2', 'user_pk', 'plan_up_m', 'ver_up_1', 0, '-', true, 'requested', 'new', 'pkbottwo', 'pk_1', 90, 100); $$, 'a bot that overflows the package RAM');
select must_fail($$ insert into purchases (id, user_id, plan_id, version_id, price_minor, price_asset, free, state, kind, username, package_id, quota_mb, quota_cpu_millis)
    values ('pur_pk2', 'user_pk', 'plan_up_m', 'ver_up_1', 0, '-', true, 'requested', 'new', 'pkbottwo', 'pk_1', 60, 150); $$, 'a bot that overflows the package CPU');
insert into purchases (id, user_id, plan_id, version_id, price_minor, price_asset, free, state, kind, username, package_id, quota_mb, quota_cpu_millis)
    values ('pur_pk2', 'user_pk', 'plan_up_m', 'ver_up_1', 0, '-', true, 'requested', 'new', 'pkbottwo', 'pk_1', 60, 100);
select must_fail($$ insert into purchases (id, user_id, plan_id, version_id, price_minor, price_asset, free, state, kind, username, package_id, quota_mb, quota_cpu_millis)
    values ('pur_pk3', 'user_pk', 'plan_up_m', 'ver_up_1', 0, '-', true, 'requested', 'new', 'pkbotthree', 'pk_1', 1, 1); $$, 'a third bot in a package of two');
select must_fail($$ insert into purchases (id, user_id, plan_id, version_id, price_minor, price_asset, free, state, kind, username, package_id, renews_subscription_id)
    values ('pur_pk4', 'user_pk', 'plan_up_m', 'ver_up_1', 0, '-', true, 'requested', 'renewal', 'x', 'pk_1', 'sub_1'); $$, 'a renewal inside a package');
update purchases set state = 'failed', failure = 'x' where id = 'pur_pk2';
do $$ begin
    insert into purchases (id, user_id, plan_id, version_id, price_minor, price_asset, free, state, kind, username, package_id, quota_mb, quota_cpu_millis)
        values ('pur_pk5', 'user_pk', 'plan_up_m', 'ver_up_1', 0, '-', true, 'requested', 'new', 'pkbotfive', 'pk_1', 60, 100);
    raise notice 'ok — a failed bot gives its place back';
end $$;

drop function must_fail(text, text);

\echo 'ALL INVARIANTS ENFORCED'
