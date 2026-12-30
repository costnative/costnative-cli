# Weekly services report

## Outcome

Spend per service per week over the last 30 days, the week against the week before for each service, largest change first, and, after a yes, the same view saved as a weekly report the team can open again.

## Tools

1. `list_cost_reports` to see whether such a report exists.
2. `query_costs` with date range last30Days, granularity week, grouped by `serviceName`.
3. `create_cost_report` named for the request, with the same window and granularity, the grouping, chart stackedBar, measure cost, and the cost basis, credits, refunds and tax the meta of the figures shown names, after the yes.
4. `get_cost_report_data` for the saved report, to read it back.

## Confirm before

`create_cost_report`: show the figures, then the name, window, granularity, grouping, filter and chart it will save, and ask. Save nothing without a yes.

## Leaves behind

One saved cost report, or nothing when the user says no.

Docs: https://docs.costnative.com/cost-reports/explore
