package server

import (
	"context"
	"reflect"
	"time"

	"github.com/costnative/costnative-cli/internal/costnative"
)

// scheduleChanges is what the tools that write report schedules change.
const scheduleChanges = "report schedules and their sends"

// schedulesTools are the tools over report schedules and the channels they go to.
func (h *handlers) schedulesTools() []toolDef {
	return []toolDef{
		{
			name: "list_report_schedules", title: "List report schedules", command: "report-schedule list", summary: "List a workspace's report schedules",
			capability: costnative.APITokenCapabilityViewReportSchedules, page: longPage,
			description: "List a workspace's report schedules of cost reports and dashboards, or one report's or one dashboard's: what each delivers, its schedule and its channels.",
			columns:     []string{"name", "id", "frequency", "nextScheduledAt", "isEnabled", "channelIds", "costReportId", "dashboardId", "timeZone", "deliveryHour", "dayOfWeek", "dayOfMonth", "weekOfMonth", "lastSentAt"},
			readsOne:    "report_schedule_id",
			call:        list(h, h.listReportSchedules),
		},
		{
			name: "list_report_schedule_runs", title: "List report schedule runs", command: "report-schedule list-runs", summary: "List what a report schedule delivered",
			capability: costnative.APITokenCapabilityViewReportSchedules, page: longPage,
			description: "List a report schedule's deliveries of the last 30 days, newest first: scheduledAt, isRequested for a send now, and each channel's status and attempts. With run_id it answers that run alone, with the message it sent, as a channel type shows it, with the figures it carried, which also needs viewCosts (“View costs”).",
			example:     args{"report_schedule_id": firstOf("list_report_schedules")},
			columns:     []string{"scheduledAt", "id", "isRequested", "deliveries"},
			readsOne:    "run_id",
			call:        list(h, h.listReportScheduleRuns),
		},
		{
			name: "preview_report_schedule", title: "Preview report schedule", command: "report-schedule preview", summary: "Show the message a report schedule would send",
			capability:  costnative.APITokenCapabilityViewReportSchedules,
			alsoNeeds:   ", viewCosts (“View costs”) and viewCostReports (“View cost reports”)",
			description: "Show what an unsaved schedule of a cost report would send now, with today's figures, as an email, Slack or Teams channel shows it: its subject, headline figures and sections in order, the blocks given or the fixed body. It saves and sends nothing, so it is served while agents may not change objects.",
			example:     args{"cost_report_id": firstOf("list_cost_reports"), "frequency": "weekly"},
			call:        tool(h.previewReportSchedule),
		},
		{
			name: "create_report_schedule", title: "Create report schedule", command: "report-schedule create", summary: "Schedule a report's or dashboard's delivery", effect: creates, changes: scheduleChanges,
			capability:  costnative.APITokenCapabilityManageReportSchedules,
			description: "Schedule the delivery of a saved cost report or of a dashboard, exactly one of the two, to existing channels, as list_notification_channels names them: daily, on weekdays, weekly, monthly or only on demand, at an hour of a time zone, with its day and the blocks a report's message holds.",
			call:        tool(h.createReportSchedule),
		},
		{
			name: "update_report_schedule", title: "Update report schedule", command: "report-schedule update", summary: "Change, pause or resume a report schedule", effect: updates, changes: scheduleChanges,
			capability:  costnative.APITokenCapabilityManageReportSchedules,
			description: "Change a report schedule, as list_report_schedules names it: its name, schedule, day, hour, time zone or blocks, more channels, or is_enabled, which stops and resumes its deliveries. clear returns the message to its fixed body (blocks). Only the fields given change; adding channels keeps every channel it has, which reads it first and needs viewReportSchedules (“View report schedules”) too.",
			call:        tool(h.updateReportSchedule),
		},
		{
			name: "send_report_schedule", title: "Send report schedule", command: "report-schedule send", summary: "Send a report schedule now, or a run again", effect: sends, changes: scheduleChanges,
			capability:  costnative.APITokenCapabilityManageReportSchedules,
			description: "Send a report schedule once, outside its schedule, to every channel it names, paused or on demand too: it goes out within five minutes as a run of its own. Refused while an earlier send waits or when it names no channel. With run_id, as list_report_schedule_runs names it, it sends that run again instead: every failed delivery, or with channel_ids only those channels, a channel the run never reached getting the run's own figures; refused when nothing is left to resend. Both share 10 an hour per organization.",
			call:        tool(h.sendReportSchedule),
		},
		{
			name: "list_notification_channels", title: "List notification channels", command: "notification-channel list", summary: "List the organization's notification channels",
			capability: costnative.APITokenCapabilityViewUsers, scope: ofOrganization, page: shortPage,
			description: "List the organization's notification channels (email, Slack, Teams or webhook): the IDs report schedules, budgets and cost alerts deliver to, with each one's name, never its address or secret. isEnabled false delivers nothing until Costnative's app is added to its Slack workspace again; isReadOnly is changed in the console alone. An organization token's read.",
			columns:     []string{"name", "id", "type", "isEnabled", "isReadOnly"},
			call:        list(h, h.listNotificationChannels),
		},
	}
}

type ListReportSchedulesInput struct {
	WorkspaceArg
	ReportScheduleID string `json:"report_schedule_id,omitempty" jsonschema:"only this report schedule, whole; the other arguments do not apply"`
	CostReportID     string `json:"cost_report_id,omitempty" jsonschema:"only the schedules of this saved report, from list_cost_reports"`
	DashboardID      string `json:"dashboard_id,omitempty" jsonschema:"only the schedules of this dashboard, as list_dashboards names it"`
	PageArg
	LimitArg
}

func (h *handlers) listReportSchedules(ctx context.Context, in ListReportSchedulesInput) (Page[costnative.ReportSchedule], error) {
	if in.ReportScheduleID != "" {
		return one(h.client.GetReportSchedule(ctx, in.ReportScheduleID))
	}
	ws, err := h.workspace(in.WorkspaceID)
	if err != nil {
		return Page[costnative.ReportSchedule]{}, err
	}
	return listed(h.client.ListReportSchedules(ctx, costnative.ListReportSchedulesParams{
		WorkspaceID: ws, CostReportID: in.CostReportID, DashboardID: in.DashboardID, Page: pageOrFirst(in.Page), Limit: pageLimit(in.Limit, h.itemsPerPage(longItems), pageSize),
	}))
}

// NotificationChannel is a notification channel as an assistant reads it: its settings, which hold a
// webhook's address and can hold a signing secret, are never part of it.
type NotificationChannel struct {
	ID         string                             `json:"id"`
	Type       costnative.NotificationChannelType `json:"type"`
	Name       string                             `json:"name"`
	IsEnabled  bool                               `json:"isEnabled"`
	IsReadOnly bool                               `json:"isReadOnly"`
}

func (h *handlers) listNotificationChannels(ctx context.Context, in ListInput) (Page[NotificationChannel], error) {
	channels, err := listed(h.client.ListNotificationChannels(ctx, costnative.ListNotificationChannelsParams{Page: pageOrFirst(in.Page), Limit: pageLimit(in.Limit, h.itemsPerPage(shortItems), pageSize)}))
	return paged(channels, err, func(c costnative.NotificationChannel) NotificationChannel {
		return NotificationChannel{ID: c.ID, Type: c.Type, Name: c.Name, IsEnabled: c.IsEnabled, IsReadOnly: c.IsReadOnly}
	})
}

type ReportScheduleRunsInput struct {
	ReportScheduleID string                     `json:"report_schedule_id" jsonschema:"the schedule, from list_report_schedules"`
	RunID            string                     `json:"run_id,omitempty" jsonschema:"one run, as this list names it, with the message it sent"`
	ChannelType      MessageChannel             `json:"channel_type,omitempty" jsonschema:"with run_id: the channel type it is shown as; the run's own when omitted"`
	Language         costnative.MessageLanguage `json:"language,omitempty" jsonschema:"an email's language; with run_id"`
	PageArg
	LimitArg
}

// ReportScheduleRunItem is a run of a schedule: when it went out and where to in a list of them, and the
// message it sent when asked for by its ID.
type ReportScheduleRunItem struct {
	ID          string                              `json:"id"`
	ScheduledAt *time.Time                          `json:"scheduledAt,omitempty"`
	IsRequested *bool                               `json:"isRequested,omitempty"`
	Deliveries  []costnative.ReportScheduleDelivery `json:"deliveries,omitempty"`
	Message     *costnative.ReportSchedulePreview   `json:"message,omitempty"`
}

var errRunOptions = refusal("channel_type and language choose how one run reads: name its run_id with them")

func (h *handlers) listReportScheduleRuns(ctx context.Context, in ReportScheduleRunsInput) (Page[ReportScheduleRunItem], error) {
	if in.RunID != "" {
		message, err := h.client.GetReportScheduleRunMessage(ctx, in.ReportScheduleID, in.RunID, costnative.GetReportScheduleRunMessageParams{
			ChannelType: costnative.NotificationChannelType(in.ChannelType), Language: in.Language,
		})
		return one(&ReportScheduleRunItem{ID: in.RunID, Message: message}, err)
	}
	if in.ChannelType != "" || in.Language != "" {
		return Page[ReportScheduleRunItem]{}, errRunOptions
	}
	runs, err := listed(h.client.ListReportScheduleRuns(ctx, in.ReportScheduleID, costnative.ListReportScheduleRunsParams{Page: pageOrFirst(in.Page), Limit: pageLimit(in.Limit, h.itemsPerPage(longItems), pageSize)}))
	return paged(runs, err, func(r costnative.ReportScheduleRun) ReportScheduleRunItem {
		return ReportScheduleRunItem{ID: r.ID, ScheduledAt: &r.ScheduledAt, IsRequested: &r.IsRequested, Deliveries: r.Deliveries}
	})
}

type PreviewReportScheduleInput struct {
	CostReportID string                             `json:"cost_report_id" jsonschema:"the saved report it would deliver, as list_cost_reports names it"`
	Frequency    costnative.ReportScheduleFrequency `json:"frequency" jsonschema:"how often it delivers"`
	ChannelType  MessageChannel                     `json:"channel_type,omitempty" jsonschema:"the channel type it is shown for; email when omitted"`
	Name         string                             `json:"name,omitempty" jsonschema:"the schedule's name; the report's when omitted"`
	TimeZone     string                             `json:"time_zone,omitempty" jsonschema:"an IANA time zone, such as Europe/Berlin; the workspace's when omitted"`
	Language     costnative.MessageLanguage         `json:"language,omitempty" jsonschema:"an email's language; Slack and Teams post in English"`
	Blocks       []ScheduleBlockArg                 `json:"blocks,omitempty" jsonschema:"the message's sections in order; its fixed body when omitted"`
}

func (h *handlers) previewReportSchedule(ctx context.Context, in PreviewReportScheduleInput) (*costnative.ReportSchedulePreview, error) {
	return h.client.PreviewReportSchedule(ctx, costnative.PreviewReportScheduleRequest{
		CostReportID: in.CostReportID, Frequency: in.Frequency, ChannelType: optional(costnative.NotificationChannelType(in.ChannelType)),
		Name: optional(in.Name), TimeZone: optional(in.TimeZone), Language: optional(in.Language), Blocks: optionalList(scheduleBlocks(in.Blocks)),
	})
}

// ScheduleArgs are when a schedule delivers.
type ScheduleArgs struct {
	DeliveryHour *int   `json:"delivery_hour,omitempty" jsonschema:"the hour it sends"`
	TimeZone     string `json:"time_zone,omitempty" jsonschema:"an IANA time zone, such as Europe/Berlin; the workspace's when omitted"`
	// The day a weekly or monthly schedule sends on; the API refuses a day its type does not take.
	DayOfWeek   costnative.DayOfWeek   `json:"day_of_week,omitempty" jsonschema:"weekly: the weekday (monday when never set); monthly: week_of_month's weekday"`
	DayOfMonth  *int                   `json:"day_of_month,omitempty" jsonschema:"monthly: the day (the 1st when never set)"`
	WeekOfMonth costnative.WeekOfMonth `json:"week_of_month,omitempty" jsonschema:"monthly, instead of day_of_month, with day_of_week"`
}

// ScheduleBlockArg is one section of a delivery; each type takes only its own options.
type ScheduleBlockArg struct {
	Type          costnative.ReportScheduleBlockType `json:"type" jsonschema:"what the section holds"`
	Limit         *int                               `json:"limit,omitempty" jsonschema:"topGroups, changes: rows, 5 to 50"`
	GroupBy       []string                           `json:"group_by,omitempty" jsonschema:"changes: one to four groupings, as group_by elsewhere"`
	MinAmount     string                             `json:"min_amount,omitempty" jsonschema:"changes: the smallest movement kept, in the report's currency"`
	MinPercent    *float64                           `json:"min_percent,omitempty" jsonschema:"changes: the smallest movement kept, a percent"`
	Direction     costnative.ChangeDirection         `json:"direction,omitempty" jsonschema:"changes: which it lists"`
	Layout        costnative.ChangeLayout            `json:"layout,omitempty" jsonschema:"changes: how it lists them"`
	Text          string                             `json:"text,omitempty" jsonschema:"text: up to 1,000 characters; {report}, {schedule}, {period}, {total}, {change} and {dataThrough} are filled in"`
	SavingsViewID string                             `json:"savings_view_id,omitempty" jsonschema:"savings: a savings view (svw_...), from search_saved_objects"`
}

func scheduleBlocks(blocks []ScheduleBlockArg) []costnative.ReportScheduleBlockRequest {
	if blocks == nil {
		return nil
	}
	return mapped(blocks, func(b ScheduleBlockArg) costnative.ReportScheduleBlockRequest {
		return costnative.ReportScheduleBlockRequest{
			Type: b.Type, Limit: b.Limit, GroupBy: groupings(b.GroupBy), MinAmount: optionalDecimal(b.MinAmount), MinPercent: b.MinPercent,
			Direction: optional(b.Direction), Layout: optional(b.Layout), Text: optional(b.Text), SavingsViewID: optional(b.SavingsViewID),
		}
	})
}

type CreateReportScheduleInput struct {
	WorkspaceArg
	CostReportID string                             `json:"cost_report_id,omitempty" jsonschema:"the saved report it delivers, as list_cost_reports names it"`
	DashboardID  string                             `json:"dashboard_id,omitempty" jsonschema:"the dashboard it delivers instead, as list_dashboards names it"`
	Name         string                             `json:"name" jsonschema:"the schedule's name"`
	Frequency    costnative.ReportScheduleFrequency `json:"frequency" jsonschema:"how often it delivers"`
	ScheduleArgs
	ChannelIDs []string           `json:"channel_ids" jsonschema:"the channels it delivers to, as list_notification_channels names them"`
	Blocks     []ScheduleBlockArg `json:"blocks,omitempty" jsonschema:"the message's sections in order; its fixed body when omitted"`
}

var errOneDelivered = refusal("name cost_report_id or dashboard_id, what the schedule delivers: exactly one of the two")

func (h *handlers) createReportSchedule(ctx context.Context, in CreateReportScheduleInput) (*costnative.ReportSchedule, error) {
	if (in.CostReportID == "") == (in.DashboardID == "") {
		return nil, errOneDelivered
	}
	ws, err := h.workspace(in.WorkspaceID)
	if err != nil {
		return nil, err
	}
	return h.client.CreateReportSchedule(ctx, costnative.CreateReportScheduleRequest{
		WorkspaceID: ws, CostReportID: optional(in.CostReportID), DashboardID: optional(in.DashboardID), Name: in.Name, Frequency: in.Frequency,
		DeliveryHour: in.DeliveryHour, TimeZone: optional(in.TimeZone), ChannelIDs: orEmpty(in.ChannelIDs),
		DayOfWeek: optional(in.DayOfWeek), DayOfMonth: in.DayOfMonth, WeekOfMonth: optional(in.WeekOfMonth), Blocks: optionalList(scheduleBlocks(in.Blocks)),
	})
}

type UpdateReportScheduleInput struct {
	ReportScheduleID string                             `json:"report_schedule_id" jsonschema:"the schedule, from list_report_schedules"`
	Name             string                             `json:"name,omitempty" jsonschema:"its new name"`
	Frequency        costnative.ReportScheduleFrequency `json:"frequency,omitempty" jsonschema:"how often it delivers"`
	ScheduleArgs
	AddChannelIDs []string              `json:"add_channel_ids,omitempty" jsonschema:"channels to add beside its own, which all stay"`
	Blocks        []ScheduleBlockArg    `json:"blocks,omitempty" jsonschema:"the message's sections in order, replacing its own"`
	IsEnabled     *bool                 `json:"is_enabled,omitempty" jsonschema:"false stops its deliveries, true resumes them"`
	Clear         []ReportScheduleClear `json:"clear,omitempty" jsonschema:"what to take away"`
}

func (h *handlers) updateReportSchedule(ctx context.Context, in UpdateReportScheduleInput) (*costnative.ReportSchedule, error) {
	blocks, err := setClearOrKeepList(scheduleBlocks(in.Blocks), in.Clear, clearScheduleBlocks)
	if err != nil {
		return nil, err
	}
	body := costnative.UpdateReportScheduleRequest{
		Name: optional(in.Name), Frequency: optional(in.Frequency), DeliveryHour: in.DeliveryHour, TimeZone: optional(in.TimeZone),
		DayOfWeek: setOrKeep(in.DayOfWeek), DayOfMonth: keepOr(in.DayOfMonth), WeekOfMonth: setOrKeep(in.WeekOfMonth), Blocks: blocks, IsEnabled: in.IsEnabled,
	}
	if reflect.ValueOf(body).IsZero() && len(in.AddChannelIDs) == 0 {
		return nil, errNothingToChange
	}
	var opts []costnative.RequestOption
	if len(in.AddChannelIDs) > 0 {
		// The API replaces a schedule's channels with the list an update sends, so the list goes with
		// every channel it holds: one the call does not name is never removed.
		current, err := h.client.GetReportSchedule(ctx, in.ReportScheduleID)
		if err != nil {
			return nil, err
		}
		body.ChannelIDs = costnative.Ptr(withoutRepeats(current.ChannelIDs, in.AddChannelIDs))
		opts = append(opts, costnative.IfMatch(current.ETag))
	}
	return h.client.UpdateReportSchedule(ctx, in.ReportScheduleID, body, opts...)
}

type SendReportScheduleInput struct {
	ReportScheduleID string   `json:"report_schedule_id" jsonschema:"the schedule, from list_report_schedules"`
	RunID            string   `json:"run_id,omitempty" jsonschema:"a run to send again, as list_report_schedule_runs names it"`
	ChannelIDs       []string `json:"channel_ids,omitempty" jsonschema:"with run_id: only these channels; every failed delivery when omitted"`
}

// ReportScheduleSent is what a send left: when it was asked for, and for a run sent again how many
// deliveries are repeated and how many went to a channel the run had not reached.
type ReportScheduleSent struct {
	ReportScheduleID string     `json:"reportScheduleId"`
	RunID            string     `json:"runId,omitempty"`
	SendRequestedAt  *time.Time `json:"sendRequestedAt,omitempty"`
	ResentCount      int        `json:"resentCount"`
	AddedCount       int        `json:"addedCount"`
}

var errChannelsWithoutRun = refusal("channel_ids chooses where a run goes again: name its run_id with them, or leave them out to send to every channel")

func (h *handlers) sendReportSchedule(ctx context.Context, in SendReportScheduleInput) (*ReportScheduleSent, error) {
	if in.RunID == "" {
		if in.ChannelIDs != nil {
			return nil, errChannelsWithoutRun
		}
		schedule, err := h.client.SendReportSchedule(ctx, in.ReportScheduleID)
		if err != nil {
			return nil, err
		}
		return &ReportScheduleSent{ReportScheduleID: schedule.ID, SendRequestedAt: schedule.SendRequestedAt}, nil
	}
	again, err := h.client.ResendReportScheduleRun(ctx, in.ReportScheduleID, in.RunID, costnative.ResendReportScheduleRunRequest{ChannelIDs: optionalList(in.ChannelIDs)})
	if err != nil {
		return nil, err
	}
	return &ReportScheduleSent{ReportScheduleID: in.ReportScheduleID, RunID: in.RunID, ResentCount: again.ResentCount, AddedCount: again.AddedCount}, nil
}
