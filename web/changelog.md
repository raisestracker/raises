# What's new in Raises

Dated notes on what shipped, newest first. Switching from Honeybadger, Rollbar, or Sentry? Start with the [migration guide](https://raises.dev/migration.md).

Author: Clayton Lengel-Zigich, Founder, LaBounty Labs.

Updated 2026-12-28.

## Week of 2026-12-21

- Web apps can now report uncaught browser errors and unhandled promise rejections. Create a public browser key limited to your site's origins, add `https://raises.dev/browser.js` to your pages, and errors arrive grouped across releases with query strings removed. See [llms.txt](https://raises.dev/llms.txt).
- The [agent skill](https://raises.dev/skill.md) now links [About Raises](https://raises.dev/about) to clarify scope: the skill covers the day-to-day error workflow, while the [migration guide](https://raises.dev/migration.md) covers switching providers.

## Week of 2026-12-14

- The [migration guide](https://raises.dev/migration.md) now points readers who need the day-to-day error workflow to the [agent skill](https://raises.dev/skill.md): the guide covers migration only, while the skill covers investigating, fixing, and acknowledging live errors.

## Week of 2026-12-07

- Accounts can now register up to 100 webhook endpoints, up from 20, so one account can fan error and event deliveries out to more boards and channels.
- The GitHub setup page now pages through installations with more than 100 repositories, so large organizations can bind any repository instead of only the first hundred.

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
