// The tailworks docs site (issue #856): VitePress rendering the repo's own
// Markdown in place. Nothing is copied into site/: srcDir is the repo root and
// PAGES below picks the files that become pages. Links in the Markdown stay
// relative so GitHub and `tw docs` keep working; repoLinks rewrites the ones
// that leave the site to GitHub blob URLs at build time, and check-links.mjs
// fails the build on a broken anchor (VitePress itself fails on a dead page
// link: ignoreDeadLinks stays false).
import fs from 'node:fs'
import path from 'node:path'
import { fileURLToPath } from 'node:url'
import { defineConfig } from 'vitepress'
import type { Plugin } from 'vite'
import { deadRepoLinks, githubHTML, repoLinks, slugify } from './repo-links.mjs'
import { sidebarFromDocsMap } from './sidebar.mjs'
import { SITE_BASE } from '../base.mjs'

export const REPO = 'https://github.com/rosskukulinski/tailworks'
const ROOT = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '../..')

// The pages: everything else in the repo is excluded, and links to it go to GitHub.
const TOP_FILES = ['README.md', 'SECURITY.md', 'CONTRIBUTING.md', 'CODE_OF_CONDUCT.md', 'CHANGELOG.md']
const TOP_DIRS = ['docs', 'security']

function walk(dir: string, out: string[]) {
  for (const e of fs.readdirSync(path.join(ROOT, dir), { withFileTypes: true })) {
    const rel = path.posix.join(dir, e.name)
    if (e.isDirectory()) {
      if (e.name === 'testdata' || e.name === 'node_modules') continue
      // security/*.md only: its subdirectories are working notes.
      if (dir === 'security') continue
      walk(rel, out)
    } else if (e.name.endsWith('.md')) out.push(rel)
  }
  return out
}
export const PAGES = new Set<string>([...TOP_FILES, ...TOP_DIRS.flatMap((d) => walk(d, []))])

// Everything at the top level that isn't a page source, plus anything under
// docs/ and security/ that walk() skipped.
const srcExclude = fs
  .readdirSync(ROOT)
  .filter((n) => !TOP_FILES.includes(n) && !TOP_DIRS.includes(n))
  .flatMap((n) => [n, `${n}/**`])
  .concat(['**/testdata/**', '**/node_modules/**', 'security/*/**'])

// URLs: README.md files become the index of their directory, and paths are
// lowercased (docs/INSTALL.md is served at docs/install).
const rewrites: Record<string, string> = {}
for (const p of PAGES) {
  const to = p.replace(/(^|\/)README\.md$/, '$1index.md').toLowerCase()
  if (to !== p) rewrites[p] = to
}

// The pages live outside site/, so a bare import in a compiled page (vue,
// vue/server-renderer) would resolve from the repo root's node_modules, which
// doesn't have them. Resolve it as if site/ imported it: the same module,
// externalised the same way in the SSR build.
function resolveFromSite(): Plugin {
  const SITE = path.join(ROOT, 'site')
  return {
    name: 'tailworks-resolve-from-site',
    enforce: 'pre',
    async resolveId(id, importer, options) {
      if (!importer || importer.startsWith(SITE + path.sep) || /^[./\0]/.test(id) || path.isAbsolute(id)) return null
      return this.resolve(id, path.join(SITE, 'package.json'), { ...options, skipSelf: true })
    },
  }
}

// The footer's author line is README's own disclaimer paragraph, so the two
// can't drift.
function authorLine(): string {
  const readme = fs.readFileSync(path.join(ROOT, 'README.md'), 'utf8')
  const para = readme.split(/\n\s*\n/).find((p) => /^tailworks is a\b/.test(p) && /Tailscale\s+Inc\./.test(p))
  if (!para) throw new Error('site: no "tailworks is a ... Tailscale Inc." paragraph in README.md for the footer')
  return para.replace(/\s+/g, ' ').trim()
}

export default defineConfig({
  title: 'tailworks',
  description: 'Run Cloudflare Workers apps on your own machines, on your Tailscale tailnet.',
  base: SITE_BASE,
  srcDir: '..',
  srcExclude,
  rewrites,
  cleanUrls: true,
  lastUpdated: false,
  ignoreDeadLinks: false,
  buildEnd() {
    if (deadRepoLinks.size) {
      throw new Error(`site: links to paths that don't exist:\n  ${[...deadRepoLinks].sort().join('\n  ')}`)
    }
  },
  vite: {
    // The pages live outside site/, so bare imports from them (vue, for one)
    // must resolve from site/node_modules, not the repo root's workspace.
    plugins: [resolveFromSite()],
    // The local search index (every page's text) is one ~2 MB chunk, loaded
    // only when the search box opens.
    build: { chunkSizeWarningLimit: 4096 },
  },
  markdown: {
    anchor: { slugify },
    // tailscale's policy file format; GitHub highlights it as JSON with comments.
    languageAlias: { hujson: 'jsonc' },
    config(md) {
      md.use(githubHTML)
      md.use(repoLinks, { root: ROOT, pages: PAGES, rewrites, repo: REPO })
    },
  },
  themeConfig: {
    nav: [
      { text: 'Docs', link: '/docs/' },
      { text: 'CLI reference', link: '/docs/cli' },
      { text: 'Compatibility', link: '/docs/compat' },
      { text: 'Changelog', link: '/changelog' },
      { text: 'GitHub', link: REPO },
    ],
    sidebar: { '/': sidebarFromDocsMap(ROOT, PAGES) },
    socialLinks: [{ icon: 'github', link: REPO }],
    search: { provider: 'local' },
    editLink: {
      pattern: `${REPO}/edit/master/:path`,
      text: 'Edit this page on GitHub',
    },
    outline: { level: [2, 3] },
    footer: {
      message: `Released under the <a href="${REPO}/blob/master/LICENSE">BSD-3-Clause licence</a>.`,
      copyright: authorLine(),
    },
  },
})
