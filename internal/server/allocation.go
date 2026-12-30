package server

import (
	"context"
	"reflect"

	"github.com/costnative/costnative-cli/internal/costnative"
)

// allocationTools are the tools over segments, allocation rules and lookup tables.
func (h *handlers) allocationTools() []toolDef {
	return []toolDef{
		{
			name: "list_segments", title: "List segments", command: "segment list", summary: "List a workspace's allocation segments",
			capability: costnative.APITokenCapabilityViewCostAllocation, page: shortPage,
			description: "List a workspace's allocation segments: the team, product and cost center each allocates cost to, and whether it is shared.",
			columns:     []string{"name", "id", "isShared", "teamName", "product", "costCenter", "teamId"},
			readsOne:    "segment_id",
			call:        list(h, h.listSegments),
		},
		{
			name: "create_segment", title: "Create segment", command: "segment create", summary: "Create an allocation segment", effect: creates, changes: "segments",
			capability:  costnative.APITokenCapabilityManageCostAllocation,
			description: "Create an allocation segment in a workspace. A direct one needs all three of an owner (team_id, or a name where no team is set up), a product and a cost_center; with is_shared, a shared pool takes an optional name and a split across direct segments instead. Allocation rules then send cost to it.",
			call:        tool(h.createSegment),
		},
		{
			name: "update_segment", title: "Update segment", command: "segment update", summary: "Change an allocation segment", effect: updates, changes: "segments",
			capability:  costnative.APITokenCapabilityManageCostAllocation,
			description: "Change an allocation segment, as list_segments names it: its owner, product or cost center, or a shared one's name or split. Only the fields given change; a new split restates every past month at once.",
			call:        tool(h.updateSegment),
		},
		{
			name: "list_allocation_rules", title: "List allocation rules", command: "allocation-rule list", summary: "List allocation rules in the order they apply",
			capability: costnative.APITokenCapabilityViewCostAllocation, page: shortPage,
			description: "List a workspace's allocation rules in the order they apply: the costs each one's filter matches and the segment it allocates them to.",
			columns:     []string{"name", "id", "priority", "isEnabled", "segmentName", "filter", "costCenter", "segmentId"},
			readsOne:    "allocation_rule_id",
			call:        list(h, h.listAllocationRules),
		},
		{
			name: "create_allocation_rule", title: "Create allocation rule", command: "allocation-rule create", summary: "Create an allocation rule", effect: creates, changes: "allocation rules",
			capability:  costnative.APITokenCapabilityManageCostAllocation,
			description: "Create an allocation rule that sends the costs its filter matches to a segment. It is created disabled, a draft that moves no cost, unless is_enabled is true; preview_allocation_rule shows what it would move, and update_allocation_rule enables it. Enabling restates history at once.",
			call:        tool(h.createAllocationRule),
		},
		{
			name: "update_allocation_rule", title: "Update allocation rule", command: "allocation-rule update", summary: "Change an allocation rule", effect: updates, changes: "allocation rules",
			capability:  costnative.APITokenCapabilityManageCostAllocation,
			description: "Change an allocation rule, as list_allocation_rules names it, enable or disable it, or move it with priority: the rule of the lowest number claims a cost first. Only the fields given change. A change to an enabled rule restates history at once.",
			call:        tool(h.updateAllocationRule),
		},
		{
			name: "preview_allocation_rule", title: "Preview allocation rule", command: "allocation-rule preview", summary: "Show what an unsaved allocation rule would move",
			capability:  costnative.APITokenCapabilityViewCostAllocation,
			alsoNeeds:   " and viewCosts",
			description: "Show what an unsaved allocation rule would move over a date range before anyone creates it, per billing currency: the cost and rows it would claim, coverage before and after, each segment's allocation before and after, and the earlier rules that already claim part of what it matches. When historyStartDate is set, the plan's history starts inside the range and only the days from it on were read. Saves nothing.",
			example:     args{"filter": "costs.provider = 'aws'", "segment_id": firstOf("list_segments"), "start_date": exampleStart, "end_date": exampleEnd},
			call:        tool(h.previewAllocationRule),
		},
		{
			name: "list_lookup_tables", title: "List lookup tables", command: "lookup-table list", summary: "List a workspace's lookup tables",
			capability: costnative.APITokenCapabilityViewCostAllocation, page: shortPage,
			description: "List a workspace's lookup tables, each a column set keyed on one cost row field with the patterns that fill keys no entry names, in the order they are tried, without entries; or one by its ID with its entries and the days each is in force: hasEntriesLeftOut is true when entryCount holds more than one answer does.",
			columns:     []string{"name", "id", "keyField", "keyTagKey", "entryCount", "filter", "columns"},
			readsOne:    "lookup_table_id",
			call:        list(h, h.listLookupTables),
		},
		{
			name: "get_allocation_coverage", title: "Get allocation coverage", command: "allocation get-coverage", summary: "Show how much cost the allocation rules claim",
			capability:  costnative.APITokenCapabilityViewCostAllocation,
			description: "Read how much of a workspace's cost over a date range the allocation rules claim, per billing currency: direct, shared and unallocated cost, and each segment's share. It counts billed or effective cost, as costBasis names, and effective under a report default of list or contracted.",
			example:     args{"start_date": exampleStart, "end_date": exampleEnd},
			call:        tool(h.getAllocationCoverage),
		},
		{
			name: "trace_cost_line", title: "Trace cost line", command: "allocation trace-cost-line", summary: "Trace one cost line through tags and rules",
			capability:  costnative.APITokenCapabilityViewCostAllocation,
			alsoNeeds:   ", and manageTags (“Manage tags”) for a draft, viewCosts (“View costs”) for an unsaved rule",
			description: "Trace one cost line typed by hand through a workspace's virtual tags and allocation rules: each virtual tag's value and the branch that gave it (a provider tag key, a rule by its index, or the default, and whether the value mappings rewrote it), and the saved rule and segment that claim the line. draft_virtual_tag_id adds what that tag's saved draft would give, and candidate_rule_filter, candidate_rule_segment_id and candidate_rule_priority ask whether an unsaved rule would claim the line first. Reads no cost and saves nothing.",
			example:     args{"service_name": "Amazon Elastic Compute Cloud"},
			call:        tool(h.traceCostLine),
		},
	}
}

type ListSegmentsInput struct {
	WorkspaceArg
	SegmentID string `json:"segment_id,omitempty" jsonschema:"only this segment, whole; the other arguments do not apply"`
	ListInput
}

func (h *handlers) listSegments(ctx context.Context, in ListSegmentsInput) (Page[costnative.Segment], error) {
	if in.SegmentID != "" {
		return one(h.client.GetSegment(ctx, in.SegmentID))
	}
	ws, err := h.workspace(in.WorkspaceID)
	if err != nil {
		return Page[costnative.Segment]{}, err
	}
	return listed(h.client.ListSegments(ctx, costnative.ListSegmentsParams{WorkspaceID: ws, Page: pageOrFirst(in.Page), Limit: pageLimit(in.Limit, h.itemsPerPage(shortItems), pageSize)}))
}

type ListAllocationRulesInput struct {
	WorkspaceArg
	AllocationRuleID string `json:"allocation_rule_id,omitempty" jsonschema:"only this allocation rule, whole; the other arguments do not apply"`
	ListInput
}

func (h *handlers) listAllocationRules(ctx context.Context, in ListAllocationRulesInput) (Page[costnative.AllocationRule], error) {
	if in.AllocationRuleID != "" {
		return one(h.client.GetAllocationRule(ctx, in.AllocationRuleID))
	}
	ws, err := h.workspace(in.WorkspaceID)
	if err != nil {
		return Page[costnative.AllocationRule]{}, err
	}
	return listed(h.client.ListAllocationRules(ctx, costnative.ListAllocationRulesParams{WorkspaceID: ws, Page: pageOrFirst(in.Page), Limit: pageLimit(in.Limit, h.itemsPerPage(shortItems), pageSize)}))
}

type ListLookupTablesInput struct {
	WorkspaceArg
	LookupTableID string `json:"lookup_table_id,omitempty" jsonschema:"only this table, read by its ID with its entries; the other arguments do not apply"`
	PageArg
	LimitArg
}

// LookupTables is a page of lookup tables without their entries, or one table with as many of its
// entries as an answer holds: a table holds up to 10,000. HasEntriesLeftOut says more were left out, of
// the table's own entryCount.
type LookupTables struct {
	Page[costnative.LookupTable]
	HasEntriesLeftOut bool `json:"hasEntriesLeftOut,omitempty"`
}

func (h *handlers) listLookupTables(ctx context.Context, in ListLookupTablesInput) (LookupTables, error) {
	if in.LookupTableID != "" {
		lookup, err := h.client.GetLookupTable(ctx, in.LookupTableID)
		if err != nil {
			return LookupTables{}, err
		}
		entries := lookup.Entries
		lookup.Entries = nil
		fits, err := rowsThatFit(h, entries, lookup)
		if err != nil {
			return LookupTables{}, err
		}
		lookup.Entries = entries[:fits]
		page, err := one(lookup, nil)
		return LookupTables{Page: page, HasEntriesLeftOut: fits < len(entries)}, err
	}
	ws, err := h.workspace(in.WorkspaceID)
	if err != nil {
		return LookupTables{}, err
	}
	page, err := listed(h.client.ListLookupTables(ctx, costnative.ListLookupTablesParams{WorkspaceID: ws, Page: pageOrFirst(in.Page), Limit: pageLimit(in.Limit, h.itemsPerPage(shortItems), pageSize)}))
	return LookupTables{Page: page}, err
}

type AllocationCoverageInput struct {
	RequiredDates
	ChangeBasisArg
	WorkspaceArg
}

func (h *handlers) getAllocationCoverage(ctx context.Context, in AllocationCoverageInput) (*costnative.AllocationCoverage, error) {
	ws, err := h.workspace(in.WorkspaceID)
	if err != nil {
		return nil, err
	}
	return h.client.GetAllocationCoverage(ctx, costnative.GetAllocationCoverageParams{
		WorkspaceID: ws, StartDate: string(in.StartDate), EndDate: string(in.EndDate), CostBasis: costnative.CostBasis(in.CostBasis),
	})
}

type PreviewAllocationRuleInput struct {
	RequiredDates
	Filter           string `json:"filter" jsonschema:"a cost filter (CQL), such as costs.provider = 'aws'"`
	SegmentID        string `json:"segment_id" jsonschema:"the segment it allocates them to, as list_segments names it"`
	Priority         *int   `json:"priority,omitempty" jsonschema:"its place among the saved rules, lower first; 100 when new"`
	AllocationRuleID string `json:"allocation_rule_id,omitempty" jsonschema:"the saved rule this edits, from list_allocation_rules, previewed in its place"`
	WorkspaceArg
}

func (h *handlers) previewAllocationRule(ctx context.Context, in PreviewAllocationRuleInput) (*costnative.AllocationRulePreview, error) {
	ws, err := h.workspace(in.WorkspaceID)
	if err != nil {
		return nil, err
	}
	return h.client.PreviewAllocationRule(ctx, costnative.PreviewAllocationRuleRequest{
		WorkspaceID: ws, StartDate: string(in.StartDate), EndDate: string(in.EndDate), Filter: in.Filter, SegmentID: in.SegmentID, Priority: in.Priority,
		AllocationRuleID: optional(in.AllocationRuleID),
	})
}

// TraceCostLineInput is one cost line typed by hand, each dimension optional, and what to trace it
// against.
type TraceCostLineInput struct {
	Provider               costnative.ProviderKey `json:"provider,omitempty" jsonschema:"the provider key, such as aws, azure or gcp"`
	BillingAccountID       string                 `json:"billing_account_id,omitempty" jsonschema:"the billing account ID"`
	SubAccountID           string                 `json:"sub_account_id,omitempty" jsonschema:"the account, subscription or project ID"`
	ServiceName            string                 `json:"service_name,omitempty" jsonschema:"the service, such as Amazon Elastic Compute Cloud"`
	ServiceCategory        string                 `json:"service_category,omitempty" jsonschema:"the FOCUS service category, such as Compute"`
	Region                 string                 `json:"region,omitempty" jsonschema:"the region ID, such as eu-central-1"`
	ResourceGroup          string                 `json:"resource_group,omitempty" jsonschema:"the Azure resource group"`
	Cluster                string                 `json:"cluster,omitempty" jsonschema:"the Kubernetes cluster, typed here rather than as a tag"`
	Namespace              string                 `json:"namespace,omitempty" jsonschema:"the Kubernetes namespace, typed here rather than as a tag"`
	ChargeCategory         string                 `json:"charge_category,omitempty" jsonschema:"the FOCUS charge category, such as Usage"`
	ChargeDate             Day                    `json:"charge_date,omitempty" jsonschema:"the day the line was charged"`
	UsageUnit              string                 `json:"usage_unit,omitempty" jsonschema:"the unit the line's usage is measured in, such as Hours, which a pool split by a business metric matched on usage unit reads"`
	Tags                   []TraceTagArg          `json:"tags,omitempty" jsonschema:"the line's tags, at most 50, each key once"`
	DraftVirtualTagID      string                 `json:"draft_virtual_tag_id,omitempty" jsonschema:"a virtual tag whose saved draft to trace too, as list_virtual_tags names it"`
	CandidateRuleFilter    string                 `json:"candidate_rule_filter,omitempty" jsonschema:"an unsaved allocation rule's cost filter (CQL), such as costs.service = 'Amazon Elastic Compute Cloud', tried against the saved rules; needs candidate_rule_segment_id and candidate_rule_priority"`
	CandidateRuleSegmentID string                 `json:"candidate_rule_segment_id,omitempty" jsonschema:"the segment the unsaved rule gives a line to, as list_segments names it"`
	CandidateRulePriority  *int                   `json:"candidate_rule_priority,omitempty" jsonschema:"the unsaved rule's place among the saved rules, lower first"`
	WorkspaceArg
}

// TraceTagArg is one tag on a typed cost line.
type TraceTagArg struct {
	Key   string `json:"key" jsonschema:"the tag key"`
	Value string `json:"value" jsonschema:"the tag value"`
}

// errCandidateIncomplete refuses an unsaved rule named in part, before the API is asked.
var errCandidateIncomplete = refusal("candidate_rule_filter, candidate_rule_segment_id and candidate_rule_priority name an unsaved rule together: give all three or none")

// errTagTwice refuses a line whose tags name one key twice, of which the request could hold only one.
var errTagTwice = refusal("tags names a key twice: a cost line has one value for each tag key")

func (h *handlers) traceCostLine(ctx context.Context, in TraceCostLineInput) (*costnative.CostLineTrace, error) {
	ws, err := h.workspace(in.WorkspaceID)
	if err != nil {
		return nil, err
	}
	tags := make(map[string]string, len(in.Tags))
	for _, tag := range in.Tags {
		if _, named := tags[tag.Key]; named {
			return nil, errTagTwice
		}
		tags[tag.Key] = tag.Value
	}
	body := costnative.TraceCostLineRequest{WorkspaceID: ws, DraftVirtualTagID: optional(in.DraftVirtualTagID), CostLine: costnative.TracedCostLine{
		Provider: optional(in.Provider), BillingAccountID: optional(in.BillingAccountID), SubAccountID: optional(in.SubAccountID),
		ServiceName: optional(in.ServiceName), ServiceCategory: optional(in.ServiceCategory), Region: optional(in.Region), ResourceGroup: optional(in.ResourceGroup),
		Cluster: optional(in.Cluster), Namespace: optional(in.Namespace), ChargeCategory: optional(in.ChargeCategory), ChargeDate: optionalText(in.ChargeDate),
		UsageUnit: optional(in.UsageUnit), Tags: &tags,
	}}
	switch named := in.CandidateRuleFilter != "" || in.CandidateRuleSegmentID != "" || in.CandidateRulePriority != nil; {
	case named && (in.CandidateRuleFilter == "" || in.CandidateRuleSegmentID == "" || in.CandidateRulePriority == nil):
		return nil, errCandidateIncomplete
	case named:
		body.CandidateRule = &costnative.TraceCandidateRule{Filter: in.CandidateRuleFilter, SegmentID: in.CandidateRuleSegmentID, Priority: in.CandidateRulePriority}
	}
	return h.client.TraceCostLine(ctx, body)
}

// SegmentFields are a segment's owner and cost center, or a shared one's name and split.
type SegmentFields struct {
	Name         string           `json:"name,omitempty" jsonschema:"a shared segment's name, or a direct one's owner where no team is set up"`
	TeamID       string           `json:"team_id,omitempty" jsonschema:"the owning team's ID, from list_teams; or name"`
	Product      string           `json:"product,omitempty" jsonschema:"the product it is for"`
	CostCenter   string           `json:"cost_center,omitempty" jsonschema:"the cost center it charges"`
	SplitMethod  SplitMethod      `json:"split_method,omitempty" jsonschema:"how a shared segment's cost is shared out"`
	SplitTargets []SplitTargetArg `json:"split_targets,omitempty" jsonschema:"the direct segments an even or percent split shares to"`
}

// SplitTargetArg is one direct segment a split gives a share to.
type SplitTargetArg struct {
	SegmentID string   `json:"segment_id" jsonschema:"a direct segment of the workspace, from list_segments"`
	Percent   *float64 `json:"percent,omitempty" jsonschema:"a percent split's share, above 0 and at most 100"`
}

func (f SegmentFields) split() *costnative.SegmentSplitRequest {
	if f.SplitMethod == "" && f.SplitTargets == nil {
		return nil
	}
	split := &costnative.SegmentSplitRequest{Method: optional(costnative.SegmentSplitMethod(f.SplitMethod))}
	if f.SplitTargets != nil {
		split.Targets = costnative.Ptr(mapped(f.SplitTargets, func(t SplitTargetArg) costnative.SegmentSplitTargetRequest {
			return costnative.SegmentSplitTargetRequest{SegmentID: t.SegmentID, Percent: t.Percent}
		}))
	}
	return split
}

type CreateSegmentInput struct {
	WorkspaceArg
	IsShared bool `json:"is_shared,omitempty" jsonschema:"true for a shared pool, which takes a name and a split, not an owner"`
	SegmentFields
}

func (h *handlers) createSegment(ctx context.Context, in CreateSegmentInput) (*costnative.Segment, error) {
	ws, err := h.workspace(in.WorkspaceID)
	if err != nil {
		return nil, err
	}
	return h.client.CreateSegment(ctx, costnative.CreateSegmentRequest{
		WorkspaceID: ws, TeamID: optional(in.TeamID), Name: optional(in.Name), Product: optional(in.Product), CostCenter: optional(in.CostCenter),
		IsShared: flagged(in.IsShared), Split: in.split(),
	})
}

type UpdateSegmentInput struct {
	SegmentID string `json:"segment_id" jsonschema:"the segment to change, as list_segments names it"`
	SegmentFields
}

func (h *handlers) updateSegment(ctx context.Context, in UpdateSegmentInput) (*costnative.Segment, error) {
	body := costnative.UpdateSegmentRequest{
		TeamID: setOrKeep(in.TeamID), Name: setOrKeep(in.Name), Product: setOrKeep(in.Product), CostCenter: setOrKeep(in.CostCenter), Split: keepOr(in.split()),
	}
	if reflect.ValueOf(body).IsZero() {
		return nil, errNothingToChange
	}
	return h.client.UpdateSegment(ctx, in.SegmentID, body)
}

type CreateAllocationRuleInput struct {
	Name      string `json:"name" jsonschema:"the rule's name"`
	Filter    string `json:"filter" jsonschema:"a cost filter (CQL), such as costs.provider = 'aws'"`
	SegmentID string `json:"segment_id" jsonschema:"the segment it allocates them to, as list_segments names it"`
	Priority  *int   `json:"priority,omitempty" jsonschema:"its place among the saved rules, lower first; 100 when new"`
	IsEnabled *bool  `json:"is_enabled,omitempty" jsonschema:"true moves cost at once, false makes it a draft"`
	WorkspaceArg
}

func (h *handlers) createAllocationRule(ctx context.Context, in CreateAllocationRuleInput) (*costnative.AllocationRule, error) {
	ws, err := h.workspace(in.WorkspaceID)
	if err != nil {
		return nil, err
	}
	// A rule is a draft unless the call says otherwise, so none moves cost by an omission.
	enabled := in.IsEnabled != nil && *in.IsEnabled
	return h.client.CreateAllocationRule(ctx, costnative.CreateAllocationRuleRequest{
		WorkspaceID: ws, Name: in.Name, Priority: in.Priority, Filter: in.Filter, SegmentID: in.SegmentID, IsEnabled: &enabled,
	})
}

type UpdateAllocationRuleInput struct {
	AllocationRuleID string `json:"allocation_rule_id" jsonschema:"the rule to change, as list_allocation_rules names it"`
	Name             string `json:"name,omitempty" jsonschema:"the rule's new name"`
	FilterArg
	SegmentID string `json:"segment_id,omitempty" jsonschema:"the segment it allocates to instead, from list_segments"`
	Priority  *int   `json:"priority,omitempty" jsonschema:"its place among the saved rules, lower first; 100 when new"`
	IsEnabled *bool  `json:"is_enabled,omitempty" jsonschema:"true moves cost at once, false makes it a draft"`
}

func (h *handlers) updateAllocationRule(ctx context.Context, in UpdateAllocationRuleInput) (*costnative.AllocationRule, error) {
	body := costnative.UpdateAllocationRuleRequest{
		Name: optional(in.Name), Priority: in.Priority, Filter: optional(in.Filter), SegmentID: optional(in.SegmentID), IsEnabled: in.IsEnabled,
	}
	if reflect.ValueOf(body).IsZero() {
		return nil, errNothingToChange
	}
	return h.client.UpdateAllocationRule(ctx, in.AllocationRuleID, body)
}
