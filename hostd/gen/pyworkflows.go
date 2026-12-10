package gen

import (
	"strings"

	"github.com/rosskukulinski/tailworks/hostd/bundle"
)

// Python Workflows (issue #424, ADR-python-workflows).

// pyWorkflowsFrontJS is the front module's part for a Python app's
// Workflows: one JavaScript WorkflowEntrypoint per Workflow class, which
// the engine runs (the tenant's workflowsEngine names it, as for a
// JavaScript app) and __tw_main.js wraps with wrapWorkflowClass. Its run()
// calls the Python class's run() in tenant-py over a front-only binding,
// with the step it was given behind an RpcTarget.
func pyWorkflowsFrontJS(py *bundle.App) string {
	if len(py.Workflows) == 0 {
		return ""
	}
	var c strings.Builder
	c.WriteString(`import { WorkflowEntrypoint as __TW_WorkflowEntrypoint, RpcTarget as __TW_RpcTarget } from "cloudflare:workers";
// The step a Python Workflow's run() gets: the engine's step, as the runtime
// wrapped it (approval waits), behind an RpcTarget so it crosses the binding.
class __TW_PyStep extends __TW_RpcTarget {
  #s;
  constructor(s) {
    super();
    this.#s = s;
  }
  do(...a) {
    return this.#s.do(...a);
  }
  sleep(...a) {
    return this.#s.sleep(...a);
  }
  sleepUntil(...a) {
    return this.#s.sleepUntil(...a);
  }
  waitForEvent(...a) {
    return this.#s.waitForEvent(...a);
  }
}
function __TW_pyWorkflow(binding) {
  return class extends __TW_WorkflowEntrypoint {
    run(event, step) {
      return this.env[binding].run(event, new __TW_PyStep(step));
    }
  };
}
`)
	for _, w := range py.Workflows {
		c.WriteString("export const " + w.Class + " = __TW_pyWorkflow(" + jsq(pyWorkflowBinding(w.Class)) + ");\n")
	}
	return c.String()
}

// pyWorkflowBinding is the front's binding to a Python Workflow class.
func pyWorkflowBinding(class string) string { return "__TW_PY_WF_" + class }

// pyWorkflowsFrontBindings are the front's bindings to tenant-py's
// Workflow classes.
func pyWorkflowsFrontBindings(py *bundle.App) string {
	var c strings.Builder
	for _, w := range py.Workflows {
		c.WriteString("    (name = " + cq(pyWorkflowBinding(w.Class)) + ", service = (name = \"tenant-py\", entrypoint = " + cq(w.Class) + ")),\n")
	}
	return c.String()
}
