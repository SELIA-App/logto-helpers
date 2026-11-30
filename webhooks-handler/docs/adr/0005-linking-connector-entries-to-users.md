# Linking Connector Audit Entries to Users

Connector requests carry only a Recipient, never a Logto User ID, and often arrive before the User exists. For example, a registration code is sent before the User is created, and a failed sign-up may succeed weeks later. So a Connector Audit Entry gets its Logto User ID afterwards, through Linking. Linking happens in two ways:

1. **From Hooks.** Every Hook that knows a User links all still-unlinked entries whose Recipient matches that User's primary email or phone, with no time limit. Identity Sync reads the User from Logto; Deleted User Backup reads the User from the payload.
2. **Through the Resolver.** The Resolver takes up to 25 distinct unlinked Recipients seen in the last 7 days and looks each one up in Logto. A Recipient that did not match is not due again for 10 minutes, and those checked least recently go first, so Recipients that never match cannot block the rest. While more than 25 are due it runs every minute, otherwise every 10 minutes. On a match it links **every** unlinked entry with that Recipient, including entries older than 7 days.

Linking never overwrites an existing link. The entries of a deleted User stay with that User even after someone re-registers with the same email or phone. For the same reason, Linking never searches `deleted_users`. A Recipient can belong to only one live User at a time, but over time it can belong to several. Searching old backups would attach entries to the wrong person.

Recipients are compared in normalised form: emails case-insensitively, phones as E.164 digits (`+359 0888…` equals `359888…`).

## Consequences

- An entry whose Recipient never becomes a User (a typo, an abandoned sign-up) stays unlinked. That is expected, not an error.
- Every Hook that learns about a User should Link. This is part of the definition of done for a new Hook.
