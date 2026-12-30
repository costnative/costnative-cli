# Billed total for an invoice

## Outcome

For the month the user names, the billed (unamortized) total per invoice id against the figure the user gives from the invoice, the difference, and where it sits by service.

## Tools

1. `query_costs` with cost basis billed, the month as start and end date, granularity month, grouped by `invoiceId`.
2. `query_costs` with cost basis billed, filtered to the invoice id, grouped by `serviceName`, to place a difference.

## Confirm before

Nothing; it only reads.

## Leaves behind

Nothing. A difference is reported, never corrected. `query_costs` counts credits, refunds and tax as the workspace's report defaults say, on the billed cost you pass, and its answer names what it counted (costBasis, includeCredits, includeRefunds, includeTax). Where one of the switches is false and the invoice carries such lines, the totals differ by them: say so, name the difference as unexplained until a saved report that counts them confirms it, and offer `build-cost-report` for one.

Docs: https://docs.costnative.com/reporting/invoice-reconciliation
