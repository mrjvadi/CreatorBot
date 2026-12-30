-- 0029: indexes for the operator's trend report (admin.reports).
--
-- Expand-only: new indexes, nothing else changes. The report reads a window of
-- at most 180 days (the asked one and the one before it) by a time column;
-- without these each of its queries scans a whole table (measured on 200k
-- purchases: 25-100 ms each, and 1.7 s for "new users" via the old
-- all-activity group-by).
--
--   purchases.created_at, subscriptions.started_at, topups.created_at,
--   creatorbot_users.first_seen_at: the four places a user's first activity
--     can be, so "new users in the window" looks only at the window and then
--     checks the existing per-user indexes for anything earlier;
--   purchases.created_at also serves the per-day sales and the by-product and
--     by-plan sums;
--   package_orders: only COMPLETED rows matter to a report, so the index holds
--     just those;
--   instances.created_at: "new bots per day";
--   subscriptions.grace_until: "bots whose term ended for good per day".

begin;

create index purchases_created_idx on purchases (created_at);
create index subscriptions_started_idx on subscriptions (started_at);
create index topups_created_idx on topups (created_at);
create index creatorbot_users_first_seen_idx on creatorbot_users (first_seen_at);
create index package_orders_completed_by_day on package_orders (created_at) where state = 'completed';
create index instances_created_idx on instances (created_at);
create index subscriptions_grace_idx on subscriptions (grace_until);

commit;
