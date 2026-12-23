# ADR-geoip: tw-hostd fills public requests' request.cf geolocation fields from an operator-supplied GeoIP database; tailworks ships none

**Date:** 2026-12-23
**Status:** Proposed (branch `geoip-cf-315`, issues
[#315](https://github.com/rosskukulinski/tailworks/issues/315) and
[#302](https://github.com/rosskukulinski/tailworks/issues/302)). The
maintainer first chose option 2 on #315 (ship DB-IP City Lite), then,
after the measurements below, option 1 (operator-supplied file). Built on
the branch: `internal/geoip`, `hostd/cfgeo.go`, `tw-hostd -geoip-db`
(`internal/hostdrun/geoip.go`), the docs.

## Context

- On Cloudflare, `request.cf` carries the client's location (`country`,
  `city`, `latitude`, …). On tailworks every geo field was absent (#302,
  documented in #313), so ported code that reads them, such as
  cloudflare/templates' `multiplayer-globe-template`, gets `undefined`.
- A tailnet caller connects from a `100.x` address, which has no IP
  location. A public (Funnel, ADR-029) request has the client's real
  address: netd puts it in `cf.tailscale.requester.ip`, from the Funnel
  transport, never from a header (`netd/public_serve.go`, step 4).
- #315's research found three usable databases: DB-IP IP to City Lite
  (CC BY 4.0), IPinfo Lite (CC BY-SA 4.0; country, continent and AS, no
  city; the download needs a free token) and MaxMind GeoLite2 (its EULA
  forbids bundling without a paid licence, but allows your own use).
- Not in scope: `colo` (there is no edge), tailnet callers' location.

## Decision

1. **Only public requests are located, and only with a database the
   operator supplies.** `tw-hostd -geoip-db <path>` loads a MaxMind DB
   file (memory-mapped, `oschwald/maxminddb-golang`, ISC). The default,
   empty, or `off` means no lookups: the geo fields stay absent, as
   before. A configured path that is missing or not a MaxMind DB fails
   start-up; it never silently disables the lookup. At start tw-hostd logs
   the file, its `database_type` and build date. `tw up` passes none (it
   has no general way to pass hostd options, and a dedicated flag wasn't
   worth adding).
2. hostd adds the fields to the cf blob of a request whose
   `tailscale.requester.kind` is `"public"` (`hostd/cfgeo.go`, called from
   the ingress handler in `hostd/http.go`), looking up `requester.ip`.
   Private, loopback, `100.64.0.0/10` and Tailscale IPv6 addresses are
   never looked up (`geoip.Public`). A key hostd or netd already set is
   never replaced.
3. **Cloudflare's names and types**, from either layout:
   - GeoIP2-City (DB-IP City Lite, GeoLite2-City): `country`,
     `continent`, `isEUCountry` (`"1"` or absent), `region` (the first
     subdivision's English name), `city`, `latitude` and `longitude`
     (strings, five decimals), and where the file has them `regionCode`,
     `postalCode`, `timezone`, `metroCode` (GeoLite2-City does; DB-IP Lite
     doesn't);
   - IPinfo Lite's flat keys: `country`, `continent`, `asn` (a number),
     `asOrganization`.

   A field the database doesn't have is absent, never `""` or `0`.
   `colo` and the connection fields are never set. The field table is in
   `docs/wrangler.md#requestcf`; setup in
   `docs/public-ingress.md#geolocation-for-public-requests`.
4. **Attribution is the operator's job.** Both free databases require
   credit wherever the data is shown, and only the app knows where that
   is. The docs say so and give each vendor's credit line. tailworks ships
   no data, so its own notices change only by the reader's Go module
   (listed automatically).

## Alternatives considered

**Ship DB-IP City Lite in the release (#315 option 2, built first on
this branch and dropped).** Measured on the 2026-12 edition: 125 MB
unpacked, 59 MB as DB-IP's `.mmdb.gz` (xz -9 39 MB, zstd -19 51 MB). Most
of the file is the search tree (14 M nodes for 3.6 M IPv4 and 3.9 M IPv6
ranges), so dropping fields or languages hardly shrinks it; #315's
estimate of about 20 MB compressed was too low. A release tarball grew by
59.8 MB (darwin-arm64), and an install by 125 MB, twice while
`install.sh` keeps the previous release. Embedding it in the binary with
`go:embed` is worse (51–125 MB more binary, plus an unpacked copy at run
time if it's compressed). And DB-IP serves only recent editions
(2026-06 was already 404 in 2026-12), so a release pin goes stale within
months: an old release can't be rebuilt, and every release would need a
re-pin step or a mirror of each edition. Too much size and process for a
compatibility field most apps don't read.

**hostd downloads DB-IP Lite monthly by default (option 3).** A new
outbound fetch from every host, which air-gapped and privacy-minded
operators don't want, and a moving part.

**Do nothing.** Keeps every field absent. Ported code that needs a
location still has to ask the client; with this decision that remains the
default.

## Consequences and residual risks

- Out of the box nothing changes: geo fields stay absent until an
  operator sets `-geoip-db`. Apps must feature-detect them either way.
- The data is as fresh as the operator keeps it (both free databases are
  monthly). Accuracy is city-level free-tier data: fine for a globe marker
  or a default currency, not for access control.
- The lookup is local; nothing leaves the host. The reader parses a file
  the operator chose, memory-mapped read-only.
- Tests: `internal/geoip:TestCF` and `TestCFIPinfo` (names, types,
  absent fields, addresses never looked up), `hostd:TestPublicIngress` (a
  public request gets the fields through workerd, a tailnet one none),
  `internal/hostdrun:TestOpenGeoIP` (off, missing and bad files).
  Fixtures are written by `internal/geoip/geoiptest`
  (`maxmind/mmdbwriter`, test-only). `e2e-compat`'s `multiplayer-globe`
  connects over the tailnet, so it still gets no marker.
