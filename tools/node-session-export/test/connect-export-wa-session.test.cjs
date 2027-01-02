'use strict';
const test=require('node:test'),assert=require('node:assert/strict'),fs=require('node:fs'),path=require('node:path'),os=require('node:os'),crypto=require('node:crypto'),cp=require('node:child_process');
const {verifyBackup,convert,atomicWrite,addBaileysKey}=require('../scripts/connect-export-wa-session.cjs');
const {migrate}=require('wa-store-migrate');
const testdir=()=>fs.mkdtempSync(path.join(os.tmpdir(),'connect-export-synthetic-'));
const baseCounts=()=>Object.fromEntries('identity signedPreKey preKeys signalIdentities sessions senderKeys appStateSyncKeys appStateVersions appStateMutationMacs contacts privacyTokens messageSecrets lidMappings deviceLists senderKeyDistributions'.split(' ').map(k=>[k,k==='identity'||k==='signedPreKey'?1:0]));
const b=n=>Buffer.alloc(n,3), pair=()=>({pubKey:b(32),privKey:b(32)}), credentials=()=>({noiseKeyPair:pair(),registrationInfo:{registrationId:7,identityKeyPair:pair()},signedPreKey:{keyId:1,keyPair:pair(),signature:b(64),uploaded:true},advSecretKey:b(32),signedIdentity:{details:b(8),accountSignatureKey:b(32),accountSignature:b(64),deviceSignature:b(64)},meJid:'12345:1@s.whatsapp.net'});
const hash=data=>crypto.createHash('sha256').update(data).digest('hex');
function backup(dir, badChecksum=false){
 const payload=path.join(dir,'payload');fs.mkdirSync(payload,{mode:0o700});
 fs.writeFileSync(path.join(payload,'database.dump'),'SYNTHETIC DUMP PLACEHOLDER',{mode:0o600});
 fs.writeFileSync(path.join(payload,'manifest.json'),JSON.stringify({format:1,product:'Connect|API',databaseProvider:'postgresql',includes:{database:true,instances:false,redis:false,minio:false}}),{mode:0o600});
 fs.writeFileSync(path.join(payload,'manifest.sha256'),['database.dump','manifest.json'].map(n=>(badChecksum?'0'.repeat(64):hash(fs.readFileSync(path.join(payload,n))))+'  '+n).join('\n')+'\n',{mode:0o600});
 const tar=path.join(dir,'payload.tar');assert.equal(cp.spawnSync('tar',['-cf',tar,'-C',payload,'.']).status,0);
 const keyfile=path.join(dir,'backup.key');const secret='synthetic-only-key-not-a-real-installation';fs.writeFileSync(keyfile,secret,{mode:0o600});
 const magic=Buffer.from('CONNECTAPI-BACKUP-V1\n'), salt=crypto.randomBytes(16),iv=crypto.randomBytes(12),key=crypto.scryptSync(secret,salt,32,{N:1<<15,r:8,p:1,maxmem:64*1024*1024});
 const c=crypto.createCipheriv('aes-256-gcm',key,iv);c.setAAD(magic);
 const out=path.join(dir,'sample.connectbak'),raw=Buffer.concat([magic,salt,iv,c.update(fs.readFileSync(tar)),c.final(),c.getAuthTag()]);fs.writeFileSync(out,raw,{mode:0o600});
 return{out,keyfile,sha:hash(raw)};
}
test('authenticates real backup format and verifies all manifest checksums without extraction',async()=>{const dir=testdir();try{const v=backup(dir);const result=await verifyBackup(v.out,v.keyfile);assert.equal(result.sha,v.sha);assert.equal(result.manifest.databaseProvider,'postgresql');const raw=fs.readFileSync(v.out);raw[raw.length-1]^=1;fs.writeFileSync(v.out,raw);await assert.rejects(verifyBackup(v.out,v.keyfile));}finally{fs.rmSync(dir,{recursive:true,force:true});}});
test('authentic envelope with corrupt inner checksum is refused',async()=>{const dir=testdir();try{const v=backup(dir,true);await assert.rejects(verifyBackup(v.out,v.keyfile),/BACKUP_CHECKSUM_MISMATCH/);}finally{fs.rmSync(dir,{recursive:true,force:true});}});
test('actual CLI rejects mismatched proof before opening database; no key or output created',async()=>{const dir=testdir();try{const v=backup(dir);const proof=path.join(dir,'proof.json'),out=path.join(dir,'out'),key=path.join(dir,'handoff.key');fs.writeFileSync(proof,JSON.stringify({sourceStopped:true,restoredOfflineCopy:true,externalProviderSession:false,backupSHA256:'0'.repeat(64)}),{mode:0o600});const p=cp.spawnSync(process.execPath,[path.resolve(__dirname,'../scripts/connect-export-wa-session.cjs'),'--backup',v.out,'--backup-key-file',v.keyfile,'--proof',proof,'--instance-id','synthetic-1','--output',out,'--handoff-key-file',key,'--confirm-sha256',v.sha],{encoding:'utf8'});assert.equal(p.status,1);assert.equal(p.stderr.trim(),'BACKUP_PROOF_MISMATCH');assert.equal(p.stdout,'');assert.ok(!fs.existsSync(out)&&!fs.existsSync(key));}finally{fs.rmSync(dir,{recursive:true,force:true});}});
test('real wa-store-migrate maps linked identity and counts without data loss',()=>{const c=credentials();c.meLid='54321:1@lid';const counts=baseCounts();counts.lidMappings=1;counts.deviceLists=1;counts.signalIdentities=1;const source={provider:'zapo',data:{credentials:c,identities:[{address:{user:'12345',server:'lid',device:1},identityKey:b(32)}],deviceLists:[{userJid:'12345@s.whatsapp.net',deviceJids:['12345:1@s.whatsapp.net'],updatedAtMs:1}]},counts,lids:[{lid:'54321@lid',pn:'12345@s.whatsapp.net'}],extra:{}};const result=convert(source,migrate);assert.deepEqual(result.audit.losses,[{domain:'deviceLists',severity:'drop',count:1}]);assert.equal(result.snapshot.identities[0].addr,'12345_1:1');assert.equal(result.snapshot.device.identityKey.privKey,b(32).toString('base64'));assert.deepEqual(result.snapshot.lidMappings,source.lids);});
test('missing records, auth material and unknown source keys fail closed',()=>{const counts=baseCounts();counts.preKeys=1;assert.throws(()=>convert({provider:'zapo',data:{credentials:credentials()},counts,lids:[],extra:{}},migrate),/CONVERSION_COUNT_MISMATCH/);const keys=Object.create(null);assert.throws(()=>addBaileysKey(keys,'unknown-ab','{}'),/UNKNOWN_BAILEYS_DOMAIN/);assert.throws(()=>addBaileysKey(keys,'session-123','not-json'));addBaileysKey(keys,'lid-mapping-123','"456"');assert.equal(keys['lid-mapping']['123'],'456');});
test('private handoff is authenticated, owner-only, and cannot overwrite prior files',async()=>{const dir=testdir();try{const o=path.join(dir,'handoff'),k=path.join(dir,'key'),payload={format:'connect-wa-session/v1',synthetic:true};await atomicWrite(o,k,payload);const key=fs.readFileSync(k),buf=fs.readFileSync(o),magic=Buffer.from('CONNECT-WA-SESSION-1\n');assert.equal(key.length,32);assert.equal(fs.statSync(k).mode&0o777,0o600);assert.equal(fs.statSync(o).mode&0o777,0o600);assert.ok(buf.subarray(0,magic.length).equals(magic));const d=crypto.createDecipheriv('aes-256-gcm',key,buf.subarray(magic.length,magic.length+12));d.setAAD(magic);d.setAuthTag(buf.subarray(-16));assert.deepEqual(JSON.parse(Buffer.concat([d.update(buf.subarray(magic.length+12,-16)),d.final()])),payload);await assert.rejects(atomicWrite(o,k,{other:true}));assert.deepEqual(fs.readFileSync(o),buf);}finally{fs.rmSync(dir,{recursive:true,force:true});}});
module.exports={backup,testdir,baseCounts,credentials};
test('actual CLI on disposable PostgreSQL Unix socket exports only selected Zapo session', {skip:!process.env.CONNECT_TEST_POSTGRES_BIN}, async()=>{
  const {Client}=require('pg'),dir=testdir(),sock=path.join(dir,'sock'),data=path.join(dir,'db'),log=path.join(dir,'postgres.log'),bin=process.env.CONNECT_TEST_POSTGRES_BIN;
  fs.mkdirSync(sock,{mode:0o700});
  const pg=(cmd,args)=>{const r=cp.spawnSync(path.join(bin,cmd),args,{encoding:'utf8',env:process.env});assert.equal(r.status,0,'synthetic postgres command failed: '+cmd+' '+r.stderr+' '+(fs.existsSync(log)?fs.readFileSync(log,'utf8'):''));};
  let client,started=false;
  try{
    pg('initdb',['-D',data,'--no-locale','-A','trust']);
    pg('pg_ctl',['-D',data,'-l',log,'-o','-h "" -k '+sock+' -p 55322','-w','start']);started=true;
    const config={host:sock,port:55322,database:'postgres',user:os.userInfo().username};
    client=new Client(config);await client.connect();await client.query('CREATE DATABASE connect_migration_test');await client.end();
    client=new Client({...config,database:'connect_migration_test'});await client.connect();
    const tables={
      auth_credentials:'noise_pub_key bytea,noise_priv_key bytea,registration_id bigint,identity_pub_key bytea,identity_priv_key bytea,signed_prekey_id bigint,signed_prekey_pub_key bytea,signed_prekey_priv_key bytea,signed_prekey_signature bytea,adv_secret_key bytea,signed_identity bytea,me_jid text,me_lid text,me_display_name text,platform text,companion_enc_static bytea,device_info text',
      signal_registration:'registration_id bigint,identity_pub_key bytea,identity_priv_key bytea',
      signal_signed_prekey:'key_id bigint,pub_key bytea,priv_key bytea,signature bytea,uploaded boolean',
      signal_meta:'next_prekey_id bigint',
      signal_prekey:'key_id bigint,pub_key bytea,priv_key bytea,uploaded boolean',
      signal_identity:'"user" text,server text,device int,identity_key bytea',
      signal_session:'"user" text,server text,device int,record bytea',
      sender_keys:'group_id text,sender_user text,sender_server text,sender_device int,record bytea',
      sender_key_distribution:'',
      appstate_sync_keys:'key_id bytea,key_data bytea,timestamp bigint,fingerprint bytea',
      appstate_collection_versions:'collection text,version bigint,hash bytea',
      appstate_collection_index_values:'collection text,index_mac_hex text,value_mac bytea',
      retry_outbound_messages:'',retry_inbound_counters:'',
      mailbox_messages:'message_id text,thread_jid text,sender_jid text',mailbox_threads:'',
      mailbox_contacts:'jid text,display_name text,push_name text,lid text,phone_number text,last_updated_ms bigint,username text',
      group_participants_cache:'',device_list_cache:'user_jid text,alt_user_jid text,device_jids_json text,updated_at_ms bigint,expires_at_ms bigint',
      privacy_tokens:'jid text,tc_token bytea,tc_token_timestamp bigint,tc_token_sender_timestamp bigint,nct_salt bytea,updated_at_ms bigint',
      message_secrets_cache:'message_id text,sender_jid text,secret bytea,expires_at_ms bigint',chat_metadata_cache:''
    };
    await client.query('CREATE TABLE "Instance" ("id" text primary key,"integration" text,"ownerJid" text)');
    for(const [n,cols] of Object.entries(tables))await client.query('CREATE TABLE "zapo_'+n+'" (session_id text'+(cols?','+cols:'')+')');
    const id='synthetic-1', c=credentials(), encoded=Buffer.from(require('zapo-js/proto').proto.ADVSignedDeviceIdentity.encode(c.signedIdentity).finish());
    await client.query('INSERT INTO "Instance" VALUES($1,$2,$3),($4,$5,$6)',[id,'WHATSAPP-ZAPO','12345@s.whatsapp.net','other-instance','WHATSAPP-ZAPO','99999@s.whatsapp.net']);
    await client.query('INSERT INTO zapo_auth_credentials VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18)',[id,c.noiseKeyPair.pubKey,c.noiseKeyPair.privKey,c.registrationInfo.registrationId,c.registrationInfo.identityKeyPair.pubKey,c.registrationInfo.identityKeyPair.privKey,c.signedPreKey.keyId,c.signedPreKey.keyPair.pubKey,c.signedPreKey.keyPair.privKey,c.signedPreKey.signature,c.advSecretKey,encoded,c.meJid,null,'Test fixture','synthetic',null,null]);
    await client.query('INSERT INTO zapo_signal_registration VALUES($1,$2,$3,$4)',[id,7,b(32),b(32)]);
    await client.query('INSERT INTO zapo_signal_signed_prekey VALUES($1,$2,$3,$4,$5,$6)',[id,1,b(32),b(32),b(64),true]);
    await client.query('INSERT INTO zapo_signal_meta VALUES($1,1)',[id]);
    await client.query('INSERT INTO zapo_privacy_tokens VALUES($1,$2,$3,$4,$5,$6,$7),($8,$9,$10,$11,$12,$13,$14)',[id,'12345@s.whatsapp.net',b(32),1700000000,1700000001,null,1700000002000,id,'__nct_salt__',null,null,null,b(32),1700000002000]);
    await client.query('INSERT INTO zapo_device_list_cache VALUES($1,$2,$3,$4,$5,$6)',[id,'12345@s.whatsapp.net','54321@lid','["12345:1@s.whatsapp.net"]',1700000002000,1700000003000]);
    // Any read of another instance must not affect selected-domain counts.
    await client.query('INSERT INTO zapo_sender_key_distribution VALUES($1)',['other-instance']);
    await client.query('CREATE ROLE connect_migration_reader LOGIN');await client.query('GRANT SELECT ON ALL TABLES IN SCHEMA public TO connect_migration_reader');
    const v=backup(dir),proof=path.join(dir,'proof.json'),out=path.join(dir,'out'),key=path.join(dir,'handoff.key');
    fs.writeFileSync(proof,JSON.stringify({sourceStopped:true,restoredOfflineCopy:true,externalProviderSession:false,backupSHA256:v.sha,postgresSocketDir:sock,postgresPort:55322,postgresDatabase:'connect_migration_test',postgresUser:'connect_migration_reader',storage:'zapo-postgresql',zapoPrefix:'zapo_'}),{mode:0o600});
    function invoke(){return cp.spawnSync(process.execPath,[path.resolve(__dirname,'../scripts/connect-export-wa-session.cjs'),'--backup',v.out,'--backup-key-file',v.keyfile,'--proof',proof,'--instance-id',id,'--output',out,'--handoff-key-file',key,'--confirm-sha256',v.sha],{encoding:'utf8',timeout:20000});}
    const result=invoke();assert.equal(result.status,0,result.stderr);const audit=JSON.parse(result.stdout);assert.equal(audit.counts.identity,1);assert.equal(audit.counts.privacyTokens,1);assert.equal(audit.counts.lidMappings,1);assert.equal(audit.counts.senderKeyDistributions,0);
    const material=fs.readFileSync(out),magic=Buffer.from('CONNECT-WA-SESSION-1\n'),dec=crypto.createDecipheriv('aes-256-gcm',fs.readFileSync(key),material.subarray(magic.length,magic.length+12));dec.setAAD(magic);dec.setAuthTag(material.subarray(-16));
    const payload=JSON.parse(Buffer.concat([dec.update(material.subarray(magic.length+12,-16)),dec.final()]));
    assert.equal(payload.sourceInstanceId,id);assert.equal(payload.sourceBackupSHA256,v.sha);
    assert.equal(payload.snapshot.privacyTokens[0].timestampS,1700000000);assert.equal(payload.snapshot.privacyTokens[0].senderTimestampS,1700000001);assert.equal(payload.snapshot.nctSalt,b(32).toString('base64'));
    assert.deepEqual(payload.snapshot.lidMappings,[{pn:'12345@s.whatsapp.net',lid:'54321@lid'}]);
    fs.unlinkSync(out);fs.unlinkSync(key);
    await client.query('INSERT INTO zapo_sender_key_distribution VALUES($1)',[id]);
    const refused=invoke();assert.equal(refused.status,1);assert.equal(refused.stderr.trim(),'UNSUPPORTED_SENDER_KEY_DISTRIBUTIONS');assert.ok(!fs.existsSync(out)&&!fs.existsSync(key));
    await client.query('DELETE FROM zapo_sender_key_distribution WHERE session_id=$1',[id]);await client.query('UPDATE zapo_signal_meta SET next_prekey_id=50 WHERE session_id=$1',[id]);
    const counter=invoke();assert.equal(counter.status,1);assert.equal(counter.stderr.trim(),'UNREPRESENTABLE_PREKEY_COUNTER');
    assert.equal((await client.query('SELECT count(*)::int AS n FROM "Instance"')).rows[0].n,2);
  }finally{await client?.end().catch(()=>{});if(started)pg('pg_ctl',['-D',data,'-m','fast','-w','stop']);fs.rmSync(dir,{recursive:true,force:true});}
});
