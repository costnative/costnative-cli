package server

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// RowsMember is the member of a list's answer that holds its rows, as the API names it.
const RowsMember = "data"

const (
	// maxRowText is the most characters of one text a short row holds. A filter can be a megabyte long, and
	// one row past maxResultChars would leave the page with no size that fits.
	maxRowText = 500
	cutMark    = "…"
)

// list is a list tool's handler as a call. A page is cut to the rows an assistant's tool result holds
// and names the page and limit that continue it. A list that reads one object by its ID answers a page of
// short rows, the tool's columns, and that one object whole.
func list[In, Out any](h *handlers, handler func(ctx context.Context, in In) (Out, error)) call {
	c := tool(handler)
	c.add = func(s *mcp.Server, served *mcp.Tool, t toolDef) {
		mcp.AddTool(s, served, handle(func(ctx context.Context, in In) (any, error) {
			out, err := handler(ctx, in)
			if err != nil || h.fullPages {
				return out, err
			}
			return h.fitted(t, in, out)
		}, t.effect != reads))
	}
	return c
}

// fitted is out, the answer to in, as the assistant reads it.
func (h *handlers) fitted(t toolDef, in, out any) (any, error) {
	asked, err := membersOf(in)
	if err != nil {
		return nil, err
	}
	if _, one := asked[t.readsOne]; one {
		return out, nil
	}
	answer, err := membersOf(out)
	if err != nil {
		return nil, err
	}
	var rows []json.RawMessage
	if err := json.Unmarshal(answer[RowsMember], &rows); err != nil {
		return nil, fmt.Errorf("reading the rows of %s: %w", t.name, err)
	}
	if t.readsOne != "" {
		for i, row := range rows {
			if rows[i], err = shortRow(row, t.columns); err != nil {
				return nil, err
			}
		}
	}
	set := func(member string, value any) {
		if err == nil {
			answer[member], err = encoded(value)
		}
	}
	held := answer["nextPage"]
	// The widest paging a cut can add is measured with the rest, so naming the next page never passes the bound.
	set(RowsMember, []any{})
	set("nextPage", math.MaxInt32)
	set("nextLimit", pageSize)
	if err != nil {
		return nil, err
	}
	fits, err := rowsThatFit(h, rows, answer)
	if err != nil {
		return nil, err
	}
	delete(answer, "nextLimit")
	if answer["nextPage"] = held; held == nil {
		delete(answer, "nextPage")
	}
	if fits < len(rows) {
		page, limit, err := askedPage(asked, t.page.items())
		if err != nil {
			return nil, err
		}
		kept, nextPage, nextLimit := cutPage((page-1)*limit, fits)
		rows = rows[:kept]
		set("nextPage", nextPage)
		set("nextLimit", nextLimit)
	}
	set(RowsMember, rows)
	return answer, err
}

// askedPage is the page a list's call read and its size, where omitted is the size of one that names none.
func askedPage(asked map[string]json.RawMessage, omitted int) (page, limit int, err error) {
	for name, into := range map[string]*int{"page": &page, "limit": &limit} {
		if raw, given := asked[name]; given {
			if err := json.Unmarshal(raw, into); err != nil {
				return 0, 0, fmt.Errorf("reading %s: %w", name, err)
			}
		}
	}
	return pageOrFirst(page), pageLimit(limit, omitted, pageSize), nil
}

// cutPage is how many rows to keep of a page that starts after skipped rows and holds fits of its own,
// and the page and limit that start at the first row left out. The API counts pages in whole limits, so
// the next page starts there only when the rows before it are a multiple of its limit: of the limits
// from fits down to half of it, the one that keeps the most rows is taken.
func cutPage(skipped, fits int) (kept, nextPage, nextLimit int) {
	for limit := fits; limit > 0 && limit*2 >= fits; limit-- {
		if keeps := fits - (skipped+fits)%limit; keeps > kept {
			kept, nextLimit = keeps, limit
		}
	}
	return kept, (skipped+kept)/nextLimit + 1, nextLimit
}

// membersOf is v's JSON object by member.
func membersOf(v any) (map[string]json.RawMessage, error) {
	raw, err := encoded(v)
	if err != nil {
		return nil, err
	}
	var members map[string]json.RawMessage
	if err := json.Unmarshal(raw, &members); err != nil {
		return nil, fmt.Errorf("reading the answer's members: %w", err)
	}
	return members, nil
}

// shortRow is row's columns in their order, without those that hold nothing and with a long text cut. A
// column named member.inner is the inner one of a nested object, which keeps its place in the row.
func shortRow(row json.RawMessage, columns []string) (json.RawMessage, error) {
	members, err := membersOf(row)
	if err != nil {
		return nil, err
	}
	inner := map[string][]string{}
	for _, column := range columns {
		if member, of, nested := strings.Cut(column, "."); nested {
			inner[member] = append(inner[member], of)
		}
	}
	var b bytes.Buffer
	b.WriteByte('{')
	for _, column := range columns {
		column, _, nested := strings.Cut(column, ".")
		value := members[column]
		if nested && len(value) > 0 && value[0] == '{' {
			if value, err = shortRow(value, inner[column]); err != nil {
				return nil, err
			}
			delete(members, column) // its other columns are written with it
		}
		switch string(value) {
		case "", "null", `""`, "[]", "{}":
			continue
		}
		if value[0] == '"' {
			if value, err = cutText(value); err != nil {
				return nil, err
			}
		}
		if b.Len() > 1 {
			b.WriteByte(',')
		}
		fmt.Fprintf(&b, "%q:%s", column, value)
	}
	b.WriteByte('}')
	return b.Bytes(), nil
}

func cutText(value json.RawMessage) (json.RawMessage, error) {
	if len(value) <= maxRowText {
		return value, nil
	}
	var text string
	if err := json.Unmarshal(value, &text); err != nil {
		return nil, err
	}
	if utf8.RuneCountInString(text) <= maxRowText {
		return value, nil
	}
	return encoded(string([]rune(text)[:maxRowText]) + cutMark)
}
