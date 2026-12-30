package server

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/costnative/costnative-cli/internal/costnative"
)

// linkedView is the address of the view a client draws tool's result with, or "".
func linkedView(tool *mcp.Tool) string {
	ui, _ := tool.Meta["ui"].(map[string]any)
	uri, _ := ui["resourceUri"].(string)
	return uri
}

func TestCostToolsLinkTheChartView(t *testing.T) {
	var linked []string
	for _, tool := range servedTools(t, everyCapability(), true) {
		switch uri := linkedView(tool); uri {
		case "":
			if len(tool.Meta) > 0 {
				t.Errorf("%s carries _meta %v and links no view", tool.Name, tool.Meta)
			}
		case "ui://costnative/cost-chart.html":
			linked = append(linked, tool.Name)
		default:
			t.Errorf("%s links %q", tool.Name, uri)
		}
	}
	slices.Sort(linked)
	if want := []string{"get_cost_report_data", "preview_cost_report", "query_costs"}; !slices.Equal(linked, want) {
		t.Errorf("%q link the chart view, want %q", linked, want)
	}
}

func TestTheChartViewIsServedWithTheToolsThatLinkIt(t *testing.T) {
	page, err := os.ReadFile(filepath.Join("view", "chart.html"))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	for name, c := range map[string]struct {
		capability costnative.APITokenCapability
		served     bool
	}{
		"a token that reads costs":   {costnative.APITokenCapabilityViewCosts, true},
		"a token that reads budgets": {costnative.APITokenCapabilityViewBudgets, false},
	} {
		t.Run(name, func(t *testing.T) {
			srv, err := Build(nil, &costnative.Me{TokenType: costnative.APITokenTypeOrganization,
				Capabilities: []costnative.APITokenCapability{c.capability}}, Options{Version: "test"})
			if err != nil {
				t.Fatal(err)
			}
			cs := connected(t, srv)
			if !c.served {
				if cs.InitializeResult().Capabilities.Resources != nil {
					t.Error("the server advertises resources, and none of its tools links one")
				}
				return
			}
			listed, err := cs.ListResources(ctx, nil)
			if err != nil {
				t.Fatal(err)
			}
			if len(listed.Resources) != 1 || listed.Resources[0].URI != chartViewURI || listed.Resources[0].MIMEType != "text/html;profile=mcp-app" {
				t.Fatalf("resources/list answers %+v, want the chart view alone", listed.Resources)
			}
			read, err := cs.ReadResource(ctx, &mcp.ReadResourceParams{URI: chartViewURI})
			if err != nil {
				t.Fatal(err)
			}
			if len(read.Contents) != 1 {
				t.Fatalf("resources/read answers %d contents, want one", len(read.Contents))
			}
			got := read.Contents[0]
			if got.URI != chartViewURI || got.MIMEType != "text/html;profile=mcp-app" || got.Text != string(page) {
				t.Errorf("resources/read answers %q as %q with %d bytes, want view/chart.html", got.URI, got.MIMEType, len(got.Text))
			}
		})
	}
}
