---
kind: security
upgrade: []
---
tw-mgmt now checks the version and file name of a release artifact
(`GET`/`PUT /v1/releases/{version}/artifacts/{name}`) against the shapes the
API spec allows, refuses anything else with `400 bad_request` (audited as a
`deny`, code `release_artifact_path`), and opens the file through the
release directory only. Before this the spec's patterns were not enforced
at runtime, so a registered host could read files outside the release
directory that tw-mgmt can read, its state directory included, and an admin
could write files there.

Operator action: if you registered hosts you do not fully control, treat
tw-mgmt's state directory as having been readable by them until you
upgrade: rotate each tenant's mint credential (INSTALL.md, "To rotate or
upgrade the client"), expire tw-mgmt's node key in the Tailscale admin
console and run `tw up` again, and change the values of Worker secrets that
matter. There is no command to rotate the custody key yet; a copy of the
state directory decrypts the secrets sealed with it.
