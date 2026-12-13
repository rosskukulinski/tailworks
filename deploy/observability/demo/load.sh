#!/bin/sh
# load.sh: send otel-demo a steady mix of requests, so the dashboards have
# something to draw. Run it from any tailnet device that may call the app:
#
#   sh load.sh [base-url] [seconds]     (default http://otel-demo, 300 s)
#
# CALL overrides the HTTP client, e.g. CALL='docker exec laptop curl'.
set -u
BASE=${1:-http://otel-demo}
END=$(($(date +%s) + ${2:-300}))
CALL=${CALL:-curl}
i=0
while [ "$(date +%s)" -lt "$END" ]; do
	i=$((i + 1))
	for p in / / / /slow /counter/a /counter/b /rpc/a /missing; do
		$CALL -s -o /dev/null -m 10 "$BASE$p" &
	done
	[ $((i % 5)) -eq 0 ] && $CALL -s -o /dev/null -m 10 "$BASE/boom" &
	[ $((i % 5)) -eq 0 ] && $CALL -s -o /dev/null -m 10 "$BASE/egress" &
	[ $((i % 10)) -eq 0 ] && $CALL -s -o /dev/null -m 10 "$BASE/egress-denied" &
	wait
	sleep 1
done
