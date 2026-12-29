# Privacy — Raises

Raises is operated by LaBounty Labs, LLC. Questions about this page go to support@labountylabs.com.

## Error reports

Your applications send exception reports to Raises using a project ingestion token. Each report carries the app name, environment, code revision, whether the exception was handled, the exception class and message, a backtrace, and whatever context and request fields your app attaches. Raises groups recurrences of the same failure so your agent can investigate, fix, and acknowledge the group. Do not put secrets in report fields; anything your app sends is stored as report evidence.

## Account details

Signing in uses GitHub OAuth. Raises stores your GitHub user ID, login, display name, and avatar URL, plus the projects, agent keys, and ingestion tokens you create. If you connect the optional GitHub App, Raises also stores the installation and repository names needed to file automatic issues for new error groups. Revoking a key or token stops its access immediately; unbinding a repository stops new issues for it.

## Cookies

The dashboard uses a session cookie to keep you signed in and short-lived cookies to protect forms against forgery. Session cookies are HttpOnly and SameSite Lax. Raises sets no advertising or cross-site tracking cookies of its own.

## Logs

The Raises application's own request logs record the HTTP method, path and duration, not IP addresses. It uses IP addresses briefly for rate limiting and doesn't store them.

## Outside services

GitHub handles sign-in and, when connected, issue filing, under GitHub's own policies. Traffic to raises.dev passes through Cloudflare, which processes visitors' IP addresses to deliver and protect the site. Public pages load a stylesheet from Google Fonts. Google Analytics loads only when this deployment configures a measurement ID. Webhook endpoints you configure receive event data at the URLs you choose. Optional email reports go through Amazon SES and optional notifications go through ntfy, only when enabled. The service runs on infrastructure managed by LaBounty Labs, and its data lives in a SQLite database file on the application server.

## Your data

Email support@labountylabs.com with questions about your data or account. Use of the service is governed by the [Terms](https://raises.dev/terms).

Updated December 29, 2026.
