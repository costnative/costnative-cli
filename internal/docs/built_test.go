package docs

import (
	"os"
	"slices"
	"strings"
	"testing"
)

// builtDocsEnv names the llms-full.txt of a docs build. The docs gate sets it
// (docs/scripts/check-search.mjs); elsewhere there is no build to read.
const builtDocsEnv = "COSTNATIVE_BUILT_LLMS_FULL"

// The cut in testdata holds a few pages, so a page that outranks the right one in the whole
// documentation shows only here. Each question is answered within its first hits by a page that
// answers it.
func TestSearchAnswersFromTheBuiltDocs(t *testing.T) {
	path := os.Getenv(builtDocsEnv)
	if path == "" {
		t.Skip(builtDocsEnv + " is not set")
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	docs, err := Parse(string(b))
	if err != nil {
		t.Fatal(err)
	}
	ix := NewIndex(Origin, docs)
	budget := RegistryPrefix + "resources/budget"
	for _, tc := range []struct {
		query, language string
		within          int
		want            []string // any of these pages, or of these sections where one names its anchor
	}{
		{"which arguments does costnative_budget take", "", 5, []string{budget}},
		{"costnative_budget interval_count", "en", 5, []string{budget}},
		{"Wofür steht interval_count bei costnative_budget", "de", 5, []string{budget}},
		{"costnative_workspace data source", "de", 5, []string{RegistryPrefix + "data-sources/workspace"}},
		{"budget alerts terraform", "en", 5, []string{Origin + "/developers/terraform", Origin + "/guides/cost-controls-for-a-new-account#5-keep-the-controls-as-code"}},
		{"budget alerts terraform", "de", 5, []string{Origin + "/de/developers/terraform", Origin + "/de/guides/cost-controls-for-a-new-account#5-die-kontrollen-als-code-halten"}},
		{"how do I manage budgets with Terraform?", "", 5, []string{Origin + "/developers/terraform", Origin + "/guides/cost-ownership-as-code#5-put-a-budget-on-the-team"}},
		{"Budgets mit Terraform verwalten", "de", 5, []string{Origin + "/de/developers/terraform", Origin + "/de/guides/cost-ownership-as-code#5-dem-team-ein-budget-geben"}},
		{"Cost Management Reader role", "en", 5, []string{Origin + "/connect/azure"}},
	} {
		hits := search(t, ix, tc.query, tc.language, tc.within)
		var urls []string
		found := false
		for _, h := range hits {
			urls = append(urls, h.URL)
			page, _, _ := strings.Cut(h.URL, "#")
			found = found || slices.Contains(tc.want, page) || slices.Contains(tc.want, h.URL)
		}
		if !found {
			t.Errorf("%q in %q: none of %v is among the first %d hits:\n  %s", tc.query, tc.language, tc.want, tc.within, strings.Join(urls, "\n  "))
		}
	}
}
