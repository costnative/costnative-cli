package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/costnative/costnative-cli/internal/costnative"
)

// TestSmokeWritesAgainstADeployedAPI calls every write tool once against a deployed Public API,
// on objects it names mcp-smoke-<run>, and deletes what it created through the SDK. It runs only
// with an organization token whose organization lets AI agents create and change objects and which
// carries every write capability, in an organization holding an anomaly, an open savings finding
// and a cost alert that has fired: the implementer mints that token for the run in a dev
// organization and revokes it after, so no stored secret can write. Acknowledging the anomaly,
// accepting the savings finding and marking the firing expected are not undone. The alert's test and the
// schedule's send go to an email channel at example.test, which receives nothing, and spend
// one of the organization's 10 sends an hour.
func TestSmokeWritesAgainstADeployedAPI(t *testing.T) {
	token := os.Getenv(smokeWriteTokenEnv)
	if token == "" {
		t.Skip(smokeWriteTokenEnv + " is not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	cs, stderr := smokeSession(ctx, t, token)

	tools, err := cs.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	served := servedWrites(tools.Tools)
	if missing := slices.DeleteFunc(writeTools(), func(name string) bool { return slices.Contains(served, name) }); len(missing) > 0 {
		t.Fatalf("the token is not served the write tools %v: its organization must let AI agents create and change objects and it must carry every write capability\n%s", missing, stderr)
	}
	workspace := smokeWorkspace(ctx, t, cs, tools.Tools)
	name := fmt.Sprintf("mcp-smoke-%d", time.Now().UTC().Unix())
	// inWorkspace names the workspace for a tool that acts in one. A tool that takes an object's id finds
	// its workspace by it.
	inWorkspace := func(args map[string]any) map[string]any {
		if workspace != "" {
			args["workspace_id"] = workspace
		}
		return args
	}

	sdk, err := costnative.New(token, costnative.WithBaseURL(smokeBase()))
	if err != nil {
		t.Fatal(err)
	}
	var cleanups []func(context.Context) error
	t.Cleanup(func() {
		cleanupCtx, done := context.WithTimeout(context.Background(), time.Minute)
		defer done()
		for _, cleanup := range slices.Backward(cleanups) {
			if err := cleanup(cleanupCtx); err != nil {
				t.Errorf("deleting what the smoke created: %v", err)
			}
		}
	})
	called := map[string]bool{}
	call := func(tool string, args map[string]any) string {
		called[tool] = true
		return smokeCall(ctx, t, cs, tool, args)
	}
	// create calls a create tool and has remove delete the object it answers with.
	create := func(tool string, args map[string]any, remove func(context.Context, string, ...costnative.RequestOption) error) string {
		id := smokeID(t, tool, call(tool, args))
		cleanups = append(cleanups, func(ctx context.Context) error { return remove(ctx, id) })
		return id
	}
	const filter = "costs.provider = 'aws'"
	yesterday := time.Now().UTC().AddDate(0, 0, -1).Format(time.DateOnly)

	report := create("create_cost_report", inWorkspace(map[string]any{"name": name}), sdk.DeleteCostReport)
	call("update_cost_report", map[string]any{"cost_report_id": report, "name": name + "-updated"})

	// The filter is deleted last: the API refuses to delete one a folder is still read through.
	savedFilter := create("create_saved_filter", inWorkspace(map[string]any{"name": name, "filter": filter}), sdk.DeleteSavedFilter)
	call("update_saved_filter", map[string]any{"saved_filter_id": savedFilter, "name": name + "-updated"})
	folder := create("create_folder", inWorkspace(map[string]any{"name": name}), sdk.DeleteFolder)
	subfolder := create("create_folder", inWorkspace(map[string]any{"name": name + "-sub", "parent_folder_id": folder}), sdk.DeleteFolder)
	call("update_folder", map[string]any{"folder_id": subfolder, "clear": []string{"parent_folder_id"}})
	call("update_folder", map[string]any{"folder_id": subfolder, "parent_folder_id": folder, "name": name + "-moved"})
	call("update_folder", map[string]any{"folder_id": folder, "saved_filter_id": savedFilter})
	call("update_folder", map[string]any{"folder_id": folder, "clear": []string{"saved_filter_id"}})

	note := create("create_note", inWorkspace(map[string]any{"date": yesterday, "text": name, "cost_report_ids": []string{report}}), sdk.DeleteNote)
	call("update_note", map[string]any{"note_id": note, "text": name + "-updated", "is_resolved": true})
	call("update_note", map[string]any{"note_id": note, "is_resolved": false})

	budget := create("create_budget", inWorkspace(map[string]any{"name": name, "currency": "USD", "amount": "100", "cost_report_id": report}), sdk.DeleteBudget)
	call("update_budget", map[string]any{"budget_id": budget, "add_alert_thresholds": []string{"80"}})
	call("update_budget", map[string]any{"budget_id": budget, "change_alert_thresholds": []string{"80=85"}})

	// No tool creates a channel, so the client does.
	channel, err := sdk.CreateNotificationChannel(ctx, costnative.CreateNotificationChannelRequest{
		Name: name, Email: &costnative.EmailChannelRequest{Recipients: []string{"mcp-smoke@example.test"}}})
	if err != nil {
		t.Fatalf("creating the channel the alert and the schedule send to: %v", err)
	}
	cleanups = append(cleanups, func(ctx context.Context) error { return sdk.DeleteNotificationChannel(ctx, channel.ID) })
	alert := create("create_cost_alert", inWorkspace(map[string]any{"name": name,
		"type": "cost", "threshold_amount": "100", "rolling_days": 1, "comparison_mode": "none", "direction": "increases", "measure": "cost"}), sdk.DeleteCostAlert)
	for _, change := range []map[string]any{{"name": name + "-updated"}, {"is_enabled": false}, {"is_enabled": true}, {"comparison_mode": "shiftDays", "shift_days": 7, "threshold_percent": 20},
		{"add_channel_ids": []string{channel.ID}}, {"is_archived": true}, {"is_archived": false}} {
		change["cost_alert_id"] = alert
		call("update_cost_alert", change)
	}
	call("send_cost_alert_test", map[string]any{"cost_alert_id": alert})
	fired, event := smokeFiring(ctx, t, cs, inWorkspace)
	// A firing an earlier run marked expected is refused with 409, so a rerun passes on it.
	called["mark_cost_alert_firing_expected"] = true
	smokeConflictAllowed(ctx, t, cs, "mark_cost_alert_firing_expected", map[string]any{"cost_alert_id": fired, "cost_alert_firing_id": event, "note": name})

	dashboard := create("create_dashboard", inWorkspace(map[string]any{"name": name}), sdk.DeleteDashboard)
	call("update_dashboard", map[string]any{"dashboard_id": dashboard, "name": name + "-updated", "saved_filter_id": savedFilter})
	call("update_dashboard", map[string]any{"dashboard_id": dashboard, "clear": []string{"saved_filter_id"}})
	widget := smokeID(t, "create_dashboard_widget", call("create_dashboard_widget", map[string]any{"dashboard_id": dashboard, "title": name, "cost_report_id": report}))
	call("update_dashboard_widget", map[string]any{"dashboard_id": dashboard, "widget_id": widget, "title": name + "-widget"})
	team, err := sdk.CreateTeam(ctx, costnative.CreateTeamRequest{Name: name})
	if err != nil {
		t.Fatalf("creating the team a default dashboard is set on: %v", err)
	}
	cleanups = append(cleanups, func(ctx context.Context) error { return sdk.DeleteTeam(ctx, team.ID) })
	if _, err := sdk.SetTeamWorkspaceAccess(ctx, team.ID, workspace, costnative.SetTeamWorkspaceAccessRequest{AccessLevel: costnative.WorkspaceAccessLevelCanView}); err != nil {
		t.Fatalf("giving the team the workspace: %v", err)
	}
	call("set_team_default_dashboard", map[string]any{"team_id": team.ID, "dashboard_id": dashboard})

	anomaly := smokeFirst(t, call("list_anomalies", inWorkspace(map[string]any{})), func(status string) bool { return status != "" })
	call("update_anomaly", map[string]any{"anomaly_id": anomaly, "status": "ignored", "ignore_reason": name})
	call("update_anomaly", map[string]any{"anomaly_id": anomaly, "status": "acknowledged"})
	item := smokeFirst(t, call("list_savings_findings", inWorkspace(map[string]any{})), func(status string) bool { return status == "open" })
	call("update_savings_finding", map[string]any{"savings_finding_id": item, "owner_name": name})
	call("update_savings_finding", map[string]any{"savings_finding_id": item, "clear": []string{"owner_name"}})
	call("set_savings_finding_status", map[string]any{"savings_finding_id": item, "status": "accepted"})

	segment := create("create_segment", inWorkspace(map[string]any{"name": name, "product": name, "cost_center": name}), sdk.DeleteSegment)
	call("update_segment", map[string]any{"segment_id": segment, "product": name + "-updated"})
	rule := create("create_allocation_rule", inWorkspace(map[string]any{"name": name, "filter": filter, "segment_id": segment}), sdk.DeleteAllocationRule)
	call("update_allocation_rule", map[string]any{"allocation_rule_id": rule, "name": name + "-updated", "priority": 200})
	tag := create("create_virtual_tag", inWorkspace(map[string]any{"key": name, "rules": []map[string]any{{"value": "aws", "filter": filter}}}), sdk.DeleteVirtualTag)
	call("update_virtual_tag", map[string]any{"virtual_tag_id": tag, "default_value": "other"})

	metric := create("create_business_metric", inWorkspace(map[string]any{"name": name, "unit": "order"}), sdk.DeleteBusinessMetric)
	call("update_business_metric", map[string]any{"business_metric_id": metric, "unit": "orders"})
	call("import_business_metric_values", map[string]any{"business_metric_id": metric, "values": []map[string]any{{"date": yesterday, "amount": "42"}}})

	schedule := create("create_report_schedule", inWorkspace(map[string]any{"cost_report_id": report, "name": name, "frequency": "onDemand",
		"channel_ids": []string{channel.ID}}), sdk.DeleteReportSchedule)
	call("update_report_schedule", map[string]any{"report_schedule_id": schedule,
		"blocks": []map[string]any{{"type": "summary"}, {"type": "topGroups", "limit": 5}}})
	call("update_report_schedule", map[string]any{"report_schedule_id": schedule, "is_enabled": false})
	call("update_report_schedule", map[string]any{"report_schedule_id": schedule, "is_enabled": true})
	call("send_report_schedule", map[string]any{"report_schedule_id": schedule})
	// The send is queued for the worker, so no run exists yet: sending again one the API never made is
	// refused with 404, the API's answer passed on.
	if text, refused := smokeTry(ctx, t, cs, "send_report_schedule", map[string]any{"report_schedule_id": schedule,
		"run_id": "rsr_" + strings.Repeat("a", 22)}); !refused || !strings.Contains(text, "404") {
		t.Errorf("send_report_schedule of an unknown run: %.300s, want the API's 404", text)
	}

	if uncalled := slices.DeleteFunc(writeTools(), func(tool string) bool { return called[tool] }); len(uncalled) > 0 {
		t.Errorf("the smoke never called the write tools %v; give each a call here", uncalled)
	}
	if strings.Contains(stderr.String(), token) {
		t.Error("the server logged its token")
	}
}

// smokeID reads the id of the object a create tool answers with.
func smokeID(t *testing.T, tool, text string) string {
	t.Helper()
	var created struct {
		ID string `json:"id"`
	}
	if json.Unmarshal([]byte(text), &created) != nil || created.ID == "" {
		t.Fatalf("%s answered no id: %s", tool, text)
	}
	return created.ID
}

// smokeFiring finds a cost alert that has fired and its latest firing, failing when none has.
func smokeFiring(ctx context.Context, t *testing.T, cs *mcp.ClientSession, inWorkspace func(map[string]any) map[string]any) (alert, event string) {
	t.Helper()
	var alerts struct {
		Items []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(smokeCall(ctx, t, cs, "list_cost_alerts", inWorkspace(map[string]any{}))), &alerts); err != nil {
		t.Fatalf("reading the cost alerts: %v", err)
	}
	for _, a := range alerts.Items {
		var events struct {
			Items []struct {
				ID string `json:"id"`
			} `json:"data"`
		}
		text := smokeCall(ctx, t, cs, "list_cost_alert_firings", map[string]any{"cost_alert_id": a.ID})
		if json.Unmarshal([]byte(text), &events) == nil && len(events.Items) > 0 {
			return a.ID, events.Items[0].ID
		}
	}
	t.Fatal("no cost alert of the workspace has fired; smoke in an organization with a firing")
	return "", ""
}

// smokeTry calls a tool and returns its text and whether it was refused, failing only when the
// call itself fails.
func smokeTry(ctx context.Context, t *testing.T, cs *mcp.ClientSession, name string, args map[string]any) (string, bool) {
	t.Helper()
	res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return toolText(res), res.IsError
}

// smokeConflictAllowed calls a tool whose change an earlier run may have made, passing on the API's
// 409 as well as on success.
func smokeConflictAllowed(ctx context.Context, t *testing.T, cs *mcp.ClientSession, name string, args map[string]any) {
	t.Helper()
	if text, refused := smokeTry(ctx, t, cs, name, args); refused && !strings.Contains(text, "409") {
		t.Errorf("%s refused: %s", name, text)
	}
}

// smokeFirst reads the id of the first listed item whose status matches, failing when none does.
func smokeFirst(t *testing.T, text string, matches func(status string) bool) string {
	t.Helper()
	var listed struct {
		Items []struct {
			ID     string `json:"id"`
			Status string `json:"status"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(text), &listed); err != nil {
		t.Fatalf("reading the list: %v: %s", err, text)
	}
	for _, item := range listed.Items {
		if matches(item.Status) {
			return item.ID
		}
	}
	t.Fatalf("the list holds no item to act on; smoke in an organization with an anomaly and an open savings finding: %s", text)
	return ""
}
