package server

import (
	"context"

	"github.com/costnative/costnative-cli/internal/costnative"
)

// workspacesTools are the tools over the token's workspaces and what they hold.
func (h *handlers) workspacesTools() []toolDef {
	return []toolDef{
		{
			name: "get_workspace_context", title: "Get workspace context", command: "workspace context", summary: "Show what a workspace holds and what to read next",
			capability: costnative.APITokenCapabilityViewWorkspace,
			description: "Call it first: a workspace at a glance. Currency and time zone, whether the token may write, " +
				"the measures, cost bases and group_by slots the cost reads take, connections with their last sync, saved reports, dashboards, " +
				"segments, budgets, cost alerts, business metrics and tag policy, up to 20 of each, terms (what the customer's words mean) and " +
				"callNext, what to call next and why. skipped names sections the token may not read and the capability. sampleData says when every " +
				"connection is sample data. workspace.reportDefaults.costBasis is the cost every read counts unless its cost_basis names another.",
			call: tool(h.getWorkspaceContext),
		},
		{
			name: "search_saved_objects", title: "Search saved objects", command: "search", summary: "Find saved objects by the words in their names",
			capability: costnative.APITokenCapabilityViewCostReports,
			description: "Find a workspace's saved objects by the words in their names: cost reports, saved filters, folders, dashboards, " +
				"budgets, segments, virtual tags, cost alerts, notes, business metrics, savings views and report schedules, " +
				"up to 20 of each type, each named with its type and ID. hasMorePages says a type held more than the search read, " +
				"so search again with more specific words, 200 characters at most. A type the token may not read is named in skipped with the capability it needs.",
			example: args{"search": "cost"},
			call:    tool(h.searchSavedObjects),
		},
		{
			name: "list_workspaces", title: "List workspaces", command: "workspace list", summary: "List the workspaces the API token reads",
			capability: costnative.APITokenCapabilityViewWorkspace, page: longPage,
			description: "List the workspaces this API token can read, with their currency and time zone. A workspace token sees only its own.",
			columns:     []string{"name", "id", "currency", "timeZone", "connectionCount", "defaultDashboardId"},
			call:        list(h, h.listWorkspaces),
		},
	}
}

type ListWorkspacesInput struct {
	PageArg
	LimitArg
}

func (h *handlers) listWorkspaces(ctx context.Context, in ListWorkspacesInput) (Page[costnative.Workspace], error) {
	return listed(h.client.ListWorkspaces(ctx, costnative.ListWorkspacesParams{Page: pageOrFirst(in.Page), Limit: pageLimit(in.Limit, h.itemsPerPage(longItems), pageSize)}))
}
