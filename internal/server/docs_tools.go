package server

import (
	"context"

	"github.com/costnative/costnative-cli/internal/costnative"
	"github.com/costnative/costnative-cli/internal/docs"
)

// NoCapability gates a tool that calls no Public API: it reads Costnative's public documentation or
// the skills built into the binary, so a token's capabilities widen nothing it returns. Such a tool is
// served beside the gated ones to every token served at least one, and never on its own.
const NoCapability costnative.APITokenCapability = ""

// docsText ends a docs tool's description with what it reads and what it sends.
func docsText(description string) string {
	return description + " Needs no capability: it reads Costnative's public documentation at " + docs.Origin +
		", which is sent no query, token or cost data."
}

type SearchDocsInput struct {
	Search   string                     `json:"search" jsonschema:"what to look for, in the product's words: \"budget alerts terraform\", \"connect azure\", \"Kostenstelle\""`
	Language costnative.MessageLanguage `json:"language,omitempty" jsonschema:"the docs' language; en when omitted"`
	Limit    int                        `json:"limit,omitempty" jsonschema:"sections to return: 5 when omitted, at most 10"`
}

// SearchDocsResult is the sections that match a query best, best first.
type SearchDocsResult struct {
	Results []docs.Hit `json:"results"`
}

type GetDocPageInput struct {
	URL string `json:"url" jsonschema:"the page or section as search_docs returns it, such as https://docs.costnative.com/developers/terraform#manage-objects, or its path, such as /de/connect/azure; a #section reads only that section"`
}

// docsIndex is the docs index the handlers read.
func (h *handlers) docsIndex(ctx context.Context) (*docs.Index, error) {
	source := h.docs
	if source == nil {
		source = docs.Shared()
	}
	return source.Index(ctx)
}

func (h *handlers) searchDocs(ctx context.Context, in SearchDocsInput) (SearchDocsResult, error) {
	ix, err := h.docsIndex(ctx)
	if err != nil {
		return SearchDocsResult{}, err
	}
	hits, err := ix.Search(in.Search, string(in.Language), in.Limit)
	if err != nil {
		return SearchDocsResult{}, err
	}
	return SearchDocsResult{Results: hits}, nil
}

// getDocPage reads a page, cut so that its answer encodes within maxResultChars: a page's markdown
// escapes to more than its bytes, and its section list comes on top.
func (h *handlers) getDocPage(ctx context.Context, in GetDocPageInput) (*docs.Page, error) {
	ix, err := h.docsIndex(ctx)
	if err != nil {
		return nil, err
	}
	limit := docs.DefaultPageBytes
	for {
		page, err := ix.Page(in.URL, limit)
		if err != nil {
			return nil, err
		}
		b, err := encoded(page)
		if err != nil {
			return nil, err
		}
		over := len(b) - maxResultChars
		if over <= 0 || limit == 0 {
			return page, nil
		}
		limit = max(0, limit-over)
	}
}

// docsTools are the tools over the documentation.
func (h *handlers) docsTools() []toolDef {
	return []toolDef{
		{
			name: "search_docs", title: "Search Costnative docs", command: "docs search", summary: "Search Costnative's documentation",
			capability: NoCapability, ends: docsText,
			description: "Search Costnative's documentation for how to set up and use Costnative: connecting AWS, Azure, Google Cloud and Kubernetes, the Terraform provider and its reference of every resource and data source, the Public API, cost reports, budgets, alerts and the rest. Returns the sections that match best, at most two of a page, each with its page title, heading, URL and an excerpt; get_doc_page reads one. The search matches words, not meaning: ask in the product's words (budget, cost report, connection), and try other words when nothing fits. Cite the URL in an answer. Pages may be up to an hour older than the site.",
			example:     args{"search": "how do I manage budgets with Terraform?"},
			call:        tool(h.searchDocs),
		},
		{
			name: "get_doc_page", title: "Read a Costnative docs page", command: "docs read", summary: "Read a page of Costnative's documentation",
			capability: NoCapability, ends: docsText,
			description: "Read a page of Costnative's documentation as markdown, by the URL search_docs returns or the page's path; a URL with a #section reads only that section. Lists every section of the page with its URL. A long page is cut at a section and says isTruncated, and a section's URL reads the rest. Reads only the listed pages of the docs site and the provider reference pages by their Terraform Registry URL, all from the one file it holds, and fetches no URL it is given.",
			example:     args{"url": "/planning/budgets"},
			call:        tool(h.getDocPage),
		},
	}
}
