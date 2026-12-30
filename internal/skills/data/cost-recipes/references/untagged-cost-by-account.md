# Untagged cost by account

## Outcome

The untagged cost over the window, its share of the total, and the accounts holding most of it with each one's top service, in the answer's currency.

## Tools

1. `query_costs` grouped by `tagged` then `subAccount`, granularity month, over the last complete month.
2. `query_costs` filtered to `costs.tagged = 'false'` and grouped by `subAccount` then `serviceName`, for the services behind the top accounts.

## Confirm before

Nothing; it only reads.

## Leaves behind

Nothing. Tags are set in the cloud account; a virtual tag in Costnative can fill the gap meanwhile.

Docs: https://docs.costnative.com/allocation/tags
