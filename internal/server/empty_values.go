package server

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/google/jsonschema-go/jsonschema"
)

// An assistant asked to remove a report's filter sends an empty filter. Reading that as an argument left
// out would answer the object as stored, and the assistant would tell the user the filter is gone. So a
// text without a character is refused wherever it stands, and so is an empty list an update would drop.

// emptiedLists are the lists of an update an empty one replaces, which is the only way to empty them.
var emptiedLists = []string{"provider_tag_keys", "split_targets"}

// emptyTagValue is the one text that may be empty: a bill can hold a tag that has a key and no value.
const emptyTagValue = "tags[].value"

// zeroTakesAway are the amounts an update takes away with 0.
var zeroTakesAway = []string{"min_amount", "min_spend"}

// emptyValues says of each empty value in arguments what to send instead.
func emptyValues(schema *jsonschema.Schema, update bool, arguments map[string]any) []RefusedArgument {
	var refused []RefusedArgument
	for _, name := range slices.Sorted(maps.Keys(arguments)) {
		argument := schema.Properties[name]
		if argument == nil {
			continue
		}
		required := slices.Contains(schema.Required, name)
		if emptyList(argument, arguments[name]) {
			if update && !slices.Contains(emptiedLists, name) {
				refused = append(refused, RefusedArgument{Name: name, Problem: isEmpty + instead(schema, name, required, update)})
			}
			continue
		}
		for _, path := range blankTexts(name, name, arguments[name]) {
			if path == name {
				refused = append(refused, RefusedArgument{Name: name, Problem: isEmpty + instead(schema, name, required, update)})
			} else {
				refused = append(refused, RefusedArgument{Name: path, Problem: isEmpty + "give it a value, or leave it out"})
			}
		}
	}
	return refused
}

const isEmpty = "is empty: "

// emptyList reports whether value is a list argument's empty one. A null is one too, which the schema
// of a list lets through.
func emptyList(argument *jsonschema.Schema, value any) bool {
	if argument.Items == nil {
		return false
	}
	items, isList := value.([]any)
	return value == nil || isList && len(items) == 0
}

// blankTexts are the places in value, an argument's or a part of one, that hold a text without a
// character. shape is path without its indexes.
func blankTexts(path, shape string, value any) []string {
	var blank []string
	switch v := value.(type) {
	case string:
		if strings.TrimSpace(v) == "" && shape != emptyTagValue {
			blank = append(blank, path)
		}
	case []any:
		for i, item := range v {
			blank = append(blank, blankTexts(fmt.Sprintf("%s[%d]", path, i), shape+"[]", item)...)
		}
	case map[string]any:
		for _, name := range slices.Sorted(maps.Keys(v)) {
			blank = append(blank, blankTexts(path+"."+name, shape+"."+name, v[name])...)
		}
	}
	return blank
}

// instead is what a caller that sent name empty sends for what it meant.
func instead(schema *jsonschema.Schema, name string, required, update bool) string {
	switch {
	case required:
		return "it needs a value"
	case !update:
		return "give it a value, or leave it out"
	case slices.Contains(zeroTakesAway, name):
		return "leave it out to keep what is stored, or send 0, as 0 takes it away"
	}
	if clears := schema.Properties["clear"]; clears != nil && clears.Items != nil {
		if slices.Contains(clears.Items.Enum, any(name)) {
			return fmt.Sprintf(`leave it out to keep what is stored, or take it away with clear ["%s"]`, name)
		}
	}
	return "leave it out to keep what is stored"
}
