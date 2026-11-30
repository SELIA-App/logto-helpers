-- Linking: every Audit Entry and Deleted User Backup carries the Logto
-- User ID it belongs to, under the same column name (see
-- docs/adr/0005-linking-connector-entries-to-users.md).

-- deleted_users: rename user_id -> logto_user_id for consistency.
alter table deleted_users rename column user_id to logto_user_id;
alter index if exists deleted_users__user_id rename to deleted_users__logto_user_id;

-- audit_log: the Logto User ID the entry belongs to. Hooks write it on
-- insert; Connector entries only carry a Recipient and get it later via
-- Linking. Once set it is never overwritten.
alter table audit_log add column if not exists logto_user_id varchar(64);

-- When the Resolver last looked this entry's Recipient up in Logto. Used to
-- rotate through unlinked Recipients so ones that never match cannot block
-- the rest. NULL = never checked.
alter table audit_log add column if not exists logto_user_id_checked_at timestamptz;

-- Backfill: a Hook entry's subject is the Logto User ID by definition.
update audit_log
   set logto_user_id = subject
 where surface = 'hook'
   and subject is not null
   and logto_user_id is null;

-- recipient_key normalises a Recipient (or a User's primary email/phone) so
-- equal addresses compare equal: emails are lower-cased; phones are reduced
-- to E.164 digits with a leading 00 and the Bulgarian trunk 0 after 359
-- removed ("+359 0888 123 456" -> "359888123456"), mirroring sms.ParsePhone.
create or replace function recipient_key(r text) returns text
language sql immutable parallel safe as $$
  select case
    when r is null or btrim(r) = '' then null
    when position('@' in r) > 0 then lower(btrim(r))
    else regexp_replace(
           regexp_replace(regexp_replace(r, '\D', '', 'g'), '^00', ''),
           '^3590', '359')
  end
$$;

create index if not exists audit_log__logto_user_id
  on audit_log (logto_user_id, received_at desc)
  where logto_user_id is not null;

-- Linking looks up unlinked Connector entries by normalised Recipient.
create index if not exists audit_log__unlinked_recipient
  on audit_log (recipient_key(subject), received_at)
  where logto_user_id is null and surface = 'connector';
