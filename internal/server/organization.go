package server

import (
	"context"

	"github.com/costnative/costnative-cli/internal/costnative"
)

// organizationTools are the tools over the organization's connections, teams, adjustments and plan.
func (h *handlers) organizationTools() []toolDef {
	return []toolDef{
		{
			name: "list_connections", title: "List connections", command: "connection list", summary: "List the cloud and source connections",
			capability: costnative.APITokenCapabilityViewConnections, page: shortPage,
			description: "List the organization's cloud and source connections with their status and last sync.",
			columns:     []string{"name", "id", "provider", "status", "lastSyncStatus", "lastSyncAt", "accountId", "lastSyncFailureReason", "lastSyncErrorMessage", "notCollectingReason", "isSample"},
			readsOne:    "connection_id",
			call:        list(h, h.listConnections),
		},
		{
			name: "list_collection_status", title: "List collection status", command: "connection list-collection-status", summary: "Show how fresh each connection's cost is",
			capability: costnative.APITokenCapabilityViewConnections, scope: ofOrganization, page: longPage,
			description: "List each connection's cost freshness: how its cost arrives, the last day it covers and when the next delivery is due, or one connection by its ID with its months, missing days and amounts. An organization token's read.",
			columns:     []string{"connectionName", "connectionId", "provider", "status", "dataThroughDate", "cadence", "isLate", "daysOverdue", "nextDelivery", "lastSyncStatus", "lastSyncFailureReason", "lastImportedAt", "isAwaitingFirstImport", "notCollectingReason", "period"},
			readsOne:    "connection_id",
			call:        list(h, h.listCollectionStatus),
		},
		{
			name: "list_cost_adjustments", title: "List cost adjustments", command: "cost-adjustment list", summary: "List the organization's own discounts and markups",
			capability: costnative.APITokenCapabilityViewConnections, scope: ofOrganization, page: shortPage,
			description: "List the organization's own discounts and markups on effective cost, in the order they are tried in: a cost line takes the first that matches it and no second. Each has its percentage (-10 is ten percent less), its days, and the provider or connection, services and sub-accounts it covers. A cost read whose meta says hasCostAdjustments is changed by one of these; billed, list and contracted cost never are. An organization token's read.",
			columns:     []string{"name", "id", "percent", "provider", "startDate", "endDate", "connectionId", "serviceNames", "accountIds", "priority"},
			call:        list(h, h.listCostAdjustments),
		},
		{
			name: "list_teams", title: "List teams", command: "team list", summary: "List the organization's teams",
			capability: costnative.APITokenCapabilityViewUsers, scope: ofOrganization, page: shortPage,
			description: "List the organization's teams: each one's ID, name, member count and whether it is the Everyone team, never who its members are. These are the IDs set_team_default_dashboard takes. An organization token's read.",
			columns:     []string{"name", "id", "memberCount", "isSystemTeam"},
			call:        list(h, h.listTeams),
		},
		{
			name: "get_plan_usage", title: "Get plan usage", command: "plan usage", summary: "Show the plan, its limits and what is used",
			capability: costnative.APITokenCapabilityViewOrganization, scope: ofOrganization,
			description: "Read the organization's plan and its limits, and how much of each is used this period. An organization token's read.",
			call:        tool(h.getPlanUsage),
		},
	}
}

// TeamSummary is what an assistant reads of a team: never its members, whom GetTeam would name.
type TeamSummary struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	MemberCount  int    `json:"memberCount"`
	IsSystemTeam bool   `json:"isSystemTeam"`
}

type TeamsInput struct {
	PageArg
	LimitArg
}

func (h *handlers) listTeams(ctx context.Context, in TeamsInput) (Page[TeamSummary], error) {
	teams, err := listed(h.client.ListTeams(ctx, costnative.ListTeamsParams{Page: pageOrFirst(in.Page), Limit: pageLimit(in.Limit, h.itemsPerPage(shortItems), pageSize)}))
	return paged(teams, err, func(team costnative.Team) TeamSummary {
		return TeamSummary{ID: team.ID, Name: team.Name, MemberCount: team.MemberCount, IsSystemTeam: team.IsSystemTeam}
	})
}

func (h *handlers) listCostAdjustments(ctx context.Context, in ListInput) (Page[costnative.CostAdjustment], error) {
	return listed(h.client.ListCostAdjustments(ctx, costnative.ListCostAdjustmentsParams{Page: pageOrFirst(in.Page), Limit: pageLimit(in.Limit, h.itemsPerPage(shortItems), pageSize)}))
}

type ListConnectionsInput struct {
	ConnectionID string `json:"connection_id,omitempty" jsonschema:"only this connection (prv_...), whole; the other arguments do not apply"`
	ListInput
}

func (h *handlers) listConnections(ctx context.Context, in ListConnectionsInput) (Page[costnative.Connection], error) {
	if in.ConnectionID != "" {
		return one(h.client.GetConnection(ctx, in.ConnectionID))
	}
	return listed(h.client.ListConnections(ctx, costnative.ListConnectionsParams{Page: pageOrFirst(in.Page), Limit: pageLimit(in.Limit, h.itemsPerPage(shortItems), pageSize)}))
}

type CollectionStatusInput struct {
	ConnectionID string `json:"connection_id,omitempty" jsonschema:"only this connection (prv_...), from list_connections, not the cloud provider's account number"`
	PageArg
	LimitArg
}

// ConnectionCollection is a connection's collection state and, read by its ID, its detail.
type ConnectionCollection struct {
	costnative.CollectionStatusSummary
	AmountsWithheldReason *costnative.AmountsWithheldReason `json:"amountsWithheldReason,omitempty"`
	Months                []costnative.CollectionMonth      `json:"months,omitempty"`
	MissingRanges         []costnative.MissingRange         `json:"missingRanges,omitempty"`
}

func (h *handlers) listCollectionStatus(ctx context.Context, in CollectionStatusInput) (Page[ConnectionCollection], error) {
	if in.ConnectionID != "" {
		status, err := h.client.GetConnectionCollectionStatus(ctx, in.ConnectionID)
		if err != nil {
			return Page[ConnectionCollection]{}, err
		}
		return Page[ConnectionCollection]{Data: []ConnectionCollection{{
			CollectionStatusSummary: status.Summary, AmountsWithheldReason: status.AmountsWithheldReason, Months: status.Months, MissingRanges: status.MissingRanges,
		}}}, nil
	}
	statuses, err := listed(h.client.ListCollectionStatus(ctx, costnative.ListCollectionStatusParams{Page: pageOrFirst(in.Page), Limit: pageLimit(in.Limit, h.itemsPerPage(longItems), pageSize)}))
	return paged(statuses, err, func(s costnative.CollectionStatusSummary) ConnectionCollection {
		return ConnectionCollection{CollectionStatusSummary: s}
	})
}

// PlanUsage is the organization's plan and how much of each of its limits is used.
type PlanUsage struct {
	Plan  costnative.OrganizationPlan `json:"plan"`
	Usage costnative.Usage            `json:"usage"`
}

type PlanUsageInput struct{}

func (h *handlers) getPlanUsage(ctx context.Context, _ PlanUsageInput) (PlanUsage, error) {
	plan, err := h.client.GetPlan(ctx)
	if err != nil {
		return PlanUsage{}, err
	}
	usage, err := h.client.GetUsage(ctx)
	if err != nil {
		return PlanUsage{}, err
	}
	return PlanUsage{Plan: *plan, Usage: *usage}, nil
}
