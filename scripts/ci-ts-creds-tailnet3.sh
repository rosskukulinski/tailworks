#!/bin/sh
# ci-ts-creds-tailnet3.sh: write the certificate tailnet's API key ($K3:
# letsencrypt.yml passes the release environment's TW_E2E_TAILNET3_API_KEY)
# as $RUNNER_TEMP/ts-creds/tailnet3_api.env (mode 0600), the way
# ci-ts-creds.sh writes tailnets 1 and 2, and set TS_CREDS for the job's
# later steps. Fails if the secret or TAILNET3 is missing: the weekly
# certificate run never skips (#1060).
set -eu
[ -n "${K3:-}" ] && [ -n "${TAILNET3:-}" ] || {
	echo "::error::the release environment needs TW_E2E_TAILNET3 and TW_E2E_TAILNET3_API_KEY (tailnet 3, the certificate tailnet: docs/install-testing.md)"
	exit 1
}
d=$RUNNER_TEMP/ts-creds
mkdir -p "$d"
(umask 077 && printf 'TS_API_KEY=%s\n' "$K3" >"$d/tailnet3_api.env")
echo "TS_CREDS=$d" >>"$GITHUB_ENV"
