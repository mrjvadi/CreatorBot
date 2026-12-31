-- 0039_traffic_usage_fix.sql — repair the traffic usage structure
-- (LAW-TRAFFIC-01). 0038 shipped with a reports key the insert could not
-- target, so no usage report was ever recorded; the code fix targets the
-- real key and this migration makes the structure enforce the model:
--
--   * a report id is scoped to its instance, source and service, so the
--     bot meter and a baseprog service never silently drop each other's
--     report, and redelivery of the same report deducts once;
--   * per-bot usage is kept per (instance, account), so transferring an
--     instance starts a fresh segment under the new owner instead of
--     adding the new owner's usage to the old owner's breakdown;
--   * usage, reports and ledger rows must name a real instance;
--   * used = download + upload, the ledger delta matches its kind, and
--     alert_open always agrees with the balance.
begin;

alter table traffic_reports drop constraint traffic_reports_pkey;
alter table traffic_reports
    add primary key (instance_id, source, service, report_id);

alter table traffic_usage drop constraint traffic_usage_pkey;
alter table traffic_usage
    add primary key (instance_id, user_id);

alter table traffic_usage
    add constraint traffic_usage_instance_fk
        foreign key (instance_id) references instances(id) not valid,
    add constraint traffic_usage_split_check
        check (used_bytes = download_bytes + upload_bytes) not valid;
alter table traffic_usage validate constraint traffic_usage_instance_fk;
alter table traffic_usage validate constraint traffic_usage_split_check;

alter table traffic_reports
    add constraint traffic_reports_instance_fk
        foreign key (instance_id) references instances(id) not valid;
alter table traffic_reports validate constraint traffic_reports_instance_fk;

alter table traffic_ledger
    add constraint traffic_ledger_instance_fk
        foreign key (instance_id) references instances(id) not valid,
    add constraint traffic_ledger_delta_check check (
        (kind = 'usage' and instance_id is not null
            and used_delta > 0 and granted_delta = 0)
        or (kind in ('plan', 'package', 'purchase')
            and granted_delta > 0 and used_delta = 0)
        or (kind = 'admin_edit' and used_delta = 0)
    ) not valid;
alter table traffic_ledger validate constraint traffic_ledger_instance_fk;
alter table traffic_ledger validate constraint traffic_ledger_delta_check;

alter table traffic_accounts
    add constraint traffic_accounts_alert_check
        check (alert_open = (used_bytes > granted_bytes)) not valid;
alter table traffic_accounts validate constraint traffic_accounts_alert_check;

create index if not exists traffic_reports_user_idx
    on traffic_reports (user_id, occurred_at);
create index if not exists traffic_ledger_instance_idx
    on traffic_ledger (instance_id, created_at);

commit;
