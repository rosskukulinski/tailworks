---
name: tw-install
description: Use when the user asks you to install tailworks (the `tw` CLI) on this machine, or to check, repair or upgrade an existing install. Covers the platform check, the verified install paths (npm or the signed release tarball), tw doctor, a local smoke test, the agent skills, and handing `tw up` to the user.
---

# Install tailworks on this machine

tailworks runs Cloudflare-style Workers and Durable Objects on the user's
own machines, each one a node on their Tailscale tailnet. It is driven by
the `tw` CLI. This skill installs `tw`, checks the machine, proves it works
locally, and then hands the user the one step that needs their tailnet
credentials (`tw up`).

Work through the steps in order. Tell the user what you are doing as you
go, and stop at the first step that fails: say what failed and why, and
don't work around it.

Rules for the whole install:

- **Credentials stay with the user.** Never ask for, read, store or pass
  an OAuth client secret, auth key or API key. `tw up` asks the user for
  the secret on their own terminal.
- **Verified install paths only.** Install with npm or with `get.sh`
  (step 3). Never skip, disable or work around a signature or checksum
  check, and don't build from source unless the user asks you to.
- **Ask before writing outside `~/.tailworks`** (a shell profile, the
  agents' skill directories) and before anything that needs `sudo`.

## 1. Check the platform

Supported: macOS 14 or later on Apple silicon, and Linux on arm64 or
amd64 with glibc 2.35 or later. Nothing else: not Windows (not even for
the CLI), not WSL2, not Intel Macs, not musl distributions such as
Alpine.

```sh
uname -s; uname -m                  # Darwin arm64, or Linux aarch64 / x86_64
sw_vers -productVersion             # macOS: 14 or later
sysctl -n hw.optional.arm64         # macOS: 1 on Apple silicon, even in a Rosetta shell where uname -m says x86_64
ldd --version 2>&1 | head -n 1      # Linux: glibc 2.35 or later (musl: unsupported)
uname -r                            # Linux: "microsoft" or "WSL" in it means WSL2: unsupported
```

On an unsupported platform, stop and tell the user it isn't supported,
and why. Point them at the prerequisites:
https://github.com/rosskukulinski/tailworks/blob/master/docs/INSTALL.md#prerequisites

## 2. Reuse what's already there

```sh
tw version --json || ~/.tailworks/bin/tw version --json
```

If either works, tailworks is already installed: don't install it again.
Instead:

```sh
tw version --check      # is a newer release out? prints the upgrade command for how this tw was installed
tw doctor --json        # is this machine healthy?
```

Then act on the doctor output as in step 5, and carry on from there.
Upgrade only if the user wants to, with the
command `tw version --check` printed (`tw upgrade` for a tarball install;
for npm, `tw backup` first and the npm command it prints). An upgrade of a
machine that runs `tw up` restarts tailworks, so tell the user that first.
More: https://github.com/rosskukulinski/tailworks/blob/master/docs/upgrading.md

## 3. Install

Both paths install the same signed binaries, and the state is in
`~/.tailworks` either way.

**With Node.js 18 or later** (`node --version`):

```sh
npm install -g tailworks
```

If npm fails with `EACCES` (its global directory belongs to root), don't
use `sudo`: use the tarball path below instead, or let the user fix their
npm prefix.

**Without Node.js** (or if the user prefers the release tarball, which
also has the microVM tier and upgrades with `tw upgrade`):

```sh
curl -fsSL https://raw.githubusercontent.com/rosskukulinski/tailworks/master/scripts/get.sh | sh
```

`get.sh` downloads the latest release, checks that its `SHA256SUMS` is
signed by a pinned tailworks release key and that the tarball matches it,
refuses an unsigned or tampered release, and installs into `~/.tailworks`
without `sudo`. If it fails, show the user its error and stop. Don't
retry with `TW_ALLOW_UNSIGNED` or any other override.

## 4. Put `tw` on PATH (tarball install)

The tarball installs `tw` into `~/.tailworks/bin`, and `get.sh` doesn't
edit the shell profile. Until `PATH` has it, call `~/.tailworks/bin/tw`
by its full path.

Ask the user before you add this line to their shell profile
(`~/.zprofile` for zsh on macOS, `~/.bashrc` or `~/.profile` on Linux):

```sh
export PATH="$HOME/.tailworks/bin:$PATH"
```

An npm install puts `tw` on `PATH` already.

## 5. Check the machine

```sh
tw doctor --json
```

`"ok": true` means no check failed. Each check has a `status` (`ok`,
`warn`, `fail`, `skip`, `info`), and a failing or warning one has a
`fix`. Apply the fixes that only touch the
user's own files. Ask first for anything that needs `sudo`, for example
the Linux microVM setup or keeping the user service running after logout
(`loginctl enable-linger`), and explain what it does. Before `tw up` has
run, rows about the tailnet and the running service are expected to
`skip`; they aren't install problems. A `skip` row with a `fix` (for
example containers needing erofs-utils) is optional: mention it, don't
apply it unasked.

## 6. Smoke test, with no tailnet and no credentials

In a new temporary directory:

```sh
cd "$(mktemp -d)"
tw init hello
cd hello && tw dev --once --port 0 --json
```

`tw dev --once` builds the app, starts it locally, makes one request and
exits. Success is `"smoke": {"status": 200, ...}` in its output. A failure
is one JSON error on stderr with a `code` and a `hint`; follow the hint,
and `tw docs show errors.md#<code>` explains the code. Delete the
temporary directory afterwards.

## 7. Install the agent skills

tailworks ships skills that teach coding agents to drive `tw` (scaffold,
dev, deploy, debug, policy, secrets, teardown). Show the user what setup
would write:

```sh
tw agent setup --dry-run
```

If it fails with `not_installed` (it found no agent's config directory),
name the agent you are: `tw agent setup --dry-run --agent claude` (or
`codex`, `gemini`, `opencode`; Cursor only takes a project directory).

Run `tw agent setup --yes` only after the user has seen that plan and
agreed to it; otherwise ask them to run `tw agent setup` themselves. From
then on the `tw` skill is the entry point (`tw agent show tw` prints it).

## 8. Hand off to the user; don't stop at "installed"

`tw dev` works without a tailnet, but deploying to the tailnet needs
tailworks running on a machine in it. That takes the user's tailnet admin
rights and an OAuth client secret, so **the user runs it, not you**.

If tailworks already runs elsewhere in their tailnet, this machine only
needs linking. The user runs `tw link tw-mgmt.<tailnet>.ts.net` (their
own Tailscale login is the identity; no secret).

Otherwise, explain the two steps in the Tailscale admin console:

1. In **Access controls**, add one line to `tagOwners`:

   ```jsonc
   "tagOwners": {
     "tag:tw": ["autogroup:admin"],
   },
   ```

2. In **Settings › Trust credentials**, create an OAuth client, choosing
   `tag:tw` when a scope asks for a tag, with these scopes:
   - **Auth Keys › Write** (required: tailworks mints a key for every node
     it runs);
   - **Devices › Core › Write** (so `tw kill` also removes the device;
     scopes can't be added later);
   - **Policy File › Write** (so tailworks can add its own `tag:tw*` policy
     lines after showing them and asking), or **Read** to paste those
     lines by hand.

Then ask the user to run, in their own terminal:

```sh
tw up
```

It asks for the **Client Secret** (shown only once by the admin console),
shows the policy lines it will add and asks before writing them, joins
the tailnet as the tw-mgmt node, and installs a service so tailworks starts
at login. Never ask the user to paste the secret into this conversation.
If they do anyway, don't use it: tell them to revoke that OAuth client
and create a new one.

Details: https://github.com/rosskukulinski/tailworks/blob/master/docs/INSTALL.md#the-oauth-client
(offline: `tw docs show INSTALL.md#the-oauth-client`). A self-hosted
Headscale server works too: `tw docs show headscale.md`.

When the user says it's done, check it:

```sh
tw status --json
tw whoami --json
```

Then suggest the next steps:

- `tw mcp --config` prints how to register tailworks' MCP server with
  their coding agents;
- a first deploy to the tailnet (the `tw-deploy` skill):

  ```sh
  tw init hello && cd hello && tw deploy
  ```

## 9. Troubleshooting

- `tw doctor` (or `tw doctor -v` for every check in full) prints a fix for
  each failing check.
- `tw docs search <words>` searches the docs offline;
  `tw docs show troubleshooting.md` covers the usual problems: `tw up`
  failing, a first deploy that doesn't answer, `tw link`.
- Every error code: `tw docs show errors.md#<code>`.

If it still fails, help the user file a bug report at
https://github.com/rosskukulinski/tailworks/issues/new?template=bug.yml
with the exact command and its output, `tw version`, `tw doctor --json`
and the platform. Redact tailnet names, hostnames and IP addresses from
everything you paste, and never include a secret. Security problems go
through SECURITY.md in the repo, not an issue.
