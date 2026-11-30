-- The audit log API filters by handler and by Trigger on their own; the
-- existing (surface, handler, received_at) index only serves handler
-- together with surface.
create index if not exists audit_log__handler on audit_log (handler, received_at desc);
create index if not exists audit_log__event   on audit_log (event, received_at desc) where event is not null;

-- The column keeps its name; the domain and the API call it the Trigger.
comment on column audit_log.event is
  'Trigger: the Webhook Event (hooks) or Message Type (connectors) behind the request';
