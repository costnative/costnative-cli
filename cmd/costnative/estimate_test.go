package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/costnative/costnative-cli/internal/apitest"
	"github.com/costnative/costnative-cli/internal/costnative"
)

// estimateFixtures are the cost estimate Action's fixtures and golden outputs, as the estimate
// package's tests read them.
const estimateFixtures = "../../internal/estimate/testdata"

const (
	estimateWorkspace = "wsp_8f3k2m4n5p6q7r8s9t0v1w"
	estimateID        = "est_8f3k2m4n5p6q7r8s9t0v1w"
	// readSecret is a token that reads everything and may post no estimate.
	readSecret = "cfk_org_read"
	// ciWorkspaceSecret is a CI token of apitest.Workspace alone.
	ciWorkspaceSecret = "cfk_ws_ci"

	submitOperation          = "SubmitCostEstimate"
	applyOperation           = "ApplyCostEstimate"
	savingsFindingsOperation = "ListSavingsFindings"
)

// answer is one reply of the fake API to an estimate operation.
type answer func(api *apitest.API, w http.ResponseWriter, operation string)

// proposed answers with the pull request's estimate, posted before, whose planned monthly change is change.
func proposed(change string) answer {
	return estimated(costnative.CostEstimateStatusProposed, change, "2026-12-02T09:30:00Z")
}

// estimated answers with an estimate as the contract declares it. updatedAt is nil on its first post.
func estimated(status costnative.CostEstimateStatus, change string, updatedAt any) answer {
	return func(api *apitest.API, w http.ResponseWriter, operation string) {
		estimate := api.Sample(operation)
		maps.Copy(estimate, map[string]any{"id": estimateID, "status": status, "currency": "USD", "updatedAt": updatedAt,
			"planned": map[string]any{"monthlyCostBefore": "100.00000000", "monthlyCostAfter": "600.00000000",
				"monthlyChange": change, "unpricedResourceCount": 1}})
		api.Write(w, operation, estimate)
	}
}

// refusal answers with the API's problem details.
func refusal(status int, code, detail string) answer {
	return func(_ *apitest.API, w http.ResponseWriter, _ string) { apitest.Problem(w, status, code, detail) }
}

// broken answers with a body the contract does not allow, for what the commands do about one.
func broken(body string) answer {
	return func(_ *apitest.API, w http.ResponseWriter, _ string) { reply(w, body) }
}

// estimateAPI is the contract's API answering each posted estimate and each apply with the next answer
// in turn. It holds every request and every answer but a broken one to the contract.
type estimateAPI struct {
	*apitest.API
	env map[string]string
}

func newEstimateAPI(t *testing.T, answers ...answer) *estimateAPI {
	t.Helper()
	return estimateAPIOf(t, []costnative.APITokenCapability{costnative.APITokenCapabilitySubmitCostEstimates}, answers...)
}

// estimateAPIOf is newEstimateAPI for a CI token of capabilities.
func estimateAPIOf(t *testing.T, capabilities []costnative.APITokenCapability, answers ...answer) *estimateAPI {
	t.Helper()
	api := &estimateAPI{API: apitest.New(t, contractPath,
		apitest.Token{Secret: tokenSecret, Capabilities: names(capabilities)},
		apitest.Token{Secret: readSecret, Capabilities: names(catalogCapabilities())},
		apitest.Token{Secret: ciWorkspaceSecret, Workspace: apitest.Workspace, Capabilities: names(capabilities)})}
	api.env = environment(api.API, tokenSecret)
	var mu sync.Mutex
	for _, operation := range []string{submitOperation, applyOperation} {
		api.Handle(operation, func(w http.ResponseWriter, _ *http.Request) {
			mu.Lock()
			defer mu.Unlock()
			if len(answers) == 0 {
				t.Errorf("%s: no answer left", operation)
				apitest.Problem(w, http.StatusInternalServerError, "internal_error", "no answer")
				return
			}
			next := answers[0]
			answers = answers[1:]
			next(api.API, w, operation)
		})
	}
	return api
}

// bodies are the bodies operation was sent.
func (api *estimateAPI) bodies(t *testing.T, operation string) [][]byte {
	t.Helper()
	var bodies [][]byte
	for _, r := range api.Requests() {
		if r.Operation != operation {
			continue
		}
		raw, err := json.Marshal(r.Body)
		if err != nil {
			t.Fatal(err)
		}
		bodies = append(bodies, raw)
	}
	return bodies
}

func fixturePath(name string) string { return filepath.Join(estimateFixtures, name) }

// submitArgs posts the Action's golden case: Infracost v2's diff with usage and its plan.
func submitArgs(extra ...string) []string {
	return append([]string{"cost-estimate", "submit", "--workspace-id", estimateWorkspace, "--repository", "acme/infra",
		"--pull-request", "42", "--infracost-json", fixturePath("infracost-v2-diff-usage.json"),
		"--terraform-plan-json", fixturePath("terraform-plan.json"),
		"--commit", "9fceb02d0ae598e95dc970b74767f19372d61af8", "--url", "https://github.com/acme/infra/pull/42",
		"--infracost-version", "0.10.41"}, extra...)
}

func applyArgs(plan, state string, extra ...string) []string {
	return append([]string{"cost-estimate", "apply", "--workspace-id", estimateWorkspace, "--repository", "acme/infra",
		"--pull-request", "42", "--terraform-plan-json", plan, "--terraform-state-json", state}, extra...)
}

// withoutWorkspace is args with no --workspace-id.
func withoutWorkspace(args []string) []string {
	at := slices.Index(args, "--"+flagWorkspaceID)
	if at < 0 {
		return args
	}
	return slices.Delete(slices.Clone(args), at, at+2)
}

// actionGolden is the Action's golden output as the SDK request posts it: the SDK leaves out a null
// cost and an empty id list the Action sends, which the contract reads alike.
func actionGolden[T any](t *testing.T, name string, member string) T {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(estimateFixtures, "expected", name))
	if err != nil {
		t.Fatal(err)
	}
	if member != "" {
		var outer map[string]json.RawMessage
		if err := json.Unmarshal(raw, &outer); err != nil {
			t.Fatal(err)
		}
		raw = outer[member]
	}
	sent, err := json.Marshal(decoded[T](t, raw))
	if err != nil {
		t.Fatal(err)
	}
	return decoded[T](t, sent)
}

func decoded[T any](t *testing.T, raw []byte) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatalf("%v: %s", err, raw)
	}
	return v
}

// writeFile writes content into the test's directory and returns its path.
func writeFile(t *testing.T, name, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestEstimateHelpNeedsNoToken(t *testing.T) {
	for _, args := range [][]string{{"help", "cost-estimate"}, {"cost-estimate", "--help"},
		{"cost-estimate", "submit", "--help"}, {"help", "cost-estimate", "submit"}, {"cost-estimate", "apply", "-h"}, {"help", "cost-estimate", "apply"}} {
		res := invoke(t, map[string]string{}, false, args...)
		if res.code != exitOK || !strings.Contains(res.stdout, "Usage: costnative cost-estimate") || res.stderr != "" {
			t.Errorf("costnative %v: exit %d, stdout %q, stderr %q", args, res.code, res.stdout, res.stderr)
		}
	}
	usage := invoke(t, nil, false, "--help")
	for _, want := range []string{"list, submit, apply", "threshold you set was exceeded"} {
		if !strings.Contains(usage.stdout, want) {
			t.Errorf("costnative --help does not say %q:\n%s", want, usage.stdout)
		}
	}
}

// The help of submit and of apply lists the flags that command takes, each and no other: the golden of the
// commands, which guides are checked against, reads them from it.
func TestEstimateHelpListsTheFlagsItsCommandTakes(t *testing.T) {
	for sub, foreign := range map[string]string{estimateSubmit: "terraform-state-json", estimateApply: "infracost-json"} {
		help := invoke(t, nil, false, wordEstimate, sub, "--help").stdout
		listed := helpFlag.FindAllStringSubmatch(help, -1)
		if len(listed) == 0 {
			t.Fatalf("%s --help lists no flag:\n%s", sub, help)
		}
		for _, match := range listed {
			_, err := parseEstimate(sub, []string{"--" + match[1]}, outputJSON)
			if err != nil && strings.Contains(err.Error(), "unknown flag") {
				t.Errorf("%s --help lists --%s, which it refuses", sub, match[1])
			}
		}
		if strings.Contains(help, foreign) {
			t.Errorf("%s --help names --%s, which only the other command takes", sub, foreign)
		}
	}
}

func TestEstimateRefusesAWrongCommandLineBeforeAnyRequest(t *testing.T) {
	notJSON := writeFile(t, "infracost.json", "Infracost failed")
	notObject := writeFile(t, "list.json", "[]")
	missing := filepath.Join(t.TempDir(), "absent.json")
	base := func(flags ...string) []string {
		return append([]string{"cost-estimate", "submit", "--workspace-id", estimateWorkspace, "--repository", "acme/infra",
			"--pull-request", "42", "--infracost-json", fixturePath("infracost-v2-diff.json")}, flags...)
	}
	cases := []struct {
		args []string
		want string
	}{
		{[]string{"cost-estimate"}, "cost-estimate needs a verb after it"},
		{[]string{"cost-estimate", "post"}, `unknown command`},
		{[]string{"cost-estimate", "submit"}, "missing --repository, --pull-request, --infracost-json"},
		{[]string{"cost-estimate", "apply", "--workspace-id", estimateWorkspace},
			"missing --repository, --pull-request, --terraform-plan-json, --terraform-state-json"},
		{base("--repository", " "), "missing --repository"},
		{base("--pull-request", "0"), `--pull-request takes a pull request number, not "0"`},
		{base("--pull-request", "4x"), `--pull-request takes a pull request number, not "4x"`},
		{base("--pull-request", "2147483648"), `--pull-request takes a pull request number, not "2147483648"`},
		{base("--url", "http://github.com/acme/infra/pull/42"), "--url must start with https://"},
		{base("--fail-above", "-1"), `--fail-above takes a non-negative amount such as 500 or 99.50, not "-1"`},
		{base("--fail-above", "1e3"), `not "1e3"`},
		{base("--fail-above", "5."), `not "5."`},
		{base("--terraform-state-json", "state.json"), "unknown flag --terraform-state-json"},
		{base("--token", "x"), "unknown flag --token"},
		{base("extra"), `unexpected argument "extra"`},
		{base("--output", "xml"), `--output takes json or table, not "xml"`},
		{applyArgs(fixturePath("terraform-apply-plan.json"), fixturePath("terraform-apply-state.json"), "--fail-above", "5"),
			"unknown flag --fail-above"},
		{applyArgs(fixturePath("terraform-apply-plan.json"), fixturePath("terraform-apply-state.json"), "--savings-findings"),
			"unknown flag --savings-findings"},
		{base("--infracost-json", missing), "--infracost-json: open " + missing},
		{base("--infracost-json", notJSON), "--infracost-json (" + notJSON + ") is not JSON"},
		{base("--infracost-json", notObject), "--infracost-json (" + notObject + ") is not a JSON object"},
		{base("--terraform-plan-json", notJSON), "--terraform-plan-json (" + notJSON + ") is not JSON"},
		{applyArgs(fixturePath("terraform-apply-plan.json"), notObject), "--terraform-state-json (" + notObject + ") is not a JSON object"},
		{applyArgs(missing, fixturePath("terraform-apply-state.json")), "--terraform-plan-json: open " + missing},
	}
	api := newEstimateAPI(t)
	api.Handle("GetMe", failing(http.StatusServiceUnavailable))
	for _, c := range cases {
		// Without a workspace too, which a run asks the API for.
		for _, args := range [][]string{c.args, withoutWorkspace(c.args)} {
			res := invoke(t, api.env, false, args...)
			if res.code != exitUsage || !strings.Contains(res.stderr, c.want) {
				t.Errorf("costnative %v: exit %d, stderr %q; want exit 2 naming %q", args, res.code, res.stderr, c.want)
			}
		}
	}
	if n := len(api.Requests()); n != 0 {
		t.Errorf("a refused command line sent %d requests", n)
	}
}

// With the workspace known from the variable, an outage hides no file of the wrong kind behind its exit status of 0.
func TestAnEstimateOfTheWrongDocumentFailsInAnOutageToo(t *testing.T) {
	api := newEstimateAPI(t)
	api.Handle("GetMe", failing(http.StatusServiceUnavailable))
	api.env["COSTNATIVE_WORKSPACE_ID"] = estimateWorkspace
	for want, args := range map[string][]string{
		"is not `terraform show -json`": applyArgs(fixturePath("infracost-v2-diff-usage.json"), fixturePath("terraform-apply-state.json")),
		"is not Infracost JSON":         submitArgs("--infracost-json", fixturePath("terraform-plan.json")),
	} {
		if res := invoke(t, api.env, false, withoutWorkspace(args)...); res.code != exitFailed || !strings.Contains(res.stderr, want) {
			t.Errorf("costnative %v: exit %d, stderr %q; want exit 1 naming %q", args[:2], res.code, res.stderr, want)
		}
	}
}

// The estimate is for the workspace every other command would take, and a flag a pipeline left blank is
// a mistake rather than a request for the default.
func TestAnEstimateIsForTheWorkspaceEveryCommandTakes(t *testing.T) {
	without := withoutWorkspace(submitArgs())
	for variable, want := range map[string]string{"": apitest.Workspace, apitest.OtherWorkspace: apitest.OtherWorkspace} {
		api := newEstimateAPI(t, proposed("12.5"))
		api.env["COSTNATIVE_WORKSPACE_ID"] = variable
		if res := invoke(t, api.env, false, without...); res.code != exitOK {
			t.Fatalf("exit %d: %s", res.code, res.stderr)
		}
		if sent := decoded[costnative.SubmitCostEstimateRequest](t, api.bodies(t, submitOperation)[0]); sent.WorkspaceID != want {
			t.Errorf("with the variable %q the estimate is for %q, want %s", variable, sent.WorkspaceID, want)
		}
	}
	api := newEstimateAPI(t)
	if res := invoke(t, api.env, false, append(without, "--"+flagWorkspaceID, " ")...); res.code != exitUsage || !strings.Contains(res.stderr, "missing --"+flagWorkspaceID) {
		t.Errorf("a blank flag: exit %d, stderr %q", res.code, res.stderr)
	}
}

// An apply the API finds no estimate for is no failure, so a variable left from another workspace would record
// nothing and pass.
func TestAnEstimateRefusesAVariableTheTokenDoesNotReach(t *testing.T) {
	api := newEstimateAPI(t)
	api.env["COSTNATIVE_API_TOKEN"], api.env["COSTNATIVE_WORKSPACE_ID"] = ciWorkspaceSecret, apitest.OtherWorkspace
	for _, args := range [][]string{submitArgs(), applyArgs(fixturePath("terraform-apply-plan.json"), fixturePath("terraform-apply-state.json"))} {
		want := "COSTNATIVE_WORKSPACE_ID names " + apitest.OtherWorkspace + ", and the API token \"assistant\" reaches only " + apitest.Workspace
		if res := invoke(t, api.env, false, withoutWorkspace(args)...); res.code != exitAccess || !strings.Contains(res.stderr, want) {
			t.Errorf("costnative %v: exit %d, stderr %q; want exit 3 naming %q", args[:2], res.code, res.stderr, want)
		}
	}
	for _, operation := range []string{submitOperation, applyOperation} {
		if sent := api.bodies(t, operation); len(sent) != 0 {
			t.Errorf("%s was sent %d times", operation, len(sent))
		}
	}
}

func TestEstimateSubmitCreatesThenUpdatesThePullRequestsEstimate(t *testing.T) {
	created := estimated(costnative.CostEstimateStatusProposed, "500.00000000", nil)
	api := newEstimateAPI(t, created, proposed("450.12345678"))

	first := invoke(t, api.env, false, submitArgs()...)
	if first.code != exitOK || !strings.Contains(first.stderr, "Posted the cost estimate "+estimateID+" for acme/infra#42: 4 resources, created.") {
		t.Fatalf("first submit: exit %d, stderr %q", first.code, first.stderr)
	}
	got := decoded[costnative.CostEstimate](t, []byte(first.stdout))
	if got.ID != estimateID || got.Status != costnative.CostEstimateStatusProposed || got.Planned.MonthlyChange != "500.00000000" {
		t.Errorf("first submit printed %s", first.stdout)
	}

	second := invoke(t, api.env, true, submitArgs()...)
	if second.code != exitOK || !strings.HasSuffix(second.stderr, "4 resources, updated.\n") {
		t.Fatalf("second submit: exit %d, stderr %q", second.code, second.stderr)
	}
	for _, want := range []string{"id:", estimateID, "planned.monthlyChange:", "450.12345678", "planned.unpricedResourceCount:"} {
		if !strings.Contains(second.stdout, want) {
			t.Errorf("the table on a terminal lacks %q:\n%s", want, second.stdout)
		}
	}

	want := actionGolden[costnative.SubmitCostEstimateRequest](t, "infracost-v2-diff-usage+terraform-plan.json", "")
	bodies := api.bodies(t, submitOperation)
	if len(bodies) != 2 {
		t.Fatalf("%d posts, want 2", len(bodies))
	}
	for _, body := range bodies {
		if posted := decoded[costnative.SubmitCostEstimateRequest](t, body); !reflect.DeepEqual(posted, want) {
			t.Errorf("posted %s\nwant the Action's golden estimate %+v", body, want)
		}
	}
}

// openItem is one open savings finding: what differs from the contract's sample of one.
type openItem struct{ title, resource, saving, currency string }

// newSavingsFindingsAPI is the estimate API for a token that may also view savings, answering one post with
// posted and each read of the savings queue with savings findings.
func newSavingsFindingsAPI(t *testing.T, posted answer, items ...openItem) *estimateAPI {
	t.Helper()
	api := estimateAPIOf(t, []costnative.APITokenCapability{costnative.APITokenCapabilitySubmitCostEstimates,
		costnative.APITokenCapabilityViewSavingsFindings}, posted)
	api.Answer(savingsFindingsOperation, func(answer map[string]any) {
		sample := answer["data"].([]any)[0].(map[string]any)
		listed := make([]any, 0, len(items))
		for n, f := range items {
			item := maps.Clone(sample)
			maps.Copy(item, map[string]any{"id": fmt.Sprintf("sav_%022d", n+1), "title": f.title, "resourceId": f.resource,
				"estimatedMonthlySaving": f.saving, "currency": f.currency})
			listed = append(listed, item)
		}
		answer["data"] = listed
	})
	return api
}

// submitted is what cost-estimate submit --savings-findings prints as JSON.
type submitted struct {
	costnative.CostEstimate
	SavingsFindings *[]costnative.SavingsFinding `json:"savingsFindings"`
}

func TestEstimateSubmitListsSavingsFindings(t *testing.T) {
	api := newSavingsFindingsAPI(t, proposed("500.00000000"),
		openItem{"Downsize web_app", "i-0d1e2f3a4b5c6d7e8", "120.50000000", "USD"},
		openItem{"Archive acme-data", "arn:aws:s3:::acme-data", "12.25000000", "EUR"})
	res := invoke(t, api.env, false, submitArgs("--savings-findings")...)
	if res.code != exitOK {
		t.Fatalf("exit %d, stderr %q", res.code, res.stderr)
	}
	got := decoded[submitted](t, []byte(res.stdout))
	if got.ID != estimateID || got.Planned.MonthlyChange != "500.00000000" {
		t.Errorf("the receipt is not printed beside the savings findings: %s", res.stdout)
	}
	if got.SavingsFindings == nil || len(*got.SavingsFindings) != 2 {
		t.Fatalf("printed %s, want two savings findings", res.stdout)
	}
	for i, want := range []openItem{
		{"Downsize web_app", "i-0d1e2f3a4b5c6d7e8", "120.50000000", "USD"},
		{"Archive acme-data", "arn:aws:s3:::acme-data", "12.25000000", "EUR"},
	} {
		f := (*got.SavingsFindings)[i]
		if f.Title != want.title || f.ResourceID == nil || *f.ResourceID != want.resource ||
			f.EstimatedMonthlySaving.String() != want.saving || f.Currency != want.currency {
			t.Errorf("savings finding %d is %+v, want %+v", i, f, want)
		}
	}
	wantQuery := url.Values{"workspaceId": {estimateWorkspace}, "costEstimateId": {estimateID}, "stages": {"toReview"},
		"sort": {"largestSaving"}, "limit": {"11"}}
	if query := api.Last(savingsFindingsOperation).Query; !reflect.DeepEqual(query, wantQuery) {
		t.Errorf("asked for %v, want %v", query, wantQuery)
	}
	if n := len(api.Requests()); n != 2 {
		t.Errorf("%d requests, want the post and the read", n)
	}
	if _, marked := api.Last(savingsFindingsOperation).Header[http.CanonicalHeaderKey(apitest.AgentHeader)]; marked {
		t.Errorf("the read carries %s", apitest.AgentHeader)
	}
	// The created function has no id yet, so three of the four resources can match.
	if !strings.HasSuffix(res.stderr, "4 resources, updated.\nChecked 3 of 4 resources against the open savings findings, by resource ID.\n") {
		t.Errorf("stderr %q does not say what was checked, or says more", res.stderr)
	}
}

// Without --savings-findings a submit prints the estimate alone and reads nothing, for a token that could read
// the savings findings too.
func TestEstimateSubmitWithoutSavingsFindingsReadsNone(t *testing.T) {
	const posted = "Posted the cost estimate " + estimateID + " for acme/infra#42: 4 resources, updated.\n"
	for _, c := range []struct {
		output string
		want   *regexp.Regexp
	}{
		{"json", regexp.MustCompile(`"monthlyChange": "500\.00000000"`)},
		{"table", regexp.MustCompile(`(?m)^planned\.monthlyChange: +500\.00000000$`)},
	} {
		api := newSavingsFindingsAPI(t, proposed("500.00000000"), openItem{"Downsize", "acme-data", "1.00000000", "USD"})
		res := invoke(t, api.env, false, submitArgs("--output", c.output)...)
		if res.code != exitOK || !c.want.MatchString(res.stdout) || strings.Contains(res.stdout, "savingsFindings") || res.stderr != posted {
			t.Errorf("%s: exit %d, stdout %q, stderr %q; want exit 0, the estimate alone and %q", c.output, res.code, res.stdout, res.stderr, posted)
		}
		if n := len(api.Requests()); n != 1 || api.Count(submitOperation) != 1 {
			t.Errorf("%s: %d requests, want the post alone", c.output, n)
		}
	}
}

func TestEstimateSubmitListsTenSavingsFindingsAndSaysThereAreMore(t *testing.T) {
	const more = "More savings findings are open on these resources: open Savings in Costnative for all of them.\n"
	for _, c := range []struct {
		answered, want int
		more           bool
	}{{0, 0, false}, {10, 10, false}, {11, 10, true}} {
		var items []openItem
		for n := range c.answered {
			items = append(items, openItem{fmt.Sprintf("Savings finding %d", n), "acme-data", "5.00000000", "USD"})
		}
		api := newSavingsFindingsAPI(t, proposed("500.00000000"), items...)
		res := invoke(t, api.env, false, submitArgs("--savings-findings")...)
		if res.code != exitOK {
			t.Fatalf("%d savings findings: exit %d, stderr %q", c.answered, res.code, res.stderr)
		}
		got := decoded[submitted](t, []byte(res.stdout))
		// An estimate with no savings finding prints an empty list, which a failed read, printing none, is told from.
		if got.SavingsFindings == nil || len(*got.SavingsFindings) != c.want {
			t.Fatalf("%d savings findings: printed %s, want %d", c.answered, res.stdout, c.want)
		}
		if c.want > 0 && (*got.SavingsFindings)[c.want-1].Title != fmt.Sprintf("Savings finding %d", c.want-1) {
			t.Errorf("%d savings findings: the last printed is %q", c.answered, (*got.SavingsFindings)[c.want-1].Title)
		}
		if strings.HasSuffix(res.stderr, more) != c.more {
			t.Errorf("%d savings findings: stderr %q; says there are more: want %t", c.answered, res.stderr, c.more)
		}
	}
}

func TestEstimateSubmitPrintsSavingsFindingsAsASecondTable(t *testing.T) {
	api := newSavingsFindingsAPI(t, proposed("500.00000000"),
		openItem{"Downsize\u001b[2J web_app", "i-0d1e2f3a4b5c6d7e8", "120.50000000", "USD"},
		openItem{"Archive", "acme-data", "12.25000000", "EUR"})
	res := invoke(t, api.env, true, submitArgs("--savings-findings")...)
	const want = `id                          title                      resourceId           estimatedMonthlySaving  currency
sav_0000000000000000000001  Downsize\u001b[2J web_app  i-0d1e2f3a4b5c6d7e8  120.50000000            USD
sav_0000000000000000000002  Archive                    acme-data            12.25000000             EUR
`
	estimate, items, separate := strings.Cut(res.stdout, "\n\nsavingsFindings:\n")
	if res.code != exitOK || !separate || !strings.Contains(estimate, estimateID) || items != want {
		t.Errorf("exit %d, stdout\n%s\nwant the estimate, then\n%s", res.code, res.stdout, want)
	}
}

// The estimate is posted before its savings findings are read, so a read that fails leaves the receipt, the
// exit status and --fail-above as they are without --savings-findings.
func TestEstimateSubmitWhoseSavingsFindingsCannotBeReadStillSucceeds(t *testing.T) {
	cases := []struct {
		name string
		api  func() *estimateAPI
		says string
	}{
		{"no right", func() *estimateAPI { return newEstimateAPI(t, proposed("500.00000000")) },
			"warning: the open savings findings are not listed: the token lacks the viewSavingsFindings capability, View savings in the console (API token lacks capability: viewSavingsFindings)\n"},
		{"a failed read", func() *estimateAPI {
			api := newSavingsFindingsAPI(t, proposed("500.00000000"))
			// The wait is longer than the command waits out, so the read is not sent again.
			api.Handle(savingsFindingsOperation, func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Retry-After", "30")
				apitest.Problem(w, http.StatusServiceUnavailable, "unavailable", "Try again later")
			})
			return api
		}, `warning: the open savings findings are not listed: {"status":503,"code":"unavailable"`},
	}
	for _, c := range cases {
		for _, run := range []struct {
			failAbove string
			want      int
		}{{"500", exitOK}, {"499", exitThreshold}} {
			api := c.api()
			res := invoke(t, api.env, false, submitArgs("--savings-findings", "--fail-above", run.failAbove)...)
			if res.code != run.want || !strings.Contains(res.stderr, c.says) || strings.Contains(res.stderr, "Checked ") {
				t.Errorf("%s, --fail-above %s: exit %d, stderr %q; want exit %d saying %q", c.name, run.failAbove, res.code, res.stderr, run.want, c.says)
			}
			if got := decoded[submitted](t, []byte(res.stdout)); got.ID != estimateID || got.SavingsFindings != nil {
				t.Errorf("%s, --fail-above %s: printed %s, want the receipt without savings findings", c.name, run.failAbove, res.stdout)
			}
			if n := len(api.Requests()); n != 2 {
				t.Errorf("%s, --fail-above %s: %d requests, want the post and one read", c.name, run.failAbove, n)
			}
		}
	}
}

// Without the estimate's id the read would carry no filter, and the answer would be the whole
// workspace's savings findings, printed as this change's.
func TestEstimateSubmitWhoseReceiptHasNoIDAsksForNoSavingsFindings(t *testing.T) {
	api := newSavingsFindingsAPI(t, broken(`{"status":"proposed"}`), openItem{"Someone else's volume", "vol-1", "5.00000000", "USD"})
	res := invoke(t, api.env, false, submitArgs("--savings-findings")...)
	if res.code != exitOK || !strings.Contains(res.stderr, "warning: the open savings findings are not listed: Costnative answered without the estimate's id\n") {
		t.Errorf("exit %d, stderr %q", res.code, res.stderr)
	}
	if n := len(api.Requests()); n != 1 || strings.Contains(res.stdout, "savingsFindings") {
		t.Errorf("%d requests, printed %s; want the post alone and no savings findings", n, res.stdout)
	}
}

func TestEstimateSubmitSavingsFindingsWithoutAPlanSaysNoneCanMatch(t *testing.T) {
	api := newSavingsFindingsAPI(t, proposed("500.00000000"))
	res := invoke(t, api.env, false, "cost-estimate", "submit", "--workspace-id", estimateWorkspace, "--repository", "acme/infra",
		"--pull-request", "42", "--infracost-json", fixturePath("infracost-v2-diff-usage.json"), "--savings-findings")
	if res.code != exitOK || !strings.Contains(res.stderr, "Checked 0 of 4 resources against the open savings findings, by resource ID.\n"+
		"warning: without --terraform-plan-json no resource carries an ID a savings finding can match\n") {
		t.Errorf("exit %d, stderr %q", res.code, res.stderr)
	}
}

func TestEstimateSubmitPostsNothingWhenNoPricedResourceChanges(t *testing.T) {
	for _, extra := range [][]string{nil, {"--savings-findings"}} {
		api := newEstimateAPI(t)
		res := invoke(t, api.env, false, append([]string{"cost-estimate", "submit", "--workspace-id", estimateWorkspace, "--repository", "acme/infra",
			"--pull-request", "42", "--infracost-json", fixturePath("infracost-v0.10-unchanged.json"), "--fail-above", "0"}, extra...)...)
		if res.code != exitOK || res.stdout != "" || !strings.Contains(res.stderr, "nothing to post") {
			t.Errorf("%v: exit %d, stdout %q, stderr %q; want exit 0, nothing printed and the reason", extra, res.code, res.stdout, res.stderr)
		}
		if n := len(api.Requests()); n != 0 {
			t.Errorf("%v: an unchanged diff sent %d requests", extra, n)
		}
	}
}

func TestEstimateFailAboveComparesExactAmounts(t *testing.T) {
	cases := []struct {
		change, limit string
		want          int
	}{
		{"500.00000000", "500", exitOK},
		{"500.00000001", "500", exitThreshold},
		{"500", "499.99999999", exitThreshold},
		{"0.1", "0.10", exitOK},
		{"-1200.50000000", "0", exitOK},
		{"12345678901234567890.00000002", "12345678901234567890.00000001", exitThreshold},
		{"12345678901234567890.00000001", "12345678901234567890.00000002", exitOK},
	}
	for _, c := range cases {
		api := newEstimateAPI(t, proposed(c.change))
		res := invoke(t, api.env, false, submitArgs("--fail-above", c.limit)...)
		if res.code != c.want {
			t.Errorf("change %s, --fail-above %s: exit %d, want %d; stderr %q", c.change, c.limit, res.code, c.want, res.stderr)
		}
		if !strings.Contains(res.stdout, `"monthlyChange": "`+c.change+`"`) {
			t.Errorf("change %s, --fail-above %s: the receipt is not printed: %q", c.change, c.limit, res.stdout)
		}
		wantNote := "is not above --fail-above, " + c.limit + " USD."
		if c.want == exitThreshold {
			wantNote = "costnative: the planned monthly change, " + c.change + " USD, is above --fail-above, " + c.limit + " USD"
		}
		if !strings.Contains(res.stderr, wantNote) {
			t.Errorf("change %s, --fail-above %s: stderr %q lacks %q", c.change, c.limit, res.stderr, wantNote)
		}
	}
}

func TestEstimateFailAboveIsNotAppliedWithoutPlannedTotals(t *testing.T) {
	api := newEstimateAPI(t, broken(`{"id":"`+estimateID+`","status":"proposed"}`))
	res := invoke(t, api.env, false, submitArgs("--fail-above", "0")...)
	if res.code != exitOK || !strings.Contains(res.stderr, "warning: --fail-above is not applied") || !strings.Contains(res.stdout, estimateID) {
		t.Errorf("a receipt without planned: exit %d, stdout %q, stderr %q; want exit 0, the receipt and a warning", res.code, res.stdout, res.stderr)
	}
}

func TestEstimateApplyPostsTheIdsTheStateGives(t *testing.T) {
	api := newEstimateAPI(t, estimated(costnative.CostEstimateStatusApplied, "500.00000000", "2026-12-03T09:30:00Z"))
	res := invoke(t, api.env, false, applyArgs(fixturePath("terraform-apply-plan.json"), fixturePath("terraform-apply-state.json"))...)
	if res.code != exitOK || !strings.Contains(res.stderr, "Recorded the apply of the cost estimate "+estimateID+" for acme/infra#42: 3 created") {
		t.Fatalf("exit %d, stderr %q", res.code, res.stderr)
	}
	if got := decoded[costnative.CostEstimate](t, []byte(res.stdout)); got.Status != costnative.CostEstimateStatusApplied {
		t.Errorf("printed %s", res.stdout)
	}
	want := actionGolden[costnative.ApplyCostEstimateRequest](t, "terraform-apply-plan.json", "body")
	bodies := api.bodies(t, applyOperation)
	if len(bodies) != 1 {
		t.Fatalf("%d applies, want 1", len(bodies))
	}
	if posted := decoded[costnative.ApplyCostEstimateRequest](t, bodies[0]); !reflect.DeepEqual(posted, want) {
		t.Errorf("posted %s\nwant the Action's golden apply %+v", bodies[0], want)
	}
}

func TestEstimateApplyWarnsOfAddressesTheStateHoldsNoIdFor(t *testing.T) {
	api := newEstimateAPI(t, estimated(costnative.CostEstimateStatusApplied, "500.00000000", "2026-12-03T09:30:00Z"))
	state := writeFile(t, "state.json", `{"format_version":"1.0","values":{"root_module":{}}}`)
	res := invoke(t, api.env, false, applyArgs(fixturePath("terraform-apply-plan.json"), state)...)
	if res.code != exitOK {
		t.Fatalf("exit %d, stderr %q", res.code, res.stderr)
	}
	for _, address := range []string{"aws_default_subnet.default", "aws_instance.ec2", "aws_volume_attachment.storage_attachment"} {
		if !strings.Contains(res.stderr, "warning: "+address+" is created or replaced by the plan, but the state holds no id for it; it is left out\n") {
			t.Errorf("no warning for %s: %q", address, res.stderr)
		}
	}
	if posted := decoded[costnative.ApplyCostEstimateRequest](t, api.bodies(t, applyOperation)[0]); posted.Resources != nil && len(*posted.Resources) != 0 {
		t.Errorf("posted resources without ids: %+v", *posted.Resources)
	}
}

func TestEstimateApplyWithNoEstimateHasNothingToApply(t *testing.T) {
	api := newEstimateAPI(t, refusal(http.StatusNotFound, "not_found", "No cost estimate matches the reference"))
	res := invoke(t, api.env, false, applyArgs(fixturePath("terraform-apply-plan.json"), fixturePath("terraform-apply-state.json"))...)
	if res.code != exitOK || res.stdout != "" ||
		!strings.Contains(res.stderr, "No cost estimate for acme/infra#42 in this workspace: nothing to apply (No cost estimate matches the reference).") {
		t.Errorf("exit %d, stdout %q, stderr %q", res.code, res.stdout, res.stderr)
	}
}

// A 404 whose code is not not_found says the API serves no such route, not that no estimate exists,
// so the apply went unrecorded and the run fails.
func TestEstimateApplyOnARouteTheAPIDoesNotServeFails(t *testing.T) {
	api := newEstimateAPI(t, refusal(http.StatusNotFound, "operation_not_found", "No operation matches the request"))
	res := invoke(t, api.env, false, applyArgs(fixturePath("terraform-apply-plan.json"), fixturePath("terraform-apply-state.json"))...)
	if res.code != exitFailed || res.stdout != "" || !strings.Contains(res.stderr, "operation_not_found") ||
		strings.Contains(res.stderr, "nothing to apply") {
		t.Errorf("exit %d, stdout %q, stderr %q; want exit %d and the API's operation_not_found", res.code, res.stdout, res.stderr, exitFailed)
	}
	if n := len(api.bodies(t, applyOperation)); n != 1 {
		t.Errorf("%d applies, want 1", n)
	}
}

func TestEstimateApplyRefusesMoreResourcesThanOneApplyTakes(t *testing.T) {
	var changes, resources []string
	for i := range maxAppliedResources + 1 {
		address := fmt.Sprintf("aws_eip.ip[%d]", i)
		changes = append(changes, `{"address":"`+address+`","mode":"managed","change":{"actions":["create"]}}`)
		resources = append(resources, fmt.Sprintf(`{"address":"%s","mode":"managed","values":{"id":"eipalloc-%d"}}`, address, i))
	}
	plan := writeFile(t, "plan.json", `{"format_version":"1.2","resource_changes":[`+strings.Join(changes, ",")+`]}`)
	state := writeFile(t, "state.json", `{"format_version":"1.0","values":{"root_module":{"resources":[`+strings.Join(resources, ",")+`]}}}`)
	api := newEstimateAPI(t)
	res := invoke(t, api.env, false, applyArgs(plan, state)...)
	if res.code != exitFailed || !strings.Contains(res.stderr, "the plan creates or replaces 2001 resources with ids, more than the 2000 one apply takes") {
		t.Errorf("exit %d, stderr %q", res.code, res.stderr)
	}
	if n := len(api.Requests()); n != 0 {
		t.Errorf("sent %d requests", n)
	}
}

// unanswered closes the connection without an answer.
func unanswered(w http.ResponseWriter, _ *http.Request) {
	conn, _, err := http.NewResponseController(w).Hijack()
	if err == nil {
		_ = conn.Close()
	}
}

// failing answers every attempt with status. The wait it asks for is longer than a call waits out, so the
// first attempt is the last.
func failing(status int) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Retry-After", "60")
		apitest.Problem(w, status, "unavailable", "Try again later")
	}
}

// The job that posts an estimate is often a required check, and apply runs once the infrastructure is
// changed, so an outage of Costnative is a warning unless the job asks to fail. A refusal is the
// customer's to repair and fails it either way.
func TestAnOutageFailsTheJobOnlyWhereItAsks(t *testing.T) {
	apply := applyArgs(fixturePath("terraform-apply-plan.json"), fixturePath("terraform-apply-state.json"))
	submit := submitArgs("--fail-above", "0", "--savings-findings")
	const (
		notPosted   = "warning: Costnative could not be reached, so the estimate was not posted and --fail-above was not applied: "
		notRecorded = "warning: Costnative could not be reached, so the apply was not recorded: "
	)
	for name, c := range map[string]struct {
		handler http.HandlerFunc
		outage  bool
		says    string
	}{
		"429":       {failing(http.StatusTooManyRequests), true, "429"},
		"500":       {failing(http.StatusInternalServerError), true, "500"},
		"503":       {failing(http.StatusServiceUnavailable), true, "503"},
		"no answer": {unanswered, true, "EOF"},
		"400":       {failing(http.StatusBadRequest), false, "400"},
		"403":       {failing(http.StatusForbidden), false, "403"},
		"409":       {failing(http.StatusConflict), false, "409"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			api := newEstimateAPI(t)
			api.Handle(submitOperation, c.handler)
			api.Handle(applyOperation, c.handler)
			for _, mode := range []struct {
				args []string
				says string
			}{{submit, notPosted}, {apply, notRecorded}} {
				res := invoke(t, api.env, false, mode.args...)
				if c.outage && (res.code != exitOK || !strings.HasPrefix(res.stderr, mode.says) || !strings.Contains(res.stderr, c.says)) {
					t.Errorf("%s: exit %d, stderr %q; want 0 and %q with %s", mode.args[1], res.code, res.stderr, mode.says, c.says)
				}
				if res.stdout != "" {
					t.Errorf("%s printed %q, though nothing was posted", mode.args[1], res.stdout)
				}
				strict := invoke(t, api.env, false, append(slices.Clone(mode.args), "--fail-on-outage")...)
				wantCode := exitFailed
				if c.says == "403" {
					wantCode = exitAccess
				}
				if strict.code != wantCode || !strings.Contains(strict.stderr, c.says) {
					t.Errorf("%s --fail-on-outage: exit %d, stderr %q; want %d with %s", mode.args[1], strict.code, strict.stderr, wantCode, c.says)
				}
				if !c.outage && res.code != strict.code {
					t.Errorf("%s: a refusal exits %d without --fail-on-outage and %d with it", mode.args[1], res.code, strict.code)
				}
			}
			if n := api.Count(savingsFindingsOperation); n != 0 {
				t.Errorf("read savings findings %d times for an estimate that was not posted", n)
			}
		})
	}
}

// A certificate the runner does not trust, as behind a proxy that inspects TLS, stays until the job's owner
// repairs it. Read as an outage it would pass every pull request with no estimate posted.
func TestAnUntrustedCertificateIsNoOutage(t *testing.T) {
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		t.Errorf("%s %s was sent over a certificate nobody trusts", r.Method, r.URL.Path)
	}))
	srv.Config.ErrorLog = log.New(io.Discard, "", 0)
	srv.StartTLS()
	t.Cleanup(srv.Close)
	env := map[string]string{"COSTNATIVE_API_TOKEN": tokenSecret, "COSTNATIVE_BASE_URL": srv.URL}
	submit := submitArgs("--fail-above", "0")
	apply := applyArgs(fixturePath("terraform-apply-plan.json"), fixturePath("terraform-apply-state.json"))
	for name, args := range map[string][]string{
		"submit":                  submit,
		"submit --fail-on-outage": append(slices.Clone(submit), "--fail-on-outage"),
		"apply":                   apply,
		"apply --fail-on-outage":  append(slices.Clone(apply), "--fail-on-outage"),
		"submit, no workspace":    withoutWorkspace(submit),
		"apply, no workspace":     withoutWorkspace(apply),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			res := invoke(t, env, false, args...)
			if res.code != exitFailed || !strings.Contains(res.stderr, "failed to verify certificate") ||
				strings.Contains(res.stderr, "could not be reached") {
				t.Errorf("exit %d, stderr %q; want %d, the certificate named and no word of an outage", res.code, res.stderr, exitFailed)
			}
			if res.stdout != "" {
				t.Errorf("printed %q, though nothing was posted", res.stdout)
			}
		})
	}
}

// A command line that names no workspace asks the API for it first, and an outage then is the same one.
func TestAnOutageBeforeTheWorkspaceIsKnownIsAWarningToo(t *testing.T) {
	withoutWorkspace := func(args []string) []string {
		at := slices.Index(args, "--"+flagWorkspaceID)
		return slices.Delete(slices.Clone(args), at, at+2)
	}
	api := newEstimateAPI(t)
	api.Handle("GetMe", failing(http.StatusServiceUnavailable))
	for want, args := range map[string][]string{
		"the estimate was not posted: ": withoutWorkspace(submitArgs()),
		"the apply was not recorded: ":  withoutWorkspace(applyArgs(fixturePath("terraform-apply-plan.json"), fixturePath("terraform-apply-state.json"))),
	} {
		if res := invoke(t, api.env, false, args...); res.code != exitOK || !strings.Contains(res.stderr, "could not be reached, so "+want) {
			t.Errorf("%s: exit %d, stderr %q; want 0 and %q", args[1], res.code, res.stderr, want)
		}
		if res := invoke(t, api.env, false, append(args, "--fail-on-outage")...); res.code != exitFailed {
			t.Errorf("%s --fail-on-outage: exit %d, want %d", args[1], res.code, exitFailed)
		}
	}
}

// A job that was cancelled reached nobody, which is no outage.
func TestAnInterruptedEstimateIsNoOutage(t *testing.T) {
	api := newEstimateAPI(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	var stdout, stderr bytes.Buffer
	code := run(ctx, &cli{args: submitArgs(), getenv: func(k string) string { return api.env[k] }, stdout: &stdout, stderr: &stderr})
	if code != exitFailed || strings.Contains(stderr.String(), "could not be reached") {
		t.Errorf("exit %d, stderr %q; want 1 and no word of an outage", code, stderr.String())
	}
}

func TestEstimateExitStatuses(t *testing.T) {
	conflict := refusal(http.StatusConflict, "conflict", "The estimate was applied on 2026-11-01 and can no longer be replaced")
	api := newEstimateAPI(t, conflict)
	cases := []struct {
		name string
		env  map[string]string
		args []string
		want int
		says string
	}{
		{"no token", map[string]string{}, submitArgs(), exitAccess, "COSTNATIVE_API_TOKEN is not set"},
		{"a base URL in clear", map[string]string{"COSTNATIVE_API_TOKEN": tokenSecret, "COSTNATIVE_BASE_URL": "http://api.example.com"},
			submitArgs(), exitAccess, "must use https"},
		{"a token the API refuses", map[string]string{"COSTNATIVE_API_TOKEN": "cfk_unknown", "COSTNATIVE_BASE_URL": api.env["COSTNATIVE_BASE_URL"]},
			submitArgs(), exitAccess, `"status":401`},
		{"a token without submitCostEstimates", map[string]string{"COSTNATIVE_API_TOKEN": readSecret, "COSTNATIVE_BASE_URL": api.env["COSTNATIVE_BASE_URL"]},
			applyArgs(fixturePath("terraform-apply-plan.json"), fixturePath("terraform-apply-state.json")), exitAccess, "lacks capability: submitCostEstimates"},
		{"a refused post", api.env, submitArgs(), exitFailed, "can no longer be replaced"},
		{"an Infracost project that failed", api.env, []string{"cost-estimate", "submit", "--workspace-id", estimateWorkspace,
			"--repository", "acme/infra", "--pull-request", "42", "--infracost-json", fixturePath("infracost-v0.10-project-error.json")},
			exitFailed, "failed in Infracost"},
		{"a state given as the plan", api.env, applyArgs(fixturePath("terraform-apply-state.json"), fixturePath("terraform-apply-state.json")),
			exitFailed, "is not `terraform show -json` of a saved plan"},
		{"a plan given as the state", api.env, applyArgs(fixturePath("terraform-apply-plan.json"), fixturePath("terraform-apply-plan.json")),
			exitFailed, "is not `terraform show -json` of the state"},
	}
	for _, c := range cases {
		res := invoke(t, c.env, false, c.args...)
		if res.code != c.want || !strings.Contains(res.stderr, c.says) {
			t.Errorf("%s: exit %d, stderr %q; want exit %d saying %q", c.name, res.code, res.stderr, c.want, c.says)
		}
		if strings.Contains(res.stderr+res.stdout, tokenSecret) {
			t.Errorf("%s: the token was printed", c.name)
		}
	}
}

func TestEstimateRequestsCarryNoAgentMarker(t *testing.T) {
	api := newEstimateAPI(t, proposed("1"), estimated(costnative.CostEstimateStatusApplied, "1", "2026-12-03T09:30:00Z"))
	if res := invoke(t, api.env, false, submitArgs()...); res.code != exitOK {
		t.Fatalf("submit: exit %d, %s", res.code, res.stderr)
	}
	if res := invoke(t, api.env, false, applyArgs(fixturePath("terraform-apply-plan.json"), fixturePath("terraform-apply-state.json"))...); res.code != exitOK {
		t.Fatalf("apply: exit %d, %s", res.code, res.stderr)
	}
	requests := api.Requests()
	if len(requests) != 2 {
		t.Fatalf("%d requests, want the submit and the apply", len(requests))
	}
	for _, r := range requests {
		if _, ok := r.Header[http.CanonicalHeaderKey(apitest.AgentHeader)]; ok {
			t.Errorf("%s carries %s: %q", r.Operation, apitest.AgentHeader, r.Header.Get(apitest.AgentHeader))
		}
	}
}
