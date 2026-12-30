package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/costnative/costnative-cli/internal/costnative"
)

const (
	ownWS       = "wsp_aaaaaaaaaaaaaaaaaaaaaa"
	tokenSecret = "cfk_org_cli-s3cr3t-never-printed"
)

// token is what the fake API knows about one API token, as GET /v1/me reports it.
type token struct {
	name         string
	capabilities []costnative.APITokenCapability
}

// fakeAPI answers GET /v1/me and one read. The sign-in and the exit statuses are tested over it. The
// commands of the tools are tested over the contract's own fake (apitest).
type fakeAPI struct {
	tokens map[string]token

	mu       sync.Mutex
	requests []*http.Request
}

func newFakeAPI(t *testing.T, tokens map[string]token) (*fakeAPI, *httptest.Server) {
	api := &fakeAPI{tokens: tokens}
	srv := httptest.NewServer(api)
	t.Cleanup(srv.Close)
	return api, srv
}

func problem(w http.ResponseWriter, status int, body map[string]any) {
	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(status)
	body["status"] = status
	_ = json.NewEncoder(w).Encode(body)
}

func reply(w http.ResponseWriter, body string) {
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(body))
}

func (api *fakeAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	api.mu.Lock()
	api.requests = append(api.requests, r)
	api.mu.Unlock()

	secret, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	tok, known := api.tokens[secret]
	switch {
	case !known:
		problem(w, http.StatusUnauthorized, map[string]any{"code": "unauthorized", "title": "Authentication Error",
			"detail": "The API token is invalid or expired", "isRetryable": false, "traceId": "trace-401"})
	case r.URL.Path == "/v1/me":
		me := map[string]any{"organizationId": "org_aaaaaaaaaaaaaaaaaaaaaa", "workspaceId": nil, "defaultWorkspaceId": ownWS, "clusterId": nil,
			"tokenType": costnative.APITokenTypeOrganization, "tokenName": tok.name, "capabilities": tok.capabilities,
			"isAgentWriteAllowed": false, "consoleUrl": "https://console.example.test"}
		body, _ := json.Marshal(me)
		reply(w, string(body))
	case r.URL.Path == "/v1/budgets":
		reply(w, `{"links":{"self":"/v1/budgets","next":null,"prev":null},"data":[]}`)
	default:
		problem(w, http.StatusNotFound, map[string]any{"code": "operation_not_found", "title": "Resource Not Found",
			"detail": "no such route: " + r.URL.Path, "isRetryable": false, "traceId": "trace-404"})
	}
}

// last is the last request the fake API received for path, or nil.
func (api *fakeAPI) last(path string) *http.Request {
	api.mu.Lock()
	defer api.mu.Unlock()
	for i := len(api.requests) - 1; i >= 0; i-- {
		if api.requests[i].URL.Path == path {
			return api.requests[i]
		}
	}
	return nil
}
