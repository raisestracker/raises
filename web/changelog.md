# What's new in Raises

Dated notes on what shipped, newest first. Switching from Honeybadger, Rollbar, or Sentry? Start with the [migration guide](https://raises.dev/migration.md).

Updated 2026-12-02.

## Week of 2026-11-23

- New [What's New](https://raises.dev/changelog.md) page collects dated notes on what shipped, starting with the week-of-2026-11-16 ships.
- New [About](https://raises.dev/about) page describes what Raises is and who runs it.

## Week of 2026-11-16

- The homepage now links the [Agent skill](https://raises.dev/skill.md), so agents and search can find it.
- Valid API requests are no longer rejected while the service absorbs invalid-token traffic. Rate limiting checks the per-IP budget before authentication and applies the global budget on the failure path only.
