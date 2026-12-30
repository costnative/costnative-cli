package main

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/costnative/costnative-cli/internal/costnative"
	"github.com/costnative/costnative-cli/internal/server"
)

// The smoke test runs only when it is given a real token, so `go test ./...` never reaches a
// deployed API.
const (
	smokeTokenEnv      = "COSTNATIVE_MCP_SMOKE_API_TOKEN"
	smokeWriteTokenEnv = "COSTNATIVE_MCP_SMOKE_WRITE_API_TOKEN"
	smokeBaseURLEnv    = "COSTNATIVE_MCP_SMOKE_BASE_URL"
	smokeBaseURL       = "https://api.costnative.dev"
	// smokeDocsEnv set to "skip" leaves the docs tools uncalled, so a run that must not depend on
	// the public docs portal, stack CI's, passes while the portal is down.
	smokeDocsEnv = "COSTNATIVE_MCP_SMOKE_DOCS"
	smokeDocsAsk = "how do I manage budgets with Terraform?"
)

// TestSmokeAgainstADeployedAPI starts the server over stdio against a deployed Public API and
// calls every tool its token is served once. It fails when the token is not served every read tool
// the Read only preset's capabilities reach, when it is served a write tool (a Read only token
// carries no write capability), when a tool refuses, or when list_cost_reports names no report or
// list_budgets no budget, which would leave the tools that read one uncalled.
func TestSmokeAgainstADeployedAPI(t *testing.T) {
	token := os.Getenv(smokeTokenEnv)
	if token == "" {
		t.Skip(smokeTokenEnv + " is not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	cs, stderr := smokeSession(ctx, t, token)

	tools, err := cs.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if writes := servedWrites(tools.Tools); len(writes) > 0 {
		t.Fatalf("a Read only token is served the write tools %v; smoke reads with a Read only token, writes with %s", writes, smokeWriteTokenEnv)
	}
	workspace := smokeWorkspace(ctx, t, cs, tools.Tools)
	tokenType := smokeTokenType(ctx, t, cs, tools.Tools, workspace)
	if missing := unserved(tools.Tools, tokenType); len(missing) > 0 {
		t.Fatalf("the token is served %d of the tools the server declares, without %v; the Read only preset must grant every capability they need\n%s",
			len(tools.Tools), missing, stderr)
	}
	byName := map[string]*mcp.Tool{}
	for _, tool := range tools.Tools {
		byName[tool.Name] = tool
	}
	inWorkspace := func(name string, args map[string]any) map[string]any {
		if workspace != "" && takes(byName[name], "workspace_id") {
			args["workspace_id"] = workspace
		}
		return args
	}
	firsts := map[string]string{}
	first := func(list string) string {
		if id, read := firsts[list]; read || byName[list] == nil {
			return id
		}
		firsts[list] = firstID(smokeCall(ctx, t, cs, list, inWorkspace(list, map[string]any{})))
		return firsts[list]
	}
	for _, e := range server.Catalog() {
		if byName[e.Name] == nil || e.Capability == server.NoCapability && slices.Contains(docsTools, e.Name) {
			continue
		}
		if e.Unsmoked != "" {
			t.Logf("%s: left out, %s", e.Name, e.Unsmoked)
			continue
		}
		args, whole := e.ExampleArgs(time.Now().UTC(), first)
		if !whole {
			t.Logf("%s: left out, the workspace holds nothing it reads", e.Name)
			continue
		}
		smokeCall(ctx, t, cs, e.Name, inWorkspace(e.Name, args))
	}
	for _, list := range []string{"list_cost_reports", "list_budgets"} {
		if firsts[list] == "" {
			t.Errorf("%s names nothing, so the tools that read one were never called; smoke with a token whose first workspace holds a saved report and a budget", list)
		}
	}
	smokeDocs(t, func(name string, args map[string]any) string { return smokeCall(ctx, t, cs, name, args) })
	if strings.Contains(stderr.String(), token) {
		t.Error("the server logged its token")
	}
}

// docsTools are called by smokeDocs, which can be left out.
var docsTools = []string{"search_docs", "get_doc_page"}

// smokeDocs asks search_docs what an engineer asks, then reads its first result with get_doc_page,
// unless smokeDocsEnv says to skip them.
func smokeDocs(t *testing.T, call func(name string, args map[string]any) string) {
	t.Helper()
	if os.Getenv(smokeDocsEnv) == "skip" {
		t.Logf("%s=skip: the docs tools are not called", smokeDocsEnv)
		return
	}
	var found struct {
		Results []struct {
			URL string `json:"url"`
		} `json:"results"`
	}
	text := call("search_docs", map[string]any{"search": smokeDocsAsk})
	if json.Unmarshal([]byte(text), &found) != nil || len(found.Results) == 0 {
		t.Fatalf("search_docs found nothing for %q: %s", smokeDocsAsk, text)
	}
	t.Logf("search_docs: %s first", found.Results[0].URL)
	var page struct {
		Markdown string `json:"markdown"`
	}
	text = call("get_doc_page", map[string]any{"url": found.Results[0].URL})
	if json.Unmarshal([]byte(text), &page) != nil || page.Markdown == "" {
		t.Fatalf("get_doc_page read nothing at %s: %.200s", found.Results[0].URL, text)
	}
}

// smokeSession starts the server over stdio with token against the deployed API the environment
// names, and returns the client session and the server's stderr.
func smokeSession(ctx context.Context, t *testing.T, token string) (*mcp.ClientSession, *syncBuffer) {
	t.Helper()
	cmd := exec.Command(os.Args[0], wordMCP, mcpServe)
	cmd.Env = append(withoutCostnative(os.Environ()), mainEnv+"=1", "COSTNATIVE_API_TOKEN="+token, "COSTNATIVE_BASE_URL="+smokeBase())
	stderr := &syncBuffer{}
	cmd.Stderr = stderr
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "smoke", Version: "test"}, nil).
		Connect(ctx, &mcp.CommandTransport{Command: cmd}, nil)
	if err != nil {
		t.Fatalf("connecting: %v\n%s", err, stderr)
	}
	t.Cleanup(func() { _ = cs.Close() })
	return cs, stderr
}

func smokeBase() string {
	if baseURL := os.Getenv(smokeBaseURLEnv); baseURL != "" {
		return baseURL
	}
	return smokeBaseURL
}

// smokeWorkspace names the workspace to act in: for an organization token the first that
// list_workspaces names, as an assistant learns it, and for a workspace token its own (empty).
func smokeWorkspace(ctx context.Context, t *testing.T, cs *mcp.ClientSession, tools []*mcp.Tool) string {
	t.Helper()
	if !slices.ContainsFunc(tools, func(tool *mcp.Tool) bool { return tool.Name == "list_workspaces" }) {
		return ""
	}
	text := smokeCall(ctx, t, cs, "list_workspaces", nil)
	var listed struct {
		Items []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if json.Unmarshal([]byte(text), &listed) != nil || len(listed.Items) == 0 {
		t.Fatalf("list_workspaces named no workspace: %s", text)
	}
	t.Logf("acting in workspace %s", listed.Items[0].ID)
	return listed.Items[0].ID
}

// smokeTokenType calls get_workspace_context and returns the type of token it names, which decides
// whether the organization's own tools are served. It is empty when the tool is not served.
func smokeTokenType(ctx context.Context, t *testing.T, cs *mcp.ClientSession, tools []*mcp.Tool, workspace string) costnative.APITokenType {
	t.Helper()
	i := slices.IndexFunc(tools, func(tool *mcp.Tool) bool { return tool.Name == "get_workspace_context" })
	if i < 0 {
		return ""
	}
	args := map[string]any{}
	if workspace != "" && takes(tools[i], "workspace_id") {
		args["workspace_id"] = workspace
	}
	text := smokeCall(ctx, t, cs, "get_workspace_context", args)
	var out struct {
		Token struct {
			Type costnative.APITokenType `json:"type"`
		} `json:"token"`
	}
	if err := json.Unmarshal([]byte(text), &out); err != nil {
		t.Fatalf("get_workspace_context answered no token: %v\n%s", err, text)
	}
	t.Logf("the token is a %s token", out.Token.Type)
	return out.Token.Type
}

// takes reports whether the tool's input schema has the argument.
func takes(tool *mcp.Tool, argument string) bool {
	var schema struct {
		Properties map[string]any `json:"properties"`
	}
	raw, _ := json.Marshal(tool.InputSchema)
	_ = json.Unmarshal(raw, &schema)
	_, ok := schema.Properties[argument]
	return ok
}

// smokeCall calls one tool and returns the text an assistant reads, failing the test with that
// text when the call is refused.
func smokeCall(ctx context.Context, t *testing.T, cs *mcp.ClientSession, name string, args map[string]any) string {
	t.Helper()
	res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	text := toolText(res)
	if res.IsError {
		t.Errorf("%s refused: %s", name, text)
	} else {
		t.Logf("%s: ok", name)
	}
	return text
}

// unserved names each tool a Read only token of tokenType is meant to reach that the served list
// leaves out. The servers' docs and refusal tell a customer to give an assistant a Read only token,
// so a capability the preset stops granting takes its tools away from every customer. A read behind
// a capability the preset never held, as manageTags or viewUsers, is not expected: the server's
// tests call it.
func unserved(served []*mcp.Tool, tokenType costnative.APITokenType) []string {
	declared := server.ToolNames(&costnative.Me{TokenType: tokenType, Capabilities: readOnlyPreset()})
	return slices.DeleteFunc(declared, func(name string) bool {
		return slices.ContainsFunc(served, func(tool *mcp.Tool) bool { return tool.Name == name })
	})
}

// readOnlyPreset is what the tools need of the API's Read only preset: every view capability outside
// the administration group, which holds viewUsers and viewAuditLog.
func readOnlyPreset() []costnative.APITokenCapability {
	return slices.DeleteFunc(catalogCapabilities(), func(c costnative.APITokenCapability) bool {
		return !strings.HasPrefix(string(c), "view") || c == costnative.APITokenCapabilityViewUsers || c == costnative.APITokenCapabilityViewAuditLog
	})
}

// writeTools names every write tool the server declares: those a token with every capability is
// served only once its organization lets AI agents create and change objects.
func writeTools() []string {
	reads := server.ToolNames(&costnative.Me{TokenType: costnative.APITokenTypeOrganization, Capabilities: catalogCapabilities()})
	all := server.ToolNames(&costnative.Me{TokenType: costnative.APITokenTypeOrganization, Capabilities: catalogCapabilities(), IsAgentWriteAllowed: true})
	return slices.DeleteFunc(all, func(name string) bool { return slices.Contains(reads, name) })
}

// servedWrites names each served tool that writes.
func servedWrites(served []*mcp.Tool) []string {
	writes := writeTools()
	var names []string
	for _, tool := range served {
		if slices.Contains(writes, tool.Name) {
			names = append(names, tool.Name)
		}
	}
	return names
}

// TestUnservedExpectsOnlyWhatTheReadOnlyPresetGrants: a token holding exactly the API's Read only
// preset, every view capability outside administration, is served every tool unserved expects, and
// one missing a capability the preset holds is still caught.
func TestUnservedExpectsOnlyWhatTheReadOnlyPresetGrants(t *testing.T) {
	preset := []costnative.APITokenCapability{
		costnative.APITokenCapabilityViewOrganization, costnative.APITokenCapabilityViewSubscription, costnative.APITokenCapabilityViewWorkspace,
		costnative.APITokenCapabilityViewConnections, costnative.APITokenCapabilityViewCosts, costnative.APITokenCapabilityViewBudgets,
		costnative.APITokenCapabilityViewCostReports, costnative.APITokenCapabilityViewDashboards, costnative.APITokenCapabilityViewAnomalies,
		costnative.APITokenCapabilityViewReportSchedules, costnative.APITokenCapabilityViewTags, costnative.APITokenCapabilityViewSavingsFindings,
		costnative.APITokenCapabilityViewCostAllocation,
	}
	served := func(capabilities []costnative.APITokenCapability) []*mcp.Tool {
		var tools []*mcp.Tool
		for _, name := range server.ToolNames(&costnative.Me{TokenType: costnative.APITokenTypeOrganization, Capabilities: capabilities}) {
			tools = append(tools, &mcp.Tool{Name: name})
		}
		return tools
	}
	if missing := unserved(served(preset), costnative.APITokenTypeOrganization); len(missing) > 0 {
		t.Errorf("a Read only token is served every tool its capabilities reach, yet unserved names %v", missing)
	}
	withoutCosts := slices.DeleteFunc(slices.Clone(preset), func(c costnative.APITokenCapability) bool { return c == costnative.APITokenCapabilityViewCosts })
	if missing := unserved(served(withoutCosts), costnative.APITokenTypeOrganization); !slices.Contains(missing, "query_costs") {
		t.Errorf("a token without viewCosts leaves query_costs unserved, yet unserved names %v", missing)
	}
}
