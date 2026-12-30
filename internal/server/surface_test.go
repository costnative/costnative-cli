package server

import (
	"cmp"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/costnative/costnative-cli/internal/apitest"
	"github.com/costnative/costnative-cli/internal/costnative"
)

var (
	update         = flag.Bool("update", false, "rewrite the goldens in testdata")
	acceptBreaking = flag.Bool("accept-breaking", false, "let -update write a tools list that breaks an assistant's saved calls")
)

// golden holds value, as indented JSON, to testdata/name, which -update rewrites.
func golden(t *testing.T, name string, value any) {
	t.Helper()
	got, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	goldenText(t, filepath.Join("testdata", name), string(got)+"\n")
}

// goldenText holds got to the file at path, which -update rewrites.
func goldenText(t *testing.T, path, got string) {
	t.Helper()
	if *update {
		if err := os.WriteFile(path, []byte(got), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v; go test ./internal/server -run 'IsTheGolden|AreTheGolden' -update writes it", err)
	}
	if got != string(want) {
		t.Errorf("%s differs; review the change, then rerun with -run 'IsTheGolden|AreTheGolden' -update:\n%s", path, got)
	}
}

// everyCapability is each capability a tool needs, once.
func everyCapability() []costnative.APITokenCapability {
	var capabilities []costnative.APITokenCapability
	for _, e := range Catalog() {
		if e.Capability != NoCapability && !slices.Contains(capabilities, e.Capability) {
			capabilities = append(capabilities, e.Capability)
		}
	}
	return capabilities
}

// readOnlyPreset is what the API's Read only preset grants of the capabilities the tools need: every
// view capability outside the administration group, which holds viewUsers and viewAuditLog.
func readOnlyPreset() []costnative.APITokenCapability {
	return slices.DeleteFunc(everyCapability(), func(c costnative.APITokenCapability) bool {
		return !strings.HasPrefix(string(c), "view") || c == costnative.APITokenCapabilityViewUsers || c == costnative.APITokenCapabilityViewAuditLog
	})
}

// servedTools is the tools/list answer of an organization token with capabilities, whose organization
// lets AI agents write or not.
func servedTools(t *testing.T, capabilities []costnative.APITokenCapability, agentWrites bool) []*mcp.Tool {
	t.Helper()
	srv, err := Build(nil, &costnative.Me{TokenType: costnative.APITokenTypeOrganization, Capabilities: capabilities, IsAgentWriteAllowed: agentWrites}, Options{Version: "test"})
	if err != nil {
		t.Fatal(err)
	}
	res, err := connected(t, srv).ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	return res.Tools
}

// connected is an MCP client's session with srv, in process.
func connected(t *testing.T, srv *mcp.Server) *mcp.ClientSession {
	t.Helper()
	clientT, serverT := mcp.NewInMemoryTransports()
	ss, err := srv.Connect(context.Background(), serverT, nil)
	if err != nil {
		t.Fatal(err)
	}
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "test"}, nil).Connect(context.Background(), clientT, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cs.Close()
		_ = ss.Close()
	})
	return cs
}

// everyTool is every tool the registry holds, by name, as a client lists it.
func everyTool(t *testing.T) map[string]*mcp.Tool {
	t.Helper()
	byName := map[string]*mcp.Tool{}
	for _, tool := range servedTools(t, everyCapability(), true) {
		byName[tool.Name] = tool
	}
	return byName
}

// inputOf is a tool's input schema as a client reads it.
func inputOf(t *testing.T, tool *mcp.Tool) *jsonschema.Schema {
	t.Helper()
	raw, err := json.Marshal(tool.InputSchema)
	if err != nil {
		t.Fatal(err)
	}
	var s jsonschema.Schema
	if err := json.Unmarshal(raw, &s); err != nil {
		t.Fatal(err)
	}
	return &s
}

// properties are a tool's arguments, by name.
func properties(t *testing.T, tool *mcp.Tool) map[string]*jsonschema.Schema {
	t.Helper()
	return inputOf(t, tool).Properties
}

// The tools/list answer a token with every capability gets, in an organization that lets AI agents
// write, is the whole surface an assistant reads: each tool's name, description and input schema.
// It is pinned whole, so a change to what an assistant is told shows in review, and the agent
// skills' evals answer from a copy of it, which their check holds equal.
func TestToolsListIsTheGolden(t *testing.T) {
	served := map[string]any{"tools": servedTools(t, everyCapability(), true)}
	raw, err := json.Marshal(served)
	if err != nil {
		t.Fatal(err)
	}
	pinned, err := os.ReadFile(filepath.Join("testdata", "tools-list.json"))
	if err != nil {
		t.Fatal(err)
	}
	if broken := brokenCalls(t, pinned, raw); len(broken) > 0 && !*acceptBreaking {
		t.Fatalf("saved prompts, skills and scripts call these; keep them, or accept the break with -accept-breaking:\n%s", strings.Join(broken, "\n"))
	}
	golden(t, "tools-list.json", served)
}

// brokenCalls names what a call that worked against the tools list before no longer finds in after: a
// tool, an argument, a value of one, its type, or its being optional. What is added breaks no call.
func brokenCalls(t *testing.T, before, after []byte) []string {
	t.Helper()
	type list struct {
		Tools []struct {
			Name        string            `json:"name"`
			InputSchema jsonschema.Schema `json:"inputSchema"`
		} `json:"tools"`
	}
	schemas := func(raw []byte) map[string]*jsonschema.Schema {
		var l list
		if err := json.Unmarshal(raw, &l); err != nil {
			t.Fatal(err)
		}
		byName := map[string]*jsonschema.Schema{}
		for _, tool := range l.Tools {
			byName[tool.Name] = &tool.InputSchema
		}
		return byName
	}
	var broken []string
	var compare func(path string, was, is *jsonschema.Schema)
	compare = func(path string, was, is *jsonschema.Schema) {
		if is == nil {
			broken = append(broken, path+" is gone")
			return
		}
		types := func(s *jsonschema.Schema) []string {
			if s.Type != "" {
				return []string{s.Type}
			}
			return s.Types
		}
		if taken := types(is); len(taken) > 0 && slices.ContainsFunc(types(was), func(kind string) bool { return !slices.Contains(taken, kind) }) {
			broken = append(broken, fmt.Sprintf("%s takes %v, no longer %v", path, taken, types(was)))
		}
		if len(is.Enum) > 0 {
			if len(was.Enum) == 0 && len(types(was)) > 0 {
				broken = append(broken, path+" takes only listed values now")
			}
			for _, value := range was.Enum {
				if !slices.Contains(is.Enum, value) {
					broken = append(broken, fmt.Sprintf("%s no longer takes %v", path, value))
				}
			}
		}
		for _, name := range is.Required {
			if !slices.Contains(was.Required, name) {
				broken = append(broken, path+"."+name+" is required now")
			}
		}
		for _, name := range slices.Sorted(maps.Keys(was.Properties)) {
			compare(path+"."+name, was.Properties[name], is.Properties[name])
		}
		if was.Items != nil && is.Items != nil {
			compare(path+"[]", was.Items, is.Items)
		}
	}
	now := schemas(after)
	was := schemas(before)
	for _, name := range slices.Sorted(maps.Keys(was)) {
		compare(name, was[name], now[name])
	}
	return broken
}

func TestBrokenCallsNamesWhatACallNoLongerFinds(t *testing.T) {
	list := func(name, properties, required string) []byte {
		return fmt.Appendf(nil, `{"tools":[{"name":%q,"inputSchema":{"type":"object","properties":{%s},"required":[%s]}}]}`, name, properties, required)
	}
	const sort, limit = `"sort":{"type":"string","enum":["cost","name"]}`, `"limit":{"type":"integer"}`
	before := list("query", sort+","+limit, `"sort"`)
	for want, after := range map[string][]byte{
		"":                                list("query", `"sort":{"type":"string","enum":["cost","name","date"]},"page":{"type":"integer"},`+limit, `"sort"`),
		"query is gone":                   list("query_costs", sort+","+limit, `"sort"`),
		"query.limit is gone":             list("query", sort, `"sort"`),
		"query.limit is required now":     list("query", sort+","+limit, `"sort","limit"`),
		"query.sort no longer takes name": list("query", `"sort":{"type":"string","enum":["cost"]},`+limit, `"sort"`),
		"query.limit takes only listed values now":        list("query", sort+`,"limit":{"type":"integer","enum":[10]}`, `"sort"`),
		"query.limit takes [string], no longer [integer]": list("query", sort+`,"limit":{"type":"string"}`, `"sort"`),
	} {
		if got := strings.Join(brokenCalls(t, before, after), "; "); got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
}

// The registry as the documentation's tables, the console's panel and the skills' check read it, which
// have no Go toolchain: each tool in its order with its command, what gates it, its arguments, and the
// fields of a row where a page answers short ones.
func TestCatalogIsTheGolden(t *testing.T) {
	served := everyTool(t)
	type entry struct {
		Name         string   `json:"name"`
		Title        string   `json:"title"`
		Command      string   `json:"command"`
		Summary      string   `json:"summary"`
		Capability   string   `json:"capability,omitempty"`
		Label        string   `json:"label,omitempty"`
		Writes       bool     `json:"writes,omitempty"`
		Organization bool     `json:"organization,omitempty"`
		Arguments    []string `json:"arguments"`
		ShortRow     []string `json:"shortRow,omitempty"`
	}
	var entries []entry
	for _, e := range Catalog() {
		var shortRow []string
		if e.ReadsOne != "" {
			shortRow = e.Columns
		}
		entries = append(entries, entry{Name: e.Name, Title: e.Title, Command: e.Command, Summary: e.Summary, Capability: string(e.Capability),
			Label: capabilityLabels[e.Capability], Writes: e.Writes, Organization: e.Organization,
			Arguments: slices.AppendSeq([]string{}, slices.Values(slices.Sorted(maps.Keys(properties(t, served[e.Name]))))), ShortRow: shortRow})
	}
	golden(t, "catalog.json", map[string]any{"tools": entries})
}

// The README's table of tools is the catalog's, so a tool is described there without being written
// down a second time.
func TestReadmeTableIsTheGolden(t *testing.T) {
	const path, start, end = "../../README.md", "<!-- tools:start -->\n", "<!-- tools:end -->\n"
	raw, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		t.Skip("the hosted server's copy of this package has no README beside it")
	}
	if err != nil {
		t.Fatal(err)
	}
	before, rest, opens := strings.Cut(string(raw), start)
	_, after, closes := strings.Cut(rest, end)
	if !opens || !closes {
		t.Fatalf("%s holds no table between %q and %q", path, start, end)
	}
	table := "| Tool | Command | What it does | Needs |\n|---|---|---|---|\n"
	for _, e := range Catalog() {
		needs := "nothing"
		if e.Capability != NoCapability {
			needs = fmt.Sprintf("`%s` (%s)", e.Capability, capabilityLabels[e.Capability])
		}
		if e.Organization {
			needs += ", an organization token"
		}
		if e.Writes {
			needs += ", agent writes on"
		}
		table += fmt.Sprintf("| `%s` | `costnative %s` | %s | %s |\n", e.Name, e.Command, e.Summary, needs)
	}
	goldenText(t, path, before+start+table+end+after)
}

// A tool and a command are one declaration: each tool names one command of its own, a noun and a
// verb but for search, and says in one line for a person what it does.
func TestEveryToolHasACommandOfItsOwn(t *testing.T) {
	form := regexp.MustCompile(`^(search|[a-z]+(-[a-z]+)* [a-z]+(-[a-z]+)*)$`)
	tools := map[string]string{}
	for _, e := range Catalog() {
		if !form.MatchString(e.Command) {
			t.Errorf("%s's command is %q, not a noun and a verb", e.Name, e.Command)
		}
		if other, taken := tools[e.Command]; taken {
			t.Errorf("%s and %s are both the command %q", other, e.Name, e.Command)
		}
		tools[e.Command] = e.Name
		if e.Summary == "" || strings.HasSuffix(e.Summary, ".") || strings.Contains(e.Summary, "_") || len(e.Summary) > 80 {
			t.Errorf("%s's summary %q is not one line for a person, without a full stop or a tool's name", e.Name, e.Summary)
		}
	}
}

// A tool that reads one object beside the tool that lists them, with the same capability and no
// argument of its own but the object's id, only repeats what the list answers whole.
func TestNoGetToolRepeatsItsList(t *testing.T) {
	served := everyTool(t)
	lists := map[costnative.APITokenCapability][]string{}
	for _, e := range Catalog() {
		if strings.HasPrefix(e.Name, "list_") {
			lists[e.Capability] = append(lists[e.Capability], strings.TrimPrefix(e.Name, "list_"))
		}
	}
	for _, e := range Catalog() {
		object, isGet := strings.CutPrefix(e.Name, "get_")
		if isGet && len(properties(t, served[e.Name])) == 1 && slices.Contains(lists[e.Capability], object+"s") {
			t.Errorf("%s takes one id and reads what list_%ss answers; give the list an id instead", e.Name, object)
		}
	}
}

// Two tools that write with one capability, do the same kind of thing and take nothing but the id of
// the same object are one tool with an argument.
func TestNoTwoWritesDifferOnlyInTheirName(t *testing.T) {
	served := everyTool(t)
	seen := map[string]string{}
	for _, tool := range (&handlers{}).tools() {
		if tool.effect == reads {
			continue
		}
		names := slices.DeleteFunc(slices.Sorted(maps.Keys(properties(t, served[tool.name]))), func(name string) bool { return name == "workspace_id" })
		if len(names) != 1 || !strings.HasSuffix(names[0], "_id") {
			continue
		}
		key := fmt.Sprint(tool.capability, tool.effect, names[0])
		if other, taken := seen[key]; taken {
			t.Errorf("%s and %s take only %s and write with %s; make them one tool", other, tool.name, names[0], tool.capability)
		}
		seen[key] = tool.name
	}
}

// A client keeps the output schema it listed and refuses every later answer that has one more field,
// so no tool declares one.
func TestNoToolDeclaresAnOutputSchema(t *testing.T) {
	for name, tool := range everyTool(t) {
		if tool.OutputSchema != nil {
			t.Errorf("%s declares an output schema", name)
		}
	}
}

// One word has one meaning across the tools: an argument has the same type and values wherever it
// stands, but for the ones listed with why they differ.
func TestAnArgumentMeansOneThing(t *testing.T) {
	differ := map[string]string{
		"group_by":        "one value where the tool splits by one dimension, a list elsewhere",
		"clear":           "the values each tool can take away",
		"cost_basis":      "a change in cost is measured billed or effective only",
		"status":          "each object has states of its own",
		"statuses":        "each list has states of its own",
		"measure":         "a budget and an alert measure less than a cost query",
		"granularity":     "a metric's and a coverage's periods are fewer than a cost query's",
		"sort":            "each list has orders of its own",
		"sources":         "a savings finding's sources are not a note's",
		"types":           "each list has types of its own",
		"tags":            "a cost line's tags have values, a note's and a dashboard's are words",
		"comparison_mode": "a saved report states that it compares with nothing, a dashboard leaves it to its reports",
	}
	type use struct{ tool, shape string }
	first := map[string]use{}
	differed := map[string]bool{}
	for _, e := range Catalog() {
		for name, prop := range properties(t, everyToolOnce(t)[e.Name]) {
			shape := shapeOf(prop)
			held, seen := first[name]
			switch {
			case !seen:
				first[name] = use{e.Name, shape}
			case held.shape != shape:
				differed[name] = true
				if _, why := differ[name]; !why {
					t.Errorf("%s is %s in %s and %s in %s", name, held.shape, held.tool, shape, e.Name)
				}
			}
		}
	}
	for name := range differ {
		if !differed[name] {
			t.Errorf("%s means one thing everywhere, so it needs no reason to differ", name)
		}
	}
}

var listedOnce map[string]*mcp.Tool

func everyToolOnce(t *testing.T) map[string]*mcp.Tool {
	t.Helper()
	if listedOnce == nil {
		listedOnce = everyTool(t)
	}
	return listedOnce
}

// shapeOf is a schema's type and values, without what varies by the tool's need for it.
func shapeOf(s *jsonschema.Schema) string {
	types := slices.DeleteFunc(append(slices.Clone(s.Types), s.Type), func(name string) bool { return name == "" || name == "null" })
	shape := strings.Join(types, "|")
	if len(s.Enum) > 0 {
		shape += fmt.Sprint(s.Enum)
	}
	if s.Items != nil {
		shape += " of " + shapeOf(s.Items)
	}
	return shape
}

// snake is a name of the contract as the tools write it.
func snake(name string) string {
	name = strings.ReplaceAll(name, "BigQuery", "Bigquery")
	return strings.ToLower(regexp.MustCompile(`([a-z0-9])([A-Z])`).ReplaceAllString(name, "${1}_$2"))
}

// operationPaths is each operation of the contract by its id, with the path it is called at.
func operationPaths(t *testing.T) map[string]string {
	t.Helper()
	paths := map[string]string{}
	for path, item := range contract(t).Paths {
		for _, raw := range item {
			var operation struct {
				ID string `json:"operationId"`
			}
			if err := json.Unmarshal(raw, &operation); err == nil && operation.ID != "" {
				paths[operation.ID] = path
			}
		}
	}
	return paths
}

// An assistant that has read the API reference, an SDK or a Terraform file looks for a tool by the
// operation's name, so a tool carries it. The ones listed have no single operation behind them.
func TestAToolIsNamedAfterItsOperation(t *testing.T) {
	joined := map[string]string{
		"get_workspace_context":      "joins what an assistant needs first",
		"search_saved_objects":       "searches the names of several lists",
		"suggest_group_by":           "compares several cost reads",
		"set_team_default_dashboard": "sets one field of a team, found by its dashboard",
		"set_savings_finding_status": "accepts, declines or implements, three operations",
		"get_plan_usage":             "joins the plan and the usage",
		"search_docs":                "reads the documentation",
		"get_doc_page":               "reads the documentation",
		"get_skill":                  "reads a skill the program carries",
	}
	named := map[string]bool{}
	for id := range operationPaths(t) {
		named[snake(id)] = true
	}
	for _, e := range Catalog() {
		if _, listed := joined[e.Name]; listed == named[e.Name] {
			t.Errorf("%s: an operation has this name: %t, listed as having none: %t", e.Name, named[e.Name], listed)
		}
		delete(joined, e.Name)
	}
	for name := range joined {
		t.Errorf("%s is listed and is no tool", name)
	}
}

// operation is what the contract says of one operation's request.
type operation struct {
	ID         string `json:"operationId"`
	Parameters []struct {
		Name     string `json:"name"`
		In       string `json:"in"`
		Required bool   `json:"required"`
		Schema   struct {
			Type    string   `json:"type"`
			Minimum *float64 `json:"minimum"`
			Maximum *float64 `json:"maximum"`
		} `json:"schema"`
	} `json:"parameters"`
	Body struct {
		Content map[string]struct {
			Schema struct {
				Ref string `json:"$ref"`
			} `json:"schema"`
		} `json:"content"`
	} `json:"requestBody"`
}

// toolOperations is the operation each tool is named after, by the tool's name.
func toolOperations(t *testing.T) map[string]operation {
	t.Helper()
	byTool := map[string]operation{}
	for _, item := range contract(t).Paths {
		for _, raw := range item {
			var op operation
			if err := json.Unmarshal(raw, &op); err == nil && op.ID != "" {
				byTool[snake(op.ID)] = op
			}
		}
	}
	return byTool
}

// A read the API narrows to one workspace takes the workspace, and a number the API bounds is bounded
// alike: a number the tool lets through and drops or the API refuses is a wrong answer or a wasted call.
// limit has no upper bound here, because a tool reads the largest page it can for a larger one.
func TestAReadTakesItsParametersAsTheContractDoes(t *testing.T) {
	operations := toolOperations(t)
	compared := 0
	for name, tool := range everyTool(t) {
		inputs := properties(t, tool)
		for _, parameter := range operations[name].Parameters {
			argument := inputs[snake(parameter.Name)]
			if parameter.In == "query" && parameter.Name == "workspaceId" && argument == nil {
				t.Errorf("%s takes no workspace_id, though %s does", name, operations[name].ID)
			}
			if parameter.In != "query" || argument == nil || parameter.Schema.Type != "integer" || parameter.Name == "limit" || len(argument.Enum) > 0 {
				continue
			}
			compared++
			least, most := parameter.Schema.Minimum, parameter.Schema.Maximum
			if least != nil && (argument.Minimum == nil || *argument.Minimum != *least) {
				t.Errorf("%s takes %s from %v, the contract from %v", name, snake(parameter.Name), value(argument.Minimum), *least)
			}
			// The last page an API could serve is no bound a caller meets.
			if most != nil && parameter.Name != "page" && (argument.Maximum == nil || *argument.Maximum != *most) {
				t.Errorf("%s takes %s up to %v, the contract up to %v", name, snake(parameter.Name), value(argument.Maximum), *most)
			}
		}
	}
	if compared == 0 {
		t.Error("no number was compared with the contract")
	}
}

// value is what bound points at, for a message.
func value(bound *float64) any {
	if bound == nil {
		return "no bound"
	}
	return *bound
}

// What a create or a preview cannot be without is a required argument, so an assistant asks for it rather
// than sending a request the API refuses, and nothing else is, so it does not make a value up.
func TestAnArgumentIsRequiredWhereTheContractRequiresIt(t *testing.T) {
	differ := map[string]string{
		"workspace_id":                     "a workspace token's own, or named by the refusal",
		"create_cost_alert.threshold":      "one of three arguments, which the refusal names",
		"preview_cost_alert.threshold":     "the same",
		"create_dashboard_widget.position": "below the others when left out",
		"trace_cost_line.cost_line":        "its fields are the arguments, each optional",
		"create_budget.amount":             "the tool sets one amount for every period, where the contract also takes one for each",
	}
	operations, met := toolOperations(t), map[string]bool{}
	for name, tool := range everyTool(t) {
		if name == "trace_cost_line" || strings.HasPrefix(name, "create_") || strings.HasPrefix(name, "preview_") {
			input, op := inputOf(t, tool), operations[name]
			required := map[string]bool{}
			for _, content := range op.Body.Content {
				for _, member := range contract(t).Components.Schemas[strings.TrimPrefix(content.Schema.Ref, "#/components/schemas/")].Required {
					required[snake(member)] = true
				}
			}
			for _, parameter := range op.Parameters {
				if parameter.In == "path" {
					required[snake(parameter.Name)] = true
				}
			}
			for _, argument := range input.Required {
				if !required[argument] {
					if differ[name+"."+argument] == "" {
						t.Errorf("%s requires %s, which the contract does not", name, argument)
					}
					met[name+"."+argument] = true
				}
			}
			for argument := range required {
				if slices.Contains(input.Required, argument) {
					continue
				}
				if differ[argument] == "" && differ[name+"."+argument] == "" {
					t.Errorf("%s leaves %s optional, which the contract requires", name, argument)
				}
				met[argument], met[name+"."+argument] = true, true
			}
		}
	}
	for listed := range differ {
		if !met[listed] {
			t.Errorf("%s is as the contract has it, so it needs no reason to differ", listed)
		}
	}
}

// field is one value a call sends: the names that lead to it in the request, and the value.
type field struct{ path, value string }

// carriedBy are the values requests carry, each once: those of the path by the contract's name for them,
// of the query and of the body.
func carriedBy(t *testing.T, requests []apitest.Request) map[field]bool {
	t.Helper()
	paths := operationPaths(t)
	fields := map[field]bool{}
	var add func(path string, value any)
	add = func(path string, value any) {
		fields[field{path, fmt.Sprint(value)}] = true
		switch v := value.(type) {
		case map[string]any:
			for name, inner := range v {
				add(path+"."+name, inner)
			}
		case []any:
			for _, inner := range v {
				if _, isObject := inner.(map[string]any); isObject {
					add(path, inner)
				}
			}
		}
	}
	for _, r := range requests {
		sent := strings.Split(r.Path, "/")
		for i, part := range strings.Split(paths[r.Operation], "/") {
			if name, isParameter := strings.CutPrefix(part, "{"); isParameter {
				add(strings.TrimSuffix(name, "}"), sent[len(sent)-len(strings.Split(paths[r.Operation], "/"))+i])
			}
		}
		for name, values := range r.Query {
			add(name, strings.Join(values, ","))
		}
		for name, value := range r.Body {
			add(name, value)
		}
	}
	return fields
}

// An argument ends in the contract's word for the field it fills, so what an assistant reads in an
// answer, the API reference or a Terraform file is what it writes. Words before it say which part of the
// request the field stands in, and all arguments of one part carry the same ones or none.
func TestAnArgumentCarriesTheContractsWord(t *testing.T) {
	other := map[string]string{
		"clear":                   "names the fields a call empties",
		"alert_thresholds":        "one text for a percentage and what it is measured against, a budget's alerts",
		"add_alert_thresholds":    "the same, beside the budget's own",
		"change_alert_thresholds": "the same, in place of the budget's own",
		// This tool has no single operation, so the word is its own.
		"set_savings_finding_status.status": "chooses between three operations",
	}
	api := newAPI(t)
	cs := session(t, api)
	served := everyTool(t)
	sends := func(tool string, args map[string]any) map[field]bool {
		before := len(api.Requests())
		if res := calls(t, cs, tool, args); res.IsError {
			t.Fatalf("%s %v was refused: %s", tool, args, textOf(res))
		}
		return carriedBy(t, api.Requests()[before:])
	}
	excused := map[string]bool{}
	for _, entry := range Catalog() {
		if entry.Capability == NoCapability {
			continue // the docs and the skills, which call no API
		}
		args := ownCall(t, entry)
		inputs := properties(t, served[entry.Name])
		own := sends(entry.Name, args)
		parts := map[string]map[string]string{}
		for _, name := range slices.Sorted(maps.Keys(inputs)) {
			fields := own
			if _, given := args[name]; !given {
				fields = sends(entry.Name, withArgument(t, entry.Name, args, inputs, name))
				maps.DeleteFunc(fields, func(f field, _ bool) bool { return own[f] })
			}
			if key := entry.Name + "." + name; other[name] != "" || other[key] != "" {
				excused[name], excused[key] = true, true
				continue
			}
			part, prefix, found := "", "", false
			for _, f := range slices.SortedFunc(maps.Keys(fields), func(a, b field) int { return cmp.Compare(a.path, b.path) }) {
				within, last := "", f.path
				if i := strings.LastIndex(f.path, "."); i >= 0 {
					within, last = f.path[:i], f.path[i+1:]
				}
				before, ends := strings.CutSuffix("_"+name, "_"+snake(last))
				if ends && (!found || len(before) < len(prefix)) {
					part, prefix, found = within, before, true
				}
			}
			if !found {
				t.Errorf("%s: %s is the contract's word for none of %v", entry.Name, name, fields)
				continue
			}
			if part == "" {
				continue
			}
			if parts[part] == nil {
				parts[part] = map[string]string{}
			}
			parts[part][prefix] = name
		}
		for part, prefixes := range parts {
			if len(prefixes) > 1 {
				t.Errorf("%s: arguments of %s start differently: %v", entry.Name, part, slices.Sorted(maps.Values(prefixes)))
			}
		}
	}
	for name := range other {
		if !excused[name] {
			t.Errorf("%s is listed and is no argument", name)
		}
	}
}

// The three alert tools take a list of groupings, as the contract's groupBy does and every report tool's.
func TestACostAlertTakesAListOfGroupings(t *testing.T) {
	served := everyTool(t)
	for _, name := range []string{"preview_cost_alert", "create_cost_alert", "update_cost_alert"} {
		arguments := properties(t, served[name])
		if got := arguments["group_by"]; !slices.Contains(got.Types, "array") {
			t.Errorf("%s takes group_by as %q %v, want a list", name, got.Type, got.Types)
		}
		for _, floor := range []string{"min_amount", "min_spend"} {
			if says, updates := strings.Contains(arguments[floor].Description, "0 removes it"), name == "update_cost_alert"; says != updates {
				t.Errorf("%s says of %s %q, but only an update takes one away", name, floor, arguments[floor].Description)
			}
		}
	}
}

// The values an argument takes are the contract's. A type of the client's holds every value of its
// schema, and one of this package's holds a part of one or its own words.
func TestArgumentVocabulariesAreTheContracts(t *testing.T) {
	part := map[string]string{
		"MessageChannel": "NotificationChannelType", "CoverageBin": "Granularity", "SavingsAnswer": "SavingsFindingStatus",
		"SplitMethod": "SegmentSplitMethod", "ReportComparison": "ComparisonMode", "WindowComparison": "ComparisonMode", "BilledOrEffective": "CostBasis",
	}
	own := []string{"UnitScale", "TermYears", "AlertClear", "NoteClear", "BudgetClear", "DashboardClear", "FolderClear",
		"ReportScheduleClear", "CostReportClear", "SavingsFindingClear", "TeamDashboardClear", "Day", "Month", "Instant"}
	spelled := map[string]string{"SQLDialect": "SqlDialect", "KPIFigure": "KpiFigure"}
	for _, argument := range argumentTypes {
		name := argument.of.Name()
		if slices.Contains(own, name) {
			continue
		}
		values := make([]string, len(argument.schema.Enum))
		for i, value := range argument.schema.Enum {
			values[i] = fmt.Sprint(value)
		}
		slices.Sort(values)
		if schema, isPart := part[name]; isPart {
			for _, value := range values {
				if !slices.Contains(contractEnum(t, schema), value) {
					t.Errorf("%s takes %q, which the contract's %s does not", name, value, schema)
				}
			}
			continue
		}
		if want := slices.Sorted(slices.Values(contractEnum(t, cmp.Or(spelled[name], name)))); !slices.Equal(values, want) {
			t.Errorf("%s takes %v, the contract's takes %v", name, values, want)
		}
	}
}

// A tool that reads costs over a window and one that saves it offer every window the contract has.
func TestAToolThatTakesAWindowOffersEveryOne(t *testing.T) {
	takes := []string{
		"create_cost_report", "update_cost_report", "create_dashboard", "update_dashboard",
		"create_dashboard_widget", "update_dashboard_widget", "get_cost_summary", "preview_cost_report", "query_costs",
	}
	every := slices.Sorted(slices.Values(contractEnum(t, "DateRange")))
	var seen []string
	for name, tool := range everyTool(t) {
		for argument, schema := range properties(t, tool) {
			if !slices.Contains(schema.Enum, any(string(costnative.DateRangeLast30Days))) {
				continue
			}
			seen = append(seen, name)
			var offered []string
			for _, value := range schema.Enum {
				offered = append(offered, fmt.Sprint(value))
			}
			slices.Sort(offered)
			if !slices.Equal(offered, every) {
				t.Errorf("%s offers %v in %s, the contract takes %v", name, offered, argument, every)
			}
		}
	}
	slices.Sort(seen)
	if want := slices.Sorted(slices.Values(takes)); !slices.Equal(seen, want) {
		t.Errorf("%v take a window, want %v", seen, want)
	}
}

// contractEnum is the values the contract's schema name takes: its enum and its extensible enum.
func contractEnum(t *testing.T, name string) []string {
	t.Helper()
	schema, ok := contract(t).Components.Schemas[name]
	if !ok {
		t.Fatalf("the contract has no schema %s", name)
	}
	values := append(slices.Clone(schema.Enum), schema.Extensible...)
	if len(values) == 0 {
		t.Fatalf("the contract's %s lists no values", name)
	}
	return values
}

// An example is a call the tool takes: it names every argument the tool requires and none it does not
// have, and a value it reads from a list names a tool that lists.
func TestEveryExampleIsACallItsToolTakes(t *testing.T) {
	served := everyTool(t)
	for _, e := range Catalog() {
		if e.Writes {
			continue // the write smoke makes each call on an object it created
		}
		schema := inputOf(t, served[e.Name])
		filled, ok := e.ExampleArgs(time.Now().UTC(), func(list string) string {
			if served[list] == nil || !strings.HasPrefix(list, "list_") {
				t.Errorf("%s's example reads an id from %s, which is no list tool", e.Name, list)
			}
			return "id"
		})
		if !ok {
			t.Errorf("%s's example is left without its object though every list names one", e.Name)
		}
		for _, name := range schema.Required {
			if _, given := filled[name]; !given {
				t.Errorf("%s's example leaves out %s, which the tool requires", e.Name, name)
			}
		}
		for name, value := range filled {
			if _, takes := schema.Properties[name]; !takes {
				t.Errorf("%s's example names %s, which the tool does not take", e.Name, name)
			}
			if text, isText := value.(string); isText && strings.ContainsAny(text, "{}") {
				t.Errorf("%s's example leaves the placeholder %s", e.Name, text)
			}
		}
	}
}

// An example whose object the workspace does not hold is no call to make.
func TestAnExampleWithoutItsObjectIsNotFilled(t *testing.T) {
	entries := Catalog()
	entry := entries[slices.IndexFunc(entries, func(e CatalogEntry) bool { return e.Name == "get_budget_grid" })]
	if args, ok := entry.ExampleArgs(time.Now().UTC(), func(string) string { return "" }); ok || args != nil {
		t.Errorf("an example without a budget is %v, filled: %t", args, ok)
	}
}

// toolWord is a word that reads as a tool's name: a verb the tools' names start with, then the object.
func toolWord() *regexp.Regexp {
	var verbs []string
	for _, e := range Catalog() {
		verb, _, _ := strings.Cut(e.Name, "_")
		if !slices.Contains(verbs, verb) {
			verbs = append(verbs, verb)
		}
	}
	return regexp.MustCompile(`\b(?:` + strings.Join(verbs, "|") + `)_[a-z_]+\b`)
}

// An assistant calls what a description names, so a description or an argument that names a tool
// names one the server has. An argument of the same tool may start with a tool's verb too.
func TestEveryToolADescriptionNamesExists(t *testing.T) {
	word := toolWord()
	served := everyTool(t)
	for name, tool := range served {
		raw, err := json.Marshal(tool.InputSchema)
		if err != nil {
			t.Fatal(err)
		}
		for _, named := range word.FindAllString(tool.Description+" "+string(raw), -1) {
			if served[named] == nil && !strings.Contains(string(raw), `"`+named+`":`) {
				t.Errorf("%s names %s, which is neither a tool nor an argument of it", name, named)
			}
		}
	}
}

// An assistant that is told of a field reads it out as missing when the answer has none, so every word a
// description or an argument spells as an answer's fields are is one: a field of an answer, a value or a
// capability.
func TestEveryFieldADescriptionNamesIsInAnAnswer(t *testing.T) {
	words := map[string]bool{}
	results, err := os.ReadFile(filepath.Join("testdata", "results.json"))
	if err != nil {
		t.Fatal(err)
	}
	placeholder := regexp.MustCompile(`\{[a-zA-Z]+\}`)
	camel := regexp.MustCompile(`\b[a-z]+(?:[A-Z][a-z0-9]*)+\b`)
	for _, word := range camel.FindAllString(string(results), -1) {
		words[word] = true
	}
	for _, schema := range contract(t).Components.Schemas {
		for _, value := range append(slices.Clone(schema.Enum), schema.Extensible...) {
			words[value] = true
		}
	}
	for name, tool := range everyTool(t) {
		raw, err := json.Marshal(tool.InputSchema)
		if err != nil {
			t.Fatal(err)
		}
		own := map[string]bool{}
		for _, schema := range properties(t, tool) {
			for _, listed := range []*jsonschema.Schema{schema, schema.Items} {
				if listed != nil {
					for _, value := range listed.Enum {
						own[fmt.Sprint(value)] = true
					}
				}
			}
		}
		for _, word := range camel.FindAllString(placeholder.ReplaceAllString(tool.Description+" "+describedBy(t, raw), ""), -1) {
			if !words[word] && !own[word] {
				t.Errorf("%s names %s, which no answer, argument or capability has", name, word)
			}
		}
	}
}

// describedBy are the descriptions a schema holds, at every depth.
func describedBy(t *testing.T, raw []byte) string {
	t.Helper()
	var texts []string
	var read func(value any)
	read = func(value any) {
		switch v := value.(type) {
		case map[string]any:
			for name, inner := range v {
				if text, isText := inner.(string); isText && name == "description" {
					texts = append(texts, text)
				}
				read(inner)
			}
		case []any:
			for _, inner := range v {
				read(inner)
			}
		}
	}
	var schema any
	if err := json.Unmarshal(raw, &schema); err != nil {
		t.Fatal(err)
	}
	read(schema)
	return strings.Join(texts, " ")
}

// A text block sends a placeholder the API does not fill to the channel as it is written, braces included.
func TestAScheduleOffersThePlaceholdersTheAPIFills(t *testing.T) {
	placeholder := regexp.MustCompile(`\{[a-zA-Z]+\}`)
	filled := placeholder.FindAllString(contract(t).Components.Schemas["ReportScheduleBlockRequest"].Properties["text"].Describes, -1)
	slices.Sort(filled)
	if len(filled) == 0 {
		t.Fatal("the contract names no placeholder")
	}
	for _, name := range []string{"create_report_schedule", "update_report_schedule", "preview_report_schedule"} {
		offered := placeholder.FindAllString(properties(t, everyTool(t)[name])["blocks"].Items.Properties["text"].Description, -1)
		if slices.Sort(offered); !slices.Equal(offered, slices.Compact(filled)) {
			t.Errorf("%s offers %v, the API fills %v", name, offered, filled)
		}
	}
}

// What a tool says of a window, a count or a field is what decides the first call and how its answer is
// read, and no rule over the registry sees a plain word that is wrong.
func TestADescriptionSaysWhatDecidesTheCall(t *testing.T) {
	served := everyTool(t)
	for _, c := range []struct{ tool, argument, says, not string }{
		{"list_billed_resources", "", "savingsFindings is null", "savings findings is null"},
		{"get_budget_grid", "", "the variance (actual, else forecast, minus budget)", "delta"},
		{"get_cost_forecast", "", "this month and those after it, as many as month_count says", "the months after it"},
		{"get_cost_forecast", "month_count", "this month first", "after this one"},
		{"query_costs", "", "It needs a window", ""},
		{"query_costs", "date_range", "or give start_date and end_date", ""},
		{"get_cost_summary", "", "It needs a window", ""},
		{"get_cost_summary", "date_range", "or give start_date and end_date", ""},
		{"preview_cost_report", "date_range", "the workspace's default window when omitted", ""},
		{"list_anomalies", "", "Without workspace_id an organization token reads every workspace", ""},
	} {
		text := served[c.tool].Description
		if c.argument != "" {
			text = properties(t, served[c.tool])[c.argument].Description
		}
		if !strings.Contains(text, c.says) || c.not != "" && strings.Contains(text, c.not) {
			t.Errorf("%s %s says %q, want %q and not %q", c.tool, c.argument, text, c.says, c.not)
		}
	}
}

// The API refuses a direct segment without an owner, a product and a cost centre, yet the input
// schema marks none of them required, because a shared segment takes none. The description is all
// that tells an assistant, so it names each by the argument the tool takes.
func TestCreateSegmentDescriptionNamesWhatADirectSegmentNeeds(t *testing.T) {
	tool := everyTool(t)["create_segment"]
	for _, argument := range []string{"team_id", "product", "cost_center"} {
		if _, ok := properties(t, tool)[argument]; !ok {
			t.Errorf("create_segment takes no %s", argument)
		}
		if !regexp.MustCompile(`\b` + argument + `\b`).MatchString(tool.Description) {
			t.Errorf("create_segment's description does not name %s, which a direct segment needs: %q", argument, tool.Description)
		}
	}
}

// An assistant copies the example service, in a filter or as an argument's value, so it is written as
// the AWS import stores it: the FOCUS ServiceName, never the service code or a short form, which match
// no row.
func TestExampleFiltersNameTheServiceAsTheImportStoresIt(t *testing.T) {
	forms := map[string]*regexp.Regexp{
		"filter":   regexp.MustCompile(`costs\.service = '([^']*)'`),
		"argument": regexp.MustCompile(`\bservice, such as ([^",;.()]+)`),
	}
	examples := map[string]int{}
	for name, tool := range everyTool(t) {
		raw, err := json.Marshal(tool.InputSchema)
		if err != nil {
			t.Fatal(err)
		}
		text := strings.ReplaceAll(tool.Description+" "+string(raw), `\u0027`, "'")
		for form, example := range forms {
			for _, match := range example.FindAllStringSubmatch(text, -1) {
				examples[form]++
				if match[1] != "Amazon Elastic Compute Cloud" {
					t.Errorf("%s shows the service %q as an example %s, which matches no AWS cost", name, match[1], form)
				}
			}
		}
	}
	for form := range forms {
		if examples[form] == 0 {
			t.Errorf("no tool shows an example %s on a service", form)
		}
	}
}

// inputSchema is shared by every server of the process, so a call must not change it.
func TestInputSchemasAreBuiltOnce(t *testing.T) {
	in := reflect.TypeFor[BudgetGridInput]()
	first, again := inputSchema(in), inputSchema(in)
	if first != again {
		t.Error("the input schema is built again for each server")
	}
}

// A bound whose name no tool's argument has reaches no schema, so an assistant is never told it.
func TestEveryBoundNamesAnArgument(t *testing.T) {
	arguments := map[string]bool{}
	for _, tool := range everyTool(t) {
		for name := range properties(t, tool) {
			arguments[name] = true
		}
	}
	for name := range bounds {
		if !arguments[name] {
			t.Errorf("bounds holds %q, which is no tool's argument", name)
		}
	}
}
