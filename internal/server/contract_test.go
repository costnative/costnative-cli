package server

import (
	"encoding/json"
	"os"
	"sync"
	"testing"
)

// contractDocument is the part of the Public API's contract the tests read.
type contractDocument struct {
	Paths      map[string]map[string]json.RawMessage `json:"paths"`
	Components struct {
		Schemas map[string]*contractSchema `json:"schemas"`
	} `json:"components"`
}

type contractSchema struct {
	Ref        string                     `json:"$ref"`
	Describes  string                     `json:"description"`
	Type       string                     `json:"type"`
	Format     string                     `json:"format"`
	Pattern    string                     `json:"pattern"`
	Nullable   bool                       `json:"nullable"`
	Enum       []string                   `json:"enum"`
	Extensible []string                   `json:"x-extensible-enum"`
	Properties map[string]*contractSchema `json:"properties"`
	Required   []string                   `json:"required"`
	Items      *contractSchema            `json:"items"`
	OneOf      []*contractSchema          `json:"oneOf"`
	AllOf      []*contractSchema          `json:"allOf"`
	// Additional is false, true or the schema of the values.
	Additional json.RawMessage `json:"additionalProperties"`
}

var readContract = sync.OnceValues(func() (*contractDocument, error) {
	raw, err := os.ReadFile(contractPath)
	if err != nil {
		return nil, err
	}
	var doc contractDocument
	return &doc, json.Unmarshal(raw, &doc)
})

func contract(t *testing.T) *contractDocument {
	t.Helper()
	doc, err := readContract()
	if err != nil {
		t.Fatal(err)
	}
	return doc
}
