-- Records which build of webhooks-handler handled each request.
-- Existing rows are backfilled with the short sha of the build that
-- was running before this column existed; the default is then dropped
-- so future inserts must provide the value explicitly from buildinfo.

alter table audit_log
  add column if not exists app_sha varchar(40) default '75a6217';

alter table audit_log
  alter column app_sha drop default;
