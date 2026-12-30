# What monitoring still needs outside monitor/

## 1. NATS permissions for the group bot
`monitor` publishes `svc.v1.creator.instances` and `.instance` (live), and, new:
`.instance.find`, `.instance.check`, `.instance.restart` (in `platform-nats`,
needs `natsauth` again). `/bot <name>` finds an exact @username only; no
operator operation is used.

## 2. Restart and test (built)
creator `instance.restart` / `.check`; agentd `restart`. creator records every
restart, accepted or not, in `panel_audit` (`bot.restart`); one asked from the
group is also in the monitor's `actions` table.

## 3. User counts per bot (built)
`kit/run` adds "users" to `/healthz` (cached a minute, absent while unknown);
uploader, vpn and guardian supply it. agentd reads it on each observe and the
monitor keeps the last value (migration 0003). member and promo keep no user
table, so theirs stays unknown.

## 4. Panel operations (M6, built)
`svc.v1.monitor.forget` and `.actions`; the panel's pages are under
`/#/admin/monitor` (permission `monitoring`; who is told: owners only).

## 5. Backup (built)
`devstack/deploy-prod/backup.sh` dumps the `monitor` database when it exists.
