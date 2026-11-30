-- Audit log for incoming webhook/connector requests processed by webhooks-handler.
-- Each row records one request: who triggered it, what surface handled it,
-- what action was taken, and the outcome.

-- Enum: which Logto integration feature sent this request.
do $$ begin
  create type audit_surface as enum ('connector', 'hook');
exception when duplicate_object then null; end $$;

-- Enum: outcome of processing the request.
do $$ begin
  create type audit_outcome as enum ('success', 'no_op', 'skipped', 'failed', 'rejected');
exception when duplicate_object then null; end $$;

create table if not exists audit_log (
  id          bigserial   primary key,

  -- When the request was received (server time, UTC).
  received_at timestamptz not null default now(),

  -- Which surface handled this request.
  surface     audit_surface not null,

  -- The specific handler, e.g. "email", "sms", "user-name-sync".
  -- varchar (not enum) because new handlers can be added without a migration.
  handler     varchar(64) not null,

  -- The Logto event name for hooks (e.g. "PostRegister", "User.Data.Updated"),
  -- or the connector message type for connectors (e.g. "SignIn", "Register").
  -- NULL when not applicable.
  event       varchar(128),

  -- The Logto user ID this request concerned (hooks), or the recipient
  -- for connectors (email address / phone). NULL when not applicable.
  subject     varchar(256),

  -- Outcome of processing.
  outcome     audit_outcome not null,

  -- Human-readable detail: error message, skip reason, or the new value
  -- (e.g. the synced name). NULL on plain success.
  detail      text,

  -- Duration of the async work in milliseconds. NULL when no async work
  -- was performed (rejected/skipped before dispatching).
  duration_ms integer,

  -- The HTTP status code returned to the caller (100–599 fits in smallint).
  status_code smallint    not null
);

create index if not exists audit_log__received_at    on audit_log (received_at desc);
create index if not exists audit_log__surface_handler on audit_log (surface, handler, received_at desc);
create index if not exists audit_log__subject        on audit_log (subject, received_at desc) where subject is not null;
create index if not exists audit_log__outcome        on audit_log (outcome, received_at desc);
