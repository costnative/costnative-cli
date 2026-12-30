package server

import (
	"context"
	"math/big"
	"slices"
	"strconv"

	"github.com/costnative/costnative-cli/internal/costnative"
)

// costChangesTools are the tools over what moved a cost.
func (h *handlers) costChangesTools() []toolDef {
	return []toolDef{
		{
			name: "get_cost_change", title: "Get cost change", command: "cost get-change", summary: "Explain why a month's cost moved",
			capability: costnative.APITokenCapabilityViewCosts, needsChangeInvestigation: true,
			description: "Why a month's cost moved, in each billing currency, against as many days before it, by the one thing group_by names, largest first; components and otherChange add up to it. Each is split into usage, rate, mix and the part that cannot be split. It counts billed or effective cost, as costBasis names, and effective under a report default of list or contracted.",
			example:     args{"month": exampleMonth},
			call:        tool(h.getCostChange),
		},
		{
			name: "get_cost_change_tree", title: "Get cost change tree", command: "cost get-change-tree", summary: "Break a change in cost down into risers and fallers",
			capability: costnative.APITokenCapabilityViewCosts, needsChangeInvestigation: true,
			alsoNeeds:   ". A saved report needs viewCostReports too",
			description: "A change as risers and fallers down one to four groupings, each value with its largest children: a saved report's, or start_date to end_date against the period before, the last 30 days without dates. Grouped by serviceName or subAccount alone, it is the largest movers. omittedNodeCount counts the smallest left out of a long answer. costBasis names the cost compared.",
			example:     args{"group_by": []string{"serviceName"}},
			call:        tool(h.getCostChangeTree),
		},
		{
			name: "suggest_group_by", title: "Suggest group by", command: "cost suggest-group-by", summary: "Rank which grouping explains a month's change best",
			capability: costnative.APITokenCapabilityViewCosts, needsChangeInvestigation: true,
			description: "Rank which grouping explains best how a month's cost, in each billing currency, changed against as many days before it, by the percent of the change its top three services, resources, accounts or owners hold, each with its groupBy slot. costBasis names the cost compared.",
			example:     args{"month": exampleMonth},
			call:        tool(h.suggestGroupBy),
		},
	}
}

// MonthArg is the calendar month a change read explains.
type MonthArg struct {
	Month Month `json:"month" jsonschema:"the calendar month, YYYY-MM"`
}

type CostChangeInput struct {
	WorkspaceArg
	MonthArg
	GroupBy costnative.CostChangeDimension `json:"group_by,omitempty" jsonschema:"the one thing to split the change by; service when omitted"`
	ChangeBasisArg
}

func (h *handlers) getCostChange(ctx context.Context, in CostChangeInput) (*costnative.CostChange, error) {
	ws, err := h.workspace(in.WorkspaceID)
	if err != nil {
		return nil, err
	}
	return h.client.GetCostChange(ctx, costnative.GetCostChangeParams{WorkspaceID: ws, Month: string(in.Month), GroupBy: in.GroupBy, CostBasis: costnative.CostBasis(in.CostBasis)})
}

type CostChangeTreeInput struct {
	WorkspaceArg
	CostReportID string `json:"cost_report_id,omitempty" jsonschema:"a saved report, from list_cost_reports, read as saved; the dates, filter and cost_basis do not apply"`
	Dates
	FilterArg
	GroupBy        []string         `json:"group_by" jsonschema:"one to four, outermost first, such as serviceName, provider, region, subAccount or tag:<key>"`
	ComparisonMode WindowComparison `json:"comparison_mode,omitempty" jsonschema:"the window compared with; previousPeriod when omitted"`
	CostBasisArg
}

func (h *handlers) getCostChangeTree(ctx context.Context, in CostChangeTreeInput) (CostChangeTreeResult, error) {
	ws, err := h.workspace(in.WorkspaceID)
	if err != nil {
		return CostChangeTreeResult{}, err
	}
	tree, err := h.client.GetCostChangeTree(ctx, costnative.GetCostChangeTreeParams{
		WorkspaceID: ws, CostReportID: in.CostReportID, StartDate: string(in.StartDate), EndDate: string(in.EndDate), Filter: in.Filter,
		GroupBy: slots(in.GroupBy), ComparisonMode: costnative.ComparisonMode(in.ComparisonMode), CostBasis: in.CostBasis,
	})
	if err != nil {
		return CostChangeTreeResult{}, err
	}
	fitted, omitted, err := h.fittedTree(*tree, 0)
	return CostChangeTreeResult{CostChangeTree: fitted, OmittedNodeCount: omitted}, err
}

// suggestedTop is how many of a dimension's components suggest_group_by weighs: a grouping whose
// three largest components hold most of the change is one a reader can act on.
const suggestedTop = 3

// GroupingSuggestion is one dimension a month's change splits by: the share of the change its three
// largest components hold, in percent, and those components. GroupBy is the group_by slot that reads it.
type GroupingSuggestion struct {
	GroupBy costnative.CostChangeDimension `json:"groupBy"`
	Percent float64                        `json:"percent"`
	Top     []string                       `json:"top"`
}

// GroupBySuggestions are the dimensions of a month's change, the one whose top components hold the
// most of it first.
type GroupBySuggestions struct {
	Month       Month                `json:"month"`
	CostBasis   costnative.CostBasis `json:"costBasis"`
	Suggestions []GroupingSuggestion `json:"suggestions"`
}

type SuggestGroupByInput struct {
	WorkspaceArg
	MonthArg
	ChangeBasisArg
}

// changeDimensions are what a month's change splits by, in the order the console offers them.
var changeDimensions = []costnative.CostChangeDimension{
	costnative.CostChangeDimensionServiceName, costnative.CostChangeDimensionResourceName, costnative.CostChangeDimensionSubAccount, costnative.CostChangeDimensionSegment,
}

// suggestGroupBy reads the month's change once per dimension and ranks the dimensions by the share
// of the change their three largest components hold. A currency's share is the absolute change of
// those components over it plus the absolute other change, so components that offset each other count
// as the change they make; a dimension's share is the mean over the currencies that changed, since
// amounts in different currencies are never added. Shares compare exactly, as rationals, so two that
// round to one percent still rank.
func (h *handlers) suggestGroupBy(ctx context.Context, in SuggestGroupByInput) (GroupBySuggestions, error) {
	ws, err := h.workspace(in.WorkspaceID)
	if err != nil {
		return GroupBySuggestions{}, err
	}
	type ranked struct {
		GroupingSuggestion
		share *big.Rat
	}
	var all []ranked
	out := GroupBySuggestions{Month: in.Month, Suggestions: make([]GroupingSuggestion, 0, len(changeDimensions))}
	top := suggestedTop
	for _, dimension := range changeDimensions {
		change, err := h.client.GetCostChange(ctx, costnative.GetCostChangeParams{
			WorkspaceID: ws, Month: string(in.Month), GroupBy: dimension, Limit: &top, CostBasis: costnative.CostBasis(in.CostBasis),
		})
		if err != nil {
			return GroupBySuggestions{}, err
		}
		out.CostBasis = change.CostBasis
		share, names, err := topShare(change.Currencies)
		if err != nil {
			return GroupBySuggestions{}, err
		}
		percent, err := roundedPercent(share)
		if err != nil {
			return GroupBySuggestions{}, err
		}
		all = append(all, ranked{GroupingSuggestion{GroupBy: dimension, Percent: percent, Top: names}, share})
	}
	slices.SortStableFunc(all, func(a, b ranked) int { return b.share.Cmp(a.share) })
	for _, r := range all {
		out.Suggestions = append(out.Suggestions, r.GroupingSuggestion)
	}
	return out, nil
}

// percentDecimals are the decimals the Public API rounds a group's percent of a report's total to.
const percentDecimals = 2

// roundedPercent is a share of a whole in percent, rounded as the Public API rounds its own.
func roundedPercent(share *big.Rat) (float64, error) {
	return strconv.ParseFloat(new(big.Rat).Mul(share, big.NewRat(100, 1)).FloatString(percentDecimals), 64)
}

// topShare is the mean share of the change the ranked components hold over the currencies that
// changed, and at most suggestedTop distinct component values of those currencies, the first one's largest first
// as the API ranks them, a value ranked in two currencies named once.
func topShare(currencies []costnative.CostChangeCurrency) (*big.Rat, []string, error) {
	sum, counted := new(big.Rat), 0
	names := []string{}
	for _, c := range currencies {
		held := new(big.Rat)
		for _, component := range c.Components {
			r, err := component.Change.Rat()
			if err != nil {
				return nil, nil, err
			}
			held.Add(held, r.Abs(r))
		}
		other, err := c.OtherChange.Rat()
		if err != nil {
			return nil, nil, err
		}
		whole := new(big.Rat).Add(held, other.Abs(other))
		if whole.Sign() == 0 {
			continue
		}
		for _, component := range c.Components {
			if len(names) < suggestedTop && !slices.Contains(names, component.Value) {
				names = append(names, component.Value)
			}
		}
		sum.Add(sum, held.Quo(held, whole))
		counted++
	}
	if counted == 0 {
		return sum, names, nil
	}
	return sum.Quo(sum, big.NewRat(int64(counted), 1)), names, nil
}
