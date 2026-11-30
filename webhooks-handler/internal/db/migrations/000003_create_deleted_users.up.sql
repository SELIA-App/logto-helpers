-- Backup of deleted Logto users, captured by the /hooks/user-backup
-- webhook (event: User.Deleted). Once Logto deletes a user, the Management
-- API no longer returns their data, so this table is the only record.

create table if not exists deleted_users (
  id         bigserial   primary key,

  -- When the deletion webhook was received (server time, UTC).
  deleted_at timestamptz not null default now(),

  -- The Logto user id, from the payload entity or the route params.
  user_id    varchar(64) not null,

  -- The raw user entity exactly as Logto sent it in the webhook payload.
  -- Whatever fields Logto includes (id, username, primaryEmail, name,
  -- profile, customData, ...) are preserved losslessly.
  data       jsonb       not null,

  -- SHA-256 of the raw entity. Logto retries webhooks that got a non-2xx;
  -- a retry of the same deletion is deduplicated on (user_id, data_sha)
  -- instead of storing a second identical row.
  data_sha   char(64)    not null,

  unique (user_id, data_sha)
);

create index if not exists deleted_users__user_id    on deleted_users (user_id, deleted_at desc);
create index if not exists deleted_users__deleted_at on deleted_users (deleted_at desc);
