#!/bin/sh
# sandbox.sh: the observability stack against a throwaway tailnet, end to
# end, without touching a real tailnet or ~/.tailworks.
#
#   deploy/observability/sandbox.sh up      start it all (about 2 minutes)
#   deploy/observability/sandbox.sh check   are logs, metrics and traces arriving?
#   deploy/observability/sandbox.sh down    stop and delete all of it
#
# up runs scripts/demo-headscale.sh (Headscale in Docker, a `laptop` client
# container, `tw up` with state in $SANDBOX_DIR), adds tag:otel and its
# grants to the Headscale policy, starts this directory's stack joined to
# that tailnet, deploys demo/ (otel-demo), turns on the tenant's OTLP export
# and sends load from `laptop` for $LOAD_SECONDS (default 600). Grafana is
# then on http://127.0.0.1:3000.
#
# Needs docker, curl, python3 and a tw build: from a checkout, `make deps
# build` first.
set -eu

HERE=$(cd "$(dirname "$0")" && pwd)
ROOT=$(cd "$HERE/../.." && pwd)
D=${SANDBOX_DIR:-/tmp/tw-otel-sandbox}
PORT=${DEMO_HS_PORT:-18473}
HS=tw-demo-hs
COMPOSE="docker compose --project-directory $HERE -f $HERE/compose.yaml --env-file $D/stack.env"

die() {
	printf 'sandbox: %s\n' "$*" >&2
	exit 1
}

# policy_add <python statements on p>: edit the Headscale policy.
policy_add() {
	docker exec "$HS" headscale policy get >"$D/policy.hujson"
	python3 -I - "$D/policy.hujson" "$D/policy.json" "$1" <<'EOF'
import json, re, sys
src, dst, edit = sys.argv[1:4]
p = json.loads(re.sub(r",(\s*[}\]])", r"\1", open(src).read()))
exec(edit)
json.dump(p, open(dst, "w"), indent=1)
EOF
	docker cp "$D/policy.json" "$HS:/tmp/policy.json" >/dev/null
	docker exec "$HS" headscale policy set -f /tmp/policy.json >/dev/null
}

check() {
	L=$($COMPOSE ps -q lgtm)
	[ -n "$L" ] || die "the stack isn't running"
	ok=0
	n=$(docker exec "$L" curl -sG http://127.0.0.1:9090/api/v1/query --data-urlencode 'query=count(up{job="tailworks"} == 1)' | python3 -I -c 'import json,sys; r=json.load(sys.stdin)["data"]["result"]; print(r[0]["value"][1] if r else 0)')
	echo "scrape   $n tailworks target(s) up" && [ "$n" -gt 0 ] || ok=1
	n=$(docker exec "$L" curl -sG http://127.0.0.1:9090/api/v1/query --data-urlencode 'query=count(http_server_request_duration_seconds_count{job!="tailworks"})' | python3 -I -c 'import json,sys; r=json.load(sys.stdin)["data"]["result"]; print(r[0]["value"][1] if r else 0)')
	echo "metrics  $n OTLP request series" && [ "$n" -gt 0 ] || ok=1
	n=$(docker exec "$L" curl -sG http://127.0.0.1:3100/loki/api/v1/query --data-urlencode 'query=sum(count_over_time({service_name="otel-demo"}[10m]))' | python3 -I -c 'import json,sys; r=json.load(sys.stdin)["data"]["result"]; print(r[0]["value"][1] if r else 0)')
	echo "logs     $n otel-demo log records in the last 10 min" && [ "$n" -gt 0 ] || ok=1
	n=$(docker exec "$L" curl -sG http://127.0.0.1:3200/api/search --data-urlencode 'tags=service.name=otel-demo' --data-urlencode limit=20 | python3 -I -c 'import json,sys; print(len(json.load(sys.stdin).get("traces") or []))')
	echo "traces   $n otel-demo traces found" && [ "$n" -gt 0 ] || ok=1
	return $ok
}

case ${1:-} in
down)
	[ -f "$D/stack.env" ] && $COMPOSE down -v >/dev/null 2>&1 || true
	pkill -f "$HERE/demo/load.sh" 2>/dev/null || true
	DEMO_HS_DIR=$D sh "$ROOT/scripts/demo-headscale.sh" down
	exit 0
	;;
check)
	check
	exit
	;;
up) ;;
*)
	sed -n '2,8p' "$0" | sed 's/^# \{0,1\}//'
	exit 2
	;;
esac

command -v python3 >/dev/null 2>&1 || die "python3 not found"
[ -f "$D/stack.env" ] && $COMPOSE down -v >/dev/null 2>&1 || true
DEMO_HS_DIR=$D DEMO_HS_PORT=$PORT sh "$ROOT/scripts/demo-headscale.sh" up >/dev/null
# shellcheck disable=SC1091
. "$D/env"

echo "sandbox: tailnet $DEMO_TAILNET up; adding tag:otel to its policy"
policy_add '
p["tagOwners"]["tag:otel"] = ["tag:tw"]
p["tagOwners"]["tag:tw-wl-otel-demo"] = ["tag:tw"]
p["tagOwners"]["tag:tw-otel-demo-counter"] = ["tag:tw"]
p["grants"] += [
  {"src": ["tag:otel"], "dst": ["tag:tw-mgmt", "tag:tw-host"], "ip": ["tcp:9464"]},
  {"src": ["tag:tw-wl-otel-demo", "tag:tw-otel-demo-counter"], "dst": ["tag:otel"], "ip": ["tcp:4318", "tcp:3000"]},
  {"src": ["autogroup:member"], "dst": ["tag:otel", "tag:tw-wl-otel-demo"], "ip": ["tcp:3000", "tcp:80"]},
]'

# A Headscale pre-auth key carries its tags: no --advertise-tags (Headscale
# refuses them from a node that doesn't own the tag). The container
# reaches Headscale by name on demo-headscale's network.
key=$(docker exec "$HS" headscale preauthkeys create --tags tag:otel --expiration 12h | tail -n 1)
(
	umask 077
	printf 'TS_AUTHKEY=%s\nGF_ADMIN_PASSWORD=%s\nTS_EXTRA_ARGS=--login-server=http://%s:8080\n' \
		"$key" "$(od -An -N8 -tx1 /dev/urandom | tr -d ' \n')" "$HS" >"$D/stack.env"
)
cat >"$D/compose.net.yaml" <<EOF
services:
  tailscale:
    networks: [hs]
networks:
  hs:
    name: tw-demo-hs-net
    external: true
EOF
COMPOSE="$COMPOSE -f $D/compose.net.yaml"
echo "sandbox: starting the stack"
$COMPOSE up -d --wait >"$D/compose.log" 2>&1 || die "the stack did not start: $D/compose.log"

echo "sandbox: deploying otel-demo and turning on the OTLP export"
rm -rf "$D/apps/otel-demo"
mkdir -p "$D/apps/otel-demo"
cp -R "$HERE/demo/wrangler.jsonc" "$HERE/demo/tailworks.jsonc" "$HERE/demo/src" "$D/apps/otel-demo/"
(cd "$D/apps/otel-demo" && tw deploy --yes >/dev/null)
tw telemetry set --otlp "http://otel.$DEMO_TAILNET:4318" >/dev/null

LOAD_SECONDS=${LOAD_SECONDS:-600}
CALL="docker exec laptop curl" nohup sh "$HERE/demo/load.sh" http://tw-otel-demo "$LOAD_SECONDS" >/dev/null 2>&1 &
echo "sandbox: load running for ${LOAD_SECONDS}s; waiting for the first data (up to 3 min)"
i=0
until check >/dev/null 2>&1; do
	i=$((i + 1))
	[ $i -lt 36 ] || {
		check || true
		die "not every signal arrived: see deploy/observability/README.md#troubleshooting"
	}
	sleep 5
done
check
echo
echo "sandbox: ready. Grafana: http://127.0.0.1:3000 (dashboards in the tailworks folder)"
echo "  admin password: GF_ADMIN_PASSWORD in $D/stack.env"
echo "  tw against the sandbox: . $D/env && tw ls"
echo "  remove it all: deploy/observability/sandbox.sh down"
