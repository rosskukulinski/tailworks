// The importable env (`import { env } from "cloudflare:workers"`) during a
// ticketed handler invocation (#355).
//
// workerd's imported env is a Proxy onto the env of the current async
// context, which `withEnv(newEnv, fn)` (also from cloudflare:workers)
// replaces for the duration of fn and everything it schedules. The tenant
// main module hands withEnv to the runtime (hostd/gen importedenv.go), and
// a tailnet request, cron run, queue batch or service binding call that
// carries a create ticket runs its handler in a ticket scope: the imported
// env is a guarded env whose namespaces admit with the ticket of the scope
// they are *called* from, read from an AsyncLocalStorage at the call.
//
// Reading the ticket at the call, not when the namespace was obtained,
// matters because libraries cache what they read from the imported env:
// the Agents SDK keeps its namespace map in a WeakMap keyed by the env
// object, which for the imported env is one Proxy for the isolate's life.
// A namespace cached during one request and used during another admits
// with the second request's ticket, never the first's.
//
// A scope's authority ends when its handler settles: a timer or waitUntil
// task it left behind still runs in its async context, but admits nothing
// from then on. Outside any live scope (module init, an alarm, a request
// with no ticket, a public request) a guarded namespace admits nothing
// itself and the call reaches the raw stub, whose Host object lets it
// through only to an existing object, as for a raw binding.

import { AsyncLocalStorage } from "node:async_hooks";

type WithEnv = (env: any, fn: () => unknown) => unknown;

/** TicketScope is one ticketed handler invocation. */
export interface TicketScope {
  ticket: string;
  /** tw is the invocation's platform binding (TailnetApi). */
  tw: any;
  live: boolean;
}

let withEnvImpl: WithEnv | undefined;

let als: AsyncLocalStorage<TicketScope | undefined> | null = null;
try {
  als = new AsyncLocalStorage<TicketScope | undefined>();
} catch {
  als = null; // no async context: the imported env stays raw (admits nothing)
}

/** setWithEnv installs cloudflare:workers' withEnv (the generated tenant main module calls it once). */
export function setWithEnv(f: unknown): void {
  withEnvImpl = typeof f === "function" ? (f as WithEnv) : undefined;
}

/** currentScope is the live ticket scope the caller runs in, if any. */
export function currentScope(): TicketScope | undefined {
  const s = als?.getStore();
  return s && s.live ? s : undefined;
}

/**
 * inTicketScope runs fn in a ticket scope for (ticket, tw), with the
 * imported env replaced by scopedEnv (whose namespaces read currentScope()
 * when called). The scope ends when fn settles. Without withEnv or async
 * context (Node tests, a runtime that lacks them) fn runs as it is.
 */
export function inTicketScope<T>(ticket: string, tw: any, scopedEnv: () => any, fn: () => T): T {
  const w = withEnvImpl;
  if (!w || !als) return fn();
  const scope: TicketScope = { ticket, tw, live: true };
  const end = () => {
    scope.live = false;
  };
  let r: T;
  try {
    r = als.run(scope, () => w(scopedEnv(), fn)) as T;
  } catch (e) {
    end();
    throw e;
  }
  if (r && typeof (r as any).then === "function") {
    return (r as any).then(
      (v: unknown) => {
        end();
        return v;
      },
      (e: unknown) => {
        end();
        throw e;
      },
    ) as T;
  }
  end();
  return r;
}
