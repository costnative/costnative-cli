# New spend anomalies

## Outcome

The services that began costing money in the window, from the anomalies of type newSpend: the service, day, new amount, region and contributors, newest first, and whether each is acknowledged.

## Tools

1. `list_anomalies` over the last 14 days, keeping the anomalies whose type is newSpend. The other types are spike, one day above its
   usual cost, and lastingIncrease, a cost that rose about `startDate` and stayed.
2. `list_notes` over the same days, for the notes members left on them.

## Confirm before

Nothing; it only reads.

## Leaves behind

Nothing. Acknowledging or ignoring an anomaly is `update_anomaly`, a separate confirmed write this card does not make.

Docs: https://docs.costnative.com/optimization/anomalies-and-changes
