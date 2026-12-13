// Markdown helpers for rendering the repo's Markdown as a site without
// changing it.
//
// repoLinks: a markdown-it plugin for relative links. A link to a page of the
// site becomes a root-relative link to the page's URL (rewrites maps README.md
// to index.md and lowercases paths; VitePress then adds the base and fails
// the build if the page doesn't exist).
// A link to any other file or directory in the repo (../scripts/get.sh,
// ../status/) is rewritten to its GitHub blob or tree URL. A link to a path
// that doesn't exist is recorded; config.mts fails the build on it.
//
// slugify: heading ids the way GitHub makes them, since the docs' anchors are
// written for GitHub. markdown-it-anchor adds -1, -2 for a repeat, as GitHub does.
import fs from 'node:fs'
import path from 'node:path'
import { slug } from 'github-slugger'

export function slugify(s) {
  return slug(s)
}

export const deadRepoLinks = new Set()

const ABSOLUTE = /^([a-z][a-z0-9+.-]*:|\/\/|\/|#)/i

export function repoLinks(md, { root, pages, rewrites, repo }) {
  const page = (rel, rest) => '/' + (rewrites[rel] ?? rel) + rest

  function rewrite(href, env) {
    if (!href || ABSOLUTE.test(href)) return href
    const i = href.search(/[?#]/)
    const p = i < 0 ? href : href.slice(0, i)
    const rest = i < 0 ? '' : href.slice(i)
    if (!p) return href
    const from = env.path
    if (!from) return href
    let target
    try {
      target = path.resolve(path.dirname(from), decodeURI(p))
    } catch {
      return href
    }
    const rel = path.relative(root, target).split(path.sep).join('/')
    if (rel.startsWith('..')) return href
    // A page, or a directory whose README.md is a page.
    if (pages.has(rel)) return page(rel, rest)
    const index = path.posix.join(rel, 'README.md')
    if (pages.has(index)) return page(index, rest)
    if (!fs.existsSync(target)) {
      deadRepoLinks.add(`${path.relative(root, from)}: ${href} (no ${rel} in the repo)`)
      return href
    }
    const kind = fs.statSync(target).isDirectory() ? 'tree' : 'blob'
    return `${repo}/${kind}/master/${rel.replace(/\/$/, '')}${rest}`
  }

  const htmlHref = /(\shref\s*=\s*)(["'])([^"']*)\2/gi
  function rewriteHTML(content, env) {
    return content.replace(htmlHref, (m, pre, q, href) => `${pre}${q}${rewrite(href, env)}${q}`)
  }

  md.core.ruler.push('tailworks_repo_links', (state) => {
    const env = state.env
    for (const tok of state.tokens) {
      if (tok.type === 'html_block') tok.content = rewriteHTML(tok.content, env)
      for (const t of tok.children ?? []) {
        if (t.type === 'link_open') {
          const href = t.attrGet('href')
          const out = rewrite(href, env)
          if (out !== href) t.attrSet('href', out)
        } else if (t.type === 'html_inline') {
          t.content = rewriteHTML(t.content, env)
        }
      }
    }
  })
}

// githubHTML: render raw HTML the way GitHub's sanitizer lets through, and
// nothing that Vue would compile. VitePress compiles every page as a Vue
// template, so prose like "status/<branch>.md" (an unknown tag to Vue) or
// "{{" breaks the build, though GitHub shows it fine. Tags outside GitHub's
// allowlist are shown as text, and "{{" in text and inline code is escaped.
const GITHUB_TAGS = new Set(
  ('a abbr b bdo blockquote br caption center cite code dd del details dfn div dl dt em figcaption figure ' +
    'h1 h2 h3 h4 h5 h6 hr i img ins kbd li mark ol p picture pre q rp rt ruby s samp small source span ' +
    'strike strong sub summary sup table tbody td tfoot th thead time tr tt ul var video audio wbr')
    .split(' '),
)

function allowedHTML(content) {
  const m = content.match(/^\s*<\/?([A-Za-z][A-Za-z0-9-]*)/)
  if (!m) return /^\s*<!--/.test(content) // comments pass; anything else is text
  return GITHUB_TAGS.has(m[1].toLowerCase())
}

const escapeHTML = (s) => s.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;')
const escapeMustache = (s) => s.replace(/\{\{/g, '&#123;&#123;').replace(/\}\}/g, '&#125;&#125;')

export function githubHTML(md) {
  md.core.ruler.push('tailworks_github_html', (state) => {
    for (const tok of state.tokens) {
      if (tok.type === 'html_block' && !allowedHTML(tok.content)) {
        tok.content = `<p>${escapeHTML(tok.content.trim())}</p>\n`
      }
      for (const t of tok.children ?? []) {
        if (t.type === 'html_inline' && !allowedHTML(t.content)) t.type = 'text'
      }
    }
  })
  const text = md.renderer.rules.text
  md.renderer.rules.text = (tokens, idx, ...rest) => escapeMustache(text(tokens, idx, ...rest))
  const code = md.renderer.rules.code_inline
  md.renderer.rules.code_inline = (tokens, idx, ...rest) => escapeMustache(code(tokens, idx, ...rest))
}
