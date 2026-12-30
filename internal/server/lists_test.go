package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/google/jsonschema-go/jsonschema"

	"github.com/costnative/costnative-cli/internal/apitest"
	"github.com/costnative/costnative-cli/internal/costnative"
)

const longName = "Costs of the cloud platform team in every production account of the company"

// lengthened is a sample value as long as customers make theirs: each free text a name of 75 characters,
// and each list of objects three of them.
func lengthened(value any) any {
	switch v := value.(type) {
	case string:
		if v == "text" {
			return longName
		}
	case map[string]any:
		for name, inner := range v {
			v[name] = lengthened(inner)
		}
	case []any:
		if len(v) == 1 {
			if row, isObject := v[0].(map[string]any); isObject {
				row = lengthened(row).(map[string]any)
				return []any{row, row, row}
			}
		}
		for i := range v {
			v[i] = lengthened(v[i])
		}
	}
	return value
}

// serves answers a list operation from count rows as the API pages them, row making the one at i from the
// sample.
func serves(t *testing.T, api *apitest.API, operation string, count int, row func(sample map[string]any, i int)) {
	t.Helper()
	path := api.Operations()[operation].Path
	api.Handle(operation, func(w http.ResponseWriter, r *http.Request) {
		number := func(name string, omitted int) int {
			if n, err := strconv.Atoi(r.URL.Query().Get(name)); err == nil {
				return n
			}
			return omitted
		}
		page, limit := number("page", 1), number("limit", 20)
		first, last := min((page-1)*limit, count), min(page*limit, count)
		answer := api.Sample(operation)
		rows := make([]any, 0, last-first)
		for i := first; i < last; i++ {
			sample := api.Sample(operation)["data"].([]any)[0].(map[string]any)
			row(sample, i)
			rows = append(rows, sample)
		}
		answer["data"] = rows
		if last < count {
			answer["links"].(map[string]any)["next"] = fmt.Sprintf("%s?page=%d&limit=%d", path, page+1, limit)
		}
		raw, err := json.Marshal(answer)
		if err != nil {
			t.Error(err)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(raw)
	})
}

// listOperation is the operation a list tool's page comes from.
func listOperation(name string) string {
	for id := range apiOperations {
		if snake(id) == name {
			return id
		}
	}
	return ""
}

var apiOperations map[string]apitest.Operation

// listTools are the list tools, each with its own call.
func listTools(t *testing.T) map[string]map[string]any {
	t.Helper()
	apiOperations = newAPI(t).Operations()
	lists := map[string]map[string]any{}
	for _, e := range Catalog() {
		if strings.HasPrefix(e.Name, "list_") {
			lists[e.Name] = ownCall(t, e)
		}
	}
	if len(lists) < 30 {
		t.Fatalf("the registry holds %d lists", len(lists))
	}
	return lists
}

// rowsOf are the rows of a list's answer.
func rowsOf(t *testing.T, answer map[string]any) []any {
	t.Helper()
	if rows, ok := answer[RowsMember].([]any); ok {
		return rows
	}
	t.Fatalf("the answer has no rows: %v", answer)
	return nil
}

// The model never sees an answer past maxResultChars, so no list passes it, however long its rows are and
// whatever page size is asked for.
func TestTheLongestListFitsOneAnswer(t *testing.T) {
	longest, most := "", 0
	for name, args := range listTools(t) {
		api := newAPI(t)
		serves(t, api, listOperation(name), 1000, func(row map[string]any, _ int) { lengthened(row) })
		cs := session(t, api)
		for _, limit := range []any{nil, 100} {
			if args["limit"] = limit; limit == nil {
				delete(args, "limit")
			}
			res := calls(t, cs, name, args)
			if res.IsError {
				t.Errorf("%s %v was refused: %s", name, args, textOf(res))
				continue
			}
			if n := len(textOf(res)); n > most {
				longest, most = name, n
			}
			if n := len(textOf(res)); n > maxResultChars {
				t.Errorf("%s with limit %v answers %d characters, past the %d an assistant reads", name, limit, n, maxResultChars)
			}
		}
	}
	t.Logf("the longest list is %s, %d characters", longest, most)
}

// Every list takes limit: the size asked for, at most the largest the API serves, and none below one.
func TestEveryListTakesALimit(t *testing.T) {
	api := newAPI(t)
	cs := session(t, api)
	for name, args := range listTools(t) {
		for asked, want := range map[int]string{1: "1", 100: "100", 1000: "100"} {
			args["limit"] = asked
			if res := calls(t, cs, name, args); res.IsError {
				t.Errorf("%s with limit %d was refused: %s", name, asked, textOf(res))
				break
			}
			if got := api.Last(listOperation(name)).Query.Get("limit"); got != want {
				t.Errorf("%s with limit %d asked the API for %s, want %s", name, asked, got, want)
			}
		}
		args["limit"] = 0
		if res := calls(t, cs, name, args); !res.IsError {
			t.Errorf("%s took limit 0", name)
		}
	}
}

// Following nextPage, with nextLimit from the answer that names one, reads every row once, whatever part
// of a page fitted, and a page that was cut always leads on.
func TestAWalkReadsEveryRowOnce(t *testing.T) {
	const count = 260
	for name, args := range listTools(t) {
		api := newAPI(t)
		var column string
		serves(t, api, listOperation(name), count, func(row map[string]any, i int) {
			lengthened(row)
			// Rows of uneven length cut the pages at uneven places.
			for _, field := range []string{"name", "title", "text", "key", "subject", "repository", "serviceName", "groupValue", "resourceName", "value"} {
				if _, isText := row[field].(string); isText {
					row[field] = fmt.Sprintf("%d %s", i, strings.Repeat("x", 40+i%7*60))
					column = field
					return
				}
			}
		})
		cs := session(t, api)
		var read []string
		pages := 0
		for page := 1; page > 0 && pages < 100; pages++ {
			args["page"] = page
			answer := answered[map[string]any](t, calls(t, cs, name, args))
			for _, row := range rowsOf(t, answer) {
				id, _, _ := strings.Cut(fmt.Sprint(row.(map[string]any)[column]), " ")
				read = append(read, id)
			}
			next, _ := answer["nextPage"].(float64)
			if page = int(next); page > 0 {
				if limit, cut := answer["nextLimit"].(float64); cut {
					args["limit"] = int(limit)
				}
			}
		}
		if len(read) != count {
			t.Errorf("a walk of %s read %d rows in %d calls, want %d", name, len(read), pages, count)
			continue
		}
		if column == "" {
			continue
		}
		for i, id := range read {
			if id != strconv.Itoa(i) {
				t.Errorf("row %d of a walk of %s is row %s", i, name, id)
				break
			}
		}
	}
}

// A page that is whole says nothing of a limit, and an empty list is an empty list.
func TestAPageThatFitsIsNotCut(t *testing.T) {
	api := newAPI(t)
	cs := session(t, api)
	args := map[string]any{"workspace_id": apitest.Workspace, "limit": 2}
	serves(t, api, "ListBudgets", 3, func(map[string]any, int) {})
	if answer := answered[map[string]any](t, calls(t, cs, "list_budgets", args)); len(rowsOf(t, answer)) != 2 || answer["nextPage"] != 2.0 || answer["nextLimit"] != nil {
		t.Errorf("a page of two answered %v", answer)
	}
	args["page"] = 2
	if answer := answered[map[string]any](t, calls(t, cs, "list_budgets", args)); len(rowsOf(t, answer)) != 1 || answer["nextPage"] != nil {
		t.Errorf("the last page answered %v", answer)
	}
	serves(t, api, "ListBudgets", 0, func(map[string]any, int) {})
	if got := textOf(calls(t, cs, "list_budgets", map[string]any{"workspace_id": apitest.Workspace})); got != `{"data":[]}` {
		t.Errorf("an empty list answered %s", got)
	}
}

// singular is the one object of a list named plural.
func singular(plural string) string {
	if stem, ok := strings.CutSuffix(plural, "ies"); ok {
		return stem + "y"
	}
	if strings.HasSuffix(plural, "status") {
		return plural
	}
	return strings.TrimSuffix(plural, "s")
}

// listsReadingNone are the lists whose object has a read of its own that they do not offer, each with why.
var listsReadingNone = map[string]string{
	"list_workspaces":                  "get_workspace_context reads one, by the same id",
	"list_teams":                       "a team read by its ID names its members, who are not an assistant's to read",
	"list_notification_channels":       "a channel read by its ID holds its settings, which can hold a secret",
	"list_tag_keys":                    "the list carries the whole object, and no other tool answers its ID",
	"list_bigquery_jobs":               "get_bigquery_job reads one, which takes its project and location too",
	"list_cost_report_recorded_months": "month reads one, since a recorded month has no ID",
	"list_cost_adjustments":            "the list carries the whole object, and no other tool answers its ID",
}

// A list whose object has a read of its own answers one object by its ID, whole and whatever else the call
// names, and in a page the short row that has the fields to pick one by.
func TestAListReadsOneObjectWholeByItsID(t *testing.T) {
	api := newAPI(t)
	cs := session(t, api)
	excused := map[string]bool{}
	readsOne := map[string]string{}
	for _, e := range Catalog() {
		readsOne[e.Name] = e.ReadsOne
	}
	for name, args := range listTools(t) {
		object := singular(strings.TrimPrefix(name, "list_"))
		get := ""
		for id, op := range api.Operations() {
			if snake(id) == "get_"+object && op.Method == http.MethodGet {
				get = id
			}
		}
		argument := readsOne[name]
		if get == "" {
			continue // a list of events, values or rows, which have no read of their own
		}
		if !strings.HasSuffix(argument, "_id") {
			if excused[name] = true; listsReadingNone[name] == "" {
				t.Errorf("%s takes no ID, though %s reads one", name, get)
			}
			continue
		}
		prefix, _ := idPrefix(argument)
		short := rowsOf(t, answered[map[string]any](t, calls(t, cs, name, args)))[0].(map[string]any)
		args[argument], args["page"], args["limit"] = sampleID(prefix), 9, 1
		if takes(t, name, "start_date") {
			args["start_date"], args["end_date"] = "2026-10-01", "2026-10-31"
		}
		before := api.Count(listOperation(name))
		answer := answered[map[string]any](t, calls(t, cs, name, args))
		one := rowsOf(t, answer)
		if len(one) != 1 || answer["nextPage"] != nil || api.Count(listOperation(name)) != before {
			t.Errorf("%s with an ID beside other arguments answered %d rows, next page %v", name, len(one), answer["nextPage"])
			continue
		}
		whole, stored := one[0].(map[string]any), api.Sample(get)
		for field := range stored {
			if _, ok := whole[field]; !ok && stored[field] != nil {
				t.Errorf("%s by its ID leaves out %s", name, field)
			}
		}
		if len(short) >= len(whole) {
			t.Errorf("a row of %s has %d fields of the object's %d, want fewer", name, len(short), len(whole))
		}
		if short["id"] == nil {
			t.Errorf("a row of %s has no id: %v", name, short)
		}
	}
	for name := range listsReadingNone {
		if !excused[name] {
			t.Errorf("%s stands in listsReadingNone and takes the ID, or is no list", name)
		}
	}
}

// A column that no row has is a table and a short row without it, and nothing else says so.
func TestAListsColumnsAreFieldsOfItsRow(t *testing.T) {
	api := newAPI(t)
	for _, e := range Catalog() {
		if !strings.HasPrefix(e.Name, "list_") {
			if len(e.Columns) > 0 {
				t.Errorf("%s is no list and has columns", e.Name)
			}
			continue
		}
		if len(e.Columns) < 3 {
			t.Errorf("%s has the columns %v", e.Name, e.Columns)
		}
		row := api.Sample(listOperation(e.Name))["data"].([]any)[0].(map[string]any)
		row["consoleUrl"] = ""
		for _, column := range e.Columns {
			of := row
			for _, member := range strings.Split(column, ".") {
				value, ok := of[member]
				if !ok {
					t.Errorf("%s has the column %s, which its rows do not", e.Name, column)
				}
				of, _ = value.(map[string]any)
			}
		}
	}
}

// The skills work from the rows of these lists, so a row keeps what they read, and leaves out a field that
// holds nothing.
func TestAShortRowKeepsWhatASkillReads(t *testing.T) {
	api := newAPI(t)
	cs := session(t, api)
	for name, fields := range map[string][]string{
		"list_budgets": {"name", "status", "amount", "currency", "currentPeriod", "currentSpend", "budgetedToDate", "projectedSpend", "usedPercent",
			"spendAvailability", "unconverted", "historyStartDate", "measure", "usageUnit", "costReportId"},
		"list_savings_findings": {"title", "evidence", "estimatedMonthlySaving", "verifiedMonthlySaving", "currency", "confidence", "risk", "effort",
			"status", "source", "type", "ownerName", "resourceId", "lastMeasurement"},
		"list_cost_alerts":      {"name", "status", "filter", "channelIds", "threshold", "condition"},
		"list_cost_reports":     {"name", "dateRange", "granularity", "groupBy", "filter", "settings", "chartType", "consoleUrl"},
		"list_anomalies":        {"serviceName", "connectionId", "anomalyDate", "severity", "type", "riseStartDate", "actualCost", "expectedCost", "resourceContributors", "skuContributors", "mainPart"},
		"list_notes":            {"startDate", "text", "source", "thresholdPercent", "thresholdBasis"},
		"list_report_schedules": {"name", "channelIds", "nextScheduledAt"},
		"list_connections":      {"name", "status", "lastSyncAt", "lastSyncStatus"},
		"list_cost_estimates":   {"pullRequest", "status", "planned"},
	} {
		row := rowsOf(t, answered[map[string]any](t, calls(t, cs, name, listTools(t)[name])))[0].(map[string]any)
		for _, field := range fields {
			if row[field] == nil {
				t.Errorf("a row of %s has no %s", name, field)
			}
		}
	}
	report := rowsOf(t, answered[map[string]any](t, calls(t, cs, "list_cost_reports", listTools(t)["list_cost_reports"])))[0].(map[string]any)
	if settings := report["settings"].(map[string]any); settings["measure"] == nil || settings["includeCredits"] == nil || settings["unitCost"] == nil || len(settings) != 3 {
		t.Errorf("a row of list_cost_reports has the settings %v", settings)
	}
	api.Answer("ListBudgets", func(answer map[string]any) {
		budget := answer["data"].([]any)[0].(map[string]any)
		budget["unconverted"], budget["usageUnit"] = []any{}, nil
	})
	if got := textOf(calls(t, cs, "list_budgets", listTools(t)["list_budgets"])); strings.Contains(got, "unconverted") || strings.Contains(got, "null") {
		t.Errorf("a row names fields that hold nothing: %s", got)
	}
}

// A filter can be a megabyte long: a page shows its start and says that it is cut, and the ID reads it whole.
func TestALongTextIsCutInARowAndWholeByItsID(t *testing.T) {
	api := newAPI(t)
	cs := session(t, api)
	filter := strings.Repeat("costs.service = 'ä<&>' OR ", 40_000)
	set := func(object map[string]any) { object["filterQuery"] = filter }
	api.Answer("ListSavedFilters", func(answer map[string]any) { set(answer["data"].([]any)[0].(map[string]any)) })
	api.Answer("GetSavedFilter", set)
	args := map[string]any{"workspace_id": apitest.Workspace}
	row := answered[Page[costnative.SavedFilter]](t, calls(t, cs, "list_saved_filters", args)).Data[0]
	if len(row.FilterQuery) > 1000 || !strings.HasSuffix(row.FilterQuery, "…") || !strings.HasPrefix(filter, strings.TrimSuffix(row.FilterQuery, "…")) {
		t.Errorf("a row's filter is %d characters: %.80q", len(row.FilterQuery), row.FilterQuery)
	}
	args["saved_filter_id"] = sampleID("flt")
	if one := answered[Page[costnative.SavedFilter]](t, calls(t, cs, "list_saved_filters", args)).Data[0]; one.FilterQuery != filter {
		t.Errorf("the filter read by its ID is %d characters, want %d", len(one.FilterQuery), len(filter))
	}
}

// A command line has no bound on an answer, so it reads whole objects, a full page of them.
func TestACommandLinesListIsWhole(t *testing.T) {
	api := newAPI(t)
	serves(t, api, "ListDashboards", 100, func(row map[string]any, _ int) { lengthened(row) })
	srv, err := Build(clientOf(t, api, tokenSecret), meOf(true, everyCapability()...), Options{Version: "test", FullPages: true})
	if err != nil {
		t.Fatal(err)
	}
	page := answered[Page[LinkedDashboard]](t, calls(t, connected(t, srv), "list_dashboards", map[string]any{"workspace_id": apitest.Workspace}))
	if len(page.Data) != 100 || len(page.Data[99].Widgets) != 3 {
		t.Errorf("a command line read %d dashboards, the last of %d widgets", len(page.Data), len(page.Data[len(page.Data)-1].Widgets))
	}
}

// The API answers up to 500 rows of a cluster's efficiency at once and has no second page.
func TestKubernetesEfficiencyFitsOneAnswerAndSaysWhatItLeftOut(t *testing.T) {
	args := map[string]any{"workspace_id": apitest.Workspace, "start_date": "2026-10-01", "end_date": "2026-10-31", "group_by": "namespace"}
	for _, count := range []int{0, 2, 500} {
		api := newAPI(t)
		api.Answer("GetKubernetesEfficiency", func(answer map[string]any) {
			row := answer["rows"].([]any)[0]
			answer["rows"], answer["isTruncated"] = slices.Repeat([]any{row}, count), false
		})
		res := calls(t, session(t, api), "get_kubernetes_efficiency", args)
		got := answered[costnative.KubernetesEfficiency](t, res)
		if len(textOf(res)) > maxResultChars || got.IsTruncated != (count == 500) || got.IsTruncated == (len(got.Rows) == count) || got.Rows == nil {
			t.Errorf("%d rows answered %d in %d characters, truncated %t", count, len(got.Rows), len(textOf(res)), got.IsTruncated)
		}
	}
}

// changeTree is a tree of two directions, each of parents nodes with children below them, the later ones
// the larger changes.
func changeTree(t *testing.T, parents, children int) *costnative.CostChangeTree {
	t.Helper()
	raw, err := json.Marshal(newAPI(t).Sample("GetCostChangeTree"))
	if err != nil {
		t.Fatal(err)
	}
	tree := &costnative.CostChangeTree{}
	if err := json.Unmarshal(raw, tree); err != nil {
		t.Fatal(err)
	}
	step := tree.Nodes[0].Path[0]
	node := tree.Nodes[0]
	tree.Nodes = nil
	for _, direction := range []costnative.ChangeDirection{costnative.ChangeDirectionIncreases, costnative.ChangeDirectionDecreases} {
		sign := map[costnative.ChangeDirection]string{costnative.ChangeDirectionDecreases: "-"}[direction]
		for p := range parents {
			step.Value = fmt.Sprintf("%s service %d", direction, p)
			node.Direction, node.Depth, node.Path = direction, 1, []costnative.CostChangeTreeStep{step}
			node.Change = costnative.Decimal(fmt.Sprintf("%s%d.50000000", sign, 1000+p))
			tree.Nodes = append(tree.Nodes, node)
			for c := range children {
				below := node
				inner := step
				inner.Value = fmt.Sprintf("account %d", c)
				below.Depth, below.Path = 2, []costnative.CostChangeTreeStep{step, inner}
				below.Change = costnative.Decimal(fmt.Sprintf("%s%d.50000000", sign, c+1))
				tree.Nodes = append(tree.Nodes, below)
			}
		}
	}
	return tree
}

// answersTree makes an operation answer tree, at the member at of its sample or as the whole answer.
func answersTree(t *testing.T, api *apitest.API, operation, at string, tree *costnative.CostChangeTree) {
	t.Helper()
	raw, err := json.Marshal(tree)
	if err != nil {
		t.Fatal(err)
	}
	var whole map[string]any
	if err := json.Unmarshal(raw, &whole); err != nil {
		t.Fatal(err)
	}
	api.Answer(operation, func(answer map[string]any) {
		if at == "" {
			answer["nodes"] = whole["nodes"]
			return
		}
		answer[at].(map[string]any)["nodes"] = whole["nodes"]
	})
}

// A tree of change holds up to 1,600 nodes. One too long for an answer keeps every node of the first
// level, then the largest below it, each under its parent and in the API's order, and counts the rest.
func TestALongChangeTreeKeepsItsLargestNodes(t *testing.T) {
	const parents, children = 20, 39
	long := changeTree(t, parents, children)
	for tool, tc := range map[string]struct {
		operation, at, omitted string
		args                   map[string]any
	}{
		"get_cost_change_tree":      {"GetCostChangeTree", "", "omittedNodeCount", map[string]any{"workspace_id": apitest.Workspace, "group_by": []string{"serviceName", "subAccount"}}},
		"get_dashboard_widget_data": {"GetDashboardWidgetData", "changes", "omittedChangeNodeCount", map[string]any{"dashboard_id": dashboardID, "widget_id": sampleID("wdg")}},
	} {
		api := newAPI(t)
		cs := session(t, api)
		answersTree(t, api, tc.operation, tc.at, long)
		res := calls(t, cs, tool, tc.args)
		answer := answered[map[string]any](t, res)
		omitted, _ := answer[tc.omitted].(float64)
		if tc.at != "" {
			answer = answer[tc.at].(map[string]any)
		}
		nodes := answer["nodes"].([]any)
		if len(textOf(res)) > maxResultChars {
			t.Errorf("%s answers %d characters, past %d", tool, len(textOf(res)), maxResultChars)
		}
		if int(omitted)+len(nodes) != len(long.Nodes) || omitted == 0 {
			t.Errorf("%s kept %d nodes and says it left out %v of %d", tool, len(nodes), omitted, len(long.Nodes))
		}
		first, parent, smallest := 0, "", 1e9
		for _, n := range nodes {
			node := n.(map[string]any)
			top := node["path"].([]any)[0].(map[string]any)["value"].(string)
			if node["depth"] == 1.0 {
				first, parent = first+1, top
				continue
			}
			if top != parent {
				t.Fatalf("%s: a node of %s stands under %s", tool, top, parent)
			}
			change, _ := strconv.ParseFloat(strings.TrimPrefix(node["change"].(string), "-"), 64)
			smallest = min(smallest, change)
		}
		if first != 2*parents {
			t.Errorf("%s kept %d of the %d nodes of the first level", tool, first, 2*parents)
		}
		// Each parent's children change by 1.5 to children+0.5, so what is kept starts well above the least.
		if kept := (len(nodes) - first) / (2 * parents); smallest < float64(children-kept-1) {
			t.Errorf("%s kept a change of %v where it holds %d children a parent", tool, smallest, kept)
		}

		answersTree(t, api, tc.operation, tc.at, changeTree(t, 2, 2))
		if short := answered[map[string]any](t, calls(t, cs, tool, tc.args)); short[tc.omitted] != nil {
			t.Errorf("%s says a short tree left out %v", tool, short[tc.omitted])
		}
	}
}

// A report's formula and its other lettered series are cut at the date its own series is.
func TestALongReportsFormulaIsCutWithItsSeries(t *testing.T) {
	api := newAPI(t)
	days := func(point map[string]any) []any {
		points := make([]any, 400)
		for i := range points {
			dated := map[string]any{}
			for name, value := range point {
				dated[name] = value
			}
			dated["date"] = fmt.Sprintf("2025-%02d-%02d", i/28%12+1, i%28+1)
			points[i] = dated
		}
		return points[:336]
	}
	series := func(of map[string]any) { of["series"] = days(of["series"].([]any)[0].(map[string]any)) }
	api.Answer("GetCostReportData", func(answer map[string]any) {
		formula := answer["formula"].(map[string]any)
		series(formula)
		line := formula["groupSeries"].([]any)[0].(map[string]any)
		series(line)
		formula["groupSeries"] = slices.Repeat([]any{line}, 8)
		figure := answer["seriesFigures"].([]any)[0].(map[string]any)
		series(figure)
	})
	res := calls(t, session(t, api), "get_cost_report_data", map[string]any{"cost_report_id": reportID})
	got := answered[CostReportResult](t, res)
	if len(textOf(res)) > maxResultChars || got.OmittedPeriodCount == 0 {
		t.Errorf("a report of a long formula answers %d characters, %d dates left out", len(textOf(res)), got.OmittedPeriodCount)
	}
	if first := got.Formula.GroupSeries[7].Series[0].Date; first != got.SeriesStartDate || got.SeriesFigures[0].Series[0].Date != got.SeriesStartDate {
		t.Errorf("a line of the formula starts at %s, want %s", first, got.SeriesStartDate)
	}
}

// idsAsked are the ID arguments whose description names no tool that answers the ID, each with why.
var idsAsked = map[string]string{
	"workspace_id":       "the server's instructions name list_workspaces once for every tool",
	"notify_user_id":     "members are not an assistant's to read, so it asks the user",
	"owner_user_id":      "members are not an assistant's to read, so it asks the user",
	"account_ids":        "the cloud provider's own numbers",
	"billing_account_id": "the cloud provider's own, typed by hand with the line",
	"sub_account_id":     "the cloud provider's own, typed by hand with the line",
	"project_id":         "the cloud provider's own, on each row of list_bigquery_jobs, which the description names",
	"job_id":             "the cloud provider's own, on each row of list_bigquery_jobs, which the description names",
	"run_id":             "the list itself names it",
	"widget_id":          "the dashboard lists it",
	"channel_ids":        "beside run_id, the channels that run names",
	"add_channel_ids":    "the tool that creates the object names list_notification_channels",
}

// An assistant finds every ID it is asked for: the argument names the tool that answers it, or the tool
// it stands on is the list of these objects.
func TestAnIDArgumentSaysWhereTheIDComesFrom(t *testing.T) {
	named := regexp.MustCompile(`\b(?:list|search|get)_[a-z_]+\b`)
	asked := map[string]bool{}
	served := everyTool(t)
	unnamed := map[string]bool{}
	for name, tool := range served {
		for argument, schema := range properties(t, tool) {
			checkIDs(name, argument, schema, func(argument, description string) {
				answers := named.FindString(description)
				_, answered := served[answers]
				object := strings.TrimSuffix(strings.TrimSuffix(argument, "s"), "_id")
				if answered || strings.HasPrefix(name, "list_") && singular(strings.TrimPrefix(name, "list_")) == object {
					return
				}
				if _, why := idsAsked[argument]; why {
					asked[argument] = true
					return
				}
				unnamed[argument+": "+description] = true
			})
		}
	}
	for argument := range idsAsked {
		if !asked[argument] {
			t.Errorf("%s stands in idsAsked and names its tool everywhere", argument)
		}
	}
	for argument := range unnamed {
		t.Errorf("%s: names no tool that answers it", argument)
	}
}

func checkIDs(tool, name string, schema *jsonschema.Schema, check func(argument, description string)) {
	if strings.HasSuffix(name, "_id") || strings.HasSuffix(name, "_ids") {
		check(name, schema.Description)
	}
	inner := []*jsonschema.Schema{schema}
	if schema.Items != nil {
		inner = append(inner, schema.Items)
	}
	for _, s := range inner {
		for property, of := range s.Properties {
			checkIDs(tool, property, of, check)
		}
	}
}

// "Put our Quick wins savings view on the dashboard" needs the view's ID.
func TestSearchFindsASavingsView(t *testing.T) {
	api := newAPI(t)
	api.Answer("ListSavingsViews", func(answer map[string]any) {
		view := answer["data"].([]any)[0].(map[string]any)
		view["id"], view["name"] = sampleID("svw"), "Quick wins"
	})
	args := map[string]any{"workspace_id": apitest.Workspace, "search": "quick WINS"}
	found := answered[SearchResult](t, calls(t, session(t, api), "search_saved_objects", args))
	if want := (Match{"savingsView", sampleID("svw"), "Quick wins"}); !slices.Contains(found.Matches, want) {
		t.Errorf("a search found %v, want %v", found.Matches, want)
	}
	narrow := newAPI(t, costnative.APITokenCapabilityViewSavingsFindings)
	res := calls(t, session(t, narrow), "search_saved_objects", args)
	if narrow.Count("ListSavingsViews") != 0 || !strings.Contains(textOf(res), string(costnative.APITokenCapabilityViewSavingsFindings)) {
		t.Errorf("a token without the capability read the views, or is not told: %s", textOf(res))
	}
}
