package server

import (
	"cmp"
	"context"
	"fmt"
	"reflect"
	"strconv"
	"strings"

	"github.com/costnative/costnative-cli/internal/costnative"
)

// budgetsTools are the tools over budgets.
func (h *handlers) budgetsTools() []toolDef {
	return []toolDef{
		{
			name: "list_budgets", title: "List budgets", command: "budget list", summary: "List a workspace's budgets and where they stand",
			capability: costnative.APITokenCapabilityViewBudgets, page: longPage,
			alsoNeeds:   "; the spend and status also need viewCosts (“View costs”), and spendAvailability is restricted without it",
			description: "List a workspace's budgets with their measure, amount, current spend, amount budgeted to date and status (onTrack, atRisk, over, ended), the spend in other currencies it does not count (unconverted), and the date its spend counts from when the plan's history starts inside the period (historyStartDate). The current spend and status leave the unconverted spend out, so a budget can read onTrack while its scope is over. costBasis is the cost a workspace or segment budget counts, null when it counts its report's. A budget whose measure is usage counts a quantity in its usageUnit, not money in its currency.",
			columns:     []string{"name", "id", "status", "currentSpend", "amount", "currency", "usedPercent", "budgetedToDate", "projectedSpend", "spendAvailability", "unconverted", "historyStartDate", "currentPeriod", "measure", "usageUnit", "costReportId", "segmentId", "costBasis"},
			readsOne:    "budget_id",
			call:        list(h, h.listBudgets),
		},
		{
			name: "get_budget_grid", title: "Get budget grid", command: "budget get-grid", summary: "Compare a budget with its spend per period",
			capability:  costnative.APITokenCapabilityViewBudgets,
			alsoNeeds:   "; the actual spend, forecast and variance also need viewCosts (“View costs”)",
			description: "Read a cost budget's grid: for its total, each line (one value of its split, with its owning team) and everything else, per period, the budget, the actual spend through today, the total's forecast with its range, and the variance (actual, else forecast, minus budget). Up to 12 periods, in the live amounts or a saved version's. A usage budget has none.",
			example:     args{"budget_id": firstOf("list_budgets"), "period_count": 2},
			call:        tool(h.getBudgetGrid),
		},
		{
			name: "create_budget", title: "Create budget", command: "budget create", summary: "Create a budget", effect: creates, changes: "budgets",
			capability:  costnative.APITokenCapabilityCreateBudget,
			alsoNeeds:   "; the spend and status in the answer also need viewCosts (“View costs”)",
			description: "Create a budget in a workspace: one amount for each period of a cadence from start_date, over the whole workspace, a saved cost report or an allocation segment, with alert thresholds, 50, 80 and 100 percent when omitted, that notify the given channels. It counts effective cost unless cost_basis names another, which a report's or a usage budget refuses.",
			call:        tool(h.createBudget),
		},
		{
			name: "update_budget", title: "Update budget", command: "budget update", summary: "Change a budget", effect: updates, changes: "budgets",
			capability:  costnative.APITokenCapabilityUpdateBudget,
			alsoNeeds:   "; the spend and status in the answer also need viewCosts (“View costs”)",
			description: "Change a budget: its name, every period's amount, the saved cost report or segment it measures, the cost it counts, more alert thresholds, or a threshold changed in place. Only the fields given change; added or changed thresholds keep every other threshold the budget has, which reads the budget first and needs viewBudgets (“View budgets”) too. A changed threshold starts unfired, so one the spend has already passed notifies again. clear takes away its message note (message_note) or the member its messages name (notify_user_id).",
			call:        tool(h.updateBudget),
		},
	}
}

type ListBudgetsInput struct {
	WorkspaceArg
	BudgetID string `json:"budget_id,omitempty" jsonschema:"only this budget, whole; the other arguments do not apply"`
	ListInput
}

func (h *handlers) listBudgets(ctx context.Context, in ListBudgetsInput) (Page[costnative.Budget], error) {
	if in.BudgetID != "" {
		return one(h.client.GetBudget(ctx, in.BudgetID))
	}
	ws, err := h.workspace(in.WorkspaceID)
	if err != nil {
		return Page[costnative.Budget]{}, err
	}
	return listed(h.client.ListBudgets(ctx, costnative.ListBudgetsParams{WorkspaceID: ws, Page: pageOrFirst(in.Page), Limit: pageLimit(in.Limit, h.itemsPerPage(longItems), pageSize)}))
}

type BudgetGridInput struct {
	BudgetID        string `json:"budget_id" jsonschema:"the budget, from list_budgets"`
	StartDate       Day    `json:"start_date,omitempty" jsonschema:"first day"`
	PeriodCount     int    `json:"period_count,omitempty" jsonschema:"how many periods to show; 12 when omitted"`
	BudgetVersionID string `json:"budget_version_id,omitempty" jsonschema:"a saved version's ID, as list_budgets names it; omitted is the live amounts"`
}

func (h *handlers) getBudgetGrid(ctx context.Context, in BudgetGridInput) (*costnative.BudgetGrid, error) {
	return h.client.GetBudgetGrid(ctx, in.BudgetID, costnative.GetBudgetGridParams{
		StartDate: string(in.StartDate), PeriodCount: optionalInt(in.PeriodCount), BudgetVersionID: in.BudgetVersionID,
	})
}

// threshold is what the API tells a budget's alert thresholds apart by: the percent and the basis.
type threshold struct {
	percent int
	basis   costnative.BudgetAlertBasis
}

// String is a threshold as the tools' arguments write it.
func (t threshold) String() string {
	if t.basis == costnative.BudgetAlertBasisActual {
		return strconv.Itoa(t.percent)
	}
	return strconv.Itoa(t.percent) + ":" + string(t.basis)
}

// request is t as a write sends it, without channels, so the API keeps those a held threshold has.
func (t threshold) request() costnative.BudgetAlertRequest {
	return costnative.BudgetAlertRequest{ThresholdPercent: float64(t.percent), Basis: &t.basis}
}

// defaultThresholds are the ones the API gives a new budget that names none. It gives them no channel, so
// a create that names channels sends them itself.
var defaultThresholds = []threshold{
	{50, costnative.BudgetAlertBasisActual}, {80, costnative.BudgetAlertBasisActual}, {100, costnative.BudgetAlertBasisActual},
}

// thresholds reads budget alert thresholds written as a percent, or percent:basis.
func thresholds(raw []string) ([]threshold, error) {
	out := make([]threshold, 0, len(raw))
	for _, r := range raw {
		percent, basis, _ := strings.Cut(strings.TrimSpace(r), ":")
		n, err := strconv.Atoi(percent)
		if err != nil {
			return nil, refusef("alert threshold %q is not a whole percent, optionally followed by :actual or :forecast", r)
		}
		out = append(out, threshold{n, cmp.Or(costnative.BudgetAlertBasis(basis), costnative.BudgetAlertBasisActual)})
	}
	return out, nil
}

type CreateBudgetInput struct {
	WorkspaceArg
	Name              string                        `json:"name" jsonschema:"the budget's name"`
	Currency          string                        `json:"currency,omitempty" jsonschema:"the budget's ISO 4217 currency, such as USD; the workspace's when omitted; cost no exchange rate converts to it does not count"`
	Amount            string                        `json:"amount" jsonschema:"every period's amount, a decimal, such as 5000 or 1250.50"`
	StartDate         Day                           `json:"start_date,omitempty" jsonschema:"the first period's first day; today when omitted, so give the first of a month for calendar months"`
	IntervalCount     int                           `json:"interval_count,omitempty" jsonschema:"how many interval units a period lasts; 1 when omitted"`
	IntervalUnit      costnative.BudgetIntervalUnit `json:"interval_unit,omitempty" jsonschema:"month when omitted, so a quarter is 3 months"`
	Measure           costnative.BudgetMeasure      `json:"measure,omitempty" jsonschema:"cost when omitted; usage counts usage_unit on cost_report_id's rows"`
	UsageUnit         string                        `json:"usage_unit,omitempty" jsonschema:"the one usage unit a usage budget counts, such as Tokens"`
	CostReportID      string                        `json:"cost_report_id,omitempty" jsonschema:"the saved report whose costs the budget measures, as list_cost_reports names it; the whole workspace when neither it nor segment_id is given"`
	SegmentID         string                        `json:"segment_id,omitempty" jsonschema:"the allocation segment whose costs the budget measures, from list_segments"`
	CostBasis         costnative.CostBasis          `json:"cost_basis,omitempty" jsonschema:"which cost counts"`
	AlertThresholds   []string                      `json:"alert_thresholds,omitempty" jsonschema:"the thresholds that notify, each a whole percent of the period's amount from 1 to 200, held against the spend so far, or followed by :forecast to be held against the forecast for the period's end, which a usage budget refuses, such as 80 or 100:forecast"`
	ChannelIDs        []string                      `json:"channel_ids,omitempty" jsonschema:"the notification channels every threshold notifies, from list_notification_channels"`
	SendWeeklySummary *bool                         `json:"send_weekly_summary,omitempty" jsonschema:"whether its channels are told each Monday where it stands"`
	MessageNote       string                        `json:"message_note,omitempty" jsonschema:"a line its messages add, up to 300 characters"`
	NotifyUserID      string                        `json:"notify_user_id,omitempty" jsonschema:"the member (usr_...) its messages name; ask the user"`
}

func (h *handlers) createBudget(ctx context.Context, in CreateBudgetInput) (*costnative.Budget, error) {
	ws, err := h.workspace(in.WorkspaceID)
	if err != nil {
		return nil, err
	}
	alerts, err := thresholds(in.AlertThresholds)
	if err != nil {
		return nil, err
	}
	body := costnative.CreateBudgetRequest{
		WorkspaceID: ws, Name: in.Name, Currency: optional(in.Currency), Amount: optionalDecimal(in.Amount),
		StartDate: optionalText(in.StartDate), IntervalCount: optionalInt(in.IntervalCount), IntervalUnit: optional(in.IntervalUnit),
		Measure: optional(in.Measure), UsageUnit: optional(in.UsageUnit), CostReportID: optional(in.CostReportID),
		SegmentID: optional(in.SegmentID), CostBasis: optional(in.CostBasis), SendWeeklySummary: in.SendWeeklySummary, MessageNote: optional(in.MessageNote), NotifyUserID: optional(in.NotifyUserID),
	}
	if in.AlertThresholds == nil && in.ChannelIDs != nil {
		alerts = defaultThresholds
	}
	if in.AlertThresholds != nil || in.ChannelIDs != nil {
		body.Alerts = costnative.Ptr(mapped(alerts, func(t threshold) costnative.BudgetAlertRequest {
			request := t.request()
			request.ChannelIDs = optionalList(in.ChannelIDs)
			return request
		}))
	}
	return h.client.CreateBudget(ctx, body)
}

// maxBudgetAlerts is the most alerts the Public API lets a budget hold: each whole percent from 1 to
// 200, against the spend and against the forecast.
const maxBudgetAlerts = 400

type UpdateBudgetInput struct {
	BudgetID              string               `json:"budget_id" jsonschema:"the budget, from list_budgets"`
	Name                  string               `json:"name,omitempty" jsonschema:"the budget's new name"`
	Amount                string               `json:"amount,omitempty" jsonschema:"every period's new amount, a decimal"`
	CostReportID          string               `json:"cost_report_id,omitempty" jsonschema:"move the budget onto this saved report's costs, from list_cost_reports"`
	SegmentID             string               `json:"segment_id,omitempty" jsonschema:"move the budget onto this allocation segment's costs, from list_segments"`
	CostBasis             costnative.CostBasis `json:"cost_basis,omitempty" jsonschema:"which cost counts"`
	AddAlertThresholds    []string             `json:"add_alert_thresholds,omitempty" jsonschema:"thresholds to add beside the budget's own, which all stay, each a whole percent of the period's amount from 1 to 200, held against the spend so far, or followed by :forecast to be held against the forecast for the period's end, which a usage budget refuses, such as 80 or 100:forecast"`
	ChangeAlertThresholds []string             `json:"change_alert_thresholds,omitempty" jsonschema:"thresholds to change in place, each held=new written as add_alert_thresholds writes one, such as 80=90 or 80=90:forecast; the new one keeps the held one's channels"`
	SendWeeklySummary     *bool                `json:"send_weekly_summary,omitempty" jsonschema:"whether its channels are told each Monday where it stands"`
	MessageNote           string               `json:"message_note,omitempty" jsonschema:"a line its messages add, up to 300 characters"`
	NotifyUserID          string               `json:"notify_user_id,omitempty" jsonschema:"the member (usr_...) its messages name; ask the user"`
	Clear                 []BudgetClear        `json:"clear,omitempty" jsonschema:"what to take away"`
}

// thresholdChange is one entry of change_alert_thresholds: the threshold the budget holds and the one
// that takes its place.
type thresholdChange struct{ held, next threshold }

// thresholdChanges reads change_alert_thresholds, refusing an entry that is not held=new, and any
// held or new side named twice or a new side the call also adds, all before the budget is read. Its
// sets keep the cost linear in the entries, as withoutRepeats does.
func thresholdChanges(raw []string, add []threshold) ([]thresholdChange, error) {
	if len(raw) > maxBudgetAlerts {
		return nil, refusef("change_alert_thresholds names %d changes; a budget holds at most %d", len(raw), maxBudgetAlerts)
	}
	added := make(map[threshold]struct{}, len(add))
	for _, a := range add {
		added[a] = struct{}{}
	}
	out := make([]thresholdChange, 0, len(raw))
	helds := make(map[threshold]struct{}, len(raw))
	nexts := make(map[threshold]struct{}, len(raw))
	for _, entry := range raw {
		held, next, ok := strings.Cut(entry, "=")
		if !ok {
			return nil, refusef("change_alert_thresholds entry %q is not held=new, such as 80=90", entry)
		}
		sides, err := thresholds([]string{held, next})
		if err != nil {
			return nil, err
		}
		c := thresholdChange{sides[0], sides[1]}
		if _, twice := helds[c.held]; twice {
			return nil, refusef("change_alert_thresholds changes %s twice", c.held)
		}
		if _, twice := nexts[c.next]; twice {
			return nil, refusef("change_alert_thresholds makes %s twice", c.next)
		}
		if _, adds := added[c.next]; adds {
			return nil, refusef("change_alert_thresholds makes %s, which add_alert_thresholds adds too", c.next)
		}
		helds[c.held], nexts[c.next] = struct{}{}, struct{}{}
		out = append(out, c)
	}
	return out, nil
}

func (h *handlers) updateBudget(ctx context.Context, in UpdateBudgetInput) (*costnative.Budget, error) {
	add, err := thresholds(in.AddAlertThresholds)
	if err != nil {
		return nil, err
	}
	changes, err := thresholdChanges(in.ChangeAlertThresholds, add)
	if err != nil {
		return nil, err
	}
	note, err := setClearOrKeep(in.MessageNote, in.Clear, clearBudgetMessageNote)
	if err != nil {
		return nil, err
	}
	notified, err := setClearOrKeep(in.NotifyUserID, in.Clear, clearBudgetNotifyUser)
	if err != nil {
		return nil, err
	}
	body := costnative.UpdateBudgetRequest{
		Name: optional(in.Name), Amount: setOrKeep(costnative.Decimal(in.Amount)), CostReportID: setOrKeep(in.CostReportID), SegmentID: setOrKeep(in.SegmentID),
		CostBasis: setOrKeep(in.CostBasis), SendWeeklySummary: in.SendWeeklySummary, MessageNote: note, NotifyUserID: notified,
	}
	if reflect.ValueOf(body).IsZero() && len(add) == 0 && len(changes) == 0 {
		return nil, errNothingToChange
	}
	var opts []costnative.RequestOption
	if len(add) > 0 || len(changes) > 0 {
		// The API replaces a budget's thresholds with the list an update sends, so the list goes
		// with every threshold the budget holds: one the call does not name is never removed.
		// The hosted server takes any list its 1 MiB body holds, so a list naming more distinct
		// thresholds than the API's bound, which the merged list could then only exceed, is refused
		// here, before it costs the read. Repeats do not count: the merge sends each threshold once.
		if n := len(withoutRepeats(nil, add)); n > maxBudgetAlerts {
			return nil, refusef("add_alert_thresholds names %d distinct thresholds; a budget holds at most %d", n, maxBudgetAlerts)
		}
		current, err := h.client.GetBudget(ctx, in.BudgetID)
		if err != nil {
			return nil, err
		}
		alerts, err := changedThresholds(current.Alerts, changes, add)
		if err != nil {
			return nil, err
		}
		body.Alerts = &alerts
		opts = append(opts, costnative.IfMatch(current.ETag))
	}
	return h.client.UpdateBudget(ctx, in.BudgetID, body, opts...)
}

// changedThresholds is held as an update sends it back, each change in its held threshold's place and
// add after them. The API matches thresholds on percent and basis, so a changed one is new to it and
// would take the channels the others share, or none: it goes with the held one's channels, an
// empty list included, and every other threshold goes without, so the API keeps its own. A held side
// the budget does not hold, or a new side it already holds, is refused before any write.
func changedThresholds(held []costnative.BudgetAlert, changes []thresholdChange, add []threshold) ([]costnative.BudgetAlertRequest, error) {
	at := make(map[threshold]int, len(held))
	for i, a := range held {
		at[threshold{int(a.ThresholdPercent), costnative.BudgetAlertBasis(a.Basis)}] = i
	}
	kept := make([]threshold, len(held))
	for t, i := range at {
		kept[i] = t
	}
	alerts := mapped(kept, threshold.request)
	for _, c := range changes {
		i, holds := at[c.held]
		if !holds {
			return nil, fmt.Errorf("change_alert_thresholds changes %s, which the budget does not hold", c.held)
		}
		if _, holds := at[c.next]; holds {
			return nil, fmt.Errorf("change_alert_thresholds makes %s, which the budget already holds", c.next)
		}
		alerts[i] = c.next.request()
		alerts[i].ChannelIDs = costnative.Ptr(orEmpty(held[i].ChannelIDs))
	}
	for _, t := range withoutRepeats(kept, add)[len(kept):] {
		alerts = append(alerts, t.request())
	}
	return alerts, nil
}
