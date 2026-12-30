package server

import (
	"encoding/json"
	"reflect"
	"regexp"
	"strings"
	"testing"
)

// modulePath is the module a type argument is spelled with, which differs in the hosted server's copy.
var modulePath = regexp.MustCompile(`[\w./-]+/internal/`)

// A script reads a command's JSON and a skill names a tool's keys, so every key an answer can hold is
// pinned: tools maps each tool to its answer's type, and types each type to its keys, with the type
// of the ones that hold an object. The agent skills' check holds the evals' sample answers to it.
func TestResultsAreTheGolden(t *testing.T) {
	types := map[string]map[string]string{}
	tools := map[string]string{}
	for _, tool := range (&handlers{}).tools() {
		tools[tool.name] = describedType(tool.call.out, types)
	}
	golden(t, "results.json", map[string]any{"tools": tools, "types": types})
}

// describedType adds an answer's type to types and returns its name, empty for a value with no keys.
func describedType(of reflect.Type, types map[string]map[string]string) string {
	switch of.Kind() {
	case reflect.Pointer, reflect.Slice, reflect.Array, reflect.Map:
		return describedType(of.Elem(), types)
	case reflect.Struct:
	default:
		return ""
	}
	marshaler := reflect.TypeFor[json.Marshaler]()
	if of.Implements(marshaler) || reflect.PointerTo(of).Implements(marshaler) {
		return ""
	}
	name := modulePath.ReplaceAllString(of.String(), "")
	if _, described := types[name]; described {
		return name
	}
	keys := map[string]string{}
	types[name] = keys
	addKeys(of, keys, types)
	return name
}

func addKeys(of reflect.Type, keys map[string]string, types map[string]map[string]string) {
	for field := range fieldsOf(of) {
		key, _, _ := strings.Cut(field.Tag.Get("json"), ",")
		switch {
		case key == "-" || !field.IsExported() && !field.Anonymous:
		case key == "" && field.Anonymous:
			embedded := field.Type
			if embedded.Kind() == reflect.Pointer {
				embedded = embedded.Elem()
			}
			addKeys(embedded, keys, types)
		default:
			keys[key] = describedType(field.Type, types)
		}
	}
}

func fieldsOf(of reflect.Type) func(func(reflect.StructField) bool) {
	return func(yield func(reflect.StructField) bool) {
		for i := range of.NumField() {
			if !yield(of.Field(i)) {
				return
			}
		}
	}
}
