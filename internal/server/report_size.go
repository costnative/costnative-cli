package server

import (
	"fmt"
	"maps"
	"slices"

	"github.com/costnative/costnative-cli/internal/costnative"
)

// CostReportResult is what a saved report shows. When it would encode past maxResultChars, its dated
// parts keep only their points from SeriesStartDate on, and OmittedPeriodCount counts the dates left out.
// A changes widget's tree gives up its smallest nodes first, counted in OmittedChangeNodeCount. The summary,
// breakdown and names stay whole, so when they alone pass the bound the answer keeps the latest date only
// and is larger still.
type CostReportResult struct {
	costnative.CostReportData
	OmittedPeriodCount     int    `json:"omittedPeriodCount,omitempty"`
	SeriesStartDate        string `json:"seriesStartDate,omitempty"`
	OmittedChangeNodeCount int    `json:"omittedChangeNodeCount,omitempty"`
	ConsoleURL             string `json:"consoleUrl,omitempty"`
}

// datedPart is one series of a report, whose points carry a date each.
type datedPart struct {
	points int
	date   func(i int) string
	point  func(i int) any
	keep   func(floor string)
}

func partOf[T any](series *[]T, date func(T) string) datedPart {
	points := *series
	return datedPart{
		points: len(points),
		date:   func(i int) string { return date(points[i]) },
		point:  func(i int) any { return points[i] },
		keep: func(floor string) {
			// A nil series stays nil, so the report without its points encodes as the whole one does.
			if points == nil {
				return
			}
			kept := make([]T, 0, len(points))
			for _, p := range points {
				if date(p) >= floor {
					kept = append(kept, p)
				}
			}
			*series = kept
		},
	}
}

func pointer[T any](v *T) *T {
	if v == nil {
		return nil
	}
	held := *v
	return &held
}

// datedParts is a copy of data and each series it holds, which a part's keep cuts without changing
// what data points to.
func datedParts(data costnative.CostReportData) (*costnative.CostReportData, []datedPart) {
	figureDate := func(p costnative.ReportFormulaPoint) string { return p.Date }
	forecastDate := func(p costnative.ReportForecastPoint) string { return p.Date }
	d := &data
	parts := []datedPart{
		partOf(&d.Series, func(p costnative.ReportSeriesPoint) string { return p.Date }),
		partOf(&d.ChangePoints, func(p costnative.ReportChangePoint) string { return p.Date }),
	}
	if d.Comparison = pointer(d.Comparison); d.Comparison != nil {
		parts = append(parts, partOf(&d.Comparison.Series, func(p costnative.ReportComparisonPoint) string { return p.Date }))
	}
	if d.UnitCost = pointer(d.UnitCost); d.UnitCost != nil {
		parts = append(parts, partOf(&d.UnitCost.Series, func(p costnative.ReportUnitCostPoint) string { return p.Date }))
	}
	if d.Forecast = pointer(d.Forecast); d.Forecast != nil {
		parts = append(parts, partOf(&d.Forecast.Series, forecastDate))
	}
	d.ForecastGroups = slices.Clone(d.ForecastGroups)
	for i := range d.ForecastGroups {
		parts = append(parts, partOf(&d.ForecastGroups[i].Series, forecastDate))
	}
	if d.Formula = pointer(d.Formula); d.Formula != nil {
		parts = append(parts, partOf(&d.Formula.Series, figureDate))
		d.Formula.GroupSeries = slices.Clone(d.Formula.GroupSeries)
		for i := range d.Formula.GroupSeries {
			parts = append(parts, partOf(&d.Formula.GroupSeries[i].Series, figureDate))
		}
	}
	d.SeriesFigures = slices.Clone(d.SeriesFigures)
	for i := range d.SeriesFigures {
		parts = append(parts, partOf(&d.SeriesFigures[i].Series, figureDate))
	}
	if d.KPICalculation = pointer(d.KPICalculation); d.KPICalculation != nil {
		parts = append(parts, partOf(&d.KPICalculation.Series, figureDate))
	}
	d.Calculations = slices.Clone(d.Calculations)
	for i := range d.Calculations {
		parts = append(parts, partOf(&d.Calculations[i].Series, figureDate))
	}
	return d, parts
}

// afterEveryDate is a floor no date of a report reaches.
const afterEveryDate = "~"

// trimmed keeps the most recent dates of r that fit in maxResultChars beside its summary, breakdown and
// names, at least one, and returns r whole when every date fits or the answer has no bound. It encodes
// the report without its dated points once and each point once, then adds dates newest first with the
// comma each point takes. It cuts by date, not by position, because a comparison, unit cost, forecast or
// calculation point carries the window date of the period it sits beside, so one date floor keeps them
// aligned. It walks the dates of every part because a comparison point can sit on a date the series has
// no period for: the API emits a period only for a day with cost. It keeps the latest dates because a
// cumulative report's last period is the window's running total.
func (h *handlers) trimmed(r CostReportResult) (CostReportResult, error) {
	if h.fullPages {
		return r, nil
	}
	if r.Changes != nil {
		if err := h.fitChanges(&r); err != nil {
			return CostReportResult{}, fmt.Errorf("measuring the changes: %w", err)
		}
	}
	bare, parts := datedParts(r.CostReportData)
	sizes := map[string]int{}
	for _, part := range parts {
		for i := range part.points {
			b, err := encoded(part.point(i))
			if err != nil {
				return CostReportResult{}, fmt.Errorf("measuring the report: %w", err)
			}
			sizes[part.date(i)] += len(b) + 1
		}
	}
	dates := slices.Sorted(maps.Keys(sizes))
	for _, part := range parts {
		part.keep(afterEveryDate)
	}
	marked := r
	marked.CostReportData, marked.OmittedPeriodCount, marked.SeriesStartDate = *bare, len(dates), afterEveryDate
	if len(dates) > 0 {
		marked.SeriesStartDate = dates[0]
	}
	b, err := encoded(marked)
	if err != nil {
		return CostReportResult{}, fmt.Errorf("measuring the report: %w", err)
	}
	size, from := len(b), len(dates)
	for ; from > 0; from-- {
		size += sizes[dates[from-1]]
		if size > maxResultChars && from < len(dates) {
			break
		}
	}
	if from == 0 {
		return r, nil
	}
	kept, parts := datedParts(r.CostReportData)
	for _, part := range parts {
		part.keep(dates[from])
	}
	r.CostReportData, r.OmittedPeriodCount, r.SeriesStartDate = *kept, from, dates[from]
	return r, nil
}

// fitChanges cuts the tree of a changes widget to what fits beside the rest of r and the points of its
// latest date, which every answer keeps.
func (h *handlers) fitChanges(r *CostReportResult) error {
	tree := *r.Changes
	latest, parts := datedParts(r.CostReportData)
	last := ""
	for _, part := range parts {
		for i := range part.points {
			last = max(last, part.date(i))
		}
	}
	for _, part := range parts {
		part.keep(last)
	}
	latest.Changes = nil
	rest, err := encoded(CostReportResult{CostReportData: *latest, OmittedPeriodCount: len(r.Series), SeriesStartDate: last,
		OmittedChangeNodeCount: len(tree.Nodes), ConsoleURL: r.ConsoleURL})
	if err != nil {
		return err
	}
	tree, r.OmittedChangeNodeCount, err = h.fittedTree(tree, len(rest)+len(`,"changes":`))
	r.Changes = &tree
	return err
}
