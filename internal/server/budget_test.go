package server

import (
	"cmp"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/costnative/costnative-cli/internal/costnative"
)

// What an assistant puts into its model for each tool is its name, description and input schema,
// the three fields of a Messages API tool definition; the output schema travels in tools/list but
// not to the model. These ceilings hold the sum of those bytes over the tools a token is served, so
// a tool, a wording or an argument that makes every conversation dearer is seen in the change that
// adds it. Each list's ceiling is its measured size plus headroomBytes. A change that runs out of
// headroom first cuts wording the tools repeat, then sets the measured sizes to the new ones, with
// the old and new figure in its message.
const (
	toolBudgetBytes = 5_600           // any one tool
	headroomBytes   = toolBudgetBytes // room for one more tool of the largest size

	readOnlyBudgetBytes = 80_552 + headroomBytes  // a Read only token, writes off
	fullBudgetBytes     = 161_320 + headroomBytes // every capability, writes on
)

// modelBytes is the compact JSON of what a model reads of tool: its name, description and input
// schema.
func modelBytes(t *testing.T, tool *mcp.Tool) int {
	t.Helper()
	b, err := json.Marshal(struct {
		Name        string `json:"name"`
		Description string `json:"description"`
		InputSchema any    `json:"inputSchema"`
	}{tool.Name, tool.Description, tool.InputSchema})
	if err != nil {
		t.Fatal(err)
	}
	return len(b)
}

func TestToolsListFitsItsBudget(t *testing.T) {
	for _, c := range []struct {
		name         string
		capabilities []costnative.APITokenCapability
		agentWrites  bool
		budget       int
	}{
		{"read only", readOnlyPreset(), false, readOnlyBudgetBytes},
		{"full", everyCapability(), true, fullBudgetBytes},
	} {
		t.Run(c.name, func(t *testing.T) {
			tools := servedTools(t, c.capabilities, c.agentWrites)
			type size struct {
				name  string
				bytes int
			}
			sizes := make([]size, 0, len(tools))
			total := 0
			for _, tool := range tools {
				n := modelBytes(t, tool)
				sizes = append(sizes, size{tool.Name, n})
				total += n
				if n > toolBudgetBytes {
					t.Errorf("%s is %d bytes, past the %d one tool may take", tool.Name, n, toolBudgetBytes)
				}
			}
			slices.SortFunc(sizes, func(a, b size) int { return cmp.Compare(b.bytes, a.bytes) })
			largest := make([]string, 0, 5)
			for _, s := range sizes[:min(5, len(sizes))] {
				largest = append(largest, fmt.Sprintf("%s %d", s.name, s.bytes))
			}
			whole, err := json.Marshal(map[string]any{"tools": tools})
			if err != nil {
				t.Fatal(err)
			}
			t.Logf("%d tools: %d bytes, about %d tokens, as a model reads them; the whole tools/list %d bytes; largest: %s",
				len(tools), total, total/4, len(whole), strings.Join(largest, ", "))
			if total > c.budget {
				t.Errorf("%d tools take %d bytes (about %d tokens), past the budget of %d; largest: %s",
					len(tools), total, total/4, c.budget, strings.Join(largest, ", "))
			}
		})
	}
}
