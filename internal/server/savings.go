package server

import (
	"context"
	"strings"

	"github.com/costnative/costnative-cli/internal/costnative"
)

// savingsTools are the tools over savings findings and cost estimates.
func (h *handlers) savingsTools() []toolDef {
	return []toolDef{
		{
			name: "list_savings_findings", title: "List savings findings", command: "savings-finding list", summary: "List a workspace's savings findings",
			capability: costnative.APITokenCapabilityViewSavingsFindings, page: longPage,
			description: "List a workspace's savings queue: each savings finding's title, evidence, estimated monthly saving in its currency, confidence, risk, effort, status, source, account, region, owner and the segment the allocation rules give it to, newest or largest saving first.",
			columns:     []string{"title", "id", "estimatedMonthlySaving", "currency", "status", "type", "source", "confidence", "risk", "effort", "ownerName", "ownerSegmentName", "verifiedMonthlySaving", "lastMeasurement", "evidence", "resourceId", "region", "accountId", "implementedDate", "estimateBasis", "filterQuery"},
			readsOne:    "savings_finding_id",
			call:        list(h, h.listSavingsFindings),
		},
		{
			name: "get_savings_finding_remediation", title: "Get savings finding remediation", command: "savings-finding get-remediation", summary: "Show the steps that apply one savings finding",
			capability:  costnative.APITokenCapabilityViewSavingsFindings,
			description: "Get the steps that apply one savings finding, as list_savings_findings names it: the provider's commands, the Terraform or manifest change, what to check first and how to undo it, and for a Kubernetes container the new CPU and memory requests as data. Costnative runs none of them. A declined or withdrawn savings finding is refused.",
			example:     args{"savings_finding_id": firstOf("list_savings_findings")}, unsmoked: "a declined or withdrawn savings finding is refused",
			call: tool(h.getSavingsFindingRemediation),
		},
		{
			name: "set_savings_finding_status", title: "Set savings finding status", command: "savings-finding set-status", summary: "Accept, implement or decline a savings finding", effect: updates, changes: "a savings finding's status and owner",
			capability:  costnative.APITokenCapabilityRespondToSavingsFinding,
			description: "Answer a savings finding, as list_savings_findings names it: accepted records that the workspace will act on an open savings finding, implemented that the change an accepted savings finding recommends was made, declined turns an open or accepted savings finding down with the reason given. It returns the savings finding as stored. A savings finding already closed is refused.",
			call:        tool(h.setSavingsFindingStatus),
		},
		{
			name: "update_savings_finding", title: "Update savings finding", command: "savings-finding update", summary: "Set who acts on a savings finding", effect: updates, changes: "a savings finding's status and owner",
			capability:  costnative.APITokenCapabilityManageSavingsFindings,
			description: "Set who acts on a savings finding, as list_savings_findings names it, replacing the owner it has but not the segment its cost belongs to, or take that owner away with clear, and return the savings finding as stored. A savings finding already closed is refused.",
			call:        tool(h.updateSavingsFinding),
		},
		{
			name: "list_cost_estimates", title: "List cost estimates", command: "cost-estimate list", summary: "List cost estimates of planned changes",
			capability: costnative.APITokenCapabilityViewCosts, page: longPage,
			description: "List a workspace's cost estimates of planned infrastructure changes, or one by its ID with its resources: the planned monthly cost and, once reconciled, the measured one.",
			columns:     []string{"repository", "id", "pullRequest", "status", "currency", "planned", "actual", "outcome", "createdAt", "appliedDate", "url"},
			readsOne:    "cost_estimate_id",
			call:        list(h, h.listCostEstimates),
		},
	}
}

type ListSavingsFindingsInput struct {
	WorkspaceArg
	SavingsFindingID string                            `json:"savings_finding_id,omitempty" jsonschema:"only this savings finding, whole; the other arguments do not apply"`
	Stages           []costnative.SavingsFindingStage  `json:"stages,omitempty" jsonschema:"only these stages; every status when omitted"`
	Sources          []costnative.SavingsFindingSource `json:"sources,omitempty" jsonschema:"only savings findings from any of these sources"`
	Types            []costnative.SavingsFindingType   `json:"types,omitempty" jsonschema:"only savings findings of any of these types"`
	ConnectionIDs    []string                          `json:"connection_ids,omitempty" jsonschema:"only savings findings from any of these connections (prv_...), from list_connections, not the cloud provider's account numbers"`
	CostEstimateID   string                            `json:"cost_estimate_id,omitempty" jsonschema:"only savings findings on the resources of this cost estimate (est_...), from list_cost_estimates, whose resourceId equals, ignoring case, an id the estimate's resources were posted or applied with; another workspace's or an unknown estimate matches none"`
	MinMonthlySaving string                            `json:"min_monthly_saving,omitempty" jsonschema:"only savings findings estimated to save at least this much a month, a decimal in each savings finding's own currency"`
	AccountIDs       []string                          `json:"account_ids,omitempty" jsonschema:"only savings findings about any of these provider accounts, subscriptions, projects or clusters, not connections; at most 50"`
	Regions          []string                          `json:"regions,omitempty" jsonschema:"only savings findings in any of these regions; at most 50"`
	Dates
	FoundWithinDays int                               `json:"found_within_days,omitempty" jsonschema:"only savings findings created in the last this many UTC days; not with start_date or end_date"`
	OwnerSegmentID  string                            `json:"owner_segment_id,omitempty" jsonschema:"only savings findings this segment owns, a seg_ id from list_segments; one owner filter at most"`
	OwnerName       string                            `json:"owner_name,omitempty" jsonschema:"only savings findings assigned to this person or team"`
	WithoutOwner    bool                              `json:"without_owner,omitempty" jsonschema:"only savings findings with neither an assigned owner nor a segment"`
	Efforts         []costnative.SavingsFindingRating `json:"efforts,omitempty" jsonschema:"only savings findings of any of these efforts"`
	Sort            costnative.SavingsFindingSort     `json:"sort,omitempty" jsonschema:"newest when omitted"`
	PageArg
	LimitArg
}

func (h *handlers) listSavingsFindings(ctx context.Context, in ListSavingsFindingsInput) (Page[costnative.SavingsFinding], error) {
	if in.SavingsFindingID != "" {
		return one(h.client.GetSavingsFinding(ctx, in.SavingsFindingID))
	}
	ws, err := h.workspace(in.WorkspaceID)
	if err != nil {
		return Page[costnative.SavingsFinding]{}, err
	}
	return listed(h.client.ListSavingsFindings(ctx, costnative.ListSavingsFindingsParams{
		WorkspaceID: ws, Stages: in.Stages, Sources: in.Sources, Types: in.Types, ConnectionIDs: in.ConnectionIDs, CostEstimateID: in.CostEstimateID,
		MinMonthlySaving: costnative.Decimal(in.MinMonthlySaving), AccountIDs: in.AccountIDs, Regions: in.Regions,
		StartDate: string(in.StartDate), EndDate: string(in.EndDate), FoundWithinDays: optionalInt(in.FoundWithinDays),
		OwnerSegmentID: in.OwnerSegmentID, OwnerName: in.OwnerName, WithoutOwner: flagged(in.WithoutOwner), Efforts: in.Efforts, Sort: in.Sort,
		Page: pageOrFirst(in.Page), Limit: pageLimit(in.Limit, h.itemsPerPage(longItems), pageSize),
	}))
}

// SavingsFindingArg is the savings finding a tool is about.
type SavingsFindingArg struct {
	SavingsFindingID string `json:"savings_finding_id" jsonschema:"the savings finding, as list_savings_findings names it"`
}

func (h *handlers) getSavingsFindingRemediation(ctx context.Context, in SavingsFindingArg) (*costnative.SavingsFindingRemediation, error) {
	return h.client.GetSavingsFindingRemediation(ctx, in.SavingsFindingID)
}

type ListCostEstimatesInput struct {
	WorkspaceArg
	CostEstimateID string                          `json:"cost_estimate_id,omitempty" jsonschema:"only this estimate, read by its ID with its resources; the other arguments do not apply"`
	Statuses       []costnative.CostEstimateStatus `json:"statuses,omitempty" jsonschema:"only estimates in one of these; every status when omitted"`
	Repository     string                          `json:"repository,omitempty" jsonschema:"only this repository's"`
	PageArg
	LimitArg
}

func (h *handlers) listCostEstimates(ctx context.Context, in ListCostEstimatesInput) (Page[costnative.CostEstimate], error) {
	if in.CostEstimateID != "" {
		return one(h.client.GetCostEstimate(ctx, in.CostEstimateID))
	}
	ws, err := h.workspace(in.WorkspaceID)
	if err != nil {
		return Page[costnative.CostEstimate]{}, err
	}
	return listed(h.client.ListCostEstimates(ctx, costnative.ListCostEstimatesParams{
		WorkspaceID: ws, Statuses: in.Statuses, Repository: in.Repository, Page: pageOrFirst(in.Page), Limit: pageLimit(in.Limit, h.itemsPerPage(longItems), pageSize),
	}))
}

var (
	errDeclineReason   = refusal("declining a savings finding needs a reason, and only declining takes one")
	errImplementedDate = refusal("implemented_date goes with the status implemented alone")
)

type SetSavingsFindingStatusInput struct {
	SavingsFindingArg
	Status          SavingsAnswer `json:"status" jsonschema:"accepted (the workspace will act on an open savings finding), implemented (an accepted savings finding's change was made) or declined (turned down, with a reason)"`
	ImplementedDate Day           `json:"implemented_date,omitempty" jsonschema:"the day the change was made, up to 90 days back; today when omitted; given only when status is implemented"`
	Reason          string        `json:"reason,omitempty" jsonschema:"why the savings finding is declined, at most 1,000 characters; given when status is declined and only then"`
}

func (h *handlers) setSavingsFindingStatus(ctx context.Context, in SetSavingsFindingStatusInput) (*costnative.SavingsFinding, error) {
	if (in.Status == savingsDeclined) != (strings.TrimSpace(in.Reason) != "") {
		return nil, errDeclineReason
	}
	if in.ImplementedDate != "" && in.Status != savingsImplemented {
		return nil, errImplementedDate
	}
	switch in.Status {
	case savingsAccepted:
		return h.client.AcceptSavingsFinding(ctx, in.SavingsFindingID)
	case savingsImplemented:
		return h.client.ImplementSavingsFinding(ctx, in.SavingsFindingID, costnative.ImplementSavingsFindingRequest{ImplementedDate: optionalText(in.ImplementedDate)})
	default:
		return h.client.DeclineSavingsFinding(ctx, in.SavingsFindingID, costnative.DeclineSavingsFindingRequest{Reason: in.Reason})
	}
}

type UpdateSavingsFindingInput struct {
	SavingsFindingArg
	OwnerName string                `json:"owner_name,omitempty" jsonschema:"who acts on the savings finding, free text such as a team or a person, at most 200 characters"`
	Clear     []SavingsFindingClear `json:"clear,omitempty" jsonschema:"takes the assigned owner away instead"`
}

func (h *handlers) updateSavingsFinding(ctx context.Context, in UpdateSavingsFindingInput) (*costnative.SavingsFinding, error) {
	owner, err := setClearOrKeep(in.OwnerName, in.Clear, clearSavingsOwner)
	if err != nil {
		return nil, err
	}
	if owner.IsZero() {
		return nil, errNothingToChange
	}
	return h.client.UpdateSavingsFinding(ctx, in.SavingsFindingID, costnative.UpdateSavingsFindingRequest{OwnerName: owner})
}
