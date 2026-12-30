package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"github.com/costnative/costnative-cli/internal/costnative"
)

// consoleLink is where the console opens a workspace's object at path. The console opens the workspace
// ws names, as the links in delivered reports do.
func (h *handlers) consoleLink(path, id, ws string) string {
	return h.me.ConsoleURL + path + url.PathEscape(id) + "?ws=" + url.QueryEscape(ws)
}

// consoleGrouping is a grouping slot as the console's report address spells it.
type consoleGrouping struct {
	Dimension string  `json:"dimension"`
	Key       *string `json:"key"`
}

// draftLink is the console's new report page holding def as its unsaved draft, or empty for an
// hourly one, which the console does not draw. The parameters are the console report page's own (its reportSearchSchema,
// beside the console's report draft), whose router reads every value that
// parses as JSON as JSON, so such a string goes quoted, and whose enums start with a capital; a
// filter goes as its JSON document, which the console reads where CQL it does not.
// TestThePreviewLinkIsTheGolden pins the address and the console's report-draft test parses it back.
func (h *handlers) draftLink(ctx context.Context, ws string, def PreviewCostReportInput) (string, error) {
	if def.Granularity == costnative.GranularityHour {
		return "", nil
	}
	q := url.Values{"ws": {ws}}
	interval := string(def.DateRange)
	if interval == "" && (def.StartDate != "" || def.EndDate != "") {
		interval = string(costnative.DateRangeCustom)
	}
	for key, value := range map[string]string{
		"interval": capitalized(interval), "from": string(def.StartDate), "to": string(def.EndDate), "granularity": capitalized(string(def.Granularity)),
		"chartType": capitalized(string(def.ChartType)), "measure": string(def.Measure), "amount": string(def.CostBasis),
		"unitCostMetric": def.UnitCostBusinessMetricID, "scope": def.SavedFilterID, "sharedCost": string(def.SharedCostDisplay),
	} {
		setSearch(q, key, value)
	}
	for key, flag := range map[string]*bool{
		"includeCredits": def.IncludeCredits, "includeRefunds": def.IncludeRefunds, "includeTax": def.IncludeTax,
		"includeEstimates": def.ShowEstimates, "forecast": def.ShowForecast,
	} {
		if flag != nil {
			q.Set(key, strconv.FormatBool(*flag))
		}
	}
	if def.ComparisonMode != "" {
		compares := costnative.ComparisonMode(def.ComparisonMode) != costnative.ComparisonModeNone
		q.Set("compare", strconv.FormatBool(compares))
		if compares {
			setSearch(q, "comparisonMode", string(def.ComparisonMode))
		}
	}
	if def.GroupBy != nil {
		slots := []consoleGrouping{}
		for _, g := range mapped(def.GroupBy, grouping) {
			slots = append(slots, consoleGrouping{Dimension: capitalized(string(g.Dimension)), Key: g.Key})
		}
		b, err := json.Marshal(slots)
		if err != nil {
			return "", err
		}
		q.Set("groupBy", string(b))
	}
	if def.Filter != "" {
		document := def.Filter
		if !json.Valid([]byte(document)) {
			translation, err := h.client.TranslateCostFilter(ctx, costnative.TranslateCostFilterRequest{Filter: &def.Filter})
			if err != nil {
				return "", err
			}
			document = text(translation.Filter)
		}
		document, err := consoleFilter(document)
		if err != nil {
			return "", err
		}
		setSearch(q, "filter", document)
	}
	return h.me.ConsoleURL + "/cost-reports/new?" + q.Encode(), nil
}

// consoleFilter is a cost filter document as the console spells it: the fields and operators the API
// writes in camelCase start with a capital there, and the console drops a filter it cannot read.
func consoleFilter(document string) (string, error) {
	if document == "" {
		return "", nil
	}
	type clause struct {
		Field    string   `json:"field"`
		Operator string   `json:"operator"`
		Values   []string `json:"values"`
		TagKey   string   `json:"tagKey,omitempty"`
	}
	spell := func(group []clause) {
		for i := range group {
			group[i].Field, group[i].Operator = capitalized(group[i].Field), capitalized(group[i].Operator)
		}
	}
	var single []clause
	if err := json.Unmarshal([]byte(document), &single); err == nil {
		spell(single)
		b, err := json.Marshal(single)
		return string(b), err
	}
	var several struct {
		AnyOf [][]clause `json:"anyOf"`
	}
	if err := json.Unmarshal([]byte(document), &several); err != nil {
		return "", fmt.Errorf("reading the filter for the console's link: %w", err)
	}
	for _, group := range several.AnyOf {
		spell(group)
	}
	b, err := json.Marshal(several)
	return string(b), err
}

// setSearch sets a console address parameter to value, quoted when the console would read it as JSON.
func setSearch(q url.Values, key, value string) {
	if value == "" {
		return
	}
	if json.Valid([]byte(value)) {
		quoted, err := json.Marshal(value)
		if err == nil {
			value = string(quoted)
		}
	}
	q.Set(key, value)
}

// capitalized is an API enum value as the console spells it: lastMonth is LastMonth.
func capitalized(s string) string {
	if s == "" {
		return ""
	}
	return strings.ToUpper(s[:1]) + s[1:]
}
