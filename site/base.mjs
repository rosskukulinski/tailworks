// Where the docs site is served: https://rosskukulinski.github.io/tailworks/.
// A custom domain (issue #872) is this one line: '/' instead of '/tailworks/',
// plus site/public/CNAME with the domain. SITE_BASE overrides it for one build.
export const SITE_BASE = process.env.SITE_BASE ?? '/tailworks/'
