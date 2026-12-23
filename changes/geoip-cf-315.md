---
kind: feature
upgrade: []
---
Public (Funnel) requests now get `request.cf` geolocation, as on
Cloudflare: `country`, `continent`, `isEUCountry`, `region`, `city`,
`latitude` and `longitude`, looked up on the host from the client's
address (#315). Releases ship DB-IP's IP to City Lite database for it
(`share/tailworks/geoip/`; IP geolocation by DB-IP.com, CC BY 4.0), and
the lookup never leaves the host. Tailnet requests still get no geo
fields, and `colo`, `timezone`, `asn` and the rest stay absent, so ported
code can feature-detect them (#302, docs/wrangler.md#requestcf).
`tw-hostd -geoip-db <path>` uses another GeoIP2-City-shaped database (a
newer DB-IP month, GeoLite2-City); `-geoip-db off` turns lookups off.
Release tarballs are about 60 MB larger.
