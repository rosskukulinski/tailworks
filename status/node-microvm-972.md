Last update: 2026-12-19 16:20 PT. `runtime: "node"` runs in the microVM tier (#972); `make e2e-vz` green on mini.

# Node apps in the microVM tier (issue #972)

Decisions (maintainer, 2026-12-12, on #972): Node 24 LTS in the shared
guest image, pinned by sha256; the caller key and the egress proxy stay on
the host, egress through the gVisor gateway; the heap is capped to fit the
host-wide VM memory. ADR-062 is amended (decision 6 replaced), dated
2026-12-19.

## What's built

- **Guest image** (`guest/build-image.sh`, `guest/inputs.sh`): `bin/node`
  of the nodejs.org `node-v24.24.0-linux-{x64,arm64}.tar.gz`
  (sha256-pinned) at `/usr/bin/node`, its LICENSE at
  `/usr/share/doc/nodejs/LICENSE`, its libstdc++/libgcc_s from the pinned
  ubuntu-base (license trail through `guest/rootfs-packages.sh` as for the
  rest); `manifest.json` `"nodejs"` records version, tarball, sha256 and
  license; `scripts/third-party-notices.mjs` names it in
  ROOTFS-SOURCE.md and THIRD_PARTY_NOTICES. The arm64 image is 395 MB
  (an older build here was 203 MB; workerd and Pyodide moved since, so
  Node accounts for roughly 120 MB of it).
- **Guest agent** (`guest/tw-guestd/node_linux.go`): `GuestConfig.Node`
  (`guest/proto/node.go`) makes guestd run the app instead of workerd, as
  the unprivileged workerd user in AppDir, with the host's environment;
  it prepends `--max-old-space-size` = `HeapPercent` of MemTotal, reports
  "ready" once `GET <node.health>` on 127.0.0.1:8080 answers, and restarts
  the app with the process tier's backoff (250 ms doubling to 10 s, reset
  after 30 s up), never giving up.
- **hostd** (`hostd/nodevm.go`, small hooks in `workload.go`,
  `restart.go`, `http.go`, `node.go`): `tierFor` no longer forces Node apps
  into the process tier. `startNodeVMInstance` writes the bundle as the
  config drive, attaches the workload's encrypted volume (`TW_DATA_DIR`,
  `HOME`), and boots the VM; `bootSpec` makes a fresh caller key and proxy
  credential per boot. hostd's `nodeIngress` signs `x-tw-caller` and dials
  the guest; the gateway serves `nodeEgress` on `proto.EgressNode` (3131)
  and nothing else, so status says `egress enforced`. Heap cap: 60% of the
  guest RAM unless `node.args`/`NODE_OPTIONS` set one. Node guests always
  boot cold (`vm_linux.go` skips the pool and snapshot restores).
  `node.listen: "unix"` is refused in the tier (`bad_bundle`); secrets are
  refused as for every microVM workload. A guest image without `"nodejs"`
  in its manifest is refused with a clear error.
- **Docs:** `docs/node-tier.md` "In a microVM" (replaces the #972 gap),
  ADR-062 amendment + index row, ADR-069 note, COMPAT, security-model,
  tailworks-jsonc, errors (`bad_bundle` now also from hostd), `tw doctor`
  `node_egress` fix hint. Release note: `changes/node-microvm-972.md`.

## Tests (mini, Apple silicon, 2026-12-19)

- `TW_DEV_VM=twd-dev make e2e-vz`: PASS. hostd/vm vz tests all pass;
  e2e/vm: every test passes including the new `TestNodeVM` (deploy 2.2 s
  cold; Serves, CallerSigned (forged header stripped), EgressViaProxy (echo
  sees the workload node), EgressEnforced (1.1.1.1:80/443, a tailnet
  peer's IP, gateway:3129/3130/22 all ECONNREFUSED and recorded in
  `Refused()`), RestartAndRedeploy (VM kill → new VM in 1.1 s with fresh
  secrets; fsync'd data on the volume survives the kill and a redeploy),
  HeapCap (`--max-old-space-size=290` of a 485 MiB MemTotal, V8
  heap_size_limit 293 MiB, Node v24.24.0, uid 1000)).
- `go test ./guest/...` in Lima twd-dev (linux/arm64): PASS
  (`TestNodeArgv`, `TestNodeBackoff`).
- `make lint`: PASS. `make test`: PASS.
- `make e2e-upgrade`: PASS (`TestUpgradePreviousToCandidate`; `make
  changes-check` calls the branch upgrade-relevant: guest protocol +
  guest inputs).
- `make e2e-vm` on amd64 KVM (`twd-amd64`): **skipped**, the host was not
  reachable (its QEMU VM on the NAS is stopped; not started for this).

## Gaps / next

- No per-workload memory setting (decision 3: later); the heap cap
  follows `-vm-mem-mib`.
- Secrets are refused in the microVM tier (as for workerd guests).
- Node guests don't use the warm pool or snapshots (cold boot ~2 s on vz).
- In-guest restarts don't show in hostd's `Restarts`/crashloop status;
  only VM-level exits do.
- Upgrade behaviour: on a tenant whose tier is microvm, Node apps move
  from the process tier to microVMs when they next start (release note
  "Operator action").
