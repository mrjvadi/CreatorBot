-- 0013: one Telegram bot, one live instance.
--
-- Nothing stopped two live instances from running the same bot token: they
-- poll one token, take updates from each other, and the second customer paid
-- for a bot that never works. The username (without @, case-insensitive) is
-- the identity the purchase path has; a bot that has an instance, or a
-- purchase on its way to becoming one, cannot be bought again.
--
-- Two partial unique indexes (the purchase path also checks first, under an
-- advisory lock, so the buyer gets a reason instead of a constraint name):
--
--   * instances not removed ('running' or 'stopped': a suspended instance
--     still owns its bot, it comes back). Removing an instance, which is
--     what expiry does, frees the name.
--   * new purchases in flight (requested, held, provisioning). Refused and
--     failed purchases are over and free the name, so a purchase that was
--     refunded can be retried. Renewals carry the instance's username and
--     are not new bots, so they are outside the index.
--
-- Rows that already break the rule are NOT deleted or changed in substance.
-- Within each group of live rows sharing a name, the oldest keeps being
-- enforced and the others are marked name_check_exempt, which only takes
-- them out of the index. The migration prints a warning naming each
-- exempted row so an operator can sort them out (stop or remove the extra
-- one). New rows are never exempt.

begin;

alter table instances add column name_check_exempt boolean not null default false;
alter table purchases add column name_check_exempt boolean not null default false;

with ranked as (
    select id, row_number() over (partition by lower(username) order by created_at, id) as rn
      from instances
     where desired <> 'removed' and username <> ''
)
update instances i set name_check_exempt = true
  from ranked r where i.id = r.id and r.rn > 1;

with ranked as (
    select id, row_number() over (partition by lower(username) order by created_at, id) as rn
      from purchases
     where kind = 'new' and username <> '' and state in ('requested', 'held', 'provisioning')
)
update purchases p set name_check_exempt = true
  from ranked r where p.id = r.id and r.rn > 1;

do $$
declare r record;
begin
    for r in select id, username from instances where name_check_exempt loop
        raise warning 'instance % shares the bot @% with an older live instance: exempted from the one-bot rule, resolve it by hand', r.id, r.username;
    end loop;
    for r in select id, username from purchases where name_check_exempt loop
        raise warning 'purchase % shares the bot @% with an older purchase in flight: exempted from the one-bot rule', r.id, r.username;
    end loop;
end $$;

create unique index instances_one_live_per_bot
    on instances (lower(username))
    where desired <> 'removed' and username <> '' and not name_check_exempt;

create unique index purchases_one_in_flight_per_bot
    on purchases (lower(username))
    where kind = 'new' and username <> '' and state in ('requested', 'held', 'provisioning')
      and not name_check_exempt;

commit;
