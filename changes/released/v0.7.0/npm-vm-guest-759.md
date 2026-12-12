---
kind: feature
upgrade: []
---
An npm install of tailworks can now run the microVM tier and containers.
The microVM guest (the guest kernel and image, and on Linux Firecracker and
the jailer) ships as an opt-in npm package per platform,
`@tailworks/vm-darwin-arm64`, `@tailworks/vm-linux-arm64` or
`@tailworks/vm-linux-amd64`, made from the same signed release tarball and
published at the same version:
`npm install -g tailworks@<version> @tailworks/vm-<os>-<arch>@<version>`,
then `tw down && tw up`. On Linux, `tw host setup --microvm` (run with
sudo as `tw doctor` prints it) installs Firecracker and the jailer from it. tw uses the guest
only at its own version; `tw doctor` names the package to add (or the
version to install) when it is missing or stale, including in the
`containers` row, and the npm upgrade and uninstall commands include it
when it is installed.
