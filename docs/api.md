# Raises API

Source: [github.com/raisestracker/raises](https://github.com/raisestracker/raises).

All request and response bodies are JSON. Agent endpoints use `Authorization: Bearer $RAISES_AGENT_TOKEN`; ingestion uses the project credential instead.

## Bootstrap

`POST /v1/bootstrap/exchange`

```json
{"token":"boot_…","name":"My coding agent"}
```

Returns an account-scoped agent key once. Bootstrap credentials expire after ten minutes and cannot be reused.

## Account keys

Create one account key per automation host in the settings UI (tick "Account key"). Its token manages agent keys without another browser round-trip:

- `POST /v1/agent-keys` with `{"name":"SuperReception prod"}` mints a new ordinary agent key. Returns `{"token":"raises_agent_…","key":{…}}`; the token is shown once.
- `GET /v1/agent-keys` lists keys, including which account key minted each one (`minted_by_key_id`).
- `DELETE /v1/agent-keys/:id` revokes a key.

All three routes require an account key: ordinary agent keys get `403`, unknown tokens get `401`. Revoking an account key leaves the keys it minted usable. Minted keys count toward the same 100-key account limit.

Key authority: an account key also works as an ordinary agent key on the data plane (every other endpoint in this document), reaching exactly the projects its account owns — the same set any other key of that account reaches. It never grants cross-account access: all data-plane reads and writes scope by the authenticated account. Management stays one-directional: ordinary keys cannot mint, list, or revoke keys.

## Projects

- `GET /v1/projects?archived=1`
- `POST /v1/projects` with `{"name":"Widget","slug":"widget"}`
- `GET /v1/projects/:id`
- `PATCH /v1/projects/:id` with `{"name":"New display name"}`
- `POST /v1/projects/:id/archive`
- `POST /v1/projects/:id/restore`
- `POST /v1/projects/:id/ingestion-tokens`
- `DELETE /v1/projects/:id/ingestion-tokens/:token_id`
- `GET /v1/projects/:id/browser-keys`
- `POST /v1/projects/:id/browser-keys` with `{"origins":["https://example.com"]}`
- `POST /v1/projects/:id/browser-keys/:key_id/revoke` (or `DELETE /v1/projects/:id/browser-keys/:key_id`)

Project deletion is intentionally unavailable. Archiving is reversible and disables ingestion.

## GitHub

- `GET /v1/github/repositories`
- `PUT /v1/projects/:id/github-repository` with `{"repository_id":123}`
- `DELETE /v1/projects/:id/github-repository`

The repository must belong to a GitHub App installation connected by the signed-in account owner.

## Exceptions

`POST /v1/notices` uses a project ingestion token:

```json
{
  "env": "production",
  "revision": "abc123",
  "handled": true,
  "error": {
    "class": "*errors.errorString",
    "message": "import failed",
    "backtrace": ["app/internal/importer/run.go:42 in example.com/widget/internal/importer.Run"]
  },
  "context": {"import_id": 7}
}
```

Backtrace entries beginning with `app/` identify application frames for grouping. Raises groups notices by error class and the first application frame.

- `GET /v1/errors?app=widget&unacked=1` (flat array, unchanged)
- `GET /v1/errors?app=widget&status=open&page=1&per_page=25` returns `{errors, page, page_size, total, pages}`. `status` is `open` (not acknowledged), `acknowledged`, `fixed` (the linked GitHub issue was closed) or `all`; suppressed errors appear only under `all`. Each error carries a `status` field and, when fixed, `resolved_at`. `per_page` defaults to 25 (max 100). `status=suppressed` lists only suppressed errors. Search facets (any of them selects this paged shape): `q` matches a literal, case-insensitive substring of class, message or location (`%`, `_` and `\` are not wildcards; capped at 128 characters), `env` is an exact environment, and `sort` is `last_seen` (default), `count` or `first_seen` (anything else is `400`).
- `GET /v1/errors/:id`
- `GET /v1/errors/:id/notices?limit=5`
- `POST /v1/errors/:id/ack`

An agent key can access only projects owned by its GitHub account. The API returns `429` with `Retry-After` when a rate or account limit is reached.

## Browser errors

`POST /v1/browser/errors?key=raises_browser_...` takes uncaught errors from web pages. It is normally called by `https://raises.dev/browser.js`:

```html
<script src="https://raises.dev/browser.js" data-key="raises_browser_..." data-release="v123" async></script>
```

The body is JSON (sent as `text/plain` so no CORS preflight is needed):

```json
{"kind":"error","name":"TypeError","message":"x is not a function","stack":"at f (https://example.com/app.js:1:2)","path":"/play","release":"v123","ua":"Mozilla/5.0 ..."}
```

Other fields are ignored. The `Origin` header must exactly match one of the key's origins (`403` otherwise, with no CORS headers); a revoked or unknown key gets `401`. Query strings and fragments are stripped from `path` and stack URLs before storage. Reports from browser extensions and bare `Script error.` messages return `202 {"status":"ignored"}`. Stored reports return `202 {"status":"stored"|"grouped"}` and no error data.

Limits: 60 reports/minute per key, 10/minute per IP and key, 8 KiB body (`413`), 2,000/day per project, and 100 unresolved groups in `env=browser` per project (`429` with `Retry-After`). These budgets are separate from server ingestion's rate limits, but browser groups count toward the account-wide group quota. Because the key is public and `Origin` can be forged outside a browser, a copied key can use up a project's browser budget; revoke it and create a new one.

Grouping uses the error class, the message with numbers and quoted values blanked, and the first stack frame's file name without its build hash (`index-BX4k2s9a.js` and `app.js?v=7` both group as their base name). Line and column are ignored.

## Informational events

`POST /v1/events` uses a project ingestion token:

```json
{
  "env": "production",
  "revision": "abc123",
  "level": "info",
  "message": "Import finished",
  "source": "nightly-import",
  "context": {"imported": 412, "skipped": 3}
}
```

`message` is required and limited to 2,000 characters. `level` defaults to `info` and accepts `info`, `warning`, or `error`. `source` is optional and limited to 120 characters. `env` is limited to 100 characters, `revision` to 200, and context to 64 KB of JSON.

Agent endpoints:

- `GET /v1/events?project=widget&level=info&since=2026-08-16T00:00:00Z&limit=50`
- `GET /v1/events/:id`

Events are account-scoped and retained for 30 days, with a maximum of the newest 10,000 events per account. They do not participate in exception grouping, acknowledgement, or GitHub issue creation.

## Outbound webhooks

An account can have up to 100 webhook endpoints, including inactive endpoints. Delete an endpoint before creating another when the account reaches the limit. All routes require an agent token.

- `GET /v1/webhook-endpoints`
- `POST /v1/webhook-endpoints` with `{"url":"https://example.com/raises","events":["notice.created"],"authorization_header":"Authorization","authorization_value":"Bearer destination-secret"}`
- `PATCH /v1/webhook-endpoints/:id` with the complete replacement `url`, `events`, and `active` values. Omit both authorization fields to preserve the current header. Provide both to replace it. Send both as empty strings to clear it. Omit `project_ids` to keep the endpoint's projects; send a list to replace them, or `[]` for every project.
- `DELETE /v1/webhook-endpoints/:id`
- `POST /v1/webhook-endpoints/:id/rotate-secret`
- `POST /v1/webhook-endpoints/:id/test`
- `GET /v1/webhook-deliveries?state=dead&limit=50`
- `POST /v1/webhook-deliveries/:id/retry`

`project_ids` (optional, on create and update) limits an endpoint to those projects of the account, for example one endpoint per project pointing at that project's own board or channel. Without it, or with `[]`, an endpoint hears every project. An id that is not one of the account's projects is a `400`. Endpoint responses include `project_ids`.

Supported subscriptions are `notice.created`, `error.created`, `error.regressed`, `github_issue.opened`, and `github_issue.reopened`. `webhook.test` is emitted only by the test route. Omitting `events` subscribes to all non-test events.

Create and rotation responses return `signing_secret` once. Raises encrypts endpoint URLs, signing secrets, and authorization values at rest. Store the signing secret immediately; list responses never include it.

A destination that requires authentication can use `authorization_header` and `authorization_value`. Provide both fields together. The value is the complete HTTP header value, including an authentication scheme when required. For example:

```json
{
  "url": "https://example.com/raises",
  "authorization_header": "Authorization",
  "authorization_value": "Bearer destination-secret"
}
```

For a custom secret header, use `"authorization_header":"X-Webhook-Secret"` and put the raw secret in `authorization_value`. Raises returns the configured header name as `authorization_header` but never returns its value. Raises rejects hop-by-hop headers, payload headers, `User-Agent`, and `X-Raises-*` headers because it controls them.

Each request is an HTTPS `POST` with this envelope:

```json
{
  "id": "obe_…",
  "type": "notice.created",
  "created_at": "2026-08-16T12:00:00Z",
  "project": {"id": "prj_…", "name": "Widget"},
  "data": {"notice": {"message": "Import finished"}}
}
```

Headers are `X-Raises-Delivery`, `X-Raises-Event`, `X-Raises-Timestamp`, and `X-Raises-Signature`, plus the configured authorization header when present. Verify `X-Raises-Signature` as lowercase hex HMAC-SHA256 using the exact request body and this signed value:

```text
<X-Raises-Timestamp>.<raw request body>
```

The signature header is `v1=<hex digest>`. Reject stale timestamps and compare signatures in constant time. Raises accepts HTTPS endpoints on port 443 only, blocks private and local destination addresses, does not follow redirects, retries transient network responses with backoff, and moves a delivery to dead-letter state after 20 attempts. Completed and dead delivery history is retained for 30 days.
