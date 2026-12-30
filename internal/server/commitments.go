package server

import (
	"cmp"
	"context"

	"github.com/costnative/costnative-cli/internal/costnative"
)

// commitmentsTools are the tools over reservations, savings plans and committed use discounts.
func (h *handlers) commitmentsTools() []toolDef {
	return []toolDef{
		{
			name: "list_commitments", title: "List commitments", command: "commitment list", summary: "List reservations, savings plans and other commitments",
			capability: costnative.APITokenCapabilityViewCosts, page: longPage,
			description: "List the reservations, savings plans, committed use discounts and Azure consumption commitments held through a workspace's connections, earliest end first, with their term, payment option, hourly commitment, utilization, unused cost, what remains of a consumption commitment and days until expiry. meta.unreadConnections names the connections whose provider refused the read: the list holds none of theirs, so say so rather than that they have none.",
			columns:     []string{"serviceName", "id", "type", "status", "endsAt", "daysUntilExpiry", "utilizationPercent", "unusedCost", "currency", "provider", "region", "accountId", "connectionName", "termYears", "paymentOption"},
			call:        list(h, h.listCommitments),
		},
		{
			name: "get_commitment_coverage", title: "Get commitment coverage", command: "commitment get-coverage", summary: "Show how much eligible usage commitments covered",
			capability:  costnative.APITokenCapabilityViewCosts,
			description: "Read how much of a workspace's eligible usage its commitments covered over a date range, with the effective savings rate, utilization and unused commitment, per period and provider and in total, at effective cost in the target currency. group_by splits each provider's figures by the one thing it names (the 100 largest; omittedGroupCount counts the rest). The figures leave out the spend listed as unconverted and, when the plan's history starts inside the range, the days before historyStartDate.",
			example:     args{"start_date": exampleStart, "end_date": exampleEnd},
			call:        tool(h.getCommitmentCoverage),
		},
	}
}

type ListCommitmentsInput struct {
	WorkspaceArg
	Providers      []costnative.ProviderKey             `json:"providers,omitempty" jsonschema:"only commitments held through one of these providers, such as aws, azure or gcp"`
	Statuses       []costnative.CommitmentExpiryStatus  `json:"statuses,omitempty" jsonschema:"only commitments in one of these states; unknown has no end stated"`
	Types          []costnative.CommitmentType          `json:"types,omitempty" jsonschema:"only these types"`
	ServiceNames   []string                             `json:"service_names,omitempty" jsonschema:"only commitments for any of these services, as the provider names them; at most 50"`
	AccountIDs     []string                             `json:"account_ids,omitempty" jsonschema:"only commitments held in any of these provider accounts; at most 50"`
	Regions        []string                             `json:"regions,omitempty" jsonschema:"only commitments in any of these regions; at most 50"`
	TermYears      TermYears                            `json:"term_years,omitempty" jsonschema:"only commitments of this term in years"`
	PaymentOptions []costnative.CommitmentPaymentOption `json:"payment_options,omitempty" jsonschema:"only commitments paid one of these ways"`
	PageArg
	LimitArg
}

// CommitmentPage is one page of commitments. Its meta names the workspace's connections whose
// commitments the provider refused to show, on every page the same.
type CommitmentPage struct {
	Page[costnative.Commitment]
	Meta costnative.CommitmentPageMeta `json:"meta"`
}

func (h *handlers) listCommitments(ctx context.Context, in ListCommitmentsInput) (CommitmentPage, error) {
	ws, err := h.workspace(in.WorkspaceID)
	if err != nil {
		return CommitmentPage{}, err
	}
	commitments, err := h.client.ListCommitments(ctx, costnative.ListCommitmentsParams{
		WorkspaceID: ws, Providers: in.Providers, Statuses: in.Statuses, Types: in.Types, ServiceNames: in.ServiceNames, AccountIDs: in.AccountIDs,
		Regions: in.Regions, TermYears: optionalInt(in.TermYears), PaymentOptions: in.PaymentOptions,
		Page: pageOrFirst(in.Page), Limit: pageLimit(in.Limit, h.itemsPerPage(longItems), pageSize),
	})
	if err != nil {
		return CommitmentPage{}, err
	}
	page, err := listed(&commitments.Page, nil)
	return CommitmentPage{Page: page, Meta: commitments.Meta}, err
}

// defaultCoverageBin is the bin get_commitment_coverage asks for when the caller names none. The
// API's default is a day, and a daily series over a long range outgrows an assistant's context.
const defaultCoverageBin = costnative.GranularityMonth

type CommitmentCoverageInput struct {
	RequiredDates
	WorkspaceArg
	Granularity   CoverageBin                   `json:"granularity,omitempty" jsonschema:"the period of each bin; month when omitted"`
	GroupBy       costnative.CommitmentGrouping `json:"group_by,omitempty" jsonschema:"the one thing to split by; provider when omitted"`
	OnDemandScope costnative.OnDemandScope      `json:"on_demand_scope,omitempty" jsonschema:"eligible, when omitted, is the services a commitment covered, all is all usage but Spot and marketplace"`
	FilterArg
}

func (h *handlers) getCommitmentCoverage(ctx context.Context, in CommitmentCoverageInput) (*costnative.CommitmentCoverage, error) {
	ws, err := h.workspace(in.WorkspaceID)
	if err != nil {
		return nil, err
	}
	return h.client.GetCommitmentCoverage(ctx, costnative.GetCommitmentCoverageParams{
		WorkspaceID: ws, StartDate: string(in.StartDate), EndDate: string(in.EndDate),
		Granularity: cmp.Or(costnative.Granularity(in.Granularity), defaultCoverageBin), Filter: in.Filter, GroupBy: in.GroupBy, OnDemandScope: in.OnDemandScope,
	})
}
