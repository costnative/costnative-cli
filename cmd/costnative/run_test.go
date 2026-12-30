package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/costnative/costnative-cli/internal/apitest"
	"github.com/costnative/costnative-cli/internal/costnative"
	"github.com/costnative/costnative-cli/internal/server"
)

const (
	contractPath = "../../internal/costnative/testdata/public.v1.json"
	// workspaceSecret is fullAPI's workspace token.
	workspaceSecret = "cfk_ws_cli-s3cr3t-never-printed"
)

// result is one run of the CLI.
type result struct {
	code           int
	stdout, stderr string
}

// invoke runs the CLI with args against env, its streams captured; tty sets both streams as a
// terminal or not.
func invoke(t *testing.T, env map[string]string, tty bool, args ...string) result {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code := run(context.Background(), &cli{
		args: args, getenv: func(k string) string { return env[k] },
		stdout: &stdout, stderr: &stderr, stdoutTTY: tty, stderrTTY: tty,
	})
	return result{code: code, stdout: stdout.String(), stderr: stderr.String()}
}

// invokeEach runs the CLI once per argument list, as invoke does, several at a time: each run builds
// the whole tool catalog, so one after another a sweep over every command outgrows the race run's
// timeout as tools are added. The results come back in the order of the lists.
func invokeEach(t *testing.T, env map[string]string, tty bool, argLists [][]string) []result {
	t.Helper()
	results := make([]result, len(argLists))
	slots := make(chan struct{}, runtime.GOMAXPROCS(0))
	var wg sync.WaitGroup
	for i, args := range argLists {
		wg.Add(1)
		slots <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-slots }()
			results[i] = invoke(t, env, tty, args...)
		}()
	}
	wg.Wait()
	return results
}

// catalogCapabilities is every capability a tool needs.
func catalogCapabilities() []costnative.APITokenCapability {
	var held []costnative.APITokenCapability
	for _, e := range server.Catalog() {
		if e.Capability != server.NoCapability && !slices.Contains(held, e.Capability) {
			held = append(held, e.Capability)
		}
	}
	return held
}

// names are capabilities as the contract's API holds a token's.
func names(capabilities []costnative.APITokenCapability) []string {
	held := make([]string, len(capabilities))
	for i, capability := range capabilities {
		held[i] = string(capability)
	}
	return held
}

// fullAPI is the contract's API for an organization token and a workspace token carrying every
// capability the tools need, in an organization that lets AI agents write, and the environment of the
// organization token.
func fullAPI(t *testing.T) (*apitest.API, map[string]string) {
	t.Helper()
	held := names(catalogCapabilities())
	api := apitest.New(t, contractPath,
		apitest.Token{Secret: tokenSecret, Capabilities: held},
		apitest.Token{Secret: workspaceSecret, Workspace: apitest.Workspace, Capabilities: held})
	api.Answer("TranslateCostFilter", func(answer map[string]any) {
		answer["filter"] = `[{"field":"provider","operator":"equals","values":["aws"]}]`
	})
	return api, environment(api, tokenSecret)
}

func environment(api *apitest.API, secret string) map[string]string {
	return map[string]string{"COSTNATIVE_API_TOKEN": secret, "COSTNATIVE_BASE_URL": api.URL()}
}

// idOf is the id of the kind prefix names in an answer of the contract's API.
func idOf(prefix string) string { return prefix + "_" + strings.Repeat("a", 22) }

// givenArguments are the arguments of each tool whose catalog entry has no example: one that changes
// something, and a preview of what would.
var givenArguments = map[string]map[string]any{
	"update_anomaly":                  {"anomaly_id": idOf("ano"), "status": "acknowledged"},
	"preview_cost_report":             {"date_range": "lastMonth"},
	"create_cost_report":              {"name": "Monthly"},
	"update_cost_report":              {"cost_report_id": idOf("crp"), "name": "Renamed", "show_forecast": false},
	"create_saved_filter":             {"name": "EC2", "filter": "costs.provider = 'aws'"},
	"update_saved_filter":             {"saved_filter_id": idOf("flt"), "name": "Renamed"},
	"create_folder":                   {"name": "Platform"},
	"update_folder":                   {"folder_id": idOf("fld"), "name": "Renamed"},
	"create_dashboard":                {"name": "Platform"},
	"update_dashboard":                {"dashboard_id": idOf("dsh"), "name": "Renamed"},
	"create_dashboard_widget":         {"dashboard_id": idOf("dsh"), "title": "Monthly", "cost_report_id": idOf("crp")},
	"update_dashboard_widget":         {"dashboard_id": idOf("dsh"), "widget_id": idOf("wdg"), "title": "Renamed"},
	"set_team_default_dashboard":      {"team_id": idOf("team"), "dashboard_id": idOf("dsh")},
	"preview_report_schedule":         {"cost_report_id": idOf("crp"), "frequency": "monthly"},
	"create_report_schedule":          {"name": "Monday", "frequency": "weekly", "channel_ids": []string{idOf("app")}, "cost_report_id": idOf("crp")},
	"update_report_schedule":          {"report_schedule_id": idOf("crs"), "name": "Renamed"},
	"send_report_schedule":            {"report_schedule_id": idOf("crs")},
	"create_note":                     {"text": "Deploy", "date": "2026-10-01"},
	"update_note":                     {"note_id": idOf("ann"), "text": "Rollback"},
	"create_budget":                   {"name": "Platform", "currency": "USD", "amount": "5000"},
	"update_budget":                   {"budget_id": idOf("bud"), "name": "Renamed"},
	"preview_cost_alert":              {"type": "cost", "threshold_amount": "100", "rolling_days": 1, "comparison_mode": "none", "direction": "increases", "measure": "cost"},
	"create_cost_alert":               {"name": "EC2", "type": "cost", "threshold_amount": "100", "rolling_days": 1, "comparison_mode": "none", "direction": "increases", "measure": "cost"},
	"update_cost_alert":               {"cost_alert_id": idOf("alrt"), "is_enabled": false},
	"send_cost_alert_test":            {"cost_alert_id": idOf("alrt")},
	"mark_cost_alert_firing_expected": {"cost_alert_id": idOf("alrt"), "cost_alert_firing_id": idOf("alrt_evt")},
	"set_savings_finding_status":      {"savings_finding_id": idOf("sav"), "status": "accepted"},
	"update_savings_finding":          {"savings_finding_id": idOf("sav"), "owner_name": "platform"},
	"create_segment":                  {"name": "platform", "product": "shop", "cost_center": "cc-1"},
	"update_segment":                  {"segment_id": idOf("seg"), "product": "checkout"},
	"create_allocation_rule":          {"name": "EKS", "filter": "costs.provider = 'aws'", "segment_id": idOf("seg")},
	"update_allocation_rule":          {"allocation_rule_id": idOf("alr"), "name": "Renamed"},
	"preview_allocation_rule":         {"start_date": "2026-10-01", "end_date": "2026-10-31", "filter": "costs.provider = 'aws'", "segment_id": idOf("seg")},
	"preview_virtual_tag":             {"key": "team", "provider_tag_keys": []string{"owner"}},
	"create_virtual_tag":              {"key": "team", "provider_tag_keys": []string{"owner"}},
	"update_virtual_tag":              {"virtual_tag_id": idOf("vtag"), "key": "squad"},
	"create_business_metric":          {"name": "Orders", "unit": "order"},
	"update_business_metric":          {"business_metric_id": idOf("bmt"), "name": "Renamed"},
	"import_business_metric_values":   {"business_metric_id": idOf("bmt"), "values": []any{map[string]any{"date": "2026-10-01", "amount": "42"}}},
}

// commandLine is cmd with args as its flags, in workspace when it takes one.
func commandLine(t *testing.T, cmd *command, args map[string]any, workspace string) []string {
	t.Helper()
	line := append(strings.Fields(cmd.name), flagsFor(t, cmd, args)...)
	if takesFlag(cmd, "workspace-id") {
		line = append(line, "--workspace-id", workspace)
	}
	return line
}

// commandLines is one command line for each tool that calls the API: its catalog example, or its entry
// in givenArguments.
func commandLines(t *testing.T, env map[string]string) [][]string {
	t.Helper()
	byTool := map[string]*command{}
	for _, cmd := range everyCommand(t) {
		byTool[cmd.tool.Name] = cmd
	}
	firsts := map[string]string{}
	first := func(list string) string {
		if _, read := firsts[list]; !read {
			res := invoke(t, env, false, commandLine(t, byTool[list], nil, apitest.Workspace)...)
			firsts[list] = firstID(res.stdout)
		}
		return firsts[list]
	}
	var lines [][]string
	for _, e := range server.Catalog() {
		if e.Capability == server.NoCapability {
			continue // the docs and the skills, which docs_test.go and skills_test.go call
		}
		args, given := givenArguments[e.Name]
		if !given {
			var whole bool
			if args, whole = e.ExampleArgs(time.Now().UTC(), first); !whole {
				t.Errorf("%s: the API lists nothing its example reads", e.Command)
				continue
			}
		}
		lines = append(lines, commandLine(t, byTool[e.Name], args, apitest.Workspace))
	}
	return lines
}

func TestHelpNeedsNoToken(t *testing.T) {
	for _, args := range [][]string{{"--help"}, {"help"}, {"help", "cost", "query"}, {"cost", "query", "--help"}, {"cost", "query", "-h"},
		{"help", "budget"}, {"budget", "--help"}, {"help", "budget", "create"}, {"budget", "create", "--help"}, {"version"}, {"--version"},
		{"help", "whoami"}, {"help", "mcp"}, {"help", "mcp", "install"}, {"whoami", "--help"}, {"mcp", "install", "--help"}, {"mcp", "serve", "--help"}} {
		res := invoke(t, map[string]string{}, false, args...)
		if res.code != exitOK || res.stdout == "" || res.stderr != "" {
			t.Errorf("costnative %v: exit %d, stdout %q, stderr %q", args, res.code, res.stdout, res.stderr)
		}
	}
	if res := invoke(t, nil, false); res.code != exitUsage || !strings.Contains(res.stderr, "Commands:") {
		t.Errorf("no arguments: exit %d, stderr %q; want the usage and exit 2", res.code, res.stderr)
	}
	if res := invoke(t, nil, false, "version"); strings.TrimSpace(res.stdout) != version {
		t.Errorf("version printed %q, want %q", res.stdout, version)
	}
}

// Every tool is called through its command. The contract's API refuses a request the contract does not
// take, so a flag that reaches the API under a wrong name fails here.
func TestEveryCommandCallsTheAPI(t *testing.T) {
	t.Parallel()
	api, env := fullAPI(t)
	lines := commandLines(t, env)
	for i, res := range invokeEach(t, env, false, lines) {
		if res.code != exitOK || res.stderr != "" || !json.Valid([]byte(res.stdout)) {
			t.Errorf("costnative %s: exit %d, stderr %q, stdout %.200q; want exit 0 and JSON", strings.Join(lines[i], " "), res.code, res.stderr, res.stdout)
		}
	}
	requests := api.Requests()
	if len(requests) < len(lines) {
		t.Errorf("%d commands sent %d requests", len(lines), len(requests))
	}
	for _, r := range requests {
		// The audit log keeps the user agent beside a change, and the API refuses agents' writes by the marker.
		if got := r.Header.Get("User-Agent"); !strings.HasPrefix(got, cliUserAgent+"/"+version) {
			t.Errorf("%s carries the user agent %q, want the command line's", r.Operation, got)
		}
		if got := r.Header.Get(apitest.AgentHeader); got != server.AgentName+"/"+version {
			t.Errorf("%s carries %s: %q, want the tools' name and version", r.Operation, apitest.AgentHeader, got)
		}
	}
}

// A command line has no bound on an answer's size, so a list that names no page size reads the largest.
func TestListsAskForFullPages(t *testing.T) {
	t.Parallel()
	api, env := fullAPI(t)
	for _, tc := range []struct {
		args      []string
		operation string
		want      string
	}{
		{[]string{"budget", "list", "--workspace-id", apitest.Workspace}, "ListBudgets", "100"},
		{[]string{"anomaly", "list"}, "ListAnomalies", "100"},
		{[]string{"savings-finding", "list", "--workspace-id", apitest.Workspace}, "ListSavingsFindings", "100"},
		{[]string{"savings-finding", "list", "--workspace-id", apitest.Workspace, "--limit", "7"}, "ListSavingsFindings", "7"},
		{[]string{"cost", "query", "--workspace-id", apitest.Workspace, "--date-range", "lastMonth"}, "QueryCosts", "500"},
	} {
		if res := invoke(t, env, false, tc.args...); res.code != exitOK {
			t.Errorf("%v: exit %d, stderr %q", tc.args, res.code, res.stderr)
			continue
		}
		if got := api.Last(tc.operation).Query.Get("limit"); got != tc.want {
			t.Errorf("%v asks for %q, want %s", tc.args, got, tc.want)
		}
	}
}

func TestFlagsReachTheAPI(t *testing.T) {
	api, env := fullAPI(t)
	run := func(args ...string) apitest.Request {
		t.Helper()
		line := append([]string{"cost", "query", "--workspace-id", apitest.Workspace}, args...)
		if res := invoke(t, env, false, line...); res.code != exitOK {
			t.Fatalf("exit %d: %s", res.code, res.stderr)
		}
		return api.Last("QueryCosts")
	}
	q := run("--start-date", "2026-10-01", "--end-date=2026-10-31", "--group-by", "serviceName", "--group-by", "region", "--cost-basis", "effective").Query
	if got := q["groupBy"]; !slices.Equal(got, []string{"serviceName", "region"}) {
		t.Errorf("groupBy %v, want both, in order", got)
	}
	if q.Get("costBasis") != "effective" || q.Get("startDate") != "2026-10-01" || q.Get("endDate") != "2026-10-31" || q.Get("workspaceId") != apitest.Workspace {
		t.Errorf("query %v", q)
	}
	// The API counts the workspace's own cost when none is named, so a flag left out is not sent.
	if q := run("--date-range", "lastMonth").Query; q.Has("costBasis") {
		t.Errorf("costBasis %q sent without the flag", q.Get("costBasis"))
	}

	// A nullable boolean left out is not sent, so the API applies its own default, and false is sent.
	update := []string{"cost-report", "update", "--cost-report-id", idOf("crp"), "--name", "Renamed"}
	if res := invoke(t, env, false, update...); res.code != exitOK {
		t.Fatalf("exit %d: %s", res.code, res.stderr)
	}
	if body := api.Last("UpdateCostReport").Body; carries(body, "showForecast") {
		t.Errorf("showForecast sent unasked: %v", body)
	}
	if res := invoke(t, env, false, append(update, "--show-forecast=false")...); res.code != exitOK {
		t.Fatalf("exit %d: %s", res.code, res.stderr)
	}
	if body := api.Last("UpdateCostReport").Body; !carries(body, "showForecast") {
		t.Errorf("--show-forecast=false sent %v", body)
	}
}

// carries reports whether body holds a member of that name at any depth.
func carries(body map[string]any, member string) bool {
	for name, value := range body {
		if inner, isObject := value.(map[string]any); name == member || isObject && carries(inner, member) {
			return true
		}
	}
	return false
}

func TestATableOnATerminal(t *testing.T) {
	api, env := fullAPI(t)
	res := invoke(t, env, true, "cost", "query", "--date-range", "lastMonth", "--workspace-id", apitest.Workspace)
	if res.code != exitOK {
		t.Fatalf("exit %d: %s", res.code, res.stderr)
	}
	for _, want := range []string{"data:", "meta."} {
		if !strings.Contains(res.stdout, want) {
			t.Errorf("table lacks %q:\n%s", want, res.stdout)
		}
	}
	if json.Valid([]byte(res.stdout)) {
		t.Errorf("a terminal got JSON:\n%s", res.stdout)
	}

	// --output overrides the terminal both ways.
	budgets := []string{"budget", "list", "--workspace-id", apitest.Workspace}
	if res := invoke(t, env, true, append(budgets, "--output", "json")...); !json.Valid([]byte(res.stdout)) {
		t.Errorf("--output json on a terminal printed:\n%s", res.stdout)
	}
	if res := invoke(t, env, false, append(budgets, "--output=table")...); !strings.Contains(res.stdout, "data:") {
		t.Errorf("--output table off a terminal printed:\n%s", res.stdout)
	}

	// A customer-written name reaches the terminal escaped.
	api.Answer("ListWorkspaces", func(answer map[string]any) {
		answer["data"].([]any)[0].(map[string]any)["name"] = "Prod\x1b[31m"
	})
	res = invoke(t, env, true, "workspace", "list")
	if strings.Contains(res.stdout, "\x1b") || !strings.Contains(res.stdout, `Prod\u001b[31m`) {
		t.Errorf("the control character was not escaped:\n%q", res.stdout)
	}
}

func TestUsageErrorsExit2BeforeAnyCall(t *testing.T) {
	api, env := fullAPI(t)
	for name, tc := range map[string]struct {
		args []string
		want string
	}{
		"unknown command":      {[]string{"everything"}, `unknown command "everything"`},
		"unknown verb":         {[]string{"budget", "burn"}, `unknown command "budget burn"`},
		"a noun alone":         {[]string{"budget"}, "budget needs a verb after it"},
		"the old spelling":     {[]string{"list-budgets"}, `unknown command "list-budgets"`},
		"unknown flag":         {[]string{"budget", "list", "--color"}, "unknown flag --color"},
		"bad integer":          {[]string{"budget", "list", "--page", "two"}, "--page takes a whole number"},
		"bad boolean":          {[]string{"note", "list", "--include-resolved=maybe"}, "--include-resolved takes true or false"},
		"missing required":     {[]string{"commitment", "get-coverage", "--start-date", "2026-10-01"}, "missing --end-date"},
		"positional":           {[]string{"budget", "list", apitest.Workspace}, "unexpected argument"},
		"bad output":           {[]string{"budget", "list", "--output", "yaml"}, "--output takes json or table"},
		"help of no command":   {[]string{"help", "nothing"}, `unknown command "nothing"`},
		"a value of no choice": {[]string{"anomaly", "list", "--workspace-id", apitest.Workspace, "--severities", "loud"}, "costnative anomaly list --help lists its flags"},
		"an empty value": {[]string{"cost-report", "update", "--cost-report-id", idOf("crp"), "--folder-id", ""},
			"--folder-id is empty: leave it out to keep what is stored, or take it away with --clear folder-id; costnative cost-report update --help lists its flags"},
		"a clear of no flag": {[]string{"folder", "update", "--folder-id", idOf("fld"), "--clear", "folder-name"}, "parent-folder-id"},
		"an empty element":   {[]string{"cost", "query", "--workspace-id", apitest.Workspace, "--date-range", "last7Days", "--group-by", "region,"}, "--group-by[1] is empty"},
	} {
		t.Run(name, func(t *testing.T) {
			res := invoke(t, env, false, tc.args...)
			if res.code != exitUsage {
				t.Errorf("exit %d, want 2; stderr %q", res.code, res.stderr)
			}
			if res.stdout != "" || !strings.HasPrefix(res.stderr, "costnative: ") || !strings.Contains(res.stderr, tc.want) {
				t.Errorf("stdout %q, stderr %q, want it to say %q", res.stdout, res.stderr, tc.want)
			}
		})
	}
	if requests := api.Requests(); len(requests) != 0 {
		t.Errorf("a wrong command line reached the API: %v", requests)
	}
}

// A word another tool uses for the same thing is told the command it stands for, alone: the list of every
// command would bury it. A word that is close to nothing gets the list.
func TestAnUnknownCommandNamesTheOneMeant(t *testing.T) {
	for line, want := range map[string]string{
		"report list":            "did you mean costnative cost-report list?",
		"report ls":              "did you mean costnative cost-report list?",
		"reports list":           "did you mean costnative cost-report list?",
		"cost-reports list":      "did you mean costnative cost-report list?",
		"report list --page 2":   "did you mean costnative cost-report list?",
		"budget ls":              "did you mean costnative budget list?",
		"budgets list":           "did you mean costnative budget list?",
		"budegt list":            "did you mean costnative budget list?",
		"budget craete --name x": "did you mean costnative budget create?",
		"savings list":           "did you mean costnative savings-finding list?",
		"estimate submit":        "did you mean costnative cost-estimate submit?",
		"mcp instal":             "did you mean costnative mcp install?",
		"-v":                     "did you mean costnative version?",
		"whoam":                  "did you mean costnative whoami?",
	} {
		res := invoke(t, nil, false, strings.Fields(line)...)
		first, rest, _ := strings.Cut(res.stderr, "\n")
		if res.code != exitUsage || !strings.HasPrefix(first, "costnative: unknown command ") || !strings.HasSuffix(first, "; "+want) || rest != "" {
			t.Errorf("costnative %s: exit %d, %q; want 2 and %q alone", line, res.code, res.stderr, want)
		}
	}
	// A noun alone, or with a verb it does not have, gets that noun's commands.
	for line, noun := range map[string]string{"report": "cost-report", "reports --help": "cost-report", "report burn": "cost-report"} {
		res := invoke(t, nil, false, strings.Fields(line)...)
		if res.code != exitUsage || !strings.Contains(res.stderr, "did you mean costnative "+noun+"?") || !strings.Contains(res.stderr, "costnative "+noun+" list") {
			t.Errorf("costnative %s: exit %d, %q; want the commands of %s", line, res.code, res.stderr, noun)
		}
	}
	for _, line := range []string{"everything", "list-budgets", "budget burn"} {
		if res := invoke(t, nil, false, strings.Fields(line)...); strings.Contains(res.stderr, "did you mean") {
			t.Errorf("costnative %s was taken for another command: %.200s", line, res.stderr)
		}
	}
}

// A command whose tool has an example shows it in the form a shell takes.
func TestHelpShowsAnExample(t *testing.T) {
	for line, want := range map[string]string{
		"cost get-summary":        "\nExample:\n  costnative cost get-summary --date-range last7Days\n",
		"cost get-change-tree":    " --group-by serviceName\n",
		"cost-report get-data":    "\nExample:\n  costnative cost-report get-data --cost-report-id <id>\n",
		"budget get-grid":         " --budget-id <id> --period-count 2\n",
		"allocation-rule preview": ` --filter "costs.provider = 'aws'" `,
		"docs search":             ` --search "how do I manage budgets with Terraform?"`,
	} {
		if res := invoke(t, nil, false, append(strings.Fields(line), "--help")...); res.code != exitOK || !strings.Contains(res.stdout, want) {
			t.Errorf("costnative %s --help: exit %d, want %q in\n%s", line, res.code, want, res.stdout)
		}
	}
	for _, cmd := range everyCommand(t) {
		_, example, shown := strings.Cut(commandHelp(cmd, everyCommand(t)), "\nExample:\n  costnative "+cmd.name)
		if cmd.example == "" != !shown {
			t.Errorf("%s has the example %q, shown: %t", cmd.name, cmd.example, shown)
		}
		if strings.ContainsAny(example, "{}") {
			t.Errorf("%s --help leaves a placeholder of the registry: %s", cmd.name, example)
		}
	}
}

// A file of values is longer than a shell passes as one argument, so a JSON flag reads it from a file or
// from stdin.
func TestAJSONFlagReadsAFileOrStdin(t *testing.T) {
	api, env := fullAPI(t)
	const values = `[{"date":"2026-10-01","amount":"12.5"},{"date":"2026-10-02","amount":"13"}]`
	path := filepath.Join(t.TempDir(), "values.json")
	if err := os.WriteFile(path, []byte(values), 0o600); err != nil {
		t.Fatal(err)
	}
	from := func(stdin, value string) result {
		var stdout, stderr bytes.Buffer
		code := run(context.Background(), &cli{
			args: []string{"business-metric", "import-values", "--business-metric-id", idOf("bmt"), "--values", value}, getenv: func(k string) string { return env[k] },
			stdin: strings.NewReader(stdin), stdout: &stdout, stderr: &stderr,
		})
		return result{code: code, stdout: stdout.String(), stderr: stderr.String()}
	}
	if res := from("", values); res.code != exitOK {
		t.Fatalf("the values on the command line: exit %d, %s", res.code, res.stderr)
	}
	want := api.Last("ImportBusinessMetricValues").Body
	for value, stdin := range map[string]string{"@" + path: "", "@-": values} {
		if res := from(stdin, value); res.code != exitOK || !reflect.DeepEqual(api.Last("ImportBusinessMetricValues").Body, want) {
			t.Errorf("--values %s: exit %d, %s; sent %v, want %v", value, res.code, res.stderr, api.Last("ImportBusinessMetricValues").Body, want)
		}
	}
	before := len(api.Requests())
	for value, says := range map[string]string{
		"@" + path + ".absent": "--values: open " + path + ".absent: no such file",
		"@-":                   "--values takes a JSON array, and stdin holds none",
	} {
		if res := from(`{"date":"2026-10-01"}`, value); res.code != exitUsage || !strings.Contains(res.stderr, says) {
			t.Errorf("--values %s: exit %d, %q; want 2 and %q", value, res.code, res.stderr, says)
		}
	}
	if n := len(api.Requests()); n != before {
		t.Errorf("a file that cannot be read sent %d requests", n-before)
	}
}

func TestAccessFailuresExit3BeforeTheCall(t *testing.T) {
	const narrow = "cfk_org_narrow-token-never-printed"
	budgets := []string{"budget", "list", "--workspace-id", apitest.Workspace}
	create := []string{"budget", "create", "--name", "x", "--currency", "USD", "--amount", "1", "--workspace-id", apitest.Workspace}
	api := apitest.New(t, contractPath,
		apitest.Token{Secret: tokenSecret, Capabilities: names(catalogCapabilities())},
		apitest.Token{Secret: workspaceSecret, Workspace: apitest.Workspace, Capabilities: names(catalogCapabilities())},
		apitest.Token{Secret: narrow, Capabilities: []string{string(costnative.APITokenCapabilityViewBudgets)}})
	api.SetAgentWrites(false)
	for name, tc := range map[string]struct {
		env  map[string]string
		args []string
		want string
	}{
		"no token": {map[string]string{}, budgets, "COSTNATIVE_API_TOKEN is not set"},
		"plain http": {map[string]string{"COSTNATIVE_API_TOKEN": tokenSecret, "COSTNATIVE_BASE_URL": "http://api.costnative.com"}, budgets,
			"COSTNATIVE_BASE_URL"},
		"refused token":      {environment(api, "cfk_org_wrong"), budgets, `"status":401`},
		"missing capability": {environment(api, narrow), []string{"anomaly", "list"}, "lacks the viewAnomalies capability anomaly list needs"},
		"write capability missing": {environment(api, narrow), create,
			"lacks the createBudget capability budget create needs; create one under Settings, API tokens carrying it"},
		// The token carries viewUsers, but the API takes the teams from an organization token alone.
		"an organization's command": {environment(api, workspaceSecret), []string{"team", "list"},
			`is a workspace token, and team list needs an organization token; create one under Settings, API tokens`},
		// The token carries createBudget, but its organization does not let AI agents write.
		"writes not allowed": {environment(api, tokenSecret), create, agentWritesRefused},
	} {
		t.Run(name, func(t *testing.T) {
			res := invoke(t, tc.env, false, tc.args...)
			if res.code != exitAccess || !strings.Contains(res.stderr, tc.want) || res.stdout != "" {
				t.Errorf("exit %d, stdout %q, stderr %q; want exit 3 saying %q", res.code, res.stdout, res.stderr, tc.want)
			}
		})
	}
	if requests := api.Requests(); len(requests) != 0 {
		t.Errorf("a command the token may not run called the API: %v", requests)
	}
}

func TestARefusalOfAccessByTheAPIExits3(t *testing.T) {
	api, env := fullAPI(t)
	res := invoke(t, environment(api, workspaceSecret), false, "budget", "list", "--workspace-id", apitest.OtherWorkspace)
	if res.code != exitAccess || !strings.Contains(res.stderr, `"status":403`) || res.stdout != "" {
		t.Errorf("another workspace: exit %d, stdout %q, stderr %q", res.code, res.stdout, res.stderr)
	}
	// The organization turned the setting off after the command read who the token is.
	api.Refuse("CreateFolder", http.StatusForbidden, agentWritesDisabled, "refused")
	res = invoke(t, env, false, "folder", "create", "--name", "x", "--workspace-id", apitest.Workspace)
	if res.code != exitAccess || !strings.Contains(res.stderr, agentWritesRefused) {
		t.Errorf("a write the API refused: exit %d, stderr %q", res.code, res.stderr)
	}
}

func TestAnAPIRefusalExits1WithTheAPIsError(t *testing.T) {
	api, env := fullAPI(t)
	api.Handle("QueryCosts", func(w http.ResponseWriter, _ *http.Request) {
		problem(w, http.StatusBadRequest, map[string]any{"type": "about:blank", "code": "validation_failed", "title": "Validation Error",
			"detail": "groupBy names an unknown dimension", "isRetryable": false, "traceId": "trace-400",
			"errors": []map[string]any{{"field": "groupBy", "reason": "unknown dimension Nope"}}})
	})
	args := []string{"cost", "query", "--date-range", "lastMonth", "--workspace-id", apitest.Workspace}

	res := invoke(t, env, false, args...)
	if res.code != exitFailed || res.stdout != "" {
		t.Fatalf("exit %d, stdout %q", res.code, res.stdout)
	}
	var failure apiFailure
	if err := json.Unmarshal([]byte(res.stderr), &failure); err != nil {
		t.Fatalf("stderr off a terminal is not the ApiError JSON: %q", res.stderr)
	}
	if failure.Status != 400 || failure.Code != "validation_failed" || failure.TraceID != "trace-400" ||
		!strings.Contains(res.stderr, `"field":"groupBy"`) {
		t.Errorf("ApiError %+v", failure)
	}

	res = invoke(t, env, true, args...)
	want := "costnative: 400 validation_failed: groupBy names an unknown dimension; groupBy: unknown dimension Nope (trace trace-400)\n"
	if res.code != exitFailed || res.stderr != want {
		t.Errorf("on a terminal: exit %d, stderr %q, want %q", res.code, res.stderr, want)
	}
}

// A tool refuses these before it asks the API anything. The same call can never succeed, so a script
// that tries again on 1 and stops on 2 has to read 2.
func TestAWrongCallExits2BeforeAnyRequest(t *testing.T) {
	api, env := fullAPI(t)
	in := func(args ...string) []string { return append(args, "--workspace-id", apitest.Workspace) }
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"budget", "list", "--workspace-id", ""}, "--workspace-id"},
		{[]string{"budget", "update", "--budget-id", idOf("bud")}, "name at least one field to change"},
		{[]string{"budget", "update", "--budget-id", idOf("bud"), "--change-alert-thresholds", "80"}, "--change-alert-thresholds"},
		{in("budget", "create", "--name", "x", "--amount", "1", "--alert-thresholds", "most"), "whole percent"},
		{in("cost", "query", "--date-range", "custom"), "--start-date and --end-date"},
		{in("cost", "query", "--date-range", "lastMonth", "--page", "2"), "page 1 only"},
		{in("cost", "query", "--granularity", "daily"), `--granularity takes day, week, month, quarter, cumulative or hour, not "daily"`},
		{in("cost", "query", "--start-date", "yesterday"), "--start-date takes a day as YYYY-MM-DD"},
		{in("cost", "get-forecast", "--month-count", "40"), "--month-count takes a whole number from 1 to 12, not 40"},
		{in("search", "--search", " "), "--search is empty: it needs a value"},
		{in("note", "create", "--text", "x", "--context", "deploy"), "not key=value"},
		{in("note", "create", "--text", "x", "--occurred-at", "noon"), "--occurred-at"},
		{[]string{"anomaly", "update", "--anomaly-id", idOf("ano"), "--status", "ignored"}, "--ignore-reason"},
		{[]string{"dashboard", "create-widget", "--dashboard-id", idOf("dsh"), "--title", "x", "--text-content", "y", "--position-x", "0", "--position-y", "0"}, "--position-width"},
		{[]string{"dashboard", "create-widget", "--dashboard-id", idOf("dsh"), "--title", "x"}, "--cost-report-id"},
		{[]string{"dashboard", "update", "--dashboard-id", idOf("dsh"), "--filter", "costs.provider = 'aws'", "--clear", "filter"}, "send one of the two"},
		{[]string{"dashboard", "update", "--dashboard-id", idOf("dsh"), "--group-by", "region", "--clear", "group-by"}, "--group-by has a new value"},
		{in("cost-alert", "create", "--name", "x", "--type", "cost", "--threshold-amount", "1"), "needs a condition"},
		{in("report-schedule", "create", "--name", "x", "--frequency", "weekly", "--channel-ids", idOf("app")), "--cost-report-id"},
		{[]string{"savings-finding", "set-status", "--savings-finding-id", idOf("sav"), "--status", "declined"}, "needs a reason"},
		{[]string{"skill", "read", "--skill", "costnative-terraform", "--file", "../SKILL.md"}, "path inside the skill"},
	} {
		res := invoke(t, env, false, tc.args...)
		if res.code != exitUsage || !strings.Contains(res.stderr, tc.want) || strings.Contains(res.stderr, "validating") || res.stdout != "" {
			t.Errorf("costnative %s: exit %d, stderr %q, stdout %q; want exit 2 saying %q", strings.Join(tc.args, " "), res.code, res.stderr, res.stdout, tc.want)
		}
	}
	if requests := api.Requests(); len(requests) != 0 {
		t.Errorf("a wrong call reached the API: %v", requests)
	}
}

// Every command that takes a workspace finds it the same way: the flag, then the variable the Terraform
// provider reads too, then the token's own, then the one the API names. None is passed over in silence
// when it is wrong.
func TestTheWorkspaceACommandIsFor(t *testing.T) {
	const missing = "wsp_zzzzzzzzzzzzzzzzzzzzzz"
	budgets := []string{"budget", "list"}
	for name, tc := range map[string]struct {
		secret, variable string
		args             []string
		code             int
		want             string // the workspace the request names, or what stderr says
	}{
		"the default the API names":  {tokenSecret, "", budgets, exitOK, apitest.Workspace},
		"the variable":               {tokenSecret, apitest.OtherWorkspace, budgets, exitOK, apitest.OtherWorkspace},
		"the variable with spaces":   {tokenSecret, " " + apitest.OtherWorkspace + "\n", budgets, exitOK, apitest.OtherWorkspace},
		"a blank variable":           {tokenSecret, "  ", budgets, exitOK, apitest.Workspace},
		"the flag over the variable": {tokenSecret, apitest.OtherWorkspace, append(budgets, "--workspace-id", apitest.Workspace), exitOK, apitest.Workspace},
		"the token's own":            {workspaceSecret, "", budgets, exitOK, apitest.Workspace},
		"the token's own, named":     {workspaceSecret, apitest.Workspace, budgets, exitOK, apitest.Workspace},
		"a token of another workspace than the variable": {workspaceSecret, apitest.OtherWorkspace, budgets, exitAccess,
			"COSTNATIVE_WORKSPACE_ID names " + apitest.OtherWorkspace + ", and the API token \"assistant\" reaches only " + apitest.Workspace},
		"a variable that is no id":           {tokenSecret, "production", budgets, exitUsage, `COSTNATIVE_WORKSPACE_ID is "production", and a workspace's id starts with wsp_`},
		"a variable that names no workspace": {tokenSecret, missing, budgets, exitFailed, `"status":404`},
		"a flag that names no workspace":     {tokenSecret, "", append(budgets, "--workspace-id", missing), exitFailed, `"status":404`},
		// The API holds a workspace token to its workspace, and no fallback stands in for its refusal.
		"a flag that names another workspace than the token's": {workspaceSecret, "", append(budgets, "--workspace-id", apitest.OtherWorkspace), exitAccess, `"code":"forbidden"`},
		"every workspace":           {tokenSecret, "", []string{"cost", "query", "--date-range", "lastMonth"}, exitOK, ""},
		"every workspace, narrowed": {tokenSecret, apitest.OtherWorkspace, []string{"cost", "get-summary", "--date-range", "lastMonth"}, exitOK, apitest.OtherWorkspace},
		// It takes an object's id, which names its workspace.
		"a command that takes no workspace": {workspaceSecret, "production", []string{"cost-alert", "list-firings", "--cost-alert-id", idOf("alrt")}, exitOK, ""},
	} {
		t.Run(name, func(t *testing.T) {
			api, _ := fullAPI(t)
			api.Handle("ListBudgets", func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Query().Get("workspaceId") == missing {
					apitest.Problem(w, http.StatusNotFound, "not_found", "No workspace has this id")
					return
				}
				api.Write(w, "ListBudgets", api.Sample("ListBudgets"))
			})
			env := environment(api, tc.secret)
			env["COSTNATIVE_WORKSPACE_ID"] = tc.variable
			res := invoke(t, env, false, tc.args...)
			if res.code != tc.code {
				t.Fatalf("exit %d, want %d; stderr %q", res.code, tc.code, res.stderr)
			}
			requests := api.Requests()
			if tc.code != exitOK {
				if !strings.Contains(res.stderr, tc.want) {
					t.Errorf("stderr %q, want it to say %q", res.stderr, tc.want)
				}
				if byTheAPI := strings.HasPrefix(tc.want, `"`); !byTheAPI && len(requests) != 0 {
					t.Errorf("it sent %v", requests)
				}
				return
			}
			if len(requests) != 1 || requests[0].Query.Get("workspaceId") != tc.want {
				t.Errorf("it sent %v, want one request for the workspace %q", requests, tc.want)
			}
		})
	}
}

// A create lands in the workspace a list of the same command line reads.
func TestACreateFallsBackToTheSameWorkspace(t *testing.T) {
	api, env := fullAPI(t)
	for variable, want := range map[string]string{"": apitest.Workspace, apitest.OtherWorkspace: apitest.OtherWorkspace} {
		env["COSTNATIVE_WORKSPACE_ID"] = variable
		if res := invoke(t, env, false, "folder", "create", "--name", "Platform"); res.code != exitOK {
			t.Fatalf("exit %d: %s", res.code, res.stderr)
		}
		if got := api.Last("CreateFolder").Body["workspaceId"]; got != want {
			t.Errorf("with the variable %q the folder went to %v, want %s", variable, got, want)
		}
	}
}

// A token whose person has no default leaves the command nothing to fall back on.
func TestWithoutADefaultWorkspaceACommandAsksForOne(t *testing.T) {
	api, env := fullAPI(t)
	api.Handle("GetMe", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"organizationId": apitest.Organization, "tokenType": "organization",
			"tokenName": "assistant", "capabilities": names(catalogCapabilities()), "isAgentWriteAllowed": true})
	})
	res := invoke(t, env, false, "budget", "list")
	if res.code != exitUsage || !strings.Contains(res.stderr, "--workspace-id") || !strings.Contains(res.stderr, "workspace list") {
		t.Errorf("exit %d, stderr %q", res.code, res.stderr)
	}
	if requests := api.Requests(); len(requests) != 0 {
		t.Errorf("it sent %v", requests)
	}
}

func TestTheHelpSaysWhereTheWorkspaceComesFrom(t *testing.T) {
	for args, want := range map[string]string{
		"":            "COSTNATIVE_WORKSPACE_ID",
		"budget list": "default: COSTNATIVE_WORKSPACE_ID, then the token's own, then the default costnative whoami names",
		"cost query":  "default: COSTNATIVE_WORKSPACE_ID, then the token's own, then every workspace",
	} {
		if res := invoke(t, nil, false, append(strings.Fields(args), "--help")...); !strings.Contains(res.stdout, want) {
			t.Errorf("costnative %s --help leaves out %q:\n%s", args, want, res.stdout)
		}
	}
}

func TestTokenNeverPrinted(t *testing.T) {
	// The longest test here, so it runs beside the smoke (see invokeEach).
	t.Parallel()
	api, env := fullAPI(t)
	lines := commandLines(t, env)
	runs := invokeEach(t, env, true, lines)
	for id := range api.Operations() {
		if id != "GetMe" {
			api.Refuse(id, http.StatusBadRequest, "validation_failed", "bad request")
		}
	}
	runs = append(runs, invokeEach(t, env, false, lines)...)
	runs = append(runs, invokeEach(t, env, true, lines)...)
	budgets := []string{"budget", "list", "--workspace-id", apitest.Workspace}
	runs = append(runs,
		invoke(t, map[string]string{"COSTNATIVE_API_TOKEN": tokenSecret, "COSTNATIVE_BASE_URL": "http://example.com"}, true, budgets...),
		invoke(t, map[string]string{"COSTNATIVE_API_TOKEN": tokenSecret, "COSTNATIVE_BASE_URL": "http://127.0.0.1:1"}, false, budgets...),
		invoke(t, env, false, append(budgets, "--page", "x")...),
	)
	for _, r := range runs {
		if strings.Contains(r.stdout+r.stderr, tokenSecret) {
			t.Fatalf("the token was printed:\nstdout %s\nstderr %s", r.stdout, r.stderr)
		}
	}
}

func TestWhoami(t *testing.T) {
	api, env := fullAPI(t)
	res := invoke(t, env, false, "whoami")
	if res.code != exitOK || !strings.Contains(res.stdout, `"tokenName": "assistant"`) || !strings.Contains(res.stdout, `"viewCosts"`) {
		t.Errorf("exit %d, stdout %s, stderr %s", res.code, res.stdout, res.stderr)
	}
	res = invoke(t, env, true, "whoami")
	if res.code != exitOK || !strings.Contains(res.stdout, "tokenName:") || !strings.Contains(res.stdout, "defaultWorkspaceId:") {
		t.Errorf("on a terminal: exit %d, stdout %s", res.code, res.stdout)
	}
	if strings.Contains(res.stdout, tokenSecret) {
		t.Error("whoami printed the token")
	}
	if res := invoke(t, environment(api, "cfk_org_wrong"), false, "whoami"); res.code != exitAccess || !strings.Contains(res.stderr, `"status":401`) {
		t.Errorf("a refused token: exit %d, stderr %q", res.code, res.stderr)
	}
	if res := invoke(t, map[string]string{}, false, "whoami"); res.code != exitAccess {
		t.Errorf("no token: exit %d", res.code)
	}
	if res := invoke(t, env, false, "whoami", "--help"); res.code != exitOK || !strings.HasPrefix(res.stdout, "Usage: costnative whoami") {
		t.Errorf("--help: exit %d, %q", res.code, res.stdout)
	}
	if res := invoke(t, env, false, "whoami", "--all"); res.code != exitUsage {
		t.Errorf("an unknown flag: exit %d", res.code)
	}
}

// What the flag parser lets through and the tool's input schema refuses is a wrong command line too.
func TestArgumentsTheSchemaRefusesExit2(t *testing.T) {
	_, env := fullAPI(t)
	commands := everyCommand(t)
	cmd, _ := find(commands, []string{"budget", "list"})
	var stdout, stderr bytes.Buffer
	c := &cli{getenv: func(k string) string { return env[k] }, stdout: &stdout, stderr: &stderr}
	code := c.call(context.Background(), commands, cmd, map[string]any{"page": "two"}, outputJSON)
	if code != exitUsage || !strings.Contains(stderr.String(), `--page takes a whole number of at least 1 without quotes, not "two"`) ||
		!strings.Contains(stderr.String(), "costnative budget list --help") {
		t.Errorf("exit %d, stderr %q", code, stderr.String())
	}
}
