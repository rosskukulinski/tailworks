---
kind: security
upgrade: [protocol]
---
tw-mgmt now reads a deployment bundle's `tailworks.jsonc` and
`wrangler.jsonc` / `wrangler.json` from the bundle's root only, which is
where hosts read them. Before, it took the shallowest file with that name
anywhere in the tar (for example `app/tailworks.jsonc`). It could then
place, fence and schedule crons for a config that hosts never ran. mgmt
also now checks the tar the way hosts unpack it. A bundle with an
escaping or absolute path, a backslash or control character in a name, a
symlink or another non-regular entry, or more than the bundle size limit
is refused with `400 bad_bundle` at deploy and dry run. Before, mgmt
accepted the deploy and it then failed on every host. Bundles built by
`tw deploy` are unaffected: it writes the config files at the root.
