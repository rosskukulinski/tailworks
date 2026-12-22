// Property tests for the static-assets router Worker (../assets.js,
// ADR-050) under fast-check, in node --test (make test-js). Each property
// loads the real module with a random manifest and config inlined where
// workerd embeds the two JSON modules, drives it through its fetch handler
// with real Request/Response objects and a fake FILES disk service, and
// checks it against the behaviour the module's comments document:
//
//   - a request never makes the router throw, every status is one it
//     documents, and the disk is only ever asked for a manifest file;
//   - a request that matches no _redirects or _headers rule gets the same
//     response as from a router with no rules at all (fall-through);
//   - run_worker_first beats _redirects, the first matching redirect rule
//     wins (also over a file at that path), its Location is the destination
//     with the captures filled in once and the request's query kept;
//   - _headers: a rule's header replaces the router's default, several
//     rules' values for one header join with ", ", "! Name" removes it;
//   - placeholder and splat captures round-trip into the destination;
//   - a Location never carries CR or LF; ETag / If-None-Match as documented.
//
// Open findings are gated: TW_FUZZ_STRICT=1 fails them, by default they
// are reported as diagnostics so make test stays green, as the Go fuzz
// harnesses do (security/audit-2026-12/fuzzing.md §2). None is open now:
// the fixed findings (issue #1007, a path destination stays on this site;
// issue #1008, html_handling redirects keep the path encoded) are plain
// assertions.
//
// The rules' regexps are compiled here as hostd/bundle/assetrules.go
// compilePattern does; the fixture of the Go ↔ JS differential
// (hostd/bundle/testdata/assetrules-jsdiff.json) keeps the two in step.
import { test, after } from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";
import path from "node:path";
import * as fc from "fast-check";

const here = path.dirname(fileURLToPath(import.meta.url));
const SRC = readFileSync(path.join(here, "..", "assets.js"), "utf8");
const FIXTURE = JSON.parse(readFileSync(path.join(here, "..", "..", "..", "bundle", "testdata", "assetrules-jsdiff.json"), "utf8"));

const STRICT = !!process.env.TW_FUZZ_STRICT;
const gaps = new Map();
// gate records a known gap (a finding with an issue) unless TW_FUZZ_STRICT
// is set, when it fails like any assertion.
function gate(ok, key, detail) {
  if (ok) return;
  if (STRICT) assert.fail(`${key}: ${detail}`);
  if (!gaps.has(key)) gaps.set(key, detail);
}
after(() => {
  for (const [k, d] of gaps) console.log(`# known gap, TW_FUZZ_STRICT=1 fails it: ${k}: ${d}`);
});

// --- loading the router -------------------------------------------------

const IMPORT_MANIFEST = 'import MANIFEST from "tw-assets-manifest.json";';
const IMPORT_CFG = 'import CFG from "tw-assets-config.json";';
for (const l of [IMPORT_MANIFEST, IMPORT_CFG]) {
  if (!SRC.includes(l)) throw new Error(`assets.js no longer has ${l}; update this test's loader`);
}

// router is ../assets.js with manifest and cfg inlined, one module instance
// per distinct pair (the rules are compiled when the module loads).
const modules = new Map();
function router(manifest, cfg) {
  const key = JSON.stringify([manifest, cfg]);
  let m = modules.get(key);
  if (!m) {
    // Function replacements: a "$'" in a file name is not a replacement pattern.
    const src = SRC.replace(IMPORT_MANIFEST, () => `const MANIFEST = ${JSON.stringify(manifest)};`).replace(IMPORT_CFG, () => `const CFG = ${JSON.stringify(cfg)};`);
    m = import("data:text/javascript;base64," + Buffer.from(src, "utf8").toString("base64")).then((mod) => mod.default);
    modules.set(key, m);
  }
  return m;
}

// filesEnv is the read-only disk service: a manifest file's body is
// "file:<path>"; everything else 404s. log gets every path asked for.
function filesEnv(manifest, log) {
  return {
    FILES: {
      async fetch(input) {
        const u = new URL(typeof input === "string" ? input : input.url);
        let p = null;
        try {
          p = decodeURIComponent(u.pathname);
        } catch {}
        log.push(p ?? u.pathname);
        if (p === null || !Object.hasOwn(manifest, p)) return new Response(null, { status: 404 });
        const body = "file:" + p;
        return new Response(body, { headers: { "content-length": String(Buffer.byteLength(body)) } });
      },
    },
  };
}

// --- the compiler, as assetrules.go has it -------------------------------

const quoteMeta = (s) => s.replace(/[\\.+*?()|[\]{}^$]/g, "\\$&");

// compilePattern mirrors hostd/bundle/assetrules.go compilePattern: null
// where Go returns an error.
function compilePattern(p) {
  if (!p.startsWith("/") || p.split("*").length > 2) return null;
  const names = [];
  const parts = [];
  for (const seg of p.split("/")) {
    const m = /^:([A-Za-z][A-Za-z0-9_]*)$/.exec(seg);
    if (m) {
      if (m[1] === "splat" || names.includes(m[1])) return null;
      names.push(m[1]);
      parts.push(`(?<${m[1]}>[^/]+)`);
      continue;
    }
    const lits = seg.split("*");
    if (lits.length > 1) names.push("splat");
    parts.push(lits.map(quoteMeta).join("(?<splat>.*)"));
  }
  return { re: "^" + parts.join("/") + "$", names };
}

test("compilePattern here agrees with Go's on every fixture pattern", () => {
  assert.ok(FIXTURE.cases.length >= 100);
  for (const c of FIXTURE.cases) assert.equal(compilePattern(c.pattern)?.re, c.re, c.pattern);
});

// --- arbitraries ----------------------------------------------------------

// PATH_CHARS is what url.pathname carries unencoded (the URL standard's
// path percent-encode set leaves them alone), so a path made of them
// reaches the rules as written.
const PATH_CHARS = [..."abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-._~!$&'()*+,;=:@[]^|%"];
const pathChar = fc.constantFrom(...PATH_CHARS);
const literal = (min, max) => fc.string({ unit: fc.constantFrom(...PATH_CHARS.filter((c) => c !== "*")), minLength: min, maxLength: max });
const pathValue = (min, max) => fc.string({ unit: pathChar, minLength: min, maxLength: max });

// Manifest keys are decoded file paths: anything a file can be called,
// including characters a URL must encode. Latin-1 only: Node's Headers
// refuse a code unit above 255 in a Location where workerd sends UTF-8
// (the committed example at the end).
const fileSeg = fc
  .string({ unit: fc.constantFrom(..."abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-._~!$&'()*+,;=:@[]^|% ?#éñ"), minLength: 1, maxLength: 6 })
  .filter((s) => s !== "." && s !== "..");
const fileName = fc.oneof(
  { weight: 3, arbitrary: fc.constant("index.html") },
  { weight: 1, arbitrary: fc.constant("404.html") },
  { weight: 4, arbitrary: fc.tuple(fileSeg, fc.constantFrom("html", "html", "js", "css", "txt", "json", "svg", "")).map(([s, e]) => (e ? `${s}.${e}` : s)) },
);
const manifestKey = fc.tuple(fc.array(fileSeg, { maxLength: 2 }), fileName).map(([dirs, f]) => "/" + [...dirs, f].join("/"));
const etag = fc.string({ unit: fc.constantFrom(..."0123456789abcdef"), minLength: 32, maxLength: 32 });
const manifestArb = fc
  .uniqueArray(manifestKey, { maxLength: 8 })
  .chain((keys) => fc.tuple(fc.constant(keys), fc.array(etag, { minLength: keys.length, maxLength: keys.length })))
  .map(([keys, etags]) => Object.fromEntries(keys.map((k, i) => [k, etags[i]])));

// encodePath is how a client asks for a manifest key.
const encodePath = (key) => key.split("/").map(encodeURIComponent).join("/");

const NAMES = ["id", "slug", "user_1", "Name", "x"];
const segment = fc.oneof(
  { weight: 5, arbitrary: literal(1, 5).map((s) => ({ kind: "lit", s })) },
  { weight: 3, arbitrary: fc.constantFrom(...NAMES).map((n) => ({ kind: "ph", n })) },
  { weight: 2, arbitrary: fc.tuple(literal(0, 2), literal(0, 2)).map(([a, b]) => ({ kind: "splat", a, b })) },
  { weight: 1, arbitrary: fc.constantFrom(".", "..", "%2F", ":", ":9", "a:b", "é", "index.html", "404.html", "docs").map((s) => ({ kind: "lit", s })) },
);
// patternArb is a path pattern compilePattern accepts, with its regexp
// and captured names.
const patternArb = fc
  .tuple(fc.array(segment, { maxLength: 4 }), fc.boolean())
  .map(([segs, trailing]) => {
    const out = [];
    let splat = false;
    for (const sg of segs) {
      if (sg.kind === "ph") out.push(":" + sg.n);
      else if (sg.kind === "splat") {
        if (splat) continue;
        splat = true;
        out.push(sg.a + "*" + sg.b);
      } else out.push(sg.s);
    }
    return "/" + out.join("/") + (trailing && out.length ? "/" : "");
  })
  .map((from) => ({ from, ...compilePattern(from) }))
  .filter((p) => p.re !== undefined);

// A destination: a path, or an external URL (its ":8443" is a port, not a
// placeholder: fill leaves a name starting with a digit alone); only names
// the pattern captures are referenced, as ParseRedirects enforces.
function destinationArb(names, status) {
  const seg = names.length ? fc.oneof(literal(1, 4), fc.constantFrom(...names.map((n) => ":" + n))) : literal(1, 4);
  return fc
    .tuple(fc.array(seg, { maxLength: 3 }), fc.constantFrom("", "", "?v=1", names.length ? "?r=:" + names[0] : "?r=x"), fc.constantFrom("path", "path", "path", "external"))
    .map(([segs, q, kind]) => (kind === "external" && status !== 200 ? "https://example.com:8443" : "") + "/" + segs.join("/") + q);
}

const redirectRule = patternArb.chain((p) =>
  fc.constantFrom(301, 302, 303, 307, 308, 200, 200).chain((status) => destinationArb(p.names, status).map((to) => ({ from: p.from, re: p.re, to, status }))),
);

const HEADER_NAMES = ["x-frame-options", "cache-control", "x-a", "x-b", "content-type", "etag", "link", "content-length"];
const headerValue = (names) =>
  fc
    .array(
      names.length
        ? fc.oneof(fc.string({ unit: fc.constantFrom(..."abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789 ,;=/:.-_"), minLength: 1, maxLength: 6 }), fc.constantFrom(...names.map((n) => ":" + n)))
        : fc.string({ unit: fc.constantFrom(..."abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789 ,;=/:.-_"), minLength: 1, maxLength: 6 }),
      { minLength: 1, maxLength: 3 },
    )
    .map((xs) => xs.join("").trim()); // ParseHeaders trims a value
const headerRule = patternArb.chain((p) =>
  fc
    .tuple(fc.array(fc.tuple(fc.constantFrom(...HEADER_NAMES), headerValue(p.names)), { maxLength: 3 }), fc.array(fc.constantFrom(...HEADER_NAMES), { maxLength: 2 }))
    .map(([set, unset]) => ({ path: p.from, re: p.re, set, unset })),
);

const globArb = fc
  .tuple(fc.boolean(), fc.array(fc.oneof(literal(1, 3), fc.constant("*"), fc.constant("*.json")), { maxLength: 3 }))
  .map(([neg, segs]) => (neg ? "!" : "") + "/" + segs.join("/"));

const cfgArb = fc
  .record({
    htmlHandling: fc.constantFrom("auto-trailing-slash", "force-trailing-slash", "drop-trailing-slash", "none"),
    notFound: fc.constantFrom("none", "", "404-page", "single-page-application"),
    runWorkerFirst: fc.oneof({ weight: 4, arbitrary: fc.constant(false) }, { weight: 1, arbitrary: fc.constant(true) }, { weight: 3, arbitrary: fc.array(globArb, { maxLength: 3 }) }),
    assetsOnly: fc.boolean(),
    redirects: fc.array(redirectRule, { maxLength: 4 }),
    headers: fc.array(headerRule, { maxLength: 3 }),
  })
  // An assets-only project has no Worker to run first (bundle.Parse refuses it).
  .map((cfg) => (cfg.assetsOnly ? { ...cfg, runWorkerFirst: false } : cfg));

// fillPattern substitutes values for a pattern's placeholders (one
// non-empty segment each) and splat (anything, slashes too), returning the
// path and the values by name.
function fillPattern(pattern) {
  const segs = pattern.split("/");
  const arbs = segs.map((seg) => {
    if (/^:[A-Za-z][A-Za-z0-9_]*$/.test(seg)) return pathValue(1, 5);
    if (seg.includes("*")) return fc.array(pathValue(0, 4), { maxLength: 3 }).map((xs) => xs.join("/"));
    return fc.constant(null);
  });
  return fc.tuple(...arbs).map((vals) => {
    const values = {};
    const out = segs.map((seg, i) => {
      if (vals[i] === null) return seg;
      if (seg.includes("*")) {
        values.splat = vals[i];
        return seg.replace("*", () => vals[i]); // not a replacement pattern
      }
      values[seg.slice(1)] = vals[i];
      return vals[i];
    });
    return { path: out.join("/"), values };
  });
}

// requestArb picks requests that exercise this manifest and config: files
// and their html_handling variants, paths that match a rule, random paths.
function requestArb(manifest, cfg) {
  const keys = Object.keys(manifest);
  const variant = (k, v) => {
    const p = encodePath(k);
    if (v === "no-index" && p.endsWith("/index.html")) return p.slice(0, -"index.html".length);
    if (v === "no-html" && p.endsWith(".html")) return p.slice(0, -".html".length);
    if (v === "slash") return p + "/";
    if (v === "no-slash") return p.replace(/\/$/, "");
    return p;
  };
  const fromKey = keys.length ? fc.tuple(fc.constantFrom(...keys), fc.constantFrom("as-is", "as-is", "no-index", "no-html", "slash", "no-slash")).map(([k, v]) => variant(k, v)) : fc.constant("/");
  const rules = [...cfg.redirects.map((r) => r.from), ...cfg.headers.map((h) => h.path)];
  const fromRule = rules.length ? fc.constantFrom(...rules).chain((from) => fillPattern(from).map((f) => f.path)) : fc.constant("/");
  const random = fc.array(pathValue(0, 5), { maxLength: 3 }).map((xs) => "/" + xs.join("/"));
  return fc.record({
    method: fc.constantFrom("GET", "GET", "GET", "GET", "HEAD", "POST", "OPTIONS"),
    path: fc.oneof({ weight: 4, arbitrary: fromKey }, { weight: 4, arbitrary: fromRule }, { weight: 2, arbitrary: random }, { weight: 1, arbitrary: fc.constantFrom("/", "", "/%zz", "/..", "/./a", "//", "/index.html") }),
    query: fc.constantFrom("", "", "?q=1", "?a=b&c=:id"),
    inm: fc.constantFrom(null, null, null, "*", 'W/"x"', '"nope"'),
    navigate: fc.boolean(),
  });
}

const scenarioArb = fc.tuple(manifestArb, cfgArb).chain(([manifest, cfg]) =>
  fc.record({
    manifest: fc.constant(manifest),
    cfg: fc.constant(cfg),
    routerMode: fc.boolean(),
    reqs: fc.array(requestArb(manifest, cfg), { minLength: 1, maxLength: 6 }),
  }),
);

// --- running a scenario -----------------------------------------------------

function toRequest(q) {
  const url = new URL("http://assets.test" + q.path + q.query);
  const headers = {};
  if (q.inm) headers["if-none-match"] = q.inm;
  if (q.navigate) headers["sec-fetch-mode"] = "navigate";
  return new Request(url, { method: q.method, headers });
}

async function run(sc, cfg = sc.cfg) {
  const log = [];
  const r = await router(sc.manifest, cfg);
  const env = filesEnv(sc.manifest, log);
  const out = [];
  for (const q of sc.reqs) {
    const req = toRequest(q);
    const res = await r.fetch(req, env, { props: { router: sc.routerMode } });
    out.push({ q, url: new URL(req.url), status: res.status, headers: Object.fromEntries([...res.headers]), body: await res.text() });
  }
  return { out, log };
}

// --- models of the documented behaviour ----------------------------------------

// fillModel: ":name" becomes what the pattern captured for name, once,
// left to right; anything else stays.
const fillModel = (s, groups) => s.replace(/:([A-Za-z][A-Za-z0-9_]*)/g, (m, n) => (groups && n in groups ? groups[n] : m));

// destModel: a filled _redirects destination. A path destination's runs of
// / and \ before any ? collapse to one /, as on Cloudflare (issue #1007).
function destModel(to) {
  if (!to.startsWith("/")) return to;
  const q = to.includes("?") ? to.indexOf("?") : to.length;
  return to.slice(0, q).replace(/[\/\\]+/g, "/") + to.slice(q);
}

function firstRedirect(cfg, rawPath) {
  for (const r of cfg.redirects) {
    const m = new RegExp(r.re).exec(rawPath);
    if (m) return { rule: r, groups: { ...(m.groups ?? {}) } };
  }
  return null;
}

// glob: "*" matches any run of characters, slashes too.
function glob(g, s) {
  const i = g.indexOf("*");
  if (i < 0) return g === s;
  if (!s.startsWith(g.slice(0, i))) return false;
  const rest = g.slice(i + 1);
  for (let j = i; j <= s.length; j++) if (glob(rest, s.slice(j))) return true;
  return false;
}
function workerFirstModel(cfg, rawPath) {
  if (cfg.runWorkerFirst === true) return true;
  if (!Array.isArray(cfg.runWorkerFirst)) return false;
  const ins = cfg.runWorkerFirst.filter((g) => !g.startsWith("!"));
  const outs = cfg.runWorkerFirst.filter((g) => g.startsWith("!")).map((g) => g.slice(1));
  return ins.some((g) => glob(g, rawPath)) && !outs.some((g) => glob(g, rawPath));
}

// headersModel: for each header a matching rule mentions, the value the
// documented precedence gives: the values set after the last "! Name",
// joined with ", "; none left and a "! Name" seen: absent (null).
function headersModel(cfg, rawPath) {
  const state = new Map();
  for (const r of cfg.headers) {
    const m = new RegExp(r.re).exec(rawPath);
    if (!m) continue;
    const groups = { ...(m.groups ?? {}) };
    for (const n of r.unset) state.set(n, []);
    for (const [k, v] of r.set) state.set(k, [...(state.get(k) ?? []), fillModel(v, groups)]);
  }
  const trim = (v) => v.replace(/^[\t\n\r ]+|[\t\n\r ]+$/g, ""); // the Headers API normalizes a value
  return new Map([...state].map(([k, vals]) => [k, vals.length ? trim(vals.join(", ")) : null]));
}

// tryURL is new URL(u, base), or null when it does not parse (a Location
// of "//[x" has no valid host).
function tryURL(u, base) {
  try {
    return new URL(u, base);
  } catch {
    return null;
  }
}

// follow chases redirects from url for a few hops; the last response ends
// the chain, with the URLs visited.
async function follow(r, env, url, ctx, hops = 4) {
  const chain = [url.href];
  let res = await r.fetch(new Request(url), env, ctx);
  while (isRedirect(res) && hops-- > 0) {
    const next = tryURL(res.headers.get("location"), url);
    if (!next || chain.includes(next.href)) return { res, chain: [...chain, String(res.headers.get("location"))], broken: true };
    chain.push(next.href);
    url = next;
    res = await r.fetch(new Request(url), env, ctx);
  }
  return { res, chain, broken: false };
}

const anyRuleMatches = (cfg, rawPath) => [...cfg.redirects, ...cfg.headers].some((r) => new RegExp(r.re).test(rawPath));
const effectiveRouter = (sc) => sc.routerMode && !sc.cfg.assetsOnly;
const isMiss = (o) => o.status === 404 && o.headers["x-tw-asset-miss"] === "1";

// --- properties ---------------------------------------------------------------

// TW_PROP_RUNS raises the runs per property for a longer campaign.
const RUNS = Number(process.env.TW_PROP_RUNS) || 150;
const STATUSES = new Set([200, 301, 302, 303, 304, 307, 308, 404, 405]);
const isRedirect = (o) => [301, 302, 303, 307, 308].includes(o.status);

test("a request never throws, gets a documented status, and only manifest files are read", async () => {
  await fc.assert(
    fc.asyncProperty(scenarioArb, async (sc) => {
      const { out, log } = await run(sc);
      for (const p of log) assert.ok(Object.hasOwn(sc.manifest, p), `the router asked the disk for ${JSON.stringify(p)}, which is not in the manifest`);
      for (const o of out) {
        assert.ok(STATUSES.has(o.status), `${o.q.method} ${o.url.pathname}: status ${o.status}`);
        if (isMiss(o)) assert.ok(effectiveRouter(sc), "a MISS outside router mode");
        if (effectiveRouter(sc) && o.status === 404) assert.ok(isMiss(o), `router mode: a 404 that is not a MISS: ${JSON.stringify(o.headers)}`);
        if (o.q.method !== "GET" && o.q.method !== "HEAD") {
          if (effectiveRouter(sc)) assert.ok(isMiss(o), `${o.q.method} in router mode: ${o.status}`);
          else {
            assert.equal(o.status, 405, `${o.q.method}`);
            assert.equal(o.headers.allow, "GET, HEAD");
          }
        }
        if (o.status === 200 && o.q.method === "GET") {
          assert.ok(o.body.startsWith("file:") && Object.hasOwn(sc.manifest, o.body.slice(5)), `200 with body ${JSON.stringify(o.body)}`);
        }
        if (o.status === 304 || o.q.method === "HEAD") assert.equal(o.body, "");
        if (isRedirect(o)) {
          const loc = o.headers.location;
          assert.ok(loc, "a redirect without a Location");
          assert.doesNotMatch(loc, /[\r\n]/, "CR or LF in a Location");
        }
      }
    }),
    { numRuns: RUNS },
  );
});

test("a request matching no rule gets the response of a router without rules", async () => {
  await fc.assert(
    fc.asyncProperty(scenarioArb, async (sc) => {
      const withRules = await run(sc);
      const without = await run(sc, { ...sc.cfg, redirects: [], headers: [] });
      for (let i = 0; i < sc.reqs.length; i++) {
        const a = withRules.out[i];
        if (anyRuleMatches(sc.cfg, a.url.pathname)) continue;
        const b = without.out[i];
        assert.deepEqual({ status: a.status, headers: a.headers, body: a.body }, { status: b.status, headers: b.headers, body: b.body }, `${a.q.method} ${a.url.pathname}${a.url.search} matches no rule but answers differently`);
      }
    }),
    { numRuns: RUNS },
  );
});

test("run_worker_first, then the first matching redirect rule, with the destination filled in and the query kept", async () => {
  await fc.assert(
    fc.asyncProperty(scenarioArb, async (sc) => {
      const { out } = await run(sc);
      for (const o of out) {
        if (o.q.method !== "GET" && o.q.method !== "HEAD") continue;
        const raw = o.url.pathname;
        if (effectiveRouter(sc) && workerFirstModel(sc.cfg, raw)) {
          assert.ok(isMiss(o), `${raw} is run_worker_first but got ${o.status} ${JSON.stringify(o.headers)}`);
          continue;
        }
        const fr = firstRedirect(sc.cfg, raw);
        if (!fr) continue;
        const to = destModel(fillModel(fr.rule.to, fr.groups));
        if (fr.rule.status !== 200) {
          assert.equal(o.status, fr.rule.status, `${raw}: rule ${fr.rule.from} -> ${fr.rule.to} ${fr.rule.status}`);
          assert.equal(o.headers.location, to.includes("?") ? to : to + o.url.search, `${raw}: Location`);
          continue;
        }
        // A 200 rewrite to a manifest file serves that file at this URL.
        let tp = null;
        try {
          tp = decodeURIComponent(tryURL(to, o.url)?.pathname);
        } catch {}
        if (tp !== null && Object.hasOwn(sc.manifest, tp)) {
          assert.ok(o.status === 200 || o.status === 304, `${raw}: rewrite to ${tp} answered ${o.status}`);
          if (o.status === 200 && o.q.method === "GET") assert.equal(o.body, "file:" + tp);
        }
      }
    }),
    { numRuns: RUNS },
  );
});

test("_headers: replace the default, join values across rules, ! removes", async () => {
  await fc.assert(
    fc.asyncProperty(scenarioArb, async (sc) => {
      const { out } = await run(sc);
      for (const o of out) {
        if ((o.status !== 200 && o.status !== 304) || o.headers.location) continue;
        for (const [name, want] of headersModel(sc.cfg, o.url.pathname)) {
          if (name === "content-length") continue; // the router sets the file's after the rules
          assert.equal(o.headers[name] ?? null, want, `${o.url.pathname}: header ${name}`);
        }
      }
    }),
    { numRuns: RUNS },
  );
});

test("placeholder and splat captures round-trip into the destination, substituted once", async () => {
  const withCaptures = patternArb.filter((p) => p.names.length > 0);
  await fc.assert(
    fc.asyncProperty(
      withCaptures.chain((p) => fc.tuple(fc.constant(p), fillPattern(p.from), fc.constantFrom(301, 302, 307, 308))),
      async ([p, filled, status]) => {
        // A path the URL parser leaves alone (no dot segments, nothing to encode).
        fc.pre(new URL("http://assets.test" + filled.path).pathname === filled.path);
        const to = "/r/" + p.names.map((n) => ":" + n).join("/");
        const cfg = { htmlHandling: "auto-trailing-slash", notFound: "none", runWorkerFirst: false, assetsOnly: true, redirects: [{ from: p.from, re: p.re, to, status }], headers: [] };
        const r = await router({}, cfg);
        const res = await r.fetch(new Request("http://assets.test" + filled.path), filesEnv({}, []), { props: {} });
        assert.equal(res.status, status, `${p.from} on ${filled.path}`);
        assert.equal(res.headers.get("location"), destModel("/r/" + p.names.map((n) => filled.values[n]).join("/")), `${p.from} on ${filled.path}`);
      },
    ),
    { numRuns: RUNS * 3 },
  );
});

test("fill leaves a name the pattern does not capture, and a port, alone", async () => {
  const cfg = {
    htmlHandling: "none",
    notFound: "none",
    runWorkerFirst: false,
    assetsOnly: true,
    redirects: [
      { from: "/a/*", re: "^/a/(?<splat>.*)$", to: "/b/:nope/:splat", status: 302 },
      { from: "/p/:id", re: "^/p/(?<id>[^/]+)$", to: "https://example.com:8443/:id", status: 301 },
    ],
    headers: [],
  };
  const r = await router({}, cfg);
  let res = await r.fetch(new Request("http://assets.test/a/:id/x"), filesEnv({}, []), { props: {} });
  assert.equal(res.headers.get("location"), "/b/:nope/:id/x"); // the capture's ":id" is not expanded again
  res = await r.fetch(new Request("http://assets.test/p/7?q=1"), filesEnv({}, []), { props: {} });
  assert.equal(res.headers.get("location"), "https://example.com:8443/7?q=1");
});

test("ETag: If-None-Match with the file's ETag, W/ it, or * gives 304; another value gives the file", async () => {
  await fc.assert(
    fc.asyncProperty(scenarioArb, async (sc) => {
      const { out } = await run(sc);
      const r = await router(sc.manifest, sc.cfg);
      const env = filesEnv(sc.manifest, []);
      for (const o of out) {
        if (o.status !== 200 || o.q.method !== "GET" || o.q.inm || anyRuleMatches(sc.cfg, o.url.pathname)) continue;
        const tag = o.headers.etag;
        assert.equal(tag, `"${sc.manifest[o.body.slice(5)]}"`, `${o.url.pathname}: ETag is the manifest's`);
        for (const [inm, want] of [[tag, 304], ["W/" + tag, 304], ["*", 304], [`"other", ${tag}`, 304], ['"other"', 200]]) {
          const req = new Request(o.url, { headers: { "if-none-match": inm, ...(o.q.navigate ? { "sec-fetch-mode": "navigate" } : {}) } });
          const res = await r.fetch(req, env, { props: { router: sc.routerMode } });
          assert.equal(res.status, want, `${o.url.pathname} with If-None-Match: ${inm}`);
          if (want === 304) assert.equal(res.headers.get("etag"), tag);
        }
      }
    }),
    { numRuns: RUNS },
  );
});

test("a redirect to a path destination stays on this site", async () => {
  await fc.assert(
    fc.asyncProperty(scenarioArb, async (sc) => {
      const { out } = await run(sc);
      for (const o of out) {
        if (!isRedirect(o)) continue;
        const fr = firstRedirect(sc.cfg, o.url.pathname);
        if (!fr || !fr.rule.to.startsWith("/")) continue;
        const loc = o.headers.location;
        const u = tryURL(loc, o.url);
        assert.ok(u !== null && u.origin === o.url.origin, `rule ${fr.rule.from} -> ${fr.rule.to}: ${o.url.pathname} redirects to ${loc}`);
      }
    }),
    { numRuns: RUNS },
  );
});

// Committed example (issue #1007): a splat capture starting with "/" must
// not make a path destination protocol-relative (//host/...), which would
// send the browser off-site. As on Cloudflare, runs of slashes collapse.
test("a splat starting with a slash does not make a path destination protocol-relative", async () => {
  const cfg = { htmlHandling: "none", notFound: "none", runWorkerFirst: false, assetsOnly: true, redirects: [{ from: "/docs/*", re: "^/docs/(?<splat>.*)$", to: "/:splat", status: 302 }], headers: [] };
  const r = await router({}, cfg);
  const res = await r.fetch(new Request("http://assets.test/docs//evil.example/x"), filesEnv({}, []), { props: {} });
  assert.equal(res.status, 302);
  const loc = res.headers.get("location");
  assert.equal(loc, "/evil.example/x");
});

// --- findings -------------------------------------------------------------------

// html_handling may redirect twice (drop-trailing-slash: /x.html/ -> /x.html
// -> /x), so the chain is followed; it must end at a file.
test("an html_handling redirect chain ends at a file", async () => {
  await fc.assert(
    fc.asyncProperty(scenarioArb, async (sc) => {
      const cfg = { ...sc.cfg, redirects: [], headers: [], runWorkerFirst: false, notFound: "none" };
      const { out } = await run({ ...sc, cfg });
      const r = await router(sc.manifest, cfg);
      const env = filesEnv(sc.manifest, []);
      for (const o of out) {
        if (!isRedirect(o) || o.q.method !== "GET") continue;
        const f = await follow(r, env, o.url, { props: { router: sc.routerMode } });
        assert.ok(!f.broken && f.res.status === 200, `${f.chain.join(" -> ")} answers ${f.res.status} (issue #1008)`);
      }
    }),
    { numRuns: RUNS },
  );
});

// Regression (issue #1008): html_handling works on the decoded path, and
// its redirect target is re-encoded segment by segment (as Cloudflare's
// asset worker does), so a file whose name holds "%", "?", "#" or
// non-ASCII redirects to a URL that comes back to it, with the request's
// query kept. Before the fix the Location was the decoded name (/100%,
// /q?, /a#b), and a name outside Latin-1 made Node's Headers throw.
const ODD = {
  "/100%.html": "a".repeat(32),
  "/q?.html": "b".repeat(32),
  "/a#b.html": "c".repeat(32),
  "/caf\u00e9.html": "d".repeat(32),
  "/\u65e5/index.html": "e".repeat(32),
};
const ODD_REDIRECTS = {
  "auto-trailing-slash": [
    ["/100%25.html", "/100%25"],
    ["/q%3F.html", "/q%3F"],
    ["/a%23b.html", "/a%23b"],
    ["/caf%C3%A9.html", "/caf%C3%A9"],
    ["/caf%c3%a9.html", "/caf%C3%A9"],
    ["/%E6%97%A5/index.html", "/%E6%97%A5/"],
    ["/%E6%97%A5", "/%E6%97%A5/"],
    ["/100%25.html?x=1", "/100%25?x=1"],
  ],
  "drop-trailing-slash": [
    ["/100%25.html", "/100%25"],
    ["/q%3F.html", "/q%3F"],
    ["/a%23b.html", "/a%23b"],
    ["/caf%C3%A9.html", "/caf%C3%A9"],
    ["/%E6%97%A5/index.html", "/%E6%97%A5"],
    ["/%E6%97%A5/", "/%E6%97%A5"],
  ],
  "force-trailing-slash": [
    ["/100%25.html", "/100%25/"],
    ["/q%3F", "/q%3F/"],
    ["/a%23b.html", "/a%23b/"],
    ["/caf%C3%A9.html", "/caf%C3%A9/"],
    ["/%E6%97%A5/index.html", "/%E6%97%A5/"],
    ["/%E6%97%A5", "/%E6%97%A5/"],
  ],
};
for (const [mode, cases] of Object.entries(ODD_REDIRECTS)) {
  test(`html_handling ${mode} redirects keep the path percent-encoded`, async () => {
    const cfg = { htmlHandling: mode, notFound: "none", runWorkerFirst: false, assetsOnly: true, redirects: [], headers: [] };
    const r = await router(ODD, cfg);
    const env = filesEnv(ODD, []);
    for (const [p, want] of cases) {
      const res = await r.fetch(new Request("http://assets.test" + p), env, { props: {} });
      assert.equal(res.status, 307, p);
      const loc = res.headers.get("location");
      assert.equal(loc, want, p);
      const hop = await r.fetch(new Request(new URL(loc, "http://assets.test")), env, { props: {} });
      assert.equal(hop.status, 200, `${p} -> ${loc}`);
    }
  });
}
