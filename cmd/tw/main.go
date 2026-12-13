// tailworks is the tailworks CLI (M4): an all-in-one homelab control plane on this
// machine (`tw up` runs tw-mgmt + tw-hostd under a supervisor in
// ~/.tailworks), app scaffolding and deploys, and the day-2 commands (kill,
// audit, ls, logs, status).
//
//	tw up --oauth-client-file <file> [--service] --yes      # an OAuth client of your tailnet mints every node key
//	tw link tw-mgmt.<tailnet>.ts.net                       # a developer machine: every command below goes to mgmt over the tailnet (WhoIs)
//	tw init hello && cd hello && tw deploy
//	tw ls · tw kill <object> · tw audit <object> · tw logs <workload>
//	tw down
//
// tailworks never uses this machine's tailscaled or its identity: every node is
// a tsnet node joined with a key minted for the tailnet you name.
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"

	"github.com/rosskukulinski/tailworks/hostd/mgmtapi"
	"github.com/rosskukulinski/tailworks/internal/termsafe"
	"github.com/rosskukulinski/tailworks/netd"
)

type command struct {
	name, usage, help string
	run               func(args []string) error
	hidden            bool

	// `tw help` (helpgroups.go): the command's group and its one line
	// there (≤ 60 characters). Every visible command sets both, on its own
	// line above, so a new command never edits a shared list.
	group helpGroup
	short string
}

var commands []command

func init() {
	commands = []command{
		{name: "up", group: groupSetUp, short: "start tailworks on this machine", usage: "up [--apply-policy [--yes]] [--service=false] | up --join <file>", help: "start tailworks on this machine (one process: mgmt + embedded host; --separate-host for the two-node layout); an OAuth client of your tailnet mints every node key (Headscale: its API key); the first tw up asks for the client secret and saves it to ~/.config/tailworks/oauth.env, and installs a login service. tw up --join <file> (the join file tw host add wrote) adds this machine as a host only, with no OAuth client", run: cmdUp},
		{name: "down", group: groupSetUp, short: "stop everything tw up started", usage: "down [--purge] [--service]", help: "stop everything tw up started (--purge: kill every object and delete its device first)", run: cmdDown},
		{name: "uninstall", group: groupSetUp, short: "remove tailworks from this machine", usage: "uninstall [--keep-state] [--dry-run] [--yes] [--force]", help: "remove tailworks from this machine in one go: kill every object and delete its device, stop tailworks and remove its service, delete mgmt's own node, remove the coding agents' skills, the install and the state dir (--keep-state keeps the state dir's data); it prints what it removes and asks first", run: cmdUninstall},
		{name: "link", group: groupSetUp, short: "use a remote tw-mgmt from this machine", usage: "link [tw-mgmt.<tailnet>.ts.net] [--unlink]", help: "developer machine: use a remote tw-mgmt over your own Tailscale connection (WhoIs identity; no key or token)", run: cmdLink},
		{name: "whoami", group: groupObserve, short: "who the CLI acts as, and what it may do", usage: "whoami", help: "who this CLI acts as (WhoIs through tw link, or the local operator), its tenant, the mgmt it talks to, and its github.com/rosskukulinski/tailworks/cap/* capabilities: admin, approve, MCP tools", run: cmdWhoami},
		{name: "status", group: groupObserve, short: "health of mgmt, hosts, tenants, deployments", usage: "status", help: "health of mgmt, the host, the tenant and deployments", run: cmdStatus},
		{name: "tenant", group: groupScaleOut, short: "serve, list, update or remove tenants", usage: "tenant add <tailnet> [--oauth-client-file <file>] [--apply-policy [--yes]] [--owner-tag <tag> --name-prefix <p>] | tenant ls | tenant set <tenant> [--<setting> <value>]…  (tw tenant set --help; docs/limits.md) | tenant rm <tenant> [--force]", help: "serve another tenant (its own tailnet) from this host; list, update (PATCH) or remove tenants", run: cmdTenant},
		{name: "init", group: groupDevelop, short: "create an app from a template", usage: "init <dir> [--template hello|agent|mcp|static-site] [--name <workload>] [--tags <tag>,…] [--object-tags [<Class>=]<tag>,…]…  |  init --list", help: "create an app from a template (--list: every template, with the demos and patterns)", run: cmdInit},
		{name: "dev", group: groupDevelop, short: "run an app locally, no tailnet", usage: "dev [dir] [--port 8787] [--env <name>] [--once] [--test-scheduled]", help: "run an app locally: process tier + embedded control plane (no tailnet)", run: cmdDev},
		{name: "types", group: groupDevelop, short: "generate Env types from tailworks.jsonc and wrangler config", usage: "types [dir] [--env <name>] [--out worker-configuration.d.ts] [--check]", help: "write the app's TypeScript Env (vars, Durable Object, KV, R2, D1, Queue and Workflow bindings, secret names) from its wrangler config and tailworks.jsonc, like wrangler types; secret names come from .dev.vars, .dev.vars.example (names and placeholder values only) and secrets.required; --check fails when the file is stale (CI)", run: cmdTypes},
		{name: "deploy", group: groupDeploy, short: "bundle, place and deploy an app; wait until ready", usage: "deploy [dir] [--env <name>] [--name <workload>] [--var K=V]… [--apply-policy [--yes]] [--preview [--preview-alias <alias>]] [--no-wait] [--tenant <tailnet>]", help: "bundle, preflight grants, build + push Dockerfile container images (docker buildx), place (prints why), deploy, wait until ready; --replace re-places a running workload; --preview runs it next to the workload instead (tw promote)", run: cmdDeploy},
		{name: "policy", group: groupDeploy, short: "the tailnet policy an app needs, before deploying", usage: "policy [dir] [--name <workload>] [--env <name>] [--wrangler | --from-wrangler-out <dir>] [--apply [--yes]]", help: "print everything an app needs in the tailnet policy as one snippet: missing tagOwners, tailnet.connects grants, service auto-approval and public nodeAttrs (checked against the live policy, like tw deploy's preflight; nothing is deployed), plus the grant that lets people call it; exits acl_denied when a checked part is missing; --apply writes the missing tag:tw* lines itself (additive, If-Match)", run: cmdPolicy},
		{name: "deployments", group: groupDeploy, short: "a workload's deployment history", usage: "deployments <workload> [--limit N]", help: "a workload's deployment history, newest first: id, created, bundle sha256, status, host, who deployed (mgmt keeps the newest bundles for rollback)", run: cmdDeployments},
		{name: "previews", group: groupDeploy, short: "a workload's running preview deploys", usage: "previews <workload>", help: "a workload's running previews (tw deploy --preview): alias, created, bundle sha256, status, host, URL", run: cmdPreviews},
		{name: "promote", group: groupDeploy, short: "make a preview the workload's deployment", usage: "promote <workload> <preview> [--keep-preview] [--no-wait]", help: "deploy a preview's bundle to the workload as a new deployment, then undeploy the preview; code and config only, the workload keeps its data and secrets", run: cmdPromote},
		{name: "rollback", group: groupDeploy, short: "redeploy an earlier deployment's bundle", usage: "rollback <workload> [<deployment>] [--no-wait]", help: "redeploy an earlier deployment's stored bundle as a new deployment (default: the previous one that ran); code and config only, data and secrets stay as they are now", run: cmdRollback},
		{name: "ls", group: groupObserve, short: "list deployments and objects", usage: "ls [workload] [--all]", help: "list deployments and live objects, or one workload's with its previews and replicas; --all adds killed objects and stopped deployments (at most 5000 objects: --limit N, 0 for no ceiling)", run: cmdLs},
		{name: "undeploy", group: groupDeploy, short: "stop a workload and release its lease", usage: "undeploy <workload> [--reason <text>] [--forget [--keep-policy] | --purge-storage] [--yes]", help: "stop a workload: kill its objects (cascade), release its lease; its Durable Object storage stays on the host, so a deploy there resumes it. --purge-storage then deletes that storage on every host that ran it and keeps everything else; --forget then deletes its Durable Object storage on every host that ran it, its KV, D1 and R2 stores, the queues only it uses, its secrets and its deployment history, releases its killed names, and removes the tailnet policy entries tw policy --apply wrote for it that no other workload needs (only the audit log stays; --keep-policy leaves the policy alone)", run: cmdUndeploy},
		{name: "expose", group: groupDeploy, short: "open or close a workload's public routes", usage: "expose on|off <workload> | expose names | expose release <name>   [--tenant <tailnet>]", help: "open or close a workload's public (Funnel) routes; survives redeploys (tailworks.jsonc \"public\", ADR-029). names lists the public names the tenant owns (it keeps one across undeploys); release frees one nothing serves", run: cmdExpose},
		{name: "secret", group: groupDeploy, short: "a workload's secrets (env.NAME)", usage: "secret put <NAME> | secret bulk [<file>] | secret ls | secret rm <NAME>   [--workload <workload>] [--tenant <tailnet>]", help: "a workload's secrets (env.NAME, like wrangler secret): put reads the value from stdin (hidden prompt on a terminal), bulk sets several from a dotenv or JSON file or piped stdin, ls shows names only; changes apply on the next deploy", run: cmdSecret},
		{name: "d1", group: groupData, short: "a workload's D1 databases and migrations", usage: d1Usage, help: "a workload's D1 databases (like wrangler d1): create, list, delete, run SQL, export, and wrangler-layout migrations; execute/export/migrations reach the running workload", run: cmdD1},
		{name: "kv", group: groupData, short: "a workload's Workers KV namespaces and keys", usage: kvUsageLine, help: "a workload's Workers KV namespaces (kv_namespaces, like wrangler kv): key commands name the namespace with --namespace (its name or binding; default: the app's only one); writes reach running workloads within 60 s", run: cmdKV},
		{name: "queues", group: groupData, short: "the tenant's queues: create, peek, send", usage: "queues create <queue> | queues ls | queues info <queue> | queues rm <queue> | queues purge <queue> | queues messages <queue> [--limit N] | queues send <queue> [<json>|--text <text>] [--delay S]   [--tenant <tailnet>]", help: "the tenant's queues (like wrangler queues): producers' first send creates a queue; messages peeks without claiming (read a dead-letter queue); send takes JSON (or --text) from the argument or stdin", run: cmdQueues},
		{name: "r2", group: groupData, short: "a workload's R2 buckets and objects", usage: r2Usage, help: "a workload's R2 buckets (r2_buckets bindings): list, create or delete buckets, list a bucket's objects", run: cmdR2},
		{name: "store", group: groupData, short: "recover or re-journal a replicated KV, D1 or R2 store", usage: storeUsageLine, help: "operations on a workload's platform stores handed over to replicated DO storage (ADR-060): recover one from the journal mgmt retired at the hand-over, or rebuild mgmt's journal from it before turning the DO bucket off", run: cmdStore},
		{name: "telemetry", group: groupObserve, short: "the tenant's OTLP export", usage: "telemetry [show] | telemetry set --otlp <url> [--header NAME[=VALUE]]... [--signals logs,metrics,traces] | telemetry rm   [--tenant <tailnet>]", help: "the tenant's OTLP export of request records, metrics and spans (each workload exports from its own node); --header NAME reads a credential from stdin, never shown again", run: cmdTelemetry},
		{name: "kill", group: groupOperate, short: "kill an object and its sub-agents", usage: "kill <object> [--reason <text>] [--cascade=false]", help: "kill an object and its sub-agents (--cascade=false kills only the object; the reaper kills its sub-agents within seconds)", run: cmdKill},
		{name: "approve", group: groupOperate, short: "Workflow approvals: list what waits, or decide one", usage: "approve [workload] [--decided] | approve <workload> <instance> [--reject] [--comment <text>] [--workflow <name>] [--step <name>]", help: "with no instance, list the Workflow approvals waiting for a decision (with age and the instance's params; --decided adds decided and timed-out ones); with <workload> <instance>, approve (or --reject) that Workflow as your own tailnet identity (needs a github.com/rosskukulinski/tailworks/cap/approve grant; from a `tw link`ed machine)", run: cmdApprove},
		{name: "notify", group: groupOperate, short: "a webhook for approvals waiting for a decision", usage: "notify [show] | notify set --webhook <url|-> [--header NAME[=VALUE]]... | notify test | notify rm   [--tenant <tailnet>]", help: "tell people when a Workflow waits for an approval: mgmt POSTs JSON with a link to the approvals page (Slack and chat incoming webhooks show its text); the URL is a secret, never shown again", run: cmdNotify},
		{name: "audit", group: groupObserve, short: "who did what, when and why", usage: "audit [-n 50] | <object> | --human <login> | --trace <id> | --all [--kind <kind>]", help: "show who did what, when and why (the tamper-evident audit trail): the newest -n records, or every record of an object (and its descendants), a principal, a trace or the tenant (--all). The text view hides plumbing records (keys and credentials released to hosts, pool and container bookkeeping, upgrade steps) and says how many; --all or --kind shows them, and --json always has every record", run: cmdAudit},
		{name: "logs", group: groupObserve, short: "request records and console lines; daemon logs", usage: "logs [workload] [-n 50] [-f] [--errors] [--console] [--json] [--status 5xx] [--outcome exception] [--object <id|Class/name>] [--caller <login|node>] [--trace <id>] [--component mgmt|hostd|supervisor] [--host <id>]", help: "show a workload's request records (one line per request with its console.* lines; --json, filters; --console for the raw app output); default workload: the app in the current directory, else your only workload; --component for the daemons' logs", run: cmdLogs},
		{name: "doctor", group: groupSetUp, short: "check this machine can run tw", usage: "doctor", help: "check this machine: workerd runs, bundler offline, ~/.tailworks writable, the mint credential works, process sandbox active, system tailscaled not used; on Linux also glibc, kernel/Landlock ABI, KVM, firecracker, cgroups v2, systemd, the microVM tier and the CPU side-channel posture (mitigations, SMT, KSM)", run: cmdDoctor},
		{name: "docs", group: groupDevelop, short: "search and read tailworks' docs offline", usage: "docs search <words…> [--limit 10] | docs show <doc>[#<anchor>] | docs ls", help: "tailworks' docs, offline: search them, print one doc or section (e.g. quick-start, README, errors.md#acl_denied)", run: cmdDocs},
		{name: "completion", group: groupOperate, short: "shell completion script (bash, zsh, fish)", usage: "completion bash|zsh|fish", help: "print a shell completion script for every command, subcommand and flag (bash: eval \"$(tw completion bash)\"; zsh: tw completion zsh > \"${fpath[1]}/_tw\"; fish: tw completion fish > ~/.config/fish/completions/tw.fish)", run: cmdCompletion},
		{name: "mcp", group: groupCodingAgents, short: "tailworks' MCP server for coding agents (stdio)", usage: "mcp [--allow deploy,kill,undeploy] | mcp --config", help: "tailworks' MCP server for coding agents, over stdio (a bridge to mgmt's /mcp; tools: whoami status ls logs audit, and deploy kill undeploy when allowed); --config prints how to register it with each agent, and is what tw mcp does on a terminal or with --json", run: cmdMCP},
		{name: "agent", group: groupCodingAgents, short: "teach coding agents to drive tw (skills)", usage: "agent setup [dir] [--agent claude,codex,cursor,gemini,opencode] [--dry-run] [--yes] | agent remove [dir] [same flags] | agent ls | agent show <skill>", help: "teach coding agents (Claude Code, Codex, Cursor, Gemini CLI, OpenCode) to drive tw: install or remove tailworks' skills, list or print them", run: cmdAgent},
		{name: "host", group: groupScaleOut, short: "add, list, remove or set up hosts", usage: "host add <host-id> [flags] | host ls | host rm <host-id> [flags] | host cordon <host-id> | host uncordon <host-id> | host drain <host-id> [flags] | host setup --microvm [flags] | --undo   (Linux, with sudo, once) | host vmcheck <workload> [flags]", help: "add a remote host (mgmt mints its single-use tag:tw-host join key), list or remove hosts; cordon (no new placements), uncordon, or drain one (move its workloads elsewhere); install the microVM tier's helper; check a microVM", run: cmdHost},
		{name: "image", group: groupOperate, short: "public base images and operator images", usage: "image public add <ref> [flags] | image public ls | image public rm <id> | image push <oci-layout|docker-save.tar> tw.local/<name>:<tag>", help: "container images (ADR-032): mark public base images shared across tenants (mirrored now), push operator images (the arm64 alias targets) to tailworks' registry", run: cmdImage},
		{name: "backup", group: groupOperate, short: "back up mgmt's store, custody and DO storage, online", usage: "backup [--out <dir>] [--hostd=false]", help: "back up this machine while it runs: mgmt's store (a consistent SQLite copy), custody, the ID secret, mgmt's node state and tw.json, and this host's Durable Object storage (each database a consistent copy) and fs R2 bytes, into a new directory (tw restore puts it back); other hosts take their own tw backup; --hostd=false copies the control plane only", run: cmdBackup},
		{name: "restore", group: groupOperate, short: "put a tw backup back (tailworks stopped)", usage: "restore <backup-dir> [--yes]", help: "restore a tw backup (or a tw upgrade backup) with tailworks stopped: the current state is kept in <state>/backups first, then the restore fence moves every lease epoch past any handed out since the backup; on a joined host it puts the backup's Durable Object storage and R2 bytes back (no fence: mgmt's store is on the mgmt machine)", run: cmdRestore},
		{name: "custody", group: groupAdvanced, short: "move secrets to setec, or rotate the custody key", usage: custodyUsage, help: "this install's secrets and store keys at rest: migrate moves them from file custody to setec, so it can run several mgmt replicas (every entry is mapped to its name, refused if one can't be, copied, read back, and tw.json switched); rotate re-seals every file custody entry under a new key and retires the old one (after a state-directory exposure, or when tw doctor says the key is old); both run with tailworks stopped", run: cmdCustody},
		{name: "upgrade", group: groupOperate, short: "upgrade tailworks on this machine or the fleet", usage: upgradeUsage, help: "upgrade tailworks: on a tw up machine, back up, install a newer release and roll back if it isn't healthy (tw upgrade rollback goes back by hand); tw upgrade fleet plans and runs a fleet upgrade through tw-mgmt (status, pause, resume, abort), from the release catalog that tw upgrade import fills and tw upgrade releases lists; on a linked machine tw upgrade is tw upgrade fleet", run: cmdUpgrade},
		{name: "approvals", hidden: true, usage: "approvals [workload] [--all]", help: "the old spelling of tw approve [workload] [--decided]: lists only", run: cmdApprovals},
		{name: "release", hidden: true, usage: releaseUsage, help: "the old spelling of tw upgrade releases and tw upgrade import (for one release)", run: cmdRelease},
		{name: "version", group: groupOperate, short: "print the version; --check for a newer release", usage: "version", help: "print the tw version (and the pinned workerd / built-in esbuild)", run: cmdVersion},
		{name: "__supervise", hidden: true, run: cmdSupervise},
	}
}

// usageAll is `tw help --all`: every command with its full usage line
// (`tw help` is usageGrouped, helpgroups.go).
func usageAll(w io.Writer) {
	fmt.Fprintln(w, "tw: Workers and Durable Objects with their own tailnet identities")
	fmt.Fprintln(w, "\nusage: tw <command> [flags]   (every command takes --state-dir, default ~/.tailworks, and --json)")
	fmt.Fprintln(w, "       tw <command> --help     usage of one command")
	fmt.Fprintln(w)
	for _, c := range commands {
		if !c.hidden {
			fmt.Fprintf(w, "  %-8s %s\n", c.name, c.help)
			if !writeSubcommands(w, c, "           ") { // subcommands.go
				fmt.Fprintf(w, "           tw %s\n", c.usage)
			}
		}
	}
	fmt.Fprintln(w, "\n"+templatesFooter()) // templates.go
}

// commandUsage prints one command's help (`tw <cmd> --help`): the usage
// line (one per subcommand, subcommands.go) and, when the command's flag set is known (f != nil), its flags
// with their defaults, in groups (helpflags.go).
func commandUsage(w io.Writer, c command, f *flags) {
	fmt.Fprintf(w, "tw %s: %s\n\n", c.name, c.help)
	if !subcommandHelp(w, c, f) { // subcommands.go
		fmt.Fprintf(w, "usage: tw %s\n", c.usage)
	}
	if f == nil {
		fmt.Fprintln(w, "  (every command takes --state-dir, default ~/.tailworks, and --json)")
		return
	}
	writeFlagHelp(w, f) // helpflags.go: groups, hidden flags, the global line
}

// commandHelp runs c with args that ask for help: every command builds its
// flag set and parses before doing anything else, so it stops at -h/--help
// and hands the flag set back (helpRequest), which commandUsage lists.
// Commands that dispatch on a subcommand first (host, tenant) return a
// usage error for a bare --help; then only the usage line is printed.
func commandHelp(w io.Writer, c command, args []string) {
	var hr *helpRequest
	if err := c.run(args); errors.As(err, &hr) {
		commandUsage(w, c, hr.f)
		return
	}
	commandUsage(w, c, nil)
}

// errHelp is returned (wrapped in a helpRequest) by flags.parse when
// -h/--help was given; main prints the command's usage to stdout and
// exits 0.
var errHelp = errors.New("help requested")

// helpRequest carries the flag set that saw -h/--help, so the usage can
// list the command's flags. errors.Is(err, errHelp) holds for it.
type helpRequest struct{ f *flags }

func (h *helpRequest) Error() string        { return errHelp.Error() }
func (h *helpRequest) Is(target error) bool { return target == errHelp }

// isHelpFlag reports whether a is -h, -help or --help.
func isHelpFlag(a string) bool { return a == "-h" || a == "-help" || a == "--help" }

// wantsHelp reports whether args ask for help before a `--`.
func wantsHelp(args []string) bool {
	for _, a := range args {
		if a == "--" {
			return false
		}
		if isHelpFlag(a) {
			return true
		}
	}
	return false
}

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

// run is main without the process exit (tests call it): the exit code is
// 0 on success and for any help request, 1 for a failed command, 2 for a
// usage error.
func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 1 && (args[0] == "--version" || args[0] == "-v") {
		args = []string{"version"}
	}
	if len(args) == 0 || isHelpFlag(args[0]) || args[0] == "help" {
		// `tw help <cmd>` is `tw <cmd> --help`.
		if len(args) == 2 && args[0] == "help" {
			for _, c := range commands {
				if c.name == args[1] && !c.hidden {
					commandHelp(stdout, c, []string{"--help"})
					return 0
				}
			}
			if args[1] == "--all" {
				usageAll(stdout)
				return 0
			}
		}
		usage(stdout)
		return 0
	}
	// Allow global flags before the command: tw --state-dir X <cmd> …
	var pre []string
	for len(args) > 0 && strings.HasPrefix(args[0], "-") {
		pre = append(pre, args[0])
		if !strings.Contains(args[0], "=") && len(args) > 1 && (args[0] == "--state-dir" || args[0] == "-state-dir") {
			pre = append(pre, args[1])
			args = args[1:]
		}
		args = args[1:]
	}
	if len(args) == 0 {
		if wantsHelp(pre) {
			usage(stdout)
			return 0
		}
		usage(stderr)
		return 2
	}
	name, rest := args[0], append(pre, args[1:]...)
	jsonOut = wantsJSON(rest) // agentjson.go: usage errors are JSON too
	for _, c := range commands {
		if c.name == name {
			if wantsHelp(rest) && !c.hidden {
				commandHelp(stdout, c, rest)
				return 0
			}
			if err := c.run(rest); err != nil {
				var hr *helpRequest
				if errors.As(err, &hr) {
					commandUsage(stdout, c, hr.f)
					return 0
				}
				printErr(err)
				return 1
			}
			updateNotice(name, stderr) // updatecheck.go
			return 0
		}
	}
	printErr(unknownCommand(name)) // didyoumean.go
	return 2
}

// ---- errors (the typed error catalog, docs/errors.md) ----

// cliErr is a typed error printed in the catalog shape (docs/errors.md):
//
//	error [code]: message
//	  detail…
//	  fix: …
//	  https://github.com/rosskukulinski/tailworks/blob/master/docs/errors.md#<code>
type cliErr struct {
	Code    string   `json:"code"`
	Message string   `json:"message"`
	Lines   []string `json:"detail,omitempty"`
	Fix     []string `json:"fix,omitempty"`
	TraceID string   `json:"trace_id,omitempty"`

	// Hint and DocURL are filled in by printErr for --json (agentjson.go):
	// every error object has code, message and hint.
	Hint   string `json:"hint"`
	DocURL string `json:"doc_url"`
}

func (e *cliErr) Error() string { return e.Code + ": " + e.Message }

func fail(code, msg string, lines ...string) *cliErr {
	return &cliErr{Code: code, Message: msg, Lines: lines}
}

func (e *cliErr) withFix(fix ...string) *cliErr { e.Fix = append(e.Fix, fix...); return e }

// jsonOut is set by --json: errors are printed as JSON too.
var jsonOut bool

func asCLIErr(err error) *cliErr {
	var ce *cliErr
	if errors.As(err, &ce) {
		return ce
	}
	if me, ok := mgmtapi.AsError(err); ok {
		e := fail(me.Code, me.Message)
		if me.Snippet != "" {
			e.Fix = append(e.Fix, "add to your tailnet policy:", "  "+me.Snippet)
		}
		if len(me.Missing) > 0 {
			b, _ := json.Marshal(me.Missing)
			e.Lines = append(e.Lines, "missing: "+string(b))
		}
		e.TraceID = me.TraceID
		return e
	}
	return fail("internal", netd.Redact(err.Error()))
}

func printErr(err error) {
	e := asCLIErr(err)
	if jsonOut {
		b, _ := json.Marshal(map[string]any{"error": jsonError(e)})
		fmt.Fprintln(os.Stderr, netd.Redact(string(termsafe.JSON(b))))
		return
	}
	// The message and lines can quote mgmt's or a host's error text, and
	// through it a tenant's or an internet client's (a bundler error, a
	// deploy error): escape them, keeping their line breaks. So are the
	// code (an older mgmt passed a host's on, #1096) and the fix lines (a
	// host's snippet).
	code := termsafe.String(e.Code)
	fmt.Fprintf(os.Stderr, "error [%s]: %s\n", code, netd.Redact(termsafe.Text(e.Message)))
	for _, l := range e.Lines {
		fmt.Fprintf(os.Stderr, "  %s\n", netd.Redact(termsafe.Text(l)))
	}
	for i, l := range e.Fix {
		if i == 0 {
			fmt.Fprintf(os.Stderr, "  fix: %s\n", termsafe.Text(l))
		} else {
			fmt.Fprintf(os.Stderr, "    %s\n", termsafe.Text(l))
		}
	}
	tr := ""
	if e.TraceID != "" {
		tr = "trace " + termsafe.String(e.TraceID) + " · "
	}
	fmt.Fprintf(os.Stderr, "  %s%s%s\n", tr, netd.DocBase, code)
}

// ---- flags ----

type flags struct {
	*flag.FlagSet
	stateDir *string
	json     *bool

	// help: how --help groups the flags (helpflags.go).
	help flagHelp
}

func newFlags(name string) *flags {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	f := &flags{FlagSet: fs}
	f.stateDir = fs.String("state-dir", "", "state directory (default $TW_STATE_DIR or ~/.tailworks)")
	f.json = fs.Bool("json", false, "machine-readable output")
	return f
}

// parse parses flags interleaved with positional args (tw kill X --cascade).
func (f *flags) parse(args []string) ([]string, error) {
	var pos []string
	for {
		if err := f.FlagSet.Parse(args); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return nil, &helpRequest{f: f}
			}
			return nil, fail("bad_request", err.Error(), "usage: tw "+usageOf(f.Name()))
		}
		args = f.FlagSet.Args()
		if len(args) == 0 {
			break
		}
		if args[0] == "--" {
			pos = append(pos, args[1:]...)
			break
		}
		pos = append(pos, args[0])
		args = args[1:]
	}
	jsonOut = *f.json
	return pos, nil
}

func usageOf(name string) string {
	for _, c := range commands {
		if c.name == name {
			return c.usage
		}
	}
	return name
}

// emit prints v as JSON (with --json); otherwise human() runs.
func emit(f *flags, v any, human func()) {
	if *f.json {
		b, _ := json.MarshalIndent(v, "", "  ")
		fmt.Println(netd.Redact(string(termsafe.JSON(b))))
		return
	}
	human()
}

func sortedKeys[M ~map[string]V, V any](m M) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
