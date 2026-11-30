# A dedicated Postgres for Audit Entries and Deleted User Backups

Audit Entries and Deleted User Backups go to the service's own Postgres instance (`DB_URL`), not to Logto's database. Logto owns its schema and changes it on upgrades. Its deletion would also cascade, defeating the purpose of a backup. Keeping our tables separate lets us migrate them freely and keeps the backups beyond Logto's reach.

The schema is managed with golang-migrate. The migrations are embedded in the binary and applied on startup, before the server accepts requests.

## Consequences

- `DB_URL` is required even for a deployment that only handles Connectors.
- Writing an Audit Entry is best-effort: a failed write is logged and never affects the response. A Deleted User Backup insert is not best-effort; see [ADR 0001](./0001-respond-early-except-deleted-user-backup.md).
- A schema change is a new numbered `up`/`down` migration pair in `internal/db/migrations/`. Never edit a migration that has already been applied.
