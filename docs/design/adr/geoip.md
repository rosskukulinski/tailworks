# ADR-geoip: Releases ship DB-IP's IP to City Lite database, and tw-hostd fills request.cf's geolocation fields of public requests from it

**Date:** 2026-12-22
**Status:** Proposed (branch `geoip-cf-315`, issues
[#315](https://github.com/rosskukulinski/tailworks/issues/315) and
[#302](https://github.com/rosskukulinski/tailworks/issues/302); the
maintainer chose option 2 on #315, "embed DB-IP City Lite"). Built on the
branch: `internal/geoip`, `hostd/cfgeo.go`, `tw-hostd -geoip-db`
(`internal/hostdrun/geoip.go`), `scripts/geoip-db.sh` and its pin, the
release and notices changes, the docs.

## Context

- On Cloudflare, `request.cf` carries the client's location (`country`,
  `city`, `latitude`, …). On tailworks every geo field was absent (#302,
  documented in #313), so ported code that reads them, such as
  cloudflare/templates' `multiplayer-globe-template`, gets `undefined`.
- A tailnet caller connects from a `100.x` address, which has no IP
  location. A public (Funnel, ADR-029) request has the client's real
  address: netd puts it in `cf.tailscale.requester.ip`, from the Funnel
  transport, never from a header (`netd/public_serve.go`, step 4).
- #315's research listed three databases that may be redistributed or
  used: DB-IP IP to City Lite (CC BY 4.0), IPinfo Lite (CC BY-SA 4.0, no
  city), MaxMind GeoLite2 (its EULA forbids bundling without a paid
  licence). The maintainer chose option 2: ship DB-IP City Lite, so
  public requests get geo fields out of the box.
- Measured on the 2026-12 edition: the `.mmdb` is 125 MB unpacked and
  59 MB as DB-IP's `.mmdb.gz` (xz -9 gets 39 MB, zstd -19 51 MB). Most of
  it is the search tree (14 M nodes for 3.6 M IPv4 and 3.9 M IPv6
  ranges), not the records, so dropping fields or languages hardly
  shrinks it. #315 estimated about 20 MB compressed; that figure was too
  low.
- Not in scope: `colo` (there is no edge), `asn` / `asOrganization` (City
  Lite has no ASN data), tailnet callers' location.

## Decision

1. **Only public requests are located.** hostd adds the fields to the cf
   blob of a request whose `tailscale.requester.kind` is `"public"`
   (`hostd/cfgeo.go`, called from the ingress handler in `hostd/http.go`),
   looking up `requester.ip`. A tailnet request gets none, and so does an
   address that has no location anyway (private, loopback, `100.64.0.0/10`,
   Tailscale's IPv6 range): `geoip.Public`. A key hostd or netd already
   set is never replaced.
2. **Cloudflare's names and types.** `country` (ISO alpha-2),
   `continent`, `isEUCountry` (`"1"` or absent), `region` (the first
   subdivision's English name), `city` (English), `latitude` and
   `longitude` (strings, five decimals). From a database that has them,
   also `regionCode`, `postalCode`, `timezone` and `metroCode`. DB-IP City
   Lite has none of those four. A field the database doesn't have for an
   address is absent, never `""` or `0`, so code can feature-detect it.
   `colo`, `asn`, `asOrganization` and the connection fields
   (`clientTcpRtt`, `tlsVersion`, …) are never set. All of this is
   documented in `docs/wrangler.md#requestcf` and `docs/COMPAT.md#fetch`.
3. **The database ships next to `tw-hostd`, not inside it.** A release
   tarball has `share/tailworks/geoip/dbip-city-lite.mmdb` (uncompressed)
   and `geoip.json` (the pin). tw-hostd (and `tw up`, which runs hostd in
   process) opens `<prefix>/share/tailworks/geoip/dbip-city-lite.mmdb`
   relative to its own `bin/` and memory-maps it
   (`oschwald/maxminddb-golang`, ISC): lookups cost page cache, not heap,
   and nothing is unpacked at start. A lookup takes a few microseconds.
   The npm platform package is the tarball minus the microVM guest, so it
   has the file too.
4. **`tw-hostd -geoip-db`**: empty (the default) uses the release's
   file, and a build without one (from source, `go build`, the test
   suites) logs that public requests get no geo fields and carries on.
   `off` turns lookups off. A path uses that file, which must open (any
   GeoIP2-City-shaped MaxMind DB: a newer DB-IP month, GeoLite2-City for
   an operator who has its licence), or tw-hostd doesn't start.
5. **Pinned and checked at release time.** `scripts/geoip-db.json` pins
   one monthly edition with the SHA-256 of both the download and the
   unpacked file; `scripts/geoip-db.sh` fetches it from DB-IP (cached in
   `dist/cache`), checks both and puts it in `dist/geoip/` for
   `scripts/release.sh`. `release.json` says `"geoip":
   "dbip-city-lite-<month>"` or `false`; `TW_RELEASE_GEOIP=0` builds a
   local tarball without it. Nothing in `go build`, `make test` or PR CI
   needs the file or the network: tests write small databases with
   `internal/geoip/geoiptest` (`maxmind/mmdbwriter`, test-only).
6. **CC BY 4.0 credit**: "IP geolocation by DB-IP.com" with a link in
   `THIRD_PARTY_NOTICES` (section "IP geolocation data", required by
   `scripts/check-release-notices.sh` when the file is in the tarball),
   in `docs/wrangler.md`, `docs/COMPAT.md` and `docs/public-ingress.md`,
   in the mgmt console's footer, and in tw-hostd's startup log line.

## Alternatives considered

**Embed the file in the `tw-hostd` binary (`go:embed`).** The literal
reading of option 2. Embedding it compressed makes the binary 51-59 MB
larger and still needs the 125 MB unpacked copy at run time (on disk, to
memory-map it, or on the heap), so it costs more disk and a start-up step,
and every source build would need the file or a build tag to leave it out.
Embedding it uncompressed adds 125 MB to the binary and only saves the
file lookup. Shipping the file next to the binary gives operators the same
"works out of the box" result, the same download size (the tarball is
gzip either way), a binary of the usual size, and an override path.

**Trim or re-encode the database to reach about 20 MB.** The tree, not
the records, is most of the file, so keeping only English names and the
fields used saves little. A custom range format could be smaller but is
new code to maintain for a parser of untrusted-size data. Not worth it
before the size is shown to matter.

**Operator-supplied file only (#315 option 1)** or **a monthly download
by every host (option 3).** Not chosen by the maintainer. Option 1 is still
available through `-geoip-db <path>`; option 3 would add an outbound fetch
from every host.

**Do nothing.** Keeps every field absent; ported code that needs a
location has to ask the client.

## Consequences and residual risks

- **Size.** Each release tarball grows by about 59 MB (the gzip of the
  125 MB file), and an install by 125 MB on disk (twice while `install.sh`
  keeps the previous release as `share.prev`). The npm platform package
  grows by the same. If that is too much, the options are a separate
  optional npm package (as the microVM guest has) or option 1.
- **Freshness.** The data is as old as the release's pin. DB-IP keeps only
  the last few months' editions for download, so a stale pin makes the
  release fail at `geoip-db.sh` until someone pins the current month
  (`sh scripts/geoip-db.sh --pin YYYY-MM`, `docs/RELEASING.md`). That keeps
  shipped data at most a few months old, but means an old release can't be
  rebuilt byte for byte later unless the edition is kept elsewhere.
- **Accuracy.** City-level, free-tier data: good enough for a globe
  marker or a default currency, not for access control. The docs say so.
- **Privacy.** The lookup is local; no request leaves the host. The fields
  only expose what the client address already told the app.
- **Security.** The file is read-only release content under the install
  prefix, checked by the pin at release time and by the release's signed
  SHA256SUMS at install. The reader is a memory-mapped parser of that
  trusted file; `-geoip-db` lets an operator point it at another file of
  their choosing.
- **Tests.** `internal/geoip:TestCF` (names, types, absent fields,
  addresses never looked up), `hostd:TestPublicIngress` (a public request
  gets the fields through workerd, a tailnet one none),
  `internal/hostdrun:TestOpenGeoIP`, `internal/release:TestThirdPartyNotices`.
  `e2e-compat`'s `multiplayer-globe` connects over the tailnet, so it
  still gets no marker; a public-route run of it would.
