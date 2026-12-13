// The sidebar is docs/README.md (the docs map), read at build time, so the two
// can't disagree: one group per "## " section, in order; in "Start here by
// role" one sub-group per role bullet. An item is a link to a page; its text
// is the link text, or the page's title when the link text is a file name.
import fs from 'node:fs'
import path from 'node:path'

const LINK = /\[((?:[^\[\]]|\[[^\]]*\])+)\]\(([^)\s]+)\)/g

function pageTitle(root, rel) {
  const src = fs.readFileSync(path.join(root, rel), 'utf8')
  const m = src.match(/^#\s+(.+)$/m)
  return m ? m[1].replace(/`/g, '').trim() : rel
}

// docs-relative link -> site route (no .md, README -> index, lowercase).
function route(rel) {
  return ('/' + rel.replace(/\.md$/, '').replace(/(^|\/)README$/, '$1')).toLowerCase()
}

function items(root, pages, text) {
  const out = []
  const seen = new Set()
  for (const [, label, href] of text.matchAll(LINK)) {
    if (/^[a-z]+:/i.test(href)) continue
    const [p, hash] = href.split('#')
    if (!p.endsWith('.md')) continue
    const rel = path.posix.normalize(path.posix.join('docs', p))
    if (rel === 'README.md' || rel.startsWith('..')) continue // the home page is in the nav
    if (!pages.has(rel)) continue // not a page: no sidebar entry (and a dead link VitePress reports)
    const key = rel + '#' + (hash ?? '')
    if (seen.has(key)) continue
    seen.add(key)
    const plain = label.replace(/`/g, '').replace(/^./, (c) => c.toUpperCase())
    out.push({
      text: /\.md(#.*)?$/.test(plain) && !hash ? pageTitle(root, rel) : plain,
      link: route(rel) + (hash ? '#' + hash : ''),
    })
  }
  return out
}

export function sidebarFromDocsMap(root, pages) {
  const src = fs.readFileSync(path.join(root, 'docs/README.md'), 'utf8')
  const groups = []
  for (const section of src.split(/^## /m).slice(1)) {
    const nl = section.indexOf('\n')
    const title = section.slice(0, nl).trim()
    const body = section.slice(nl + 1)
    // Bullets that start with a bold lead ("- **You run the machines.**") are
    // sub-groups.
    const bullets = body.split(/^- /m).slice(1)
    if (bullets.length && bullets.every((b) => b.startsWith('**'))) {
      groups.push({
        text: title,
        collapsed: false,
        items: bullets.map((b) => ({
          text: b.match(/^\*\*(.+?)\.?\*\*/)[1],
          collapsed: true,
          items: items(root, pages, b),
        })),
      })
    } else {
      groups.push({ text: title, collapsed: false, items: items(root, pages, body) })
    }
  }
  if (!groups.length) throw new Error('site: no "## " sections in docs/README.md for the sidebar')
  return [{ text: 'Docs map', link: '/docs/' }, ...groups]
}
