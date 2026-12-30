package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/jsonschema-go/jsonschema"
)

const (
	// maxRefusedArguments bounds an error: a call can name as many wrong entries as its body holds.
	maxRefusedArguments = 10
	maxQuotedRunes      = 80
)

// plainDecimal is a number whose digits are the decimal it stands for: an exponent is not.
var plainDecimal = regexp.MustCompile(`^-?[0-9]+(\.[0-9]+)?$`)

// fitting is one call's arguments held to their tool's input schema.
type fitting struct {
	tool    string
	refused []RefusedArgument
}

// fitted holds a call's arguments to schema. It returns them as the SDK is to read them, with what
// cannot be misread written as the tool takes it: one text for a list of texts, and a number for a text.
// Everything else that does not fit is refused, all of it at once, so one more call can repair it.
func fitted(tool string, schema *jsonschema.Schema, raw json.RawMessage) (json.RawMessage, []RefusedArgument) {
	f := &fitting{tool: tool}
	if kind := kindOf(raw); kind == "" || kind == "null" {
		raw = json.RawMessage("{}")
	}
	raw = f.value("", schema, raw)
	return raw, f.refused
}

func (f *fitting) refuse(name, format string, args ...any) {
	if len(f.refused) < maxRefusedArguments {
		f.refused = append(f.refused, RefusedArgument{Name: name, Problem: fmt.Sprintf(format, args...)})
	}
}

// value is raw, found at name, as schema takes it.
func (f *fitting) value(name string, schema *jsonschema.Schema, raw json.RawMessage) json.RawMessage {
	types := schema.Types
	if schema.Type != "" {
		types = []string{schema.Type}
	}
	kind := kindOf(raw)
	if len(types) == 0 || kind == "null" && slices.Contains(types, "null") {
		return raw
	}
	wanted := types[slices.IndexFunc(types, func(t string) bool { return t != "null" })]
	switch {
	case wanted == "string" && kind == "number" && isPlainText(schema) && plainDecimal.Match(raw):
		return json.RawMessage(`"` + string(raw) + `"`)
	case wanted == "array" && kind == "string" && schema.Items != nil && schema.Items.Type == "string" && !strings.HasPrefix(textIn(raw), "["):
		raw, kind = slices.Concat(json.RawMessage("["), raw, json.RawMessage("]")), "array"
	case wanted == "integer" && kind == "number" && !bytes.ContainsAny(raw, ".eE"):
		kind = "integer"
	}
	if kind != wanted {
		f.refuse(orArguments(name), "takes %s%s, not %s", formOf(schema), quotes(wanted, kind), quoted(raw))
		return raw
	}
	switch wanted {
	case "object":
		return f.object(name, schema, raw)
	case "array":
		return f.list(name, schema, raw)
	case "string":
		f.text(name, schema, raw)
	case "integer", "number":
		f.number(name, schema, raw)
	}
	return raw
}

// orArguments is name, or what the arguments as a whole are called.
func orArguments(name string) string {
	if name == "" {
		return "arguments"
	}
	return name
}

func (f *fitting) object(name string, schema *jsonschema.Schema, raw json.RawMessage) json.RawMessage {
	var members map[string]json.RawMessage
	if err := json.Unmarshal(raw, &members); err != nil {
		return raw // the SDK reads it too, and words its own error
	}
	at := func(member string) string {
		if name == "" {
			return member
		}
		return name + "." + member
	}
	for _, required := range schema.Required {
		if _, given := members[required]; !given {
			f.refuse(at(required), "is missing: give %s", describedForm(schema.Properties[required]))
		}
	}
	changed := false
	for _, member := range slices.Sorted(maps.Keys(members)) {
		property, known := schema.Properties[member]
		if !known {
			if property = schema.AdditionalProperties; property == nil || property.Not != nil {
				f.unknown(name, at(clipped(member)), schema)
				continue
			}
		}
		if fits := f.value(at(clipped(member)), property, members[member]); !bytes.Equal(fits, members[member]) {
			members[member], changed = fits, true
		}
	}
	if !changed {
		return raw
	}
	written, err := json.Marshal(members)
	if err != nil {
		return raw
	}
	return written
}

func (f *fitting) unknown(parent, name string, schema *jsonschema.Schema) {
	takes := "none"
	if len(schema.Properties) > 0 {
		takes = inWords(slices.Sorted(maps.Keys(schema.Properties)), "and")
	}
	if parent == "" {
		f.refuse(name, "is no argument of %s, which takes %s", f.tool, takes)
		return
	}
	f.refuse(name, "is no part of %s, which takes %s", parent, takes)
}

func (f *fitting) list(name string, schema *jsonschema.Schema, raw json.RawMessage) json.RawMessage {
	var items []json.RawMessage
	if err := json.Unmarshal(raw, &items); err != nil {
		return raw
	}
	if schema.Items == nil {
		return raw
	}
	for i, item := range items {
		items[i] = f.value(fmt.Sprintf("%s[%d]", name, i), schema.Items, item)
	}
	written, err := json.Marshal(items)
	if err != nil {
		return raw
	}
	return written
}

func (f *fitting) text(name string, schema *jsonschema.Schema, raw json.RawMessage) {
	text := textIn(raw)
	var err error
	fits := true
	switch {
	case len(schema.Enum) > 0:
		fits = slices.Contains(schema.Enum, any(text))
	case schema.Pattern != "":
		fits, err = regexp.MatchString(schema.Pattern, text)
	case text == "": // left out, as far as the tool is concerned
	case schema.Format == "date":
		_, err = time.Parse(time.DateOnly, text)
	case schema.Format == "date-time":
		_, err = time.Parse(time.RFC3339, text)
	}
	if !fits || err != nil {
		f.refuse(name, "takes %s, not %s", formOf(schema), quoted(raw))
	}
}

func (f *fitting) number(name string, schema *jsonschema.Schema, raw json.RawMessage) {
	n, err := strconv.ParseFloat(string(raw), 64)
	if err == nil && schema.Type == "integer" {
		_, err = strconv.Atoi(string(raw))
	}
	outside := err != nil || schema.Minimum != nil && n < *schema.Minimum || schema.Maximum != nil && n > *schema.Maximum ||
		len(schema.Enum) > 0 && !slices.ContainsFunc(schema.Enum, func(v any) bool { return fmt.Sprint(v) == string(raw) })
	if outside {
		f.refuse(name, "takes %s, not %s", formOf(schema), quoted(raw))
	}
}

// kindOf is the JSON type raw is written as, empty for nothing.
func kindOf(raw json.RawMessage) string {
	raw = bytes.TrimLeft(raw, " \t\r\n")
	if len(raw) == 0 {
		return ""
	}
	switch raw[0] {
	case '{':
		return "object"
	case '[':
		return "array"
	case '"':
		return "string"
	case 't', 'f':
		return "boolean"
	case 'n':
		return "null"
	}
	return "number"
}

// isPlainText reports whether schema takes any text, so that a number's digits are one it takes.
func isPlainText(schema *jsonschema.Schema) bool {
	return len(schema.Enum) == 0 && schema.Format == "" && schema.Pattern == ""
}

// quotes says what the kinds of a value differ in when that is only its quotes.
func quotes(wanted, kind string) string {
	switch {
	case wanted == "string" && kind == "number":
		return " in quotes"
	case kind == "string" && wanted != "array" && wanted != "object":
		return " without quotes"
	}
	return ""
}

// formOf is what schema takes, in words.
func formOf(schema *jsonschema.Schema) string {
	kind := schema.Type
	if kind == "" {
		kind = schema.Types[slices.IndexFunc(schema.Types, func(t string) bool { return t != "null" })]
	}
	switch {
	case len(schema.Enum) > 0:
		values := make([]string, len(schema.Enum))
		for i, v := range schema.Enum {
			values[i] = fmt.Sprint(v)
		}
		return inWords(values, "or")
	case schema.Format == "date":
		return "a day as YYYY-MM-DD"
	case schema.Format == "date-time":
		return "an RFC 3339 instant such as 2026-11-20T14:30:00Z"
	case schema.Pattern == monthPattern:
		return "a month as YYYY-MM"
	case schema.Pattern != "":
		return "text that matches " + schema.Pattern
	}
	switch kind {
	case "string":
		return "text"
	case "boolean":
		return "true or false"
	case "integer":
		return "a whole number" + rangeOf(schema)
	case "number":
		return "a number" + rangeOf(schema)
	case "array":
		if schema.Items != nil && schema.Items.Type == "string" {
			example := "..."
			if len(schema.Items.Enum) > 0 {
				example = fmt.Sprint(schema.Items.Enum[0])
			}
			return `a list of texts such as ["` + example + `"]`
		}
		return "a list"
	}
	if len(schema.Properties) > 0 {
		return "an object with " + inWords(slices.Sorted(maps.Keys(schema.Properties)), "and")
	}
	return "an object"
}

// describedForm is formOf with what the argument is for.
func describedForm(schema *jsonschema.Schema) string {
	if schema.Description == "" {
		return formOf(schema)
	}
	return formOf(schema) + ", " + schema.Description
}

func rangeOf(schema *jsonschema.Schema) string {
	switch least, most := schema.Minimum, schema.Maximum; {
	case least != nil && most != nil:
		return fmt.Sprintf(" from %v to %v", *least, *most)
	case least != nil:
		return fmt.Sprintf(" of at least %v", *least)
	case most != nil:
		return fmt.Sprintf(" of at most %v", *most)
	}
	return ""
}

// inWords is words as a sentence lists them, the last after conjunction.
func inWords(words []string, conjunction string) string {
	if len(words) < 2 {
		return strings.Join(words, "")
	}
	last := len(words) - 1
	return strings.Join(words[:last], ", ") + " " + conjunction + " " + words[last]
}

func textIn(raw json.RawMessage) string {
	var text string
	_ = json.Unmarshal(raw, &text) // raw is a JSON string
	return text
}

// quoted is raw as an error repeats it: short, and with nothing in it a reader cannot see.
func quoted(raw json.RawMessage) string {
	var compact bytes.Buffer
	if err := json.Compact(&compact, raw); err != nil {
		return "what the call gave"
	}
	return clipped(compact.String())
}

func clipped(text string) string {
	if runes := []rune(text); len(runes) > maxQuotedRunes {
		text = string(runes[:maxQuotedRunes]) + "…"
	}
	return Visible(text, "")
}
