package server

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"math/big"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/costnative/costnative-cli/internal/apitest"
	"github.com/costnative/costnative-cli/internal/costnative"
)

// first is the first item a sampled list holds.
func first(answer map[string]any) map[string]any {
	return answer["data"].([]any)[0].(map[string]any)
}

// A composite tool reads only what the token may read and names what it left out, so nothing is
// silently missing.
func TestCompositeToolsReadOnlyWhatTheTokenMay(t *testing.T) {
	needed := map[string]string{
		"costReports": "ListCostReports", "dashboards": "ListDashboards", "segments": "ListSegments", "budgets": "ListBudgets",
		"costAlerts": "ListCostAlerts", "businessMetrics": "ListBusinessMetrics", "tagPolicy": "GetTagPolicy", "connectionStatus": "ListConnections",
	}
	args := map[string]any{"workspace_id": apitest.Workspace}
	whole := newAPI(t)
	all := answered[WorkspaceContext](t, calls(t, session(t, whole), "get_workspace_context", args))
	if len(all.Skipped) != 0 {
		t.Errorf("a token of every capability skipped %v", all.Skipped)
	}
	for section, operation := range needed {
		if whole.Count(operation) != 1 {
			t.Errorf("%s: %s was called %d times, want once", section, operation, whole.Count(operation))
		}
	}

	narrow := newAPI(t, slices.DeleteFunc(everyCapability(), func(c costnative.APITokenCapability) bool {
		return c == costnative.APITokenCapabilityViewWorkspace || c == costnative.APITokenCapabilityViewBudgets || c == costnative.APITokenCapabilityViewCostReports
	})...)
	cs := session(t, narrow)
	some := answered[WorkspaceContext](t, calls(t, cs, "get_workspace_context", args))
	for section, operation := range needed {
		skipped := slices.ContainsFunc(some.Skipped, func(s Skipped) bool { return s.Section == section && s.Capability != "" })
		reads := slices.Contains([]string{"costReports", "budgets", "businessMetrics"}, section)
		if skipped == reads || (narrow.Count(operation) == 1) != reads {
			t.Errorf("%s: skipped %t and read %d times, want it read: %t", section, skipped, narrow.Count(operation), reads)
		}
	}
	if len(some.CallNext) != 0 {
		t.Errorf("a token that may not read costs is told to call %v", some.CallNext)
	}
	found := answered[SearchResult](t, calls(t, cs, "search_saved_objects", map[string]any{"workspace_id": apitest.Workspace, "search": "text"}))
	if !slices.ContainsFunc(found.Skipped, func(s Skipped) bool { return s.Section == "dashboards" }) || slices.ContainsFunc(found.Matches, func(m Match) bool { return m.Type == "dashboard" }) {
		t.Errorf("a search without viewDashboards answered %+v", found)
	}
	if !slices.ContainsFunc(found.Matches, func(m Match) bool { return m.Type == "budget" }) {
		t.Errorf("a search with viewBudgets found no budget: %+v", found.Matches)
	}
}

// A section the token may read that the API refuses all the same ends the call: an answer without it
// would read as a workspace that holds none.
func TestACompositeToolFailsWithTheRefusalOfASectionItReads(t *testing.T) {
	for _, operation := range []string{"GetWorkspace", "ListDashboards", "GetTagPolicy"} {
		api := newAPI(t)
		api.Refuse(operation, http.StatusForbidden, "forbidden", "No "+operation)
		if ae := failure(t, calls(t, session(t, api), "get_workspace_context", map[string]any{"workspace_id": apitest.Workspace})); ae.Detail != "No "+operation {
			t.Errorf("%s refused and the context said %+v", operation, ae)
		}
	}
}

func TestGetWorkspaceContextSaysWhatTheDataIs(t *testing.T) {
	contextOf := func(sample bool, terms any) WorkspaceContext {
		api := newAPI(t)
		api.Answer("GetWorkspace", func(workspace map[string]any) { workspace["assistantTerms"] = terms })
		api.Answer("ListConnections", func(answer map[string]any) {
			first(answer)["isSample"], first(answer)["lastSyncStatus"] = sample, "failed"
			first(answer)["lastSyncFailureReason"] = "throttled"
		})
		return answered[WorkspaceContext](t, calls(t, session(t, api), "get_workspace_context", map[string]any{"workspace_id": apitest.Workspace}))
	}
	sample := contextOf(true, "Prod means production")
	if sample.SampleData != sampleDataOnly {
		t.Errorf("a workspace of sample data alone says %q", sample.SampleData)
	}
	if sample.Terms == nil || sample.Terms.Text != "Prod means production" || sample.Terms.Note != termsNote || sample.Workspace.AssistantTerms != nil {
		t.Errorf("the workspace's terms came as %+v beside %v, want them once, with their note", sample.Terms, sample.Workspace.AssistantTerms)
	}
	if reason := sample.Connections.Data[0].LastSyncFailureReason; reason == nil || *reason != costnative.SyncFailureReasonThrottled {
		t.Errorf("a sync failed for a reason with a name and the context says %v", reason)
	}
	if !slices.ContainsFunc(sample.CallNext, func(n NextCall) bool { return n.Tool == "list_collection_status" }) {
		t.Errorf("a failed sync suggests %v, want list_collection_status", sample.CallNext)
	}
	if own := contextOf(false, nil); own.SampleData != "" || own.Terms != nil {
		t.Errorf("a workspace of its own data, without terms, answered %q and %+v", own.SampleData, own.Terms)
	}
}

func TestSearchSavedObjectsMatchesEveryWord(t *testing.T) {
	api := newAPI(t)
	api.Answer("ListBudgets", func(answer map[string]any) {
		one := first(answer)
		var data []any
		for _, name := range []string{"Platform team", "platform", "Team PLATFORM budget"} {
			budget := maps.Clone(one)
			budget["name"] = name
			data = append(data, budget)
		}
		answer["data"] = data
	})
	cs := session(t, api)
	search := func(query string) SearchResult {
		return answered[SearchResult](t, calls(t, cs, "search_saved_objects", map[string]any{"workspace_id": apitest.Workspace, "search": query}))
	}
	var names []string
	for _, m := range search("team Platform").Matches {
		names = append(names, m.Name)
	}
	if want := []string{"Platform team", "Team PLATFORM budget"}; !slices.Equal(names, want) {
		t.Errorf("found %q, want %q", names, want)
	}
	if got := api.Last("ListBudgets").Query.Get("search"); got != "team platform" {
		t.Errorf("the API was asked for %q, want the words", got)
	}
	// Words longer than the API takes are matched here instead of failing the search.
	if found := search(strings.Repeat("a", maxAPISearch) + " b"); len(found.Matches) != 0 {
		t.Errorf("found %+v", found.Matches)
	}
	if api.Last("ListBudgets").Query.Has("search") {
		t.Error("a search longer than the API takes was sent")
	}
	if got := refused(t, calls(t, cs, "search_saved_objects", map[string]any{"workspace_id": apitest.Workspace, "search": "  "})); got != "search is empty: it needs a value." {
		t.Errorf("a search for nothing said %s", got)
	}
}

func TestQueryCostsRefusesARangeItCannotRead(t *testing.T) {
	api := newAPI(t)
	cs := session(t, api)
	for name, c := range map[string]struct {
		args map[string]any
		want string
	}{
		"custom without dates":          {map[string]any{"date_range": "custom"}, errCustomNeedsDates.Error()},
		"custom without its last day":   {map[string]any{"date_range": "custom", "start_date": "2026-10-01"}, errCustomNeedsDates.Error()},
		"a later page of a named range": {map[string]any{"date_range": "lastMonth", "page": 2}, errNamedRangePage.Error()},
	} {
		c.args["workspace_id"] = apitest.Workspace
		if got := refused(t, calls(t, cs, "query_costs", c.args)); got != c.want {
			t.Errorf("%s: %s, want %s", name, got, c.want)
		}
	}
	if n := api.Count("QueryCosts"); n != 0 {
		t.Errorf("a refused range was read %d times", n)
	}
	api.Refuse("QueryCosts", http.StatusBadRequest, "validation_failed", "startDate is required")
	if ae := failure(t, calls(t, cs, "query_costs", map[string]any{"workspace_id": apitest.Workspace, "date_range": "last7Days"})); ae.Detail != "startDate is required" {
		t.Errorf("a range the API refuses said %+v", ae)
	}
}

func TestACustomRangeIsSentWithItsDates(t *testing.T) {
	api := newAPI(t)
	cs := session(t, api)
	for tool, operation := range map[string]string{"query_costs": "QueryCosts", "get_cost_summary": "GetCostSummary"} {
		args := map[string]any{"workspace_id": apitest.Workspace, "date_range": "custom", "start_date": "2026-10-01", "end_date": "2026-10-31"}
		if res := calls(t, cs, tool, args); res.IsError {
			t.Errorf("%s was refused: %s", tool, textOf(res))
			continue
		}
		if q := api.Last(operation).Query; q.Get("startDate") != "2026-10-01" || q.Get("endDate") != "2026-10-31" || q.Get("dateRange") != "custom" {
			t.Errorf("%s sent the window %v, want custom and its dates", tool, q)
		}
	}
}

func TestSuggestGroupByRanksTheDimensionThatHoldsTheChange(t *testing.T) {
	api := newAPI(t)
	// The top components hold this much of the change and the other change the rest: of 100, but for
	// the service, whose third takes rounding.
	held := map[string]string{"serviceName": "35", "resourceName": "70", "subAccount": "100", "segment": "60"}
	left := map[string]string{"serviceName": "70", "resourceName": "30", "subAccount": "0", "segment": "40"}
	api.Handle("GetCostChange", func(w http.ResponseWriter, r *http.Request) {
		by := r.URL.Query().Get("groupBy")
		answer := api.Sample("GetCostChange")
		currency := answer["currencies"].([]any)[0].(map[string]any)
		currency["otherChange"] = left[by]
		component := currency["components"].([]any)[0].(map[string]any)
		component["value"], component["change"] = by+" one", held[by]
		api.Write(w, "GetCostChange", answer)
	})
	out := answered[GroupBySuggestions](t, calls(t, session(t, api), "suggest_group_by", map[string]any{"workspace_id": apitest.Workspace, "month": "2026-10"}))
	var order []string
	var percents []float64
	for _, s := range out.Suggestions {
		order, percents = append(order, string(s.GroupBy)), append(percents, s.Percent)
	}
	if want := []string{"subAccount", "resourceName", "segment", "serviceName"}; !slices.Equal(order, want) {
		t.Errorf("ranked %v, want %v", order, want)
	}
	if want := []float64{100, 70, 60, 33.33}; !slices.Equal(percents, want) {
		t.Errorf("percents %v, want %v", percents, want)
	}
	if n := api.Count("GetCostChange"); n != len(changeDimensions) {
		t.Errorf("%d change reads, want one per dimension", n)
	}
}

func TestTopShareIsTheMeanOverTheCurrenciesThatChanged(t *testing.T) {
	component := func(change string) costnative.CostChangeComponent {
		return costnative.CostChangeComponent{Value: change, Change: costnative.Decimal(change)}
	}
	cases := []struct {
		name       string
		currencies []costnative.CostChangeCurrency
		want       *big.Rat
	}{
		{"one currency, a fall counted by its size", []costnative.CostChangeCurrency{
			{Currency: "USD", OtherChange: "-25", Components: []costnative.CostChangeComponent{component("-75")}}}, big.NewRat(3, 4)},
		{"two currencies, each its own share", []costnative.CostChangeCurrency{
			{Currency: "USD", OtherChange: "0", Components: []costnative.CostChangeComponent{component("40")}},
			{Currency: "EUR", OtherChange: "10", Components: []costnative.CostChangeComponent{component("10")}}}, big.NewRat(3, 4)},
		{"a currency that did not change is left out", []costnative.CostChangeCurrency{
			{Currency: "USD", OtherChange: "0", Components: []costnative.CostChangeComponent{component("5")}},
			{Currency: "EUR", OtherChange: "0"}}, big.NewRat(1, 1)},
		{"no change at all", []costnative.CostChangeCurrency{{Currency: "USD", OtherChange: "0"}}, new(big.Rat)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, _, err := topShare(tc.currencies)
			if err != nil {
				t.Fatal(err)
			}
			if got.Cmp(tc.want) != 0 {
				t.Errorf("share %s, want %s", got.RatString(), tc.want.RatString())
			}
		})
	}
	for _, unread := range []costnative.CostChangeCurrency{
		{OtherChange: "not a number"},
		{OtherChange: "0", Components: []costnative.CostChangeComponent{component("not a number")}},
	} {
		if _, _, err := topShare([]costnative.CostChangeCurrency{unread}); err == nil {
			t.Errorf("an amount that does not parse was ranked: %+v", unread)
		}
	}

	// A currency that did not change names nothing, though the API ranks its flat components.
	_, names, err := topShare([]costnative.CostChangeCurrency{
		{Currency: "EUR", OtherChange: "0", Components: []costnative.CostChangeComponent{
			{Value: "Hetzner Cloud", Change: "0"}, {Value: "Hetzner Storage", Change: "0"}, {Value: "Hetzner DNS", Change: "0"}}},
		{Currency: "USD", OtherChange: "0", Components: []costnative.CostChangeComponent{{Value: "Amazon EC2", Change: "500"}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"Amazon EC2"}; !slices.Equal(names, want) {
		t.Errorf("top %v, want %v", names, want)
	}

	// Each currency ranks its own three, so the names are the distinct ones, first currency first.
	_, names, err = topShare([]costnative.CostChangeCurrency{
		{Currency: "USD", OtherChange: "0", Components: []costnative.CostChangeComponent{
			{Value: "Amazon EC2", Change: "40"}, {Value: "Amazon S3", Change: "20"}, {Value: "AWS Lambda", Change: "5"}}},
		{Currency: "EUR", OtherChange: "0", Components: []costnative.CostChangeComponent{
			{Value: "Amazon S3", Change: "30"}, {Value: "Amazon EC2", Change: "10"}, {Value: "Amazon RDS", Change: "2"}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"Amazon EC2", "Amazon S3", "AWS Lambda"}; !slices.Equal(names, want) {
		t.Errorf("top %v, want %v", names, want)
	}
}

// reportOf is a report's data whose series and comparison hold a point for each day up to the one the
// sample's other series stand on, every group's name padded to width characters.
func reportOf(t *testing.T, days, width int) costnative.CostReportData {
	t.Helper()
	raw, err := json.Marshal(newAPI(t).Sample("GetCostReportData"))
	if err != nil {
		t.Fatal(err)
	}
	var data costnative.CostReportData
	if err := json.Unmarshal(raw, &data); err != nil {
		t.Fatal(err)
	}
	point, compared := data.Series[0], data.Comparison.Series[0]
	point.Groups = slices.Clone(point.Groups)
	point.Groups[0].Values = []string{strings.Repeat("x", width)}
	last, err := time.Parse(time.DateOnly, point.Date)
	if err != nil {
		t.Fatal(err)
	}
	data.Series, data.Comparison.Series = nil, nil
	for day := range days {
		date := last.AddDate(0, 0, day+1-days).Format(time.DateOnly)
		point.Date, compared.Date = date, date
		data.Series, data.Comparison.Series = append(data.Series, point), append(data.Comparison.Series, compared)
	}
	return data
}

// An answer that fits is whole. One that does not keeps its latest dates, at least one, says how many it
// left out, and cuts every series at the same date. A command line has no bound.
func TestALongReportKeepsItsLatestDates(t *testing.T) {
	h := &handlers{}
	short := CostReportResult{CostReportData: reportOf(t, 5, 10)}
	if got, err := h.trimmed(short); err != nil || got.OmittedPeriodCount != 0 || len(got.Series) != 5 {
		t.Errorf("a short report was cut to %d dates, %d left out: %v", len(got.Series), got.OmittedPeriodCount, err)
	}

	long := CostReportResult{CostReportData: reportOf(t, 300, 1000)}
	got, err := h.trimmed(long)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := encoded(got)
	if err != nil {
		t.Fatal(err)
	}
	if len(raw) > maxResultChars {
		t.Errorf("the cut report is %d bytes, past %d", len(raw), maxResultChars)
	}
	if got.OmittedPeriodCount+len(got.Series) != 300 || got.OmittedPeriodCount == 0 {
		t.Errorf("%d dates kept and %d left out of 300", len(got.Series), got.OmittedPeriodCount)
	}
	if got.Series[0].Date != got.SeriesStartDate || got.Comparison.Series[0].Date != got.SeriesStartDate || got.Series[len(got.Series)-1].Date != long.Series[299].Date {
		t.Errorf("the series starts at %s and its comparison at %s, want both at %s and the latest date kept", got.Series[0].Date, got.Comparison.Series[0].Date, got.SeriesStartDate)
	}
	kept, parts := datedParts(long.CostReportData)
	earlier := long.Series[got.OmittedPeriodCount-1].Date
	for _, part := range parts {
		part.keep(earlier)
	}
	next := CostReportResult{CostReportData: *kept, OmittedPeriodCount: got.OmittedPeriodCount - 1, SeriesStartDate: earlier}
	if raw, err := encoded(next); err != nil || len(raw) <= maxResultChars {
		t.Errorf("one more date would still have fitted: %d bytes, %v", len(raw), err)
	}
	if len(long.Series) != 300 {
		t.Error("cutting an answer changed the report it was cut from")
	}

	huge := CostReportResult{CostReportData: reportOf(t, 3, maxResultChars)}
	if got, err := h.trimmed(huge); err != nil || len(got.Series) != 1 || got.OmittedPeriodCount != 2 {
		t.Errorf("a report whose every date passes the bound kept %d dates, %v; want its latest", len(got.Series), err)
	}
	if got, err := (&handlers{fullPages: true}).trimmed(long); err != nil || len(got.Series) != 300 {
		t.Errorf("a command line's report was cut to %d dates: %v", len(got.Series), err)
	}
}

// previewed is the console address preview_cost_report links a definition to, empty for none.
func previewed(t *testing.T, api *apitest.API, args map[string]any) string {
	t.Helper()
	args["workspace_id"] = apitest.Workspace
	return answered[CostReportResult](t, calls(t, session(t, api), "preview_cost_report", args)).ConsoleURL
}

// The golden is the console address of a full definition, which the console's report-draft unit test
// parses back into the same definition, so a parameter either side renames fails one of the two.
func TestThePreviewLinkIsTheGolden(t *testing.T) {
	api := newAPI(t)
	link := previewed(t, api, map[string]any{
		"date_range": "lastMonth", "granularity": "month", "chart_type": "stackedBar", "group_by": []string{"serviceName", "tag:team"},
		"filter": `[{"field":"serviceName","operator":"in","values":["Amazon EC2"]}]`, "measure": "cost", "cost_basis": "billed",
		"include_credits": true, "include_tax": false, "show_forecast": false, "comparison_mode": "samePeriodLastYear",
		"unit_cost_business_metric_id": sampleID("bmt"), "saved_filter_id": sampleID("flt"),
	})
	goldenText(t, "testdata/preview-link.txt", link+"\n")
	if n := api.Count("TranslateCostFilter"); n != 0 {
		t.Errorf("a filter already a document was translated %d times", n)
	}
}

// The console draws no hourly report and refuses an address asking for one, so an hourly preview answers
// its data without a link.
func TestThePreviewLinksOnlyWhatTheConsoleDraws(t *testing.T) {
	api := newAPI(t)
	if link := previewed(t, api, map[string]any{"date_range": "last3Days", "granularity": "hour"}); link != "" {
		t.Errorf("an hourly preview links %s", link)
	}
	link, err := url.Parse(previewed(t, api, map[string]any{"filter": exampleFilter, "start_date": "2026-10-01", "end_date": "2026-10-31"}))
	if err != nil {
		t.Fatal(err)
	}
	quoted, _ := json.Marshal(`[{"field":"Provider","operator":"Equals","values":["aws"]}]`)
	if q := link.Query(); q.Get("filter") != string(quoted) || q.Get("interval") != "Custom" || q.Get("from") != "2026-10-01" || q.Get("to") != "2026-10-31" {
		t.Errorf("a preview of a written filter links %s", link)
	}
}

// How a report by segment shows shared cost reaches the preview and the address under each one's own name.
func TestAPreviewSaysHowItShowsSharedCost(t *testing.T) {
	api := newAPI(t)
	link, err := url.Parse(previewed(t, api, map[string]any{"group_by": []string{"segment"}, "shared_cost_display": "shownOnItsOwn"}))
	if err != nil {
		t.Fatal(err)
	}
	if got := link.Query().Get("sharedCost"); got != "shownOnItsOwn" {
		t.Errorf("the link opens a report with shared cost %q", got)
	}
	if got, want := changed(t, api.Last("PreviewCostReport"), "settings"), `{"sharedCostDisplay":"shownOnItsOwn"}`; got != want {
		t.Errorf("sent the settings %s, want %s", got, want)
	}
}

// What a read answers of a saved object links to the console in the workspace the object is in, whichever
// workspace the token starts in.
func TestConsoleLinksOpenTheWorkspaceTheyRead(t *testing.T) {
	api := newAPI(t)
	elsewhere := func(object any) { object.(map[string]any)["workspaceId"] = apitest.OtherWorkspace }
	for _, operation := range []string{"GetCostReportData", "GetDashboardWidgetData"} {
		api.Answer(operation, func(answer map[string]any) { elsewhere(answer) })
	}
	for _, operation := range []string{"ListCostReports", "ListDashboards"} {
		api.Answer(operation, func(answer map[string]any) { elsewhere(answer["data"].([]any)[0]) })
	}
	cs := session(t, api)
	listing := map[string]any{"workspace_id": apitest.OtherWorkspace}
	report, dashboard := "/cost-reports/"+reportID, "/dashboards/"+dashboardID
	links := map[string]string{
		"list_cost_reports": answered[Page[LinkedCostReport]](t, calls(t, cs, "list_cost_reports", listing)).Data[0].ConsoleURL,
		"list_dashboards":   answered[Page[LinkedDashboard]](t, calls(t, cs, "list_dashboards", listing)).Data[0].ConsoleURL,
		"get_cost_report_data": answered[CostReportResult](t, calls(t, cs, "get_cost_report_data",
			map[string]any{"cost_report_id": reportID})).ConsoleURL,
		"get_dashboard_widget_data": answered[CostReportResult](t, calls(t, cs, "get_dashboard_widget_data",
			map[string]any{"dashboard_id": dashboardID, "widget_id": sampleID("wdg")})).ConsoleURL,
	}
	for tool, path := range map[string]string{"list_cost_reports": report, "list_dashboards": dashboard,
		"get_cost_report_data": report, "get_dashboard_widget_data": dashboard} {
		if want := "https://console.example.test" + path + "?ws=" + apitest.OtherWorkspace; links[tool] != want {
			t.Errorf("%s links %q, want %q", tool, links[tool], want)
		}
	}
}

// A lookup table read by its ID is cut to the entries one answer holds and says so; a short one is whole and
// says nothing.
func TestALongLookupTableIsCutToOneAnswerAndSaysSo(t *testing.T) {
	for count, cut := range map[int]bool{5000: true, 2: false} {
		api := newAPI(t)
		api.Answer("GetLookupTable", func(answer map[string]any) {
			answer["entries"] = slices.Repeat(answer["entries"].([]any)[:1], count)
		})
		res := calls(t, session(t, api), "list_lookup_tables", map[string]any{"lookup_table_id": "alk_1"})
		if got := answered[map[string]any](t, res); (got["hasEntriesLeftOut"] == true) != cut {
			t.Errorf("%d entries: hasEntriesLeftOut is %v", count, got["hasEntriesLeftOut"])
		}
		if size := len(textOf(res)); size > maxResultChars {
			t.Errorf("%d entries answered %d characters, over the %d one answer may hold", count, size, maxResultChars)
		}
	}
}

// workspaceContext is what get_workspace_context answers of the samples' workspace.
func workspaceContext(t *testing.T, api *apitest.API) WorkspaceContext {
	t.Helper()
	return answered[WorkspaceContext](t, calls(t, session(t, api), "get_workspace_context", map[string]any{"workspace_id": apitest.Workspace}))
}

// A section holds a bounded number of items and says how many it read past them, and whether the API
// holds more than was read.
func TestAContextSectionSaysWhatItLeavesOut(t *testing.T) {
	api := newAPI(t)
	api.Answer("ListBudgets", func(answer map[string]any) {
		answer["data"] = slices.Repeat(answer["data"].([]any), sectionItems+5)
		answer["links"].(map[string]any)["next"] = "/v1/budgets?page=2"
	})
	got := workspaceContext(t, api)
	if len(got.Budgets.Data) != sectionItems || got.Budgets.MoreCount != 5 || !got.Budgets.HasMorePages {
		t.Errorf("%d budgets, %d more and further pages: %t; want %d, 5 and true", len(got.Budgets.Data), got.Budgets.MoreCount, got.Budgets.HasMorePages, sectionItems)
	}
	if len(got.Dashboards.Data) != 1 || got.Dashboards.MoreCount != 0 || got.Dashboards.HasMorePages {
		t.Errorf("the one dashboard came as %+v, want it alone", got.Dashboards)
	}
}

func TestTheContextSuggestsWhatItsSectionsCallFor(t *testing.T) {
	empty := func(answer map[string]any) { answer["data"] = []any{} }
	for name, tc := range map[string]struct {
		operation string
		change    func(answer map[string]any)
		tool      string
	}{
		"no connection":   {"ListWorkspaceConnections", empty, "list_collection_status"},
		"no saved report": {"ListCostReports", empty, "preview_cost_report"},
		"a firing alert":  {"ListCostAlerts", func(answer map[string]any) { first(answer)["status"] = string(costnative.CostAlertStatusFiring) }, "list_cost_alert_firings"},
	} {
		suggests := func(change bool) bool {
			api := newAPI(t)
			api.Answer("ListConnections", func(answer map[string]any) {
				first(answer)["lastSyncStatus"] = string(costnative.SyncRunStatusCompleted)
			})
			api.Answer("ListCostAlerts", func(answer map[string]any) { first(answer)["status"] = string(costnative.CostAlertStatusArmed) })
			if change {
				api.Answer(tc.operation, tc.change)
			}
			return slices.ContainsFunc(workspaceContext(t, api).CallNext, func(n NextCall) bool { return n.Tool == tc.tool })
		}
		if with, without := suggests(true), suggests(false); !with || without {
			t.Errorf("%s: suggested %t with it and %t without, want it with it alone", name, with, without)
		}
	}
}

// A segment is known by the names it has, each once.
func TestASegmentIsNamedByWhatItHas(t *testing.T) {
	api := newAPI(t)
	api.Answer("ListSegments", func(answer map[string]any) {
		segment := first(answer)
		segment["name"], segment["teamName"], segment["product"], segment["costCenter"] = "platform", nil, "platform", "cc-1"
	})
	if got := workspaceContext(t, api).Segments.Data[0].Name; got != "platform / cc-1" {
		t.Errorf("the segment is named %q, want platform / cc-1", got)
	}
}

// A search reads a bounded number of pages of a kind and answers a bounded number of its matches, and says
// of both that there is more.
func TestASearchStopsAtItsBoundsAndSaysSo(t *testing.T) {
	api := newAPI(t)
	const perPage = 5
	api.Answer("ListBudgets", func(answer map[string]any) {
		answer["data"] = slices.Repeat(answer["data"].([]any), perPage)
		answer["links"].(map[string]any)["next"] = "/v1/budgets?page=2"
	})
	found := answered[SearchResult](t, calls(t, session(t, api), "search_saved_objects", map[string]any{"workspace_id": apitest.Workspace, "search": "text"}))
	budgets := 0
	for _, m := range found.Matches {
		if m.Type == "budget" {
			budgets++
		}
	}
	if budgets != sectionItems || found.MoreCount != searchPages*perPage-sectionItems || !found.HasMorePages {
		t.Errorf("%d budgets, %d more and further pages: %t; want %d, %d and true", budgets, found.MoreCount, found.HasMorePages, sectionItems, searchPages*perPage-sectionItems)
	}
	var read []string
	for _, r := range api.Requests() {
		if r.Operation == "ListBudgets" {
			read = append(read, r.Query.Get("page"))
		}
	}
	if want := []string{"1", "2", "3", "4", "5"}; !slices.Equal(read, want) {
		t.Errorf("read the pages %v, want %v", read, want)
	}
}

func TestASearchWhoseCallerLeftReadsNothingMore(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	read := 0
	_, _, err := pages(ctx, []string{"text"}, func(int) ([]Match, bool, error) {
		read++
		cancel()
		return nil, true, nil
	})
	if !errors.Is(err, context.Canceled) || read != 1 {
		t.Errorf("read %d pages and ended with %v, want the one its caller waited for", read, err)
	}
}

// An answer names the workspace, the days and the cost it counts, and a cost left out is the workspace's
// report default, so a cost question is one request.
func TestACostReadAsksOnlyForItsAnswer(t *testing.T) {
	ws, days := apitest.Workspace, func(args map[string]any) map[string]any {
		args["workspace_id"], args["start_date"], args["end_date"] = apitest.Workspace, "2026-10-01", "2026-10-31"
		return args
	}
	for tool, tc := range map[string]struct {
		operation string
		args      map[string]any
	}{
		"query_costs":               {"QueryCosts", days(map[string]any{})},
		"get_cost_summary":          {"GetCostSummary", days(map[string]any{})},
		"get_cost_forecast":         {"GetCostForecast", map[string]any{"workspace_id": ws}},
		"get_cost_change":           {"GetCostChange", map[string]any{"workspace_id": ws, "month": "2026-10"}},
		"get_cost_change_tree":      {"GetCostChangeTree", days(map[string]any{"group_by": []string{"serviceName"}})},
		"list_dimension_values":     {"ListDimensionValues", days(map[string]any{"dimension": "serviceName"})},
		"get_allocation_coverage":   {"GetAllocationCoverage", days(map[string]any{})},
		"preview_cost_report":       {"PreviewCostReport", days(map[string]any{})},
		"get_cost_report_data":      {"GetCostReportData", map[string]any{"cost_report_id": reportID}},
		"get_dashboard_widget_data": {"GetDashboardWidgetData", map[string]any{"dashboard_id": dashboardID, "widget_id": sampleID("wdg")}},
	} {
		api := newAPI(t)
		if res := calls(t, session(t, api), tool, tc.args); res.IsError {
			t.Errorf("%s was refused: %s", tool, textOf(res))
			continue
		}
		if q := api.Last(tc.operation).Query; api.Count(tc.operation) != 1 || q.Has("costBasis") {
			t.Errorf("%s read %d times with %v, want once and no cost basis", tool, api.Count(tc.operation), q)
		}
		for _, operation := range []string{"GetWorkspace", "GetCostReport", "GetDashboard"} {
			if n := api.Count(operation); n != 0 {
				t.Errorf("%s stood behind %d reads of %s, want none", tool, n, operation)
			}
		}
	}
}

// The console reads a filter of several groups as it reads one, each field and operator with a capital, and
// a filter that says nothing leaves the address without one.
func TestThePreviewLinkSpellsEveryGroupOfAFilter(t *testing.T) {
	api := newAPI(t)
	filterOf := func(filter string) (string, bool) {
		link, err := url.Parse(previewed(t, api, map[string]any{"date_range": "lastMonth", "filter": filter}))
		if err != nil {
			t.Fatal(err)
		}
		return link.Query().Get("filter"), link.Query().Has("filter")
	}
	want, _ := json.Marshal(`{"anyOf":[[{"field":"Provider","operator":"Equals","values":["aws"]}],[{"field":"Tag","operator":"In","values":["a","b"],"tagKey":"team"}]]}`)
	if got, _ := filterOf(`{"anyOf":[[{"field":"provider","operator":"equals","values":["aws"]}],[{"field":"tag","operator":"in","values":["a","b"],"tagKey":"team"}]]}`); got != string(want) {
		t.Errorf("a filter of two groups links %s, want %s", got, want)
	}
	api.Answer("TranslateCostFilter", func(answer map[string]any) { answer["filter"] = nil })
	if got, linked := filterOf(exampleFilter); linked {
		t.Errorf("a filter that translates to nothing links %q", got)
	}
	args := map[string]any{"workspace_id": apitest.Workspace, "date_range": "lastMonth", "filter": `{"anyOf":"aws"}`}
	if got := refused(t, calls(t, session(t, api), "preview_cost_report", args)); !strings.Contains(got, "reading the filter for the console's link") {
		t.Errorf("a filter the console cannot read said %s", got)
	}
}

// A comparison or a list of change points a report does not hold stays absent from the cut one.
func TestACutReportGainsNoSeries(t *testing.T) {
	long := CostReportResult{CostReportData: reportOf(t, 300, 1000)}
	long.Comparison, long.ChangePoints = nil, nil
	got, err := (&handlers{}).trimmed(long)
	if err != nil {
		t.Fatal(err)
	}
	if got.OmittedPeriodCount == 0 || got.Comparison != nil || got.ChangePoints != nil {
		t.Errorf("%d dates left out, the comparison %v and the change points %v; want a cut report without either", got.OmittedPeriodCount, got.Comparison, got.ChangePoints)
	}
}

func TestAnIncompleteReadIsRefusedBeforeTheAPIIsAsked(t *testing.T) {
	api := newAPI(t)
	cs := session(t, api)
	line := ownCall(t, Catalog()[slices.IndexFunc(Catalog(), func(e CatalogEntry) bool { return e.Name == "trace_cost_line" })])
	line["candidate_rule_filter"] = exampleFilter
	tagged := map[string]any{"workspace_id": apitest.Workspace, "tags": []any{
		map[string]any{"key": "env", "value": "prod"}, map[string]any{"key": "env", "value": "dev"},
	}}
	unbound := alertOf(map[string]any{"threshold_amount": nil})
	delete(unbound, "name")
	for _, c := range []struct {
		tool string
		args map[string]any
		want error
	}{
		{"list_report_schedule_runs", map[string]any{"report_schedule_id": sampleID("crs"), "language": "de"}, errRunOptions},
		{"trace_cost_line", line, errCandidateIncomplete},
		{"trace_cost_line", tagged, errTagTwice},
		{"get_cost_summary", map[string]any{"date_range": "custom", "start_date": "2026-10-01"}, errCustomNeedsDates},
		{"preview_cost_alert", unbound, errOneThreshold},
	} {
		if got := refused(t, calls(t, cs, c.tool, c.args)); got != c.want.Error() {
			t.Errorf("%s %v said %s, want %q", c.tool, c.args, got, c.want)
		}
	}
	if requests := api.Requests(); len(requests) != 0 {
		t.Errorf("refused calls reached the API: %v", sent(t, requests))
	}
}
