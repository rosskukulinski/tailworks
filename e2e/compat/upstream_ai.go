package compat

// The third pass over the upstream examples of issue #325: the
// cloudflare/agents examples that need Workers AI and nothing else
// tailworks lacks, run with the scripted env.AI of aimodel.go. Published as
// "pass with change (scripted model)".

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// upstreamAIProjects are appended to Projects() after upstreamMoreProjects.
func upstreamAIProjects() []*Project {
	return []*Project{
		agentsAI("ag-a2a", "a2a", "src/server", []string{"MyA2A"}, func(p *Project) {
			p.What = "An agent as an A2A protocol server (`@a2a-js/sdk`): agent card, JSON-RPC `message/send`, task state in Durable Object SQLite"
			p.Exercises = []string{"agents-sdk", "do-storage", "assets"}
			p.Build = viteBuild
			p.Probe = probeA2A
		}),
		agentsAI("ag-codemode-browser", "codemode-browser", "src/server", []string{"BrowserCodemode"}, func(p *Project) {
			pinAgentsWorkspace(p, "@cloudflare/ai-chat", "@cloudflare/codemode")
			addAgentsPeers(p, "@ai-sdk/react")
			p.What = "`AIChatAgent` whose one tool runs in the browser (client tool schemas): a chat turn. The scripted model calls no tool"
			p.Exercises = []string{"agents-sdk", "websockets", "assets"}
			p.Build = viteBuild
			p.Probe = probeAIChat("browser-codemode")
		}),
		agentsAI("ag-context-overflow", "context-overflow-recovery", "src/server", []string{"ContextOverflowAgent"}, func(p *Project) {
			pinAgentsWorkspace(p, "@cloudflare/think")
			addAgentsPeers(p, "@ai-sdk/react", "just-bash")
			p.What = "Think agent with context-overflow recovery (compaction): a chat turn. The scripted model never overflows"
			p.Exercises = []string{"agents-sdk", "websockets", "do-storage", "assets"}
			p.Build = viteBuild
			p.Probe = probeAIChat("context-overflow-agent")
		}),
		agentsAI("ag-dynamic-tools", "dynamic-tools", "src/server", []string{"DynamicToolsAgent"}, func(p *Project) {
			pinAgentsWorkspace(p, "@cloudflare/ai-chat")
			addAgentsPeers(p, "@ai-sdk/react")
			p.What = "`AIChatAgent` with tools registered at run time: a chat turn. The scripted model calls no tool"
			p.Exercises = []string{"agents-sdk", "websockets", "assets"}
			p.Build = viteBuild
			p.Probe = probeAIChat("dynamic-tools-agent")
		}),
		agentsAI("ag-mcp-rpc-transport", "mcp-rpc-transport", "src/server", []string{"MyMCP", "Chat"}, func(p *Project) {
			pinAgentsWorkspace(p, "@cloudflare/ai-chat")
			addAgentsPeers(p, "@ai-sdk/react", "@modelcontextprotocol/server")
			p.What = "`AIChatAgent` connected to an `McpAgent` in the same Worker over the RPC transport, and the McpAgent over HTTP at `/mcp`: a chat turn, an MCP tool call"
			p.Exercises = []string{"agents-sdk", "mcp", "do-rpc", "websockets", "assets"}
			p.Build = viteBuild
			p.Probe = probeMCPRPCTransport
		}),
		agentsAI("ag-resumable-stream-chat", "resumable-stream-chat", "src/server", []string{"ResumableStreamingChat"}, func(p *Project) {
			pinAgentsWorkspace(p, "@cloudflare/ai-chat")
			addAgentsPeers(p, "@ai-sdk/react")
			p.What = "`AIChatAgent` with resumable streams: a chat turn, and the reply in the persisted messages a new connection gets"
			p.Exercises = []string{"agents-sdk", "websockets", "do-storage", "assets"}
			p.Build = viteBuild
			p.Probe = probeAIChatPersisted("resumable-streaming-chat")
		}),
		agentsAI("ag-structured-input", "structured-input", "src/server", []string{"StructuredInputAgent"}, func(p *Project) {
			pinAgentsWorkspace(p, "@cloudflare/ai-chat")
			addAgentsPeers(p, "@ai-sdk/react")
			p.What = "`AIChatAgent` with client-side input tools (no `execute`): a chat turn. The scripted model asks no question"
			p.Exercises = []string{"agents-sdk", "websockets", "assets"}
			p.Build = viteBuild
			p.Probe = probeAIChat("structured-input-agent")
		}),
		agentsAI("ag-think-submissions", "think-submissions", "src/server", []string{"TaskAgent"}, func(p *Project) {
			pinAgentsWorkspace(p, "@cloudflare/think")
			addAgentsPeers(p, "@ai-sdk/react", "just-bash")
			p.What = "Think durable submissions: `submitTask` (`submitMessages`) ACK, idempotent retry, the turn run to completion, `listTasks`"
			p.Exercises = []string{"agents-sdk", "do-storage", "alarms", "websockets", "assets"}
			p.Build = viteBuild
			p.Probe = probeThinkSubmissions
		}),
		agentsAI("ag-think-workflows", "think-workflows", "src/index", []string{"ReportAgent", "ReportWorkflow"}, func(p *Project) {
			pinAgentsWorkspace(p, "@cloudflare/think")
			addAgentsPeers(p, "just-bash")
			p.What = "`ThinkWorkflow`: a Workflow runs one Think step, waits for approval over HTTP, then applies the report"
			p.Exercises = []string{"agents-sdk", "workflows", "do-storage"}
			p.Expect = Expect{Kind: ExpectProbeFail, Compat: "workflows",
				Why: "the workflow's Think step fails at once ([#816](https://github.com/rosskukulinski/tailworks/issues/816)): workerd's Workflows engine ends the run while `step.waitForEvent` waits for the Think turn (`WorkflowAbortedError`, to resume it when the event comes), and `ThinkWorkflow` catches that as a prompt timeout (`Timed out waiting for Think prompt`), so no report is drafted"}
			p.Probe = probeThinkWorkflows
		}),
		agentsAI("ag-vue-chat", "vue-chat", "src/server", []string{"ChatAgent"}, func(p *Project) {
			pinAgentsWorkspace(p, "@cloudflare/ai-chat")
			p.What = "`AIChatAgent` behind a Vue client (`@ai-sdk/vue`): a chat turn"
			p.Exercises = []string{"agents-sdk", "websockets", "assets"}
			p.Build = viteBuild
			p.Probe = probeAIChat("chat-agent")
		}),
		agentsAI("ag-web-fetch-lab", "web-fetch-lab", "src/server", []string{"WebFetchLabAgent"}, func(p *Project) {
			pinAgentsWorkspace(p, "@cloudflare/ai-chat")
			addAgentsPeers(p, "@ai-sdk/react")
			p.What = "`AIChatAgent` with `web_search` and `web_fetch` tools: a chat turn. The scripted model calls no tool, and the Workers AI web APIs (`toMarkdown`, search) are not run"
			p.Exercises = []string{"agents-sdk", "websockets", "assets"}
			p.Build = viteBuild
			p.Probe = probeAIChat("web-fetch-lab-agent")
		}),
		agentsAI("ag-web-research", "web-research", "src/server", []string{"ResearchAgent"}, func(p *Project) {
			pinAgentsWorkspace(p, "@cloudflare/ai-chat")
			addAgentsPeers(p, "@ai-sdk/react")
			p.What = "`AIChatAgent` with the `web_search` tool: a chat turn. The scripted model calls no tool, and Cloudflare's Web Search API is not run"
			p.Exercises = []string{"agents-sdk", "websockets", "assets"}
			p.Build = viteBuild
			p.Probe = probeAIChat("research-agent")
		}),
	}
}

// agentsWorkspace are the cloudflare/agents packages the examples depend
// on as "*" (pnpm workspace links), at their versions at agentsCommit: the
// published "*" is newer and wants a newer `agents`.
var agentsWorkspace = map[string]string{
	"@cloudflare/ai-chat":  "0.12.3",
	"@cloudflare/codemode": "0.5.6",
	"@cloudflare/think":    "0.24.0",
}

// pinAgentsWorkspace pins those of p's dependencies, and says so.
func pinAgentsWorkspace(p *Project, names ...string) {
	var said []string
	for _, n := range names {
		p.Pins[n] = agentsWorkspace[n]
		said = append(said, fmt.Sprintf("%q %s", n, agentsWorkspace[n]))
	}
	p.Workarounds[0] += "; likewise " + strings.Join(said, " and ")
}

// agentsPeers are optional peers of `agents` that the monorepo root
// provides (its own devDependencies), which an example's build needs.
var agentsPeers = map[string]string{
	"@ai-sdk/react":                "^4.0.0",
	"@modelcontextprotocol/server": MCPServerVersion,
	"just-bash":                    "^3.0.2",
}

// addAgentsPeers adds those to p's dependencies, and says so.
func addAgentsPeers(p *Project, names ...string) {
	if p.AddDeps == nil {
		p.AddDeps = map[string]string{}
	}
	var said []string
	for _, n := range names {
		p.AddDeps[n] = agentsPeers[n]
		said = append(said, n+"@"+agentsPeers[n])
	}
	p.Workarounds = append(p.Workarounds, strings.Join(said, ", ")+" added: optional peers of `agents` its build needs, which the monorepo root provides")
}

// --- probes ---

// aiChatTurn sends one user message the way useAgentChat does
// (cf_agent_use_chat_request) and waits for the scripted reply in the
// response stream.
func aiChatTurn(a *AgentWS, text string) error {
	id := fmt.Sprintf("compat-chat-%d", time.Now().UnixNano()%1e9)
	body, _ := json.Marshal(map[string]any{
		"messages": []any{map[string]any{"id": "u-" + id, "role": "user", "parts": []any{map[string]any{"type": "text", "text": text}}}},
		"trigger":  "submit-message",
	})
	msg, _ := json.Marshal(map[string]any{"type": "cf_agent_use_chat_request", "id": id, "init": map[string]any{"method": "POST", "body": string(body)}})
	if err := a.Send(string(msg)); err != nil {
		return err
	}
	_, err := a.Wait(90*time.Second, func(m string) bool {
		return strings.Contains(m, "cf_agent_use_chat_response") && strings.Contains(m, aiStubText)
	})
	return err
}

// probeAIChat: the page, then one chat turn with the agent class (its
// kebab-case routing name) under a name of this run.
func probeAIChat(class string) func(r *Run) error {
	return func(r *Run) error {
		if err := r.Get("/", "sec-fetch-mode", "navigate").Want(200, "<html"); err != nil {
			return err
		}
		a, err := r.Agent("/agents/" + class + "/" + compatName())
		if err != nil {
			return err
		}
		defer a.Close()
		return aiChatTurn(a, "hello from the tailnet")
	}
}

// probeAIChatPersisted: a chat turn, then a second connection gets the
// conversation, reply included (cf_agent_chat_messages).
func probeAIChatPersisted(class string) func(r *Run) error {
	return func(r *Run) error {
		if err := r.Get("/", "sec-fetch-mode", "navigate").Want(200, "<html"); err != nil {
			return err
		}
		path := "/agents/" + class + "/" + compatName()
		a, err := r.Agent(path)
		if err != nil {
			return err
		}
		defer a.Close()
		if err := aiChatTurn(a, "hello from the tailnet"); err != nil {
			return err
		}
		b, err := r.Agent(path)
		if err != nil {
			return err
		}
		defer b.Close()
		_, err = b.Wait(30*time.Second, func(m string) bool {
			return strings.Contains(m, "cf_agent_chat_messages") && strings.Contains(m, aiStubText)
		})
		return err
	}
}

func probeA2A(r *Run) error {
	var card struct {
		Name string `json:"name"`
		URL  string `json:"url"`
	}
	if err := getJSON(r, "/.well-known/agent-card.json", &card); err != nil || card.Name == "" {
		return fmt.Errorf("agent card: %v %+v", err, card)
	}
	r.Note("agent card: %s", card.Name)
	req := map[string]any{"jsonrpc": "2.0", "id": 1, "method": "message/send", "params": map[string]any{
		"message": map[string]any{"kind": "message", "role": "user", "messageId": "m-" + compatName(), "parts": []any{map[string]any{"kind": "text", "text": "hello from the tailnet"}}},
	}}
	res := r.PostJSON("/a2a", req)
	if err := res.Want(200, aiStubText); err != nil {
		return err
	}
	// The executor answers with the agent's message (the model's reply).
	if !strings.Contains(res.Body, `"role":"agent"`) {
		return fmt.Errorf("message/send: want the agent's message, got %s", tail(res.Body, 400))
	}
	return nil
}

func probeMCPRPCTransport(r *Run) error {
	if err := probeAIChat("chat")(r); err != nil {
		return err
	}
	m, _, err := r.MCPConnect("/mcp")
	if err != nil {
		return err
	}
	out, err := m.Tool("add", map[string]any{"a": 41})
	if err != nil || !strings.Contains(out, "41") {
		return fmt.Errorf("mcp add: %q %v", out, err)
	}
	return nil
}

func probeThinkSubmissions(r *Run) error {
	if err := r.Get("/", "sec-fetch-mode", "navigate").Want(200, "<html"); err != nil {
		return err
	}
	a, err := r.Agent("/agents/task-agent/" + compatName())
	if err != nil {
		return err
	}
	defer a.Close()
	var sub struct {
		SubmissionID string `json:"submissionId"`
		Accepted     bool   `json:"accepted"`
		Status       string `json:"status"`
	}
	out, err := a.RPC("submitTask", "summarize the tailnet", "compat-key")
	if err != nil {
		return err
	}
	if json.Unmarshal(out, &sub); sub.SubmissionID == "" || !sub.Accepted {
		return fmt.Errorf("submitTask: %s", out)
	}
	// The same idempotency key: the same submission, no second turn.
	out, err = a.RPC("submitTask", "summarize the tailnet", "compat-key")
	if err != nil {
		return err
	}
	if !strings.Contains(string(out), sub.SubmissionID) {
		return fmt.Errorf("retry with the same key: %s, want submission %s", out, sub.SubmissionID)
	}
	return Eventually(90*time.Second, func() error {
		out, err := a.RPC("inspectTask", sub.SubmissionID)
		if err != nil {
			return err
		}
		if !strings.Contains(string(out), `"completed"`) {
			return fmt.Errorf("inspectTask: %s", tail(string(out), 300))
		}
		return nil
	})
}

func probeThinkWorkflows(r *Run) error {
	var start struct {
		WorkflowID string `json:"workflowId"`
		ReportID   string `json:"reportId"`
	}
	res := r.PostJSON("/reports", map[string]any{"topic": "tailnet incident trends"})
	if err := res.Want(200); err != nil {
		return err
	}
	if err := res.JSON(&start); err != nil || start.WorkflowID == "" {
		return fmt.Errorf("POST /reports: %v %s", err, res)
	}
	// The Think step drafts the report (the scripted model's object fits
	// the step's schema), then the workflow waits for the approval.
	if err := Eventually(120*time.Second, func() error {
		return r.Get("/reports/"+start.ReportID).Want(200, `"status":"drafted"`, aiStubText)
	}); err != nil {
		return err
	}
	if err := r.PostJSON("/reports/"+start.WorkflowID+"/approval", map[string]any{"approved": true, "notes": "compat"}).Want(200, `"ok":true`); err != nil {
		return err
	}
	return Eventually(120*time.Second, func() error {
		return r.Get("/reports/"+start.ReportID).Want(200, `"status":"approved"`, `"approvalNotes":"compat"`)
	})
}
