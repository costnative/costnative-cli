# Month over month change

## Outcome

Last month against the month before, per provider and service: each one's cost in both months, the change in amount and percent, largest change first, and the total, in one currency.

## Tools

1. `query_costs` with date range lastMonth, granularity month, grouped by `provider` then `serviceName`.
2. `query_costs` with the month before as a custom start and end date, the same grouping.
3. `get_cost_change` with the last month's `month` (YYYY-MM): the change in cost, in each billing currency, against as many days before the month, by service, its components and `otherChange` adding up to it, to say which services carry the change, and each one's `split` into usage, rate, mix and the part that cannot be split, to say whether more use or a different price moved it; it needs change investigation in the organization's plan, and without it the two reads above still answer. The two reads above compare calendar months, so to set them beside this change, read `query_costs` with the cost basis its costBasis names for the month and from `previousStartDate` to `previousEndDate`, or name the days of each. `query_costs` converts currencies where the workspace does and the change never does, so the two agree per billing currency only.

## Confirm before

Nothing; it only reads.

## Leaves behind

Nothing; for why a service moved, it hands over to `investigate-cost-change`.

Docs: https://docs.costnative.com/cost-reports/explore
