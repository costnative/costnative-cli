package server

import (
	"fmt"
	"maps"
	"reflect"
	"slices"
	"sync"

	"github.com/google/jsonschema-go/jsonschema"

	"github.com/costnative/costnative-cli/internal/costnative"
)

// Argument types whose schema says more than their Go kind does.
type (
	// Day is a calendar day, YYYY-MM-DD.
	Day string
	// Month is a calendar month, YYYY-MM.
	Month string
	// Instant is a moment, RFC 3339.
	Instant string

	// MessageChannel is a channel kind a message can be shown for: every kind but a webhook, which has
	// no message.
	MessageChannel string
	// CoverageBin is a period get_commitment_coverage reads: the bins of a cost read but the running
	// total and the hour, which the API refuses here.
	CoverageBin string
	// WindowComparison is the window a cost change or a dashboard compares with, which refuse `none`:
	// both exist to compare.
	WindowComparison string
	// BilledOrEffective is a cost basis of a read that has no list or contracted figure, which refuses both.
	BilledOrEffective string
	// SavingsAnswer is what a person can answer a savings finding with. Verified is the measurement's
	// to set, and withdrawn the savings finding's source's.
	SavingsAnswer string
	// SplitMethod is how a shared segment's cost is shared out: every method but the one by a business
	// metric, whose settings no tool takes.
	SplitMethod string
	// ReportComparison is the window a report compares with: every mode but custom, whose days no tool
	// takes.
	ReportComparison string
	// UnitScale is how many units of a business metric a unit cost is for.
	UnitScale int
	// TermYears is a commitment's term.
	TermYears int
)

const (
	savingsAccepted    = SavingsAnswer(costnative.SavingsFindingStatusAccepted)
	savingsImplemented = SavingsAnswer(costnative.SavingsFindingStatusImplemented)
	savingsDeclined    = SavingsAnswer(costnative.SavingsFindingStatusDeclined)
)

// What the clear argument of each update tool takes away, each by the name of the argument that sets it. An argument left out always keeps its value,
// so nothing is removed by an omission.
type (
	AlertClear          string
	NoteClear           string
	BudgetClear         string
	CostReportClear     string
	DashboardClear      string
	FolderClear         string
	ReportScheduleClear string
	SavingsFindingClear string
	TeamDashboardClear  string
)

const (
	clearAlertGroupBy            AlertClear          = "group_by"
	clearAlertBlocks             AlertClear          = "blocks"
	clearAlertFilter             AlertClear          = "filter"
	clearAlertSavedFilter        AlertClear          = "saved_filter_id"
	clearAlertDaysOfWeek         AlertClear          = "days_of_week"
	clearNoteCategory            NoteClear           = "category"
	clearNoteEndDate             NoteClear           = "end_date"
	clearBudgetMessageNote       BudgetClear         = "message_note"
	clearBudgetNotifyUser        BudgetClear         = "notify_user_id"
	clearReportFilter            CostReportClear     = "filter"
	clearReportSavedFilter       CostReportClear     = "saved_filter_id"
	clearReportFolder            CostReportClear     = "folder_id"
	clearReportUnitCost          CostReportClear     = "unit_cost_business_metric_id"
	clearReportGroupBy           CostReportClear     = "group_by"
	clearDashboardComparisonMode DashboardClear      = "comparison_mode"
	clearDashboardCostBasis      DashboardClear      = "cost_basis"
	clearDashboardFilter         DashboardClear      = "filter"
	clearDashboardSavedFilter    DashboardClear      = "saved_filter_id"
	clearDashboardDescription    DashboardClear      = "description"
	clearDashboardOwner          DashboardClear      = "owner_user_id"
	clearDashboardTags           DashboardClear      = "tags"
	clearDashboardGroupBy        DashboardClear      = "group_by"
	clearFolderParent            FolderClear         = "parent_folder_id"
	clearFolderSavedFilter       FolderClear         = "saved_filter_id"
	clearScheduleBlocks          ReportScheduleClear = "blocks"
	clearSavingsOwner            SavingsFindingClear = "owner_name"
	clearTeamDashboard           TeamDashboardClear  = "dashboard_id"
)

// monthPattern is a calendar month's form.
const monthPattern = `^\d{4}-\d{2}$`

// typed is the schema of one argument type.
type typed struct {
	of     reflect.Type
	schema *jsonschema.Schema
}

// vocabulary is a type that takes only values.
func vocabulary[T ~string | ~int](values ...T) typed {
	s := &jsonschema.Schema{Type: "string"}
	if reflect.TypeFor[T]().Kind() == reflect.Int {
		s.Type = "integer"
	}
	for _, v := range values {
		if s.Type == "integer" {
			s.Enum = append(s.Enum, reflect.ValueOf(v).Int())
		} else {
			s.Enum = append(s.Enum, reflect.ValueOf(v).String())
		}
	}
	return typed{reflect.TypeFor[T](), s}
}

// everyWindow is each window a cost read or a preview takes, and a report, a dashboard or a widget is saved with.
var everyWindow = []costnative.DateRange{
	costnative.DateRangeThisMonth,
	costnative.DateRangeLastMonth,
	costnative.DateRangeLast7Days,
	costnative.DateRangeLast30Days,
	costnative.DateRangeLast90Days,
	costnative.DateRangeYearToDate,
	costnative.DateRangeCustom,
	costnative.DateRangeThisQuarter,
	costnative.DateRangeLastQuarter,
	costnative.DateRangeThisYear,
	costnative.DateRangeLastYear,
	costnative.DateRangeLast3Days,
	costnative.DateRangeLast14Days,
	costnative.DateRangeLast3Months,
	costnative.DateRangeLast6Months,
	costnative.DateRangeLast12Months,
	costnative.DateRangeLast24Months,
	costnative.DateRangeLast36Months,
	costnative.DateRangeLast3CompleteMonths,
	costnative.DateRangeLast6CompleteMonths,
	costnative.DateRangeLast12CompleteMonths,
	costnative.DateRangeLast24CompleteMonths,
	costnative.DateRangeLast36CompleteMonths,
	costnative.DateRangeThroughMonthEnd,
	costnative.DateRangeThroughNextMonth,
	costnative.DateRangeThroughNext3Months,
	costnative.DateRangeThroughNext6Months,
	costnative.DateRangeThisWeek,
	costnative.DateRangeLastWeek,
	costnative.DateRangeLast4Weeks,
	costnative.DateRangeLast12Weeks,
	costnative.DateRangeLast4CompleteWeeks,
	costnative.DateRangeLast12CompleteWeeks,
	costnative.DateRangeThroughQuarterEnd,
	costnative.DateRangeThroughYearEnd,
}

// argumentTypes are the closed vocabularies and the formats arguments take, so an assistant reads the
// values it may send and a wrong one is refused before the API is asked. The vocabularies are the
// contract's: TestArgumentVocabulariesAreTheContracts holds each to it.
var argumentTypes = []typed{
	{reflect.TypeFor[Day](), &jsonschema.Schema{Type: "string", Format: "date"}},
	{reflect.TypeFor[Month](), &jsonschema.Schema{Type: "string", Pattern: monthPattern}},
	{reflect.TypeFor[Instant](), &jsonschema.Schema{Type: "string", Format: "date-time"}},
	vocabulary(MessageChannel(costnative.NotificationChannelTypeEmail), MessageChannel(costnative.NotificationChannelTypeSlack), MessageChannel(costnative.NotificationChannelTypeTeams)),
	vocabulary(WindowComparison(costnative.ComparisonModePreviousPeriod), WindowComparison(costnative.ComparisonModeSamePeriodLastYear)),
	vocabulary(CoverageBin(costnative.GranularityDay), CoverageBin(costnative.GranularityWeek), CoverageBin(costnative.GranularityMonth), CoverageBin(costnative.GranularityQuarter)),
	vocabulary(savingsAccepted, savingsImplemented, savingsDeclined),
	vocabulary(costnative.CostAlertMessageBlockTypeTopGroups, costnative.CostAlertMessageBlockTypeChanges),
	vocabulary(SplitMethod(costnative.SegmentSplitMethodProportional), SplitMethod(costnative.SegmentSplitMethodEven), SplitMethod(costnative.SegmentSplitMethodPercent)),
	vocabulary[UnitScale](1, 100, 1_000, 1_000_000, 1_000_000_000),
	vocabulary[TermYears](1, 3, 5),
	vocabulary(clearAlertGroupBy, clearAlertBlocks, clearAlertFilter, clearAlertSavedFilter, clearAlertDaysOfWeek),
	vocabulary(clearNoteCategory, clearNoteEndDate),
	vocabulary(clearBudgetMessageNote, clearBudgetNotifyUser),
	vocabulary(clearReportFilter, clearReportSavedFilter, clearReportFolder, clearReportUnitCost, clearReportGroupBy),
	vocabulary(clearDashboardComparisonMode, clearDashboardCostBasis, clearDashboardFilter, clearDashboardSavedFilter, clearDashboardDescription, clearDashboardOwner, clearDashboardTags, clearDashboardGroupBy),
	vocabulary(clearFolderParent, clearFolderSavedFilter),
	vocabulary(clearScheduleBlocks),
	vocabulary(clearSavingsOwner),
	vocabulary(clearTeamDashboard),
	vocabulary(everyWindow...),
	vocabulary(costnative.SharedCostDisplaySplit, costnative.SharedCostDisplayShownOnItsOwn),
	vocabulary(
		costnative.GranularityDay,
		costnative.GranularityWeek,
		costnative.GranularityMonth,
		costnative.GranularityQuarter,
		costnative.GranularityCumulative,
		costnative.GranularityHour,
	),
	vocabulary(
		costnative.CostBasisBilled,
		costnative.CostBasisEffective,
		costnative.CostBasisList,
		costnative.CostBasisContracted,
	),
	vocabulary(
		BilledOrEffective(costnative.CostBasisBilled),
		BilledOrEffective(costnative.CostBasisEffective),
	),
	vocabulary(
		costnative.CostChangeDimensionServiceName,
		costnative.CostChangeDimensionResourceName,
		costnative.CostChangeDimensionSubAccount,
		costnative.CostChangeDimensionSegment,
	),
	vocabulary(
		costnative.CostMeasureCost,
		costnative.CostMeasureUsage,
		costnative.CostMeasureCount,
		costnative.CostMeasureNormalizedUsage,
	),
	vocabulary(
		ReportComparison(costnative.ComparisonModeNone),
		ReportComparison(costnative.ComparisonModePreviousPeriod),
		ReportComparison(costnative.ComparisonModeSamePeriodLastYear),
	),
	vocabulary(
		costnative.ChartTypeLine,
		costnative.ChartTypeBar,
		costnative.ChartTypeStackedBar,
		costnative.ChartTypeArea,
		costnative.ChartTypePie,
		costnative.ChartTypeTable,
		costnative.ChartTypeWaterfall,
	),
	vocabulary(
		costnative.SQLDialectBigQuery,
		costnative.SQLDialectSnowflake,
		costnative.SQLDialectAthena,
		costnative.SQLDialectDuckDB,
		costnative.SQLDialectClickHouse,
	),
	vocabulary(
		costnative.AnomalySeverityLow,
		costnative.AnomalySeverityMedium,
		costnative.AnomalySeverityHigh,
		costnative.AnomalySeverityCritical,
	),
	vocabulary(
		costnative.AnomalyStatusOpen,
		costnative.AnomalyStatusAcknowledged,
		costnative.AnomalyStatusArchived,
		costnative.AnomalyStatusIgnored,
	),
	vocabulary(
		costnative.BudgetMeasureCost,
		costnative.BudgetMeasureUsage,
	),
	vocabulary(
		costnative.BudgetIntervalUnitDay,
		costnative.BudgetIntervalUnitWeek,
		costnative.BudgetIntervalUnitMonth,
		costnative.BudgetIntervalUnitYear,
	),
	vocabulary(
		costnative.CostAlertTypeCost,
		costnative.CostAlertTypeTagCoverage,
		costnative.CostAlertTypeAnomaly,
	),
	vocabulary(
		costnative.CostAlertSeverityInfo,
		costnative.CostAlertSeverityWarning,
		costnative.CostAlertSeverityCritical,
	),
	vocabulary(
		costnative.CostAlertToDateWeek,
		costnative.CostAlertToDateMonth,
		costnative.CostAlertToDateQuarter,
	),
	vocabulary(
		costnative.CostAlertComparisonModeNone,
		costnative.CostAlertComparisonModeShiftDays,
		costnative.CostAlertComparisonModeSameDayLastMonth,
		costnative.CostAlertComparisonModePreviousPeriod,
		costnative.CostAlertComparisonModeFilter,
	),
	vocabulary(
		costnative.CostAlertMeasureCost,
		costnative.CostAlertMeasureUnitCost,
		costnative.CostAlertMeasureGrossMargin,
		costnative.CostAlertMeasureCommitmentCoverage,
		costnative.CostAlertMeasureUsage,
	),
	vocabulary(
		costnative.DayOfWeekSunday,
		costnative.DayOfWeekMonday,
		costnative.DayOfWeekTuesday,
		costnative.DayOfWeekWednesday,
		costnative.DayOfWeekThursday,
		costnative.DayOfWeekFriday,
		costnative.DayOfWeekSaturday,
	),
	vocabulary(
		costnative.WidgetTypeCostReport,
		costnative.WidgetTypeText,
		costnative.WidgetTypeBudget,
		costnative.WidgetTypeSavingsView,
	),
	vocabulary(
		costnative.WidgetDisplayChart,
		costnative.WidgetDisplayTable,
		costnative.WidgetDisplayKPI,
		costnative.WidgetDisplayChanges,
	),
	vocabulary(
		costnative.ChartPaletteDefault,
		costnative.ChartPaletteMuted,
		costnative.ChartPaletteVivid,
		costnative.ChartPaletteMonochrome,
	),
	vocabulary(
		costnative.WidgetTableViewRows,
		costnative.WidgetTableViewGroup,
		costnative.WidgetTableViewPeriod,
	),
	vocabulary(
		costnative.WidgetTableSortCost,
		costnative.WidgetTableSortChange,
		costnative.WidgetTableSortChangePercent,
		costnative.WidgetTableSortName,
	),
	vocabulary(
		costnative.SortDirectionAscending,
		costnative.SortDirectionDescending,
	),
	vocabulary(
		costnative.KPIFigureTotal,
		costnative.KPIFigureAverage,
		costnative.KPIFigureFormula,
		costnative.KPIFigureUnitCost,
		costnative.KPIFigureCalculation,
		costnative.KPIFigureForecast,
	),
	vocabulary(
		costnative.ChangeDirectionBoth,
		costnative.ChangeDirectionIncreases,
		costnative.ChangeDirectionDecreases,
	),
	vocabulary(
		costnative.ChangeLayoutTree,
		costnative.ChangeLayoutTable,
	),
	vocabulary(
		costnative.ReportScheduleFrequencyDaily,
		costnative.ReportScheduleFrequencyWeekly,
		costnative.ReportScheduleFrequencyMonthly,
		costnative.ReportScheduleFrequencyWeekdays,
		costnative.ReportScheduleFrequencyOnDemand,
	),
	vocabulary(
		costnative.WeekOfMonthFirst,
		costnative.WeekOfMonthSecond,
		costnative.WeekOfMonthThird,
		costnative.WeekOfMonthFourth,
		costnative.WeekOfMonthLast,
	),
	vocabulary(
		costnative.ReportScheduleBlockTypeSummary,
		costnative.ReportScheduleBlockTypeTopGroups,
		costnative.ReportScheduleBlockTypeChanges,
		costnative.ReportScheduleBlockTypeAlerts,
		costnative.ReportScheduleBlockTypeText,
		costnative.ReportScheduleBlockTypeDivider,
		costnative.ReportScheduleBlockTypeSavings,
	),
	vocabulary(
		costnative.MessageLanguageEn,
		costnative.MessageLanguageDe,
	),
	vocabulary(
		costnative.NoteSourceManual,
		costnative.NoteSourceBudgetAlert,
		costnative.NoteSourceCostAlert,
	),
	vocabulary(
		costnative.NoteCategoryBusiness,
		costnative.NoteCategoryTechnical,
		costnative.NoteCategoryProvider,
	),
	vocabulary(
		costnative.SavingsFindingStageToReview,
		costnative.SavingsFindingStageInProgress,
		costnative.SavingsFindingStageVerified,
		costnative.SavingsFindingStageClosed,
	),
	vocabulary(
		costnative.SavingsFindingSourceManual,
		costnative.SavingsFindingSourceAWSCostOptimizationHub,
		costnative.SavingsFindingSourceAzureAdvisor,
		costnative.SavingsFindingSourceGCPRecommender,
		costnative.SavingsFindingSourceCurated,
		costnative.SavingsFindingSourceBillingAnalysis,
		costnative.SavingsFindingSourceKubernetesAnalysis,
		costnative.SavingsFindingSourceAWSCostExplorer,
		costnative.SavingsFindingSourceAzureResourceGraph,
		costnative.SavingsFindingSourceGCPClusterRecommender,
		costnative.SavingsFindingSourceSnowflakeUsage,
		costnative.SavingsFindingSourceDatabricksUsage,
		costnative.SavingsFindingSourceGitHubCopilotSeats,
	),
	vocabulary(
		costnative.SavingsFindingTypeRightsizing,
		costnative.SavingsFindingTypeIdle,
		costnative.SavingsFindingTypeGenerational,
		costnative.SavingsFindingTypeStorage,
		costnative.SavingsFindingTypeCommitmentPurchase,
		costnative.SavingsFindingTypeExtendedSupport,
		costnative.SavingsFindingTypePricingTier,
		costnative.SavingsFindingTypeDataTransfer,
		costnative.SavingsFindingTypeOther,
	),
	vocabulary(
		costnative.SavingsFindingRatingLow,
		costnative.SavingsFindingRatingMedium,
		costnative.SavingsFindingRatingHigh,
	),
	vocabulary(
		costnative.SavingsFindingSortNewest,
		costnative.SavingsFindingSortLargestSaving,
	),
	vocabulary(
		costnative.CostEstimateStatusProposed,
		costnative.CostEstimateStatusApplied,
		costnative.CostEstimateStatusReconciled,
		costnative.CostEstimateStatusInconclusive,
		costnative.CostEstimateStatusExpired,
	),
	vocabulary(
		costnative.CommitmentExpiryStatusActive,
		costnative.CommitmentExpiryStatusExpiring,
		costnative.CommitmentExpiryStatusExpired,
		costnative.CommitmentExpiryStatusUnknown,
	),
	vocabulary(
		costnative.CommitmentTypeReservation,
		costnative.CommitmentTypeSavingsPlan,
		costnative.CommitmentTypeCommittedUseDiscount,
		costnative.CommitmentTypeConsumptionCommitment,
	),
	vocabulary(
		costnative.CommitmentPaymentOptionAllUpfront,
		costnative.CommitmentPaymentOptionPartialUpfront,
		costnative.CommitmentPaymentOptionNoUpfront,
	),
	vocabulary(
		costnative.CommitmentGroupingProvider,
		costnative.CommitmentGroupingSubAccount,
		costnative.CommitmentGroupingServiceName,
		costnative.CommitmentGroupingRegion,
		costnative.CommitmentGroupingCommitmentType,
		costnative.CommitmentGroupingCommitmentID,
	),
	vocabulary(
		costnative.OnDemandScopeEligible,
		costnative.OnDemandScopeAll,
	),
	vocabulary(
		costnative.BigQueryJobSortCost,
		costnative.BigQueryJobSortComputeIntensity,
	),
	vocabulary(
		costnative.MetricRollUpSum,
		costnative.MetricRollUpAverage,
		costnative.MetricRollUpMaximum,
		costnative.MetricRollUpMinimum,
		costnative.MetricRollUpLast,
	),
	vocabulary(
		costnative.MetricGapFillNone,
		costnative.MetricGapFillZero,
		costnative.MetricGapFillCarryForward,
	),
	vocabulary(
		costnative.MetricGranularityDay,
		costnative.MetricGranularityHour,
	),
}

// bounds are the numbers the API takes for an argument, wherever a tool has it. limit has no upper
// bound here: a tool reads the largest page it can for a larger one, which is no refusal.
var bounds = map[string]struct{ least, most float64 }{
	"page": {least: 1}, "limit": {least: 1}, "month_count": {least: 1, most: 12}, "period_count": {least: 1, most: 12},
	"day_count": {least: 1, most: 90}, "consecutive_days": {least: 1, most: 6}, "rolling_days": {least: 1, most: 90},
	"shift_days": {least: 1, most: 365}, "new_value_days": {least: 0, most: 90}, "found_within_days": {least: 1, most: 365},
	"delivery_hour": {least: 0, most: 23}, "day_of_month": {least: 1, most: 28},
	"position_x": {least: 0, most: 11}, "position_y": {least: 0}, "position_width": {least: 1, most: 12}, "position_height": {least: 1},
	"table_limit": {least: 1, most: 100}, "table_decimals": {least: 0, most: 4}, "chart_limit": {least: 1, most: 8},
	"changes_limit": {least: 5, most: 20},
}

// typeSchemas is argumentTypes as the inference takes them.
var typeSchemas = sync.OnceValue(func() map[reflect.Type]*jsonschema.Schema {
	schemas := make(map[reflect.Type]*jsonschema.Schema, len(argumentTypes)+1)
	for _, t := range argumentTypes {
		schemas[t.of] = t.schema
	}
	schemas[reflect.TypeFor[SkillName]()] = skillNameSchema()
	return schemas
})

// inputSchemas holds each input type's schema once for the process, as schemas does the resolved ones:
// the hosted server builds a server per request.
var inputSchemas sync.Map

// inputSchema is the schema of a tool's arguments: its struct's, with the vocabularies, formats and
// bounds its fields' types and names stand for.
func inputSchema(in reflect.Type) *jsonschema.Schema {
	if held, ok := inputSchemas.Load(in); ok {
		return held.(*jsonschema.Schema)
	}
	s, err := jsonschema.ForType(in, &jsonschema.ForOptions{TypeSchemas: typeSchemas()})
	if err != nil {
		panic(fmt.Sprintf("the input %s has no schema: %v", in, err)) // a program error: the types are fixed
	}
	for _, name := range slices.Sorted(maps.Keys(s.Properties)) {
		if p := s.Properties[name]; p.Type == "string" && len(p.Enum) == 0 {
			p.MinLength = jsonschema.Ptr(1)
		}
		b, bounded := bounds[name]
		if !bounded {
			continue
		}
		s.Properties[name].Minimum = &b.least
		if b.most > 0 {
			s.Properties[name].Maximum = &b.most
		}
	}
	held, _ := inputSchemas.LoadOrStore(in, s)
	return held.(*jsonschema.Schema)
}
