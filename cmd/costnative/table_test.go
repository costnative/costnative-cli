package main

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/costnative/costnative-cli/internal/apitest"
	"github.com/costnative/costnative-cli/internal/server"
)

// longText is a name as long as customers make theirs.
const longText = "Costs of the cloud platform team in every production account of the company"

// lengthened is a sample value with each free text as long as customers make theirs.
func lengthened(value any) any {
	switch v := value.(type) {
	case string:
		if v == "text" {
			return longText
		}
	case map[string]any:
		for name, inner := range v {
			if name != "context" { // the contract holds its keys short
				v[name] = lengthened(inner)
			}
		}
	case []any:
		for i := range v {
			v[i] = lengthened(v[i])
		}
	}
	return value
}

// listCalls is the command line of each list command, without its output.
func listCalls(t *testing.T) map[string][]string {
	t.Helper()
	ids := map[string]string{"list_cost_alerts": "alrt", "list_cost_reports": "crp", "list_business_metrics": "bmt", "list_report_schedules": "crs"}
	calls := map[string][]string{}
	for i, cmd := range everyCommand(t) {
		if !strings.HasPrefix(cmd.tool.Name, "list_") {
			continue
		}
		args, _ := server.Catalog()[i].ExampleArgs(time.Date(2026, 10, 31, 0, 0, 0, 0, time.UTC), func(list string) string { return idOf(ids[list]) })
		line := strings.Fields(cmd.name)
		for name, value := range args {
			line = append(line, "--"+strings.ReplaceAll(name, "_", "-"), value.(string))
		}
		if slices.ContainsFunc(cmd.params, func(p param) bool { return p.name == "workspace_id" }) {
			line = append(line, "--workspace-id", apitest.Workspace)
		}
		calls[cmd.tool.Name] = line
	}
	return calls
}

// tableOf is the rows of a list's table, its heading first.
func tableOf(t *testing.T, out string) []string {
	t.Helper()
	if _, rows, ok := strings.Cut("\n"+out, "\n"+server.RowsMember+":\n"); ok {
		rows, _, _ = strings.Cut(rows, "\n\n")
		return strings.Split(strings.TrimRight(rows, "\n"), "\n")
	}
	t.Fatalf("no table in:\n%s", out)
	return nil
}

// A terminal wraps a longer line over several, and a table of wrapped lines cannot be read.
func TestEveryListsTableFitsALine(t *testing.T) {
	api, env := fullAPI(t)
	for name, line := range listCalls(t) {
		for _, long := range []bool{false, true} {
			for id := range api.Operations() {
				if strings.HasPrefix(id, "List") {
					api.Answer(id, func(answer map[string]any) {
						if long {
							lengthened(answer["data"])
						}
					})
				}
			}
			res := invoke(t, env, true, line...)
			if res.code != exitOK {
				t.Errorf("%s: exit %d: %s", name, res.code, res.stderr)
				continue
			}
			for _, row := range tableOf(t, res.stdout) {
				if n := utf8.RuneCountInString(row); n > 120 {
					t.Errorf("%s: a row of the table is %d characters wide, long texts %t", name, n, long)
					break
				}
			}
		}
	}
}

// A program reads every field, whatever a table shows of them.
func TestAListsJSONIsWhole(t *testing.T) {
	api, env := fullAPI(t)
	res := invoke(t, env, true, "dashboard", "list", "--workspace-id", apitest.Workspace, "--output", "json")
	var page struct {
		Data []map[string]any `json:"data"`
	}
	if err := json.Unmarshal([]byte(res.stdout), &page); err != nil {
		t.Fatal(err)
	}
	for field := range api.Sample("ListDashboards")["data"].([]any)[0].(map[string]any) {
		if _, ok := page.Data[0][field]; !ok {
			t.Errorf("the JSON of a dashboard lacks %s", field)
		}
	}
}

// One object read by its ID is not a table of one row: each field stands on a line of its own.
func TestAnObjectReadByItsIDIsALinePerField(t *testing.T) {
	_, env := fullAPI(t)
	res := invoke(t, env, true, "budget", "list", "--budget-id", idOf("bud"))
	if res.code != exitOK {
		t.Fatalf("exit %d: %s", res.code, res.stderr)
	}
	for _, want := range []string{"id:", "name:", "currentPeriod.startDate:", "createdAt:"} {
		if !slices.ContainsFunc(strings.Split(res.stdout, "\n"), func(line string) bool { return strings.HasPrefix(line, want) }) {
			t.Errorf("no line starts with %q:\n%s", want, res.stdout)
		}
	}
	if strings.Contains(res.stdout, "data:") {
		t.Errorf("one budget stands in a table:\n%s", res.stdout)
	}
}

// fitted is the table of rows whose columns are names, at most width characters wide.
func fitted(width int, columns string, rows ...string) string {
	raw := make([]json.RawMessage, len(rows))
	for i, row := range rows {
		raw[i] = json.RawMessage(row)
	}
	return fittedTable(raw, strings.Fields(columns), width)
}

func TestATableKeepsTheFirstColumnsThatFit(t *testing.T) {
	const id = "bud_aaaaaaaaaaaaaaaaaaaaaa"
	row := `{"id":"` + id + `","note":null,"name":"` + longText + `","spend":"1234567.89000000","period":{"start":"2026-10-01","end":"2026-10-31"},` +
		`"filter":"costs.provider = 'aws'","on":true,"url":"https://console.example.test/budgets/` + id + `"}`
	const columns = "name id note spend period filter on url"
	for width, want := range map[int]string{
		// The name is cut to 40 characters, and what no row holds has no column.
		210: "name                                      id                          spend             period.start  period.end  filter                  on    url\n" +
			"Costs of the cloud platform team in eve…  bud_aaaaaaaaaaaaaaaaaaaaaa  1234567.89000000  2026-10-01    2026-10-31  costs.provider = 'aws'  true  https://console.example.test/budgets/" + id + "\n",
		// A link of which a part is missing opens nothing.
		128: "name                                      id                          spend             period.start  period.end  filter\n" +
			"Costs of the cloud platform team in eve…  bud_aaaaaaaaaaaaaaaaaaaaaa  1234567.89000000  2026-10-01    2026-10-31  costs.provide…\n",
		// Neither does a figure, so a column after it takes the room.
		82: "name                                      id                          period.start\n" +
			"Costs of the cloud platform team in eve…  bud_aaaaaaaaaaaaaaaaaaaaaa  2026-10-01\n",
		// An ID is what the next command takes, so the name gives way to it.
		50: "name                    id\n" +
			"Costs of the cloud pl…  bud_aaaaaaaaaaaaaaaaaaaaaa\n",
	} {
		got := fitted(width, columns, row, `{"note":null}`)
		if got = strings.TrimRight(got, " \n") + "\n"; got != want {
			t.Errorf("%d characters wide:\n%s\nwant:\n%s", width, got, want)
		}
	}
}

func TestATableFitsEveryWidth(t *testing.T) {
	row := `{"name":"` + longText + `","id":"bud_aaaaaaaaaaaaaaaaaaaaaa","amount":"12.50000000","arn":"arn:aws:` + strings.Repeat("x", 200) + `","text":"ä` + longText + `"}`
	for width := 40; width <= 300; width++ {
		for _, line := range strings.Split(fitted(width, "name id amount arn text", row), "\n") {
			if n := utf8.RuneCountInString(line); n > width {
				t.Fatalf("a line of %d characters in a terminal of %d: %q", n, width, line)
			}
		}
	}
}

// A cell is escaped before it is measured and cut, so no part of an escape reaches the terminal as a control.
func TestAFittedTableEscapesControlCharacters(t *testing.T) {
	got := fitted(120, "name", `{"name":"evil\u001b]0;pwned\u0007`+longText+`"}`)
	if strings.ContainsAny(got, "\x1b\x07") || !strings.Contains(got, `evil\u001b]0;pwned\u0007`) {
		t.Errorf("the table is %q", got)
	}
}

// The terminal's own width is what counts, and a list too wide for it says nothing of the fields left out
// but in the help.
func TestATableTakesTheTerminalsWidth(t *testing.T) {
	_, env := fullAPI(t)
	var stdout strings.Builder
	code := run(t.Context(), &cli{args: []string{"budget", "list", "--workspace-id", apitest.Workspace}, getenv: func(k string) string { return env[k] },
		stdout: &stdout, stderr: &stdout, stdoutTTY: true, stderrTTY: true, width: 60})
	if code != exitOK {
		t.Fatalf("exit %d: %s", code, stdout.String())
	}
	widest := 0
	for _, row := range tableOf(t, stdout.String()) {
		widest = max(widest, utf8.RuneCountInString(row))
	}
	if widest > 60 || widest < 40 {
		t.Errorf("a table for 60 characters is %d wide:\n%s", widest, stdout.String())
	}
	if help := invoke(t, nil, false, "budget", "list", "--help").stdout; !strings.Contains(help, "json for every field") {
		t.Errorf("the help does not say where every field is:\n%s", help)
	}
}
