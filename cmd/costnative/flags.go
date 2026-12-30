package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/costnative/costnative-cli/internal/server"
)

// kind is how a tool argument is written on the command line.
type kind int

const (
	kindString kind = iota
	kindInteger
	kindNumber
	kindBool
	kindStrings // an array of strings, one flag per element
	kindJSON    // an array of objects, written as one JSON array
)

// param is one property of a tool's input schema as a flag.
type param struct {
	name        string // the property, as the tool takes it
	flag        string // the property with hyphens
	kind        kind
	required    bool
	description string
	values      []string // the values it takes, when the schema names them
	commas      bool     // a list whose flag also takes several values between commas
}

// groupBy ends the names of the lists of groupings, each a dimension or a dimension with a key of its own,
// such as tag:team.
const groupBy = "group_by"

// clearArgument names other arguments of its tool, so its values are spelled as their flags are.
const clearArgument = "clear"

// hyphened is an argument's name as its flag spells it.
func hyphened(name string) string { return strings.ReplaceAll(name, "_", "-") }

// jsonSchema is the part of an input schema the flags read.
type jsonSchema struct {
	Type        json.RawMessage       `json:"type"`
	Description string                `json:"description"`
	Properties  map[string]jsonSchema `json:"properties"`
	Required    []string              `json:"required"`
	Items       *jsonSchema           `json:"items"`
	Enum        []any                 `json:"enum"`
}

// types is the schema's type, a string or a list, without "null": a nullable boolean is a boolean
// sent only when its flag is given.
func (s jsonSchema) types() ([]string, error) {
	var one string
	if err := json.Unmarshal(s.Type, &one); err == nil {
		return []string{one}, nil
	}
	var many []string
	if err := json.Unmarshal(s.Type, &many); err != nil {
		return nil, fmt.Errorf("type %s is neither a string nor a list", s.Type)
	}
	return slices.DeleteFunc(many, func(t string) bool { return t == "null" }), nil
}

// values are the strings the schema, or its list's elements, takes, when it names them.
func (s jsonSchema) values() []string {
	enum := s.Enum
	if s.Items != nil {
		enum = s.Items.Enum
	}
	var values []string
	for _, v := range enum {
		if text, ok := v.(string); ok && text != "" {
			values = append(values, text)
		}
	}
	return values
}

// reservedFlags are the flags every command takes besides its tool's.
var reservedFlags = []string{"output", "help", "h"}

// paramsOf turns a tool's input schema into its flags, required ones first, each group by name: the
// schema an MCP client receives is a map, which keeps no order of its own.
func paramsOf(inputSchema any) ([]param, error) {
	raw, err := json.Marshal(inputSchema)
	if err != nil {
		return nil, err
	}
	var s jsonSchema
	if err := json.Unmarshal(raw, &s); err != nil {
		return nil, err
	}
	params := make([]param, 0, len(s.Properties))
	for name, prop := range s.Properties {
		k, err := kindOf(prop)
		if err != nil {
			return nil, fmt.Errorf("property %s: %w", name, err)
		}
		p := param{
			name: name, flag: hyphened(name), kind: k,
			required: slices.Contains(s.Required, name), description: prop.Description, values: prop.values(),
		}
		if name == clearArgument {
			for i, value := range p.values {
				p.values[i] = hyphened(value)
			}
		}
		p.commas = k == kindStrings && (len(p.values) > 0 || strings.HasSuffix(name, "_ids") || strings.HasSuffix(name, groupBy))
		if slices.Contains(reservedFlags, p.flag) {
			return nil, fmt.Errorf("property %s would be the reserved flag --%s", name, p.flag)
		}
		params = append(params, p)
	}
	slices.SortFunc(params, func(a, b param) int {
		if a.required != b.required {
			if a.required {
				return -1
			}
			return 1
		}
		return strings.Compare(a.name, b.name)
	})
	return params, nil
}

func kindOf(s jsonSchema) (kind, error) {
	types, err := s.types()
	if err != nil {
		return 0, err
	}
	if len(types) != 1 {
		return 0, fmt.Errorf("type %v is not one type", types)
	}
	switch types[0] {
	case "string":
		return kindString, nil
	case "integer":
		return kindInteger, nil
	case "number":
		return kindNumber, nil
	case "boolean":
		return kindBool, nil
	case "array":
		if s.Items != nil {
			items, err := s.Items.types()
			switch {
			case err == nil && slices.Equal(items, []string{"string"}):
				return kindStrings, nil
			case err == nil && slices.Equal(items, []string{"object"}):
				return kindJSON, nil
			}
		}
		return 0, errors.New("an array of anything but strings or objects has no flag form")
	}
	return 0, fmt.Errorf("type %s has no flag form", types[0])
}

// usageError is a command line the command cannot run: exit status 2.
type usageError struct{ msg string }

func (e *usageError) Error() string { return e.msg }

func usagef(format string, args ...any) error {
	return &usageError{msg: fmt.Sprintf(format, args...)}
}

// outputFormat is how a result is printed.
type outputFormat string

const (
	outputJSON  outputFormat = "json"
	outputTable outputFormat = "table"
)

func (o *outputFormat) String() string { return string(*o) }

func (o *outputFormat) Set(s string) error {
	switch outputFormat(s) {
	case outputJSON, outputTable:
		*o = outputFormat(s)
		return nil
	}
	return fmt.Errorf("--output takes json or table, not %q", s)
}

// argValue sets one tool argument from its flag; only a flag given sets one, so an argument the
// user left out stays out and the tool applies its own default.
type argValue struct {
	p    param
	args map[string]any
}

func (v *argValue) String() string { return "" }

func (v *argValue) IsBoolFlag() bool { return v.p.kind == kindBool }

func (v *argValue) Set(s string) error {
	switch v.p.kind {
	case kindString:
		v.args[v.p.name] = s
	case kindInteger:
		n, err := strconv.ParseInt(s, 10, 64)
		if err != nil {
			return fmt.Errorf("--%s takes a whole number, not %q", v.p.flag, s)
		}
		v.args[v.p.name] = n
	case kindNumber:
		// ParseFloat also takes .5, +5, 010 and NaN, which the call cannot carry: JSON has no such number.
		if _, err := strconv.ParseFloat(s, 64); err != nil || !json.Valid([]byte(s)) {
			return fmt.Errorf("--%s takes a number, not %q", v.p.flag, s)
		}
		v.args[v.p.name] = json.Number(s)
	case kindBool:
		b, err := strconv.ParseBool(s)
		if err != nil {
			return fmt.Errorf("--%s takes true or false, not %q", v.p.flag, s)
		}
		v.args[v.p.name] = b
	case kindStrings:
		if v.p.name == clearArgument {
			s = strings.ReplaceAll(s, "-", "_")
		}
		list, _ := v.args[v.p.name].([]string)
		v.args[v.p.name] = append(list, v.p.listed(s)...)
	case kindJSON:
		if path, isFile := strings.CutPrefix(s, "@"); isFile {
			v.args[v.p.name] = jsonFile(path)
			return nil
		}
		var list []any
		if err := json.Unmarshal([]byte(s), &list); err != nil {
			return fmt.Errorf("--%s takes a JSON array, not %q", v.p.flag, s)
		}
		v.args[v.p.name] = list
	}
	return nil
}

// listed are the values one use of a list's flag gives. The key of a grouping may hold a comma, so it takes
// the rest of the text.
func (p param) listed(s string) []string {
	if !p.commas {
		return []string{s}
	}
	var values []string
	for {
		value, rest, more := strings.Cut(s, ",")
		if !more || strings.HasSuffix(p.name, groupBy) && strings.Contains(value, ":") {
			return append(values, strings.TrimSpace(s))
		}
		values, s = append(values, strings.TrimSpace(value)), rest
	}
}

// jsonFile is the file a JSON flag names as @<file>, or stdinFile, until readJSONFiles reads it.
type jsonFile string

const stdinFile jsonFile = "-"

// readJSONFiles puts the content of each file args names in its place.
func (c *cli) readJSONFiles(params []param, args map[string]any) error {
	for _, p := range params {
		file, named := args[p.name].(jsonFile)
		if !named {
			continue
		}
		var data []byte
		var err error
		from := string(file)
		switch {
		case file != stdinFile:
			data, err = os.ReadFile(from) //nolint:gosec // reading the file the user named is the flag's job
		case c.stdin != nil:
			from = "stdin"
			data, err = io.ReadAll(c.stdin)
		}
		if err != nil {
			return usagef("--%s: %v", p.flag, err)
		}
		var list []any
		if err := json.Unmarshal(data, &list); err != nil {
			return usagef("--%s takes a JSON array, and %s holds none: %v", p.flag, from, err)
		}
		args[p.name] = list
	}
	return nil
}

// exampleFlags are the flags of e's example, as a shell takes them, or empty when it has none.
func exampleFlags(e server.CatalogEntry, params []param, today time.Time) string {
	args, _ := e.ExampleArgs(today, func(string) string { return "<id>" })
	flags := ""
	for _, p := range params {
		var values []string
		switch value := args[p.name].(type) {
		case nil:
			continue
		case []string:
			values = value
		default:
			values = []string{fmt.Sprint(value)}
		}
		for _, value := range values {
			if strings.ContainsAny(value, " '") {
				value = `"` + value + `"` // no example holds a character double quotes leave to the shell
			}
			flags += " --" + p.flag + " " + value
		}
	}
	return flags
}

// errHelp asks for the command's help.
var errHelp = flag.ErrHelp

// parseArgs reads a command's flags into the tool's arguments and the output format, refusing an
// unknown flag, a malformed value, a positional argument and a missing required flag.
func parseArgs(name string, params []param, argv []string, output outputFormat) (map[string]any, outputFormat, error) {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	args := map[string]any{}
	for _, p := range params {
		fs.Var(&argValue{p: p, args: args}, p.flag, p.description)
	}
	fs.Var(&output, "output", "json or table")
	if err := fs.Parse(joinedBooleans(params, argv)); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil, "", errHelp
		}
		return nil, "", &usageError{msg: unprefixed(err)}
	}
	if fs.NArg() > 0 {
		return nil, "", usagef("unexpected argument %q: every argument is a --flag", fs.Arg(0))
	}
	var missing []string
	for _, p := range params {
		if _, ok := args[p.name]; p.required && !ok {
			missing = append(missing, "--"+p.flag)
		}
	}
	if len(missing) > 0 {
		return nil, "", usagef("missing %s", strings.Join(missing, ", "))
	}
	return args, output, nil
}

// joinedBooleans is argv with --flag true and --flag false of a boolean flag as --flag=true and
// --flag=false, the one form the flag package reads. No command takes an argument that is no flag, so a
// true or false after one can only be its value.
func joinedBooleans(params []param, argv []string) []string {
	joined := make([]string, 0, len(argv))
	for i := 0; i < len(argv); i++ {
		arg := argv[i]
		name, dashed := strings.CutPrefix(arg, "-")
		if arg == "--" || !dashed {
			return append(joined, argv[i:]...) // where the flag package stops reading flags
		}
		joined = append(joined, arg)
		name = strings.TrimPrefix(name, "-")
		if i+1 == len(argv) || strings.Contains(name, "=") {
			continue
		}
		boolean := slices.ContainsFunc(params, func(p param) bool { return p.kind == kindBool && p.flag == name })
		switch next := argv[i+1]; {
		case !boolean && !slices.Contains([]string{"help", "h"}, name):
			joined = append(joined, next)
			i++
		case boolean && (next == "true" || next == "false"):
			joined[len(joined)-1] = arg + "=" + next
			i++
		}
	}
	return joined
}

// unprefixed rewrites the flag package's errors, which name a flag with one dash and wrap the
// value's own message, into the two-dash form the help shows.
func unprefixed(err error) string {
	msg := err.Error()
	if rest, ok := strings.CutPrefix(msg, "flag provided but not defined: -"); ok {
		return "unknown flag --" + strings.TrimPrefix(rest, "-")
	}
	if _, after, ok := strings.Cut(msg, ": "); ok && strings.HasPrefix(msg, "invalid ") {
		return after
	}
	return strings.ReplaceAll(msg, " -", " --")
}
