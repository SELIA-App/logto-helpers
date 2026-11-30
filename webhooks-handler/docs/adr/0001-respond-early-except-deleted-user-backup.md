# Respond 200 immediately, except for Deleted User Backup

Logto aborts Connector requests after 10 seconds and times out Webhook deliveries too, while SMTP, Mobica and the Management API can be slower than that. So the Connectors and Identity Sync validate the request, respond 200 straight away and do the work in the background. Their failures show up only as `failed` Audit Entries. Logto never retries them, which is fine: a lost code can be re-requested, and the next Webhook Event re-syncs the User.

Deleted User Backup deliberately breaks this rule. It writes synchronously and responds 5xx when the insert fails, so Logto retries the delivery. After deletion, the Webhook Event payload is the only copy of the User that will ever exist, so losing it cannot be recovered. Retries are deduplicated on (user id, SHA-256 of the raw entity), and a repeated delivery is recorded as `no_op`.

## Consequences

- When you add a Handler, decide which side it is on. If the work can be redone later, respond early. If the payload is the only copy of the data, write synchronously and let Logto retry.
- Background work uses `context.Background()`, not the request context, because the request context is cancelled once we respond.
- Open question: Deleted User Backups are kept indefinitely. There is no retention period yet and no process for GDPR erasure requests.
