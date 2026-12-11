package compat

// A scripted Workers AI binding for the cloudflare/agents examples that need
// one (issue #325). tailworks doesn't provide Workers AI: it ignores an `ai`
// binding, so `env.AI` is undefined. The suite gives those examples a
// scripted `env.AI` from outside their code: the Worker entry it adds
// (aiEntry) re-exports the example's entry with each class the platform
// constructs (Durable Object, Workflow, sub-agent) and the default export
// wrapped, so the env they get has `AI` set to aiShim. The example's
// `src/` is unchanged; its wrangler config's `main` names the added entry.
// Both are listed in the row's Changes, and the row is published as
// "pass with change (scripted model)".

import (
	"fmt"
	"strings"
)

// aiStubText is what the scripted model answers.
const aiStubText = "tw-compat scripted Workers AI reply"

// aiShim is tw-compat-ai.js: the scripted binding and the wrappers.
const aiShim = `// Written by e2e/compat: a scripted Workers AI binding. No account, no
// network, no model. env.AI.run() answers a chat model with a fixed reply
// (an OpenAI-style chat completion, which workers-ai-provider reads, also
// when it asked for a stream), a JSON-schema request with an object that
// fits the schema, and an embedding model with a fixed vector.
export const AI_STUB_TEXT = "` + aiStubText + `";

function fromSchema(s, depth = 0) {
  if (!s || typeof s !== "object" || depth > 8) return null;
  if (s.const !== undefined) return s.const;
  if (Array.isArray(s.enum) && s.enum.length) return s.enum[0];
  for (const k of ["anyOf", "oneOf", "allOf"]) if (Array.isArray(s[k]) && s[k].length) return fromSchema(s[k][0], depth + 1);
  const t = Array.isArray(s.type) ? s.type.find((x) => x !== "null") : s.type;
  switch (t) {
    case "object": {
      const o = {};
      for (const [k, v] of Object.entries(s.properties ?? {})) o[k] = fromSchema(v, depth + 1);
      return o;
    }
    case "array":
      return s.items ? [fromSchema(s.items, depth + 1)] : [];
    case "string":
      return AI_STUB_TEXT;
    case "number":
    case "integer":
      return s.minimum ?? 1;
    case "boolean":
      return true;
    default:
      return null;
  }
}

function completion(content) {
  return {
    id: "chatcmpl-twcompat",
    object: "chat.completion",
    created: 1,
    model: "tw-compat",
    response: content,
    choices: [{ index: 0, message: { role: "assistant", content, tool_calls: [] }, finish_reason: "stop" }],
    usage: { prompt_tokens: 1, completion_tokens: 1, total_tokens: 2 },
  };
}

function run(model, inputs = {}) {
  if (inputs.text !== undefined && inputs.messages === undefined && inputs.prompt === undefined) {
    const n = Array.isArray(inputs.text) ? inputs.text.length : 1;
    return { shape: [n, 8], data: Array.from({ length: n }, () => [1, 0, 0, 0, 0, 0, 0, 0]) };
  }
  const rf = inputs.response_format;
  if (rf && (rf.type === "json_schema" || rf.type === "json_object")) {
    const schema = rf.json_schema?.schema ?? rf.json_schema ?? rf.schema;
    return completion(JSON.stringify(fromSchema(schema) ?? {}));
  }
  return completion(AI_STUB_TEXT);
}

export const scriptedAI = {
  async run(model, inputs, _options) {
    return run(model, inputs);
  },
  gateway(_id) {
    return {
      async run(entries) {
        const e = Array.isArray(entries) ? entries[0] : entries;
        return Response.json(run(e?.endpoint, e?.query));
      },
      async getUrl() {
        return "https://gateway.invalid/tw-compat";
      },
    };
  },
  async models() {
    return [];
  },
};

// withAI is env with AI set to the scripted binding.
export function withAI(env) {
  if (!env || typeof env !== "object") return env;
  return new Proxy(env, {
    get(t, k) {
      return k === "AI" ? scriptedAI : Reflect.get(t, k);
    },
    has(t, k) {
      return k === "AI" || Reflect.has(t, k);
    },
  });
}

// wrapClass is C, constructed with withAI(env) (a Durable Object, a
// Workflow, a WorkerEntrypoint: all take (ctx, env)). Same name.
export function wrapClass(C) {
  if (typeof C !== "function") return C;
  const W = class extends C {
    constructor(ctx, env, ...rest) {
      super(ctx, withAI(env), ...rest);
    }
  };
  Object.defineProperty(W, "name", { value: C.name });
  return W;
}

// wrapDefault is the default export with withAI(env) for each handler.
export function wrapDefault(d) {
  if (typeof d === "function") return wrapClass(d);
  if (!d || typeof d !== "object") return d;
  const out = {};
  for (const [k, v] of Object.entries(d)) {
    out[k] = typeof v === "function" ? (a, env, ctx) => v.call(d, a, withAI(env), ctx) : v;
  }
  return out;
}
`

// aiEntry is tw-compat-ai-entry.js: the example's entry module (main,
// relative to the project directory, without its extension) re-exported,
// with classes and the default export wrapped.
func aiEntry(main string, classes []string) string {
	var b strings.Builder
	b.WriteString("// Written by e2e/compat: the example's entry, unchanged, re-exported with\n")
	b.WriteString("// a scripted env.AI (tw-compat-ai.js) for the classes the platform constructs\n")
	b.WriteString("// and the default export. A named export below shadows the `export *` one.\n")
	fmt.Fprintf(&b, "import * as m from %q;\n", "./"+main)
	b.WriteString("import { wrapClass, wrapDefault } from \"./tw-compat-ai.js\";\n\n")
	fmt.Fprintf(&b, "export * from %q;\n", "./"+main)
	for _, c := range classes {
		fmt.Fprintf(&b, "export const %s = wrapClass(m.%s);\n", c, c)
	}
	b.WriteString("export default wrapDefault(m.default);\n")
	return b.String()
}

const aiEntryFile = "tw-compat-ai-entry.js"

// agentsAI is a cloudflare/agents example that needs Workers AI, run with
// the scripted env.AI. main is its wrangler `main` without the extension;
// classes are the classes its entry exports.
func agentsAI(id, dir, main string, classes []string, f func(*Project)) *Project {
	return agentsUp(id, dir, func(p *Project) {
		p.Files = map[string]string{
			"tw-compat-ai.js": aiShim,
			aiEntryFile:       aiEntry(main, classes),
		}
		p.Main = aiEntryFile
		p.ScriptedModel = true
		p.Changes = []string{aiChange(main, classes)}
		f(p)
	})
}

// aiChange is the row's account of the substitution.
func aiChange(main string, classes []string) string {
	cs := make([]string, len(classes))
	for i, c := range classes {
		cs[i] = "`" + c + "`"
	}
	return "scripted Workers AI: tailworks has no `env.AI`, so the suite adds a Worker entry that re-exports `" + main + "` unchanged with " +
		strings.Join(cs, ", ") + " and the default export given an `env.AI` whose `run()` returns a fixed reply (no model is called); wrangler.jsonc's `main` names that entry; `src/` is unchanged"
}
