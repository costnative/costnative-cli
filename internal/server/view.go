package server

import (
	"context"
	_ "embed"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// A tool can link a view: a page a client that supports MCP Apps shows beside the tool's result, in a
// sandbox, and hands that result to. Any other client ignores the link and shows the text alone.

// chartViewURI names the view that draws a cost answer.
const chartViewURI = "ui://costnative/cost-chart.html"

// viewMIMEType tells a client that the page is a view, not a document to read.
const viewMIMEType = "text/html;profile=mcp-app"

//go:embed view/chart.html
var chartView string

// addChartView serves the view the cost tools link.
func addChartView(s *mcp.Server) {
	s.AddResource(
		&mcp.Resource{URI: chartViewURI, Name: "cost-chart", Title: "Cost chart", MIMEType: viewMIMEType,
			Description: "Draws the result of a cost tool as a chart with its figures in a table."},
		func(context.Context, *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
			return &mcp.ReadResourceResult{Contents: []*mcp.ResourceContents{{URI: chartViewURI, MIMEType: viewMIMEType, Text: chartView}}}, nil
		})
}
