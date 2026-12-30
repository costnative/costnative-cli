package server

import (
	"context"
	"strings"

	"github.com/costnative/costnative-cli/internal/costnative"
)

// costsTools are the tools over cost data itself.
func (h *handlers) costsTools() []toolDef {
	return []toolDef{
		{
			name: "query_costs", title: "Query costs", command: "cost query", summary: "Query cost, usage or counts over a date range",
			capability: costnative.APITokenCapabilityViewCosts, page: costRowsPage, everyWorkspace: true,
			description: "Query cost, usage or resource count over a date range or a named range, per period and optionally grouped, narrowed by a Costnative cost filter. Without workspace_id an organization token reads every workspace, at effective cost. It needs a window: date_range, or start_date and end_date. A named one reads page 1 only; later pages are custom with the dates its meta answers. Its meta's costBasis is the cost the rows count, and providersWithoutCostBasis names providers left out. Its meta's idleCapacitySpread says where Kubernetes idle capacity went: off keeps it as the __idle__ namespace, byCluster or byNode spread it onto the namespaces that ran there.",
			example:     args{"start_date": exampleStart, "end_date": exampleEnd},
			call:        tool(h.queryCosts), drawsChart: true,
		},
		{
			name: "get_cost_summary", title: "Get cost summary", command: "cost get-summary", summary: "Show a window's total, its change and its top services", everyWorkspace: true,
			capability:  costnative.APITokenCapabilityViewCosts,
			description: "A window's total cost and its change against the period before, its top services and cost per provider, and through which day the data is settled. With no workspace, an organization token reads every workspace it may, at effective cost. It needs a window: date_range, or start_date and end_date. costBasis names the cost counted.",
			example:     args{"date_range": "last7Days"},
			call:        tool(h.getCostSummary),
		},
		{
			name: "get_cost_forecast", title: "Get cost forecast", command: "cost get-forecast", summary: "Project a workspace's cost for the months to come",
			capability:  costnative.APITokenCapabilityViewCosts,
			description: "Project a workspace's cost for this month and those after it, as many as month_count says, counted as costBasis names. excludedDays names the days of unusual cost that count in this month's cost and not in the days to come. modelFitPercent says how well the model fits the past days, not how likely the forecast is. With include_accuracy it also says how far past forecasts were off, recalculated with today's data.",
			call:        tool(h.getCostForecast),
		},
		{
			name: "list_dimension_values", title: "List dimension values", command: "cost list-dimension-values", summary: "List the values of one dimension with their cost",
			capability: costnative.APITokenCapabilityViewCosts, page: shortPage,
			description: "List one grouping slot's values with their cost, such as the services or a tag key's values, over the last 30 days without dates. When meta.historyStartDate is set, only the days from it on were read. meta.costBasis names the cost they are ranked by.",
			example:     args{"dimension": "serviceName", "start_date": exampleStart, "end_date": exampleEnd},
			columns:     []string{"value", "name", "cost"},
			call:        list(h, h.listDimensionValues),
		},
		{
			name: "list_billed_resources", title: "List billed resources", command: "billed-resource list", summary: "List the resources on a workspace's bills",
			capability: costnative.APITokenCapabilityViewCosts, page: longPage,
			alsoNeeds:   ", and viewSavingsFindings (“View savings”) for savings findings",
			description: "List the resources on a workspace's bills of the last 30 days, costliest first: resourceId, resourceName, account, service, region, cost, first and last billed day, owner, tag policy result and open savings findings. A resource that costs nothing is not listed. savingsFindings is null when the token may not read them. An item's filter reads its cost in query_costs.",
			columns:     []string{"resourceName", "resourceId", "cost", "currency", "serviceName", "region", "accountName", "ownerName", "provider", "lastBilledDate"},
			call:        list(h, h.listBilledResources),
		},
	}
}

// Cost rows a query_costs call returns. An Azure resource id makes a row three times as long as a
// service name does, and defaultCostRows of the longest still fit an assistant's tool result.
const (
	defaultCostRows = 110
	fullCostRows    = 500 // with Options.FullPages
	maxCostRows     = 5_000
)

// rowsPerPage is the page query_costs reads when its call names no limit.
func (h *handlers) rowsPerPage() int {
	if h.fullPages {
		return fullCostRows
	}
	return defaultCostRows
}

type QueryCostsInput struct {
	WindowArg
	WorkspaceArg
	Granularity costnative.Granularity `json:"granularity,omitempty" jsonschema:"the period of each row; cumulative is daily points that each carry the window's running total, and hour is UTC hours over at most 31 days within the last 62, from the connections with hourly cost on, meta.connectionsWithoutHours naming the others; day when omitted"`
	GroupingArgs
	FilterArg
	Measure costnative.CostMeasure `json:"measure,omitempty" jsonschema:"usage is the consumed quantity, normalizedUsage EC2 and RDS instance hours weighted by size, count distinct resources; cost when omitted"`
	CountOf string                 `json:"count_of,omitempty" jsonschema:"for measure count, what to count instead of resources, written as group_by: subAccount, tag:<key>"`
	CostBasisArg
	PageArg
	LimitArg
}

// CostsResult is one page of cost rows and what the query covered.
type CostsResult struct {
	Data     []costnative.CostDataPoint `json:"data"`
	Meta     costnative.CostDataMeta    `json:"meta"`
	NextPage int                        `json:"nextPage,omitempty"`
}

var errCustomNeedsDates = refusal("date_range custom needs both start_date and end_date; or name another date_range and send no dates")

// errNamedRangePage sends a later page to the dates the first one resolved: a named range resolves
// again on every call, so after midnight page 2 by name would read the window a day on.
var errNamedRangePage = refusal("a named date_range reads page 1 only; read later pages with date_range custom and the startDate and endDate in page 1's meta, so every page covers the same days")

var errNoWindow = refusal("name a window: date_range such as last30Days, or start_date and end_date")

// refuseNoWindow refuses a read that names no whole window before the API is asked, which would refuse
// it in the names of its own parameters.
func (r WindowArg) refuseNoWindow() error {
	switch bothDates := r.StartDate != "" && r.EndDate != ""; {
	case r.DateRange == costnative.DateRangeCustom && !bothDates:
		return errCustomNeedsDates
	case r.DateRange == "" && !bothDates:
		return errNoWindow
	}
	return nil
}

func (h *handlers) queryCosts(ctx context.Context, in QueryCostsInput) (CostsResult, error) {
	page := pageOrFirst(in.Page)
	if err := in.refuseNoWindow(); err != nil {
		return CostsResult{}, err
	}
	if in.DateRange != "" && in.DateRange != costnative.DateRangeCustom && page > 1 {
		return CostsResult{}, errNamedRangePage
	}
	workspace := h.client.ResolveWorkspace(in.WorkspaceID)
	resp, err := h.client.QueryCosts(ctx, costnative.QueryCostsParams{
		StartDate: string(in.StartDate), EndDate: string(in.EndDate), DateRange: in.DateRange, WorkspaceID: workspace, Filter: in.Filter,
		CostBasis: in.CostBasis, Granularity: in.Granularity, Measure: in.Measure, CountOf: slot(in.CountOf), GroupBy: slots(in.GroupBy),
		Page: page, Limit: pageLimit(in.Limit, h.rowsPerPage(), maxCostRows),
	})
	if err != nil {
		return CostsResult{}, err
	}
	next, err := nextPage(resp.Links)
	return CostsResult{Data: orEmpty(resp.Data), Meta: resp.Meta, NextPage: next}, err
}

// grouping reads dimension or dimension:key, the way a cost row's dimensions spell a slot. A dimension
// is taken with a capital too, as the console's labels write it.
func grouping(raw string) costnative.ReportGroupingRequest {
	dimension, key, keyed := strings.Cut(strings.TrimSpace(raw), ":")
	if dimension != "" {
		dimension = strings.ToLower(dimension[:1]) + dimension[1:]
	}
	g := costnative.ReportGroupingRequest{Dimension: costnative.CostGroupDimension(dimension)}
	if keyed && key != "" {
		g.Key = &key
	}
	return g
}

// groupings are the slots raw names, for a body, or nil when the call names none: an empty grouping asks
// the API for one total, which only a call that says so should get.
func groupings(raw []string) *[]costnative.ReportGroupingRequest {
	return optionalList(groupingList(raw))
}

// groupingList are the slots raw names, nil when the call names none.
func groupingList(raw []string) []costnative.ReportGroupingRequest {
	if raw == nil {
		return nil
	}
	return mapped(raw, grouping)
}

// slot is raw as a query spells a slot.
func slot(raw string) string {
	if strings.TrimSpace(raw) == "" {
		return ""
	}
	g := grouping(raw)
	if g.Key == nil {
		return string(g.Dimension)
	}
	return string(g.Dimension) + ":" + *g.Key
}

func slots(raw []string) []string {
	return mapped(raw, slot)
}

// countOf is what a count counts, or nil for resources.
func countOf(raw string) *costnative.ReportGroupingRequest {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	return costnative.Ptr(grouping(raw))
}

type CostSummaryInput struct {
	WindowArg
	WorkspaceArg
	FilterArg
	CostBasisArg
}

func (h *handlers) getCostSummary(ctx context.Context, in CostSummaryInput) (*costnative.CostSummary, error) {
	if err := in.refuseNoWindow(); err != nil {
		return nil, err
	}
	workspace := h.client.ResolveWorkspace(in.WorkspaceID)
	return h.client.GetCostSummary(ctx, costnative.GetCostSummaryParams{
		StartDate: string(in.StartDate), EndDate: string(in.EndDate), DateRange: in.DateRange, WorkspaceID: workspace,
		Filter: in.Filter, CostBasis: in.CostBasis,
	})
}

type CostForecastInput struct {
	WorkspaceArg
	MonthCount      int  `json:"month_count,omitempty" jsonschema:"how many months to answer, this month first; 3 when omitted"`
	IncludeAccuracy bool `json:"include_accuracy,omitempty" jsonschema:"also compare the forecast of up to six past months with what they cost"`
	CostBasisArg
}

func (h *handlers) getCostForecast(ctx context.Context, in CostForecastInput) (*costnative.CostForecast, error) {
	ws, err := h.workspace(in.WorkspaceID)
	if err != nil {
		return nil, err
	}
	return h.client.GetCostForecast(ctx, costnative.GetCostForecastParams{
		WorkspaceID: ws, MonthCount: optionalInt(in.MonthCount), IncludeAccuracy: flagged(in.IncludeAccuracy), CostBasis: in.CostBasis,
	})
}

type ListBilledResourcesInput struct {
	WorkspaceArg
	FilterArg
	Search string `json:"search,omitempty" jsonschema:"only those whose id, name or text contains this"`
	PageArg
	LimitArg
}

// BilledResources are a page of resources, and the days and the cost their figures cover.
type BilledResources struct {
	Page[costnative.BilledResource]
	Meta costnative.BilledResourcePageMeta `json:"meta"`
}

func (h *handlers) listBilledResources(ctx context.Context, in ListBilledResourcesInput) (BilledResources, error) {
	ws, err := h.workspace(in.WorkspaceID)
	if err != nil {
		return BilledResources{}, err
	}
	list, err := h.client.ListBilledResources(ctx, costnative.ListBilledResourcesParams{
		WorkspaceID: ws, Filter: in.Filter, Search: in.Search, Page: pageOrFirst(in.Page), Limit: pageLimit(in.Limit, h.itemsPerPage(longItems), pageSize),
	})
	if err != nil {
		return BilledResources{}, err
	}
	page, err := listed(&list.Page, nil)
	return BilledResources{Page: page, Meta: list.Meta}, err
}

type DimensionValuesInput struct {
	WorkspaceArg
	Dimension string `json:"dimension" jsonschema:"the one slot, written as a group_by slot: serviceName, region, subAccount or tag:<key>"`
	Dates
	FilterArg
	Search string `json:"search,omitempty" jsonschema:"only those whose id, name or text contains this"`
	CostBasisArg
	ListInput
}

// DimensionValues are a page of a slot's values, costliest first, and what they are of.
type DimensionValues struct {
	Page[costnative.CostDimensionValue]
	Meta costnative.CostDimensionValuePageMeta `json:"meta"`
}

func (h *handlers) listDimensionValues(ctx context.Context, in DimensionValuesInput) (DimensionValues, error) {
	ws, err := h.workspace(in.WorkspaceID)
	if err != nil {
		return DimensionValues{}, err
	}
	values, err := h.client.ListDimensionValues(ctx, costnative.ListDimensionValuesParams{
		WorkspaceID: ws, Dimension: slot(in.Dimension), StartDate: string(in.StartDate), EndDate: string(in.EndDate),
		Filter: in.Filter, Search: in.Search, CostBasis: in.CostBasis,
		Page: pageOrFirst(in.Page), Limit: pageLimit(in.Limit, h.itemsPerPage(shortItems), pageSize),
	})
	if err != nil {
		return DimensionValues{}, err
	}
	page, err := listed(&values.Page, nil)
	return DimensionValues{Page: page, Meta: values.Meta}, err
}
