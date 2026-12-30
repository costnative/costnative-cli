package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/costnative/costnative-cli/internal/costnative"
	"github.com/costnative/costnative-cli/internal/docs"
)

// maxResultChars is the most characters a tool's answer may hold: Claude Code writes a longer one to a
// file instead of showing it to the model.
const maxResultChars = 48_000

// Items a list tool returns in one call that names no limit. A list whose rows can pass 480 characters
// returns longItems and every other one shortItems, so that few pages have to be cut to maxResultChars.
const (
	pageSize   = 100 // the largest page the API serves of a list
	shortItems = pageSize
	longItems  = 38
)

type handlers struct {
	client    *costnative.Client
	me        *costnative.Me
	writes    string       // writesNote for the token
	docs      *docs.Source // the process's shared one when nil
	fullPages bool         // Options.FullPages
}

// can reports whether the token carries capability.
func can(me *costnative.Me, capability costnative.APITokenCapability) bool {
	return slices.Contains(me.Capabilities, capability)
}

// itemsPerPage is the page a list tool reads when its call names no limit, where fits is how many of
// its items an assistant's tool result holds.
func (h *handlers) itemsPerPage(fits int) int {
	if h.fullPages {
		return pageSize
	}
	return fits
}

// pageLimit is the page a call that takes a limit reads: the size it asked for, at most the largest
// the API serves, or omitted when it named none.
func pageLimit(asked, omitted, largest int) int {
	if asked <= 0 {
		return omitted
	}
	return min(asked, largest)
}

var errWorkspaceRequired = refusal("workspace_id is required with an organization token; list_workspaces names the workspaces")

// workspaceRequired asks for the workspace and names the one the API uses when none is named. It is no
// fallback here: an assistant would present one workspace's figures as the answer.
func (h *handlers) workspaceRequired() error {
	if h.me.DefaultWorkspaceID == nil {
		return errWorkspaceRequired
	}
	return refusef("workspace_id is required with an organization token; the default is %s (list_workspaces names the others)", *h.me.DefaultWorkspaceID)
}

// workspace is the workspace a workspace-scoped tool reads: the one asked for, else the token's.
func (h *handlers) workspace(asked string) (string, error) {
	if asked != "" {
		return asked, nil
	}
	if h.me.WorkspaceID != nil {
		return *h.me.WorkspaceID, nil
	}
	return "", h.workspaceRequired()
}

// Page is one page of a listing. NextPage is the page to ask for next, absent on the last, and NextLimit
// the limit to ask for it with, on a page that was cut to the rows that fit (fitted).
type Page[T any] struct {
	Data      []T `json:"data"`
	NextPage  int `json:"nextPage,omitempty"`
	NextLimit int `json:"nextLimit,omitempty"`
}

// listed is the page a list read answered.
func listed[T any](resp *costnative.Page[T], err error) (Page[T], error) {
	if err != nil {
		return Page[T]{}, err
	}
	next, err := nextPage(resp.Links)
	return Page[T]{Data: orEmpty(resp.Data), NextPage: next}, err
}

// one is the page of a list that holds the one object read by its id.
func one[T any](object *T, err error) (Page[T], error) {
	if err != nil {
		return Page[T]{}, err
	}
	return Page[T]{Data: []T{*object}}, nil
}

// paged is p with each item as f makes it.
func paged[T, U any](p Page[T], err error, f func(T) U) (Page[U], error) {
	if err != nil {
		return Page[U]{}, err
	}
	return Page[U]{Data: mapped(p.Data, f), NextPage: p.NextPage}, nil
}

// nextPage is the page the list's next link asks for, or 0 on the last.
func nextPage(links costnative.Links) (int, error) {
	if !links.HasNextPage() {
		return 0, nil
	}
	next, err := url.Parse(links.Next)
	if err != nil {
		return 0, fmt.Errorf("the list's next link is no address: %w", err)
	}
	page, err := strconv.Atoi(next.Query().Get("page"))
	if err != nil {
		return 0, fmt.Errorf("the list's next link names no page: %w", err)
	}
	return page, nil
}

func mapped[T, U any](items []T, f func(T) U) []U {
	out := make([]U, 0, len(items))
	for _, item := range items {
		out = append(out, f(item))
	}
	return out
}

func orEmpty[T any](items []T) []T {
	if items == nil {
		return []T{}
	}
	return items
}

// pageOrFirst is the page asked for, or the first when none was.
func pageOrFirst(page int) int {
	return max(page, 1)
}

// ListInput are the arguments of a list with no filter of its own.
type ListInput struct {
	PageArg
	LimitArg
}

// encoded is v as a tool answers it: compact JSON with the characters <, > and & as they are, which the
// encoder would otherwise write as six each, and those nobody sees as escapes.
func encoded(v any) ([]byte, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return []byte(Visible(strings.TrimRight(b.String(), "\n"), "")), nil
}

// rowsThatFit is how many of rows, from the first, encode within maxResultChars beside the rest of the
// answer, at least one. A command line's answer has no bound.
func rowsThatFit[T any](h *handlers, rows []T, rest any) (int, error) {
	if h.fullPages {
		return len(rows), nil
	}
	b, err := encoded(rest)
	if err != nil {
		return 0, err
	}
	size := len(b)
	for i, row := range rows {
		b, err := encoded(row)
		if err != nil {
			return 0, err
		}
		size += len(b) + 1
		if size > maxResultChars && i > 0 {
			return i, nil
		}
	}
	return len(rows), nil
}

// The write tools create and change Costnative objects. None deletes one, and none takes an input
// whose omission removes something: an update sends only the fields the call names, clear names what it
// takes away, and where the API replaces a whole list (a budget's thresholds, a cost alert's channels)
// the tool reads the object first and sends back what it holds with what the call adds, under If-Match,
// so a change made in between fails the call rather than being overwritten.

// optional is v as an optional field: nil when the call left it out.
func optional[T ~string](v T) *T {
	if v == "" {
		return nil
	}
	return &v
}

// optionalText is v as an optional field of plain text.
func optionalText[T ~string](v T) *string {
	return optional(string(v))
}

// optionalDecimal is s as an optional amount: nil when the call left it out.
func optionalDecimal(s string) *costnative.Decimal {
	return optional(costnative.Decimal(s))
}

// optionalInt is n as an optional field: nil when the call left it out.
func optionalInt[T ~int](n T) *int {
	if n == 0 {
		return nil
	}
	return costnative.Ptr(int(n))
}

// optionalList is items as an optional field: nil when the call left it out.
func optionalList[T any](items []T) *[]T {
	if items == nil {
		return nil
	}
	return &items
}

// flagged is on as an optional field: nil unless the call set it.
func flagged(on bool) *bool {
	if !on {
		return nil
	}
	return &on
}

// setOrKeep is v as a field of an update: left out when the call named no value.
func setOrKeep[T ~string](v T) costnative.Nullable[T] {
	if v == "" {
		return costnative.Nullable[T]{}
	}
	return costnative.Value(v)
}

// listOrKeep is items as a field of an update: left out when the call named none.
func listOrKeep[T any](items []T) costnative.Nullable[[]T] {
	if items == nil {
		return costnative.Nullable[[]T]{}
	}
	return costnative.Value(items)
}

// setClearOrKeep is value as a field of an update that clear can take away, refused when the call both
// names the argument and clears it.
func setClearOrKeep[T, C ~string](value T, clears []C, field C) (costnative.Nullable[T], error) {
	switch cleared := slices.Contains(clears, field); {
	case cleared && value != "":
		return costnative.Nullable[T]{}, errSetAndCleared(string(field))
	case cleared:
		return costnative.Null[T](), nil
	default:
		return setOrKeep(value), nil
	}
}

// setClearOrKeepList is setClearOrKeep for a list, which the API empties rather than taking null.
func setClearOrKeepList[T any, C ~string](items []T, clears []C, field C) (*[]T, error) {
	switch cleared := slices.Contains(clears, field); {
	case cleared && items != nil:
		return nil, errSetAndCleared(string(field))
	case cleared:
		return &[]T{}, nil
	default:
		return optionalList(items), nil
	}
}

// setClearOrNull is setClearOrKeepList for a list the API takes null for.
func setClearOrNull[T any, C ~string](items []T, clears []C, field C) (costnative.Nullable[[]T], error) {
	switch cleared := slices.Contains(clears, field); {
	case cleared && items != nil:
		return costnative.Nullable[[]T]{}, errSetAndCleared(string(field))
	case cleared:
		return costnative.Null[[]T](), nil
	default:
		return listOrKeep(items), nil
	}
}

func errSetAndCleared(argument string) error {
	return refusef("%s has a new value and is named in clear, which takes it away: send one of the two", argument)
}

var errNothingToChange = refusal("name at least one field to change; every field left out keeps its value")

// withoutRepeats appends to held each item of add it does not yet hold, in add's order, and returns
// it. It tracks what is held in a set, so its cost is linear in both lists: the hosted server merges
// whatever a 1 MiB body names, and scanning held for each item is quadratic, which holds a core the
// container shares with every organization for seconds on such a list.
func withoutRepeats[T comparable](held, add []T) []T {
	seen := make(map[T]struct{}, len(held)+len(add))
	for _, v := range held {
		seen[v] = struct{}{}
	}
	for _, v := range add {
		if _, ok := seen[v]; !ok {
			seen[v] = struct{}{}
			held = append(held, v)
		}
	}
	return held
}

// Changed is what a write that answers with no object did.
type Changed struct {
	ID     string `json:"id"`
	Status string `json:"status"`
}
