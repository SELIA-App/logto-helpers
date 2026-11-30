# webhooks-handler

The service that receives every outbound HTTP integration of SELIA's self-hosted Logto instance: it delivers verification codes to people and keeps Logto users consistent with SELIA's own rules, recording each request it handles.

## Language

### People and identity

**User**:
An account in Logto. Not every User is a Participant (staff and admins are Users too).
_Avoid_: Account, member

**Participant**:
A User who has registered for at least one Event through SELIA, and therefore has a Participant Code.
_Avoid_: Attendee, registrant

**Participant Code**:
The identifier SELIA assigns to a Participant on their first Event registration and writes into the User's `customData.participantCode`.
_Avoid_: PC, participant id

**SELIA**:
The Event registration system; the source of truth for Participant Codes.

**Event**:
An activity that Participants register for in SELIA. Never a Logto notification — that is a Webhook Event.
_Avoid_: Activity, programme

**Display Name**:
The User's top-level `name`, always derived from the profile's given, middle and family names.
_Avoid_: Full name, name (unqualified)

**Username**:
The User's Logto `username`; for a Participant it is always `pc` followed by their Participant Code.
_Avoid_: Login, handle

### Logto integrations

**Connector**:
A Logto email or SMS plugin that hands this service a verification code to deliver to a Recipient.
_Avoid_: Bridge, provider

**Hook**:
A Logto Webhook subscription that notifies this service of Webhook Events about Users.
_Avoid_: Webhook (for the subscription), callback

**Surface**:
The kind of Logto integration a request came through: Connector or Hook.

**Handler**:
One endpoint within a Surface (`email`, `sms`, `user-identity-sync`, `user-backup`).

**Webhook Event**:
A named Logto notification delivered to a Hook, such as `PostRegister`, `User.Data.Updated` or `User.Deleted`.
_Avoid_: Event (reserved for SELIA Events)

**Message Type**:
Logto's reason for sending a verification code (`SignIn`, `Register`, `ForgotPassword`, `Continue`, `Generic`); it selects the wording of the email or SMS.
_Avoid_: Template, usage type

**Recipient**:
The email address or phone number a Connector delivers a code to. Phone Recipients must be Bulgarian mobile numbers (+3598…) — a business rule, not a carrier limitation.
_Avoid_: To, destination

### What the Hooks do

**Identity Sync**:
Keeping a User's Display Name and Username consistent with their profile and Participant Code; served by the `user-identity-sync` Handler.
_Avoid_: Name sync, user-name-sync (its former name)

**Deleted User Backup**:
The last copy of a User's data, captured from the `User.Deleted` Webhook Event because Logto keeps nothing after deletion.
_Avoid_: Tombstone, archive

### Audit

**Audit Entry**:
The record of one request this service handled: its Surface, Handler, Trigger, Subject and Outcome.
_Avoid_: Log line

**Trigger**:
Why a request reached this service: the Webhook Event that fired a Hook, or the Message Type a Connector was asked to send a code for.
_Avoid_: Event (reserved for SELIA Events), reason (that is what `detail` explains), cause

**Subject**:
Whom an Audit Entry concerns, in the request's own terms: a Recipient for Connectors, a User id for Hooks.

**Logto User ID**:
The id of the Logto User an Audit Entry or Deleted User Backup belongs to. Hook entries carry it from the start; Connector entries only get it through Linking.
_Avoid_: User id (unqualified), subject (for this meaning)

**Linking**:
Attaching a Logto User ID to Connector Audit Entries whose Recipient is that User's primary email or phone. Once linked, an entry never changes owner, even if the Recipient later belongs to someone else.
_Avoid_: Resolution, matching, backfill

**Unlinked**:
A Connector Audit Entry that has no Logto User ID yet. Hook entries without one are never Unlinked: Linking cannot reach them.
_Avoid_: Orphan, unresolved

**Resolver**:
The periodic job that Links recent Connector Audit Entries by looking their Recipients up in Logto.
_Avoid_: Backfiller, worker

**Outcome**:
How a request ended, exactly one of:
- **Rejected**: refused before any work began (wrong method, unreadable body, invalid Recipient).
- **Skipped**: a valid request this Handler deliberately does not act on (irrelevant Webhook Event, no User id).
- **No-op**: the work was attempted and the desired state already held.
- **Failed**: the work was attempted and a downstream system (SMTP, Mobica, Logto, the database) failed.
- **Success**: the work was done.
_Avoid_: Status, result
