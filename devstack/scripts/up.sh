#!/usr/bin/env bash
# Build, start and migrate the dev stack. Safe to re-run.
source "$(dirname "$0")/common.sh"
cd "$DEV"

say() { printf '\n== %s\n' "$*"; }

# ── secrets, generated once ──────────────────────────────────────────────
say "secrets (.env)"
[ -n "$(get_kv PG_PASSWORD)" ]          || set_kv PG_PASSWORD "$(openssl rand -hex 16)"
[ -n "$(get_kv UPLOADER_DB_PASSWORD)" ] || set_kv UPLOADER_DB_PASSWORD "$(openssl rand -hex 16)"
[ -n "$(get_kv UPLOADER_OWNER_PASSWORD)" ] || set_kv UPLOADER_OWNER_PASSWORD "$(openssl rand -hex 16)"
[ -n "$(get_kv CREATORBOT_SEAL_SECRET)" ] || set_kv CREATORBOT_SEAL_SECRET "$(openssl rand -hex 32)"
for b in WALLET CREATOR ADS; do
  [ -n "$(get_kv ${b}_DB_PASSWORD)" ] || set_kv ${b}_DB_PASSWORD "$(openssl rand -hex 16)"
done
[ -n "$(get_kv SETTINGS_KEY)" ]         || set_kv SETTINGS_KEY "$(openssl rand -base64 32)"
# A fake <digits>:<secret> token; only faketg ever sees it.
[ -n "$(get_kv MEMBERBOT_TOKEN)" ]      || set_kv MEMBERBOT_TOKEN "$(shuf -i 100000000-999999999 -n 1):$(openssl rand -hex 18)"
for b in WALLETBOT CREATORBOT ADSBOT; do
  [ -n "$(get_kv ${b}_TOKEN)" ] || set_kv ${b}_TOKEN "$(shuf -i 100000000-999999999 -n 1):$(openssl rand -hex 18)"
done
# The one deposit address creator watches and walletbot/the panel show: the
# account faketon serves (DEPOSIT_RAW 0:7d7c80...), in its mainnet non-bounceable form.
set_kv TON_DEPOSIT_ADDRESS UQB9fIBqbj22Rm4Ii09yNPTy5uu6VRy4S2drZ6UB9NLUPGop
[ -n "$(get_kv FAKETG_PORT)" ]          || set_kv FAKETG_PORT 58092
[ -n "$(get_kv HUB_BOT_TOKEN)" ]        || set_kv HUB_BOT_TOKEN "$(shuf -i 100000000-999999999 -n 1):$(openssl rand -hex 18)"
[ -n "$(get_kv PLATFORM_PRIVATE_KEY)" ] || set_kv PLATFORM_PRIVATE_KEY "$(openssl rand -hex 32)"
[ -n "$(get_kv SESSION_SECRET)" ]       || set_kv SESSION_SECRET "$(openssl rand -hex 32)"
[ -n "$(get_kv PANEL_PORT)" ]           || set_kv PANEL_PORT 58090
[ -n "$(get_kv DOMAIN_SALT)" ]          || set_kv DOMAIN_SALT "$(openssl rand -hex 32)"
[ -n "$(get_kv FAKETON_PORT)" ]       || set_kv FAKETON_PORT 58091
[ -n "$(get_kv DATA_ROOT)" ]            || set_kv DATA_ROOT "$HOME/.cache/devstack/data"
set_kv ENV_DIR "$DEV/env"
set_kv PG_PORT "${PG_PORT:-$(get_kv PG_PORT)}"; [ -n "$(get_kv PG_PORT)" ] || set_kv PG_PORT 55450
[ -n "$(get_kv NATS_PORT)" ]            || set_kv NATS_PORT 54222
DATA_ROOT="$(get_kv DATA_ROOT)"
mkdir -p "$DATA_ROOT" "$DEV/env" "$DEV/bin"

# ── host builds ──────────────────────────────────────────────────────────
say "build binaries (host, CGO off)"
build() { # module-dir pkg out
  (cd "$ROOT/$1" && CGO_ENABLED=0 GOOS=linux go build -trimpath -o "$DEV/bin/$3" "$2")
}
build wallet        ./cmd/walletd   walletd
build creator       ./cmd/creatord  creatord
build agentmanager  ./cmd/agentd    agentd
build products/uploader ./cmd/uploaderd uploaderd
build memberbot     ./cmd/memberbotd memberbotd
build wallet        ./cmd/walletbot walletbot
build creator       ./cmd/creatorbot creatorbot
build ads           ./cmd/adsbot    adsbot
build ads           ./cmd/adsd      adsd
build platform-nats ./cmd/natsauth  natsauth
build edge          ./cmd/edged     edged
build panel         ./cmd/paneld    paneld
(cd "$DEV" && CGO_ENABLED=0 GOOS=linux go build -trimpath -o bin/faketg ./cmd/faketg)
(cd "$DEV" && CGO_ENABLED=0 GOOS=linux go build -trimpath -o bin/fakedns ./cmd/fakedns)
(cd "$DEV" && CGO_ENABLED=0 GOOS=linux go build -trimpath -o bin/faketon ./cmd/faketon)
(cd "$DEV" && CGO_ENABLED=0 GOOS=linux go build -trimpath -o bin/webprobe ./cmd/webprobe)

say "build images"
img() { docker build -q -f "$DEV/Dockerfile.bin" --build-arg BIN="$1" -t "$2" "$DEV/bin" >/dev/null; echo "  $2"; }
img walletd  devstack/walletd:dev
img creatord devstack/creatord:dev
img agentd   devstack/agentd:dev
img walletbot devstack/walletbot:dev
img creatorbot devstack/creatorbot:dev
img adsbot   devstack/adsbot:dev
img adsd     devstack/adsd:dev
img memberbotd devstack/memberbotd:dev
img faketg   devstack/faketg:dev
img uploaderd uploader:dev
img edged    devstack/edged:dev
img fakedns  devstack/fakedns:dev
img faketon  devstack/faketon:dev
img webprobe webprobe:dev
img paneld   devstack/paneld:dev

# Products verify the panel's signed identity with its public key.
set_kv PRODUCT_PLATFORM_KEY "$(PLATFORM_PRIVATE_KEY="$(get_kv PLATFORM_PRIVATE_KEY)" "$DEV/bin/paneld" -pubkey)"

# ── artifact identity ────────────────────────────────────────────────────
IMAGE_ID="$(docker image inspect -f '{{.Id}}' uploader:dev)"
ARTIFACT_REF="uploader@${IMAGE_ID}"
set_kv ARTIFACT_REF "$ARTIFACT_REF"
WEBPROBE_REF="webprobe@$(docker image inspect -f '{{.Id}}' webprobe:dev)"
set_kv WEBPROBE_REF "$WEBPROBE_REF"
set_kv ALLOWED_IMAGES "$ARTIFACT_REF,$WEBPROBE_REF"
echo "  artifact: $ARTIFACT_REF"
echo "  artifact: $WEBPROBE_REF (test product)"

# ── NATS authentication (platform-nats, phase A) ─────────────────────────
# natsauth keeps existing seeds, so re-running never locks a running service
# out. Seeds and env/<role>.env stay 0600 inside nats-auth/ (git-ignored); only
# the two public config files are copied to nats-auth/server/, and only that
# directory is mounted into the nats container (read-only). Seeds never leave
# the host except through the per-service env_file, which docker reads as root.
say "nats auth (nats-auth/)"
SERVER_ID="$(get_kv SERVER_ID)"; [ -n "$SERVER_ID" ] || { SERVER_ID=dev1; set_kv SERVER_ID "$SERVER_ID"; }
NA="$DEV/nats-auth"
"$DEV/bin/natsauth" gen -dir "$NA" -servers "$SERVER_ID" -dev | sed -n '/^new seeds:/p;/^server config/p'
mkdir -p "$NA/server"
cp -f "$NA/nats.conf" "$NA/auth.conf" "$NA/server/"
chmod 755 "$NA/server"; chmod 644 "$NA/server/nats.conf" "$NA/server/auth.conf"
chmod 700 "$NA" "$NA/seeds" "$NA/env" "$NA/env/instances"
chmod 600 "$NA"/seeds/* "$NA"/env/*.env "$NA"/env/instances/*.env

# ── env files agentd hands to products ───────────────────────────────────
say "write env/base.env and env/uploader.env"
cat >"$DEV/env/base.env" <<EOT
NATS_URL=nats://nats:4222
REDIS_URL=redis://redis:6379/0
TELEGRAM_API_BASE=http://faketg:8080
PRODUCT_PANEL_URL=http://127.0.0.1:$(get_kv PANEL_PORT)
EOT
# No shared product identity in base.env: every instance runs under its
# own seed, inbox and signing key (env/instances/product-<token>.env,
# injected by agentd from IDENTITY_DIR). Appending the dev `product`
# role here would hand every instance, and every migrate job, one shared
# seed and inbox.
cat >"$DEV/env/uploader.env" <<EOT
UPLOADER_POSTGRES_DSN=postgres://uploader_login:$(get_kv UPLOADER_DB_PASSWORD)@postgres:5432/uploader?sslmode=disable
EOT
# The migrate job (agentd `job`, kind migrate) reads this file; an instance never does.
# It holds the schema OWNER's DSN, which the runtime role (uploader_login) is not.
cat >"$DEV/env/uploader.migrate.env" <<EOT
PRODUCT_MIGRATE_DSN=postgres://uploader_owner:$(get_kv UPLOADER_OWNER_PASSWORD)@postgres:5432/uploader?sslmode=disable
PRODUCT_MIGRATE_LOCK_TIMEOUT=60s
EOT
# Images that may run besides ALLOWED_IMAGES; agentd re-reads it on SIGHUP.
# scripts/upgrade-images.sh (e2e-upgrade.sh) fills it; keep what is there.
[ -f "$DEV/env/allowed-images.txt" ] || printf '# one artifact ref per line; agentd re-reads on SIGHUP\n' >"$DEV/env/allowed-images.txt"
chmod 600 "$DEV/env/base.env" "$DEV/env/uploader.env" "$DEV/env/uploader.migrate.env"
chmod 644 "$DEV/env/allowed-images.txt"
# e2e-upgrade.sh buys two fixture products ("uptest", "upfleet") that run the
# uploader's images, so a fleet rollout never touches other tests' instances.
for p in uptest upfleet; do
  cp "$DEV/env/uploader.env" "$DEV/env/$p.env"
  cp "$DEV/env/uploader.migrate.env" "$DEV/env/$p.migrate.env"
  chmod 600 "$DEV/env/$p.env" "$DEV/env/$p.migrate.env"
done

# ── infrastructure ───────────────────────────────────────────────────────
say "start infrastructure"
"${DC[@]}" up -d postgres nats redis faketg
# Config changes (new roles) without a container change: reload in place. Only
# once nats is healthy: a HUP that lands before the server installed its signal
# handler kills it (exit 255), which is how the stack was once left without nats.
for i in $(seq 1 30); do
  [ "$(docker inspect -f '{{.State.Health.Status}}' devstack-nats 2>/dev/null)" = healthy ] && break
  sleep 2
done
docker kill -s HUP devstack-nats >/dev/null
for i in $(seq 1 60); do
  s="$(docker inspect -f '{{.State.Health.Status}}' devstack-postgres devstack-nats devstack-redis 2>/dev/null | sort -u | tr '\n' ' ')"
  [ "$s" = "healthy " ] && break
  sleep 2
  [ "$i" = 60 ] && { echo "infrastructure not healthy: $s" >&2; exit 1; }
done
echo "  postgres, nats, redis healthy"

# ── migrations ───────────────────────────────────────────────────────────
say "migrate"
migrate() { # db dir
  local db="$1" dir="$2" f name
  "${PSQL[@]}" -d "$db" -c "create table if not exists _devstack_migrations (name text primary key)"
  for f in "$ROOT/$dir"/migrations/0*.sql; do
    name="$(basename "$f")"
    if [ "$("${PSQL[@]}" -d "$db" -tA -c "select count(*) from _devstack_migrations where name='$name'")" = 0 ]; then
      "${PSQL[@]}" -d "$db" <"$f"
      "${PSQL[@]}" -d "$db" -c "insert into _devstack_migrations values ('$name')"
      echo "  $db: applied $name"
    else
      echo "  $db: $name already applied"
    fi
  done
}
migrate wallet wallet
migrate creator creator
# initdb creates `ads` on a fresh volume; an older volume gets it here.
[ "$("${PSQL[@]}" -d postgres -tA -c "select count(*) from pg_database where datname='ads'")" = 1 ] || "${PSQL[@]}" -d postgres -c "create database ads"
migrate ads ads

# Core runtime logins: one per service, member of its *_app role only, no
# superuser, no BYPASSRLS, owner of nothing (LAW-SECCLOSE-04). Migrations
# above ran as the owner; services never hold that DSN.
for spec in "wallet wallet_app WALLET_DB_PASSWORD" "creator creator_app CREATOR_DB_PASSWORD" "ads ads_app ADS_DB_PASSWORD"; do
  set -- $spec
  "${PSQL[@]}" -d "$1" <<EOT
do \$\$ begin
  if not exists (select 1 from pg_roles where rolname = '${1}_login') then
    create role ${1}_login login nosuperuser nobypassrls;
  end if;
end \$\$;
alter role ${1}_login with login nosuperuser nobypassrls password '$(get_kv "$3")';
grant $2 to ${1}_login;
EOT
done
echo "  core runtime logins ready (wallet_login, creator_login, ads_login)"

# ── uploader schema: the runner (`uploaderd migrate`), not psql ──────────
# Two roles: uploader_owner owns the schema and runs migrations (only the
# migrate job and this script ever hold its password); uploader_login is the
# bot's runtime role (member of uploader_app, cannot ALTER, bound by RLS).
"${PSQL[@]}" -d uploader <<EOT
do \$\$ begin
  if not exists (select 1 from pg_roles where rolname = 'uploader_app') then
    create role uploader_app nologin;
  end if;
  if not exists (select 1 from pg_roles where rolname = 'uploader_owner') then
    create role uploader_owner login password '$(get_kv UPLOADER_OWNER_PASSWORD)';
  else
    alter role uploader_owner password '$(get_kv UPLOADER_OWNER_PASSWORD)';
  end if;
  if not exists (select 1 from pg_roles where rolname = 'uploader_login') then
    create role uploader_login login password '$(get_kv UPLOADER_DB_PASSWORD)' in role uploader_app;
  else
    alter role uploader_login password '$(get_kv UPLOADER_DB_PASSWORD)';
  end if;
end \$\$;
alter database uploader owner to uploader_owner;
-- A database the old psql loop built is owned by postgres: hand its objects
-- to the owner role so the runner can ALTER them (idempotent).
do \$\$ declare r record; begin
  if exists (select 1 from pg_namespace where nspname = 'public' and nspowner <> 'uploader_owner'::regrole) then
    alter schema public owner to uploader_owner;
  end if;
  for r in select c.relname, c.relkind from pg_class c join pg_namespace n on n.oid = c.relnamespace
            where n.nspname = 'public' and c.relkind in ('r','p','S','v','m') and c.relowner <> 'uploader_owner'::regrole
              and c.relname <> '_devstack_migrations'
              and not (c.relkind = 'S' and exists (select 1 from pg_depend d where d.objid = c.oid and d.deptype in ('a','i')))
  loop
    execute format('alter %s public.%I owner to uploader_owner',
      case r.relkind when 'S' then 'sequence' when 'v' then 'view' when 'm' then 'materialized view' else 'table' end, r.relname);
  end loop;
  for r in select p.oid::regprocedure as sig, p.prokind from pg_proc p join pg_namespace n on n.oid = p.pronamespace
            where n.nspname = 'public' and p.proowner <> 'uploader_owner'::regrole
              and not exists (select 1 from pg_depend d where d.objid = p.oid and d.deptype = 'e')
  loop
    execute format('alter %s %s owner to uploader_owner', case r.prokind when 'p' then 'procedure' else 'function' end, r.sig);
  end loop;
end \$\$;
EOT
echo "  uploader_owner (migrations) and uploader_login (runtime, member of uploader_app, no bypassrls) ready"

# Adopt a database the psql loop built (tables, no schema_migrations rows) once;
# a fresh database needs nothing. Then run the job image exactly as agentd would.
MIG_ENV=(--network platform-products --memory 64m --cpus 0.5 --read-only --cap-drop ALL --user 65532:65532
  -e PRODUCT_JOB=migrate -e PRODUCT_ID=uploader -e PRODUCT_VERSION=dev --env-file "$DEV/env/uploader.migrate.env")
have_schema="$("${PSQL[@]}" -d uploader -tA -c "select to_regclass('public.codes') is not null")"
have_0014=f
[ "$("${PSQL[@]}" -d uploader -tA -c "select to_regclass('public.schema_migrations') is not null")" = t ] &&
  have_0014="$("${PSQL[@]}" -d uploader -tA -c "select count(*) > 0 from schema_migrations where version like '0014%'")"
if [ "$have_schema" = t ] && [ "$have_0014" = f ]; then
  echo "  uploader: schema built by the old psql loop and not adopted yet; baseline (idempotent) --through 0014 (once)"
  docker run --rm "${MIG_ENV[@]}" uploader:dev migrate baseline --through 0014
fi
docker run --rm "${MIG_ENV[@]}" uploader:dev migrate

# ── services ─────────────────────────────────────────────────────────────
say "start services"
# The DNS zone file the e2e driver rewrites: world-readable, in ./dns/ (a
# directory mount, so atomic replace works). Kept if it already exists.
mkdir -p "$DEV/dns"; chmod 755 "$DEV/dns"
[ -f "$DEV/dns/zone.json" ] || echo '{}' >"$DEV/dns/zone.json"
chmod 644 "$DEV/dns/zone.json"
# /certs must be writable by the distroless nonroot user (65532).
"${DC[@]}" up --no-start edged
docker run --rm --memory 32m --cpus 0.2 -v devstack_edge-certs:/certs --entrypoint chown postgres:16-alpine 65532:65532 /certs
# And memberbotd's queue of unconfirmed joins.
"${DC[@]}" up --no-start memberbotd
docker run --rm --memory 32m --cpus 0.2 -v devstack_memberbot-data:/data --entrypoint chown postgres:16-alpine 65532:65532 /data
# faketon is NOT force-recreated: it keeps the chain's balance in memory, and
# creator's ledger (credited deposits) outlives it; a fresh faketon makes the
# TON reconciliation (e2e step 11) report a shortfall. Compose still replaces
# it when its image or config changes (then: POST /_admin/balance to restore).
"${DC[@]}" up -d faketon
"${DC[@]}" up -d --force-recreate fakedns faketg adsd walletd creatord docker-socket-proxy agentd memberbotd edged paneld walletbot creatorbot adsbot

probe() { # name host:port
  docker run --rm --network platform-products --memory 32m --cpus 0.2 --entrypoint wget postgres:16-alpine \
    -q -T 3 -O /dev/null "http://$2/healthz" 2>/dev/null
}
for svc in "walletd walletd:8087" "creatord creatord:8088" "agentd agentd:8089" "memberbotd memberbotd:8091" "edged edged:8092" "paneld paneld:8090" "walletbot walletbot:8093" "creatorbot creatorbot:8094" "adsbot adsbot:8095" "adsd adsd:8096"; do
  set -- $svc
  for i in $(seq 1 30); do probe "$1" "$2" && { echo "  $1 healthy"; continue 2; }; sleep 2; done
  echo "  $1 did not become healthy; see: docker logs devstack-$1" >&2; exit 1
done

say "done. next: scripts/e2e.sh   ·   web panel: scripts/login-url.sh"
