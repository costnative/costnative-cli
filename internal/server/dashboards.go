package server

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"

	"github.com/costnative/costnative-cli/internal/costnative"
)

// changedDashboards is what the write tools over dashboards and their widgets change.
const changedDashboards = "dashboards"

// dashboardsTools are the tools over dashboards and their widgets.
func (h *handlers) dashboardsTools() []toolDef {
	return []toolDef{
		{
			name: "list_dashboards", title: "List dashboards", command: "dashboard list", summary: "List a workspace's dashboards",
			capability: costnative.APITokenCapabilityViewDashboards, page: shortPage,
			description: "List a workspace's dashboards, or one by its ID, each with consoleUrl to open it.",
			columns:     []string{"name", "id", "dateRange", "granularity", "filter", "description", "tags", "savedFilterId", "folderId", "startDate", "endDate", "consoleUrl"},
			readsOne:    "dashboard_id",
			call:        list(h, h.listDashboards),
		},
		{
			name: "get_dashboard_widget_data", title: "Get dashboard widget data", command: "dashboard get-widget-data", summary: "Read the numbers a dashboard widget shows",
			capability:  costnative.APITokenCapabilityViewDashboards,
			alsoNeeds:   " and viewCosts, and viewCostReports for a widget charting a business metric or to read calculations",
			description: "Read a dashboard report widget's data in the dashboard's window, as get_cost_report_data returns a report's, with a KPI's calculation as kpiCalculation, a changes widget's risers and fallers as changes (omittedChangeNodeCount counts the smallest left out), and consoleUrl. costBasis names the cost counted, for a token that may read the widget's report.",
			example:     args{"dashboard_id": firstOf("list_dashboards"), "widget_id": "wdg_..."}, unsmoked: "a workspace need not hold a report widget",
			call: tool(h.getDashboardWidgetData),
		},
		{
			name: "create_dashboard", title: "Create dashboard", command: "dashboard create", summary: "Create an empty dashboard", effect: creates, changes: changedDashboards,
			capability:  costnative.APITokenCapabilityCreateDashboard,
			description: "Create an empty dashboard in a workspace with the date range and bin every widget shows, which create_dashboard_widget fills; it does not become the workspace's default. A filter, one AND group, narrows every report widget beside its report's own. comparison_mode, group_by and cost_basis are what its report widgets take over.",
			call:        tool(h.createDashboard),
		},
		{
			name: "update_dashboard", title: "Update dashboard", command: "dashboard update", summary: "Change a dashboard", effect: updates, changes: changedDashboards,
			capability:  costnative.APITokenCapabilityUpdateDashboard,
			description: "Change a dashboard, as list_dashboards names it: its name, description, window, granularity, tags or owner, the filter (one AND group) and the saved filter every report widget is read through beside its report's own, or what report widgets compare with, group by and count. clear takes away what it names. Only the fields given change.",
			call:        tool(h.updateDashboard),
		},
		{
			name: "create_dashboard_widget", title: "Create dashboard widget", command: "dashboard create-widget", summary: "Add a widget to a dashboard", effect: creates, changes: changedDashboards,
			capability:  costnative.APITokenCapabilityUpdateDashboard,
			alsoNeeds:   ", and viewCostReports (“View cost reports”) for a report, viewBudgets (“View budgets”) for a budget or viewSavingsFindings (“View savings”) for a savings view",
			description: "Add a widget to a dashboard: a saved cost report, a budget's standing, a saved savings view or a text. Without a position it goes below the others, which needs viewDashboards (“View dashboards”) too.",
			call:        tool(h.createDashboardWidget),
		},
		{
			name: "update_dashboard_widget", title: "Update dashboard widget", command: "dashboard update-widget", summary: "Change a dashboard's widget", effect: updates, changes: changedDashboards,
			capability:  costnative.APITokenCapabilityUpdateDashboard,
			description: "Change a dashboard widget, as list_dashboards names it for one dashboard: its title, how it is drawn, a text widget's words, a report widget's options, or its place. Only the fields given change. display alone needs viewDashboards (“View dashboards”) too, and a budget's table needs lines and viewBudgets (“View budgets”).",
			call:        tool(h.updateDashboardWidget),
		},
		{
			name: "set_team_default_dashboard", title: "Set team default dashboard", command: "dashboard set-team-default", summary: "Set the dashboard a team opens on", effect: updates, changes: "a team's default dashboard",
			capability: costnative.APITokenCapabilityManageWorkspaceAccess, scope: ofOrganization,
			alsoNeeds:   " and viewDashboards (“View dashboards”), and viewUsers (“View users”) to clear a default",
			description: "Set the dashboard of a workspace a team's members open after signing in, unless they chose their own, or remove it with clear, which needs no dashboard_id where the team has one default alone. The team needs access to the workspace, and the Everyone team never has one. An organization token's write.",
			call:        tool(h.setTeamDefaultDashboard),
		},
	}
}

// LinkedDashboard is a dashboard and where the console opens it.
type LinkedDashboard struct {
	costnative.Dashboard
	ConsoleURL string `json:"consoleUrl"`
}

func (h *handlers) linkDashboard(d costnative.Dashboard) LinkedDashboard {
	return LinkedDashboard{Dashboard: d, ConsoleURL: h.consoleLink("/dashboards/", d.ID, d.WorkspaceID)}
}

type ListDashboardsInput struct {
	WorkspaceArg
	DashboardID string `json:"dashboard_id,omitempty" jsonschema:"only this dashboard, whole; the other arguments do not apply"`
	PageArg
	LimitArg
}

func (h *handlers) listDashboards(ctx context.Context, in ListDashboardsInput) (Page[LinkedDashboard], error) {
	if in.DashboardID != "" {
		p, err := one(h.client.GetDashboard(ctx, in.DashboardID))
		return paged(p, err, h.linkDashboard)
	}
	ws, err := h.workspace(in.WorkspaceID)
	if err != nil {
		return Page[LinkedDashboard]{}, err
	}
	p, err := listed(h.client.ListDashboards(ctx, costnative.ListDashboardsParams{WorkspaceID: ws, Page: pageOrFirst(in.Page), Limit: pageLimit(in.Limit, h.itemsPerPage(shortItems), pageSize)}))
	return paged(p, err, h.linkDashboard)
}

type DashboardWidgetDataInput struct {
	DashboardID string `json:"dashboard_id" jsonschema:"the dashboard, as list_dashboards names it"`
	WidgetID    string `json:"widget_id" jsonschema:"the report widget, as its dashboard read by dashboard_id lists it"`
}

func (h *handlers) getDashboardWidgetData(ctx context.Context, in DashboardWidgetDataInput) (CostReportResult, error) {
	data, err := h.client.GetDashboardWidgetData(ctx, in.DashboardID, in.WidgetID)
	if err != nil {
		return CostReportResult{}, err
	}
	return h.trimmed(CostReportResult{CostReportData: *data, ConsoleURL: h.consoleLink("/dashboards/", in.DashboardID, data.WorkspaceID)})
}

// DashboardDefaultsArg is what a dashboard lends its report widgets.
type DashboardDefaultsArg struct {
	ComparisonMode WindowComparison     `json:"comparison_mode,omitempty" jsonschema:"what report widgets without their own compare with"`
	GroupBy        []string             `json:"group_by,omitempty" jsonschema:"what widgets with use_dashboard_grouping group by, up to four slots such as serviceName or tag:<key>"`
	CostBasis      costnative.CostBasis `json:"cost_basis,omitempty" jsonschema:"the cost report widgets count"`
}

type CreateDashboardInput struct {
	WorkspaceArg
	Name string `json:"name" jsonschema:"the dashboard's name"`
	SavedWindowArg
	Granularity costnative.Granularity `json:"granularity,omitempty" jsonschema:"hour is UTC, cumulative a daily running total"`
	Description string                 `json:"description,omitempty" jsonschema:"what it is for, in plain text"`
	Tags        []string               `json:"tags,omitempty" jsonschema:"labels to find it by"`
	OwnerUserID string                 `json:"owner_user_id,omitempty" jsonschema:"the member (usr_...) answerable for it; ask the user"`
	DashboardDefaultsArg
	FilterArg
}

func (h *handlers) createDashboard(ctx context.Context, in CreateDashboardInput) (*costnative.Dashboard, error) {
	ws, err := h.workspace(in.WorkspaceID)
	if err != nil {
		return nil, err
	}
	return h.client.CreateDashboard(ctx, costnative.CreateDashboardRequest{
		WorkspaceID: ws, Name: in.Name, DateRange: optional(in.DateRange), Granularity: optional(in.Granularity),
		StartDate: optionalText(in.StartDate), EndDate: optionalText(in.EndDate),
		Description: optional(in.Description), Tags: optionalList(in.Tags), OwnerUserID: optional(in.OwnerUserID),
		ComparisonMode: optional(costnative.ComparisonMode(in.ComparisonMode)), GroupBy: groupings(in.GroupBy), CostBasis: optional(in.CostBasis), Filter: optional(in.Filter),
	})
}

// WidgetOptionsArg is a report widget's own settings.
type WidgetOptionsArg struct {
	Palette              costnative.ChartPalette `json:"palette,omitempty" jsonschema:"the colors drawn with"`
	RangeDateRange       costnative.DateRange    `json:"range_date_range,omitempty" jsonschema:"its own window; custom takes both dates"`
	RangeStartDate       Day                     `json:"range_start_date,omitempty" jsonschema:"for custom"`
	RangeEndDate         Day                     `json:"range_end_date,omitempty" jsonschema:"for custom"`
	RangeGranularity     costnative.Granularity  `json:"range_granularity,omitempty" jsonschema:"its own periods"`
	RangeComparisonMode  WindowComparison        `json:"range_comparison_mode,omitempty" jsonschema:"its own comparison"`
	UseDashboardGrouping *bool                   `json:"use_dashboard_grouping,omitempty" jsonschema:"group by the dashboard's group_by"`
	// A widget drawn as a table.
	TableView              costnative.WidgetTableView `json:"table_view,omitempty" jsonschema:"what a table lays out"`
	TableSort              costnative.WidgetTableSort `json:"table_sort,omitempty" jsonschema:"what a table sorts by"`
	TableSortDirection     costnative.SortDirection   `json:"table_sort_direction,omitempty" jsonschema:"which way it sorts"`
	TableHideEmptyRows     *bool                      `json:"table_hide_empty_rows,omitempty" jsonschema:"drop costless groups"`
	TableLimit             *int                       `json:"table_limit,omitempty" jsonschema:"groups shown, the rest as Other"`
	TableDecimals          *int                       `json:"table_decimals,omitempty" jsonschema:"decimals"`
	TableShowPreviousCost  *bool                      `json:"table_show_previous_cost,omitempty" jsonschema:"previous cost column"`
	TableShowChange        *bool                      `json:"table_show_change,omitempty" jsonschema:"change column"`
	TableShowChangePercent *bool                      `json:"table_show_change_percent,omitempty" jsonschema:"change % column"`
	// A widget drawn as a chart.
	ChartShowLegend *bool `json:"chart_show_legend,omitempty" jsonschema:"drawn when unset"`
	ChartLimit      *int  `json:"chart_limit,omitempty" jsonschema:"groups drawn, the rest as Other; 8 when unset"`
	// What a widget drawn as a KPI shows, and the calculation its figure of calculation takes.
	KPIFigure        costnative.KPIFigure `json:"kpi_figure,omitempty" jsonschema:"forecast is this month's end"`
	KPICalculationID string               `json:"kpi_calculation_id,omitempty" jsonschema:"clc_ id from list_calculations, for calculation"`
	// What a widget drawn as its changes lists.
	ChangesGroupBy    []string                   `json:"changes_group_by,omitempty" jsonschema:"its levels, written as group_by"`
	ChangesLimit      *int                       `json:"changes_limit,omitempty" jsonschema:"rows each direction"`
	ChangesMinAmount  string                     `json:"changes_min_amount,omitempty" jsonschema:"a decimal"`
	ChangesMinPercent *float64                   `json:"changes_min_percent,omitempty" jsonschema:"the smallest movement kept"`
	ChangesDirection  costnative.ChangeDirection `json:"changes_direction,omitempty" jsonschema:"which changes it lists"`
	ChangesLayout     costnative.ChangeLayout    `json:"changes_layout,omitempty" jsonschema:"how it lists them"`
}

// given is v, or nil when it holds nothing.
func given[T any](v T) *T {
	if reflect.ValueOf(v).IsZero() {
		return nil
	}
	return &v
}

// options are the options a new widget takes, or nil when the call names none. A calculation without
// its figure is still sent, so the API refuses it rather than the tool dropping it.
func (a WidgetOptionsArg) options() *costnative.WidgetOptionsRequest {
	return given(costnative.WidgetOptionsRequest{
		Palette: optional(a.Palette), UseDashboardGrouping: a.UseDashboardGrouping,
		Range: given(costnative.WidgetRangeRequest{
			DateRange: optional(a.RangeDateRange), StartDate: optionalText(a.RangeStartDate), EndDate: optionalText(a.RangeEndDate),
			Granularity: optional(a.RangeGranularity), ComparisonMode: optional(costnative.ComparisonMode(a.RangeComparisonMode)),
		}),
		Table: given(costnative.WidgetTableOptionsRequest{
			View: optional(a.TableView), Sort: optional(a.TableSort), SortDirection: optional(a.TableSortDirection),
			HideEmptyRows: a.TableHideEmptyRows, Limit: a.TableLimit, Decimals: a.TableDecimals, ShowPreviousCost: a.TableShowPreviousCost,
			ShowChange: a.TableShowChange, ShowChangePercent: a.TableShowChangePercent,
		}),
		Chart: given(costnative.WidgetChartOptionsRequest{ShowLegend: a.ChartShowLegend, Limit: a.ChartLimit}),
		KPI:   given(costnative.WidgetKPIOptionsRequest{Figure: optional(a.KPIFigure), CalculationID: optional(a.KPICalculationID)}),
		Changes: given(costnative.WidgetChangesOptionsRequest{
			GroupBy: groupings(a.ChangesGroupBy), Limit: a.ChangesLimit, MinAmount: optionalDecimal(a.ChangesMinAmount),
			MinPercent: a.ChangesMinPercent, Direction: optional(a.ChangesDirection), Layout: optional(a.ChangesLayout),
		}),
	})
}

// keepOr is v as a field of an update: left out when the call named none.
func keepOr[T any](v *T) costnative.Nullable[T] {
	if v == nil {
		return costnative.Nullable[T]{}
	}
	return costnative.Value(*v)
}

// optionsUpdate are the options a call changes: only those it names, down to a member of a group.
func (a WidgetOptionsArg) optionsUpdate() costnative.Nullable[costnative.UpdateWidgetOptionsRequest] {
	return keepOr(given(costnative.UpdateWidgetOptionsRequest{
		Palette: setOrKeep(a.Palette), UseDashboardGrouping: keepOr(a.UseDashboardGrouping),
		Range: keepOr(given(costnative.UpdateWidgetRangeRequest{
			DateRange: setOrKeep(a.RangeDateRange), StartDate: setOrKeep(string(a.RangeStartDate)), EndDate: setOrKeep(string(a.RangeEndDate)),
			Granularity: setOrKeep(a.RangeGranularity), ComparisonMode: setOrKeep(costnative.ComparisonMode(a.RangeComparisonMode)),
		})),
		Table: keepOr(given(costnative.UpdateWidgetTableOptionsRequest{
			View: setOrKeep(a.TableView), Sort: setOrKeep(a.TableSort), SortDirection: setOrKeep(a.TableSortDirection),
			HideEmptyRows: keepOr(a.TableHideEmptyRows), Limit: keepOr(a.TableLimit), Decimals: keepOr(a.TableDecimals),
			ShowPreviousCost: keepOr(a.TableShowPreviousCost), ShowChange: keepOr(a.TableShowChange), ShowChangePercent: keepOr(a.TableShowChangePercent),
		})),
		Chart: keepOr(given(costnative.UpdateWidgetChartOptionsRequest{ShowLegend: keepOr(a.ChartShowLegend), Limit: keepOr(a.ChartLimit)})),
		KPI:   keepOr(given(costnative.UpdateWidgetKPIOptionsRequest{Figure: setOrKeep(a.KPIFigure), CalculationID: setOrKeep(a.KPICalculationID)})),
		Changes: keepOr(given(costnative.UpdateWidgetChangesOptionsRequest{
			GroupBy: keepOr(groupings(a.ChangesGroupBy)), Limit: keepOr(a.ChangesLimit), MinAmount: setOrKeep(costnative.Decimal(a.ChangesMinAmount)),
			MinPercent: keepOr(a.ChangesMinPercent), Direction: setOrKeep(a.ChangesDirection), Layout: setOrKeep(a.ChangesLayout),
		})),
	}))
}

// WidgetPlaceArg is where a widget sits on the dashboard's grid.
type WidgetPlaceArg struct {
	X      *int `json:"position_x,omitempty" jsonschema:"its first column, from 0 of the dashboard's 12"`
	Y      *int `json:"position_y,omitempty" jsonschema:"its first row, from 0"`
	Width  *int `json:"position_width,omitempty" jsonschema:"its width in columns"`
	Height *int `json:"position_height,omitempty" jsonschema:"its height in rows"`
}

// A widget placed without a position goes below the others at the size the console gives a new
// one: half of the dashboard's 12 columns, 4 rows high.
const (
	newWidgetWidth  = 6
	newWidgetHeight = 4
)

var errPartialPosition = refusal("give position_x, position_y, position_width and position_height together, or none of them to place the widget below the others")

type CreateDashboardWidgetInput struct {
	DashboardID   string                   `json:"dashboard_id" jsonschema:"the dashboard to add it to, from list_dashboards"`
	Title         string                   `json:"title" jsonschema:"its title"`
	CostReportID  string                   `json:"cost_report_id,omitempty" jsonschema:"shows this report, as list_cost_reports names it"`
	BudgetID      string                   `json:"budget_id,omitempty" jsonschema:"shows this budget, as list_budgets names it"`
	SavingsViewID string                   `json:"savings_view_id,omitempty" jsonschema:"shows this savings view (svw_...), from search_saved_objects"`
	Display       costnative.WidgetDisplay `json:"display,omitempty" jsonschema:"a savings view and a budget take table or kpi alone"`
	TextContent   string                   `json:"text_content,omitempty" jsonschema:"a text widget's words, at most 10,000 characters"`
	WidgetPlaceArg
	WidgetOptionsArg
}

var (
	errOneWidgetContent  = refusal("a widget shows one thing: name exactly one of cost_report_id, budget_id, savings_view_id and text_content")
	errOptionsOfAReport  = refusal("only a cost report's widget takes these options: leave them out, or name its cost_report_id")
	errTextTakesNoOption = refusal("a text widget is its text_content alone: leave out display")
)

// shown is the widget the arguments describe, without its place: the one thing it shows, and how.
func (in CreateDashboardWidgetInput) shown() (costnative.CreateDashboardWidgetRequest, error) {
	named := 0
	for _, id := range []string{in.CostReportID, in.BudgetID, in.SavingsViewID, in.TextContent} {
		if id != "" {
			named++
		}
	}
	options, body := in.options(), costnative.CreateDashboardWidgetRequest{Title: in.Title}
	switch {
	case named != 1:
		return body, errOneWidgetContent
	case options != nil && in.CostReportID == "":
		return body, errOptionsOfAReport
	case in.TextContent != "" && in.Display != "":
		return body, errTextTakesNoOption
	case in.CostReportID != "":
		body.CostReport = &costnative.CostReportWidgetRequest{CostReportID: in.CostReportID, Display: optional(in.Display), Options: options}
	case in.BudgetID != "":
		body.Budget = &costnative.BudgetWidgetRequest{BudgetID: in.BudgetID, Display: optional(in.Display)}
	case in.SavingsViewID != "":
		body.SavingsView = &costnative.SavingsViewWidgetRequest{SavingsViewID: in.SavingsViewID, Display: optional(in.Display)}
	default:
		body.Text = &costnative.TextWidgetRequest{Content: in.TextContent}
	}
	return body, nil
}

func (h *handlers) createDashboardWidget(ctx context.Context, in CreateDashboardWidgetInput) (*costnative.DashboardWidget, error) {
	body, err := in.shown()
	if err != nil {
		return nil, err
	}
	var position costnative.WidgetPositionRequest
	switch places := []*int{in.X, in.Y, in.Width, in.Height}; {
	case !slices.Contains(places, nil):
		position = costnative.WidgetPositionRequest{X: in.X, Y: in.Y, Width: *in.Width, Height: *in.Height}
	case slices.ContainsFunc(places, func(p *int) bool { return p != nil }):
		return nil, errPartialPosition
	default:
		dashboard, err := h.client.GetDashboard(ctx, in.DashboardID)
		if err != nil {
			return nil, err
		}
		below := 0
		for _, w := range dashboard.Widgets {
			below = max(below, w.Position.Y+w.Position.Height)
		}
		position = costnative.WidgetPositionRequest{
			X: costnative.Ptr(0), Y: &below, Width: newWidgetWidth, Height: newWidgetHeight,
		}
	}
	body.Position = position
	return h.client.CreateDashboardWidget(ctx, in.DashboardID, body)
}

type SetTeamDefaultDashboardInput struct {
	TeamID      string               `json:"team_id" jsonschema:"the team, as list_teams names it"`
	DashboardID string               `json:"dashboard_id,omitempty" jsonschema:"the dashboard its members open, from list_dashboards; with clear, the default to take away"`
	Clear       []TeamDashboardClear `json:"clear,omitempty" jsonschema:"takes the team's default dashboard away instead"`
}

var (
	errDashboardOrClear   = refusal("name dashboard_id, or clear to take the team's default dashboard away")
	errNoTeamDefault      = errors.New("the team has no default dashboard to take away")
	errSeveralTeamDefault = errors.New("the team has a default dashboard in several workspaces; name the one to take away as dashboard_id: ")
)

func (h *handlers) setTeamDefaultDashboard(ctx context.Context, in SetTeamDefaultDashboardInput) (*costnative.TeamWorkspaceAccess, error) {
	clear := len(in.Clear) > 0
	var workspace string
	switch {
	case in.DashboardID != "":
		dashboard, err := h.client.GetDashboard(ctx, in.DashboardID)
		if err != nil {
			return nil, err
		}
		workspace = dashboard.WorkspaceID
	case clear:
		held, err := h.teamDefault(ctx, in.TeamID)
		if err != nil {
			return nil, err
		}
		workspace = held
	default:
		return nil, errDashboardOrClear
	}
	dashboard := costnative.Null[string]()
	if !clear {
		dashboard = costnative.Value(in.DashboardID)
	}
	return h.client.UpdateTeamWorkspaceAccess(ctx, in.TeamID, workspace, costnative.UpdateTeamWorkspaceAccessRequest{DefaultDashboardID: dashboard})
}

// teamDefault is the one workspace the team has a default dashboard in.
func (h *handlers) teamDefault(ctx context.Context, teamID string) (string, error) {
	var workspaces, dashboards []string
	for access, err := range h.client.AllTeamWorkspaceAccess(ctx, teamID, costnative.ListTeamWorkspaceAccessParams{Limit: pageSize}) {
		if err != nil {
			return "", err
		}
		if access.DefaultDashboardID != nil {
			workspaces, dashboards = append(workspaces, access.WorkspaceID), append(dashboards, *access.DefaultDashboardID)
		}
	}
	switch len(workspaces) {
	case 0:
		return "", errNoTeamDefault
	case 1:
		return workspaces[0], nil
	default:
		return "", fmt.Errorf("%w%s", errSeveralTeamDefault, strings.Join(dashboards, ", "))
	}
}

type UpdateDashboardInput struct {
	DashboardID string `json:"dashboard_id" jsonschema:"the dashboard to change, as list_dashboards names it"`
	Name        string `json:"name,omitempty" jsonschema:"its new name"`
	Description string `json:"description,omitempty" jsonschema:"what it is for, in plain text"`
	SavedWindowArg
	Granularity costnative.Granularity `json:"granularity,omitempty" jsonschema:"hour is UTC, cumulative a daily running total"`
	Tags        []string               `json:"tags,omitempty" jsonschema:"labels to find it by, replacing its own"`
	OwnerUserID string                 `json:"owner_user_id,omitempty" jsonschema:"the member (usr_...) answerable for it; ask the user"`
	DashboardDefaultsArg
	FilterArg
	SavedFilterArg
	Clear []DashboardClear `json:"clear,omitempty" jsonschema:"what to take away"`
}

func (h *handlers) updateDashboard(ctx context.Context, in UpdateDashboardInput) (*costnative.Dashboard, error) {
	filter, err := setClearOrKeep(in.Filter, in.Clear, clearDashboardFilter)
	if err != nil {
		return nil, err
	}
	savedFilter, err := setClearOrKeep(in.SavedFilterID, in.Clear, clearDashboardSavedFilter)
	if err != nil {
		return nil, err
	}
	comparisonMode, err := setClearOrKeep(costnative.ComparisonMode(in.ComparisonMode), in.Clear, clearDashboardComparisonMode)
	if err != nil {
		return nil, err
	}
	groupBy, err := setClearOrKeepList(groupingList(in.GroupBy), in.Clear, clearDashboardGroupBy)
	if err != nil {
		return nil, err
	}
	costBasis, err := setClearOrKeep(in.CostBasis, in.Clear, clearDashboardCostBasis)
	if err != nil {
		return nil, err
	}
	description, err := setClearOrKeep(in.Description, in.Clear, clearDashboardDescription)
	if err != nil {
		return nil, err
	}
	owner, err := setClearOrKeep(in.OwnerUserID, in.Clear, clearDashboardOwner)
	if err != nil {
		return nil, err
	}
	tags, err := setClearOrKeepList(in.Tags, in.Clear, clearDashboardTags)
	if err != nil {
		return nil, err
	}
	body := costnative.UpdateDashboardRequest{
		Name: optional(in.Name), Description: description, DateRange: optional(in.DateRange),
		StartDate: setOrKeep(string(in.StartDate)), EndDate: setOrKeep(string(in.EndDate)), Granularity: optional(in.Granularity),
		Tags: tags, OwnerUserID: owner,
		ComparisonMode: comparisonMode, GroupBy: groupBy, CostBasis: costBasis, Filter: filter, SavedFilterID: savedFilter,
	}
	if reflect.ValueOf(body).IsZero() {
		return nil, errNothingToChange
	}
	return h.client.UpdateDashboard(ctx, in.DashboardID, body)
}

type UpdateDashboardWidgetInput struct {
	DashboardID string                   `json:"dashboard_id" jsonschema:"the widget's dashboard, from list_dashboards"`
	WidgetID    string                   `json:"widget_id" jsonschema:"the widget to change, as its dashboard read by dashboard_id lists it"`
	Title       string                   `json:"title,omitempty" jsonschema:"its new title"`
	Display     costnative.WidgetDisplay `json:"display,omitempty" jsonschema:"a savings view and a budget take table or kpi alone"`
	TextContent string                   `json:"text_content,omitempty" jsonschema:"a text widget's words, at most 10,000 characters"`
	WidgetPlaceArg
	WidgetOptionsArg
}

var errContentAndReport = refusal("text_content is a text widget's, display and the options are not: change one widget's own")

// drawnUpdate puts a new display under what the widget shows, which the update names and the call does not,
// so a call that names a display alone reads the widget first.
func (h *handlers) drawnUpdate(ctx context.Context, in UpdateDashboardWidgetInput, body *costnative.UpdateDashboardWidgetRequest) error {
	options := in.optionsUpdate()
	if in.TextContent != "" {
		if in.Display != "" || !options.IsZero() {
			return errContentAndReport
		}
		body.Text = costnative.Value(costnative.UpdateTextWidgetRequest{Content: &in.TextContent})
		return nil
	}
	kind := costnative.WidgetTypeCostReport
	if in.Display != "" && options.IsZero() {
		widget, err := h.client.GetDashboardWidget(ctx, in.DashboardID, in.WidgetID)
		if err != nil {
			return err
		}
		kind = widget.Type
	}
	display := optional(in.Display)
	switch kind {
	case costnative.WidgetTypeBudget:
		body.Budget = costnative.Value(costnative.UpdateBudgetWidgetRequest{Display: display})
	case costnative.WidgetTypeSavingsView:
		body.SavingsView = costnative.Value(costnative.UpdateSavingsViewWidgetRequest{Display: display})
	case costnative.WidgetTypeText:
		return errors.New(errTextTakesNoOption.Error()) // no refusal: the API said what the widget shows
	default:
		body.CostReport = keepOr(given(costnative.UpdateCostReportWidgetRequest{Display: display, Options: options}))
	}
	return nil
}

func (h *handlers) updateDashboardWidget(ctx context.Context, in UpdateDashboardWidgetInput) (*costnative.DashboardWidget, error) {
	body := costnative.UpdateDashboardWidgetRequest{
		Title:    setOrKeep(in.Title),
		Position: given(costnative.UpdateWidgetPositionRequest{X: in.X, Y: in.Y, Width: in.Width, Height: in.Height}),
	}
	if err := h.drawnUpdate(ctx, in, &body); err != nil {
		return nil, err
	}
	if reflect.ValueOf(body).IsZero() {
		return nil, errNothingToChange
	}
	return h.client.UpdateDashboardWidget(ctx, in.DashboardID, in.WidgetID, body)
}
