package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/costnative/costnative-cli/internal/costnative"
	"github.com/costnative/costnative-cli/internal/docs"
)

var docsTools = []string{"search_docs", "get_doc_page"}

// docsOrigin is a TLS docs portal serving body as its llms-full.txt, recording the path of every
// request it is sent.
type docsOrigin struct {
	*httptest.Server
	mu    sync.Mutex
	body  string
	code  int
	paths []string
}

func newDocsOrigin(t *testing.T, body string) *docsOrigin {
	t.Helper()
	o := &docsOrigin{body: body, code: http.StatusOK}
	o.Server = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		o.mu.Lock()
		defer o.mu.Unlock()
		o.paths = append(o.paths, r.URL.RequestURI())
		if r.URL.Path != "/llms-full.txt" || o.code != http.StatusOK {
			w.WriteHeader(cmpCode(o.code, r.URL.Path))
			return
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = w.Write([]byte(o.body))
	}))
	t.Cleanup(o.Close)
	return o
}

func cmpCode(code int, path string) int {
	if path != "/llms-full.txt" {
		return http.StatusNotFound
	}
	return code
}

func (o *docsOrigin) requested() []string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return slices.Clone(o.paths)
}

func (o *docsOrigin) source() *docs.Source {
	return docs.NewSource(docs.Config{Origin: o.URL, Transport: o.Client().Transport})
}

// publishedDocs is the docs package's cut of the portal's published llms-full.txt.
func publishedDocs(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile("../docs/testdata/llms-full.txt")
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// docsSession serves a token with capabilities, its docs read from source. The docs tools call no API.
func docsSession(t *testing.T, source *docs.Source, opts Options, capabilities ...costnative.APITokenCapability) *mcp.ClientSession {
	t.Helper()
	opts.Version, opts.Docs = "test", source
	built, err := Build(nil, meOf(false, capabilities...), opts)
	if err != nil {
		t.Fatal(err)
	}
	return connected(t, built)
}

func searchResult(t *testing.T, cs *mcp.ClientSession, args map[string]any) SearchDocsResult {
	t.Helper()
	res := calls(t, cs, "search_docs", args)
	if res.IsError {
		t.Fatalf("search_docs %v: %s", args, textOf(res))
	}
	out := answered[SearchDocsResult](t, res)
	return out
}

func TestDocsToolsAreServedBesideTheGatedTools(t *testing.T) {
	o := newDocsOrigin(t, publishedDocs(t))
	cs := docsSession(t, o.source(), Options{}, costnative.APITokenCapabilityViewBudgets)
	// tools/list names tools in alphabetical order; ToolNames keeps the registry's, docs last.
	if got, want := toolsOf(t, cs), []string{"get_budget_grid", "get_doc_page", "get_skill", "list_budgets", "search_docs"}; !slices.Equal(got, want) {
		t.Fatalf("a token that may read budgets is served %v, want %v", got, want)
	}
	if got := ToolNames(&costnative.Me{Capabilities: []costnative.APITokenCapability{costnative.APITokenCapabilityViewBudgets}}); !slices.Equal(got, []string{"list_budgets", "get_budget_grid", "search_docs", "get_doc_page", "get_skill"}) {
		t.Errorf("ToolNames = %v", got)
	}

	// The docs alone are no Costnative server: a token no gated tool serves is refused, as before.
	for name, me := range map[string]*costnative.Me{
		"no capability":                   {TokenName: "narrow", Capabilities: []costnative.APITokenCapability{costnative.APITokenCapabilityViewAuditLog}},
		"writes the organization refuses": {TokenName: "writer", Capabilities: []costnative.APITokenCapability{costnative.APITokenCapabilityCreateBudget}},
	} {
		if _, err := Build(nil, me, Options{Version: "test", Docs: o.source()}); err == nil {
			t.Errorf("%s: Build served the docs tools alone", name)
		}
		if got := ToolNames(me); got != nil {
			t.Errorf("%s: ToolNames = %v, want none", name, got)
		}
	}
	if paths := o.requested(); len(paths) != 0 {
		t.Errorf("serving the tools fetched the docs: %v", paths)
	}

	instructions := cs.InitializeResult().Instructions
	if !strings.Contains(instructions, "search_docs and get_doc_page read Costnative's public documentation") {
		t.Errorf("the instructions do not name the docs tools: %q", instructions)
	}
}

func TestOnlyTheDocsAndSkillsToolsNeedNoCapability(t *testing.T) {
	var ungated []string
	for _, e := range Catalog() {
		if e.Capability == NoCapability {
			ungated = append(ungated, e.Name)
			if e.Writes {
				t.Errorf("%s needs no capability and writes", e.Name)
			}
		}
	}
	if want := ungatedTools(); !slices.Equal(ungated, want) {
		t.Fatalf("tools needing no capability %v, want exactly %v", ungated, want)
	}
	all := Catalog()
	var tail []string
	for _, e := range all[len(all)-len(ungated):] {
		tail = append(tail, e.Name)
	}
	if !slices.Equal(tail, ungated) {
		t.Errorf("the docs and skills tools are not registered last: %v", tail)
	}
}

func TestSearchDocsFindsTheSectionThatAnswers(t *testing.T) {
	o := newDocsOrigin(t, publishedDocs(t))
	cs := docsSession(t, o.source(), Options{}, everyCapability()...)

	got := searchResult(t, cs, map[string]any{"search": "how do I manage budgets with Terraform?"})
	if len(got.Results) == 0 || got.Results[0].URL != o.URL+"/developers/terraform#manage-objects" {
		t.Fatalf("results %+v, want /developers/terraform#manage-objects first", got.Results)
	}
	first := got.Results[0]
	if first.Title != "Terraform" || first.Heading != "Manage objects" || first.Excerpt == "" || len([]rune(first.Excerpt)) > 300 {
		t.Errorf("first result %+v", first)
	}
	if len(got.Results) > 5 {
		t.Errorf("%d results by default, want at most 5", len(got.Results))
	}

	de := searchResult(t, cs, map[string]any{"search": "Budgets mit Terraform verwalten", "language": "de", "limit": 2})
	if len(de.Results) != 2 {
		t.Fatalf("limit 2 returned %d", len(de.Results))
	}
	for _, r := range de.Results {
		if !strings.HasPrefix(r.URL, o.URL+"/de/") {
			t.Errorf("a German search returned %s", r.URL)
		}
	}

	if none := searchResult(t, cs, map[string]any{"search": "xylophone"}); none.Results == nil || len(none.Results) != 0 {
		t.Errorf("no match is %#v, want an empty list", none.Results)
	}

	for args, want := range map[string]string{
		`{"search":"?!"}`:                        "holds no word",
		`{"search":"terraform","language":"fr"}`: `language takes en or de, not "fr"`,
		`{"search":"terraform","limit":11}`:      "between 1 and 10",
	} {
		var a map[string]any
		_ = json.Unmarshal([]byte(args), &a)
		res := calls(t, cs, "search_docs", a)
		if !res.IsError || !strings.Contains(textOf(res), want) {
			t.Errorf("search_docs %s: IsError %v, %q; want %q", args, res.IsError, textOf(res), want)
		}
	}
	// One fetch served every call.
	if paths := o.requested(); !slices.Equal(paths, []string{"/llms-full.txt"}) {
		t.Errorf("the docs origin was asked %v", paths)
	}
}

func TestGetDocPageReadsOnlyTheDocsIndex(t *testing.T) {
	o := newDocsOrigin(t, publishedDocs(t))
	cs := docsSession(t, o.source(), Options{}, everyCapability()...)

	hit := searchResult(t, cs, map[string]any{"search": "how do I manage budgets with Terraform?"}).Results[0]
	res := calls(t, cs, "get_doc_page", map[string]any{"url": hit.URL})
	if res.IsError {
		t.Fatal(textOf(res))
	}
	page := answered[docs.Page](t, res)
	if page.URL != hit.URL || page.Title != "Terraform" || !strings.HasPrefix(page.Markdown, "## Manage objects\n") || page.IsTruncated {
		t.Errorf("page %s %q truncated %v, markdown %.60q", page.URL, page.Title, page.IsTruncated, page.Markdown)
	}
	if len(page.Sections) < 5 || !strings.HasPrefix(page.Sections[0].URL, o.URL+"/developers/terraform#") {
		t.Errorf("sections %+v", page.Sections)
	}

	whole := calls(t, cs, "get_doc_page", map[string]any{"url": "/de/developers/terraform.md"})
	if whole.IsError || !strings.Contains(textOf(whole), `"title":"Terraform"`) || !strings.Contains(textOf(whole), "Objekte verwalten") {
		t.Errorf("the German page by path: %s", textOf(whole))
	}

	// The provider's reference is read by its Registry address from the same index, never fetched.
	registry := docs.RegistryPrefix + "resources/budget"
	ref := calls(t, cs, "get_doc_page", map[string]any{"url": registry + "#schema"})
	if ref.IsError || !strings.Contains(textOf(ref), `"url":"`+registry+`#schema"`) || !strings.Contains(textOf(ref), "interval_count") {
		t.Errorf("the provider page by its Registry address: %.200s", textOf(ref))
	}

	for _, url := range []string{
		"https://registry.terraform.io/providers/hashicorp/aws/latest/docs/resources/s3_bucket",
		docs.RegistryPrefix + "resources/folder",
		"https://docs.costnative.com.evil.example/developers/terraform",
		"http://" + strings.TrimPrefix(o.URL, "https://") + "/developers/terraform",
		"https://169.254.169.254/latest/meta-data/",
		o.URL + "/llms-full.txt",
		o.URL + "/connect/openai.md",
	} {
		res := calls(t, cs, "get_doc_page", map[string]any{"url": url})
		if !res.IsError {
			t.Errorf("get_doc_page %s succeeded: %.80s", url, textOf(res))
		}
	}
	// Nothing the model passed was fetched: the origin saw only the one index request.
	if paths := o.requested(); !slices.Equal(paths, []string{"/llms-full.txt"}) {
		t.Errorf("the docs origin was asked %v", paths)
	}
}

// A call the docs and skills tools can never take is marked as one, and a page the index does not hold
// today is not: that is an answer, as an id the API does not know is.
func TestTheDocsToolsMarkACallThatCanNeverSucceed(t *testing.T) {
	cs := docsSession(t, newDocsOrigin(t, publishedDocs(t)).source(), Options{}, everyCapability()...)
	for _, c := range []struct {
		tool  string
		args  map[string]any
		wrong bool
	}{
		{"search_docs", map[string]any{"search": "?!"}, true},
		{"search_docs", map[string]any{"search": "terraform", "limit": docs.MaxLimit + 1}, true},
		{"get_doc_page", map[string]any{"url": " "}, true},
		{"get_doc_page", map[string]any{"url": "https://169.254.169.254/latest/meta-data/"}, true},
		{"get_doc_page", map[string]any{"url": "/no/such/page"}, false},
		{"get_doc_page", map[string]any{"url": "/developers/terraform#no-such-section"}, false},
		{"get_skill", map[string]any{"skill": "costnative-terraform", "file": "../SKILL.md"}, true},
	} {
		res := calls(t, cs, c.tool, c.args)
		if _, wrong := Refused(res); !res.IsError || wrong != c.wrong {
			t.Errorf("%s %v: error %t, marked %t, want %t: %s", c.tool, c.args, res.IsError, wrong, c.wrong, textOf(res))
		}
	}
}

// A page's answer is bounded like get_cost_report_data's, its two copies within an assistant's tool
// result limit, however much of its markdown JSON escapes.
func TestGetDocPageBoundsALongPage(t *testing.T) {
	escaped := strings.Repeat("<Callout type=\"note\">a & b</Callout>\n", 40)
	var md strings.Builder
	md.WriteString("# Long\n\nLede.\n")
	for i := range 60 {
		md.WriteString("\n## Part " + string(rune('A'+i%26)) + string(rune('a'+i/26)) + "\n\n" + escaped)
	}
	// Every quote and line end takes two characters in JSON, so a page cut to the default still encodes past
	// the bound and is cut again.
	quoted := "# Quoted\n\nLede.\n"
	for i := range 40 {
		quoted += fmt.Sprintf("\n## Part %d\n\n", i) + strings.Repeat("\"\"\n", 330)
	}
	body := publishedDocs(t) + "\n---\n\n## Document: Long\n\nA long page.\n\nURL: /long\n\n\n" + md.String() +
		"\n---\n\n## Document: Quoted\n\nA page of quotes.\n\nURL: /quoted\n\n\n" + quoted
	if md.Len() < 2*docs.DefaultPageBytes {
		t.Fatalf("the long page is %d bytes", md.Len())
	}
	o := newDocsOrigin(t, body)
	cs := docsSession(t, o.source(), Options{}, everyCapability()...)
	for _, url := range []string{"/de/connect/azure", "/long", "/quoted"} {
		res := calls(t, cs, "get_doc_page", map[string]any{"url": url})
		if res.IsError {
			t.Fatalf("%s: %s", url, textOf(res))
		}
		page := answered[docs.Page](t, res)
		size := len(textOf(res))
		if size > maxResultChars || !page.IsTruncated {
			t.Errorf("%s answers %d bytes, truncated %v; want within %d and cut", url, size, page.IsTruncated, maxResultChars)
		}
		if !strings.HasPrefix(page.Markdown, "# ") || len(page.Markdown) < docs.DefaultPageBytes/4 {
			t.Errorf("%s kept %d bytes of markdown", url, len(page.Markdown))
		}
	}
}

func TestDocsToolsReportAnUnreadableIndexAsAToolError(t *testing.T) {
	for name, tc := range map[string]struct {
		body string
		code int
		want string
	}{
		"404":       {code: http.StatusNotFound, want: "answered 404 Not Found"},
		"malformed": {body: "<!doctype html><title>Sign in</title>", code: http.StatusOK, want: "is malformed"},
	} {
		t.Run(name, func(t *testing.T) {
			o := newDocsOrigin(t, tc.body)
			o.code = tc.code
			cs := docsSession(t, o.source(), Options{}, everyCapability()...)
			for tool, args := range map[string]map[string]any{"search_docs": {"search": "terraform"}, "get_doc_page": {"url": "/developers/terraform"}} {
				res := calls(t, cs, tool, args)
				if !res.IsError || !strings.Contains(textOf(res), tc.want) || !strings.Contains(textOf(res), o.URL) || !strings.Contains(textOf(res), "try again") {
					t.Errorf("%s: IsError %v, %q; want a retryable error naming %s and %q", tool, res.IsError, textOf(res), o.URL, tc.want)
				}
				if res.StructuredContent != nil {
					t.Errorf("%s: a failed call carried structured content", tool)
				}
			}
			// The calls fetched once; the failure is retried a minute later, not on every call.
			if got := o.requested(); len(got) != 1 {
				t.Errorf("the docs origin was asked %v", got)
			}
		})
	}
}

// The hosted server answers a failure to reach the Public API with one generic error, so a docs
// failure must not read as one: the caller would be told the API is down.
func TestBuildHostedTellsACallerTheDocsWereUnreachable(t *testing.T) {
	o := newDocsOrigin(t, publishedDocs(t))
	o.Close()
	cs := docsSession(t, o.source(), Options{Hosted: true}, everyCapability()...)
	res := calls(t, cs, "search_docs", map[string]any{"search": "terraform"})
	if !res.IsError || textOf(res) == errAPIUnreachable.Error() || !strings.Contains(textOf(res), "Costnative's docs at "+o.URL+" could not be read") {
		t.Fatalf("hosted: IsError %v, %q; want the docs named as unreachable", res.IsError, textOf(res))
	}
	res = calls(t, cs, "get_doc_page", map[string]any{"url": "%zz"})
	if !res.IsError || textOf(res) == errAPIUnreachable.Error() {
		t.Errorf("hosted: a URL that does not parse reads %q", textOf(res))
	}
}
