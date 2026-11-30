# webhooks-handler

A single Go service that receives all of Logto's outbound HTTP integrations:

- **Connectors** (email/SMS plugins) — relayed to SMTP / Mobica SMS, authenticated by a shared bearer token. Served under `/connectors/*`.
- **Hooks** (Logto Webhooks feature) — authenticated by an HMAC-SHA256 signature over the raw body (`logto-signature-sha-256` header), verified against a per-hook signing key.

Each surface is a self-contained package under `internal/`. The binary only registers the routes whose config is present, so it can run as connectors-only, hooks-only, or both.

## Docs

- [`CONTEXT.md`](./CONTEXT.md): the domain glossary (Participant, Participant Code, Surface, Handler, Webhook Event, Outcome, …). Use these terms in code, issues and commits.
- [`docs/adr/`](./docs/adr): why the non-obvious decisions were made.
- [`docs/openapi.yaml`](./docs/openapi.yaml): the audit log API spec.

## Routes

| Method | Path                        | Auth   | Purpose                                                   |
| ------ | --------------------------- | ------ | --------------------------------------------------------- |
| GET    | `/version`                  | none   | Build info / Railway healthcheck                          |
| POST   | `/connectors/email`         | bearer | Logto email connector → SMTP                              |
| POST   | `/connectors/sms`           | bearer | Logto SMS connector → Mobica (Bulgarian mobiles only)     |
| POST   | `/hooks/user-identity-sync` | HMAC   | Identity Sync: derive `name` and enforce `username`       |
| POST   | `/hooks/user-backup`        | HMAC   | Deleted User Backup: store the user on `User.Deleted`     |
| GET    | `/audit-log[?…]`            | bearer | Audit log API for SELIA                                   |

## The `user-identity-sync` hook (Identity Sync)

> Formerly `user-name-sync`. Audit Entries written before the rename keep `handler = 'user-name-sync'`; they are not migrated.

Keeps two top-level Logto user columns consistent:

```
name     = join(" ", profile.givenName, profile.middleName, profile.familyName)
username = "pc" + customData.participantCode     # only for Participants
```

- **`name`** is only written when the joined profile name is non-empty. An existing name is never wiped.
- **`username`** is enforced for every user with a `participantCode` (written by SELIA). Any other value is overwritten, including one set by hand ([ADR 0002](./docs/adr/0002-username-is-enforced-from-participant-code.md)). Users without a code keep their username. A code that would yield an invalid Logto username is skipped.

A successful patch records the values it wrote in the audit `detail`, e.g. `patched name="Иван Петров", username="pc123"`.

The handler responds 200 immediately and does the fetch and PATCH in the background ([ADR 0001](./docs/adr/0001-respond-early-except-deleted-user-backup.md)).

### Why a hook?

Logto stores `name` (a top-level column) and `profile.{givenName,middleName,familyName}` (inside the `profile` jsonb) independently. There is no built-in "derived field" mechanism, so an external listener keeps them in sync regardless of where the change came from (UI sign-up, account settings, Console, or Management API).

### Logto webhook setup

In **Console → Webhooks**, create a webhook pointing at:

```
https://<this-service>/hooks/user-identity-sync
```

Subscribe it to these events:

- `PostRegister` — fires after UI sign-up, when the profile name fields are first collected.
- `User.Data.Updated` — fires on any user data mutation (profile update, Management API PATCH such as SELIA writing the `participantCode`, etc.).
- `User.Created` — fires when a user is created through the Console or Management API.

Any other Webhook Event is acknowledged and audited as `skipped`.

Copy the webhook's **Signing Key** from the webhook detail page into `USER_IDENTITY_SYNC_SIGNING_KEY`.

### Loop guard

Patching `name`/`username` is itself a user update and re-fires `User.Data.Updated`. The webhook payload carries no `profile`, so the handler always fetches the current user through the Management API, computes the desired values, and only PATCHes the fields that differ ([ADR 0003](./docs/adr/0003-read-users-through-management-api.md)). When our own write re-fires the hook, it re-fetches, finds the values equal and stops, so each real change causes at most one extra cycle. Those re-fires appear in the audit log as `no_op` ("name already synced", "username already synced").

### M2M application

The hook needs a Management API access token. Create an M2M application in **Console → Applications** and assign it a role with the `all` permission on the built-in **Logto Management API** resource. Put its ID/secret in `LOGTO_M2M_CLIENT_ID` / `LOGTO_M2M_CLIENT_SECRET` and the Logto endpoint in `LOGTO_ENDPOINT`.

The `LOGTO_M2M_RESOURCE` is the Management API resource indicator — **not** derived from `LOGTO_ENDPOINT`. For self-hosted (OSS) Logto it is typically `https://default.logto.app/api`. Verify in Console → API resources → Management API.

When deployed in the same Railway project as Logto, set `LOGTO_ENDPOINT` to the internal Railway URL (`http://logto.railway.internal:<port>`) to avoid egress fees and reduce latency. The resource indicator must stay as the public URL.

## The `user-backup` hook (Deleted User Backup)

Once Logto deletes a user, the Management API no longer returns their data. This hook stores the raw user entity from the `User.Deleted` payload in the `deleted_users` table, exactly as Logto sent it.

Unlike the other handlers it works **synchronously**: a failed insert responds 5xx so Logto retries the delivery ([ADR 0001](./docs/adr/0001-respond-early-except-deleted-user-backup.md)). Retries are deduplicated on `(logto_user_id, sha256(data))` and audited as `no_op`.

### Logto webhook setup

In **Console → Webhooks**, create a separate webhook pointing at `https://<this-service>/hooks/user-backup`, subscribe it to `User.Deleted` only, and copy its **Signing Key** into `USER_BACKUP_SIGNING_KEY`. It needs no M2M credentials.

```sql
-- Look up a deleted user
select deleted_at, data from deleted_users where logto_user_id = '<userId>' order by deleted_at desc;
```

> Open question: backups are kept indefinitely. There is no retention or GDPR erasure process yet.

## Audit logging

Every request to `/connectors/*` and `/hooks/*` is recorded in the `audit_log` table of a dedicated Postgres instance (`DB_URL`). Audit writes are best-effort and never affect the response. The same database holds `deleted_users` ([ADR 0004](./docs/adr/0004-dedicated-postgres-for-audit-and-backups.md)). The `outcome` values are defined in [`CONTEXT.md`](./CONTEXT.md#audit). Each row captures:

| Column        | Description                                           |
| ------------- | ----------------------------------------------------- |
| `received_at` | When the request was received (UTC)                   |
| `surface`     | `connector` or `hook`                                 |
| `handler`     | `email`, `sms`, `user-identity-sync`, etc.            |
| `event`       | The Trigger: Webhook Event (hooks) or Message Type (connectors); exposed as `trigger` by the API |
| `subject`     | User ID (hooks) or recipient email/phone (connectors); SMS phones are stored normalised (`359876628611`), with the number as entered in `detail` when it differed |
| `logto_user_id` | Logto User ID: set on insert for hooks, via Linking for connectors |
| `logto_user_id_checked_at` | When the Resolver last looked the recipient up (connectors) |
| `outcome`     | `success`, `no_op`, `skipped`, `failed`, `rejected`   |
| `detail`      | Error message, skip reason, or new value              |
| `duration_ms` | Async work duration (NULL if no async work)           |
| `status_code` | HTTP status returned to the caller                    |
| `app_sha`     | Git sha of the build that handled the request         |

### Migrations

Migrations are embedded in the binary (via `embed.FS`) and run automatically on startup using [golang-migrate](https://github.com/golang-migrate/migrate). No manual migration step is needed — the service applies the schema before accepting requests.

Migration SQL files live in `internal/db/migrations/` as versioned `{N}_{name}.up.sql` / `{N}_{name}.down.sql` pairs. To add a new migration, create the next numbered pair and redeploy.

### Querying the audit log

```sql
-- Recent requests
select * from audit_log order by received_at desc limit 50;

-- Failed operations
select * from audit_log where outcome = 'failed' order by received_at desc;

-- Everything for one user (hooks + linked connector entries)
select * from audit_log where logto_user_id = '<userId>' order by received_at desc;

-- Connector entries not linked to a user yet
select * from audit_log where surface = 'connector' and logto_user_id is null order by received_at desc;
```

## Linking connector entries to users

Connector requests only carry a Recipient (email/phone), so their Audit Entries get a `logto_user_id` afterwards, through **Linking** ([ADR 0005](./docs/adr/0005-linking-connector-entries-to-users.md)):

- **From hooks.** Identity Sync and User Backup know the user's primary email/phone, so they link every still-unlinked connector entry with those Recipients, with no time limit.
- **Through the Resolver.** A background job takes up to 25 due Recipients (unlinked entries in the last 7 days, not checked in the last 10 minutes), never-checked first, and searches Logto by `primaryEmail`/`primaryPhone`. It runs again after 1 minute while more than 25 are due, otherwise after 10 minutes. It logs `resolver: started` on boot and a `resolver: run` summary after every run (`due`, `checked`, `linked`, `linkedEntries`, `unmatched`, `failed`, `backlog`, `nextRunIn`), plus one `resolver: linked` line per match. On a unique match it links all unlinked entries with that Recipient, including older ones. It runs whenever the `LOGTO_*` M2M credentials are set.

A linked entry never changes owner, and `deleted_users` is never searched. Recipients are compared through the `recipient_key()` SQL function: emails case-insensitively, phones as E.164 digits.

## Audit log API

`GET /audit-log` serves SELIA. It is registered only when `AUDIT_API_TOKEN` is set, and the caller must send `Authorization: Bearer <AUDIT_API_TOKEN>`. The full contract, with every parameter and enum value, is in [`docs/openapi.yaml`](./docs/openapi.yaml).

It returns one page of Audit Entries, newest first, with the total match count:

```json
{ "entries": [{ "id": 1, "received_at": "…", "surface": "connector", "handler": "sms", "trigger": "SignIn",
                "subject": "359888123456", "logto_user_id": "ab12cd34", "outcome": "success", "detail": null,
                "duration_ms": 420, "status_code": 200, "app_sha": "2a4b614" }],
  "total": 1, "page": 1, "size": 50 }
```

| Parameter                                             | Meaning                                                                  |
| ----------------------------------------------------- | ------------------------------------------------------------------------ |
| `page`, `size`                                        | 1-based page; `size` 1–100, default 50                                   |
| `surface`, `handler`, `trigger`, `outcome`, `logto_user_id` | Exact match; repeat a parameter to match any of its values         |
| `q`                                                   | Logto User ID equals `q`, or Subject contains `q` (case-insensitive); at least 3 characters |
| `from`, `to`                                          | RFC 3339; `received_at` in `[from, to)`                                  |
| `unlinked=true`                                       | Only Unlinked entries (Connector entries with no Logto User ID yet)      |

Different parameters combine with AND. `surface` and `outcome` are validated; `handler` and `trigger` are open sets, so an unknown value just matches nothing. Invalid parameters get a 400 with `{"error": "…"}`.

**When you add or rename a Handler, Message Type, Webhook Event, Surface or Outcome, update `docs/openapi.yaml`.** Each place in the code that defines one carries a reminder.

## Setup

```bash
cd webhooks-handler
cp .env.example .env   # fill in your values
go run .
```

The dev build (without the `production` tag) auto-loads `.env` from the working directory.

### Tests

```bash
go test ./...
```

The tests that need a database (`recipient_key`, Linking, the Resolver and the audit log queries) are skipped unless `TEST_DB_URL` points at a disposable Postgres. They truncate `audit_log`, so run them serially:

```bash
docker run -d --rm --name wh-test-pg -e POSTGRES_PASSWORD=test -p 55432:5432 postgres:17-alpine
TEST_DB_URL='postgres://postgres:test@localhost:55432/postgres?sslmode=disable' go test -count=1 -p 1 ./...
```

## Deploy (Railway)

The service runs on Railway as `Logto Webhooks Handler`, in the same Railway project as Logto. Configure the Railway service with:

- **Builder:** Dockerfile (`webhooks-handler/Dockerfile`, root directory `webhooks-handler`)
- **Healthcheck path:** `/version` (timeout 30 s)
- **Restart policy:** on failure
- **Replicas:** 1, app sleeping off
- **Variables:** the env vars from `.env.example`

No deploy workflow is active in this repo. [`.github/workflow-examples/deploy-webhooks-handler.yml`](../.github/workflow-examples/deploy-webhooks-handler.yml) is an example that deploys on every push to `main` that touches this directory, after the tests pass. It needs a `RAILWAY_TOKEN` repository secret; the comment at its top says how to enable it.

Provision a separate Railway Postgres service for the audit database and set its connection string as `DB_URL`. Use the internal Railway URL (`postgresql://...@audit-db.railway.internal:5432/...`) to avoid egress fees.
