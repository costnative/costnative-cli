package server

import (
	"context"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/costnative/costnative-cli/internal/costnative"
)

// toolDef declares a tool, once: what an assistant is told of it, whom it is served to, and the call
// it makes. The registry, the hints, the capability an assistant and a customer read, the smoke
// tests' calls and testdata/catalog.json, which the documentation's tables are held to, all come from
// it, so nothing about a tool is written a second time.
type toolDef struct {
	name  string
	title string
	// command is the tool on the command line: the resource of its operation's address, in the singular,
	// and the operation's name without it, as create_segment is segment create. A tool with no single
	// operation has a noun and a verb of its own. summary is what it does in one line for a person.
	command string
	summary string
	effect  effect
	scope   scope
	// capability is what the tool's call needs, or NoCapability for one that calls no Public API.
	capability costnative.APITokenCapability
	// needsChangeInvestigation says the organization's plan has to include it too.
	needsChangeInvestigation bool
	// quietsAlerts says a call can acknowledge a firing or hold alerts back, which undoes what is there
	// though the tool only adds.
	quietsAlerts bool
	// changes names the objects a write tool changes, as the server's instructions list them.
	changes string
	// everyWorkspace says a call that names no workspace reads every one the token reaches.
	everyWorkspace bool
	// alsoNeeds continues the sentence that names capability with what a call can need beside it.
	alsoNeeds string
	// page is the size of a listing's page, which the description ends with.
	page pageKind
	// columns are the fields of a list's row a person or an assistant picks one by, the ones to keep first:
	// a table on a terminal, and the short row of a list that reads one object by its ID.
	columns []string
	// readsOne is the argument that reads one object of a list whole.
	readsOne string
	// description is what the tool does, without its page, its capability or what its text is.
	description string
	// ends closes the description of a tool that needs no capability.
	ends func(description string) string
	// example is a call the tool answers: what the smoke tests make. A value may be one of the
	// placeholders below.
	example args
	// unsmoked is why a smoke test leaves the example out.
	unsmoked string
	call     call
	// drawsChart links the view that draws the tool's result.
	drawsChart bool
}

// args are a call's arguments.
type args = map[string]any

// call is a tool's handler, and the types of its arguments and its answer.
type call struct {
	add     func(s *mcp.Server, served *mcp.Tool, t toolDef)
	in, out reflect.Type
}

// tool is the handler as a call.
func tool[In, Out any](handler func(ctx context.Context, in In) (Out, error)) call {
	return call{
		add: func(s *mcp.Server, served *mcp.Tool, t toolDef) {
			mcp.AddTool(s, served, handle(handler, t.effect != reads))
		},
		in: reflect.TypeFor[In](), out: reflect.TypeFor[Out](),
	}
}

// effect is what a tool does to Costnative's objects. Any but reads is a write, which only an
// organization that lets AI agents write is served.
type effect int

const (
	reads   effect = iota // reads and changes nothing
	creates               // adds an object, and another when called again
	updates               // changes or undoes what is there, the same when called again
	marks                 // adds to what is there, the same when called again
	sends                 // sends a message to the channels the customer chose
)

// scope is what a tool's call belongs to, and so which type of token the API takes it from.
type scope bool

const (
	ofWorkspace    scope = false // a workspace token calls it too
	ofOrganization scope = true  // only an organization token calls it
)

// pageKind is how much of a listing one call returns.
type pageKind int

const (
	noPage       pageKind = iota
	shortPage             // shortItems
	longPage              // longItems
	costRowsPage          // defaultCostRows
)

// items is how many items an assistant's page of a list holds when the call names no limit.
func (p pageKind) items() int {
	if p == longPage {
		return longItems
	}
	return shortItems
}

// Placeholders of an example's values, which exampleArgs replaces.
const (
	exampleStart = "{start}" // a week before exampleEnd
	exampleEnd   = "{end}"   // today
	exampleMonth = "{month}" // last month
	firstPrefix  = "{first:"
)

// firstOf is the id of the first item the list tool answers.
func firstOf(listTool string) string { return firstPrefix + listTool + "}" }

// capabilityLabels are what the console calls the capabilities tools need, for a description.
var capabilityLabels = map[costnative.APITokenCapability]string{
	costnative.APITokenCapabilityAcknowledgeAnomaly:      "Acknowledge anomalies",
	costnative.APITokenCapabilityCreateBudget:            "Create budgets",
	costnative.APITokenCapabilityCreateCostReport:        "Create cost reports",
	costnative.APITokenCapabilityCreateDashboard:         "Create dashboards",
	costnative.APITokenCapabilityCreateFolder:            "Create folders",
	costnative.APITokenCapabilityCreateSavedFilter:       "Create saved filters",
	costnative.APITokenCapabilityManageCostAlerts:        "Manage cost alerts",
	costnative.APITokenCapabilityManageBusinessMetrics:   "Manage business metrics",
	costnative.APITokenCapabilityManageCostAllocation:    "Manage cost allocation",
	costnative.APITokenCapabilityManageReportSchedules:   "Manage report schedules",
	costnative.APITokenCapabilityManageSavingsFindings:   "Manage savings",
	costnative.APITokenCapabilityManageTags:              "Manage tags",
	costnative.APITokenCapabilityManageWorkspaceAccess:   "Manage workspace access",
	costnative.APITokenCapabilityRespondToSavingsFinding: "Respond to savings",
	costnative.APITokenCapabilityUpdateBudget:            "Update budgets",
	costnative.APITokenCapabilityUpdateCostReport:        "Update cost reports",
	costnative.APITokenCapabilityUpdateDashboard:         "Update dashboards",
	costnative.APITokenCapabilityUpdateFolder:            "Update folders",
	costnative.APITokenCapabilityUpdateSavedFilter:       "Update saved filters",
	costnative.APITokenCapabilityViewAnomalies:           "View anomalies",
	costnative.APITokenCapabilityViewBudgets:             "View budgets",
	costnative.APITokenCapabilityViewCostAllocation:      "View cost allocation",
	costnative.APITokenCapabilityViewReportSchedules:     "View report schedules",
	costnative.APITokenCapabilityViewCostReports:         "View cost reports",
	costnative.APITokenCapabilityViewCosts:               "View costs",
	costnative.APITokenCapabilityViewDashboards:          "View dashboards",
	costnative.APITokenCapabilityViewUsers:               "View users",
	costnative.APITokenCapabilityViewOrganization:        "View organization",
	costnative.APITokenCapabilityViewConnections:         "View connections",
	costnative.APITokenCapabilityViewSavingsFindings:     "View savings",
	costnative.APITokenCapabilityViewTags:                "View tags",
	costnative.APITokenCapabilityViewWorkspace:           "View workspaces",
}

// needs is the sentence that names what the tool's call needs, empty for one that needs nothing.
func (t toolDef) needs() string {
	if t.capability == NoCapability {
		return ""
	}
	plan := ""
	if t.needsChangeInvestigation {
		plan = "change investigation in the plan and "
	}
	return fmt.Sprintf(" Needs %s%s (“%s”)%s.", plan, t.capability, capabilityLabels[t.capability], t.alsoNeeds)
}

// describe is the description an assistant reads: what the tool does, what it needs, its page's
// size, and what its result's text is. The page's size is here rather than in an argument's schema,
// because it differs between a server and the command line.
func (h *handlers) describe(t toolDef) string {
	text := t.description + t.needs()
	if t.readsOne != "" && !h.fullPages {
		text += fmt.Sprintf(" Rows are short; %s reads one whole.", t.readsOne)
	}
	switch t.page {
	case shortPage, longPage:
		text += fmt.Sprintf(" Returns %d per page, up to %d with limit.", h.itemsPerPage(t.page.items()), pageSize)
	case costRowsPage:
		text += fmt.Sprintf(" Returns %d rows per page when limit is omitted, and at most %d.", h.rowsPerPage(), maxCostRows)
	}
	switch {
	case t.ends != nil:
		return t.ends(text)
	case t.effect != reads:
		return writeText(text)
	}
	return tenantText(text)
}

// annotations are the hints a client reads before it calls the tool. A tool is closed-world, since it
// reaches one organization's Costnative objects or Costnative's own docs, but for one that sends a
// message, which people outside Costnative receive. That a result carries names others wrote is said
// in the description (tenantText), not by that hint, which a client asks before. destructiveHint is
// always sent, since a directory reads an absent one as true.
func (t toolDef) annotations() *mcp.ToolAnnotations {
	destructive, open := t.effect == updates || t.quietsAlerts, t.effect == sends
	return &mcp.ToolAnnotations{
		Title: t.title, ReadOnlyHint: t.effect == reads, DestructiveHint: &destructive,
		IdempotentHint: t.effect == reads || t.effect == updates || t.effect == marks, OpenWorldHint: &open,
	}
}

func (h *handlers) add(s *mcp.Server, t toolDef) {
	served := &mcp.Tool{Name: t.name, Description: h.describe(t), Annotations: t.annotations(), InputSchema: inputSchema(t.call.in)}
	if t.drawsChart {
		served.Meta = mcp.Meta{"ui": map[string]any{"resourceUri": chartViewURI}}
	}
	t.call.add(s, served, t)
}

// tools is the registry, object by object. The docs and skills tools come last: Build serves them
// after the gated tools, to any token served one.
func (h *handlers) tools() []toolDef {
	return slices.Concat(
		h.workspacesTools(),
		h.costsTools(),
		h.costChangesTools(),
		h.anomaliesTools(),
		h.reportsTools(),
		h.reportLibraryTools(),
		h.dashboardsTools(),
		h.schedulesTools(),
		h.notesTools(),
		h.budgetsTools(),
		h.alertsTools(),
		h.savingsTools(),
		h.commitmentsTools(),
		h.workloadsTools(),
		h.allocationTools(),
		h.tagsTools(),
		h.metricsTools(),
		h.organizationTools(),
		h.docsTools(),
		h.skillsTools(),
	)
}

// CatalogEntry names a tool, the capability its call needs, whether it creates or changes
// Costnative objects, which only an organization that lets AI agents write is served, and whether it
// is an organization token's alone.
type CatalogEntry struct {
	Name  string
	Title string
	// Command is the tool on the command line, and Summary what it does in one line for a person.
	Command      string
	Summary      string
	Capability   costnative.APITokenCapability
	Writes       bool
	Organization bool
	// EveryWorkspace says a call that names no workspace reads every one the token reaches, so a front-end
	// that falls back to one would answer part of the cost as the whole. The descriptions say it to a reader.
	EveryWorkspace bool `json:"-"`
	// Example is a call the tool answers, its placeholders unfilled; ExampleArgs fills them.
	Example map[string]any
	// Unsmoked is why a smoke test leaves the example out, empty when it makes the call.
	Unsmoked string
	// Columns are a list's fields for a table, the ones to keep first, and ReadsOne the argument that
	// reads one of its rows whole, empty when none does.
	Columns  []string
	ReadsOne string
}

func (t toolDef) catalogEntry() CatalogEntry {
	return CatalogEntry{Name: t.name, Title: t.title, Command: t.command, Summary: t.summary, Capability: t.capability, Writes: t.effect != reads,
		Organization: t.scope == ofOrganization, EveryWorkspace: t.everyWorkspace, Example: t.example, Unsmoked: t.unsmoked,
		Columns: t.columns, ReadsOne: t.readsOne}
}

// Catalog lists every tool the registry holds with the capability its call needs, in registration
// order, whatever a token carries: what a front-end that builds its own surface from the tools, such
// as the CLI's help, reads without asking the API.
func Catalog() []CatalogEntry {
	h := &handlers{}
	tools := h.tools()
	entries := make([]CatalogEntry, len(tools))
	for i, t := range tools {
		entries[i] = t.catalogEntry()
	}
	return entries
}

// ExampleArgs is the entry's example on the day today. first is asked for the id of the first item a
// list tool answers; an empty one leaves the example without its object, and ExampleArgs false.
func (e CatalogEntry) ExampleArgs(today time.Time, first func(listTool string) string) (map[string]any, bool) {
	filled := make(map[string]any, len(e.Example))
	for name, value := range e.Example {
		text, ok := value.(string)
		if !ok {
			filled[name] = value
			continue
		}
		switch text {
		case exampleStart:
			text = today.AddDate(0, 0, -7).Format(time.DateOnly)
		case exampleEnd:
			text = today.Format(time.DateOnly)
		case exampleMonth:
			text = today.AddDate(0, 0, -today.Day()).Format("2006-01")
		}
		if list, isFirst := strings.CutPrefix(text, firstPrefix); isFirst {
			if text = first(strings.TrimSuffix(list, "}")); text == "" {
				return nil, false
			}
		}
		filled[name] = text
	}
	return filled, true
}
