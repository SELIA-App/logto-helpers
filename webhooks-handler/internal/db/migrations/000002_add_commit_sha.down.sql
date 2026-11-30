alter table audit_log
  drop column if exists commit_sha;
