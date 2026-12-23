---
kind: feature
upgrade: []
---
Public (Funnel) requests can now get `request.cf` geolocation, as on
Cloudflare, from an IP geolocation database the host operator supplies
(#315): `tw-hostd -geoip-db <file.mmdb>` with DB-IP City Lite (`country`,
`region`, `city`, `latitude`, `longitude`, …), IPinfo Lite (`country`,
`continent`, `asn`, `asOrganization`) or MaxMind GeoLite2-City. It is
off by default, and tailworks ships no database; credit the vendor where
you show the data (docs/public-ingress.md#geolocation-for-public-requests).
The lookup runs on the host. Tailnet requests never get geo fields, and
`colo` is never set, so ported code can feature-detect them (#302,
docs/wrangler.md#requestcf).
