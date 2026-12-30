package server

import (
	"context"
	"reflect"
	"slices"
	"strings"

	"github.com/costnative/costnative-cli/internal/costnative"
)

// changedCostAlerts is what the write tools over cost alerts change.
const changedCostAlerts = "cost alerts"

// alertsTools are the tools over cost alerts and their firings.
func (h *handlers) alertsTools() []toolDef {
	return []toolDef{
		{
			name: "list_cost_alerts", title: "List cost alerts", command: "cost-alert list", summary: "List a workspace's cost alerts",
			capability: costnative.APITokenCapabilityViewCosts, page: shortPage,
			description: "List a workspace's cost alerts, or one by its ID; archived ones only when asked.",
			columns:     []string{"name", "id", "status", "type", "severity", "threshold", "currency", "condition", "filter", "savedFilterId", "groupBy", "connectionIds", "channelIds", "isEnabled", "isArchived", "notEvaluatedReason"},
			readsOne:    "cost_alert_id",
			call:        list(h, h.listCostAlerts),
		},
		{
			name: "list_cost_alert_firings", title: "List cost alert firings", command: "cost-alert list-firings", summary: "List when a cost alert fired",
			capability: costnative.APITokenCapabilityViewCosts, page: longPage,
			description: "List a cost alert's firings: when, the threshold, the value that crossed it with its measure, currency and unit, and the status.",
			example:     args{"cost_alert_id": firstOf("list_cost_alerts")},
			columns:     []string{"firedAt", "id", "status", "actualValue", "currency", "unit", "threshold", "comparisonValue", "groupValue", "type", "resolvedAt"},
			call:        list(h, h.listCostAlertFirings),
		},
		{
			name: "preview_cost_alert", title: "Preview cost alert", command: "cost-alert preview", summary: "Replay an unsaved cost alert over past days",
			capability:  costnative.APITokenCapabilityViewCosts,
			alsoNeeds:   ", and viewCostReports (“View cost reports”) for a saved filter",
			description: "Replay an unsaved cost alert, as create_cost_alert takes it, over the last settled days, 45 when day_count is omitted: which days and groups it would fire on and notify, and one day's message as a channel would show it (message_date, else the latest that notifies). It counts effective cost unless cost_basis names another; providersWithoutCostBasis names providers left out. It saves nothing, so it is served while agents may not change objects. A tagCoverage alert and a condition on grossMargin or commitmentCoverage are refused.",
			example:     args{"type": "cost", "threshold_amount": "100", "rolling_days": 1, "comparison_mode": "none", "direction": "increases", "measure": "cost", "day_count": 7},
			call:        tool(h.previewCostAlert),
		},
		{
			name: "create_cost_alert", title: "Create cost alert", command: "cost-alert create", summary: "Create a cost alert", effect: creates, changes: changedCostAlerts,
			capability:  costnative.APITokenCapabilityManageCostAlerts,
			alsoNeeds:   "; the status answers withheld without viewCosts (“View costs”)",
			description: "Create a cost alert, which notifies its channels. It takes one threshold: threshold_amount, threshold_percent or threshold_percentage_points. Type cost needs a condition: rolling_days or period_to_date, comparison_mode, direction and measure, such as period_to_date month, comparison_mode none, direction increases and measure cost for a month passing an amount. An anomaly needs one group_by, and a condition may take one to fire per value. It counts effective cost unless cost_basis names another. To copy an alert, give the values list_cost_alerts reads.",
			call:        tool(h.createCostAlert),
		},
		{
			name: "update_cost_alert", title: "Update cost alert", command: "cost-alert update", summary: "Change, pause, resume, archive or restore a cost alert", effect: updates, changes: changedCostAlerts,
			capability:  costnative.APITokenCapabilityManageCostAlerts,
			description: "Change a cost alert: only the fields given change. Another type needs a threshold with it. is_archived true takes it off the list, its history kept, and false brings it back armed. add_channel_ids and a status not withheld need viewCosts (“View costs”).",
			call:        tool(h.updateCostAlert),
		},
		{
			name: "send_cost_alert_test", title: "Send cost alert test", command: "cost-alert send-test", summary: "Send a cost alert's message as a test", effect: sends, changes: changedCostAlerts,
			capability:  costnative.APITokenCapabilityManageCostAlerts,
			description: "Send a cost alert's message to its channels now, marked a test, with its current figures; it records no firing. An alert with no channel is refused.",
			call:        tool(h.sendCostAlertTest),
		},
		{
			name: "mark_cost_alert_firing_expected", title: "Mark cost alert firing expected", command: "cost-alert mark-firing-expected", summary: "Mark a cost alert's firing as expected", effect: marks, quietsAlerts: true, changes: changedCostAlerts,
			capability:  costnative.APITokenCapabilityManageCostAlerts,
			alsoNeeds:   " and updateCostReport (“Update cost reports”)",
			description: "Mark an open cost alert firing as expected: it is acknowledged, and a note (the reason given, or a default sentence) goes on the saved reports that chart the alert, which the result lists with the note's ID. With expected_until_date the note goes on the whole workspace instead and keeps the alert quiet through that day. A firing already marked is refused.",
			call:        tool(h.markCostAlertFiringExpected),
		},
	}
}

type ListCostAlertsInput struct {
	WorkspaceArg
	CostAlertID     string `json:"cost_alert_id,omitempty" jsonschema:"only this cost alert, whole; the other arguments do not apply"`
	IncludeArchived bool   `json:"include_archived,omitempty" jsonschema:"true lists archived alerts too"`
	PageArg
	LimitArg
}

func (h *handlers) listCostAlerts(ctx context.Context, in ListCostAlertsInput) (Page[costnative.CostAlert], error) {
	if in.CostAlertID != "" {
		return one(h.client.GetCostAlert(ctx, in.CostAlertID))
	}
	ws, err := h.workspace(in.WorkspaceID)
	if err != nil {
		return Page[costnative.CostAlert]{}, err
	}
	return listed(h.client.ListCostAlerts(ctx, costnative.ListCostAlertsParams{
		WorkspaceID: ws, IncludeArchived: flagged(in.IncludeArchived), Page: pageOrFirst(in.Page), Limit: pageLimit(in.Limit, h.itemsPerPage(shortItems), pageSize),
	}))
}

// CostAlertScopeArgs are what an alert watches and how loud it is, as a preview, a create and an update
// take them.
type CostAlertScopeArgs struct {
	ConnectionIDs []string `json:"connection_ids,omitempty" jsonschema:"connections watched, from list_connections; all when a new one names none"`
	FilterArg
	SavedFilterArg
	CostAlertConditionArgs
	GroupBy              []string                     `json:"group_by,omitempty" jsonschema:"one, as serviceName or tag:<key>; watches each value alone"`
	Severity             costnative.CostAlertSeverity `json:"severity,omitempty" jsonschema:"how urgent it is; warning when new"`
	IncludeUnsettledDays *bool                        `json:"include_unsettled_days,omitempty" jsonschema:"also checks yesterday and today"`
	ConsecutiveDays      *int                         `json:"consecutive_days,omitempty" jsonschema:"days in a row over"`
	NewValueDays         *int                         `json:"new_value_days,omitempty" jsonschema:"anomaly: tells values unseen this many days, 7 to 90; 0 stops it"`
	CostBasis            costnative.CostBasis         `json:"cost_basis,omitempty" jsonschema:"which cost counts"`
	UnitCostArgs
}

// CostAlertFloorArgs are what a new alert's change in percent has to reach before it is told.
type CostAlertFloorArgs struct {
	MinAmount string `json:"min_amount,omitempty" jsonschema:"with threshold_percent: the smallest change told"`
	MinSpend  string `json:"min_spend,omitempty" jsonschema:"with threshold_percent: the smallest cost told"`
}

// UpdateCostAlertFloorArgs are CostAlertFloorArgs as an update takes them, which can also take one away.
type UpdateCostAlertFloorArgs struct {
	MinAmount string `json:"min_amount,omitempty" jsonschema:"with threshold_percent: the smallest change told; 0 removes it"`
	MinSpend  string `json:"min_spend,omitempty" jsonschema:"with threshold_percent: the smallest cost told; 0 removes it"`
}

// CostAlertThresholdArgs are the figure that sets an alert off, in one of its three units.
type CostAlertThresholdArgs struct {
	ThresholdAmount           string   `json:"threshold_amount,omitempty" jsonschema:"the level with comparison_mode none, else the change; anomaly: the rise, 0 for any"`
	ThresholdPercent          *float64 `json:"threshold_percent,omitempty" jsonschema:"the change in percent, or the level of tagCoverage, grossMargin or commitmentCoverage"`
	ThresholdPercentagePoints *float64 `json:"threshold_percentage_points,omitempty" jsonschema:"the change of a grossMargin"`
}

var errOneThreshold = refusal("an alert has one threshold: name exactly one of threshold_amount, threshold_percent and threshold_percentage_points")

// threshold is the threshold the arguments name, nil when they name none.
func (a CostAlertThresholdArgs) threshold() (*costnative.CostAlertThresholdRequest, error) {
	request := costnative.CostAlertThresholdRequest{
		Amount: optionalDecimal(a.ThresholdAmount), Percent: a.ThresholdPercent, PercentagePoints: a.ThresholdPercentagePoints,
	}
	named := 0
	for _, unit := range []bool{request.Amount != nil, request.Percent != nil, request.PercentagePoints != nil} {
		if unit {
			named++
		}
	}
	if named > 1 {
		return nil, errOneThreshold
	}
	return given(request), nil
}

type PreviewCostAlertInput struct {
	WorkspaceArg
	Name string                   `json:"name,omitempty" jsonschema:"the alert's name"`
	Type costnative.CostAlertType `json:"type" jsonschema:"what it watches"`
	CostAlertThresholdArgs
	CostAlertFloorArgs
	CostAlertScopeArgs
	DayCount    *int           `json:"day_count,omitempty" jsonschema:"settled days replayed"`
	MessageDate Day            `json:"message_date,omitempty" jsonschema:"the replayed day whose message to show; it must notify"`
	ChannelType MessageChannel `json:"channel_type,omitempty" jsonschema:"the channel type the message is shown for; email when omitted"`
}

func (h *handlers) previewCostAlert(ctx context.Context, in PreviewCostAlertInput) (*costnative.CostAlertPreview, error) {
	ws, err := h.workspace(in.WorkspaceID)
	if err != nil {
		return nil, err
	}
	scope, err := in.request(in.Type, in.CostAlertThresholdArgs, in.CostAlertFloorArgs)
	if err != nil {
		return nil, err
	}
	return h.client.PreviewCostAlert(ctx, costnative.PreviewCostAlertRequest{
		WorkspaceID: ws, Type: scope.Type, Threshold: scope.Threshold, MinAmount: scope.MinAmount, ConnectionIDs: scope.ConnectionIDs, Filter: scope.Filter,
		SavedFilterID: scope.SavedFilterID, DayCount: in.DayCount, Condition: scope.Condition, GroupBy: scope.GroupBy, Severity: scope.Severity,
		IncludeUnsettledDays: scope.IncludeUnsettledDays, ConsecutiveDays: scope.ConsecutiveDays, NewValueDays: scope.NewValueDays, MinSpend: scope.MinSpend, Name: optional(in.Name),
		UnitCost: scope.UnitCost, MessageDate: optionalText(in.MessageDate), ChannelType: optional(costnative.NotificationChannelType(in.ChannelType)), CostBasis: scope.CostBasis,
	})
}

type CostAlertFiringsInput struct {
	CostAlertID string `json:"cost_alert_id" jsonschema:"the cost alert, from list_cost_alerts"`
	PageArg
	LimitArg
}

func (h *handlers) listCostAlertFirings(ctx context.Context, in CostAlertFiringsInput) (Page[costnative.CostAlertFiring], error) {
	return listed(h.client.ListCostAlertFirings(ctx, in.CostAlertID, costnative.ListCostAlertFiringsParams{Page: pageOrFirst(in.Page), Limit: pageLimit(in.Limit, h.itemsPerPage(longItems), pageSize)}))
}

// CostAlertConditionArgs are a condition alert's condition, flat, because the CLI gives each tool
// argument a flag and an object argument has no flag form. Any of them given sends the condition.
type CostAlertConditionArgs struct {
	RollingDays      *int                               `json:"rolling_days,omitempty" jsonschema:"the window's days, instead of period_to_date"`
	PeriodToDate     costnative.CostAlertToDate         `json:"period_to_date,omitempty" jsonschema:"the window is this period so far"`
	DaysOfWeek       []costnative.DayOfWeek             `json:"days_of_week,omitempty" jsonschema:"the days that count; omit for all"`
	ComparisonMode   costnative.CostAlertComparisonMode `json:"comparison_mode,omitempty" jsonschema:"what the window is compared with"`
	ShiftDays        *int                               `json:"shift_days,omitempty" jsonschema:"with shiftDays: days earlier"`
	ComparisonFilter string                             `json:"comparison_filter,omitempty" jsonschema:"with filter: the second filter, CQL"`
	Direction        costnative.ChangeDirection         `json:"direction,omitempty" jsonschema:"which way it moves; with none, increases fires at or above the threshold"`
	Measure          costnative.CostAlertMeasure        `json:"measure,omitempty" jsonschema:"what it measures"`
	UsageUnit        string                             `json:"usage_unit,omitempty" jsonschema:"the unit usage and its threshold are in, such as Tokens"`
}

var errConditionIncomplete = refusal("type cost needs a condition: name comparison_mode, direction and measure, and rolling_days or period_to_date")

// condition is the condition a new alert takes, nil when the call names none of it.
func (c CostAlertConditionArgs) condition() (*costnative.CostAlertConditionRequest, error) {
	if reflect.ValueOf(c).IsZero() {
		return nil, nil
	}
	if c.ComparisonMode == "" || c.Direction == "" || c.Measure == "" {
		return nil, errConditionIncomplete
	}
	return &costnative.CostAlertConditionRequest{
		RollingDays: c.RollingDays, PeriodToDate: optional(c.PeriodToDate), DaysOfWeek: optionalList(c.DaysOfWeek), ComparisonMode: c.ComparisonMode,
		ShiftDays: c.ShiftDays, ComparisonFilter: optional(c.ComparisonFilter), Direction: c.Direction, Measure: c.Measure,
		UsageUnit: optional(c.UsageUnit),
	}, nil
}

// conditionUpdate is what a call changes of a condition, left out when it names none of it. A window is
// rolling days or a period to date, so naming one takes the other away. The API keeps a field left out
// and refuses shiftDays and comparisonFilter beside a comparison that has none, so naming another
// comparison takes away the one it does not use.
func (c CostAlertConditionArgs) conditionUpdate(days costnative.Nullable[[]costnative.DayOfWeek]) costnative.Nullable[costnative.UpdateCostAlertConditionRequest] {
	update := costnative.UpdateCostAlertConditionRequest{
		RollingDays: keepOr(c.RollingDays), PeriodToDate: setOrKeep(c.PeriodToDate), DaysOfWeek: days,
		ComparisonMode: optional(c.ComparisonMode), ShiftDays: keepOr(c.ShiftDays), ComparisonFilter: setOrKeep(c.ComparisonFilter),
		Direction: optional(c.Direction), Measure: optional(c.Measure), UsageUnit: setOrKeep(c.UsageUnit),
	}
	switch {
	case c.RollingDays != nil && c.PeriodToDate == "":
		update.PeriodToDate = costnative.Null[costnative.CostAlertToDate]()
	case c.RollingDays == nil && c.PeriodToDate != "":
		update.RollingDays = costnative.Null[int]()
	}
	if c.ComparisonMode != "" {
		if c.ShiftDays == nil && c.ComparisonMode != costnative.CostAlertComparisonModeShiftDays {
			update.ShiftDays = costnative.Null[int]()
		}
		if c.ComparisonFilter == "" && c.ComparisonMode != costnative.CostAlertComparisonModeFilter {
			update.ComparisonFilter = costnative.Null[string]()
		}
	}
	return keepOr(given(update))
}

// UnitCostArgs are what a condition on unitCost or grossMargin divides by, as a report's unit cost
// takes them.
type UnitCostArgs struct {
	UnitCostBusinessMetricID string    `json:"unit_cost_business_metric_id,omitempty" jsonschema:"a business metric to divide by, from list_business_metrics"`
	UnitCostLabelFilter      []string  `json:"unit_cost_label_filter,omitempty" jsonschema:"only metric values with these labels, such as region=eu"`
	UnitCostScale            UnitScale `json:"unit_cost_scale,omitempty" jsonschema:"how many units the cost is for, else 1"`
}

var (
	errUnitCostLabel  = refusal("unit_cost_label_filter holds label=value pairs, such as region=eu")
	errUnitCostMetric = refusal("unit_cost_label_filter and unit_cost_scale belong to a business metric: name it in unit_cost_business_metric_id with them")
)

// labelFilter is the label filter unit_cost_label_filter names: one condition per label column, in the
// order first named, its values each once.
func (u UnitCostArgs) labelFilter() ([]costnative.UnitCostLabelConditionRequest, error) {
	var filter []costnative.UnitCostLabelConditionRequest
	at := map[string]int{}
	for _, pair := range u.UnitCostLabelFilter {
		key, value, ok := strings.Cut(pair, "=")
		key, value = strings.TrimSpace(key), strings.TrimSpace(value)
		if !ok || key == "" || value == "" {
			return nil, errUnitCostLabel
		}
		i, seen := at[key]
		if !seen {
			i = len(filter)
			at[key] = i
			filter = append(filter, costnative.UnitCostLabelConditionRequest{Key: key})
		}
		if !slices.Contains(filter[i].Values, value) {
			filter[i].Values = append(filter[i].Values, value)
		}
	}
	return filter, nil
}

// unitCost is what a new alert divides by, nil when the call names no part of it.
func (u UnitCostArgs) unitCost() (*costnative.CostAlertUnitCostRequest, error) {
	labels, err := u.labelFilter()
	if err != nil {
		return nil, err
	}
	if u.UnitCostBusinessMetricID == "" {
		if labels != nil || u.UnitCostScale != 0 {
			return nil, errUnitCostMetric
		}
		return nil, nil
	}
	return &costnative.CostAlertUnitCostRequest{
		BusinessMetricID: u.UnitCostBusinessMetricID, LabelFilter: optionalList(labels), Scale: optionalInt(u.UnitCostScale),
	}, nil
}

// unitCostUpdate is what a call changes of an alert's unit cost, left out when it names no part of it.
func (u UnitCostArgs) unitCostUpdate() (costnative.Nullable[costnative.UpdateCostAlertUnitCostRequest], error) {
	labels, err := u.labelFilter()
	if err != nil {
		return costnative.Nullable[costnative.UpdateCostAlertUnitCostRequest]{}, err
	}
	return keepOr(given(costnative.UpdateCostAlertUnitCostRequest{
		BusinessMetricID: optional(u.UnitCostBusinessMetricID), LabelFilter: listOrKeep(labels), Scale: optionalInt(u.UnitCostScale),
	})), nil
}

// request are the fields of a new alert, or of a preview of one, that the arguments name.
func (a CostAlertScopeArgs) request(kind costnative.CostAlertType, figure CostAlertThresholdArgs, floor CostAlertFloorArgs) (costnative.CreateCostAlertRequest, error) {
	threshold, err := figure.threshold()
	if err != nil {
		return costnative.CreateCostAlertRequest{}, err
	}
	if threshold == nil {
		return costnative.CreateCostAlertRequest{}, errOneThreshold
	}
	unitCost, err := a.unitCost()
	if err != nil {
		return costnative.CreateCostAlertRequest{}, err
	}
	condition, err := a.condition()
	if err != nil {
		return costnative.CreateCostAlertRequest{}, err
	}
	if kind == costnative.CostAlertTypeCost && condition == nil {
		return costnative.CreateCostAlertRequest{}, errConditionIncomplete
	}
	return costnative.CreateCostAlertRequest{
		Type: kind, Threshold: *threshold, UnitCost: unitCost, MinAmount: optionalDecimal(floor.MinAmount), ConnectionIDs: optionalList(a.ConnectionIDs),
		Filter: optional(a.Filter), SavedFilterID: optional(a.SavedFilterID), Condition: condition, GroupBy: optionalList(groupingList(a.GroupBy)), Severity: optional(a.Severity),
		IncludeUnsettledDays: a.IncludeUnsettledDays, ConsecutiveDays: a.ConsecutiveDays, NewValueDays: a.NewValueDays, MinSpend: optionalDecimal(floor.MinSpend), CostBasis: optional(a.CostBasis),
	}, nil
}

// AlertBlockArg is one breakdown of an alert's message. A changes block's direction, layout and
// thresholds take the API's defaults, which keeps the two alert tools within their size budget.
type AlertBlockArg struct {
	Type    costnative.CostAlertMessageBlockType `json:"type" jsonschema:"what the section holds"`
	GroupBy []string                             `json:"group_by" jsonschema:"1 to 3 groupings"`
	Limit   *int                                 `json:"limit,omitempty" jsonschema:"5 to 20 rows"`
}

func alertBlocks(blocks []AlertBlockArg) []costnative.CostAlertMessageBlockRequest {
	if blocks == nil {
		return nil
	}
	return mapped(blocks, func(b AlertBlockArg) costnative.CostAlertMessageBlockRequest {
		return costnative.CostAlertMessageBlockRequest{Type: b.Type, GroupBy: mapped(b.GroupBy, grouping), Limit: b.Limit}
	})
}

// CostAlertDeliveryArgs are how often an alert is checked and what its message tells.
type CostAlertDeliveryArgs struct {
	EvaluationIntervalMinutes *int            `json:"evaluation_interval_minutes,omitempty" jsonschema:"minutes between two checks, 15 to 1440; 60 when new"`
	NotifyOnRecovery          *bool           `json:"notify_on_recovery,omitempty" jsonschema:"tells when it is over"`
	Blocks                    []AlertBlockArg `json:"blocks,omitempty" jsonschema:"its message's breakdowns, up to 3"`
}

type CreateCostAlertInput struct {
	WorkspaceArg
	Name string                   `json:"name" jsonschema:"the alert's name"`
	Type costnative.CostAlertType `json:"type" jsonschema:"what it watches"`
	CostAlertThresholdArgs
	ChannelIDs []string `json:"channel_ids,omitempty" jsonschema:"the channels it notifies, from list_notification_channels"`
	CostAlertFloorArgs
	CostAlertScopeArgs
	CostAlertDeliveryArgs
}

func (h *handlers) createCostAlert(ctx context.Context, in CreateCostAlertInput) (*costnative.CostAlert, error) {
	ws, err := h.workspace(in.WorkspaceID)
	if err != nil {
		return nil, err
	}
	body, err := in.request(in.Type, in.CostAlertThresholdArgs, in.CostAlertFloorArgs)
	if err != nil {
		return nil, err
	}
	body.WorkspaceID, body.Name = ws, in.Name
	body.ChannelIDs, body.EvaluationIntervalMinutes = optionalList(in.ChannelIDs), in.EvaluationIntervalMinutes
	body.NotifyOnRecovery, body.Blocks = in.NotifyOnRecovery, optionalList(alertBlocks(in.Blocks))
	return h.client.CreateCostAlert(ctx, body)
}

// amountOrNone is an amount above 0 as a field of an update: an amount of 0 takes it away, as the API
// refuses it as a value.
func amountOrNone(raw string) costnative.Nullable[costnative.Decimal] {
	amount := costnative.Decimal(raw)
	if r, err := amount.Rat(); raw != "" && err == nil && r.Sign() == 0 {
		return costnative.Null[costnative.Decimal]()
	}
	return setOrKeep(amount)
}

type UpdateCostAlertInput struct {
	CostAlertID string                   `json:"cost_alert_id" jsonschema:"the cost alert, from list_cost_alerts"`
	Name        string                   `json:"name,omitempty" jsonschema:"the alert's name"`
	Type        costnative.CostAlertType `json:"type,omitempty" jsonschema:"what it watches"`
	CostAlertThresholdArgs
	AddChannelIDs []string `json:"add_channel_ids,omitempty" jsonschema:"channels to add beside its own"`
	UpdateCostAlertFloorArgs
	CostAlertScopeArgs
	CostAlertDeliveryArgs
	IsEnabled  *bool        `json:"is_enabled,omitempty" jsonschema:"false pauses it, true resumes it"`
	ResumesAt  Instant      `json:"resumes_at,omitempty" jsonschema:"when its pause ends, at most 7 days ahead"`
	IsArchived *bool        `json:"is_archived,omitempty" jsonschema:"whether it is archived"`
	Clear      []AlertClear `json:"clear,omitempty" jsonschema:"what to take away"`
}

func (h *handlers) updateCostAlert(ctx context.Context, in UpdateCostAlertInput) (*costnative.CostAlert, error) {
	groupBy, err := setClearOrKeepList(groupingList(in.GroupBy), in.Clear, clearAlertGroupBy)
	if err != nil {
		return nil, err
	}
	threshold, err := in.threshold()
	if err != nil {
		return nil, err
	}
	unitCost, err := in.unitCostUpdate()
	if err != nil {
		return nil, err
	}
	resumesAt, err := parsedInstant("resumes_at", in.ResumesAt)
	if err != nil {
		return nil, err
	}
	blocks, err := setClearOrKeepList(alertBlocks(in.Blocks), in.Clear, clearAlertBlocks)
	if err != nil {
		return nil, err
	}
	filter, err := setClearOrKeep(in.Filter, in.Clear, clearAlertFilter)
	if err != nil {
		return nil, err
	}
	savedFilter, err := setClearOrKeep(in.SavedFilterID, in.Clear, clearAlertSavedFilter)
	if err != nil {
		return nil, err
	}
	days, err := setClearOrNull(in.DaysOfWeek, in.Clear, clearAlertDaysOfWeek)
	if err != nil {
		return nil, err
	}
	body := costnative.UpdateCostAlertRequest{
		Name: optional(in.Name), Type: optional(in.Type), Threshold: threshold, MinAmount: amountOrNone(in.MinAmount), MinSpend: amountOrNone(in.MinSpend),
		ConnectionIDs: listOrKeep(in.ConnectionIDs), Filter: filter, SavedFilterID: savedFilter,
		EvaluationIntervalMinutes: in.EvaluationIntervalMinutes, Condition: in.conditionUpdate(days), GroupBy: groupBy,
		Severity: optional(in.Severity), IncludeUnsettledDays: in.IncludeUnsettledDays, NotifyOnRecovery: in.NotifyOnRecovery, ConsecutiveDays: in.ConsecutiveDays,
		NewValueDays: keepOr(in.NewValueDays), CostBasis: setOrKeep(in.CostBasis), UnitCost: unitCost, Blocks: blocks,
		IsEnabled: in.IsEnabled, ResumesAt: keepOr(resumesAt), IsArchived: in.IsArchived,
	}
	if in.NewValueDays != nil && *in.NewValueDays == 0 {
		body.NewValueDays = costnative.Null[int]()
	}
	if reflect.ValueOf(body).IsZero() && len(in.AddChannelIDs) == 0 {
		return nil, errNothingToChange
	}
	var opts []costnative.RequestOption
	if len(in.AddChannelIDs) > 0 {
		// The API replaces an alert's channels with the list an update sends, so the list goes with
		// every channel the alert holds: one the call does not name is never removed.
		current, err := h.client.GetCostAlert(ctx, in.CostAlertID)
		if err != nil {
			return nil, err
		}
		body.ChannelIDs = optionalList(withoutRepeats(current.ChannelIDs, in.AddChannelIDs))
		opts = append(opts, costnative.IfMatch(current.ETag))
	}
	return h.client.UpdateCostAlert(ctx, in.CostAlertID, body, opts...)
}

type CostAlertInput struct {
	CostAlertID string `json:"cost_alert_id" jsonschema:"the cost alert, from list_cost_alerts"`
}

// alertTestSent is what send_cost_alert_test answers: a test leaves no object behind.
const alertTestSent = "testSent"

func (h *handlers) sendCostAlertTest(ctx context.Context, in CostAlertInput) (Changed, error) {
	return Changed{ID: in.CostAlertID, Status: alertTestSent}, h.client.SendCostAlertTest(ctx, in.CostAlertID)
}

type MarkCostAlertFiringExpectedInput struct {
	CostAlertID       string `json:"cost_alert_id" jsonschema:"the cost alert, from list_cost_alerts"`
	CostAlertFiringID string `json:"cost_alert_firing_id" jsonschema:"the alert firing, an alrt_evt_ id, from list_cost_alert_firings"`
	Note              string `json:"note,omitempty" jsonschema:"why it was expected, up to 1000 characters"`
	ExpectedUntilDate Day    `json:"expected_until_date,omitempty" jsonschema:"the last day it is expected, from today and at most 90 days after the day the firing measured"`
}

func (h *handlers) markCostAlertFiringExpected(ctx context.Context, in MarkCostAlertFiringExpectedInput) (*costnative.CostAlertFiringMarkedExpected, error) {
	return h.client.MarkCostAlertFiringExpected(ctx, in.CostAlertID, in.CostAlertFiringID, costnative.MarkCostAlertFiringExpectedRequest{
		Note: optional(in.Note), ExpectedUntilDate: optionalText(in.ExpectedUntilDate),
	})
}
