# A Participant's Username is enforced, not just initialised

For every User with a Participant Code, Identity Sync sets the Username to `pc` + Participant Code and **overwrites** any other value, including one an admin set by hand. SELIA is the source of truth for Participant Codes. A Username that drifted from the code would break the link between the Logto User and the SELIA Participant, so we chose enforcement over "only fill in when empty".

Users without a Participant Code (staff, admins) keep whatever Username they have. A code that would produce an invalid Logto Username (Logto requires letters, digits and underscores, with no leading digit) is left untouched, and the reason is recorded in the Audit Entry.

## Consequences

- To change a Participant's Username, change their Participant Code in SELIA. Editing it in the Logto Console will be reverted on the next Webhook Event.
