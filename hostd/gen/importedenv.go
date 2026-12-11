package gen

// importedEnvMain is the tenant main module's hand-off of workerd's
// withEnv to the runtime (#355): while a ticketed request, cron run,
// queue batch or service binding call is handled, the imported env
// (import { env } from "cloudflare:workers") is guarded like the
// handler's env and admits with that invocation's ticket
// (js/packages/tailnet/src/importedenv.ts, docs/create-admission.md).
func importedEnvMain() string {
	return `import { withEnv as __TW_withEnv } from "cloudflare:workers";
import { setWithEnv as __TW_setWithEnv } from "./__tw_rt.js";
__TW_setWithEnv(__TW_withEnv);
`
}
