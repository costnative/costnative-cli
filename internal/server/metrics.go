package server

import (
	"context"
	"fmt"
	"reflect"

	"github.com/costnative/costnative-cli/internal/costnative"
)

// metricChanges is what the tools that write business metrics change.
const metricChanges = "business metrics and their values"

// metricsTools are the tools over business metrics and their values.
func (h *handlers) metricsTools() []toolDef {
	return []toolDef{
		{
			name: "list_business_metrics", title: "List business metrics", command: "business-metric list", summary: "List a workspace's business metrics",
			capability: costnative.APITokenCapabilityViewCostReports, page: shortPage,
			description: "List a workspace's business metrics, the units a unit cost divides by.",
			columns:     []string{"name", "id", "unit", "granularity", "labelColumns", "rollUp", "gapFill", "source"},
			readsOne:    "business_metric_id",
			call:        list(h, h.listBusinessMetrics),
		},
		{
			name: "list_business_metric_values", title: "List business metric values", command: "business-metric list-values", summary: "List a business metric's values",
			capability: costnative.APITokenCapabilityViewCostReports, page: shortPage,
			description: "List a business metric's values, oldest first, from start_date to end_date when given.",
			example:     args{"business_metric_id": firstOf("list_business_metrics")},
			columns:     []string{"date", "hour", "amount", "labels"},
			call:        list(h, h.listBusinessMetricValues),
		},
		{
			name: "create_business_metric", title: "Create business metric", command: "business-metric create", summary: "Create a business metric", effect: creates, changes: metricChanges,
			capability:  costnative.APITokenCapabilityManageBusinessMetrics,
			description: "Create a business metric in a workspace, a quantity such as orders a cost report can divide its cost by, and return it as stored; import_business_metric_values then stores its values. Its label columns and granularity cannot change once it exists.",
			call:        tool(h.createBusinessMetric),
		},
		{
			name: "update_business_metric", title: "Update business metric", command: "business-metric update", summary: "Change a business metric", effect: updates, changes: metricChanges,
			capability:  costnative.APITokenCapabilityManageBusinessMetrics,
			description: "Change a business metric's name, unit, roll_up or gap_fill; every report dividing by it reads the change. Only the fields given change.",
			call:        tool(h.updateBusinessMetric),
		},
		{
			name: "import_business_metric_values", title: "Import business metric values", command: "business-metric import-values", summary: "Store a business metric's values", effect: updates, changes: metricChanges,
			capability:  costnative.APITokenCapabilityManageBusinessMetrics,
			description: "Store a business metric's values, by the day or by the hour as list_business_metrics gives its granularity: each replaces the amount it holds for its day or hour and labels, so sending them again changes nothing, and one refused value refuses them all. A metric a connection fills is refused.",
			call:        tool(h.importBusinessMetricValues),
		},
	}
}

type ListBusinessMetricsInput struct {
	WorkspaceArg
	BusinessMetricID string `json:"business_metric_id,omitempty" jsonschema:"only this business metric, whole; the other arguments do not apply"`
	ListInput
}

func (h *handlers) listBusinessMetrics(ctx context.Context, in ListBusinessMetricsInput) (Page[costnative.BusinessMetric], error) {
	if in.BusinessMetricID != "" {
		return one(h.client.GetBusinessMetric(ctx, in.BusinessMetricID))
	}
	ws, err := h.workspace(in.WorkspaceID)
	if err != nil {
		return Page[costnative.BusinessMetric]{}, err
	}
	return listed(h.client.ListBusinessMetrics(ctx, costnative.ListBusinessMetricsParams{WorkspaceID: ws, Page: pageOrFirst(in.Page), Limit: pageLimit(in.Limit, h.itemsPerPage(shortItems), pageSize)}))
}

type BusinessMetricValuesInput struct {
	BusinessMetricID string                       `json:"business_metric_id" jsonschema:"the business metric's ID, as list_business_metrics names it"`
	Granularity      costnative.MetricGranularity `json:"granularity,omitempty" jsonschema:"hour for the UTC hours of a metric by the hour; day when omitted"`
	Dates
	PageArg
	LimitArg
}

func (h *handlers) listBusinessMetricValues(ctx context.Context, in BusinessMetricValuesInput) (Page[costnative.BusinessMetricValue], error) {
	return listed(h.client.ListBusinessMetricValues(ctx, in.BusinessMetricID, costnative.ListBusinessMetricValuesParams{
		StartDate: string(in.StartDate), EndDate: string(in.EndDate), Granularity: in.Granularity, Page: pageOrFirst(in.Page), Limit: pageLimit(in.Limit, h.itemsPerPage(shortItems), pageSize),
	}))
}

// MetricValueArg is one value of a business metric, a day's or an hour's as the metric keeps them.
type MetricValueArg struct {
	Date   Day               `json:"date" jsonschema:"the day"`
	Hour   Instant           `json:"hour,omitempty" jsonschema:"only for a metric whose granularity is hour: the UTC hour on that day, such as 2026-12-01T14:00:00Z"`
	Amount string            `json:"amount" jsonschema:"the value, a decimal such as 1250.5"`
	Labels map[string]string `json:"labels,omitempty" jsonschema:"the metric's label values for this row"`
}

// MetricShapeArgs are how a business metric's days roll up into a longer period and what it reads on
// a day without a value.
type MetricShapeArgs struct {
	RollUp  costnative.MetricRollUp  `json:"roll_up,omitempty" jsonschema:"how its days add up; sum when new"`
	GapFill costnative.MetricGapFill `json:"gap_fill,omitempty" jsonschema:"what a day without a value reads as; none when new, and carryForward needs a roll_up other than sum"`
}

type CreateBusinessMetricInput struct {
	WorkspaceArg
	Name         string   `json:"name" jsonschema:"the metric's name, such as Orders"`
	Unit         string   `json:"unit" jsonschema:"what one counts, such as order"`
	LabelColumns []string `json:"label_columns,omitempty" jsonschema:"up to five label names each value is keyed by, such as region; fixed once it exists"`
	MetricShapeArgs
	Granularity costnative.MetricGranularity `json:"granularity,omitempty" jsonschema:"the period its values are pushed by, fixed once it exists; day when omitted"`
}

func (h *handlers) createBusinessMetric(ctx context.Context, in CreateBusinessMetricInput) (*costnative.BusinessMetric, error) {
	ws, err := h.workspace(in.WorkspaceID)
	if err != nil {
		return nil, err
	}
	return h.client.CreateBusinessMetric(ctx, costnative.CreateBusinessMetricRequest{
		WorkspaceID: ws, Name: in.Name, Unit: in.Unit, LabelColumns: optionalList(in.LabelColumns),
		RollUp: optional(in.RollUp), GapFill: optional(in.GapFill), Granularity: optional(in.Granularity),
	})
}

type UpdateBusinessMetricInput struct {
	BusinessMetricID string `json:"business_metric_id" jsonschema:"the metric to change, as list_business_metrics names it"`
	Name             string `json:"name,omitempty" jsonschema:"its new name"`
	Unit             string `json:"unit,omitempty" jsonschema:"its new unit"`
	MetricShapeArgs
}

func (h *handlers) updateBusinessMetric(ctx context.Context, in UpdateBusinessMetricInput) (*costnative.BusinessMetric, error) {
	body := costnative.UpdateBusinessMetricRequest{
		Name: optional(in.Name), Unit: optional(in.Unit), RollUp: optional(in.RollUp), GapFill: optional(in.GapFill),
	}
	if reflect.ValueOf(body).IsZero() {
		return nil, errNothingToChange
	}
	return h.client.UpdateBusinessMetric(ctx, in.BusinessMetricID, body)
}

type ImportBusinessMetricValuesInput struct {
	BusinessMetricID string           `json:"business_metric_id" jsonschema:"the metric, as list_business_metrics names it"`
	Values           []MetricValueArg `json:"values" jsonschema:"the values, one per day, or hour, and labels"`
}

func (h *handlers) importBusinessMetricValues(ctx context.Context, in ImportBusinessMetricValuesInput) (*costnative.BusinessMetricImport, error) {
	// The API's own bound on a request's values holds, and its refusal reaches the assistant as its
	// error, so the bound is not repeated here.
	values := make([]costnative.BusinessMetricValueRequest, 0, len(in.Values))
	for i, v := range in.Values {
		hour, err := parsedInstant(fmt.Sprintf("values[%d].hour", i), v.Hour)
		if err != nil {
			return nil, err
		}
		value := costnative.BusinessMetricValueRequest{Date: string(v.Date), Hour: hour, Amount: costnative.Decimal(v.Amount)}
		if v.Labels != nil {
			value.Labels = &v.Labels
		}
		values = append(values, value)
	}
	return h.client.ImportBusinessMetricValues(ctx, in.BusinessMetricID, costnative.ImportBusinessMetricValuesRequest{Values: values})
}
