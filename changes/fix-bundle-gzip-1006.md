---
kind: fix
upgrade: [protocol]
---
A deployment bundle is a plain tar everywhere now (issue #1006). The API
described it as "tar, optionally gzipped", and tw-mgmt did read a gzipped
one, but no host could unpack it, so a gzipped upload was accepted and
then failed on every host. tw-mgmt now refuses a gzipped bundle at deploy
and dry run with `400 bad_bundle` and a message that names gzip, and the
API spec says a plain tar. `tw deploy` has always uploaded a plain tar, so
nothing changes for it; only a client that gzipped bundles itself, which
never produced a working deployment, has to stop.

Operator action: none.
