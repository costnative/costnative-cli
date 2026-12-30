package server

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/google/jsonschema-go/jsonschema"

	"github.com/costnative/costnative-cli/internal/apitest"
)

// changed is what a write sent under a field, as JSON.
func changed(t *testing.T, r apitest.Request, field string) string {
	t.Helper()
	raw, err := json.Marshal(r.Body[field])
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// budgetHolding is a budget API whose budget holds thresholds, each with a channel of its own.
func budgetHolding(t *testing.T, thresholds ...int) *apitest.API {
	t.Helper()
	api := newAPI(t)
	api.Answer("GetBudget", func(budget map[string]any) {
		alert := budget["alerts"].([]any)[0].(map[string]any)
		var alerts []any
		for _, percent := range thresholds {
			held := maps.Clone(alert)
			held["thresholdPercent"], held["basis"] = percent, "actual"
			alerts = append(alerts, held)
		}
		budget["alerts"] = alerts
	})
	return api
}

// The API replaces a budget's thresholds with the list it is sent. Adding or changing one sends every
// one the budget holds, a changed one with the channels of the one it replaces, and the version read.
func TestUpdateBudgetKeepsTheThresholdsItDoesNotName(t *testing.T) {
	api := budgetHolding(t, 50, 80)
	cs := session(t, api)
	for _, c := range []struct {
		args map[string]any
		want string
	}{
		{map[string]any{"add_alert_thresholds": []string{"100:forecast"}},
			`[{"basis":"actual","thresholdPercent":50},{"basis":"actual","thresholdPercent":80},{"basis":"forecast","thresholdPercent":100}]`},
		{map[string]any{"add_alert_thresholds": []string{"80", "90", "90"}},
			`[{"basis":"actual","thresholdPercent":50},{"basis":"actual","thresholdPercent":80},{"basis":"actual","thresholdPercent":90}]`},
		{map[string]any{"change_alert_thresholds": []string{"50=60"}},
			`[{"basis":"actual","channelIds":["` + channelID + `"],"thresholdPercent":60},{"basis":"actual","thresholdPercent":80}]`},
		{map[string]any{"change_alert_thresholds": []string{"80=90"}, "add_alert_thresholds": []string{"80"}},
			`[{"basis":"actual","thresholdPercent":50},{"basis":"actual","channelIds":["` + channelID + `"],"thresholdPercent":90}]`},
	} {
		args := maps.Clone(c.args)
		args["budget_id"] = budgetID
		if res := calls(t, cs, "update_budget", args); res.IsError {
			t.Errorf("%v was refused: %s", c.args, textOf(res))
			continue
		}
		sent := api.Last("UpdateBudget")
		if got := changed(t, sent, "alerts"); got != c.want {
			t.Errorf("%v sent the thresholds %s, want %s", c.args, got, c.want)
		}
		if len(sent.Body) != 1 {
			t.Errorf("%v also sent %v", c.args, sent.Body)
		}
	}
	if res := calls(t, cs, "update_budget", map[string]any{"budget_id": budgetID, "name": "Renamed"}); res.IsError {
		t.Fatal(textOf(res))
	}
	if _, sent := api.Last("UpdateBudget").Body["alerts"]; sent {
		t.Error("renaming a budget sent its thresholds")
	}
}

func TestUpdateBudgetRefusesAChangeItCannotMake(t *testing.T) {
	api := budgetHolding(t, 50, 80)
	cs := session(t, api)
	many := make([]string, 0, maxBudgetAlerts+1)
	for percent := range maxBudgetAlerts + 1 {
		many = append(many, fmt.Sprint(percent+1))
	}
	for name, c := range map[string]struct {
		args map[string]any
		want string
	}{
		"not a percent":                 {map[string]any{"add_alert_thresholds": []string{"80%"}}, `"80%"`},
		"not held=new":                  {map[string]any{"change_alert_thresholds": []string{"80"}}, "not held=new"},
		"one it does not hold":          {map[string]any{"change_alert_thresholds": []string{"70=90"}}, "does not hold"},
		"one it already holds":          {map[string]any{"change_alert_thresholds": []string{"50=80"}}, "already holds"},
		"one changed twice":             {map[string]any{"change_alert_thresholds": []string{"50=60", "50=70"}}, "twice"},
		"one made twice":                {map[string]any{"change_alert_thresholds": []string{"50=60", "80=60"}}, "twice"},
		"one made and added":            {map[string]any{"change_alert_thresholds": []string{"50=60"}, "add_alert_thresholds": []string{"60"}}, "adds too"},
		"more than it may hold":         {map[string]any{"add_alert_thresholds": many}, "at most"},
		"more changes than it may hold": {map[string]any{"change_alert_thresholds": many}, "at most"},
		"changed to no percent":         {map[string]any{"change_alert_thresholds": []string{"50=most"}}, `"most"`},
		"a forecast made and added": {map[string]any{"change_alert_thresholds": []string{"50=100:forecast"}, "add_alert_thresholds": []string{"100:forecast"}},
			"makes 100:forecast, which"},
	} {
		c.args["budget_id"] = budgetID
		if got := refused(t, calls(t, cs, "update_budget", c.args)); !strings.Contains(got, c.want) {
			t.Errorf("%s: %s, want it to say %q", name, got, c.want)
		}
	}
	if n := api.Count("UpdateBudget"); n != 0 {
		t.Errorf("a refused change wrote %d times", n)
	}
}

// merges are the updates that add to a list the API replaces whole: each reads the object first.
var merges = []struct {
	tool, argument, read, write, field string
}{
	{"update_budget", "add_alert_thresholds", "GetBudget", "UpdateBudget", "alerts"},
	{"update_cost_alert", "add_channel_ids", "GetCostAlert", "UpdateCostAlert", "channelIds"},
	{"update_report_schedule", "add_channel_ids", "GetReportSchedule", "UpdateReportSchedule", "channelIds"},
	{"update_virtual_tag", "add_rules", "GetVirtualTag", "UpdateVirtualTag", "rules"},
}

// An addition names the version it was merged into, so a change made between the read and the write is
// refused by the API rather than lost, and a refused read ends the call before anything is written.
func TestAnAdditionNeverLosesWhatTheObjectHolds(t *testing.T) {
	served := everyTool(t)
	for _, m := range merges {
		t.Run(m.tool, func(t *testing.T) {
			api := newAPI(t)
			cs := session(t, api)
			args := maps.Clone(writeCalls[m.tool])
			delete(args, "name")
			delete(args, "key")
			args[m.argument] = argument(t, m.tool, m.argument, properties(t, served[m.tool])[m.argument])
			held := api.Sample(m.read)[m.field].([]any)

			if res := calls(t, cs, m.tool, args); res.IsError {
				t.Fatalf("refused: %s", textOf(res))
			}
			sent := api.Last(m.write)
			if got := sent.Header.Get("If-Match"); got != apitest.ETag {
				t.Errorf("the update names the version %q, want the one read, %s", got, apitest.ETag)
			}
			if got, _ := sent.Body[m.field].([]any); len(got) < len(held) {
				t.Errorf("the update sent %d of the %d %s the object holds", len(got), len(held), m.field)
			}

			before := api.Count(m.write)
			api.Refuse(m.read, http.StatusNotFound, "not_found", "Not found")
			if got := failure(t, calls(t, cs, m.tool, args)); got.Code != "not_found" {
				t.Errorf("a refused read said %+v", got)
			}
			if api.Count(m.write) != before {
				t.Error("a refused read was followed by a write")
			}
		})
	}
}

// An update names what changes. One that names nothing is refused before the API is asked.
func TestAnUpdateThatChangesNothingIsRefused(t *testing.T) {
	api := newAPI(t)
	cs := session(t, api)
	served := everyTool(t)
	for _, entry := range Catalog() {
		if !strings.HasPrefix(entry.Name, "update_") {
			continue
		}
		args := map[string]any{}
		for _, required := range inputOf(t, served[entry.Name]).Required {
			args[required] = writeCalls[entry.Name][required]
		}
		if got := refused(t, calls(t, cs, entry.Name, args)); !strings.Contains(got, errNothingToChange.Error()) {
			t.Errorf("%s naming nothing to change said %s", entry.Name, got)
		}
	}
	if requests := api.Requests(); len(requests) != 0 {
		t.Errorf("refused calls reached the API: %v", sent(t, requests))
	}
}

// emptyOf is the empty value of an argument of schema's type.
func emptyOf(schema *jsonschema.Schema) (any, bool) {
	switch types := append(slices.Clone(schema.Types), schema.Type); {
	case slices.Contains(types, "string"):
		return "", true
	case slices.Contains(types, "array"):
		return []any{}, true
	}
	return nil, false
}

// "Remove the filter" makes an assistant send an empty filter. A tool that left it out and answered the
// object as stored would have the assistant tell the user that the filter is gone.
func TestAnUpdateNeverDropsAnEmptyValue(t *testing.T) {
	api := newAPI(t)
	cs := session(t, api)
	served := everyTool(t)
	for _, tool := range (&handlers{}).tools() {
		if tool.effect != updates {
			continue
		}
		own := ownCall(t, tool.catalogEntry())
		if res := calls(t, cs, tool.name, own); res.IsError {
			t.Fatalf("%s was refused: %s", tool.name, textOf(res))
		}
		whole := api.Requests()[len(api.Requests())-1].Body
		for name, schema := range properties(t, served[tool.name]) {
			empty, canBeEmpty := emptyOf(schema)
			if !canBeEmpty {
				continue
			}
			args := maps.Clone(own)
			args[name] = empty
			before := len(api.Requests())
			res := calls(t, cs, tool.name, args)
			requests := api.Requests()[before:]
			switch {
			case !res.IsError && reflect.DeepEqual(requests[len(requests)-1].Body, whole):
				t.Errorf("%s dropped the empty %s and answered success", tool.name, name)
			case res.IsError && !strings.Contains(textOf(res), `"status":4`) && (len(requests) != 0 || !strings.HasPrefix(textOf(res), name+" ")):
				t.Errorf("%s with an empty %s sent %v and said %s", tool.name, name, sent(t, requests), textOf(res))
			}
		}
	}
}

// clear takes a field away and is the only thing that does. Naming a field in both is refused, and an
// empty value is refused with the clear that does what it meant.
func TestClearTakesAFieldAwayAndIsRefusedBesideAValue(t *testing.T) {
	api := newAPI(t)
	cs := session(t, api)
	served := everyTool(t)
	tried := map[string]bool{}
	for _, c := range []struct{ tool, argument, write, field string }{
		{"update_note", "category", "UpdateNote", "category"},
		{"update_note", "end_date", "UpdateNote", "endDate"},
		{"update_budget", "message_note", "UpdateBudget", "messageNote"},
		{"update_budget", "notify_user_id", "UpdateBudget", "notifyUserId"},
		{"update_cost_alert", "group_by", "UpdateCostAlert", "groupBy"},
		{"update_cost_alert", "blocks", "UpdateCostAlert", "blocks"},
		{"update_cost_alert", "filter", "UpdateCostAlert", "filter"},
		{"update_cost_alert", "saved_filter_id", "UpdateCostAlert", "savedFilterId"},
		{"update_cost_alert", "days_of_week", "UpdateCostAlert", "condition.daysOfWeek"},
		{"update_cost_report", "filter", "UpdateCostReport", "filter"},
		{"update_cost_report", "saved_filter_id", "UpdateCostReport", "savedFilterId"},
		{"update_cost_report", "folder_id", "UpdateCostReport", "folderId"},
		{"update_cost_report", "unit_cost_business_metric_id", "UpdateCostReport", "settings.unitCost"},
		{"update_cost_report", "group_by", "UpdateCostReport", "groupBy"},
		{"update_dashboard", "description", "UpdateDashboard", "description"},
		{"update_dashboard", "owner_user_id", "UpdateDashboard", "ownerUserId"},
		{"update_dashboard", "tags", "UpdateDashboard", "tags"},
		{"update_dashboard", "group_by", "UpdateDashboard", "groupBy"},
		{"update_dashboard", "filter", "UpdateDashboard", "filter"},
		{"update_dashboard", "saved_filter_id", "UpdateDashboard", "savedFilterId"},
		{"update_dashboard", "comparison_mode", "UpdateDashboard", "comparisonMode"},
		{"update_dashboard", "cost_basis", "UpdateDashboard", "costBasis"},
		{"update_folder", "parent_folder_id", "UpdateFolder", "parentFolderId"},
		{"update_folder", "saved_filter_id", "UpdateFolder", "savedFilterId"},
		{"update_report_schedule", "blocks", "UpdateReportSchedule", "blocks"},
		{"update_savings_finding", "owner_name", "UpdateSavingsFinding", "ownerName"},
	} {
		tried[c.tool+" "+c.argument] = true
		inputs := properties(t, served[c.tool])
		args := map[string]any{"clear": []string{c.argument}}
		for _, required := range inputOf(t, served[c.tool]).Required {
			args[required] = writeCalls[c.tool][required]
		}
		if res := calls(t, cs, c.tool, args); res.IsError {
			t.Errorf("%s clearing %s was refused: %s", c.tool, c.argument, textOf(res))
			continue
		}
		// The API empties some lists rather than taking null for them.
		var none any
		if slices.Contains([]string{"blocks", "tags"}, c.field) || c.argument == "group_by" {
			none = []any{}
		}
		field, inner, nested := strings.Cut(c.field, ".")
		if nested {
			none = map[string]any{inner: none}
		}
		want := map[string]any{field: none}
		if body := api.Last(c.write).Body; !reflect.DeepEqual(body, want) {
			t.Errorf("%s clearing %s sent %v, want %v", c.tool, c.argument, body, want)
		}
		before := api.Count(c.write)
		args[c.argument] = argument(t, c.tool, c.argument, inputs[c.argument])
		if res := calls(t, cs, c.tool, args); !res.IsError || api.Count(c.write) != before {
			t.Errorf("%s with %s and clear %s wrote %v", c.tool, c.argument, c.argument, api.Last(c.write).Body)
		}
		delete(args, "clear")
		args[c.argument], _ = emptyOf(inputs[c.argument])
		if got, want := refused(t, calls(t, cs, c.tool, args)), `clear ["`+c.argument+`"]`; !strings.Contains(got, want) {
			t.Errorf("%s with an empty %s said %q, want it to name %s", c.tool, c.argument, got, want)
		}
	}
	for name, tool := range served {
		clear := properties(t, tool)["clear"]
		if clear == nil || !strings.HasPrefix(name, "update_") {
			continue
		}
		for _, value := range clear.Items.Enum {
			if !tried[fmt.Sprint(name, " ", value)] {
				t.Errorf("%s clears %v, which this test does not try", name, value)
			}
		}
	}
}

// Each default a dashboard lends its report widgets is cleared alone, beside what the call sets of the others.
func TestClearingADashboardsDefaultLeavesTheOthers(t *testing.T) {
	api := newAPI(t)
	cs := session(t, api)
	for _, c := range []struct{ args, want map[string]any }{
		{map[string]any{"comparison_mode": "previousPeriod", "clear": []string{"group_by"}}, map[string]any{"comparisonMode": "previousPeriod", "groupBy": []any{}}},
		{map[string]any{"cost_basis": "billed", "clear": []string{"comparison_mode"}}, map[string]any{"costBasis": "billed", "comparisonMode": nil}},
		{map[string]any{"clear": []string{"group_by", "cost_basis"}}, map[string]any{"groupBy": []any{}, "costBasis": nil}},
	} {
		args := c.args
		args["dashboard_id"] = dashboardID
		if res := calls(t, cs, "update_dashboard", args); res.IsError {
			t.Errorf("%v was refused: %s", args, textOf(res))
			continue
		}
		if got := api.Last("UpdateDashboard").Body; !reflect.DeepEqual(got, c.want) {
			t.Errorf("%v sent %v, want %v", args, got, c.want)
		}
	}
}

// A setting named beside the unit cost taken away goes with it.
func TestClearingAReportsUnitCostKeepsTheSettingsNamed(t *testing.T) {
	api := newAPI(t)
	args := map[string]any{"cost_report_id": reportID, "show_forecast": true, "clear": []string{"unit_cost_business_metric_id"}}
	if res := calls(t, session(t, api), "update_cost_report", args); res.IsError {
		t.Fatal(textOf(res))
	}
	if got, want := changed(t, api.Last("UpdateCostReport"), "settings"), `{"showForecast":true,"unitCost":null}`; got != want {
		t.Errorf("sent the settings %s, want %s", got, want)
	}
}

func TestUpdatingAReportSaysHowItShowsSharedCost(t *testing.T) {
	api := newAPI(t)
	args := map[string]any{"cost_report_id": reportID, "group_by": []string{"segment"}, "shared_cost_display": "split"}
	if res := calls(t, session(t, api), "update_cost_report", args); res.IsError {
		t.Fatal(textOf(res))
	}
	if got, want := changed(t, api.Last("UpdateCostReport"), "settings"), `{"sharedCostDisplay":"split"}`; got != want {
		t.Errorf("sent the settings %s, want %s", got, want)
	}
}

// alertOf is writeCalls' new cost alert in the samples' workspace, with changes to it, nil taking an
// argument away.
func alertOf(changes map[string]any) map[string]any {
	args := maps.Clone(writeCalls["create_cost_alert"])
	args["workspace_id"] = apitest.Workspace
	for name, value := range changes {
		if value == nil {
			delete(args, name)
		} else {
			args[name] = value
		}
	}
	return args
}

// A new condition on usage carries the one unit it counts, and one on cost none.
func TestCreateCostAlertSendsTheUsageUnit(t *testing.T) {
	for measure, unit := range map[string]any{"usage": "Tokens", "cost": nil} {
		api := newAPI(t)
		more := map[string]any{"measure": measure}
		if unit != nil {
			more["usage_unit"] = unit
		}
		if res := calls(t, session(t, api), "create_cost_alert", alertOf(more)); res.IsError {
			t.Fatalf("%s was refused: %s", measure, textOf(res))
		}
		condition, _ := api.Last("CreateCostAlert").Body["condition"].(map[string]any)
		if condition["measure"] != measure || condition["usageUnit"] != unit {
			t.Errorf("condition = %v, want %s in %v", condition, measure, unit)
		}
	}
}

// An alert's threshold is replaced whole and its condition and unit cost field by field, so each update
// sends what the call names and takes away only what the named value cannot stand beside.
func TestUpdateCostAlertChangesOnlyWhatItNames(t *testing.T) {
	api := newAPI(t)
	cs := session(t, api)
	for _, c := range []struct {
		args        map[string]any
		field, want string
	}{
		{map[string]any{"threshold_percent": 20}, "threshold", `{"percent":20}`},
		{map[string]any{"direction": "decreases"}, "condition", `{"direction":"decreases"}`},
		{map[string]any{"comparison_mode": "none"}, "condition", `{"comparisonFilter":null,"comparisonMode":"none","shiftDays":null}`},
		{map[string]any{"comparison_mode": "shiftDays", "shift_days": 7}, "condition", `{"comparisonFilter":null,"comparisonMode":"shiftDays","shiftDays":7}`},
		{map[string]any{"period_to_date": "month"}, "condition", `{"periodToDate":"month","rollingDays":null}`},
		{map[string]any{"measure": "usage", "usage_unit": "Tokens"}, "condition", `{"measure":"usage","usageUnit":"Tokens"}`},
		{map[string]any{"usage_unit": "Hours"}, "condition", `{"usageUnit":"Hours"}`},
		{map[string]any{"measure": "cost"}, "condition", `{"measure":"cost"}`},
		{map[string]any{"unit_cost_scale": 1000}, "unitCost", `{"scale":1000}`},
		{map[string]any{"min_amount": "0"}, "minAmount", `null`},
		{map[string]any{"min_spend": "0.00"}, "minSpend", `null`},
		{map[string]any{"min_spend": "20"}, "minSpend", `"20"`},
		{map[string]any{"new_value_days": 0}, "newValueDays", `null`},
	} {
		args := maps.Clone(c.args)
		args["cost_alert_id"] = alertID
		if res := calls(t, cs, "update_cost_alert", args); res.IsError {
			t.Errorf("%v was refused: %s", c.args, textOf(res))
			continue
		}
		sent := api.Last("UpdateCostAlert")
		if _, named := sent.Body[c.field]; !named || changed(t, sent, c.field) != c.want || len(sent.Body) != 1 {
			t.Errorf("%v sent %v, want %s alone as %s", c.args, sent.Body, c.field, c.want)
		}
	}
}

// A report's comparison is replaced whole and its unit cost field by field.
func TestUpdateCostReportSettingsSendWhatTheyName(t *testing.T) {
	api := newAPI(t)
	cs := session(t, api)
	args := map[string]any{"cost_report_id": reportID, "comparison_mode": "previousPeriod", "unit_cost_business_metric_id": sampleID("bmt")}
	if res := calls(t, cs, "update_cost_report", args); res.IsError {
		t.Fatal(textOf(res))
	}
	want := `{"comparison":{"mode":"previousPeriod"},"unitCost":{"businessMetricId":"` + sampleID("bmt") + `"}}`
	if got := changed(t, api.Last("UpdateCostReport"), "settings"); got != want {
		t.Errorf("the settings sent are %s, want %s", got, want)
	}
}

// The report's target band and the name of its unit cost line have no argument here, so a call that
// changed another setting and dropped them could not put them back.
func TestUpdateCostReportOfOneSettingSendsThatSettingAlone(t *testing.T) {
	api := newAPI(t)
	cs := session(t, api)
	if res := calls(t, cs, "update_cost_report", map[string]any{"cost_report_id": reportID, "show_forecast": true}); res.IsError {
		t.Fatal(textOf(res))
	}
	raw, err := json.Marshal(api.Last("UpdateCostReport").Body)
	if err != nil {
		t.Fatal(err)
	}
	if want := `{"settings":{"showForecast":true}}`; string(raw) != want {
		t.Errorf("the body sent is %s, want %s", raw, want)
	}
}

// A budget has no channels of its own: every threshold a create sends carries the ones it names, and a
// create that names no threshold still notifies them.
func TestCreateBudgetGivesEveryThresholdTheChannels(t *testing.T) {
	api := newAPI(t)
	cs := session(t, api)
	channels := `"channelIds":["` + channelID + `"]`
	for _, c := range []struct {
		thresholds []string
		want       string
	}{
		{[]string{"80", "100:forecast"}, `[{"basis":"actual",` + channels + `,"thresholdPercent":80},{"basis":"forecast",` + channels + `,"thresholdPercent":100}]`},
		{nil, `[{"basis":"actual",` + channels + `,"thresholdPercent":50},{"basis":"actual",` + channels + `,"thresholdPercent":80},{"basis":"actual",` + channels + `,"thresholdPercent":100}]`},
	} {
		args := map[string]any{"workspace_id": apitest.Workspace, "name": "Platform", "currency": "USD", "amount": "5000", "channel_ids": []string{channelID}}
		if c.thresholds != nil {
			args["alert_thresholds"] = c.thresholds
		}
		if res := calls(t, cs, "create_budget", args); res.IsError {
			t.Errorf("%v was refused: %s", c.thresholds, textOf(res))
			continue
		}
		if got := changed(t, api.Last("CreateBudget"), "alerts"); got != c.want {
			t.Errorf("%v sent the thresholds %s, want %s", c.thresholds, got, c.want)
		}
	}
}

// The API gives a budget without a currency the workspace's, so the tool sends none rather than ask for one.
func TestCreateBudgetLeavesTheCurrencyToTheWorkspace(t *testing.T) {
	api := newAPI(t)
	cs := session(t, api)
	args := map[string]any{"workspace_id": apitest.Workspace, "name": "Platform", "amount": "5000"}
	if res := calls(t, cs, "create_budget", args); res.IsError {
		t.Fatalf("a budget without a currency was refused: %s", textOf(res))
	}
	if currency, sent := api.Last("CreateBudget").Body["currency"]; sent {
		t.Errorf("a budget without a currency sent %v", currency)
	}
	args["currency"] = "EUR"
	if res := calls(t, cs, "create_budget", args); res.IsError {
		t.Fatalf("a budget in euros was refused: %s", textOf(res))
	}
	if got := api.Last("CreateBudget").Body["currency"]; got != "EUR" {
		t.Errorf("a budget in euros sent the currency %v", got)
	}
}

// Taking an owner away sends null, not an empty name, which the API refuses.
func TestUpdateSavingsFindingSendsTheOwnerOrNull(t *testing.T) {
	for want, arg := range map[string]map[string]any{
		`"Platform"`: {"owner_name": "Platform"},
		"null":       {"clear": []string{"owner_name"}},
	} {
		api := newAPI(t)
		args := map[string]any{"savings_finding_id": sampleID("sav")}
		maps.Copy(args, arg)
		if res := calls(t, session(t, api), "update_savings_finding", args); res.IsError {
			t.Fatal(textOf(res))
		}
		if got := changed(t, api.Last("UpdateSavingsFinding"), "ownerName"); got != want {
			t.Errorf("%v sent the owner %s, want %s", arg, got, want)
		}
	}
}

// Each status goes to the one operation, the reason with ignored alone.
func TestUpdateAnomalySendsTheStatusAndTheReasonIgnoringTakes(t *testing.T) {
	for _, status := range []string{"open", "acknowledged", "archived", "ignored"} {
		api := newAPI(t)
		args := map[string]any{"anomaly_id": sampleID("ano"), "status": status}
		want := map[string]any{"status": status}
		if status == "ignored" {
			args["ignore_reason"] = "A planned load test"
			want["ignoreReason"] = "A planned load test"
		}
		if res := calls(t, session(t, api), "update_anomaly", args); res.IsError {
			t.Fatalf("%s: %s", status, textOf(res))
		}
		if got := api.Last("UpdateAnomaly").Body; !maps.Equal(got, want) {
			t.Errorf("%s sent %v, want %v", status, got, want)
		}
	}
}

// The day of the change is sent when named and left to the API otherwise.
func TestImplementingASavingsFindingSendsTheDayNamed(t *testing.T) {
	for _, day := range []string{"", "2026-12-20"} {
		api := newAPI(t)
		args := map[string]any{"savings_finding_id": sampleID("sav"), "status": "implemented"}
		if day != "" {
			args["implemented_date"] = day
		}
		if res := calls(t, session(t, api), "set_savings_finding_status", args); res.IsError {
			t.Fatal(textOf(res))
		}
		if got, _ := api.Last("ImplementSavingsFinding").Body["implementedDate"].(string); got != day {
			t.Errorf("the day %q was sent as %q", day, got)
		}
	}
}

// Two values of one hour differ by their labels alone, so each is sent with its own, and an hour as the
// instant it is in UTC.
func TestImportedMetricValuesKeepTheirHourAndLabels(t *testing.T) {
	api := newAPI(t)
	args := map[string]any{"business_metric_id": sampleID("bmt"), "values": []any{
		map[string]any{"date": "2026-10-01", "amount": "42", "hour": "2026-10-01T10:00:00+02:00", "labels": map[string]any{"region": "eu"}},
		map[string]any{"date": "2026-10-01", "amount": "7"},
	}}
	if res := calls(t, session(t, api), "import_business_metric_values", args); res.IsError {
		t.Fatal(textOf(res))
	}
	want := `[{"amount":"42","date":"2026-10-01","hour":"2026-10-01T08:00:00Z","labels":{"region":"eu"}},{"amount":"7","date":"2026-10-01"}]`
	if got := changed(t, api.Last("ImportBusinessMetricValues"), "values"); got != want {
		t.Errorf("sent the values %s, want %s", got, want)
	}
}

// Each answer to a savings finding is an operation of its own, and a decline alone carries its reason.
func TestSetSavingsFindingStatusCallsTheAnswersOperation(t *testing.T) {
	for status, operation := range map[string]string{
		"accepted": "AcceptSavingsFinding", "implemented": "ImplementSavingsFinding", "declined": "DeclineSavingsFinding",
	} {
		api := newAPI(t)
		args := map[string]any{"savings_finding_id": sampleID("sav"), "status": status}
		if status == "declined" {
			args["reason"] = "Needed for the launch"
		}
		if res := calls(t, session(t, api), "set_savings_finding_status", args); res.IsError {
			t.Errorf("%s was refused: %s", status, textOf(res))
		}
		requests := api.Requests()
		if len(requests) != 1 || requests[0].Operation != operation || requests[0].Body["reason"] != args["reason"] {
			t.Errorf("%s made the requests %v, want %s alone", status, sent(t, requests), operation)
		}
	}
}

// The API refuses these too. The tool says it in the arguments' own names, before a request.
func TestAnIncompleteWriteIsRefusedBeforeTheAPIIsAsked(t *testing.T) {
	api := newAPI(t)
	cs := session(t, api)
	for _, c := range []struct {
		tool string
		args map[string]any
		want string
	}{
		{"create_dashboard_widget", map[string]any{"dashboard_id": dashboardID, "title": "Note", "text_content": "Hi", "position_x": 0, "position_y": 0}, errPartialPosition.Error()},
		{"create_dashboard_widget", map[string]any{"dashboard_id": dashboardID, "title": "Spend"}, errOneWidgetContent.Error()},
		{"create_dashboard_widget", map[string]any{"dashboard_id": dashboardID, "title": "Spend", "cost_report_id": reportID, "text_content": "Hi"}, errOneWidgetContent.Error()},
		{"create_dashboard_widget", map[string]any{"dashboard_id": dashboardID, "title": "Spend", "budget_id": sampleID("bud"), "palette": "vivid"}, errOptionsOfAReport.Error()},
		{"create_dashboard_widget", map[string]any{"dashboard_id": dashboardID, "title": "Note", "text_content": "Hi", "display": "kpi"}, errTextTakesNoOption.Error()},
		{"update_dashboard_widget", map[string]any{"dashboard_id": dashboardID, "widget_id": sampleID("wdg"), "text_content": "Hi", "display": "kpi"}, errContentAndReport.Error()},
		{"set_savings_finding_status", map[string]any{"savings_finding_id": sampleID("sav"), "status": "declined"}, errDeclineReason.Error()},
		{"set_savings_finding_status", map[string]any{"savings_finding_id": sampleID("sav"), "status": "accepted", "reason": "Now"}, errDeclineReason.Error()},
		{"set_savings_finding_status", map[string]any{"savings_finding_id": sampleID("sav"), "status": "accepted", "implemented_date": "2026-12-20"}, errImplementedDate.Error()},
		{"update_anomaly", map[string]any{"anomaly_id": sampleID("ano"), "status": "ignored"}, errIgnoreReason.Error()},
		{"update_anomaly", map[string]any{"anomaly_id": sampleID("ano"), "status": "open", "ignore_reason": "Not taken"}, errIgnoreReason.Error()},
		{"create_note", map[string]any{"workspace_id": apitest.Workspace, "text": "Deploy", "context": []string{"service"}}, "not key=value"},
		{"create_note", map[string]any{"workspace_id": apitest.Workspace, "text": "Deploy", "occurred_at": "yesterday"}, "occurred_at takes an RFC 3339 instant"},
		{"create_cost_alert", alertOf(map[string]any{"unit_cost_label_filter": []string{"region"}}), errUnitCostLabel.Error()},
		{"create_cost_alert", alertOf(map[string]any{"unit_cost_label_filter": []string{"region=eu"}}), errUnitCostMetric.Error()},
		{"create_cost_alert", alertOf(map[string]any{"threshold_amount": nil}), errOneThreshold.Error()},
		{"create_cost_alert", alertOf(map[string]any{"threshold_percent": 20}), errOneThreshold.Error()},
		{"update_cost_alert", map[string]any{"cost_alert_id": alertID, "threshold_amount": "100", "threshold_percent": 20}, errOneThreshold.Error()},
		{"create_cost_alert", alertOf(map[string]any{"measure": nil}), errConditionIncomplete.Error()},
		{"create_cost_alert", map[string]any{"workspace_id": apitest.Workspace, "name": "EC2", "type": "cost", "threshold_amount": "100"}, errConditionIncomplete.Error()},
		{"update_cost_alert", map[string]any{"cost_alert_id": alertID, "is_enabled": false, "resumes_at": "tomorrow"}, "resumes_at takes an RFC 3339 instant"},
		{"update_cost_alert", map[string]any{"cost_alert_id": alertID, "connection_ids": []string{}}, "connection_ids is empty: leave it out to keep what is stored"},
		{"update_cost_alert", map[string]any{"cost_alert_id": alertID, "unit_cost_business_metric_id": sampleID("bmt"), "unit_cost_label_filter": []string{"region"}}, errUnitCostLabel.Error()},
		{"create_budget", map[string]any{"workspace_id": apitest.Workspace, "name": "Platform", "currency": "USD", "amount": "5000", "alert_thresholds": []string{"most"}}, `"most"`},
		{"import_business_metric_values", map[string]any{"business_metric_id": sampleID("bmt"), "values": []any{
			map[string]any{"date": "2026-10-01", "amount": "1"}, map[string]any{"date": "2026-10-01", "amount": "2", "hour": "noon"}}}, "values[1].hour takes an RFC 3339 instant"},
		{"create_report_schedule", map[string]any{"workspace_id": apitest.Workspace, "name": "Monday", "frequency": "weekly", "channel_ids": []string{channelID}}, errOneDelivered.Error()},
		{"send_report_schedule", map[string]any{"report_schedule_id": sampleID("crs"), "channel_ids": []string{channelID}}, errChannelsWithoutRun.Error()},
		{"set_team_default_dashboard", map[string]any{"team_id": sampleID("team")}, errDashboardOrClear.Error()},
	} {
		if got := refused(t, calls(t, cs, c.tool, c.args)); !strings.Contains(got, c.want) {
			t.Errorf("%s %v said %s, want %q", c.tool, c.args, got, c.want)
		}
	}
	if requests := api.Requests(); len(requests) != 0 {
		t.Errorf("refused calls reached the API: %v", sent(t, requests))
	}
}

// A widget is created and changed under the member of what it shows. A display named alone fits three of
// them, so the widget is read first, and no other change asks for that read.
func TestAWidgetIsWrittenUnderWhatItShows(t *testing.T) {
	api := newAPI(t)
	cs := session(t, api)
	budgetID, viewID := sampleID("bud"), sampleID("svw")
	place := map[string]any{"dashboard_id": dashboardID, "title": "Spend", "position_x": 0, "position_y": 0, "position_width": 6, "position_height": 4}
	for name, c := range map[string]struct {
		args map[string]any
		want map[string]any
	}{
		"a report": {map[string]any{"cost_report_id": reportID, "display": "table", "table_limit": 5},
			map[string]any{"costReport": map[string]any{"costReportId": reportID, "display": "table", "options": map[string]any{"table": map[string]any{"limit": float64(5)}}}}},
		"a budget":       {map[string]any{"budget_id": budgetID}, map[string]any{"budget": map[string]any{"budgetId": budgetID}}},
		"a savings view": {map[string]any{"savings_view_id": viewID, "display": "kpi"}, map[string]any{"savingsView": map[string]any{"savingsViewId": viewID, "display": "kpi"}}},
		"a text":         {map[string]any{"text_content": "Hi"}, map[string]any{"text": map[string]any{"content": "Hi"}}},
	} {
		args := maps.Clone(place)
		maps.Copy(args, c.args)
		if res := calls(t, cs, "create_dashboard_widget", args); res.IsError {
			t.Fatalf("%s was refused: %s", name, textOf(res))
		}
		c.want["title"], c.want["position"] = "Spend", map[string]any{"x": float64(0), "y": float64(0), "width": float64(6), "height": float64(4)}
		if got := api.Last("CreateDashboardWidget").Body; !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s was created with %v, want %v", name, got, c.want)
		}
	}

	change := func(args map[string]any) map[string]any {
		t.Helper()
		whole := map[string]any{"dashboard_id": dashboardID, "widget_id": sampleID("wdg")}
		maps.Copy(whole, args)
		if res := calls(t, cs, "update_dashboard_widget", whole); res.IsError {
			t.Fatalf("%v was refused: %s", args, textOf(res))
		}
		return api.Last("UpdateDashboardWidget").Body
	}
	if got, want := change(map[string]any{"display": "table", "table_limit": 5}),
		map[string]any{"costReport": map[string]any{"display": "table", "options": map[string]any{"table": map[string]any{"limit": float64(5)}}}}; !reflect.DeepEqual(got, want) {
		t.Errorf("a report's options sent %v, want %v", got, want)
	}
	if got, want := change(map[string]any{"text_content": "Bye"}), map[string]any{"text": map[string]any{"content": "Bye"}}; !reflect.DeepEqual(got, want) {
		t.Errorf("a text sent %v, want %v", got, want)
	}
	if read := api.Count("GetDashboardWidget"); read != 0 {
		t.Errorf("read the widget %d times where the arguments say what it shows", read)
	}
	for _, kind := range []string{"costReport", "budget", "savingsView"} {
		api.Answer("GetDashboardWidget", func(answer map[string]any) { answer["type"] = kind })
		if got, want := change(map[string]any{"display": "kpi"}), map[string]any{kind: map[string]any{"display": "kpi"}}; !reflect.DeepEqual(got, want) {
			t.Errorf("a %s's display sent %v, want %v", kind, got, want)
		}
	}
	api.Answer("GetDashboardWidget", func(answer map[string]any) { answer["type"] = "text" })
	res := calls(t, cs, "update_dashboard_widget", map[string]any{"dashboard_id": dashboardID, "widget_id": sampleID("wdg"), "display": "kpi"})
	if got := refused(t, res); got != errTextTakesNoOption.Error() {
		t.Errorf("a text's display said %s", got)
	}
	// The API said what the widget shows, so the call was no wrong one by itself.
	if _, wrong := Refused(res); wrong {
		t.Error("a refusal that follows from the API's answer is marked as a wrong call")
	}
}

// A team's default is taken away in the workspace it is set in, which the caller cannot name twice.
func TestClearingATeamsDefaultFindsItsWorkspace(t *testing.T) {
	api := newAPI(t)
	cs := session(t, api)
	clearing := map[string]any{"team_id": sampleID("team"), "clear": []string{"dashboard_id"}}
	access := func(defaults ...string) {
		api.Answer("ListTeamWorkspaceAccess", func(answer map[string]any) {
			one := answer["data"].([]any)[0].(map[string]any)
			var data []any
			for i, dashboard := range defaults {
				row := maps.Clone(one)
				row["workspaceId"], row["defaultDashboardId"] = []string{apitest.Workspace, apitest.OtherWorkspace}[i], nil
				if dashboard != "" {
					row["defaultDashboardId"] = dashboard
				}
				data = append(data, row)
			}
			answer["data"] = data
		})
	}
	access("", dashboardID)
	if res := calls(t, cs, "set_team_default_dashboard", clearing); res.IsError {
		t.Fatalf("refused: %s", textOf(res))
	}
	if got := api.Last("UpdateTeamWorkspaceAccess").Path; !strings.Contains(got, apitest.OtherWorkspace) {
		t.Errorf("the default was taken away at %s, want in the workspace that has one", got)
	}
	written := api.Count("UpdateTeamWorkspaceAccess")
	api.Refuse("ListTeamWorkspaceAccess", http.StatusNotFound, "not_found", "No team")
	if ae := failure(t, calls(t, cs, "set_team_default_dashboard", clearing)); ae.Detail != "No team" || api.Count("UpdateTeamWorkspaceAccess") != written {
		t.Errorf("a team the API refuses said %+v after %d writes", ae, api.Count("UpdateTeamWorkspaceAccess")-written)
	}
	access("", "")
	if got := refused(t, calls(t, cs, "set_team_default_dashboard", clearing)); got != errNoTeamDefault.Error() {
		t.Errorf("a team without a default said %s", got)
	}
	access(dashboardID, dashboardID)
	if got := refused(t, calls(t, cs, "set_team_default_dashboard", clearing)); !strings.HasPrefix(got, errSeveralTeamDefault.Error()) {
		t.Errorf("a team with two defaults said %s", got)
	}
}

// A create answers the whole object, so one request makes it and nothing reads it back.
func TestACreateIsOneRequest(t *testing.T) {
	for _, entry := range Catalog() {
		if !strings.HasPrefix(entry.Name, "create_") {
			continue
		}
		api := newAPI(t)
		args := ownCall(t, entry)
		if entry.Name == "create_dashboard_widget" {
			// Without its place the tool first reads what the widget goes below.
			maps.Copy(args, map[string]any{"position_x": 0, "position_y": 0, "position_width": 6, "position_height": 4})
		}
		res := calls(t, session(t, api), entry.Name, args)
		if answer := answered[map[string]any](t, res); answer["id"] == nil {
			t.Errorf("%s answered no id: %s", entry.Name, textOf(res))
		}
		if requests := api.Requests(); len(requests) != 1 || requests[0].Method != http.MethodPost {
			t.Errorf("%s made the requests %v, want one POST", entry.Name, sent(t, requests))
		}
	}
}

// A megabyte of entries is the most the hosted server's body bound lets through. Each call answers, or
// is refused, without comparing every entry with every other.
func TestAMegabyteOfEntriesIsRefusedBeforeTheRead(t *testing.T) {
	api := budgetHolding(t, 50)
	cs := session(t, api)
	entries := make([]string, 0, 120_000)
	for i := range cap(entries) {
		entries = append(entries, fmt.Sprint(i+1))
	}
	if got := refused(t, calls(t, cs, "update_budget", map[string]any{"budget_id": budgetID, "add_alert_thresholds": entries})); len(got) > 1000 {
		t.Errorf("the refusal repeats the call: %d bytes", len(got))
	}
	if n := api.Count("GetBudget"); n != 0 {
		t.Errorf("a call no budget could take read it %d times", n)
	}
	repeated := slices.Repeat([]string{"90"}, cap(entries))
	if res := calls(t, cs, "update_budget", map[string]any{"budget_id": budgetID, "add_alert_thresholds": repeated}); res.IsError {
		t.Errorf("one threshold named many times was refused: %.300s", textOf(res))
	}
	if got := changed(t, api.Last("UpdateBudget"), "alerts"); got != `[{"basis":"actual","thresholdPercent":50},{"basis":"actual","thresholdPercent":90}]` {
		t.Errorf("one threshold named many times sent %.300s", got)
	}
}
