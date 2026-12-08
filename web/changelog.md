# What's new in Raises

Dated notes on what shipped, newest first. Switching from Honeybadger, Rollbar, or Sentry? Start with the [migration guide](https://raises.dev/migration.md).

Updated 2026-12-08.

## Week of 2026-11-30

- Webhook endpoints accept an optional `project_ids` scope, so one endpoint can serve a single project's board or channel instead of hearing every project. The [Agent skill](https://raises.dev/skill.md) documents the field.
- The [Agent skill](https://raises.dev/skill.md) now documents the error `status` values (`open`, `acknowledged`, `fixed`, `suppressed`, `all`) for list views.
- Public pages now link each other: the homepage links the [migration guide](https://raises.dev/migration.md), [llms.txt](https://raises.dev/llms.txt) and the migration guide link the [About](https://raises.dev/about) page, and the homepage and About link the [crawler policy](https://raises.dev/robots.txt).

## Week of 2026-11-23

- New [What's New](https://raises.dev/changelog.md) page collects dated notes on what shipped, starting with the week-of-2026-11-16 ships.
- New [About](https://raises.dev/about) page describes what Raises is and who runs it.

## Week of 2026-11-16

- The homepage now links the [Agent skill](https://raises.dev/skill.md), so agents and search can find it.
- Valid API requests are no longer rejected while the service absorbs invalid-token traffic. Rate limiting checks the per-IP budget before authentication and applies the global budget on the failure path only.
