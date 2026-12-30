# Weekly report to a channel

## Outcome

A saved cost report sent every week to a Slack, Teams or email channel the organization already has, at an hour of the team's time zone, with the message it will send shown first and, after a yes, the schedule saved with its next delivery.

## Tools

1. `list_cost_reports` to pick the report; when none answers, `build-cost-report` builds it first.
2. `list_report_schedules` for the report, to see whether it already goes out.
3. `list_notification_channels` for the channels' names and ids. It is an organization token's read and needs **View users**, which neither the Read only nor the Read and write preset holds: without it, offer the channels an existing schedule delivers to, or say the token needs **View users** added.
4. `preview_report_schedule` with frequency weekly, the time zone and the channel's type, for the subject, headline figures and sections it would send today.
5. `create_report_schedule` with frequency weekly, the weekday, the delivery hour, the time zone and the channels, after the yes.
6. `list_report_schedules` for the report, to read the schedule back with its next delivery.

## Confirm before

`create_report_schedule`: show the message, then the report, name, weekday, hour, time zone and each channel by name, and ask. Save nothing without a yes; send nothing now unless asked.

## Leaves behind

One report schedule, or nothing when the user says no. A channel that does not exist yet is added in the console's notification channels, not here.

Docs: https://docs.costnative.com/cost-reports/share-and-schedule
