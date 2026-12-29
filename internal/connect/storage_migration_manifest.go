package connect

// Explicit application metadata schema: identity and database-specific
// ownership are deliberately not copied between backend installations.
type storageMigrationTable struct{ name, columns, key string }

var storageMigrationTables = []storageMigrationTable{
	{"storage_executions", "id:s,ts:i,body:s", "id"},
	{"diagnostic_events", "seq:i,ts:i,level:s,category:s,code:s,trace:s,call:s,instance:s,body:s", "seq"},
	{"speech_jobs", "id:s,instance_id:s,mode:s,status:s,idem:s,fingerprint:s,created:i,updated:i,body:s,audio:b", "id"},
	{"manager_settings", "key:s,version:i,body:s", "key"},
	{"instances", "id:s,name:s,integration:s,number:s,token_hash:s,token_cipher:s,created_at:s,owner_jid:s,profile_name:s,settings:s,webhook:s", "id"},
	{"findhub_bindings", "instance_id:s,remote_name:s,token_cipher:s", "instance_id"},
	{"bot_configs", "id:s,instance_id:s,provider:s,enabled:i,cipher:s,created:i", "id"},
	{"bot_settings", "instance_id:s,provider:s,cipher:s", "instance_id,provider"},
	{"bot_credentials", "id:s,instance_id:s,cipher:s", "id"},
	{"bot_sessions", "id:s,instance_id:s,bot_id:s,provider:s,jid:s,remote_session:s,status:s,updated:i,history_cipher:s", "id"},
	{"bot_jobs", "instance_id:s,jid:s,message_id:s,status:s,created:i,sent_message:s", "instance_id,jid,message_id"},
	{"chatwoot_config", "instance_id:s,cipher:s", "instance_id"},
	{"chatwoot_conversations", "instance_id:s,jid:s,conversation_id:s", "instance_id,jid"},
	{"chatwoot_jobs", "instance_id:s,jid:s,message_id:s,status:s,created:i", "instance_id,jid,message_id"},
	{"chatwoot_incoming", "instance_id:s,message_id:s,status:s", "instance_id,message_id"},
	{"external_event_config", "instance_id:s,provider:s,cipher:s", "instance_id,provider"},
	{"external_events", "id:s,instance_id:s,provider:s,event_name:s,payload:s,fingerprint:s,status:s,attempts:i,next_at:i", "id"},
	{"media_jobs", "id:s,instance_id:s,message_id:s,jid:s,status:s,created:i,attempts:i,next_at:i", "id"},
	{"media_objects", "id:s,instance_id:s,message_id:s,jid:s,object_key:s,kind:s,mimetype:s,created:i,size:i", "id"},
	{"meta_bindings", "instance_id:s,phone_id:s,business_id:s,cipher:s,active:i", "instance_id"},
	{"meta_events", "instance_id:s,event_id:s", "instance_id,event_id"},
	{"meta_flow_endpoints", "instance_id:s,cipher:s", "instance_id"},
	{"meta_flow_sessions", "instance_id:s,token_hash:s,cipher:s,expires:i", "instance_id,token_hash"},
	{"meta_flow_requests", "instance_id:s,request_hash:s,state:s,response:s,expires:i", "instance_id,request_hash"},
	{"meta_compat", "instance_id:s,url:s", "instance_id"},
	{"graph_media", "instance_id:s,id:s,origin_kind:s,filename:s,mimetype:s,sha256:s,size:i,created:i,data:b", "instance_id,id"},
	{"messages", "seq:i,instance_id:s,id:s,remote_jid:s,ts:i,body:s", "seq"},
	{"message_updates", "seq:i,instance_id:s,key_id:s,remote_jid:s,status:s,ts:i", "seq"},
	{"labels", "instance_id:s,id:s,body:s", "instance_id,id"},
	{"status_views", "instance_id:s,status_id:s,viewer:s,ts:i", "instance_id,status_id,viewer"},
	{"local_templates", "id:s,instance_id:s,name:s,language:s,components:s,enabled:i,version:i,created:s,updated:s,deleted:i", "id"},
	{"outbox", "id:i,url:s,headers:s,payload:s,attempts:i,next_at:i,last_error:s", "id"},
	{"node_migration_runs", "plan_sha256:s,applied_at:s,report:s", "plan_sha256"},
	{"node_migration_instances", "instance_id:s,source_provider:s,source_state:s", "instance_id"},
	{"node_chat_metadata", "instance_id:s,remote_jid:s,updated_ts:i,body:s", "instance_id,remote_jid"},
	{"node_contact_metadata", "instance_id:s,remote_jid:s,source_id:s,push_name:s,body:s", "instance_id,remote_jid"},
}
