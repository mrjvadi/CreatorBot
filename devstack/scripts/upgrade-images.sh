#!/usr/bin/env bash
# Build the images e2e-upgrade.sh needs, register them with agentd (ALLOWED_IMAGES_FILE
# + SIGHUP, which also exercises the reload) and write their refs to .env. Idempotent;
# nothing is pulled, nothing is pushed.
#
#   uploader:dev-next    same code as uploader:dev + a build-time version string + ONE extra
#                        expand-only migration (0015). The migration exists only in a Go build
#                        overlay (go build -overlay), never in the repository.
#   uploader:dev-badmig  dev-next + 0016, a migration that fails while the table
#                        e2e_migration_blocker exists (the test creates and drops it).
#   brokenprobe:*        the agentmanager test probe, three behaviours, one binary:
#                        exit78 (config_invalid at start), never (never healthy), die (healthy, then exits).
source "$(dirname "$0")/common.sh"
cd "$DEV"
TMP="$(mktemp -d)"; trap 'rm -rf "$TMP"' EXIT
mkdir -p "$DEV/bin"

UP="$ROOT/products/uploader"
cat >"$TMP/0015_e2e_dev_next.sql" <<'SQL'
-- test migration: expand-only, lives only in the dev-next image
create table if not exists e2e_upgrade_marker (
    id   int primary key,
    note text
);
grant select on e2e_upgrade_marker to uploader_app;
SQL
cat >"$TMP/0016_e2e_blocked.sql" <<'SQL'
-- test migration: fails while e2e_migration_blocker exists, then adds a table
do $$
begin
    if to_regclass('public.e2e_migration_blocker') is not null then
        raise exception 'e2e: blocked by e2e_migration_blocker';
    end if;
end $$;
create table if not exists e2e_after_block (id int primary key);
grant select on e2e_after_block to uploader_app;
SQL
overlay() { # name files... -> writes $TMP/overlay-<name>.json
  local name="$1"; shift
  python3 - "$UP" "$TMP/overlay-$name.json" "$TMP" "$@" <<'PY'
import json, sys
up, out, tmp, *files = sys.argv[1:]
json.dump({"Replace": {f"{up}/migrations/{f}": f"{tmp}/{f}" for f in files}}, open(out, "w"))
PY
}
build_uploader() { # name version overlayfiles...
  local name="$1" ver="$2"; shift 2
  overlay "$name" "$@"
  (cd "$UP" && CGO_ENABLED=0 GOOS=linux go build -trimpath -overlay "$TMP/overlay-$name.json" \
     -ldflags "-X main.version=$ver" -o "$DEV/bin/uploaderd-$name" ./cmd/uploaderd)
  docker build -q -f "$DEV/Dockerfile.bin" --build-arg BIN="uploaderd-$name" -t "uploader:$name" "$DEV/bin" >/dev/null
  echo "  uploader:$name"
}
echo "== uploader images"
build_uploader dev-next "dev-next" 0015_e2e_dev_next.sql
build_uploader dev-badmig "dev-badmig" 0015_e2e_dev_next.sql 0016_e2e_blocked.sql

echo "== brokenprobe images"
(cd "$ROOT/agentmanager" && CGO_ENABLED=0 GOOS=linux go build -trimpath -o "$TMP/probe" ./internal/agent/testdata/probe)
for mode in exit78 never die; do
  tar -C "$TMP" -c probe | docker import -c 'ENTRYPOINT ["/probe"]' -c "ENV PROBE_NAME=$mode" -c "ENV PROBE_MODE=$mode" - "brokenprobe:$mode" >/dev/null
  echo "  brokenprobe:$mode"
done

ref() { echo "$1@$(docker image inspect -f '{{.Id}}' "$2")"; }
set_kv NEXT_REF         "$(ref uploader uploader:dev-next)"
set_kv BADMIG_REF       "$(ref uploader uploader:dev-badmig)"
set_kv PROBE_EXIT78_REF "$(ref brokenprobe brokenprobe:exit78)"
set_kv PROBE_NEVER_REF  "$(ref brokenprobe brokenprobe:never)"
set_kv PROBE_DIE_REF    "$(ref brokenprobe brokenprobe:die)"

# The allowlist file lives under ENV_DIR (a mounted directory). Rewrite it and tell agentd.
AL="$DEV/env/allowed-images.txt"
{
  echo "# test images of e2e-upgrade.sh; agentd re-reads this file on SIGHUP"
  for k in NEXT_REF BADMIG_REF PROBE_EXIT78_REF PROBE_NEVER_REF PROBE_DIE_REF; do get_kv "$k"; done
} >"$AL.tmp"
chmod 644 "$AL.tmp"; mv "$AL.tmp" "$AL"
docker kill -s HUP devstack-agentd >/dev/null
echo "== allowlist written, agentd sent SIGHUP"
