# Test data

`llms-full.txt` is a cut of the file the Costnative docs portal publishes at
`https://docs.costnative.com/llms-full.txt`, fetched 2026-11-10 (served `Last-Modified: Mon, 09 Nov
2026 07:30:41 GMT`): its header and four of its 140 pages, in their published order,
`/developers/terraform`, `/connect/azure`, `/de/developers/terraform` and `/de/connect/azure`.
The pages are byte for byte as published but for what they say of the Terraform provider and the
cost-access modules: on 2026-12-25 those names, arguments, import IDs and examples were brought to
version 0.1.0's, in the words of `docs/pages` where a sentence no longer held. On 2026-12-29
the two Azure pages' way back from billing scope took the Public API's new address and field.
It is Costnative's own documentation, public on the portal, with no third-party text. Refresh it
from the live file the same way when a test needs a page it lacks; no page in the published file
holds a fenced `## ` line or a repeated heading, so the tests write those cases inline.

After those pages it holds two of the provider reference documents the docs build appends
(`docs/scripts/llms-terraform.mjs`), framed by that script on 2026-12-29 from the Terraform
provider's `docs/resources/budget.md` and `docs/data-sources/workspace.md`, whole: the provider's
own generated reference, with no third-party text. Frame them again with that script
when the provider's pages change and a test needs it.
