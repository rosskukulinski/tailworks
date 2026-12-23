# Frequently asked questions

The questions people ask first about tailworks, with short answers. Each
answer links to the page that has the detail. A question this FAQ doesn't
answer may be in [troubleshooting.md](troubleshooting.md) or
[errors.md](errors.md).

- [Does every Durable Object become a device on my tailnet? What does that cost?](#does-every-durable-object-become-a-device-on-my-tailnet-what-does-that-cost)
- [Do I have to be a tailnet admin? Can a teammate deploy without admin?](#do-i-have-to-be-a-tailnet-admin-can-a-teammate-deploy-without-admin)
- [Does it use the Tailscale app already on my machine?](#does-it-use-the-tailscale-app-already-on-my-machine)
- [What does tailworks send anywhere? Is there telemetry?](#what-does-tailworks-send-anywhere-is-there-telemetry)
- [What happens when my laptop sleeps, I log out, or the machine reboots?](#what-happens-when-my-laptop-sleeps-i-log-out-or-the-machine-reboots)
- [Where is my data, and what happens if the host dies?](#where-is-my-data-and-what-happens-if-the-host-dies)
- [Is this production-ready? What does pre-1.0 mean here?](#is-this-production-ready-what-does-pre-10-mean-here)
- [Why not just run workerd myself?](#why-not-just-run-workerd-myself)
- [Does my existing wrangler project run unmodified?](#does-my-existing-wrangler-project-run-unmodified)
- [Windows? WSL2?](#windows-wsl2)
- [Can I use Headscale instead of Tailscale?](#can-i-use-headscale-instead-of-tailscale)
- [Can anyone on the internet reach my app?](#can-anyone-on-the-internet-reach-my-app)
- [How do I call an LLM? Is there Workers AI?](#how-do-i-call-an-llm-is-there-workers-ai)
- [Can I run it on a cloud VM or a small ARM box instead of a Mac?](#can-i-run-it-on-a-cloud-vm-or-a-small-arm-box-instead-of-a-mac)
- [How big is the download, and what does it put on my machine?](#how-big-is-the-download-and-what-does-it-put-on-my-machine)
- [How do I remove it completely?](#how-do-i-remove-it-completely)
- [Who is behind this? Is it a Tailscale product?](#who-is-behind-this-is-it-a-tailscale-product)
- [Can several teams share one install?](#can-several-teams-share-one-install)
- [Do I need a Cloudflare account or a wrangler login?](#do-i-need-a-cloudflare-account-or-a-wrangler-login)
- [What happens when Tailscale's control plane, or my internet connection, is down?](#what-happens-when-tailscales-control-plane-or-my-internet-connection-is-down)

## Does every Durable Object become a device on my tailnet? What does that cost?

Every object of a class that has `tags` in `tailnet.objects` gets its own
node, and that node is a device on your tailnet for as long as the object
lives. A class with `"node": false` adds none: its objects are reached
through the workload. Your Tailscale plan's device limit applies to these
nodes like any other device, and tailworks can't see your plan, so count
before you deploy a class with many objects; `tw deploy`'s preflight and
`tw ls` print what an app and the tenant use. Details:
[Tailnet node budget](limits.md#tailnet-node-budget),
[Object](concepts.md#object),
[Choose which classes get their own node](recipes.md#choose-which-classes-get-their-own-node).

## Do I have to be a tailnet admin? Can a teammate deploy without admin?

The person who sets tailworks up needs admin rights on the tailnet: once
to add `tag:tw` to `tagOwners` and to create the OAuth client `tw up`
uses. A teammate doesn't: an admin grants them
`github.com/rosskukulinski/tailworks/cap/admin` on `tag:tw-mgmt` (or
`github.com/rosskukulinski/tailworks/cap/tenant-admin` for one team's
tenant), and they run `tw link` and `tw deploy` from their own machine.
With `cap/admin`, `tw deploy` can also write a new app's policy lines (mgmt
writes them with the install's OAuth client); a tenant admin can deploy but
not write the policy, so a tailnet admin adds those lines. Details: the
[quick start](../README.md#quick-start),
[INSTALL.md](INSTALL.md#prerequisites),
[`tw link`](concepts.md#developer-machine-and-tw-link),
[teams.md](teams.md).

## Does it use the Tailscale app already on my machine?

No. tailworks never uses your machine's Tailscale app or `tailscaled`, its
login or its state. Every tailworks node is a separate in-process (tsnet)
node of the tailnet your OAuth client belongs to, so a Tailscale app logged
in to another tailnet is left alone. The one exception is a developer
machine running `tw link`: there the CLI reaches mgmt over your own
Tailscale connection, as you. Details: [Tailnet](concepts.md#tailnet),
[the README's Identity note](../README.md#what-you-should-know-before-you-run-this),
[footprint.md](footprint.md).

## What does tailworks send anywhere? Is there telemetry?

No telemetry, usage data or crash reports. The only request the CLI makes
without being asked is a release check against GitHub's API, at most once
a day, which sends nothing but its version; `TW_NO_UPDATE_CHECK=1` turns it
off. Beyond that, tailworks talks to your tailnet's control plane (as every
node does) and to the Tailscale API with your OAuth client, to mint node
keys, delete killed devices and write the policy lines you approve. Your
Workers' own internet `fetch()` calls leave from the host's network.
Details: [Telemetry and the update check](security-model.md#telemetry-and-the-update-check),
[Privacy](../README.md#privacy).

## What happens when my laptop sleeps, I log out, or the machine reboots?

A sleeping Mac serves nothing; `tw up` prints a hint when sleep is on. On
macOS, `tw up --service` starts tailworks at login; on Linux, the systemd
user service keeps running after logout and starts at boot once you run
`sudo loginctl enable-linger "$USER"`. After a restart or a reboot every
object rejoins from its saved state, with the same node IDs and addresses
and nothing re-minted. A client that was talking to it just before can take
about 15 seconds more to reconnect. Details:
[Running tailworks](INSTALL.md#running-tailworks),
[Run tailworks as a systemd user service](INSTALL.md#run-tailworks-as-a-systemd-user-service),
[Restarts and reboots](install-testing.md#restarts-and-reboots).

## Where is my data, and what happens if the host dies?

A Durable Object's storage is on its host's disk and is not replicated by
default: if the host is lost, its objects are lost except what
`tw backup` copied, and a workload moved to another host starts its
objects empty. KV, D1 and R2 indexes are journaled in mgmt's database, so
they survive a host move, but on a default install mgmt runs on that same
machine. Back up the state directory. For more, there is experimental
replication of Durable Objects to an S3-compatible bucket you bring, and
Postgres for mgmt. Details:
[Back up and restore](INSTALL.md#back-up-and-restore),
[do-replication.md](do-replication.md), [postgres.md](postgres.md).

## Is this production-ready? What does pre-1.0 mean here?

tailworks is pre-1.0. A minor release (0.N) may break things; each breaking
change comes with a migration path and a note in the changelog, and
`tw upgrade --plan` shows them before you upgrade. A patch release fixes
bugs only. Security fixes go to the latest minor and the one before it.
Config and API stability within a major starts at 1.0. Details:
[Versions](RELEASING.md#versions),
[Supported versions](../SECURITY.md#supported-versions),
[upgrading.md](upgrading.md).

## Why not just run workerd myself?

You can: tailworks runs your code on stock workerd, so the Workers and
Durable Objects APIs are the same. What tailworks adds is identity on your
tailnet: every workload and object is its own node, callers are identified
by WireGuard rather than tokens, grants decide who may call which object
and which MCP tool, sub-agents get at most their parent's grants, `tw kill`
takes one object off the network, approvals are decided by a tailnet
identity, and the audit trail is hash-chained. tailworks is not a faster or
more scalable way to run Workers. Details:
[What tailworks adds to stock workerd](alternatives.md#what-tailworks-adds-to-stock-workerd).

## Does my existing wrangler project run unmodified?

Often, yes: `tw deploy` reads `wrangler.toml`, `.json` or `.jsonc`, bundles
the project itself, and warns about keys it can't use, one line each.
Cloudflare's to-do list template deploys with no tailworks files. What
differs: callers are tailnet identities, the app is private to your tailnet,
`request.cf` has no geolocation (unless the host operator supplies a GeoIP
database, and then only for public requests), and Workers AI, Vectorize, Hyperdrive,
Browser Rendering and Email aren't there. Without a `tailworks.jsonc`, no
Durable Object class gets its own node. Details:
[What's different from Cloudflare, in short](wrangler.md#whats-different-from-cloudflare-in-short),
[COMPAT.md](COMPAT.md).

## Windows? WSL2?

Windows isn't supported, not even for the `tw` CLI alone. WSL2 is untested.
tailworks runs on macOS 14 or later on Apple silicon and on Linux (arm64 or
amd64, glibc 2.35 or later). Details:
[Prerequisites](INSTALL.md#prerequisites).

## Can I use Headscale instead of Tailscale?

Yes, Headscale v0.29.8 or later. A Headscale API key mints the nodes instead
of an OAuth client. What you don't get on Headscale: public routes (it has
no Funnel), Tailscale Services, `https://` workload addresses, the posture
tier of `tw kill`, and more than one tenant per tailnet. Details:
[headscale.md](headscale.md).

## Can anyone on the internet reach my app?

Not unless you opt in. Every workload and object is reachable only from
your tailnet, and only by callers your policy lets in. You can serve chosen
path prefixes of a workload to the internet over Tailscale Funnel (the
`public` key in `tailworks.jsonc`, or `tw expose`); a public request has no
caller identity, and object nodes are never public. Details:
[public-ingress.md](public-ingress.md); for a hosted assistant such as
claude.ai, [mcp-public.md](mcp-public.md).

## How do I call an LLM? Is there Workers AI?

There is no Workers AI binding (`env.AI`). Run an OpenAI-compatible
gateway or model server on a tailnet machine, grant your app's tag access
to it, and call it with `fetch()` or an AI SDK provider pointed at it; the
provider's API key can stay on the gateway. The `ai-agent` template does
this. Details: [Call an LLM through a gateway on your tailnet](recipes.md#call-an-llm-through-a-gateway-on-your-tailnet),
[Workers AI in COMPAT.md](COMPAT.md#workers-ai).

## Can I run it on a cloud VM or a small ARM box instead of a Mac?

Yes, if it runs Linux on arm64 or amd64 with glibc 2.35 or later (Ubuntu
22.04+, Debian 12+, Fedora 36+, RHEL 10) and a kernel with Landlock.
Alpine and other musl distributions are not supported. A host's object
capacity comes from its RAM (an 8 GiB host takes 256 objects with their own
nodes). The microVM tier also needs `/dev/kvm`, which many cloud VMs don't
offer; the default process tier doesn't. Details: [Linux](INSTALL.md#linux),
[Sizing](hosts.md#sizing-how-many-objects-a-host-holds),
[Hosts and the microVM tier](limits.md#hosts-and-the-microvm-tier).

## How big is the download, and what does it put on my machine?

The release is a few hundred MB: the Go binaries, the pinned workerd, the
templates with their vendored `node_modules` and, in the tarball, the
microVM guest, its largest part (npm installs the guest as a separate
package). The binaries and the state go under `~/.tailworks`. `tw up` runs
one supervisor process, `tw up --service` adds a login service, and the
tailnet gets the devices described [above](#does-every-durable-object-become-a-device-on-my-tailnet-what-does-that-cost). Details: [Get the release](INSTALL.md#1-get-the-release)
(the measured sizes), [footprint.md](footprint.md).

## How do I remove it completely?

`tw uninstall --dry-run` shows what it would do; `tw uninstall` kills every
object and deletes its device, deletes mgmt's own node, removes the login
service, the coding-agent skills, the install and the state directory.
Take a `tw backup` first if you may want the data back. It never changes
your tailnet policy: it prints what it leaves for you (the OAuth client,
the tailworks tags and grants in the policy). Details:
[Uninstall](INSTALL.md#uninstall).

## Who is behind this? Is it a Tailscale product?

tailworks is a personal project by Ross Kukulinski, who leads product at
Tailscale. It is not a Tailscale product and is not endorsed by Tailscale
Inc. The code is BSD-3-Clause. Details: [LICENSE](../LICENSE),
[CONTRIBUTING.md](../CONTRIBUTING.md); report a vulnerability through
[SECURITY.md](../SECURITY.md).

## Can several teams share one install?

Yes. Each team gets its own tenant, with its own owner tag, OAuth client
and name prefix, and a `github.com/rosskukulinski/tailworks/cap/tenant-admin`
grant that lets it manage its own workloads and nothing else. A tailnet
admin can still grant themselves any tenant, so teams that don't trust
each other's admins should use separate tailnets. On Headscale, a tailnet
keeps one tenant. Details: [teams.md](teams.md).

## Do I need a Cloudflare account or a wrangler login?

No. Your code runs on your own machines, and nothing goes to Cloudflare.
`tw deploy` bundles the app on the machine you run it on (with esbuild
built into `tw`) and uploads the bundle over the tailnet to your own
`tw-mgmt`, which places it on your hosts. Details:
[What's different from Cloudflare, in short](wrangler.md#whats-different-from-cloudflare-in-short).

## What happens when Tailscale's control plane, or my internet connection, is down?

What already runs keeps running: nodes that have joined keep their
WireGuard sessions and serve their peers, and a host that restarts while
control is unreachable keeps its nodes' identities instead of re-minting
them. What needs control waits: a new object's own node can't join (the
object still answers through its workload, but its outbound calls fail with
[`identity_pending`](errors.md#identity_pending) after 20 seconds, and
minting gives up with `bootstrap_failed` after repeated network errors), and
`tw deploy --apply-policy` can't write the policy. If the host loses its
internet connection, its nodes still reach peers they have a direct path
to (on the same LAN, for example); a call that needs a DERP relay fails
with [`derp_unreachable`](errors.md#derp_unreachable). On Headscale the same
applies, and its API and its control are the same server. No end-to-end
test simulates a control-plane outage yet. Details:
[Tuning: how fast a new object's own node comes up](concepts.md#tuning-how-fast-a-new-objects-own-node-comes-up),
[errors.md](errors.md#identity_pending).
