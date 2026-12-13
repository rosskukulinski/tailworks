// check-links.mjs: after `vitepress build`, fail on a link inside the site
// whose page or #anchor doesn't exist. VitePress checks that a linked page
// exists but not the anchor; the docs link to headings (GitHub's slugs) and
// to <a id> anchors (most of them in COMPAT.md's tables), so check both
// against the ids in the built HTML.
import fs from 'node:fs'
import path from 'node:path'
import { fileURLToPath } from 'node:url'
import { SITE_BASE as BASE } from './base.mjs'

const DIST = path.join(path.dirname(fileURLToPath(import.meta.url)), '.vitepress/dist')

function htmlFiles(dir, out = []) {
  for (const e of fs.readdirSync(dir, { withFileTypes: true })) {
    const p = path.join(dir, e.name)
    if (e.isDirectory()) htmlFiles(p, out)
    else if (e.name.endsWith('.html')) out.push(p)
  }
  return out
}

const decode = (s) => {
  try {
    return decodeURIComponent(s)
  } catch {
    return s
  }
}

const files = htmlFiles(DIST)
const ids = new Map()
for (const f of files) {
  const html = fs.readFileSync(f, 'utf8')
  ids.set(f, new Set([...html.matchAll(/\sid="([^"]+)"/g)].map((m) => decode(m[1]))))
}

// A site URL path -> the HTML file that serves it (cleanUrls).
function fileFor(urlPath) {
  let p = decode(urlPath.slice(BASE.length))
  if (p === '' || p.endsWith('/')) p += 'index'
  p = p.replace(/\.html$/, '')
  const f = path.join(DIST, p + '.html')
  return fs.existsSync(f) ? f : null
}

const broken = []
for (const f of files) {
  const rel = path.relative(DIST, f)
  for (const [, href] of fs.readFileSync(f, 'utf8').matchAll(/\shref="([^"]*)"/g)) {
    let target, hash
    if (href.startsWith('#')) {
      ;[target, hash] = [f, href.slice(1)]
    } else if (href.startsWith(BASE)) {
      const [p, h] = href.split('#')
      if (/\.[a-z0-9]+$/i.test(p) && !p.endsWith('.html')) continue // an asset
      target = fileFor(p)
      hash = h
      if (!target) {
        broken.push(`${rel}: ${href} (no such page)`)
        continue
      }
    } else continue
    if (hash && !ids.get(target).has(decode(hash))) broken.push(`${rel}: ${href} (no #${decode(hash)} on that page)`)
  }
}

if (broken.length) {
  console.error(`site: ${broken.length} broken link(s) in the built site:\n  ${broken.sort().join('\n  ')}`)
  process.exit(1)
}
console.log(`site: links and anchors OK (${files.length} pages)`)
