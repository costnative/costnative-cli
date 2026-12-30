# Kubernetes namespace weekly report

## Outcome

Kubernetes cost per namespace per week over the last 30 days, largest first, saved after a yes as a weekly report and, when the user asks, sent every week to a channel.

## Tools

1. `list_cost_reports` to see whether such a report exists.
2. `preview_cost_report` with date range last30Days, granularity week, grouped by `cluster` then `namespace`, chart stackedBar, measure cost, cost basis effective, credits and refunds left out and tax counted, for the figures and the console link.
3. `create_cost_report` with exactly the previewed arguments and a name for the request, after the yes.
4. When the user wants it delivered: `list_notification_channels`, `preview_report_schedule` with frequency weekly, then `create_report_schedule` for the saved report, after its own yes; `weekly-report-to-a-channel` says what each needs.

## Confirm before

`create_cost_report`: show the figures, then the name, window, granularity, grouping and chart it will save, and ask. `create_report_schedule`: show the message, the weekday, hour, time zone and channels, and ask again. Save nothing without a yes.

## Leaves behind

One saved cost report and, when asked, its weekly schedule; nothing when the user says no.

The __idle__ namespace is capacity no pod requested, unless the workspace spreads idle capacity onto the namespaces that ran there. Requests change in the cluster's manifests, never through Costnative.

Docs: https://docs.costnative.com/optimization/kubernetes-efficiency
