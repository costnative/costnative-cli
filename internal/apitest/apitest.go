// Package apitest is the Public API for tests, answering from the contract the SDK is generated from.
// Every operation answers a sample of its response schema, every request is held to its parameters and
// its body schema, and a test changes only the values it is about. Only tests import it.
package apitest

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/google/jsonschema-go/jsonschema"
)

// AgentHeader is the header an AI agent's request carries, which the API refuses a write for while its
// organization keeps agent writes off.
const AgentHeader = "Agent-Client"

// IDs a sample holds and a token names. Each is as long as the contract's pattern asks.
const (
	Organization   = "org_aaaaaaaaaaaaaaaaaaaaaa"
	Workspace      = "wsp_aaaaaaaaaaaaaaaaaaaaaa"
	OtherWorkspace = "wsp_bbbbbbbbbbbbbbbbbbbbbb"
)

// getMe is the operation every server start calls to learn what its token may do.
const getMe = "GetMe"

// readOnlyWrites are the POSTs that store nothing, which the API answers with agent writes off.
var readOnlyWrites = []string{"PreviewAllocationRule", "PreviewCostAlert", "PreviewCostReport", "PreviewReportSchedule", "TranslateCostFilter",
	"PreviewVirtualTag", "TraceCostLine"}

// Token is what the API knows about one token.
type Token struct {
	Secret string
	// Workspace is the one workspace the token reaches; empty for a token of the organization.
	Workspace    string
	Capabilities []string
}

// Request is one request the API received, without its credentials.
type Request struct {
	Operation string
	Method    string
	Path      string
	Query     url.Values
	Header    http.Header
	Body      map[string]any
}

// API is a Public API for one test. Change it before the calls that read the change.
type API struct {
	t        testing.TB
	server   *httptest.Server
	contract *contract

	mu          sync.Mutex
	tokens      map[string]Token
	agentWrites bool
	answers     map[string]http.HandlerFunc
	requests    []Request
}

// New serves the contract in the file at contractPath until the test ends, with agent writes on.
func New(t testing.TB, contractPath string, tokens ...Token) *API {
	t.Helper()
	api := &API{t: t, contract: load(t, contractPath), tokens: map[string]Token{}, agentWrites: true, answers: map[string]http.HandlerFunc{}}
	for _, token := range tokens {
		api.tokens[token.Secret] = token
	}
	api.server = httptest.NewServer(api)
	t.Cleanup(api.server.Close)
	return api
}

// URL is the address the API answers at.
func (api *API) URL() string { return api.server.URL }

// Close stops the API, so a later request finds nobody listening.
func (api *API) Close() { api.server.Close() }

// SetAgentWrites is the organization's setting letting AI agents write.
func (api *API) SetAgentWrites(on bool) {
	api.mu.Lock()
	defer api.mu.Unlock()
	api.agentWrites = on
}

// Handle answers an operation with handle, after the token, the capability and the request were checked.
func (api *API) Handle(operationID string, handle http.HandlerFunc) {
	api.t.Helper()
	if api.contract.byID[operationID] == nil {
		api.t.Fatalf("the contract has no operation %s", operationID)
	}
	api.mu.Lock()
	defer api.mu.Unlock()
	api.answers[operationID] = handle
}

// Sample is what an operation answers when nothing changed it, for a handler that answers a variation.
func (api *API) Sample(operationID string) map[string]any {
	api.t.Helper()
	op := api.contract.byID[operationID]
	if op == nil {
		api.t.Fatalf("the contract has no operation %s", operationID)
	}
	answer, ok := api.contract.sample(op.response, 0).(map[string]any)
	if !ok {
		api.t.Fatalf("%s answers no object", operationID)
	}
	return answer
}

// Write answers an operation with answer, which is held to the contract.
func (api *API) Write(w http.ResponseWriter, operationID string, answer map[string]any) {
	op := api.contract.byID[operationID]
	raw, err := json.Marshal(answer)
	if err == nil {
		err = api.contract.holds(op.response, raw)
	}
	if err != nil {
		api.t.Errorf("the contract's %s cannot answer %s: %v", operationID, raw, err)
	}
	write(w, op.status, raw)
}

// Answer changes the sample an operation answers. The changed answer is held to the contract, so a
// test never relies on one the API cannot give.
func (api *API) Answer(operationID string, change func(answer map[string]any)) {
	api.t.Helper()
	answer := api.Sample(operationID)
	change(answer)
	api.Handle(operationID, func(w http.ResponseWriter, _ *http.Request) { api.Write(w, operationID, answer) })
}

// Refuse answers an operation with a problem, as the API reports a failure.
func (api *API) Refuse(operationID string, status int, code, detail string) {
	api.t.Helper()
	api.Handle(operationID, func(w http.ResponseWriter, _ *http.Request) { Problem(w, status, code, detail) })
}

// Operation is one operation of the contract.
type Operation struct {
	ID, Method, Path string
	// Organization is whether only a token of the organization may call it.
	Organization bool
}

// Operations are every operation of the contract, by ID.
func (api *API) Operations() map[string]Operation {
	operations := map[string]Operation{}
	for id, op := range api.contract.byID {
		operations[id] = Operation{ID: id, Method: op.method, Path: strings.Join(op.path, "/"), Organization: op.scope == "organization"}
	}
	return operations
}

// ETag is the version every sampled object answers, which an update of it names as If-Match.
const ETag = `"sample"`

// Requests are the requests received so far, GET /v1/me left out: every server start sends it.
func (api *API) Requests() []Request {
	api.mu.Lock()
	defer api.mu.Unlock()
	return slices.DeleteFunc(slices.Clone(api.requests), func(r Request) bool { return r.Operation == getMe })
}

// Last is the latest request of an operation.
func (api *API) Last(operationID string) Request {
	api.t.Helper()
	requests := api.Requests()
	for i := range slices.Backward(requests) {
		if requests[i].Operation == operationID {
			return requests[i]
		}
	}
	api.t.Fatalf("no request called %s", operationID)
	return Request{}
}

// Count is how many requests called an operation.
func (api *API) Count(operationID string) int {
	n := 0
	for _, r := range api.Requests() {
		if r.Operation == operationID {
			n++
		}
	}
	return n
}

// Problem writes a failure in the shape the API writes every one in.
func Problem(w http.ResponseWriter, status int, code, detail string) {
	problem(w, status, code, detail)
}

func problem(w http.ResponseWriter, status int, code, detail string, errors ...map[string]any) {
	answer := map[string]any{"type": "about:blank", "title": http.StatusText(status), "status": status,
		"code": code, "detail": detail, "isRetryable": status == http.StatusTooManyRequests || status >= http.StatusInternalServerError,
		"traceId": "trace-1"}
	if len(errors) > 0 {
		answer["errors"] = errors
	}
	raw, _ := json.Marshal(answer)
	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(status)
	_, _ = w.Write(raw)
}

func write(w http.ResponseWriter, status int, raw []byte) {
	if len(raw) > 0 {
		w.Header().Set("Content-Type", "application/json")
	}
	w.WriteHeader(status)
	_, _ = w.Write(raw)
}

func (api *API) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	raw, err := io.ReadAll(r.Body)
	if err != nil {
		return // the caller left
	}
	op, path := api.contract.operation(r.Method, r.URL.Path)
	request := Request{Method: r.Method, Path: r.URL.Path, Query: r.URL.Query(), Header: r.Header.Clone()}
	if op != nil {
		request.Operation = op.ID
	}
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &request.Body) // a body that is no object is refused below
	}
	secret, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	request.Header.Del("Authorization")

	api.mu.Lock()
	api.requests = append(api.requests, request)
	token, known := api.tokens[secret]
	agentWrites := api.agentWrites
	var handle http.HandlerFunc
	if op != nil {
		handle = api.answers[op.ID]
	}
	api.mu.Unlock()

	switch {
	case !known:
		Problem(w, http.StatusUnauthorized, "unauthorized", "The API token is invalid or expired")
		return
	case op == nil:
		Problem(w, http.StatusNotFound, "operation_not_found", "No operation answers "+r.Method+" "+r.URL.Path)
		return
	case r.Header.Get(AgentHeader) != "" && !agentWrites && r.Method != http.MethodGet && !slices.Contains(readOnlyWrites, op.ID):
		Problem(w, http.StatusForbidden, "agent_writes_disabled", "This organization does not let AI agents create and change objects")
		return
	}
	for _, needed := range op.Capabilities {
		if !slices.Contains(token.Capabilities, needed) {
			problem(w, http.StatusForbidden, "forbidden", "API token lacks capability: "+needed,
				map[string]any{"field": nil, "reason": needed, "code": "missing_capability", "params": map[string]any{"capability": needed}})
			return
		}
	}
	if token.Workspace != "" {
		named, _ := request.Body["workspaceId"].(string)
		for _, workspace := range []string{named, path["workspaceId"], request.Query.Get("workspaceId")} {
			if workspace != "" && workspace != token.Workspace {
				Problem(w, http.StatusForbidden, "forbidden", "The API token does not reach this workspace")
				return
			}
		}
	}
	if err := op.accepts(api.contract, request.Query, raw); err != nil {
		api.t.Errorf("%s %s breaks the contract of %s: %v\n%s", r.Method, r.URL.RequestURI(), op.ID, err, raw)
		Problem(w, http.StatusBadRequest, "validation_failed", err.Error())
		return
	}
	if r.Method == http.MethodGet {
		w.Header().Set("ETag", ETag)
	}
	if handle != nil {
		handle(w, r)
		return
	}
	if op.ID == getMe {
		write(w, http.StatusOK, me(token, agentWrites))
		return
	}
	if op.response == nil {
		write(w, op.status, nil)
		return
	}
	answer, _ := json.Marshal(api.contract.sample(op.response, 0))
	write(w, op.status, answer)
}

func me(token Token, agentWrites bool) []byte {
	answer := map[string]any{"organizationId": Organization, "tokenType": "organization", "tokenName": "assistant",
		"capabilities": token.Capabilities, "isAgentWriteAllowed": agentWrites, "consoleUrl": "https://console.example.test",
		"workspaceId": nil, "defaultWorkspaceId": Workspace, "clusterId": nil}
	if token.Workspace != "" {
		answer["tokenType"], answer["workspaceId"], answer["defaultWorkspaceId"] = "workspace", token.Workspace, token.Workspace
	}
	raw, _ := json.Marshal(answer)
	return raw
}

// contract is the Public API's OpenAPI document as the fake reads it.
type contract struct {
	schemas map[string]map[string]any
	paths   []*operation
	byID    map[string]*operation

	mu       sync.Mutex
	resolved map[string]*jsonschema.Resolved
	defs     map[string]any
}

type operation struct {
	ID string
	// Capabilities are those every request of the operation needs.
	Capabilities []string
	scope        string
	method       string
	path         []string
	query        map[string]map[string]any
	required     []string
	body         map[string]any
	status       int
	response     map[string]any
}

// loaded holds the contract of each path once for the process: a test starts hundreds of APIs, and
// parsing the document again for each is most of their time. Nothing writes to one after parse but its
// own cache, under its lock.
var loaded sync.Map

func load(t testing.TB, path string) *contract {
	t.Helper()
	once, _ := loaded.LoadOrStore(path, sync.OnceValues(func() (*contract, error) { return parse(path) }))
	c, err := once.(func() (*contract, error))()
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func parse(path string) (*contract, error) {
	raw, err := os.ReadFile(path) //nolint:gosec // the contract's own path, which the tests pass
	if err != nil {
		return nil, err
	}
	var document struct {
		Paths      map[string]map[string]json.RawMessage `json:"paths"`
		Components struct {
			Schemas map[string]map[string]any `json:"schemas"`
		} `json:"components"`
	}
	if err := json.Unmarshal(raw, &document); err != nil {
		return nil, err
	}
	c := &contract{schemas: document.Components.Schemas, byID: map[string]*operation{}, resolved: map[string]*jsonschema.Resolved{}, defs: map[string]any{}}
	for name, schema := range c.schemas {
		c.defs[name] = draft2020(schema)
	}
	for path, methods := range document.Paths {
		for method, raw := range methods {
			var declared struct {
				ID           string   `json:"operationId"`
				Description  string   `json:"description"`
				Capabilities []string `json:"x-token-capability"`
				Scope        string   `json:"x-token-scope"`
				Parameters   []struct {
					Name, In string
					Required bool
					Schema   map[string]any
				} `json:"parameters"`
				RequestBody struct {
					Content map[string]struct {
						Schema map[string]any `json:"schema"`
					} `json:"content"`
				} `json:"requestBody"`
				Responses map[string]struct {
					Content map[string]struct {
						Schema map[string]any `json:"schema"`
					} `json:"content"`
				} `json:"responses"`
			}
			if json.Unmarshal(raw, &declared) != nil || declared.ID == "" {
				continue // a path's shared parameters
			}
			op := &operation{ID: declared.ID, Capabilities: always(declared.Capabilities, declared.Description), scope: declared.Scope, method: strings.ToUpper(method),
				path: strings.Split(path, "/"), query: map[string]map[string]any{}, body: declared.RequestBody.Content["application/json"].Schema}
			for _, parameter := range declared.Parameters {
				if parameter.In == "query" {
					op.query[parameter.Name] = parameter.Schema
					if parameter.Required {
						op.required = append(op.required, parameter.Name)
					}
				}
			}
			for status, response := range declared.Responses {
				if code, err := strconv.Atoi(status); err == nil && code/100 == 2 {
					op.status, op.response = code, response.Content["application/json"].Schema
				}
			}
			c.byID[op.ID] = op
			c.paths = append(c.paths, op)
		}
	}
	return c, nil
}

// always are the capabilities of an operation that every request of it needs. The contract lists the ones
// only some requests need beside them, and tells the two apart in the last line of the description: a
// condition follows such a capability, or it stands in the sentence that starts with "It also needs".
func always(capabilities []string, description string) []string {
	if len(capabilities) < 2 {
		return capabilities
	}
	line, _, _ := strings.Cut(description[strings.LastIndex(description, "\n")+1:], " It also needs ")
	return slices.DeleteFunc(slices.Clone(capabilities), func(capability string) bool {
		_, rest, named := strings.Cut(line, "`"+capability+"`")
		clause, _, _ := strings.Cut(rest, "`")
		return !named || conditional.MatchString(clause)
	})
}

var conditional = regexp.MustCompile(`^ (too|as well|to add|to turn) | unless `)

// operation is the one that answers method and path, with the path's IDs by name. A path a template
// spells out wins over one whose ID would take the same segment.
func (c *contract) operation(method, path string) (*operation, map[string]string) {
	segments := strings.Split(path, "/")
	var best *operation
	var bestIDs map[string]string
	for _, op := range c.paths {
		if op.method != method || len(op.path) != len(segments) {
			continue
		}
		ids := map[string]string{}
		if !slices.EqualFunc(op.path, segments, func(template, segment string) bool {
			if name, ok := strings.CutPrefix(template, "{"); ok {
				ids[strings.TrimSuffix(name, "}")] = segment
				return segment != ""
			}
			return template == segment
		}) {
			continue
		}
		if best == nil || len(ids) < len(bestIDs) {
			best, bestIDs = op, ids
		}
	}
	return best, bestIDs
}

// accepts reports what a request sends that its operation does not take.
func (op *operation) accepts(c *contract, query url.Values, body []byte) error {
	for _, name := range op.required {
		if !query.Has(name) {
			return &contractError{"the query lacks " + name}
		}
	}
	for name, values := range query {
		schema, ok := op.query[name]
		if !ok {
			return &contractError{"the query names " + name + ", which it does not take"}
		}
		for _, value := range values {
			if err := c.holds(schema, queryValue(c, schema, value)); err != nil {
				return &contractError{"the query's " + name + ": " + err.Error()}
			}
		}
	}
	if op.body == nil {
		if len(bytes.TrimSpace(body)) > 0 {
			return &contractError{"it takes no body"}
		}
		return nil
	}
	if len(body) == 0 {
		return nil
	}
	return c.holds(op.body, body)
}

type contractError struct{ message string }

func (e *contractError) Error() string { return e.message }

// queryValue is a query value as the JSON its schema describes, one item of a list on its own.
func queryValue(c *contract, schema map[string]any, value string) []byte {
	switch c.kind(schema) {
	case "integer", "number", "boolean":
		return []byte(value)
	case "array":
		raw, _ := json.Marshal([]string{value})
		return raw
	}
	raw, _ := json.Marshal(value)
	return raw
}

// inner is the schema a reference or a one-schema composition stands for.
func (c *contract) inner(schema map[string]any) map[string]any {
	for {
		if ref, ok := schema["$ref"].(string); ok {
			schema = c.schemas[strings.TrimPrefix(ref, "#/components/schemas/")]
			continue
		}
		part := onlyPart(schema)
		if part == nil {
			return schema
		}
		schema = part
	}
}

// onlyPart is the one schema of a composition, which the contract writes to describe a reference.
func onlyPart(schema map[string]any) map[string]any {
	for _, composition := range []string{"oneOf", "allOf"} {
		if parts, ok := schema[composition].([]any); ok && len(parts) == 1 {
			part, _ := parts[0].(map[string]any)
			return part
		}
	}
	return nil
}

func (c *contract) kind(schema map[string]any) string {
	kind, _ := c.inner(schema)["type"].(string)
	return kind
}

// holds reports why a JSON value is none its schema describes.
func (c *contract) holds(schema map[string]any, value []byte) error {
	key, err := json.Marshal(schema)
	if err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	resolved := c.resolved[string(key)]
	if resolved == nil {
		root := draft2020(schema).(map[string]any)
		// Only the schemas the root reaches: resolving the whole contract for every parameter would take
		// longer than the timeouts a test sets.
		defs := map[string]any{}
		c.reach(root, defs)
		raw, err := json.Marshal(map[string]any{"allOf": []any{root}, "$defs": defs})
		if err != nil {
			return err
		}
		var parsed jsonschema.Schema
		if err := json.Unmarshal(raw, &parsed); err != nil {
			return err
		}
		if resolved, err = parsed.Resolve(nil); err != nil {
			return err
		}
		c.resolved[string(key)] = resolved
	}
	var instance any
	if err := json.Unmarshal(value, &instance); err != nil {
		return err
	}
	return resolved.Validate(instance)
}

// reach adds each schema value refers to, itself or through another, to defs.
func (c *contract) reach(value any, defs map[string]any) {
	switch value := value.(type) {
	case []any:
		for _, item := range value {
			c.reach(item, defs)
		}
	case map[string]any:
		if ref, ok := value["$ref"].(string); ok {
			name := strings.TrimPrefix(ref, defsPrefix)
			if _, known := defs[name]; !known {
				defs[name] = c.defs[name]
				c.reach(c.defs[name], defs)
			}
		}
		for _, item := range value {
			c.reach(item, defs)
		}
	}
}

// defsPrefix starts a reference to a schema of the contract as JSON Schema writes it.
const defsPrefix = "#/$defs/"

// draft2020 is an OpenAPI 3.0 schema as JSON Schema writes it: nullable as a type of its own, and a
// reference into $defs. An extensible enum is held like a closed one, because the client sends and a
// sample answers only values the contract names.
func draft2020(value any) any {
	switch value := value.(type) {
	case []any:
		out := make([]any, len(value))
		for i, item := range value {
			out[i] = draft2020(item)
		}
		return out
	case map[string]any:
		out := map[string]any{}
		for key, item := range value {
			switch key {
			case "properties":
				properties := map[string]any{}
				for name, property := range item.(map[string]any) {
					properties[name] = draft2020(property)
				}
				out[key] = properties
			case "items", "additionalProperties", "oneOf", "allOf", "anyOf":
				out[key] = draft2020(item)
			case "$ref":
				out[key] = strings.Replace(item.(string), "#/components/schemas/", defsPrefix, 1)
			case "x-extensible-enum":
				out["enum"] = item
			case "type", "required", "enum", "pattern", "minLength", "maxLength", "minimum", "maximum", "minItems", "maxItems":
				out[key] = item
			}
		}
		if value["nullable"] == true {
			return map[string]any{"anyOf": []any{out, map[string]any{"type": "null"}}}
		}
		return out
	}
	return value
}

// maxDepth is how deep a sample nests a schema that holds itself, as a folder holds folders.
const maxDepth = 8

// sample is a value of a schema: every field it names, one item to a list, and the first value of an
// enum, so an answer never leaves out what a tool reads.
func (c *contract) sample(schema map[string]any, depth int) any {
	schema = c.inner(schema)
	for _, enum := range []string{"enum", "x-extensible-enum"} {
		if values, ok := schema[enum].([]any); ok && len(values) > 0 {
			return values[0]
		}
	}
	switch schema["type"] {
	case "object":
		answer := map[string]any{}
		properties, _ := schema["properties"].(map[string]any)
		for name, property := range properties {
			property := property.(map[string]any)
			if depth >= maxDepth && property["nullable"] == true {
				answer[name] = nil
				continue
			}
			answer[name] = c.sample(property, depth+1)
		}
		if _, isLinks := properties["next"]; isLinks {
			answer["next"], answer["prev"] = nil, nil // a sample page is the only one
		}
		return answer
	case "array":
		if items, ok := schema["items"].(map[string]any); ok && depth < maxDepth {
			return []any{c.sample(items, depth+1)}
		}
		return []any{}
	case "boolean":
		return false
	case "integer", "number":
		if least, ok := schema["minimum"].(float64); ok {
			return least
		}
		return 1
	case "string":
		return text(schema)
	}
	return nil
}

func text(schema map[string]any) string {
	pattern, _ := schema["pattern"].(string)
	if prefix, ok := strings.CutSuffix(pattern, "[A-Za-z0-9_-]{22}$"); ok {
		return strings.TrimPrefix(prefix, "^") + strings.Repeat("a", 22)
	}
	switch pattern {
	case "^[A-Z]{3}$":
		return "USD"
	case "^[0-9]{4}-(0[1-9]|1[0-2])$":
		return "2026-10"
	case "^[0-9]+$":
		return "1"
	}
	switch schema["format"] {
	case "decimal":
		return "1234.50000000"
	case "date":
		return "2026-10-01"
	case "date-time":
		return "2026-10-01T08:00:00Z"
	}
	return "text"
}
