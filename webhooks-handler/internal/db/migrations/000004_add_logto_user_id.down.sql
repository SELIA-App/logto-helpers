drop index if exists audit_log__unlinked_recipient;
drop index if exists audit_log__logto_user_id;
drop function if exists recipient_key(text);
alter table audit_log drop column if exists logto_user_id_checked_at;
alter table audit_log drop column if exists logto_user_id;

alter index if exists deleted_users__logto_user_id rename to deleted_users__user_id;
alter table deleted_users rename column logto_user_id to user_id;
