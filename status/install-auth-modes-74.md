# install-auth-modes-74: microVM tier gets its own page

Follow-up to #74 (closed; every item had landed). INSTALL.md was 1,138
lines, and the Linux and macOS microVM-tier sections at its end were about
230 of them.

- New `docs/microvm.md`: both sections moved verbatim under
  "Linux (Firecracker, KVM)" and "macOS (Virtualization.framework)", with a
  short intro. Links inside them that pointed into INSTALL.md now say so.
- INSTALL.md (1,138 → 913 lines) keeps a four-line "The microVM tier"
  section that points to the new page, so the existing heading still
  resolves.
- Every link to the old anchors (`#linux-the-microvm-tier-firecracker-kvm`,
  `#macos-the-microvm-tier-virtualizationframework`,
  `#one-time-setup-the-only-sudo`) is repointed: INSTALL.md, concepts,
  containers, footprint, install-testing, security-model, tailworks-jsonc.
- Listed in `docs/README.md` and `llms.txt` (`TestLLMsTxt`).
- The macOS `side_channels` hint in `tw doctor`
  (`cmd/tw/doctor_sidechannel_other.go`) now names `docs/microvm.md`.

Left alone: release notes in `internal/catalog/releases/` (historical), and
the npm guest-package README's INSTALL.md link (still valid; changing it
would need `make npm-cli-test`).

## Tests

- `make lint test`: lint ok. One failure, `TestResolveDevPort`, is a
  port-pick race unrelated to this change (filed as #802). It passed in 3
  isolated reruns and in a full `go test ./cmd/tw -count=1` rerun.
- `make changes-check`: ok, no upgrade-relevant paths.
