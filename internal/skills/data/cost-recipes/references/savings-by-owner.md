# Savings by owner

## Outcome

The open savings findings grouped by owner, each owner's total estimated monthly saving in each currency, and the savings findings no one owns, largest first. Estimated savings only; verified savings are reported apart.

## Tools

1. `list_savings_findings` with stages toReview and sort largestSaving, then each next page until none is left. Only the status `open` counts as open: name an accepted, implemented or verified one apart, never in an owner's total.
2. Group the savings findings yourself. Where `ownerName` differs from `accountId`, a member assigned it: use `ownerName`. Otherwise use `ownerSegmentName`, the segment the allocation rules give most of the cost to, and "Unowned" where there is none.

## Confirm before

Nothing; it only reads.

## Leaves behind

Nothing. To give an unowned savings finding an owner, the user assigns it in the console or asks for `update_savings_finding`, which is its own confirmed write.

Docs: https://docs.costnative.com/optimization/savings
