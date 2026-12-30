package server

import (
	"context"
	"reflect"
	"strings"
	"time"

	"github.com/costnative/costnative-cli/internal/costnative"
)

// notesTools are the tools over notes on a day and what happened on it.
func (h *handlers) notesTools() []toolDef {
	return []toolDef{
		{
			name: "list_notes", title: "List notes", command: "note list", summary: "List notes and markers on a workspace's days",
			capability: costnative.APITokenCapabilityViewCostReports, page: longPage,
			description: "List a workspace's notes by date: notes pinned to a day on its cost reports or its whole workspace, and the markers a budget or cost alert leaves as it fires, each with its source, text or firing, reports, tags, link, keys and values. Narrowed by cost report, dates, text, sources, categories and tags; resolved ones only with include_resolved.",
			columns:     []string{"startDate", "id", "source", "text", "sourceName", "category", "thresholdPercent", "thresholdBasis", "endDate", "occurredAt", "isResolved", "isWholeWorkspace", "costReportIds", "tags", "url", "budgetId", "costAlertId"},
			readsOne:    "note_id",
			call:        list(h, h.listNotes),
		},
		{
			name: "create_note", title: "Create note", command: "note create", summary: "Pin a dated note to cost reports", effect: creates, quietsAlerts: true, changes: "notes",
			capability:  costnative.APITokenCapabilityUpdateCostReport,
			description: "Pin a dated note to one to ten of a workspace's saved cost reports, or without cost_report_ids to all of them, as a deploy or an incident is, and return it as stored. It takes start_date or occurred_at, not both. On the whole workspace, end_date keeps the cost alerts and anomalies the note covers quiet through that day, except critical alerts and high or critical anomalies, which needs manageCostAlerts (“Manage cost alerts”) and sight of all the cost it covers too: set it only when the user wants them quiet.",
			call:        tool(h.createNote),
		},
		{
			name: "update_note", title: "Update note", command: "note update", summary: "Change, resolve or reopen a note", effect: updates, changes: "notes",
			capability:  costnative.APITokenCapabilityUpdateCostReport,
			description: "Change a note, as list_notes names it: its date, text, category, last day or the saved reports it stands on, or whether it is resolved, which takes it off the charts. Only the fields given change, and clear takes away its category or its last day (end_date). A note left on the whole workspace with a last day keeps alerts quiet, which needs manageCostAlerts (“Manage cost alerts”) and sight of all the cost it covers too. A note a budget or an alert left takes is_resolved alone.",
			call:        tool(h.updateNote),
		},
		{
			name: "list_change_events", title: "List change events", command: "change-event list", summary: "List deployments and commitment changes",
			capability: costnative.APITokenCapabilityViewCostReports, page: shortPage,
			description: "List what changed in a workspace's connections over UTC days, newest first: GitHub production deployments and merged pull requests, and commitments starting or ending on the bill, each with its type, subject, label, link and time. Read it beside list_notes to explain a cost change.",
			example:     args{"start_date": exampleStart, "end_date": exampleEnd},
			columns:     []string{"occurredAt", "type", "subject", "label", "id", "connectionId", "url"},
			call:        list(h, h.listChangeEvents),
		},
	}
}

type ListNotesInput struct {
	WorkspaceArg
	NoteID       string `json:"note_id,omitempty" jsonschema:"only this note, whole; the other arguments do not apply"`
	CostReportID string `json:"cost_report_id,omitempty" jsonschema:"only the notes standing on this saved report, as list_cost_reports names it"`
	Dates
	IncludeResolved bool                      `json:"include_resolved,omitempty" jsonschema:"true to list resolved notes too; open ones only when omitted"`
	Search          string                    `json:"search,omitempty" jsonschema:"only those whose id, name or text contains this"`
	Sources         []costnative.NoteSource   `json:"sources,omitempty" jsonschema:"what left them"`
	Categories      []costnative.NoteCategory `json:"categories,omitempty" jsonschema:"what they are about"`
	Tags            []string                  `json:"tags,omitempty" jsonschema:"only notes carrying any of these tags"`
	PageArg
	LimitArg
}

func (h *handlers) listNotes(ctx context.Context, in ListNotesInput) (Page[costnative.Note], error) {
	if in.NoteID != "" {
		return one(h.client.GetNote(ctx, in.NoteID))
	}
	ws, err := h.workspace(in.WorkspaceID)
	if err != nil {
		return Page[costnative.Note]{}, err
	}
	return listed(h.client.ListNotes(ctx, costnative.ListNotesParams{
		WorkspaceID: ws, CostReportID: in.CostReportID, StartDate: string(in.StartDate), EndDate: string(in.EndDate),
		IncludeResolved: flagged(in.IncludeResolved), Search: in.Search, Sources: in.Sources, Categories: in.Categories, Tags: in.Tags,
		Page: pageOrFirst(in.Page), Limit: pageLimit(in.Limit, h.itemsPerPage(longItems), pageSize),
	}))
}

type ListChangeEventsInput struct {
	WorkspaceArg
	RequiredDates
	PageArg
	LimitArg
}

func (h *handlers) listChangeEvents(ctx context.Context, in ListChangeEventsInput) (Page[costnative.ChangeEvent], error) {
	ws, err := h.workspace(in.WorkspaceID)
	if err != nil {
		return Page[costnative.ChangeEvent]{}, err
	}
	return listed(h.client.ListChangeEvents(ctx, costnative.ListChangeEventsParams{
		WorkspaceID: ws, StartDate: string(in.StartDate), EndDate: string(in.EndDate), Page: pageOrFirst(in.Page), Limit: pageLimit(in.Limit, h.itemsPerPage(shortItems), pageSize),
	}))
}

// parsedInstant reads an optional instant; nil when the call left it out.
func parsedInstant(argument string, value Instant) (*time.Time, error) {
	if value == "" {
		return nil, nil
	}
	at, err := time.Parse(time.RFC3339, string(value))
	if err != nil {
		return nil, refusef("%s %q is not an RFC 3339 instant such as 2026-11-20T14:30:00Z", argument, value)
	}
	return costnative.Ptr(at.UTC()), nil
}

type CreateNoteInput struct {
	WorkspaceArg
	StartDate     Day                     `json:"start_date,omitempty" jsonschema:"the day the note stands on"`
	Text          string                  `json:"text" jsonschema:"the note, at most 1,000 characters"`
	CostReportIDs []string                `json:"cost_report_ids,omitempty" jsonschema:"the saved reports the note stands on, one to ten, as list_cost_reports names them; every report of the workspace when omitted"`
	Tags          []string                `json:"tags,omitempty" jsonschema:"up to ten tags"`
	URL           string                  `json:"url,omitempty" jsonschema:"an https link, such as the pipeline run"`
	Context       []string                `json:"context,omitempty" jsonschema:"up to ten key=value pairs, such as commit=3f2a9c1"`
	OccurredAt    Instant                 `json:"occurred_at,omitempty" jsonschema:"when it happened, RFC 3339, such as 2026-11-20T14:30:00Z"`
	Filter        string                  `json:"filter,omitempty" jsonschema:"a whole-workspace note's scope, as a filter of in clauses on provider, service, account, tag or virtual tag"`
	Category      costnative.NoteCategory `json:"category,omitempty" jsonschema:"what the note is about"`
	EndDate       Day                     `json:"end_date,omitempty" jsonschema:"last day, inclusive"`
}

func (h *handlers) createNote(ctx context.Context, in CreateNoteInput) (*costnative.Note, error) {
	ws, err := h.workspace(in.WorkspaceID)
	if err != nil {
		return nil, err
	}
	pairs, err := noteContext(in.Context)
	if err != nil {
		return nil, err
	}
	occurredAt, err := parsedInstant("occurred_at", in.OccurredAt)
	if err != nil {
		return nil, err
	}
	return h.client.CreateNote(ctx, costnative.CreateNoteRequest{
		WorkspaceID: ws, StartDate: optionalText(in.StartDate), Text: in.Text, CostReportIDs: optionalList(in.CostReportIDs),
		Tags: optionalList(in.Tags), URL: optional(in.URL), Context: optionalList(pairs),
		OccurredAt: occurredAt, Filter: optional(in.Filter), Category: optional(in.Category), EndDate: optionalText(in.EndDate),
	})
}

// noteContext reads key=value pairs, the one form a command line can repeat, into the
// note's keys and values; the API holds each key and value to its own rules.
func noteContext(pairs []string) ([]costnative.NoteContextEntry, error) {
	var entries []costnative.NoteContextEntry
	for _, pair := range pairs {
		key, value, found := strings.Cut(pair, "=")
		if !found || strings.TrimSpace(key) == "" {
			return nil, refusef("context %q is not key=value", pair)
		}
		entries = append(entries, costnative.NoteContextEntry{Key: strings.TrimSpace(key), Value: strings.TrimSpace(value)})
	}
	return entries, nil
}

type UpdateNoteInput struct {
	NoteID        string                  `json:"note_id" jsonschema:"the note to change, as list_notes names it"`
	StartDate     Day                     `json:"start_date,omitempty" jsonschema:"the day the note stands on"`
	Text          string                  `json:"text,omitempty" jsonschema:"the note, at most 1,000 characters"`
	CostReportIDs []string                `json:"cost_report_ids,omitempty" jsonschema:"the saved reports it stands on instead, from list_cost_reports, one to ten"`
	Category      costnative.NoteCategory `json:"category,omitempty" jsonschema:"what the note is about"`
	EndDate       Day                     `json:"end_date,omitempty" jsonschema:"last day, inclusive"`
	IsResolved    *bool                   `json:"is_resolved,omitempty" jsonschema:"true resolves the note, false reopens it"`
	Clear         []NoteClear             `json:"clear,omitempty" jsonschema:"what to take away"`
}

func (h *handlers) updateNote(ctx context.Context, in UpdateNoteInput) (*costnative.Note, error) {
	category, err := setClearOrKeep(in.Category, in.Clear, clearNoteCategory)
	if err != nil {
		return nil, err
	}
	endDate, err := setClearOrKeep(string(in.EndDate), in.Clear, clearNoteEndDate)
	if err != nil {
		return nil, err
	}
	body := costnative.UpdateNoteRequest{
		StartDate: optionalText(in.StartDate), Text: optional(in.Text), CostReportIDs: listOrKeep(in.CostReportIDs),
		Category: category, EndDate: endDate, IsResolved: in.IsResolved,
	}
	if reflect.ValueOf(body).IsZero() {
		return nil, errNothingToChange
	}
	return h.client.UpdateNote(ctx, in.NoteID, body)
}
