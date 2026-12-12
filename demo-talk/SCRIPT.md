# tailworks: 10-minute demo script

Slides first (about 3½ minutes, `slides.html`), then four live acts (about 6½
minutes). Times are targets. **Say** is what you say; **Run** is what you type.

**For an 8-minute slot:** skip slides 2–3 (background) if the audience knows
Cloudflare, skip slide 6 (request path), and cut Act 3 (compat) down to just the
browser tab.

Act 4 is the helpdesk (the `triage-desk` template) on your Aperture gateway.
The MCP + agent + `tw kill` run (`scripts/demo.sh`) is now an optional bonus
at the end, and the backup if Aperture is unavailable.

---

## Before you go on (about 15 minutes, the day before)

Use a tailnet you're happy to show: a throwaway one, or the demo tailnet. The
names in the terminal get read out loud and recorded.

```sh
tw version                          # 0.7.0
tw status                           # up, right tenant, right tailnet
tw doctor

# Act 1: the hello app. Deploy once so the tag and grant are already in policy,
# then undeploy, so on stage the deploy is fast and asks nothing.
tw init ~/demo/prep/hello && (cd ~/demo/prep/hello && tw deploy --apply-policy --yes) && tw undeploy hello
# (on stage you `tw init hello` fresh in ~/demo; the prep copy is elsewhere so they don't collide)

# Act 2: the static site. Same trick: get its tag and grant into policy now.
tw init ~/demo/prep/site --template static-site && (cd ~/demo/prep/site && tw deploy --apply-policy --yes) && tw undeploy site

# Act 3: build the Cloudflare template now. npm ci is slow on conference wifi.
git clone --depth 1 https://github.com/cloudflare/templates ~/demo/cf-templates
cd ~/demo/cf-templates/to-do-list-kv-template
npm ci --legacy-peer-deps && npm run build

# Act 4: the helpdesk on Aperture. Deploy it fully the day before; on stage
# you only show it, because npm install + migrations eat the clock.
tw init ~/demo/helpdesk --template triage-desk   # names the app (and its tag) after the dir
cd ~/demo/helpdesk && npm install
#   wrangler.jsonc  vars: LLM_URL = "http://<aperture-hostname>",
#                         LLM_MODEL = a model Aperture serves on /v1/messages
#                         (curl http://<aperture-hostname>/v1/models lists them)
#   tailworks.jsonc tailnet.connects: ["tag:<aperture's tag>"]
tw deploy                                  # shows and writes tagOwners + the grant to Aperture
tw d1 migrations apply helpdesk            # schema + demo data (deploy doesn't apply them)
# Aperture side: make sure tag:tw-wl-helpdesk may use the model.
# Then in the browser: click Generate once and triage one ticket, to prove the
# whole Aperture path works. Leave the 4 seed tickets ("Charged twice this
# month" is the best one) untriaged for the stage.

# Bonus/backup: one dry run of the launch demo, then clean up.
cd ~/dev/tailworks
scripts/demo.sh --tailnet <tailnet>
scripts/demo.sh --tailnet <tailnet> --cleanup   # tagOwners stay, so the live run won't stop to ask
```

In tab 4, scroll the policy to the `tag:tw-wl-helpdesk` → Aperture grant:
Act 4 comments it out live.

Every command to type on stage is also in the deck, on slides 13–17 after the
talk (press **R** to jump there): one slide per act, plus the bonus and
cleanup. Click a command to copy it. Type your tailnet name once on slide 13;
the browser keeps it and fills it into every command. A command with the
`<tailnet>` placeholder won't copy until it's set.

Have these open before you start:

- Terminal: large font, about 120×35, `cd ~/demo`.
- Browser tab 1: `slides.html` (press **F** for full screen, **N** for notes).
- Browser tab 2: an empty tab for the static site (`tw-site`) and the to-do app.
- Browser tab 3: `http://tw-helpdesk.<tailnet>.ts.net/` (the helpdesk).
- Browser tab 4: Tailscale admin console › Access controls (the policy).
- Browser tab 5: Tailscale admin console › Machines, filtered on `tw-`.
- Browser tab 6: Aperture's dashboard, if you want to show the usage by tag.
- Browser tab 7: `http://tw-mgmt.<tailnet>.ts.net/ui/` (tailworks admin console).
- Your phone on the tailnet, if you want the "a different device" moment in Act 1.

Fallbacks: if Aperture or a model is down, run the bonus (`scripts/demo.sh`)
as Act 4 instead. If the network is down too, play `docs/assets/demo/demo.gif`
(the recording of the bonus) and narrate it.

---

## 0:00 Slides (about 3:30)

Go through `slides.html`. The speaker notes (press **N**) hold the talk track.
Slide by slide, in short:

1. **Title.** "tailworks runs Cloudflare-style Workers and Durable Objects on
   your own machines, and makes every one of them a node on your tailnet."
   Say the disclaimer: it's a personal community project, not affiliated
   with or endorsed by Tailscale.
2. **Background: Workers and Durable Objects** *(skippable)*. Workers are
   request handlers in V8 isolates. A Durable Object is exactly one live
   instance per name, with its own SQLite: the natural home for an agent.
3. **Background: workerd** *(skippable)*. A diagram: Cloudflare's closed
   platform and tailworks both sit on workerd, the open-source runtime. On its
   own, workerd is one process on one machine; tailworks is the platform around
   it. Mention cluster mode in one line (opt-in DO replication to your bucket).
4. **The idea.** Workers and Durable Objects are a good programming model.
   Their security model is public URLs plus tokens. Inside a tailnet, every
   connection already carries a verified identity. Put the two together.
5. **Hosts and nodes** (diagram). One `tw up` runs mgmt and a host in one
   process. hostd holds a tailnet node per app and per object; each app is its
   own sandboxed workerd process; `tw host add` adds machines.
6. **A request, in and out** (diagram, *skippable*). In: policy, then WhoIs,
   then `getCaller`. Out: `fetch()` leaves as the app's (or the object's) own
   node, so Aperture sees `tag:tw-wl-helpdesk`. Authorization is in one place,
   your policy, in both directions. This sets up the Act 4 grant edit.
7. **Isolation tiers** (diagram). Process tier: Seatbelt, or Landlock +
   seccomp; it confines a buggy app but isn't a VM boundary. microVM tier:
   Firecracker or Virtualization.framework. Node keys never enter the app in
   either tier.
8. **Core functionality.** Don't read the slide. The point: it's a whole
   platform (runtime, Durable Objects, bindings, isolation, operations, the
   developer loop), not a toy. Mention `tw dev`: you can try it with npx and
   no tailnet.
9. **Current compatibility with Cloudflare.** Every row in `COMPAT.md` names
   its tests. 30 of Cloudflare's own projects deploy unmodified to a real
   tailnet, and the Agents SDK, Vercel AI SDK and mcp-handler examples run at
   pinned commits, with the results published, failures included. Walk the
   table: what runs, what's partial (static assets, Pages), what's not there
   yet (Workers AI, Vectorize, Browser), and what's out by design (Access
   JWTs, API tokens).
10. **Tailscale-native.** Identity from WireGuard; authorization in grants,
    including app capabilities; no secrets for tailnet services; a node per
    Durable Object; `tw kill` for one object. Point at the two grants: they're
    the Act 4 policy beat.
11. **Demo.** The four acts. Switch to the terminal.

---

## 3:30 Act 1: core: deploy and identity (about 1:15)

**Say:** "Here's my machine. tailworks is already running as a service:
one `tw up` did that."

**Run:**
```sh
tw status
```

**Say:** "Let's make an app. This is a normal Worker: a `fetch` handler, a
`wrangler.jsonc`. The one difference is this line."

**Run:**
```sh
tw init hello && cd hello
sed -n '10,14p' src/index.ts          # const who = getCaller(req);
```

**Say:** "`getCaller` doesn't read a header or a token. It asks WireGuard who
sent this packet. Let's deploy."

**Run:**
```sh
tw deploy
```

**Say** (while it runs): "`tw deploy` bundles, checks my tailnet policy for the
app's tag and a grant, and starts the app on its own node, `tw-hello`."

**Run:**
```sh
curl -s http://tw-hello.<tailnet>.ts.net/ | jq
```

**Point at:** `"hello": "<your login>"`, then `caller.node` and `caller.tags`.

**Say:** "There's no login and no API key: it already knows it's me, and from
which machine. If I curl from my phone, the node changes but the user stays
the same. If a tagged server calls it, there's no user, just tags. That's
what your app makes its decisions on."

*(Optional: run the same curl from your phone or a second machine.)*

**Run:**
```sh
tw logs hello -n 5
```

**Say:** "There's one structured log line per request, and it includes the caller."

---

## 4:45 Act 2: static site hosting (about 1:00)

**Say:** "Most internal tools are just a website. Here's a static site with a
small Worker next to it, using the same `assets` config as on Cloudflare."

**Run:**
```sh
cd ~/demo
tw init site --template static-site && cd site
ls public                               # index.html, style.css, _headers, _redirects, team/
tw deploy
```

**Switch to the browser:** open `http://tw-site.<tailnet>.ts.net/`.

**Point at** the greeting: "The page greets me by name. It calls the Worker's
`/api/whoami`, which reads my tailnet identity."

**Open** `/team/`.

**Say:** "This folder goes through the Worker first: it checks `getCaller`
and serves it only to people, not to tagged servers. That's an internal page
with access control in five lines and no SSO integration."

**Run** (optional, 10 s):
```sh
curl -sI http://tw-site.<tailnet>.ts.net/style.css | grep -iE 'etag|content-type|x-content'
```

**Say:** "Files are served as files: ETags, `_headers` and `_redirects` work
as on Cloudflare. Point it at a Vite or React build and it's the same. Pages
projects with `functions/` deploy too."

---

## 5:45 Act 3: compat: an unmodified Cloudflare project (about 1:00)

**Say:** "Those were my templates. Here's a project that wasn't written for
tailworks: Cloudflare's own to-do list template, a Remix app with Workers KV
and static assets. It has no tailworks files. I built it beforehand to save
the npm install."

**Run:**
```sh
cd ~/demo/cf-templates/to-do-list-kv-template
ls                                    # wrangler.json, no tailworks.jsonc
tw deploy
```

**Switch to the browser:** open the URL it prints,
`http://tw-to-do-list-kv-template.<tailnet>.ts.net/`. Add two items and reload.

**Say:** "Those items are in KV on this laptop. The same suite runs 30 of
Cloudflare's example projects and every example in the Agents SDK, the Vercel
AI SDK and mcp-handler, at pinned commits, and publishes the results,
failures included. Agents SDK core, `AgentWorkflow` and MCP servers run
unmodified. Workers AI, Vectorize and Browser Rendering aren't supported
yet: bring your own LLM gateway on the tailnet."

---

## 6:45 Act 4: Tailscale-native: a helpdesk agent on Aperture (about 2:30)

**Switch to the helpdesk tab.**

**Say:** "Here's a real app: a support inbox where an LLM agent triages each
ticket. It's a normal Worker with static assets and D1. The model is behind
Aperture, the LLM gateway on my tailnet."

**Point at** the header: your login and the model name.

**Say:** "Notice there's no login screen. The app knows it's me from
WireGuard. And there's no API key for the model anywhere in this app."

**Run** (terminal, to back that up):
```sh
cd ~/demo/helpdesk
grep -n LLM_ wrangler.jsonc               # a URL on my tailnet and a model name, no key
```

**Say:** "The Worker calls Aperture from its own node, `tag:tw-wl-helpdesk`,
so Aperture knows exactly which app is calling, by its tag."

*(Optional: flip to Aperture's dashboard and show the requests attributed to
the helpdesk's node.)*

**Click ✨ Generate.**

**Say:** "The model writes a few new tickets about the real customers and
orders in the database."

**Open "Charged twice this month" and click Triage.**

**Say** (while it runs): "The agent runs a tool loop: it looks up the
customer and their orders, searches the help center, and sets the category
and priority."

**Point at** the agent trace (the tool calls) and the suggested reply.

**Say:** "Every one of those model calls went over the tailnet, as this app's
node, with no key."

**The policy beat (about 40 s).** Switch to the Access controls tab.

**Say:** "Who may this app talk to? That's my policy file, not the app.
Watch what happens when I take away its grant to Aperture."

Comment out the `tag:tw-wl-helpdesk` → Aperture grant and **Save** (give it a few seconds to reach the nodes). Back in
the helpdesk, open another ticket and click **Triage**.

**Point at** the error on the page: `peer_not_visible`.

**Say:** "The app can't even see Aperture any more. I didn't redeploy or
rotate a key. The ticket goes back to new, untouched." Put the grant back,
save, and triage again: it works.

**Run:**
```sh
tw logs helpdesk -n 8                     # each request, with its caller
```

---

## Bonus, if you have time (or the backup): MCP, agents and kill (about 2:30)

This is `scripts/demo.sh`, the recorded launch demo. Run it with no
`DEMO_PAUSE`, so it waits for Enter between steps and you set the pace.

**Run:**
```sh
cd ~/dev/tailworks
scripts/demo.sh --tailnet <tailnet>
```

Press Enter at each step and say:

| Step | Say |
| --- | --- |
| 1 `tw status` | "Same install." |
| 2 `tw init` ×2 | "Two templates, unmodified: an MCP server with `lookup_order` and `refund` tools, and an Agents SDK agent." |
| 3 policy + grants | "The grant says the agent's tag may call the MCP server, and it carries an app capability: which tools it may call, and a refund limit of $50." |
| 4 `tw deploy` ×2 | "Each app is on its own node." |
| 5 the call → `"ok":true` | "The agent calls the MCP server **from its own node**, and the server checks the grant and allows it." |
| 6 `tw ls` | "This agent instance is one Durable Object, and it's a device on my tailnet." **Show it in Machines.** |
| 7 grant loses `refund` | "Take `refund` out of the grant: the same call answers `cap_missing`. `lookup_order` still works." |
| 8 grant restored | "Put it back, and it works again." |
| 9 `tw kill` | "`tw kill` takes that one object off the tailnet. The call now answers `killed`." |
| 10 `tw audit` | "Create, mint, ready, kill, hash-chained." |

---

## 9:15 Close (about 0:30)

Go back to the slides, slide 12 ("Try it"; the command slides come after it).

**Say:** "To recap: Cloudflare's programming model on your own hardware, with
your tailnet as the identity and policy layer. You saw an AI app with no login,
no API keys, and a policy edit that cut off its model in seconds. To try it,
`npm install -g tailworks` then `tw up`, or `npx tailworks dev` with no tailnet
at all."

---

## Afterwards

```sh
tw undeploy hello
tw undeploy site
tw undeploy to-do-list-kv-template
tw undeploy helpdesk                       # or leave it running
scripts/demo.sh --tailnet <tailnet> --cleanup   # only if you ran the bonus
```

## Likely questions

- **Is it secure enough to run untrusted code?** No, not on the default process
  tier (Seatbelt on macOS, Landlock and seccomp on Linux). Use
  `"tier": "microvm"` for that.
- **Is Durable Object storage durable?** It's on one host's disk, with no
  replication yet. KV and D1 are journaled in the control plane, so they
  survive a move.
- **Does it use my Tailscale app?** No. It runs its own nodes in process (tsnet),
  minted by an OAuth client scoped to `tag:tw`.
- **Does it work on Headscale?** Yes. `scripts/demo-headscale.sh` runs this whole
  demo on a throwaway Headscale tailnet in Docker.
- **How many devices does it use?** One per workload plus one per object of a
  class with tags. A class with `"node": false` adds none.
- **Why Aperture and not an API key?** The Worker calls it from its own node,
  so the gateway sees the app's tag. You get per-app attribution with no
  secret to leak. Any gateway on the tailnet that speaks the Anthropic Messages
  API works; `tw secret put LLM_API_KEY` covers providers that want a key.
- **Where's the data?** D1. tailworks journals every write in the control plane,
  so it survives a host restart or move.
- **Can my coding agent use it?** Yes: `tw agent setup` and `tw mcp`. Every
  command takes `--json`.
