package server

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/costnative/costnative-cli/internal/apitest"
	"github.com/costnative/costnative-cli/internal/costnative"
)

const (
	contractPath = "../costnative/testdata/public.v1.json"
	tokenSecret  = "cfk_org_s3cr3t-value-never-echoed"
)

// sampleID is the id of the kind prefix names in an answer of the test API.
func sampleID(prefix string) string { return prefix + "_" + strings.Repeat("a", 22) }

var (
	reportID    = sampleID("crp")
	dashboardID = sampleID("dsh")
	budgetID    = sampleID("bud")
	alertID     = sampleID("alrt")
	channelID   = sampleID("app")
)

// newAPI is a Public API holding one organization token of every capability but those dropped.
func newAPI(t *testing.T, drop ...costnative.APITokenCapability) *apitest.API {
	t.Helper()
	var held []string
	for _, capability := range everyCapability() {
		if !slices.Contains(drop, capability) {
			held = append(held, string(capability))
		}
	}
	api := apitest.New(t, contractPath, apitest.Token{Secret: tokenSecret, Capabilities: held})
	api.Answer("TranslateCostFilter", func(answer map[string]any) { answer["filter"] = exampleDocument })
	return api
}

func clientOf(t *testing.T, api *apitest.API, secret string) *costnative.Client {
	t.Helper()
	client, err := costnative.New(secret, costnative.WithBaseURL(api.URL()), costnative.WithMaxRateLimitWait(0),
		costnative.WithUserAgent(AgentName+"/test"))
	if err != nil {
		t.Fatal(err)
	}
	return client
}

// session is a client of the server api's organization token starts.
func session(t *testing.T, api *apitest.API) *mcp.ClientSession {
	t.Helper()
	srv, _, err := New(context.Background(), clientOf(t, api, tokenSecret), Options{Version: "test"})
	if err != nil {
		t.Fatal(err)
	}
	return connected(t, srv)
}

func calls(t *testing.T, cs *mcp.ClientSession, name string, args map[string]any) *mcp.CallToolResult {
	t.Helper()
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return res
}

func textOf(res *mcp.CallToolResult) string {
	var b strings.Builder
	for _, c := range res.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			b.WriteString(tc.Text)
		}
	}
	return b.String()
}

// answered decodes what a call answered, failing the test when it was refused.
func answered[T any](t *testing.T, res *mcp.CallToolResult) T {
	t.Helper()
	if res.IsError {
		t.Fatalf("the call was refused: %s", textOf(res))
	}
	var answer T
	if err := json.Unmarshal([]byte(textOf(res)), &answer); err != nil {
		t.Fatalf("the answer %.300s: %v", textOf(res), err)
	}
	return answer
}

// refused is a failed call's text.
func refused(t *testing.T, res *mcp.CallToolResult) string {
	t.Helper()
	if !res.IsError {
		t.Fatalf("the call answered, want a refusal: %.300s", textOf(res))
	}
	return textOf(res)
}

// failure decodes a refusal the API answered.
func failure(t *testing.T, res *mcp.CallToolResult) apiError {
	t.Helper()
	var ae apiError
	if err := json.Unmarshal([]byte(refused(t, res)), &ae); err != nil {
		t.Fatalf("the error is not the API's shape: %s", textOf(res))
	}
	return ae
}

// toolsOf are the names of the tools cs is served.
func toolsOf(t *testing.T, cs *mcp.ClientSession) []string {
	t.Helper()
	res, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	names := make([]string, len(res.Tools))
	for i, tool := range res.Tools {
		names[i] = tool.Name
	}
	return names
}

// meOf is an organization token's GET /v1/me with capabilities.
func meOf(agentWrites bool, capabilities ...costnative.APITokenCapability) *costnative.Me {
	return &costnative.Me{TokenName: "assistant", TokenType: costnative.APITokenTypeOrganization, Capabilities: capabilities,
		IsAgentWriteAllowed: agentWrites, ConsoleURL: "https://console.example.test"}
}

// everythingServed is a server of a token that may call every tool, without an API behind it.
func everythingServed(t *testing.T) *mcp.Server {
	t.Helper()
	srv, err := Build(nil, meOf(true, everyCapability()...), Options{Version: "test"})
	if err != nil {
		t.Fatal(err)
	}
	return srv
}
