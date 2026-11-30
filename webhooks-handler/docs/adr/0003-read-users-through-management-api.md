# Identity Sync reads the User through the Management API, not the payload

Logto's Webhook Event payload does not include the User's `profile`, and its shape varies by event: the id can be in `userId`, `user.id`, `data.id` or `params.userId`. So Identity Sync takes only the user id from the payload, fetches the full User through the Management API as an M2M application, computes the desired Display Name and Username, and PATCHes only the fields that differ.

Comparing against the stored values is also the loop guard. Our own PATCH re-fires `User.Data.Updated`, the re-fetch finds nothing to change, and the chain stops after at most one extra cycle per real change.

## Consequences

- Identity Sync needs M2M credentials with the `all` scope on the Management API, and it depends on Logto being reachable.
- Identity Sync never writes an empty Display Name. If all profile name parts are empty, the stored name is left untouched.
- Deleted User Backup cannot use this approach: the User no longer exists in Logto. See [ADR 0001](./0001-respond-early-except-deleted-user-backup.md).
