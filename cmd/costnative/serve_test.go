package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/costnative/costnative-cli/internal/apitest"
	"github.com/costnative/costnative-cli/internal/costnative"
	"github.com/costnative/costnative-cli/internal/login"
)

// syncBuffer is a bytes.Buffer the child's stderr copier and the test read without a race.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// narrowSecret is a token carrying no capability any tool needs.
const narrowSecret = "cfk_org_narrow-secret-never-logged"

// budgetsAPI is the contract's API for a workspace token carrying viewBudgets alone, and for
// narrowSecret, a token carrying only viewAuditLog.
func budgetsAPI(t *testing.T) *apitest.API {
	t.Helper()
	return apitest.New(t, contractPath,
		apitest.Token{Secret: workspaceSecret, Workspace: apitest.Workspace, Capabilities: []string{string(costnative.APITokenCapabilityViewBudgets)}},
		apitest.Token{Secret: narrowSecret, Capabilities: []string{string(costnative.APITokenCapabilityViewAuditLog)}})
}

func TestScenarioServesOverStdio(t *testing.T) {
	api := budgetsAPI(t)
	cmd := exec.Command(os.Args[0], wordMCP, mcpServe)
	cmd.Env = append(withoutCostnative(os.Environ()), mainEnv+"=1", "COSTNATIVE_API_TOKEN="+workspaceSecret, "COSTNATIVE_BASE_URL="+api.URL())
	stderr := &syncBuffer{}
	cmd.Stderr = stderr

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "scenario", Version: "test"}, nil).
		Connect(ctx, &mcp.CommandTransport{Command: cmd}, nil)
	if err != nil {
		t.Fatalf("connecting: %v\n%s", err, stderr)
	}

	tools, err := cs.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	var served []string
	for _, tool := range tools.Tools {
		served = append(served, tool.Name)
	}
	slices.Sort(served)
	// The docs and skills tools, which need no capability, come with it.
	if !slices.Equal(served, []string{"get_budget_grid", "get_doc_page", "get_skill", "list_budgets", "search_docs"}) {
		t.Errorf("tools %v, want list_budgets, get_budget_grid and the docs and skills tools for a token carrying viewBudgets", served)
	}
	res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "list_budgets"})
	if err != nil || res.IsError {
		t.Fatalf("list_budgets: %v %+v", err, res)
	}
	if firstID(toolText(res)) != idOf("bud") {
		t.Errorf("list_budgets returned %s", toolText(res))
	}
	if got := api.Last("ListBudgets").Header.Get("User-Agent"); !strings.HasPrefix(got, serverUserAgent+"/"+version) {
		t.Errorf("the server's requests carry the user agent %q", got)
	}

	if err := cs.Close(); err != nil {
		t.Errorf("the server did not stop cleanly when its client closed: %v\n%s", err, stderr)
	}
	log := stderr.String()
	if !strings.Contains(log, "serving") || !strings.Contains(log, "list_budgets") {
		t.Errorf("the server did not log what it serves:\n%s", log)
	}
	if strings.Contains(log, workspaceSecret) {
		t.Errorf("the server logged its token:\n%s", log)
	}
}

func TestRunRefusesAMissingTokenOrABadAPI(t *testing.T) {
	api := budgetsAPI(t)
	for name, env := range map[string]map[string]string{
		"no token":           {},
		"plain http":         {"COSTNATIVE_API_TOKEN": workspaceSecret, "COSTNATIVE_BASE_URL": "http://api.costnative.com"},
		"refused token":      {"COSTNATIVE_API_TOKEN": "cfk_org_wrong", "COSTNATIVE_BASE_URL": api.URL()},
		"no read capability": {"COSTNATIVE_API_TOKEN": narrowSecret, "COSTNATIVE_BASE_URL": api.URL()},
	} {
		t.Run(name, func(t *testing.T) {
			var log bytes.Buffer
			logger := slog.New(slog.NewTextHandler(&log, nil))
			err := served(env, nil).serveOn(context.Background(), logger, nil)
			if err == nil {
				t.Fatal("started")
			}
			if strings.Contains(err.Error()+log.String(), workspaceSecret) || strings.Contains(err.Error(), "cfk_org_wrong") ||
				strings.Contains(err.Error()+log.String(), narrowSecret) {
				t.Fatalf("the error discloses the token: %v", err)
			}
		})
	}
}

// served is a command line that serves with env and, when it is not nil, a stored sign-in.
func served(env map[string]string, stored *signIn) *cli {
	return &cli{getenv: func(k string) string { return env[k] }, stdout: io.Discard, stderr: io.Discard, signIn: stored}
}

// storedSignIn is a sign-in to apiURL whose live access token is accessToken.
func storedSignIn(t *testing.T, apiURL, accessToken string) *signIn {
	t.Helper()
	stored := newTestSignIn(t)
	if err := stored.session.Stores.File.Save(t.Context(), &login.Credential{Resource: apiURL, Issuer: apiURL,
		TokenEndpoint: apiURL + "/api/oauth/token", AccessToken: accessToken, ExpiresAt: clock.Add(time.Hour), RefreshToken: "cf_ort_unused"}); err != nil {
		t.Fatal(err)
	}
	return stored.signIn
}

// Without COSTNATIVE_API_TOKEN the server uses the sign-in costnative login kept for the API, and
// says so in its log without the token.
func TestRunUsesTheSignInWithoutAToken(t *testing.T) {
	api := budgetsAPI(t)
	var log syncBuffer
	cs := serveRunWith(t, served(map[string]string{"COSTNATIVE_BASE_URL": api.URL()}, storedSignIn(t, api.URL(), workspaceSecret)), slog.New(slog.NewTextHandler(&log, nil)))

	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "list_budgets"})
	if err != nil || res.IsError {
		t.Fatalf("list_budgets through the sign-in: %v %+v", err, res)
	}
	if !strings.Contains(log.String(), "credential=sign-in") || strings.Contains(log.String(), workspaceSecret) {
		t.Errorf("the log does not name the sign-in, or discloses its token:\n%s", log.String())
	}
	if got := cs.InitializeResult().Instructions; !strings.Contains(got, "This sign-in only reads") {
		t.Errorf("the instructions do not say that a sign-in only reads: %s", got)
	}
}

// An entry costnative mcp install wrote holds a reference to COSTNATIVE_API_TOKEN, which a client
// started without the variable passes on unexpanded: that is no token, so the server uses the sign-in.
func TestCredentialsTakeAnUnexpandedReferenceForNoToken(t *testing.T) {
	const api = "https://api.costnative.com"
	stored := storedSignIn(t, api, workspaceSecret)
	for _, reference := range []string{"${COSTNATIVE_API_TOKEN}", " ${env:COSTNATIVE_API_TOKEN} "} {
		env := map[string]string{"COSTNATIVE_API_TOKEN": reference}
		auth, err := served(env, stored).credentials(context.Background())
		if err != nil || auth.baseURL != api || auth.kind() != "sign-in" {
			t.Errorf("%q: %q, %q, %v; want the sign-in", reference, auth.baseURL, auth.kind(), err)
		}
	}
	// A token that only contains such text is a token.
	env := map[string]string{"COSTNATIVE_API_TOKEN": "cfk_org_${x}"}
	if auth, err := served(env, stored).credentials(context.Background()); err != nil || auth.kind() != "token" {
		t.Errorf("a token: %q, %v", auth.kind(), err)
	}
}

// A set COSTNATIVE_API_TOKEN wins over a stored sign-in, whose token the API here refuses.
func TestRunPrefersTheTokenOverAStoredSignIn(t *testing.T) {
	api := budgetsAPI(t)
	var log syncBuffer
	cs := serveRunWith(t, served(map[string]string{"COSTNATIVE_API_TOKEN": workspaceSecret, "COSTNATIVE_BASE_URL": api.URL()},
		storedSignIn(t, api.URL(), "cf_oat_refused")), slog.New(slog.NewTextHandler(&log, nil)))

	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "list_budgets"})
	if err != nil || res.IsError {
		t.Fatalf("list_budgets with the token: %v %+v", err, res)
	}
	if !strings.Contains(log.String(), "credential=token") {
		t.Errorf("the log does not name the token:\n%s", log.String())
	}
	if got := cs.InitializeResult().Instructions; strings.Contains(got, "sign-in") {
		t.Errorf("the instructions take the token for a sign-in: %s", got)
	}
}

// With neither a token nor a sign-in the server does not start, and says how to get either.
func TestRunWithoutATokenOrASignInNamesBoth(t *testing.T) {
	err := served(nil, newTestSignIn(t).signIn).serveOn(context.Background(), slog.New(slog.DiscardHandler), nil)
	if err == nil || !strings.Contains(err.Error(), "not signed in to https://api.costnative.com") ||
		!strings.Contains(err.Error(), "run costnative login") || !strings.Contains(err.Error(), "create an API token") {
		t.Fatalf("err = %v", err)
	}
}

// slowAPI is budgetsAPI whose budgets answer after delay.
func slowAPI(t *testing.T, delay time.Duration) *apitest.API {
	t.Helper()
	api := budgetsAPI(t)
	budgets := api.Sample("ListBudgets")
	api.Handle("ListBudgets", after(delay, func(w http.ResponseWriter, _ *http.Request) { api.Write(w, "ListBudgets", budgets) }))
	return api
}

// serveRun serves in this process over an in-memory transport and returns a client connected
// to it; both stop when the test ends.
func serveRun(t *testing.T, apiURL string) *mcp.ClientSession {
	t.Helper()
	return serveRunWith(t, served(map[string]string{"COSTNATIVE_API_TOKEN": workspaceSecret, "COSTNATIVE_BASE_URL": apiURL}, nil), slog.New(slog.DiscardHandler))
}

// serveRunWith serves c in this process with logger.
func serveRunWith(t *testing.T, c *cli, logger *slog.Logger) *mcp.ClientSession {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	clientT, serverT := mcp.NewInMemoryTransports()
	done := make(chan error, 1)
	go func() {
		done <- c.serveOn(ctx, logger, serverT)
	}()
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "test"}, nil).Connect(ctx, clientT, nil)
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cs.Close(); cancel(); <-done })
	return cs
}

// callThroughRun serves in this process and calls list_budgets.
func callThroughRun(t *testing.T, apiURL string) (*mcp.CallToolResult, time.Duration) {
	t.Helper()
	cs := serveRun(t, apiURL)
	start := time.Now()
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "list_budgets"})
	if err != nil {
		t.Fatal(err)
	}
	return res, time.Since(start)
}

func TestRunWaitsEachAPIAttemptForItsTimeoutAndNoLonger(t *testing.T) {
	saved := apiAttemptTimeout
	t.Cleanup(func() { apiAttemptTimeout = saved })

	// A read slower than the bound ends with the SDK's timeout, not the read's answer, and at the
	// bound: serve passes the bound to the client rather than leaving the SDK's 30-second default.
	apiAttemptTimeout = 300 * time.Millisecond
	res, took := callThroughRun(t, slowAPI(t, 2*time.Second).URL())
	body, _ := json.Marshal(res.Content)
	if !res.IsError || !strings.Contains(string(body), "timed out after 300ms") || took > 1500*time.Millisecond {
		t.Errorf("a read past a 300ms bound: IsError %v after %s, %s; want the timeout at the bound", res.IsError, took, body)
	}

	// A read inside the bound is answered.
	apiAttemptTimeout = 5 * time.Second
	if res, _ := callThroughRun(t, slowAPI(t, 500*time.Millisecond).URL()); res.IsError {
		body, _ := json.Marshal(res.Content)
		t.Errorf("a 500ms read under a 5s bound failed: %s", body)
	}
}

// costsAPI is the contract's API for a workspace token carrying viewCosts. It answers the nth read of
// costs with answers[n], the last answer standing for every request after them.
func costsAPI(t *testing.T, answers ...http.HandlerFunc) *apitest.API {
	t.Helper()
	api := apitest.New(t, contractPath, apitest.Token{Secret: workspaceSecret, Workspace: apitest.Workspace,
		Capabilities: []string{string(costnative.APITokenCapabilityViewCosts)}})
	var read atomic.Int32
	api.Handle(costsOperation, func(w http.ResponseWriter, r *http.Request) {
		n := int(read.Add(1))
		answers[min(n, len(answers))-1](w, r)
	})
	return api
}

const costsOperation = "QueryCosts"

// after answers as a does once d has passed, the time the API works on a read, unless the client
// gave up first.
func after(d time.Duration, a http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-time.After(d):
			a(w, r)
		case <-r.Context().Done():
		}
	}
}

// refuseFor writes the API's own problem details, asking the client to wait retryAfter seconds.
func refuseFor(w http.ResponseWriter, status int, retryAfter, code, detail string) {
	w.Header().Set("Retry-After", retryAfter)
	apitest.Problem(w, status, code, detail)
}

// apiGaveUp is the API's answer to a read that ran past its budget, asking for the 30 seconds it does.
func apiGaveUp(w http.ResponseWriter, _ *http.Request) {
	refuseFor(w, http.StatusServiceUnavailable, "30", "service_unavailable",
		"This request ran longer than the server allows; narrow the date range, filters or grouping, or try again later")
}

// rateLimited is the API's 429, asking the client to wait retryAfter seconds.
func rateLimited(retryAfter string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		refuseFor(w, http.StatusTooManyRequests, retryAfter, "rate_limit_exceeded", "Too many requests")
	}
}

// proxy answers as the proxy in front of the API does: plain text, with no Retry-After.
func proxy(status int) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, http.StatusText(status))
	}
}

// sampleCosts answers a read of costs as the contract does.
func sampleCosts(t *testing.T) http.HandlerFunc {
	t.Helper()
	raw, err := json.Marshal(apitest.New(t, contractPath).Sample(costsOperation))
	if err != nil {
		t.Fatal(err)
	}
	return func(w http.ResponseWriter, _ *http.Request) { reply(w, string(raw)) }
}

// toolText is the text a call's result carries: a refusal's ApiError, or the error's own words.
func toolText(res *mcp.CallToolResult) string {
	var text strings.Builder
	for _, c := range res.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			text.WriteString(tc.Text)
		}
	}
	return text.String()
}

// A read the API gives up on comes back after its budget as a 503 asking for 30 seconds, longer than
// the client waits out, so the call ends after the one attempt with the API's advice to narrow the
// read, not after four. The waits the client does take are a rate limit's, and a read after one is
// answered, or a longer limit goes back with its wait: neither is the advice to narrow. The API's
// 90-second budget is scaled down to one second and the attempt timeout to 1.3; Retry-After values
// stay real, because the client sleeps only the one-second ones.
func TestRunReturnsTheAPIsRequestTimeoutAfterOneAttempt(t *testing.T) {
	saved := apiAttemptTimeout
	t.Cleanup(func() { apiAttemptTimeout = saved })
	const budget, attempt = time.Second, 1300 * time.Millisecond
	apiAttemptTimeout = attempt
	const narrow = "narrow the date range"
	costs := sampleCosts(t)

	// A call per subtest: the client writes the request's metadata into the params it is given.
	query := func() *mcp.CallToolParams {
		return &mcp.CallToolParams{Name: "query_costs", Arguments: map[string]any{"start_date": "2026-10-01", "end_date": "2026-10-31"}}
	}
	for _, tc := range []struct {
		name         string
		answers      []http.HandlerFunc
		wantRequests int
		wantError    []string // each in the tool error; none for a call that is answered
	}{
		{"the API gives up on the read", []http.HandlerFunc{after(budget, apiGaveUp)}, 1, []string{narrow}},
		// The proxies in front of the API give up after 100 seconds, as long as an attempt waits, and
		// the attempt's clock starts first; the fake gives up later still, so that order holds on a
		// loaded test run.
		{"the proxy gives up no sooner than the attempt", []http.HandlerFunc{after(attempt+200*time.Millisecond, proxy(http.StatusGatewayTimeout))}, 1, []string{"timed out after 1.3s"}},
		{"the attempt times out on an API that never answers", []http.HandlerFunc{after(time.Hour, costs)}, 1, []string{"timed out after 1.3s"}},
		{"a short rate limit is waited out", []http.HandlerFunc{rateLimited("1"), costs}, 2, nil},
		{"a read after a rate-limit wait is answered", []http.HandlerFunc{rateLimited("1"), after(700*time.Millisecond, costs)}, 2, nil},
		{"a longer rate limit goes back with its wait", []http.HandlerFunc{rateLimited("40")}, 1, []string{`"status":429`, `"retryAfterSeconds":40`}},
		{"a transient proxy error is retried", []http.HandlerFunc{proxy(http.StatusBadGateway), costs}, 2, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			api := costsAPI(t, tc.answers...)
			res, err := serveRun(t, api.URL()).CallTool(context.Background(), query())
			if err != nil {
				t.Fatal(err)
			}
			text := toolText(res)
			if len(tc.wantError) == 0 && res.IsError {
				t.Errorf("the call failed: %s", text)
			}
			for _, want := range tc.wantError {
				if !res.IsError || !strings.Contains(text, want) {
					t.Errorf("IsError %v, %s; want a tool error with %s", res.IsError, text, want)
				}
			}
			if !slices.Contains(tc.wantError, narrow) && strings.Contains(text, narrow) {
				t.Errorf("%s: the assistant is told to narrow a read the API did not refuse", text)
			}
			if got := api.Count(costsOperation); got != tc.wantRequests {
				t.Errorf("%d reads of the costs, want %d", got, tc.wantRequests)
			}
		})
	}

	t.Run("the assistant cancels the call", func(t *testing.T) {
		t.Parallel()
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		aborted := make(chan struct{}, 4)
		api := costsAPI(t, func(_ http.ResponseWriter, r *http.Request) {
			cancel()
			<-r.Context().Done()
			aborted <- struct{}{}
		})
		if _, err := serveRun(t, api.URL()).CallTool(ctx, query()); err == nil {
			t.Fatal("the cancelled call was answered")
		}
		// Inside the attempt timeout, so only the cancellation can have ended the read.
		select {
		case <-aborted:
		case <-time.After(time.Second):
			t.Fatal("the read went on after the call was cancelled")
		}
		// Longer than the backoff a resent read would wait.
		time.Sleep(1500 * time.Millisecond)
		if got := api.Count(costsOperation); got != 1 {
			t.Errorf("%d reads of the costs, want 1: a cancelled call was sent again", got)
		}
	})
}
