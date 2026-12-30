# Cost of a pull request

## Outcome

The planned monthly cost change of a pull request's Terraform plan, from Infracost's figures as Costnative computes them, against the measured change once the apply has been reconciled, and the savings findings already open on the resources it touches.

## Tools

1. `list_cost_estimates` with the repository, to find the pull request's estimate by its number; then `list_cost_estimates` with its cost estimate id for its resources, the planned monthly change and, once its status is reconciled, the measured one and the variance.
2. When the pull request has no estimate yet, or its plan has changed: `costnative cost-estimate submit` with the workspace, repository, pull request number and Infracost's JSON, after the yes; it prints the estimate's id and planned monthly totals. With `--savings-findings` and the plan's JSON in `--terraform-plan-json` it also lists the open savings findings on the estimate's resources, at most 10, when the token has View savings. A savings finding is listed only when its resource ID equals one Terraform knows.
3. `list_savings_findings` with the estimate's id as cost estimate id, for savings findings on its resources.

## Confirm before

`costnative cost-estimate submit` posts the estimate to Costnative, creating or replacing the pull request's estimate: say so and ask before running it. In GitHub Actions the cost estimate Action posts it instead: its `mode` is submit on the pull request and apply once the change is applied.

## Leaves behind

One cost estimate on the pull request in Costnative when it was posted; nothing when it was only read.

Planned and measured are both monthly figures in the estimate's currency; an estimate that is proposed or applied has no measured figure yet, and one that is inconclusive or expired has none: say which, with the outcome that says why an inconclusive one closed.

Docs: https://docs.costnative.com/developers/cost-estimate-action
