package server

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/costnative/costnative-cli/internal/apitest"
)

// writeCalls are each write tool's and draft preview's smallest useful call. A read's is its example.
var writeCalls = map[string]map[string]any{
	"update_anomaly":                  {"anomaly_id": sampleID("ano"), "status": "ignored", "ignore_reason": "A planned load test"},
	"preview_cost_report":             {"date_range": "lastMonth"},
	"create_cost_report":              {"name": "Monthly"},
	"update_cost_report":              {"cost_report_id": reportID, "name": "Renamed"},
	"create_saved_filter":             {"name": "EC2", "filter": exampleFilter},
	"update_saved_filter":             {"saved_filter_id": sampleID("flt"), "name": "Renamed"},
	"create_folder":                   {"name": "Platform"},
	"update_folder":                   {"folder_id": sampleID("fld"), "name": "Renamed"},
	"create_dashboard":                {"name": "Platform"},
	"update_dashboard":                {"dashboard_id": dashboardID, "name": "Renamed"},
	"create_dashboard_widget":         {"dashboard_id": dashboardID, "title": "Monthly", "cost_report_id": reportID},
	"update_dashboard_widget":         {"dashboard_id": dashboardID, "widget_id": sampleID("wdg"), "title": "Renamed"},
	"set_team_default_dashboard":      {"team_id": sampleID("team"), "dashboard_id": dashboardID},
	"preview_report_schedule":         {"cost_report_id": reportID, "frequency": "monthly"},
	"create_report_schedule":          {"name": "Monday", "frequency": "weekly", "channel_ids": []string{channelID}, "cost_report_id": reportID},
	"update_report_schedule":          {"report_schedule_id": sampleID("crs"), "name": "Renamed"},
	"send_report_schedule":            {"report_schedule_id": sampleID("crs")},
	"create_note":                     {"text": "Deploy", "start_date": "2026-10-01"},
	"update_note":                     {"note_id": sampleID("ann"), "text": "Rollback"},
	"create_budget":                   {"name": "Platform", "amount": "5000"},
	"update_budget":                   {"budget_id": budgetID, "name": "Renamed"},
	"preview_cost_alert":              {"type": "cost", "threshold_amount": "100", "rolling_days": 1, "comparison_mode": "none", "direction": "increases", "measure": "cost"},
	"create_cost_alert":               {"name": "EC2", "type": "cost", "threshold_amount": "100", "rolling_days": 1, "comparison_mode": "none", "direction": "increases", "measure": "cost"},
	"update_cost_alert":               {"cost_alert_id": alertID, "name": "Renamed"},
	"send_cost_alert_test":            {"cost_alert_id": alertID},
	"mark_cost_alert_firing_expected": {"cost_alert_id": alertID, "cost_alert_firing_id": sampleID("alrt_evt")},
	"set_savings_finding_status":      {"savings_finding_id": sampleID("sav"), "status": "accepted"},
	"update_savings_finding":          {"savings_finding_id": sampleID("sav"), "owner_name": "platform"},
	"create_segment":                  {"name": "platform", "product": "shop", "cost_center": "cc-1"},
	"update_segment":                  {"segment_id": sampleID("seg"), "product": "checkout"},
	"create_allocation_rule":          {"name": "EKS", "filter": exampleFilter, "segment_id": sampleID("seg")},
	"update_allocation_rule":          {"allocation_rule_id": sampleID("alr"), "name": "Renamed"},
	"preview_allocation_rule":         {"start_date": "2026-10-01", "end_date": "2026-10-31", "filter": exampleFilter, "segment_id": sampleID("seg")},
	"preview_virtual_tag":             {"key": "team", "provider_tag_keys": []string{"owner"}},
	"create_virtual_tag":              {"key": "team", "provider_tag_keys": []string{"owner"}},
	"update_virtual_tag":              {"virtual_tag_id": sampleID("vtag"), "key": "squad"},
	"create_business_metric":          {"name": "Orders", "unit": "order"},
	"update_business_metric":          {"business_metric_id": sampleID("bmt"), "name": "Renamed"},
	"import_business_metric_values":   {"business_metric_id": sampleID("bmt"), "values": []any{map[string]any{"date": "2026-10-01", "amount": "42"}}},
}

const (
	exampleFilter = "costs.provider = 'aws'"
	// exampleDocument is exampleFilter as the API's own filter document.
	exampleDocument = `[{"field":"provider","operator":"equals","values":["aws"]}]`
)

// inputValues are the values an argument is tried with where its schema does not give one: by its
// name, or by its tool and name where one name takes another value in one tool.
var inputValues = map[string]any{
	"amount": "5000", "threshold_amount": "250", "min_amount": "10", "min_spend": "20", "min_monthly_saving": "50",
	"changes_min_amount": "10", "changes_min_percent": 5, "currency": "USD", "filter": exampleFilter, "comparison_filter": exampleFilter,
	"candidate_rule_filter": exampleFilter, "month": "2026-10", "time_zone": "Europe/Berlin", "language": "de", "url": "https://example.test/deploy",
	"occurred_at": "2026-10-01T08:00:00Z", "resumes_at": "2026-10-03T08:00:00Z", "expected_until_date": "2026-10-31", "run_id": sampleID("rsr"), "job_id": "job-1", "project_id": "p-1", "account_id": "123456789012",
	"notify_user_id": sampleID("usr"), "owner_user_id": sampleID("usr"), "budget_version_id": sampleID("bdv"), "parent_folder_id": sampleID("fld"),
	"kpi_calculation_id": sampleID("clc"), "draft_virtual_tag_id": sampleID("vtag"), "candidate_rule_segment_id": sampleID("seg"),
	"owner_segment_id": sampleID("seg"), "group_by": []string{"serviceName", "tag:team"}, "changes_group_by": []string{"serviceName"},
	"count_of": "subAccount", "dimension": "serviceName", "add_alert_thresholds": []string{"90"}, "alert_thresholds": []string{"80", "100:forecast"},
	"change_alert_thresholds": []string{"1=90"}, "unit_cost_label_filter": []string{"region=eu"}, "context": []string{"service=checkout"},
	"rules":          []any{map[string]any{"value": "platform", "filter": exampleFilter}},
	"add_rules":      []any{map[string]any{"value": "platform", "filter": exampleFilter}},
	"value_mappings": []any{map[string]any{"value": "production", "spellings": []string{"prod", "prd"}}},
	"values":         []any{map[string]any{"date": "2026-10-01", "amount": "42", "hour": "2026-10-01T08:00:00Z", "labels": map[string]any{"region": "eu"}}},
	"split_targets":  []any{map[string]any{"segment_id": sampleID("seg")}},
	"day_of_month":   15, "delivery_hour": 9, "unit_cost_scale": 1000, "limit": 5, "page": 2, "period_count": 3, "day_count": 30, "month_count": 3,
	"interval_count": 3, "consecutive_days": 2, "shift_days": 7, "rolling_days": 7, "new_value_days": 30, "evaluation_interval_minutes": 60,
	"message_date": "2026-10-02", "charge_date": "2026-10-01",
	"changes_limit": 5, "blocks": []any{map[string]any{"type": "changes", "group_by": []string{"serviceName"}, "limit": 5}}, "provider": "aws", "providers": []string{"aws"},
	"create_cost_alert.group_by": []string{"serviceName"}, "update_cost_alert.group_by": []string{"serviceName"}, "preview_cost_alert.group_by": []string{"serviceName"},
	"get_cost_change.group_by": "resourceName", "get_commitment_coverage.group_by": "serviceName",
	"get_kubernetes_efficiency.group_by": "label:k8s:label:team", "list_bigquery_jobs.group_by": "label:node_id",
	"trace_cost_line.tags": []any{map[string]any{"key": "env", "value": "prod"}},
}

// inputCompanions are the arguments one argument is only taken with, or instead of the call's own: a
// nil takes the call's own away.
var inputCompanions = map[string]map[string]any{
	"position_x": {"position_y": 1, "position_width": 6, "position_height": 4}, "position_y": {"position_x": 1, "position_width": 6, "position_height": 4},
	"position_width": {"position_x": 1, "position_y": 1, "position_height": 4}, "position_height": {"position_x": 1, "position_y": 1, "position_width": 6},
	"candidate_rule_filter":                   {"candidate_rule_segment_id": sampleID("seg"), "candidate_rule_priority": 3},
	"candidate_rule_priority":                 {"candidate_rule_segment_id": sampleID("seg"), "candidate_rule_filter": exampleFilter},
	"candidate_rule_segment_id":               {"candidate_rule_priority": 3, "candidate_rule_filter": exampleFilter},
	"list_report_schedule_runs.language":      {"run_id": sampleID("rsr")},
	"create_report_schedule.dashboard_id":     {"cost_report_id": nil},
	"create_dashboard_widget.budget_id":       {"cost_report_id": nil},
	"create_dashboard_widget.savings_view_id": {"cost_report_id": nil},
	"create_dashboard_widget.text_content":    {"cost_report_id": nil},
	"comparison_filter":                       {"comparison_mode": "filter"},
	"shift_days":                              {"comparison_mode": "shiftDays"},
	"period_to_date":                          {"rolling_days": nil},
	"threshold_percent":                       {"threshold_amount": nil},
	"threshold_percentage_points":             {"threshold_amount": nil},
	"unit_cost_label_filter":                  {"unit_cost_business_metric_id": sampleID("bmt")},
	"unit_cost_scale":                         {"unit_cost_business_metric_id": sampleID("bmt")},
	"resumes_at":                              {"is_enabled": false},
	"implemented_date":                        {"status": "implemented"},
	"update_savings_finding.clear":            {"owner_name": nil},
	"send_report_schedule.channel_ids":        {"run_id": sampleID("rsr")},
	"list_report_schedule_runs.channel_type":  {"run_id": sampleID("rsr")},
	"set_savings_finding_status.reason":       {"status": "declined"},
}

// argument is the value name is tried with on tool.
func argument(t *testing.T, tool, name string, schema *jsonschema.Schema) any {
	t.Helper()
	for _, key := range []string{tool + "." + name, name} {
		if value, ok := inputValues[key]; ok {
			return value
		}
	}
	kind := schema.Type
	if kind == "" {
		kind = schema.Types[len(schema.Types)-1]
	}
	switch kind {
	case "array":
		if schema.Items != nil && len(schema.Items.Enum) > 0 {
			return []any{schema.Items.Enum[len(schema.Items.Enum)-1]}
		}
		if prefix, isID := idPrefix(strings.TrimSuffix(name, "s")); isID {
			return []any{sampleID(prefix)}
		}
		return []any{name}
	case "boolean":
		return true
	case "integer", "number":
		if len(schema.Enum) > 0 {
			return schema.Enum[len(schema.Enum)-1]
		}
		return 3
	case "string":
		if len(schema.Enum) > 0 {
			return schema.Enum[len(schema.Enum)-1]
		}
		if prefix, isID := idPrefix(name); isID {
			return sampleID(prefix)
		}
		if strings.HasSuffix(name, "date") {
			return "2026-10-31"
		}
		return name
	}
	t.Fatalf("%s's argument %s has the type %q, which no value is known for", tool, name, kind)
	return nil
}

// idPrefix is what the ids an argument names start with.
func idPrefix(name string) (string, bool) {
	prefix, ok := map[string]string{
		"workspace_id": "wsp", "connection_id": "prv", "add_channel_id": "app", "channel_id": "app", "cost_report_id": "crp",
		"dashboard_id": "dsh", "widget_id": "wdg", "budget_id": "bud", "saved_filter_id": "flt", "folder_id": "fld", "team_id": "team",
		"segment_id": "seg", "allocation_rule_id": "alr", "lookup_table_id": "alk", "virtual_tag_id": "vtag", "note_id": "ann",
		"cost_alert_id": "alrt", "cost_alert_firing_id": "alrt_evt", "anomaly_id": "ano", "savings_finding_id": "sav", "savings_view_id": "svw", "cost_estimate_id": "est",
		"report_schedule_id": "crs", "business_metric_id": "bmt", "unit_cost_business_metric_id": "bmt", "calculation_id": "clc",
	}[name]
	return prefix, ok
}

// sent are the requests a call made, one line to a request's address and one to each field of its body.
func sent(t *testing.T, requests []apitest.Request) []string {
	t.Helper()
	var lines []string
	for _, r := range requests {
		line := r.Method + " " + r.Path
		lines = append(lines, line)
		for _, name := range slices.Sorted(maps.Keys(r.Query)) {
			lines = append(lines, fmt.Sprintf("%s ? %s=%s", line, name, strings.Join(r.Query[name], ",")))
		}
		for _, name := range slices.Sorted(maps.Keys(r.Body)) {
			value, err := json.Marshal(r.Body[name])
			if err != nil {
				t.Fatal(err)
			}
			lines = append(lines, fmt.Sprintf("%s %s: %s", line, name, value))
		}
	}
	return lines
}

// sentCall is what one tool's calls send: its own call, and what each further argument changes in it.
type sentCall struct {
	Call []string            `json:"call"`
	With map[string][]string `json:"with,omitempty"`
}

// Each argument reaches the API under the contract's name for it, in the operation that takes it. The
// golden is every tool's call and, argument by argument, the lines the argument adds and, marked with
// a minus, the ones it takes away. The test API holds each request to the contract.
func TestRequestsAreTheGolden(t *testing.T) {
	api := newAPI(t)
	cs := session(t, api)
	served := everyTool(t)
	golden(t, "requests.json", callsOf(t, api, cs, served))
}

// A blank text says nothing the API could act on. A tool that left it out would answer another question
// than the one asked, so it is refused before any request, and the schema says so to an assistant.
func TestEveryToolRefusesABlankText(t *testing.T) {
	api := newAPI(t)
	cs := session(t, api)
	served := everyTool(t)
	for _, entry := range Catalog() {
		own := ownCall(t, entry)
		for name, schema := range properties(t, served[entry.Name]) {
			if schema.Type != "string" {
				continue
			}
			if len(schema.Enum) == 0 && (schema.MinLength == nil || *schema.MinLength != 1) {
				t.Errorf("%s does not say that %s is never empty", entry.Name, name)
			}
			for _, blank := range []string{"", " "} {
				args := maps.Clone(own)
				args[name] = blank
				before := len(api.Requests())
				res := calls(t, cs, entry.Name, args)
				if requests := api.Requests()[before:]; !res.IsError || len(requests) != 0 || !strings.HasPrefix(textOf(res), name+" is empty: ") {
					t.Errorf("%s with %s %q sent %v and answered %.200s", entry.Name, name, blank, sent(t, requests), textOf(res))
				}
			}
		}
	}
}

// One refusal names every empty argument, so a client that fills in every one is repaired in one call, and
// an empty text inside a list names its place.
func TestARefusalNamesEveryEmptyValue(t *testing.T) {
	api := newAPI(t)
	cs := session(t, api)
	for _, c := range []struct {
		tool string
		args map[string]any
		want []string
	}{
		{"update_cost_report", map[string]any{"cost_report_id": reportID, "filter": "", "count_of": ""},
			[]string{`filter is empty: `, `clear ["filter"]`, `count_of is empty: `}},
		{"update_cost_alert", map[string]any{"cost_alert_id": alertID, "min_amount": ""}, []string{"min_amount is empty: ", "0 takes it away"}},
		{"update_report_schedule", map[string]any{"report_schedule_id": sampleID("crs"), "blocks": []any{map[string]any{"type": "totals"}, map[string]any{"type": "text", "text": ""}}},
			[]string{"blocks[1].text is empty: "}},
		{"import_business_metric_values", map[string]any{"business_metric_id": sampleID("bmt"), "values": []any{map[string]any{"date": "2026-10-01", "amount": "1", "hour": ""}}},
			[]string{"values[0].hour is empty: "}},
		{"create_budget", map[string]any{"workspace_id": apitest.Workspace, "name": "", "amount": "5"}, []string{"name is empty: it needs a value"}},
	} {
		got := refused(t, calls(t, cs, c.tool, c.args))
		for _, want := range c.want {
			if !strings.Contains(got, want) {
				t.Errorf("%s %v said %q, want %q", c.tool, c.args, got, want)
			}
		}
	}
	if requests := api.Requests(); len(requests) != 0 {
		t.Errorf("refused calls reached the API: %v", sent(t, requests))
	}
	// A tag without a value is a line an account can hold, so its empty value is one.
	args := map[string]any{"workspace_id": apitest.Workspace, "tags": []any{map[string]any{"key": "env", "value": ""}}}
	if res := calls(t, cs, "trace_cost_line", args); res.IsError {
		t.Errorf("a tag without a value was refused: %s", textOf(res))
	}
}

// The API refuses a cost read without a window in the names of its own parameters, so the tool names both
// ways to give one first.
func TestNoCostReadLeavesWithoutAWindow(t *testing.T) {
	api := newAPI(t)
	cs := session(t, api)
	for _, tool := range []string{"query_costs", "get_cost_summary"} {
		for _, args := range []map[string]any{{}, {"start_date": "2026-10-01"}, {"end_date": "2026-10-31"}} {
			args["workspace_id"] = apitest.Workspace
			if got := refused(t, calls(t, cs, tool, args)); !strings.Contains(got, "date_range such as last30Days") || !strings.Contains(got, "start_date and end_date") {
				t.Errorf("%s %v said %q, want both ways to name a window", tool, args, got)
			}
		}
	}
	if requests := api.Requests(); len(requests) != 0 {
		t.Errorf("a read without a window reached the API: %v", sent(t, requests))
	}
	// The workspace's default window stands in for a preview's.
	if res := calls(t, cs, "preview_cost_report", map[string]any{"workspace_id": apitest.Workspace}); res.IsError {
		t.Errorf("a preview without a window was refused: %s", textOf(res))
	}
}

// "Any anomalies in Production?" is a question about one workspace, which an organization token names.
func TestListAnomaliesReadsTheWorkspaceNamed(t *testing.T) {
	api := newAPI(t)
	if res := calls(t, session(t, api), "list_anomalies", map[string]any{"workspace_id": apitest.Workspace}); res.IsError {
		t.Fatalf("a workspace was refused: %s", textOf(res))
	}
	if got := api.Last("ListAnomalies").Query.Get("workspaceId"); got != apitest.Workspace {
		t.Errorf("read the anomalies of the workspace %q, want the one named", got)
	}
}

func callsOf(t *testing.T, api *apitest.API, cs *mcp.ClientSession, served map[string]*mcp.Tool) map[string]sentCall {
	t.Helper()
	made := func(name string, args map[string]any) ([]string, bool) {
		before := len(api.Requests())
		if res := calls(t, cs, name, args); res.IsError {
			t.Errorf("%s %v was refused: %s", name, args, textOf(res))
			return nil, false
		}
		return sent(t, api.Requests()[before:]), true
	}
	all := map[string]sentCall{}
	for _, entry := range Catalog() {
		if entry.Capability == NoCapability {
			continue // the docs and the skills, which call no API
		}
		args := ownCall(t, entry)
		inputs := properties(t, served[entry.Name])
		own, ok := made(entry.Name, args)
		if !ok {
			continue
		}
		sentOf := sentCall{Call: own, With: map[string][]string{}}
		for _, name := range slices.Sorted(maps.Keys(inputs)) {
			if _, given := args[name]; given {
				continue
			}
			lines, ok := made(entry.Name, withArgument(t, entry.Name, args, inputs, name))
			if !ok {
				continue
			}
			var changed []string
			for _, line := range lines {
				if !slices.Contains(own, line) {
					changed = append(changed, line)
				}
			}
			for _, line := range own {
				if !slices.Contains(lines, line) {
					changed = append(changed, "- "+line)
				}
			}
			sentOf.With[name] = changed
			if len(changed) == 0 {
				t.Errorf("%s sends nothing else with %s", entry.Name, name)
			}
		}
		all[entry.Name] = sentOf
	}
	return all
}

// withArgument is args with one further argument of tool, and with what that argument is only taken with.
func withArgument(t *testing.T, tool string, args map[string]any, inputs map[string]*jsonschema.Schema, name string) map[string]any {
	t.Helper()
	with := maps.Clone(args)
	with[name] = argument(t, tool, name, inputs[name])
	for _, key := range []string{name, tool + "." + name} {
		for companion, value := range inputCompanions[key] {
			if value == nil {
				delete(with, companion)
			} else if inputs[companion] != nil && companion != name {
				with[companion] = value
			}
		}
	}
	return with
}

// ownCall is a tool's example or its entry in writeCalls, in the workspace the samples are of when the
// tool takes one.
func ownCall(t *testing.T, entry CatalogEntry) map[string]any {
	t.Helper()
	args, writes := writeCalls[entry.Name]
	if !writes {
		args, _ = entry.ExampleArgs(time.Date(2026, 10, 31, 0, 0, 0, 0, time.UTC), func(list string) string {
			prefix, isID := idPrefix(strings.TrimSuffix(strings.TrimPrefix(list, "list_"), "s") + "_id")
			if !isID {
				t.Fatalf("%s's example reads an id from %s, whose ids have no known prefix", entry.Name, list)
			}
			return sampleID(prefix)
		})
	}
	args = maps.Clone(args)
	if takes(t, entry.Name, "workspace_id") {
		args["workspace_id"] = apitest.Workspace
	}
	return args
}

// takes reports whether a tool has an argument of that name.
func takes(t *testing.T, tool, argument string) bool {
	t.Helper()
	tools := (&handlers{}).tools()
	i := slices.IndexFunc(tools, func(d toolDef) bool { return d.name == tool })
	if i < 0 {
		t.Fatalf("no tool is named %s", tool)
	}
	return inputSchema(tools[i].call.in).Properties[argument] != nil
}
