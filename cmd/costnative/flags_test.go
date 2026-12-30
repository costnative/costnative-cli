package main

import (
	"encoding/json"
	"errors"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// testSchema has a property of every type a tool's input can take, as jsonschema-go infers them.
var testSchema = map[string]any{
	"type":     "object",
	"required": []any{"start_date"},
	"properties": map[string]any{
		"start_date":       map[string]any{"type": "string", "description": "the first day"},
		"page":             map[string]any{"type": "integer"},
		"minimum":          map[string]any{"type": "number"},
		"include_resolved": map[string]any{"type": "boolean"},
		"amortize":         map[string]any{"type": []any{"null", "boolean"}},
		"group_by":         map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
		"rules":            map[string]any{"type": "array", "items": map[string]any{"type": "object"}},
	},
}

func testParams(t *testing.T) []param {
	t.Helper()
	params, err := paramsOf(testSchema)
	if err != nil {
		t.Fatal(err)
	}
	return params
}

func TestParamsOfEachSchemaType(t *testing.T) {
	params := testParams(t)
	var got []string
	kinds := map[string]kind{}
	for _, p := range params {
		got = append(got, p.flag)
		kinds[p.name] = p.kind
	}
	want := []string{"start-date", "amortize", "group-by", "include-resolved", "minimum", "page", "rules"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("flags %v, want required first, then by name: %v", got, want)
	}
	wantKinds := map[string]kind{"start_date": kindString, "page": kindInteger, "minimum": kindNumber,
		"include_resolved": kindBool, "amortize": kindBool, "group_by": kindStrings, "rules": kindJSON}
	if !reflect.DeepEqual(kinds, wantKinds) {
		t.Errorf("kinds %v, want %v", kinds, wantKinds)
	}
	if !params[0].required || params[0].description != "the first day" {
		t.Errorf("start_date %+v", params[0])
	}
}

func TestParamsOfRefusesWhatHasNoFlagForm(t *testing.T) {
	for name, prop := range map[string]any{
		"object":           map[string]any{"type": "object"},
		"array of numbers": map[string]any{"type": "array", "items": map[string]any{"type": "integer"}},
		"two types":        map[string]any{"type": []any{"string", "integer"}},
		"no type":          map[string]any{},
	} {
		schema := map[string]any{"type": "object", "properties": map[string]any{"x": prop}}
		if _, err := paramsOf(schema); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	reserved := map[string]any{"type": "object", "properties": map[string]any{"output": map[string]any{"type": "string"}}}
	if _, err := paramsOf(reserved); err == nil || !strings.Contains(err.Error(), "reserved") {
		t.Errorf("a property named output: %v", err)
	}
}

func TestParseArgsSetsOnlyWhatIsGiven(t *testing.T) {
	args, output, err := parseArgs("test", testParams(t), []string{
		"--start-date", "2026-10-01", "--page=2", "--minimum", "12.50", "--include-resolved",
		"--amortize=false", "--group-by", "ServiceName", "--group-by=Tag:team", "--rules", `[{"value":"platform","filter":"costs.service = 'AmazonEKS'"}]`,
	}, outputJSON)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]any{"start_date": "2026-10-01", "page": int64(2), "minimum": json.Number("12.50"),
		"include_resolved": true, "amortize": false, "group_by": []string{"ServiceName", "Tag:team"},
		"rules": []any{map[string]any{"value": "platform", "filter": "costs.service = 'AmazonEKS'"}}}
	if !reflect.DeepEqual(args, want) {
		t.Errorf("args %#v, want %#v", args, want)
	}
	if output != outputJSON {
		t.Errorf("output %s", output)
	}

	args, output, err = parseArgs("test", testParams(t), []string{"--start-date", "2026-10-01", "--output", "table"}, outputJSON)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(args, map[string]any{"start_date": "2026-10-01"}) || output != outputTable {
		t.Errorf("args %v, output %s: an omitted flag must stay out of the arguments", args, output)
	}
}

// A list whose values hold no comma takes them in one flag as well, as other command lines do. The key of
// a tag may hold one, so a grouping by a key takes the rest of its text.
func TestAListFlagTakesValuesBetweenCommas(t *testing.T) {
	list := func(item map[string]any) map[string]any { return map[string]any{"type": "array", "items": item} }
	text := map[string]any{"type": "string"}
	params, err := paramsOf(map[string]any{"properties": map[string]any{
		"group_by": list(text), "changes_group_by": list(text), "channel_ids": list(text), "tags": list(text),
		"severities": list(map[string]any{"type": "string", "enum": []any{"low", "high"}}),
	}})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		argv []string
		name string
		want []string
	}{
		{[]string{"--group-by", "serviceName,region"}, "group_by", []string{"serviceName", "region"}},
		{[]string{"--group-by", "serviceName, region", "--group-by=provider"}, "group_by", []string{"serviceName", "region", "provider"}},
		{[]string{"--group-by", "serviceName,tag:cost,center"}, "group_by", []string{"serviceName", "tag:cost,center"}},
		{[]string{"--changes-group-by", "tag:a,b"}, "changes_group_by", []string{"tag:a,b"}},
		{[]string{"--channel-ids", "app_1,app_2"}, "channel_ids", []string{"app_1", "app_2"}},
		{[]string{"--severities", "low,high"}, "severities", []string{"low", "high"}},
		{[]string{"--severities", "low,"}, "severities", []string{"low", ""}},
		{[]string{"--tags", "a,b"}, "tags", []string{"a,b"}},
	} {
		args, _, err := parseArgs("test", params, c.argv, outputJSON)
		if err != nil || !reflect.DeepEqual(args[c.name], c.want) {
			t.Errorf("%q reads as %q (%v), want %q", c.argv, args[c.name], err, c.want)
		}
	}
}

// A boolean flag takes its value after a space too, as every other flag does: alert pauses are written so.
func TestABooleanTakesItsValueInEitherSpelling(t *testing.T) {
	for _, tc := range []struct {
		argv []string
		want map[string]any
	}{
		{[]string{"--amortize", "false"}, map[string]any{"amortize": false}},
		{[]string{"--amortize=false"}, map[string]any{"amortize": false}},
		{[]string{"-amortize", "false"}, map[string]any{"amortize": false}},
		{[]string{"--amortize", "true", "--page", "2"}, map[string]any{"amortize": true, "page": int64(2)}},
		{[]string{"--amortize", "--page", "2"}, map[string]any{"amortize": true, "page": int64(2)}},
		{[]string{"--amortize=true", "--include-resolved", "false"}, map[string]any{"amortize": true, "include_resolved": false}},
		// The value of another flag stays its own, though it reads as a boolean or as a flag.
		{[]string{"--group-by", "false", "--group-by", "--amortize"}, map[string]any{"group_by": []string{"false", "--amortize"}}},
	} {
		args, _, err := parseArgs("test", testParams(t), append([]string{"--start-date", "x"}, tc.argv...), outputJSON)
		if err != nil {
			t.Errorf("%v: %v", tc.argv, err)
			continue
		}
		tc.want["start_date"] = "x"
		if !reflect.DeepEqual(args, tc.want) {
			t.Errorf("%v gives %v, want %v", tc.argv, args, tc.want)
		}
	}
	for _, argv := range [][]string{{"--amortize", "maybe"}, {"--amortize=true", "false"}, {"--amortize", "--", "false"}} {
		var usage *usageError
		if _, _, err := parseArgs("test", testParams(t), append([]string{"--start-date", "x"}, argv...), outputJSON); !errors.As(err, &usage) {
			t.Errorf("%v: %v, want a usage error", argv, err)
		}
	}
}

func TestTheHelpShowsTheValuesOfEachBooleanFlag(t *testing.T) {
	commands := everyCommand(t)
	shown := 0
	for _, cmd := range commands {
		help := commandHelp(cmd, commands)
		for _, p := range cmd.params {
			if p.kind != kindBool {
				continue
			}
			shown++
			if !strings.Contains(help, "  --"+p.flag+"=true|false ") {
				t.Errorf("costnative %s --help shows --%s without its values", cmd.name, p.flag)
			}
		}
	}
	if shown == 0 {
		t.Error("no command has a boolean flag")
	}
}

func TestParseArgsRefusesAWrongCommandLine(t *testing.T) {
	for name, tc := range map[string]struct {
		argv []string
		want string
	}{
		"unknown flag":     {[]string{"--start-date", "x", "--colour"}, "unknown flag --colour"},
		"bad integer":      {[]string{"--start-date", "x", "--page", "two"}, `--page takes a whole number, not "two"`},
		"bad number":       {[]string{"--start-date", "x", "--minimum", "lots"}, `--minimum takes a number, not "lots"`},
		"leading point":    {[]string{"--start-date", "x", "--minimum", ".5"}, `--minimum takes a number, not ".5"`},
		"trailing point":   {[]string{"--start-date", "x", "--minimum", "5."}, `--minimum takes a number, not "5."`},
		"plus sign":        {[]string{"--start-date", "x", "--minimum", "+5"}, `--minimum takes a number, not "+5"`},
		"leading zero":     {[]string{"--start-date", "x", "--minimum", "010"}, `--minimum takes a number, not "010"`},
		"digit separator":  {[]string{"--start-date", "x", "--minimum", "1_0"}, `--minimum takes a number, not "1_0"`},
		"not a number":     {[]string{"--start-date", "x", "--minimum", "NaN"}, `--minimum takes a number, not "NaN"`},
		"infinity":         {[]string{"--start-date", "x", "--minimum", "Inf"}, `--minimum takes a number, not "Inf"`},
		"JSON no number":   {[]string{"--start-date", "x", "--minimum", "true"}, `--minimum takes a number, not "true"`},
		"bad boolean":      {[]string{"--start-date", "x", "--amortize=perhaps"}, `--amortize takes true or false, not "perhaps"`},
		"bad JSON":         {[]string{"--start-date", "x", "--rules", "[{"}, `--rules takes a JSON array, not "[{"`},
		"JSON not a list":  {[]string{"--start-date", "x", "--rules", `{"value":"a"}`}, `--rules takes a JSON array`},
		"missing value":    {[]string{"--start-date"}, "flag needs an argument: --start-date"},
		"missing required": {[]string{"--page", "1"}, "missing --start-date"},
		"positional":       {[]string{"--start-date", "x", "extra"}, `unexpected argument "extra"`},
		"bad output":       {[]string{"--start-date", "x", "--output", "csv"}, `--output takes json or table, not "csv"`},
	} {
		t.Run(name, func(t *testing.T) {
			_, _, err := parseArgs("test", testParams(t), tc.argv, outputJSON)
			var usage *usageError
			if !errors.As(err, &usage) {
				t.Fatalf("err %v, want a usage error", err)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("err %q, want %q", err, tc.want)
			}
		})
	}
	if _, _, err := parseArgs("test", testParams(t), []string{"--help"}, outputJSON); !errors.Is(err, errHelp) {
		t.Errorf("--help: %v", err)
	}
}

func TestParseArgsKeepsEveryNumberJSONHas(t *testing.T) {
	for _, text := range []string{"0", "-5", "0.5", "1e1", "12.50"} {
		args, _, err := parseArgs("test", testParams(t), []string{"--start-date", "x", "--minimum", text}, outputJSON)
		if err != nil {
			t.Errorf("--minimum %s: %v", text, err)
			continue
		}
		if args["minimum"] != json.Number(text) {
			t.Errorf("--minimum %s: %#v, want the same text", text, args["minimum"])
		}
	}
}

func TestARequiredBooleanIsShownAsAFlagAlone(t *testing.T) {
	cmd := &command{name: "test", tool: &mcp.Tool{Description: "Test."}, params: []param{
		{name: "confirm", flag: "confirm", kind: kindBool, required: true, description: "confirm it"},
	}}
	help := commandHelp(cmd, []*command{cmd})
	if !strings.Contains(help, "Usage: costnative test --confirm [flags]") || strings.Contains(help, "--confirm <") {
		t.Errorf("help:\n%s", help)
	}
	// The form the synopsis shows parses.
	if _, _, err := parseArgs("test", cmd.params, []string{"--confirm"}, outputJSON); err != nil {
		t.Error(err)
	}
}

// A command's flags and what they do are two columns, so one description out of line hides its flag.
func TestEachHelpLinesUpItsFlagDescriptions(t *testing.T) {
	flagLine := regexp.MustCompile(`(?m)^(  -\S.*?\S {2,})\S`)
	lined := 0
	for _, c := range ownCommands {
		column := 0
		for _, m := range flagLine.FindAllStringSubmatch(c.help, -1) {
			lined++
			if column == 0 {
				column = len(m[1])
			}
			if len(m[1]) != column {
				t.Errorf("%s: %q starts its description at column %d, want %d", c.name, strings.TrimSpace(m[1]), len(m[1]), column)
			}
		}
	}
	if lined == 0 {
		t.Error("found no flag in any command's help")
	}
}
