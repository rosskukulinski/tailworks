// The JavaScript half of the Go ↔ JS differential for the asset-rule
// pattern compiler (ADR-050). hostd/bundle/assetrules.go compilePattern
// turns a _redirects or _headers path pattern into a regular expression
// that only the router (../assets.js: matchRedirect, applyHeaders) ever
// runs, with new RegExp(re). hostd/bundle/assetrules_jsdiff_test.go
// generates patterns and request paths from a fixed seed, records Go's
// regexp answer for each in hostd/bundle/testdata/assetrules-jsdiff.json,
// and this test replays the fixture here: every pattern must compile and
// answer the same. Regenerate the fixture with
// `go test ./hostd/bundle -run TestAssetRulesJSDifferential -update`.
import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";
import path from "node:path";

const here = path.dirname(fileURLToPath(import.meta.url));
const fixture = JSON.parse(readFileSync(path.join(here, "..", "..", "..", "bundle", "testdata", "assetrules-jsdiff.json"), "utf8"));

test("every compiled pattern matches in JavaScript as it does in Go", () => {
  let n = 0;
  for (const c of fixture.cases) {
    let rx;
    assert.doesNotThrow(() => (rx = new RegExp(c.re)), `${c.pattern}: compilePattern emitted ${JSON.stringify(c.re)}, which JavaScript refuses`);
    for (const p of c.paths) {
      const m = rx.exec(p.path);
      const what = `${c.pattern} (${c.re}) on ${JSON.stringify(p.path)}`;
      assert.equal(m !== null, p.match, `${what}: JavaScript ${m !== null}, Go ${p.match}`);
      if (m) assert.deepEqual({ ...(m.groups ?? {}) }, p.groups ?? {}, `${what}: captures differ`);
      n++;
    }
  }
  assert.ok(n >= 1000, `${n} cases; the fixture must hold at least 1000`);
});

// RE2's `.` excludes only \n; JavaScript's excludes \n, \r, U+2028 and
// U+2029 too. The router matches url.pathname, which never carries these
// (the URL parser strips tab, CR and LF and percent-encodes the rest), so
// the two engines agree on every path the router sees. The fixture records
// each such string with both answers, so a change in either engine shows.
test("the known divergences hold and are limited to paths the router never sees", () => {
  assert.ok(fixture.knownDivergences.length > 0);
  for (const d of fixture.knownDivergences) {
    assert.equal(new RegExp(d.re).test(d.path), d.js, `${d.re} on ${JSON.stringify(d.path)}: ${d.why}`);
    assert.notEqual(d.go, d.js, `${JSON.stringify(d.path)} is listed as a divergence but the engines agree`);
    // A URL parsed from the path has none of it left to match.
    const u = new URL("http://assets" + d.path);
    const raw = [0x0d, 0x0a, 0x2028, 0x2029].map((c) => String.fromCharCode(c));
    assert.ok(!raw.some((ch) => u.pathname.includes(ch)), `url.pathname carries ${JSON.stringify(d.path)} raw`);
  }
});
