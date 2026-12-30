package server

import (
	"context"
	"reflect"
	"slices"

	"github.com/costnative/costnative-cli/internal/costnative"
)

// reportsTools are the tools over saved cost reports.
func (h *handlers) reportsTools() []toolDef {
	return []toolDef{
		{
			name: "list_cost_reports", title: "List cost reports", command: "cost-report list", summary: "List a workspace's saved cost reports",
			capability: costnative.APITokenCapabilityViewCostReports, page: longPage,
			description: "List a workspace's saved cost reports: their window, grouping, filter and settings.",
			columns:     []string{"name", "id", "dateRange", "granularity", "groupBy", "filter", "settings.measure", "settings.includeCredits", "settings.unitCost", "savedFilterId", "folderId", "chartType", "startDate", "endDate", "consoleUrl"},
			readsOne:    "cost_report_id",
			call:        list(h, h.listCostReports),
		},
		{
			name: "get_cost_report_data", title: "Get cost report data", command: "cost-report get-data", summary: "Show the numbers a saved report holds now",
			capability:  costnative.APITokenCapabilityViewCosts,
			alsoNeeds:   ", and viewCostReports (“View cost reports”) too for a report that charts a business metric, and to read calculations",
			description: "Compute the numbers a saved cost report shows now: its total, series per period, breakdown by group and calculations, each with a figure per group in its own breakdown. A report too large for one answer keeps its latest periods, at least the last: omittedPeriodCount counts the dates left out and seriesStartDate is the first date its series, comparison, unit cost, forecast and calculations keep, while summary, breakdown and names cover the whole window; query_costs at a coarser granularity reads the rest. costBasis names the cost counted, for a token that may read the report.",
			example:     args{"cost_report_id": firstOf("list_cost_reports")},
			call:        tool(h.getCostReportData), drawsChart: true,
		},
		{
			name: "get_cost_report_sql", title: "Get cost report SQL", command: "cost-report get-sql", summary: "Write a saved report's SQL for your own engine",
			capability:  costnative.APITokenCapabilityViewCosts,
			alsoNeeds:   ", and viewCostReports (“View cost reports”) for a report charting a business metric",
			description: "Write a saved cost report's SQL over the bucket export's FOCUS columns for one engine, reading FROM focus_costs (replace with your table), amounts per billing currency. A setting the export cannot express, such as a segment, gets no SQL and its reason.",
			example:     args{"cost_report_id": firstOf("list_cost_reports"), "dialect": "duckDb"},
			call:        tool(h.getCostReportSQL),
		},
		{
			name: "list_cost_report_recorded_months", title: "List recorded months", command: "cost-report list-recorded-months", summary: "Show the months a saved report recorded",
			capability: costnative.APITokenCapabilityViewCosts, page: shortPage,
			alsoNeeds:   ", and viewCostReports (“View cost reports”) too",
			description: "List the months a saved cost report recorded on its workspace's record day, newest first, or read one with month: its total and rows as read that day, the connections still reading it again, and what moved the live month since (restatements, rule changes, an edited report). A copy to compare get_cost_report_data with, never a period lock.",
			example:     args{"cost_report_id": firstOf("list_cost_reports")},
			call:        list(h, h.getCostReportRecordedMonths),
			columns:     []string{"month", "totalCost", "currency", "totalQuantity", "measure", "recordedAt"},
			readsOne:    "month",
		},
		{
			name: "preview_cost_report", title: "Preview cost report", command: "cost-report preview", summary: "Run a report's definition without saving it",
			capability:  costnative.APITokenCapabilityViewCosts,
			alsoNeeds:   ", and viewCostReports (“View cost reports”) for a unit cost or a saved filter",
			description: "Run an unsaved report definition, as create_cost_report takes it, and return its data as get_cost_report_data does, with consoleUrl to open it in the console.",
			example:     args{"date_range": "last7Days"},
			call:        tool(h.previewCostReport), drawsChart: true,
		},
		{
			name: "create_cost_report", title: "Create cost report", command: "cost-report create", summary: "Save a new cost report", effect: creates, changes: "cost reports",
			capability:  costnative.APITokenCapabilityCreateCostReport,
			description: "Save a new cost report in a workspace, with its name, window, grouping, filter, chart and settings, and return it as stored.",
			call:        tool(h.createCostReport),
		},
		{
			name: "update_cost_report", title: "Update cost report", command: "cost-report update", summary: "Change a saved cost report", effect: updates, changes: "cost reports",
			capability:  costnative.APITokenCapabilityUpdateCostReport,
			description: "Change a saved cost report: only the fields given change, and it is returned as stored. comparison_mode takes the place of a custom comparison. clear takes away what it names.",
			call:        tool(h.updateCostReport),
		},
	}
}

type ListCostReportsInput struct {
	WorkspaceArg
	CostReportID string `json:"cost_report_id,omitempty" jsonschema:"only this saved report, whole; the other arguments do not apply"`
	PageArg
	LimitArg
}

// LinkedCostReport is a saved report and where the console opens it.
type LinkedCostReport struct {
	costnative.CostReport
	ConsoleURL string `json:"consoleUrl"`
}

func (h *handlers) linkReport(r costnative.CostReport) LinkedCostReport {
	return LinkedCostReport{CostReport: r, ConsoleURL: h.consoleLink("/cost-reports/", r.ID, r.WorkspaceID)}
}

// listCostReports reads one page, as every list tool does: a workspace's reports are unbounded in
// number and each carries a filter of up to about a megabyte, so reading them all at once holds all
// of that in memory, which for the hosted server is a container every organization shares.
func (h *handlers) listCostReports(ctx context.Context, in ListCostReportsInput) (Page[LinkedCostReport], error) {
	if in.CostReportID != "" {
		p, err := one(h.client.GetCostReport(ctx, in.CostReportID))
		return paged(p, err, h.linkReport)
	}
	ws, err := h.workspace(in.WorkspaceID)
	if err != nil {
		return Page[LinkedCostReport]{}, err
	}
	p, err := listed(h.client.ListCostReports(ctx, costnative.ListCostReportsParams{
		WorkspaceID: ws, Page: pageOrFirst(in.Page), Limit: pageLimit(in.Limit, h.itemsPerPage(longItems), pageSize),
	}))
	return paged(p, err, h.linkReport)
}

// CostReportArg is the saved report a tool reads.
type CostReportArg struct {
	CostReportID string `json:"cost_report_id" jsonschema:"the saved report, from list_cost_reports"`
}

type CostReportSQLInput struct {
	CostReportArg
	Dialect costnative.SQLDialect `json:"dialect" jsonschema:"the engine to write for"`
}

type CostReportRecordedMonthsInput struct {
	CostReportArg
	Month Month `json:"month,omitempty" jsonschema:"one recorded month, YYYY-MM; omitted lists them"`
	ListInput
}

// CostReportRecordedMonths is a page of a report's recorded months, or the one month asked for.
type CostReportRecordedMonths struct {
	Data          []costnative.CostReportRecordedMonthSummary `json:"data,omitzero"`
	NextPage      int                                         `json:"nextPage,omitempty"`
	NextLimit     int                                         `json:"nextLimit,omitempty"`
	RecordedMonth *costnative.CostReportRecordedMonth         `json:"recordedMonth,omitempty"`
}

func (h *handlers) getCostReportSQL(ctx context.Context, in CostReportSQLInput) (*costnative.CostReportSQL, error) {
	return h.client.GetCostReportSQL(ctx, in.CostReportID, costnative.GetCostReportSQLParams{Dialect: in.Dialect})
}

func (h *handlers) getCostReportRecordedMonths(ctx context.Context, in CostReportRecordedMonthsInput) (CostReportRecordedMonths, error) {
	if in.Month != "" {
		recorded, err := h.client.GetCostReportRecordedMonth(ctx, in.CostReportID, string(in.Month))
		return CostReportRecordedMonths{RecordedMonth: recorded}, err
	}
	months, err := listed(h.client.ListCostReportRecordedMonths(ctx, in.CostReportID, costnative.ListCostReportRecordedMonthsParams{
		Page: pageOrFirst(in.Page), Limit: pageLimit(in.Limit, h.itemsPerPage(shortItems), pageSize),
	}))
	return CostReportRecordedMonths{Data: months.Data, NextPage: months.NextPage}, err
}

func (h *handlers) getCostReportData(ctx context.Context, in CostReportArg) (CostReportResult, error) {
	data, err := h.client.GetCostReportData(ctx, in.CostReportID, costnative.GetCostReportDataParams{})
	if err != nil {
		return CostReportResult{}, err
	}
	return h.trimmed(CostReportResult{CostReportData: *data, ConsoleURL: h.consoleLink("/cost-reports/", in.CostReportID, data.WorkspaceID)})
}

type PreviewCostReportInput struct {
	WorkspaceArg
	PreviewWindowArg
	ReportDefinition
}

func (h *handlers) previewCostReport(ctx context.Context, in PreviewCostReportInput) (CostReportResult, error) {
	ws, err := h.workspace(in.WorkspaceID)
	if err != nil {
		return CostReportResult{}, err
	}
	data, err := h.client.PreviewCostReport(ctx, costnative.PreviewCostReportParams{}, costnative.PreviewCostReportRequest{
		WorkspaceID: ws, ChartType: optional(in.ChartType), Granularity: optional(in.Granularity), DateRange: optional(in.DateRange),
		StartDate: optionalText(in.StartDate), EndDate: optionalText(in.EndDate), Filter: optional(in.Filter),
		SavedFilterID: optional(in.SavedFilterID), GroupBy: groupings(in.GroupBy), Settings: in.settings(),
	})
	if err != nil {
		return CostReportResult{}, err
	}
	in.CostBasis = data.CostBasis
	link, err := h.draftLink(ctx, ws, in)
	if err != nil {
		return CostReportResult{}, err
	}
	return h.trimmed(CostReportResult{CostReportData: *data, ConsoleURL: link})
}

// ReportDefinition is a cost report's definition as a create, an update or a preview takes it, but for
// its window, which a save takes fewer of than a preview. A field left out is the API's default on a
// create or a preview and the report's own on an update.
type ReportDefinition struct {
	ChartType   costnative.ChartType   `json:"chart_type,omitempty" jsonschema:"waterfall needs a comparison; stackedBar when new"`
	Granularity costnative.Granularity `json:"granularity,omitempty" jsonschema:"hour is UTC, cumulative a daily running total"`
	FilterArg
	SavedFilterArg
	GroupingArgs
	Measure                  costnative.CostMeasure       `json:"measure,omitempty" jsonschema:"usage is the consumed quantity, normalizedUsage EC2 and RDS hours by size, count resources or count_of"`
	CountOf                  string                       `json:"count_of,omitempty" jsonschema:"for measure count, what to count instead of resources, written as group_by: subAccount, tag:<key>"`
	CostBasis                costnative.CostBasis         `json:"cost_basis,omitempty" jsonschema:"which cost counts; the workspace's report default when new"`
	IncludeCredits           *bool                        `json:"include_credits,omitempty" jsonschema:"whether credits count"`
	IncludeRefunds           *bool                        `json:"include_refunds,omitempty" jsonschema:"whether refunds count"`
	IncludeTax               *bool                        `json:"include_tax,omitempty" jsonschema:"whether tax counts"`
	ShowEstimates            *bool                        `json:"show_estimates,omitempty" jsonschema:"show monthly-billed sources' unbilled days as an estimate"`
	ShowForecast             *bool                        `json:"show_forecast,omitempty" jsonschema:"show a forecast"`
	ComparisonMode           ReportComparison             `json:"comparison_mode,omitempty" jsonschema:"the window compared with; none shows no comparison"`
	UnitCostBusinessMetricID string                       `json:"unit_cost_business_metric_id,omitempty" jsonschema:"a business metric to divide by, from list_business_metrics"`
	SharedCostDisplay        costnative.SharedCostDisplay `json:"shared_cost_display,omitempty" jsonschema:"grouped by segment only: split divides shared cost between the segments, shownOnItsOwn leaves it unallocated"`
}

// ReportFields are a saved report's window, its definition and the folder it is filed in.
type ReportFields struct {
	SavedWindowArg
	ReportDefinition
	FolderID string `json:"folder_id,omitempty" jsonschema:"the folder to file it in, from search_saved_objects"`
}

// comparison is what a report compares with, whole, or nil when the call names none.
func (d ReportDefinition) comparison() *costnative.CostReportComparisonRequest {
	if d.ComparisonMode == "" {
		return nil
	}
	return &costnative.CostReportComparisonRequest{Mode: costnative.ComparisonMode(d.ComparisonMode)}
}

// settings are the settings a new or unsaved report names, or nil when the call names none.
func (d ReportDefinition) settings() *costnative.CostReportSettingsRequest {
	s := costnative.CostReportSettingsRequest{
		IncludeCredits: d.IncludeCredits, IncludeRefunds: d.IncludeRefunds, IncludeTax: d.IncludeTax, ShowEstimates: d.ShowEstimates,
		CostBasis: optional(d.CostBasis), ShowForecast: d.ShowForecast, Comparison: d.comparison(),
		Measure: optional(d.Measure), CountOf: countOf(d.CountOf), SharedCostDisplay: optional(d.SharedCostDisplay),
	}
	if d.UnitCostBusinessMetricID != "" {
		s.UnitCost = &costnative.CostReportUnitCostRequest{BusinessMetricID: d.UnitCostBusinessMetricID}
	}
	if reflect.ValueOf(s).IsZero() {
		return nil
	}
	return &s
}

// settingsUpdate are the settings a call changes, or nil when it names none.
func (d ReportDefinition) settingsUpdate() *costnative.UpdateCostReportSettingsRequest {
	s := costnative.UpdateCostReportSettingsRequest{
		IncludeCredits: d.IncludeCredits, IncludeRefunds: d.IncludeRefunds, IncludeTax: d.IncludeTax, ShowEstimates: d.ShowEstimates,
		CostBasis: optional(d.CostBasis), ShowForecast: d.ShowForecast, Comparison: d.comparison(),
		Measure: optional(d.Measure), CountOf: keepOr(countOf(d.CountOf)), SharedCostDisplay: optional(d.SharedCostDisplay),
		UnitCost: keepOr(given(costnative.UpdateCostReportUnitCostRequest{BusinessMetricID: optional(d.UnitCostBusinessMetricID)})),
	}
	if reflect.ValueOf(s).IsZero() {
		return nil
	}
	return &s
}

type CreateCostReportInput struct {
	WorkspaceArg
	Name string `json:"name" jsonschema:"the report's name"`
	ReportFields
}

func (h *handlers) createCostReport(ctx context.Context, in CreateCostReportInput) (*costnative.CostReport, error) {
	ws, err := h.workspace(in.WorkspaceID)
	if err != nil {
		return nil, err
	}
	return h.client.CreateCostReport(ctx, costnative.CreateCostReportRequest{
		WorkspaceID: ws, Name: in.Name, FolderID: optional(in.FolderID), ChartType: optional(in.ChartType), Granularity: optional(in.Granularity),
		DateRange: optional(in.DateRange), StartDate: optionalText(in.StartDate), EndDate: optionalText(in.EndDate),
		Filter: optional(in.Filter), SavedFilterID: optional(in.SavedFilterID), GroupBy: groupings(in.GroupBy), Settings: in.settings(),
	})
}

type UpdateCostReportInput struct {
	CostReportID string `json:"cost_report_id" jsonschema:"the report to change, from list_cost_reports"`
	Name         string `json:"name,omitempty" jsonschema:"the report's new name"`
	ReportFields
	Clear []CostReportClear `json:"clear,omitempty" jsonschema:"what to take away"`
}

func (h *handlers) updateCostReport(ctx context.Context, in UpdateCostReportInput) (*costnative.CostReport, error) {
	folder, err := setClearOrKeep(in.FolderID, in.Clear, clearReportFolder)
	if err != nil {
		return nil, err
	}
	filter, err := setClearOrKeep(in.Filter, in.Clear, clearReportFilter)
	if err != nil {
		return nil, err
	}
	savedFilter, err := setClearOrKeep(in.SavedFilterID, in.Clear, clearReportSavedFilter)
	if err != nil {
		return nil, err
	}
	groupBy, err := setClearOrKeepList(groupingList(in.GroupBy), in.Clear, clearReportGroupBy)
	if err != nil {
		return nil, err
	}
	settings := in.settingsUpdate()
	if slices.Contains(in.Clear, clearReportUnitCost) {
		if in.UnitCostBusinessMetricID != "" {
			return nil, errSetAndCleared(string(clearReportUnitCost))
		}
		if settings == nil {
			settings = &costnative.UpdateCostReportSettingsRequest{}
		}
		settings.UnitCost = costnative.Null[costnative.UpdateCostReportUnitCostRequest]()
	}
	body := costnative.UpdateCostReportRequest{
		Name: optional(in.Name), FolderID: folder, ChartType: optional(in.ChartType), Granularity: optional(in.Granularity),
		DateRange: optional(in.DateRange), StartDate: setOrKeep(string(in.StartDate)), EndDate: setOrKeep(string(in.EndDate)),
		Filter: filter, SavedFilterID: savedFilter, GroupBy: groupBy, Settings: settings,
	}
	if reflect.ValueOf(body).IsZero() {
		return nil, errNothingToChange
	}
	return h.client.UpdateCostReport(ctx, in.CostReportID, body)
}
