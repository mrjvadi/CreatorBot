-- The table of the ad plans a bot has pulled from its paired promo bots. Paste
-- it into the product's migration (the runner wraps the file in a
-- transaction) after replacing the two placeholders:
--   CURRENT_INSTANCE  the product's function returning the connection's instance
--   APP_ROLE          the product's application role
-- One row per paired promo bot: the last plan it sent, kept so the buttons
-- survive a restart and a promo bot that is down. valid_until is when the
-- plan stops being used if it is not pulled again.
-- promoplan.AssertSchema proves a migrated database matches.

create table promo_plans (
    instance_id text        not null default CURRENT_INSTANCE(),
    provider    text        not null check (provider ~ '^[a-z2-7]{26}$'),
    rev         bigint      not null check (rev >= 0),
    valid_until timestamptz not null,
    plan        jsonb       not null,
    pulled_at   timestamptz not null,
    primary key (instance_id, provider)
);

alter table promo_plans enable row level security;
alter table promo_plans force row level security;
create policy promo_plans_tenant on promo_plans
    using (instance_id = CURRENT_INSTANCE())
    with check (instance_id = CURRENT_INSTANCE());
grant select, insert, update, delete on promo_plans to APP_ROLE;
