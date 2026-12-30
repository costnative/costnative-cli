# Credits used

## Outcome

The credits applied to the bill each month over the last six months, by provider and service, as negative cost in the report's currency, read from a saved report that counts credits. `query_costs` counts what the workspace's reports default to and names it in its answer (costBasis, includeCredits, includeRefunds, includeTax). Where includeCredits is false, a credit total from it is unavailable, never zero, so the saved report is the source for every workspace.

## Tools

1. `list_cost_reports` to find a saved report that counts credits, is filtered to `costs.charge_category = 'Credit'`, measures cost, covers the last six months by month and groups by `providerName` then `serviceName`. A credits report that differs in any of these answers only with that difference named; offer to save one that matches.
2. `get_cost_report_data` for that report; its series and breakdown are the answer.
3. `create_cost_report` when none exists: named "Credits used", the last six months, granularity month, grouped by `providerName` then `serviceName`, that filter, measure cost, credits counted, chart table, after the yes; then `get_cost_report_data` for it.

## Confirm before

`create_cost_report`: say that a saved report counts credits whatever the workspace's report defaults are, show the report it will save, and ask. Without a yes, name the console's Credits page.

## Leaves behind

The saved report when the user agreed, or nothing. A grant's balance and runway are read in the console's Credits page; no tool reads them yet.

Docs: https://docs.costnative.com/planning/credits
