Last update: 2026-12-23 PT. Reworked per the maintainer: operator-supplied GeoIP database (#315 option 1); tailworks ships none.

# request.cf geolocation for public requests (geoip-cf-315)

Issues [#315](https://github.com/rosskukulinski/tailworks/issues/315) and
[#302](https://github.com/rosskukulinski/tailworks/issues/302) (tailnet
callers: leave unset and document it). Design: `docs/design/adr/071-geoip.md`.

## 2026-12-23: rework to an operator-supplied file

The maintainer chose option 1 after the measurements below. Removed:
`scripts/geoip-db.sh`/`.json`, the release.sh / release.json `geoip`
additions, `TW_RELEASE_GEOIP`, the DB-IP section and its check in
THIRD_PARTY_NOTICES / check-release-notices.sh, the RELEASING.md re-pin
step, the console footer credit. Kept: `internal/geoip`, `hostd/cfgeo.go`,
the tests and fixtures.

- `tw-hostd -geoip-db <path>`: default empty = no lookups (as before);
  `off` too. A missing or non-MaxMind file fails start-up. One log line at
  start: path, database type, build date. `tw up` passes none (no general
  hostd-option passthrough; not worth a dedicated flag).
- `internal/geoip` also reads IPinfo Lite's flat layout (`country_code`,
  `continent_code`, `asn` "AS123", `as_name`) → `country`, `continent`,
  `asn` (number), `asOrganization`. `TestCFIPinfo`.
- Docs: `docs/public-ingress.md#geolocation-for-public-requests` (download
  DB-IP City Lite / IPinfo Lite / GeoLite2-City for own use, set
  `-geoip-db`, refresh monthly, credit the vendor); field table per
  database in `docs/wrangler.md#requestcf`; COMPAT.md, faq, alternatives.

Tests after the rework (origin/master merged): `go test ./internal/geoip/...
./internal/hostdrun/` ok; `TestPublicIngress` ok; `make lint` ok; `make
test` (mbp) ok; `release.sh 0.0.0-geoip darwin-arm64` ok, no
share/tailworks/geoip, notices list only the maxminddb module.

## Earlier (bundled database, superseded)

## Built

- `internal/geoip`: opens a MaxMind DB (memory-mapped,
  `oschwald/maxminddb-golang` v2.9.0, ISC) and maps a GeoIP2-City record to
  Cloudflare's `request.cf` names and types: `country`, `continent`,
  `isEUCountry` ("1"), `region`, `city`, `latitude`/`longitude` (strings),
  plus `regionCode`, `postalCode`, `timezone`, `metroCode` from a database
  that has them. Private, loopback, 100.64/10 and Tailscale IPv6 addresses
  are never looked up. `internal/geoip/geoiptest` writes fixture databases
  (`maxmind/mmdbwriter`, test-only).
- `hostd/cfgeo.go`: adds the fields to a public request's cf blob from
  `tailscale.requester.ip` (one call in `hostd/http.go`); never replaces a
  key already set. `hostd.Config.GeoIP`.
- `tw-hostd -geoip-db` (`internal/hostdrun/geoip.go`): default = the
  release's `share/tailworks/geoip/dbip-city-lite.mmdb` beside `bin/`
  (none in a source build: logged, geo fields stay absent); `off`; or a path
  that must open. `tw up` gets the same default.
- Release: `scripts/geoip-db.sh` + `scripts/geoip-db.json` (pin: month,
  SHA-256 of the .gz and of the unpacked file; `--pin YYYY-MM`).
  `scripts/release.sh` puts the file and its pin in every tarball,
  `release.json` `"geoip"`, `TW_RELEASE_GEOIP=0` leaves it out.
  `third-party-notices.mjs` writes an "IP geolocation data" section (CC BY
  4.0 credit), `check-release-notices.sh` requires it.
- Credit "IP geolocation by DB-IP.com": THIRD_PARTY_NOTICES, docs
  (wrangler.md#requestcf, COMPAT.md, public-ingress.md), the mgmt console
  footer, tw-hostd's startup log.
- Docs: `docs/wrangler.md#requestcf` (field table: public / tailnet /
  never set), COMPAT.md `fetch` and public-routes rows, faq, alternatives,
  RELEASING.md (re-pin each release). e2e-compat's multiplayer-globe note
  now says the tailnet caller has no location.

## Measurements

- DB-IP City Lite 2026-12: 125,263,009 bytes unpacked, 59 MB as DB-IP's
  .mmdb.gz (xz -9 39 MB, zstd -19 51 MB); 14 M tree nodes, 3.6 M IPv4 and
  3.9 M IPv6 ranges, 565 k distinct records. #315's "about 20 MB
  compressed" was too low.
- darwin-arm64 tarball (no microVM guest, no workerd-cluster):
  190,900,715 bytes with the database, 131,077,804 without (+59.8 MB).
- `tw-hostd` binary (stripped, darwin-arm64): 32,479,762 → 32,817,170 bytes
  (+0.34 MB, the reader). The database is not in the binary.
- Lookup: about 3 µs on the real file (random addresses, cold pages).

## Tests

- `go test ./internal/geoip/... ./internal/hostdrun/ ./internal/release/`: ok
- `go test -run 'TestPublicIngress$' ./hostd/`: ok (public request gets the
  fixture's fields through workerd; tailnet request none)
- `make lint`: ok
- `make test` (on mbp via mbp-test.sh, after merging origin/master): ok
- `TW_COMPAT_ONLY='^(multiplayer-globe|durable-chat|hello-world-do)$' make e2e-compat`:
  3 PASS (multiplayer-globe: no marker, tailnet caller, as expected)
- `TW_RELEASE_WORKERD_CLUSTER=0 sh scripts/release.sh 0.0.0-geoip darwin-arm64`
  with and without `TW_RELEASE_GEOIP=0`: both ok, check-release-notices ok
- `make changes-check`: ok (fragment `changes/geoip-cf-315.md`)

## Open

- The database ships beside tw-hostd in the tarball rather than inside the
  binary (ADR-071, alternatives): same download size, no 125 MB binary,
  no unpack step. Maintainer to confirm.
- Size: tarballs and the npm platform package grow by about 60 MB. If too
  much: a separate optional npm package (like the microVM guest), or
  operator-supplied files only.
- DB-IP keeps only recent editions, so an old release can't be rebuilt
  byte for byte later; mirroring each pinned edition as a release asset
  would fix that.
- e2e-compat's multiplayer-globe connects over the tailnet, so it can't
  show the marker; a public-route probe would need Funnel in the suite.
