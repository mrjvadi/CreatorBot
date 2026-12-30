#!/usr/bin/env bash
# logs.sh [service]  — compose service, or "inst" for the product containers.
source "$(dirname "$0")/common.sh"
case "${1:-}" in
  "") "${DC[@]}" logs --tail 100 ;;
  inst) for c in $(docker ps -aq --filter label=platform.managed=true --filter name='^inst-'); do docker logs --tail 100 "$c" 2>&1 | sed "s/^/[$c] /"; done ;;
  *) "${DC[@]}" logs --tail 200 "$@" ;;
esac
