package server

import (
	"github.com/costnative/costnative-cli/internal/costnative"
)

// The shapes below are the arguments many tools take, each worded once. A tool's input embeds the
// shape for any field it holds, and jsonschema-go flattens an embedded struct's fields into the
// tool's input schema as encoding/json reads them, so the argument names do not change. Every tool
// still carries its own copy of the wording in tools/list, which an assistant loads into every
// conversation: a shared wording is shorter than the tailored ones it replaced, and a tool that needs
// to say more says it in its description.
//
// Whether an argument is required is the omitempty of its JSON tag, which a struct tag cannot take
// from elsewhere, so Dates and RequiredDates spell the same wording twice.

// WorkspaceArg is the workspace a list, a create or a report over costs is for. A tool about one object
// takes the object's id alone, which names its workspace.
type WorkspaceArg struct {
	WorkspaceID string `json:"workspace_id,omitempty" jsonschema:"default: a workspace token's own"`
}

// Dates is an optional range of days.
type Dates struct {
	StartDate Day `json:"start_date,omitempty" jsonschema:"first day"`
	EndDate   Day `json:"end_date,omitempty" jsonschema:"last day, inclusive"`
}

// RequiredDates is a range of days a tool cannot read without.
type RequiredDates struct {
	StartDate Day `json:"start_date" jsonschema:"first day"`
	EndDate   Day `json:"end_date" jsonschema:"last day, inclusive"`
}

// WindowArg is a window costs are read over, named by date_range, or custom between its dates.
type WindowArg struct {
	DateRange costnative.DateRange `json:"date_range,omitempty" jsonschema:"a named window, or give start_date and end_date"`
	Dates
}

// PreviewWindowArg is the window an unsaved report is read over, which its workspace has a default for.
type PreviewWindowArg struct {
	DateRange costnative.DateRange `json:"date_range,omitempty" jsonschema:"the workspace's default window when omitted; custom takes start_date and end_date"`
	Dates
}

// SavedWindowArg is the window an object is saved with, named by date_range, or custom between its
// dates.
type SavedWindowArg struct {
	DateRange costnative.DateRange `json:"date_range,omitempty" jsonschema:"custom takes start_date and end_date"`
	Dates
}

// FilterArg is the cost filter a tool narrows its costs by.
type FilterArg struct {
	Filter string `json:"filter,omitempty" jsonschema:"a cost filter (CQL), such as costs.provider = 'aws'"`
}

// SavedFilterArg is the saved filter a report, an alert, a dashboard or a folder is read through on top
// of its own filter.
type SavedFilterArg struct {
	SavedFilterID string `json:"saved_filter_id,omitempty" jsonschema:"from list_saved_filters, on top of filter"`
}

// GroupingArgs are the slots a tool breaks costs down by.
type GroupingArgs struct {
	GroupBy []string `json:"group_by,omitempty" jsonschema:"up to four, outermost first, such as serviceName, provider, region, subAccount or tag:<key>"`
}

// CostBasisArg is which cost a read counts.
type CostBasisArg struct {
	CostBasis costnative.CostBasis `json:"cost_basis,omitempty" jsonschema:"which cost counts; the workspace's report default when omitted"`
}

// ChangeBasisArg is which cost a read counts that knows only two of them.
type ChangeBasisArg struct {
	CostBasis BilledOrEffective `json:"cost_basis,omitempty" jsonschema:"which cost counts; the workspace's report default when omitted"`
}

// PageArg is the page of a listing a tool reads.
type PageArg struct {
	Page int `json:"page,omitempty" jsonschema:"from 1"`
}

// LimitArg is how many items of a listing a tool reads at once.
type LimitArg struct {
	Limit int `json:"limit,omitempty" jsonschema:"items per page; for nextPage the same, or nextLimit when given"`
}
