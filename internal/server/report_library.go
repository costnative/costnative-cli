package server

import (
	"context"
	"reflect"

	"github.com/costnative/costnative-cli/internal/costnative"
)

// reportLibraryTools are the tools over what saved reports are read through and filed in: saved filters, folders and calculations.
func (h *handlers) reportLibraryTools() []toolDef {
	return []toolDef{
		{
			name: "list_saved_filters", title: "List saved filters", command: "saved-filter list", summary: "List a workspace's saved cost filters",
			capability: costnative.APITokenCapabilityViewCostReports, page: shortPage,
			description: "List a workspace's saved cost filters, each as text in filterQuery.",
			columns:     []string{"name", "id", "filterQuery"},
			readsOne:    "saved_filter_id",
			call:        list(h, h.listSavedFilters),
		},
		{
			name: "create_saved_filter", title: "Create saved filter", command: "saved-filter create", summary: "Save a cost filter for reports to share", effect: creates, changes: "saved filters",
			capability:  costnative.APITokenCapabilityCreateSavedFilter,
			description: "Save a filter in a workspace, its name and filter, which reports, alerts, dashboards and folders then share by its ID, and return it as stored. It never becomes the workspace's default.",
			call:        tool(h.createSavedFilter),
		},
		{
			name: "update_saved_filter", title: "Update saved filter", command: "saved-filter update", summary: "Change a saved cost filter", effect: updates, changes: "saved filters",
			capability:  costnative.APITokenCapabilityUpdateSavedFilter,
			description: "Change a saved filter's name or filter. Only the fields given change, and every report, alert, dashboard and folder read through the filter changes with it.",
			call:        tool(h.updateSavedFilter),
		},
		{
			name: "create_folder", title: "Create folder", command: "folder create", summary: "Create a folder for cost reports", effect: creates, changes: "folders",
			capability:  costnative.APITokenCapabilityCreateFolder,
			description: "Create a folder for a workspace's cost reports, at the top level or inside parent_folder_id, and return it as stored; create_cost_report and update_cost_report file reports in it by folder_id.",
			call:        tool(h.createFolder),
		},
		{
			name: "update_folder", title: "Update folder", command: "folder update", summary: "Rename, move or filter a folder", effect: updates, changes: "folders",
			capability:  costnative.APITokenCapabilityUpdateFolder,
			description: "Rename a folder, move it into parent_folder_id with its reports and subfolders, or read every report in it and below it through a saved filter of its workspace, on top of each report's own filter. clear moves it to the top level (parent_folder_id) or detaches the saved filter (saved_filter_id), which itself stays. Only the fields given change.",
			call:        tool(h.updateFolder),
		},
		{
			name: "list_calculations", title: "List calculations", command: "calculation list", summary: "List a workspace's calculations",
			capability: costnative.APITokenCapabilityViewCostReports, page: longPage,
			description: "List a workspace's calculations, figures such as a cache hit rate that get_calculation_data reads over a saved report: each one's inputs, formula, display and scale.",
			columns:     []string{"name", "id", "display", "scale", "formula", "description"},
			readsOne:    "calculation_id",
			call:        list(h, h.listCalculations),
		},
		{
			name: "get_calculation_data", title: "Get calculation data", command: "cost-report get-calculation-data", summary: "Read a calculation over a saved report",
			capability:  costnative.APITokenCapabilityViewCosts,
			alsoNeeds:   " and viewCostReports (“View cost reports”)",
			description: "Read a calculation over a saved report's rows, in its window and bin: the total over the window, never an average of the series, and previousTotal and comparedTotal when the report compares. On a grouped report groups gives each breakdown row's own figure, such as one per model. Figures are already multiplied by scale, and a percent one is in percent (75 is 75%). A figure with no reading is null, never 0; problem says why when none has one.",
			example:     args{"cost_report_id": firstOf("list_cost_reports"), "calculation_id": firstOf("list_calculations")},
			call:        tool(h.getCalculationData),
		},
	}
}

type ListSavedFiltersInput struct {
	WorkspaceArg
	SavedFilterID string `json:"saved_filter_id,omitempty" jsonschema:"only this saved filter, whole; the other arguments do not apply"`
	ListInput
}

func (h *handlers) listSavedFilters(ctx context.Context, in ListSavedFiltersInput) (Page[costnative.SavedFilter], error) {
	if in.SavedFilterID != "" {
		return one(h.client.GetSavedFilter(ctx, in.SavedFilterID))
	}
	ws, err := h.workspace(in.WorkspaceID)
	if err != nil {
		return Page[costnative.SavedFilter]{}, err
	}
	return listed(h.client.ListSavedFilters(ctx, costnative.ListSavedFiltersParams{WorkspaceID: ws, Page: pageOrFirst(in.Page), Limit: pageLimit(in.Limit, h.itemsPerPage(shortItems), pageSize)}))
}

type ListCalculationsInput struct {
	WorkspaceArg
	CalculationID string `json:"calculation_id,omitempty" jsonschema:"only this calculation, whole; the other arguments do not apply"`
	ListInput
}

func (h *handlers) listCalculations(ctx context.Context, in ListCalculationsInput) (Page[costnative.Calculation], error) {
	if in.CalculationID != "" {
		return one(h.client.GetCalculation(ctx, in.CalculationID))
	}
	ws, err := h.workspace(in.WorkspaceID)
	if err != nil {
		return Page[costnative.Calculation]{}, err
	}
	return listed(h.client.ListCalculations(ctx, costnative.ListCalculationsParams{WorkspaceID: ws, Page: pageOrFirst(in.Page), Limit: pageLimit(in.Limit, h.itemsPerPage(longItems), pageSize)}))
}

type CalculationDataInput struct {
	CostReportArg
	CalculationID string `json:"calculation_id" jsonschema:"as list_calculations names it"`
}

func (h *handlers) getCalculationData(ctx context.Context, in CalculationDataInput) (*costnative.CalculationData, error) {
	return h.client.GetCalculationData(ctx, in.CostReportID, in.CalculationID)
}

type CreateSavedFilterInput struct {
	WorkspaceArg
	Name   string `json:"name" jsonschema:"the filter's name"`
	Filter string `json:"filter" jsonschema:"a cost filter (CQL), such as costs.provider = 'aws'"`
}

func (h *handlers) createSavedFilter(ctx context.Context, in CreateSavedFilterInput) (*costnative.SavedFilter, error) {
	ws, err := h.workspace(in.WorkspaceID)
	if err != nil {
		return nil, err
	}
	return h.client.CreateSavedFilter(ctx, costnative.CreateSavedFilterRequest{WorkspaceID: ws, Name: in.Name, Filter: in.Filter})
}

type UpdateSavedFilterInput struct {
	SavedFilterID string `json:"saved_filter_id" jsonschema:"the saved filter to change, as list_saved_filters names it"`
	Name          string `json:"name,omitempty" jsonschema:"its new name"`
	FilterArg
}

func (h *handlers) updateSavedFilter(ctx context.Context, in UpdateSavedFilterInput) (*costnative.SavedFilter, error) {
	body := costnative.UpdateSavedFilterRequest{Name: optional(in.Name), Filter: optional(in.Filter)}
	if reflect.ValueOf(body).IsZero() {
		return nil, errNothingToChange
	}
	return h.client.UpdateSavedFilter(ctx, in.SavedFilterID, body)
}

type CreateFolderInput struct {
	WorkspaceArg
	Name           string `json:"name" jsonschema:"the folder's name"`
	ParentFolderID string `json:"parent_folder_id,omitempty" jsonschema:"the folder it goes in, from search_saved_objects"`
}

func (h *handlers) createFolder(ctx context.Context, in CreateFolderInput) (*costnative.Folder, error) {
	ws, err := h.workspace(in.WorkspaceID)
	if err != nil {
		return nil, err
	}
	return h.client.CreateFolder(ctx, costnative.CreateFolderRequest{WorkspaceID: ws, Name: in.Name, ParentFolderID: optional(in.ParentFolderID)})
}

type UpdateFolderInput struct {
	FolderID       string `json:"folder_id" jsonschema:"the folder to change, as search_saved_objects names it"`
	Name           string `json:"name,omitempty" jsonschema:"its new name"`
	ParentFolderID string `json:"parent_folder_id,omitempty" jsonschema:"the folder it goes in, from search_saved_objects"`
	SavedFilterArg
	Clear []FolderClear `json:"clear,omitempty" jsonschema:"what to take away"`
}

func (h *handlers) updateFolder(ctx context.Context, in UpdateFolderInput) (*costnative.Folder, error) {
	parent, err := setClearOrKeep(in.ParentFolderID, in.Clear, clearFolderParent)
	if err != nil {
		return nil, err
	}
	filter, err := setClearOrKeep(in.SavedFilterID, in.Clear, clearFolderSavedFilter)
	if err != nil {
		return nil, err
	}
	body := costnative.UpdateFolderRequest{Name: optional(in.Name), ParentFolderID: parent, SavedFilterID: filter}
	if reflect.ValueOf(body).IsZero() {
		return nil, errNothingToChange
	}
	return h.client.UpdateFolder(ctx, in.FolderID, body)
}
