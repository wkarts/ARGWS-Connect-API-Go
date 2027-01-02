#!/usr/bin/env node
'use strict';
// Offline, one-instance WhatsApp protocol migration. Never starts the Node server.
const fs = require('node:fs');
const fsp = require('node:fs/promises');
const path = require('node:path');
const crypto = require('node:crypto');
const { Readable } = require('node:stream');
const MAGIC = Buffer.from('CONNECT-WA-SESSION-1\n');
const BACKUP_MAGIC = Buffer.from('CONNECTAPI-BACKUP-V1\n');
const LIMIT = 64 * 1024 * 1024;
const KNOWN = ['auth_credentials','signal_meta','signal_registration','signal_signed_prekey','signal_prekey','signal_session','signal_identity','sender_keys','sender_key_distribution','appstate_sync_keys','appstate_collection_versions','appstate_collection_index_values','retry_outbound_messages','retry_inbound_counters','mailbox_messages','mailbox_threads','mailbox_contacts','group_participants_cache','device_list_cache','privacy_tokens','message_secrets_cache','chat_metadata_cache'];
const DOMAINS = ['identity','signedPreKey','preKeys','signalIdentities','sessions','senderKeys','appStateSyncKeys','appStateVersions','appStateMutationMacs','contacts','privacyTokens','messageSecrets','lidMappings','deviceLists','senderKeyDistributions'];
class SafeError extends Error {}
function requireThat(b, code) { if (!b) throw new SafeError(code); }
const own = (x,k) => Object.prototype.hasOwnProperty.call(x,k);
function obj(v){return v && typeof v==='object' && !Array.isArray(v);}
function exact(o, keys) { requireThat(obj(o) && Object.keys(o).every(k=>keys.includes(k)),'INVALID_METADATA'); }
function int(x){requireThat((typeof x==='number'||typeof x==='string') && /^(0|[1-9][0-9]*)$/.test(String(x)) && Number.isSafeInteger(Number(x)),'INVALID_NUMBER');return Number(x);}
function bytes(x, length) { requireThat(x instanceof Uint8Array && x.length>0 && (!length||x.length===length),'INVALID_BYTES');return Buffer.from(x); }
function keypair(pub,priv){return {pubKey:bytes(pub,32),privKey:bytes(priv,32)};}
function same(a,b){return bytes(a).equals(bytes(b));}
function safeKey(k){requireThat(typeof k==='string' && k && !['__proto__','constructor','prototype'].includes(k),'INVALID_KEY');return k;}
function unique(list, key){const seen=new Set(); for(const x of list){const k=key(x);requireThat(!seen.has(k),'DUPLICATE_SOURCE_RECORD');seen.add(k);}return list;}
function privateDir(p){const s=fs.lstatSync(p);requireThat(s.isDirectory()&&!s.isSymbolicLink()&&(s.mode&0o077)===0&&s.uid===process.getuid(),'SOURCE_DIRECTORY_NOT_PRIVATE'); requireThat(fs.realpathSync(p)===path.resolve(p),'SYMLINK_NOT_ALLOWED');}
async function privateRead(p,max=LIMIT){const fd=await fsp.open(p,fs.constants.O_RDONLY|fs.constants.O_NOFOLLOW);try{const s=await fd.stat(); requireThat(s.isFile()&&s.uid===process.getuid()&&(s.mode&0o077)===0&&s.size<=max,'SOURCE_FILE_NOT_PRIVATE');const b=await fd.readFile();const after=await fd.stat();requireThat(b.length===s.size&&after.size===s.size&&after.mtimeMs===s.mtimeMs&&after.ctimeMs===s.ctimeMs,'SOURCE_FILE_CHANGED');return b;}finally{await fd.close();}}
// Parse only the outer GNU/POSIX tar (no files are extracted, no arbitrary paths).
async function readTar(source){
  let streamBuf=Buffer.alloc(0), rem=0, pad=0, active=null, zeros=0;const entries=new Map();
  for await (const c of source) {
    streamBuf=Buffer.concat([streamBuf,c]);
    while(streamBuf.length){
      if(rem){const n=Math.min(rem,streamBuf.length), data=streamBuf.subarray(0,n);active.hash.update(data);if(active.small)active.chunks.push(Buffer.from(data));rem-=n;streamBuf=streamBuf.subarray(n);if(rem)break;continue;}
      if(pad){const n=Math.min(pad,streamBuf.length);requireThat(streamBuf.subarray(0,n).every(x=>x===0),'INVALID_TAR_PADDING');pad-=n;streamBuf=streamBuf.subarray(n);if(pad)break;continue;}
      if(active){entries.set(active.name,{sha:active.hash.digest('hex'),content:active.small?Buffer.concat(active.chunks):null});active=null;}
      if(streamBuf.length<512)break;
      const h=streamBuf.subarray(0,512);streamBuf=streamBuf.subarray(512);
      if(h.every(x=>x===0)){zeros++;continue;}
      requireThat(!zeros,'INVALID_TAR_TRAILER');
      const str=(a,b)=>h.subarray(a,b).toString('ascii').split('\0')[0];
      const oct=(a,b)=>{const s=str(a,b).trim();requireThat(/^[0-7]+$/.test(s),'INVALID_TAR_NUMBER');const n=parseInt(s,8);requireThat(Number.isSafeInteger(n),'INVALID_TAR_NUMBER');return n;};
      let sum=0;for(let i=0;i<512;i++)sum+=(i>=148&&i<156)?32:h[i];
      requireThat(sum===oct(148,156),'INVALID_TAR_HEADER');
      const name=str(0,100).replace(/^\.\//,'');const size=oct(124,136);const type=String.fromCharCode(h[156]);
      requireThat(!str(345,500),'UNSUPPORTED_TAR_PREFIX');
      if(type==='5'){requireThat((name===''||name==='.')&&size===0,'UNEXPECTED_TAR_DIRECTORY');continue;}
      requireThat(type==='0'||type==='\0','UNSUPPORTED_TAR_TYPE');
      requireThat(['manifest.json','manifest.sha256','database.dump','database.sql','instances.tar','redis-data.tar','minio-data.tar'].includes(name)&&!entries.has(name),'UNEXPECTED_TAR_ENTRY');
      const small=name.startsWith('manifest.');requireThat(!small||size<=65536,'INVALID_MANIFEST_SIZE');
      active={name,hash:crypto.createHash('sha256'),small,chunks:[]};rem=size;pad=(512-size%512)%512;
    }
  }
  if(active&&!rem&&!pad){entries.set(active.name,{sha:active.hash.digest('hex'),content:active.small?Buffer.concat(active.chunks):null});active=null;}
  requireThat(!active&&!rem&&!pad&&zeros>=2&&streamBuf.every(x=>x===0),'TRUNCATED_TAR');
  requireThat(entries.has('manifest.json')&&entries.has('manifest.sha256'),'MISSING_MANIFEST');
  const manifest=JSON.parse(entries.get('manifest.json').content.toString('utf8'));
  requireThat(manifest.format===1&&manifest.product==='Connect|API'&&['postgresql','mysql'].includes(manifest.databaseProvider),'UNSUPPORTED_BACKUP');
  const expected=new Map();
  for(const line of entries.get('manifest.sha256').content.toString('ascii').trim().split('\n')){
    const m=/^([0-9a-f]{64})  ([a-zA-Z0-9.\-]+)$/.exec(line);requireThat(m&&!expected.has(m[2]),'INVALID_BACKUP_CHECKSUMS');expected.set(m[2],m[1]);
  }
  for(const [k,v] of entries)if(k!=='manifest.sha256')requireThat(expected.get(k)===v.sha,'BACKUP_CHECKSUM_MISMATCH');
  requireThat(expected.size===entries.size-1,'BACKUP_CHECKSUM_MISMATCH');
  requireThat(manifest.includes?.database===true,'MISSING_DATABASE');
  const db=manifest.databaseProvider==='postgresql'?'database.dump':'database.sql';
  requireThat(entries.has(db)&&!entries.has(db==='database.dump'?'database.sql':'database.dump'),'DATABASE_MANIFEST_MISMATCH');
  for(const [k,file] of Object.entries({instances:'instances.tar',redis:'redis-data.tar',minio:'minio-data.tar'}))requireThat(manifest.includes[k]===entries.has(file),'BACKUP_MANIFEST_MISMATCH');
  return {manifest,entries};
}
async function verifyBackup(file, keyfile){
  const keyText=await privateRead(keyfile,4096);
  let derived;
  const fd=await fsp.open(file,fs.constants.O_RDONLY|fs.constants.O_NOFOLLOW);
  try {
    const s=await fd.stat();const hlen=BACKUP_MAGIC.length+28;
    requireThat(s.isFile()&&s.size>hlen+16,'INVALID_BACKUP');
    const header=Buffer.alloc(hlen), tag=Buffer.alloc(16);
    requireThat((await fd.read(header,0,hlen,0)).bytesRead===hlen&&(await fd.read(tag,0,16,s.size-16)).bytesRead===16,'INVALID_BACKUP');
    requireThat(header.subarray(0,BACKUP_MAGIC.length).equals(BACKUP_MAGIC),'INVALID_BACKUP_MAGIC');
    const secret=keyText.toString('utf8').trim();requireThat(secret.length>=24&&!secret.startsWith('CHANGE_ME_'),'INVALID_BACKUP_CREDENTIAL');
    derived=crypto.scryptSync(secret,header.subarray(BACKUP_MAGIC.length,BACKUP_MAGIC.length+16),32,{N:1<<15,r:8,p:1,maxmem:64*1024*1024});
    const d=crypto.createDecipheriv('aes-256-gcm',derived,header.subarray(BACKUP_MAGIC.length+16));d.setAAD(BACKUP_MAGIC);d.setAuthTag(tag);
    const hash=crypto.createHash('sha256');hash.update(header);
    async function* plain(){const stream=fd.createReadStream({start:hlen,end:s.size-17,autoClose:false});for await(const b of stream){hash.update(b);yield d.update(b);}yield d.final();hash.update(tag);}
    const r=await readTar(Readable.from(plain()));
    const now=await fd.stat();requireThat(now.size===s.size&&now.mtimeMs===s.mtimeMs&&now.ctimeMs===s.ctimeMs,'BACKUP_CHANGED');
    return {...r,sha:hash.digest('hex')};
  } finally {keyText.fill(0);derived?.fill(0);await fd.close();}
}
function pkid(row){return int(row.key_id);}
function address(row,prefix=''){const server=row[prefix+'server'],user=row[prefix+'user'],device=int(row[prefix+'device']);requireThat(/^[0-9]+$/.test(user)&&['lid','s.whatsapp.net'].includes(server)&&device<=65535,'UNKNOWN_SIGNAL_ADDRESS');return{user,server,device};}
function jid(value){const m=/^([0-9]+)(?::([0-9]+))?@(s\.whatsapp\.net|lid)$/.exec(value||'');requireThat(m,'INVALID_PN_LID_ADDRESS');return {user:m[1],device:m[2]?int(m[2]):0,server:m[3]};}
function mapping(list,pn,lid){const p=jid(pn), l=jid(lid);requireThat(p.server==='s.whatsapp.net'&&l.server==='lid','INVALID_LID_MAPPING');const pnJid=p.user+'@s.whatsapp.net',lidJid=l.user+'@lid';const old=list.find(x=>x.pn===pnJid||x.lid===lidJid);requireThat(!old||(old.pn===pnJid&&old.lid===lidJid),'CONFLICTING_LID_MAPPING');if(!old)list.push({pn:pnJid,lid:lidJid});}
function ownAddress(data,lids){const p=jid(data.meJid);requireThat(p.server==='s.whatsapp.net'&&p.device>0,'NOT_LINKED_DEVICE');if(data.meLid){const l=jid(data.meLid);requireThat(l.server==='lid'&&l.device===p.device,'SELF_LID_MISMATCH');mapping(lids,data.meJid,data.meLid);}}
function emptyCounts(){return Object.fromEntries(DOMAINS.map(k=>[k,0]));}
function countBaileys(k,category){return Object.keys(k[category]||{}).length;}
function jsonDecode(v){for(let n=0;n<3&&typeof v==='string';n++){v=JSON.parse(v,(_,x)=>{if(obj(x)&&x.type==='Buffer'){const d=x.data;requireThat(typeof d==='string'||(Array.isArray(d)&&d.every(a=>Number.isInteger(a)&&a>=0&&a<=255)),'INVALID_BUFFER_JSON');if(typeof d==='string')requireThat(Buffer.from(d,'base64').toString('base64')===d,'INVALID_BUFFER_JSON');return Buffer.from(d,typeof d==='string'?'base64':undefined);}return x;});}requireThat(v!==null&&typeof v==='object','INVALID_SESSION_JSON');return v;}
const CATEGORIES=['app-state-sync-version','app-state-sync-key','sender-key-memory','identity-key','lid-mapping','device-list','sender-key','pre-key','session','tctoken'];
function addBaileysKey(keys,name,v,file=false){const c=CATEGORIES.find(x=>name.startsWith(x+'-'));requireThat(c,'UNKNOWN_BAILEYS_DOMAIN');let id=name.slice(c.length+1);
  if(file){if(c==='app-state-sync-key'){requireThat(!id.includes('-'),'AMBIGUOUS_BAILEYS_FILENAME');id=id.replace(/__/g,'/');}else if(c==='session'||c==='tctoken'||c==='sender-key'||c==='identity-key'||c==='device-list'||c==='lid-mapping'){requireThat(!id.includes('__'),'AMBIGUOUS_BAILEYS_FILENAME');if(id.includes('-'))requireThat(c!=='sender-key'&&/^[0-9]+-[0-9]+@(?:s\.whatsapp\.net|lid)$/.test(id),'AMBIGUOUS_BAILEYS_FILENAME');id=id.replace(/-/g,':');}else requireThat(!id.includes('__')&&!id.includes('-'),'AMBIGUOUS_BAILEYS_FILENAME');}
  safeKey(id);keys[c]??=Object.create(null);requireThat(!own(keys[c],id),'DUPLICATE_SOURCE_RECORD');if(c==='lid-mapping'){const decoded=typeof v==='string'?JSON.parse(v):v;requireThat(typeof decoded==='string'&&/^[0-9]+$/.test(decoded),'INVALID_BAILEYS_LID_MAPPING');keys[c][id]=decoded;}else keys[c][id]=jsonDecode(v);}
async function redisRead(proof,instanceId){
  privateDir(path.dirname(proof.redisSocket));
  requireThat(fs.realpathSync(proof.redisSocket)===path.resolve(proof.redisSocket)&&fs.lstatSync(proof.redisSocket).isSocket(),'LOCAL_REDIS_SOCKET_REQUIRED');
  requireThat(typeof proof.redisPrefix==='string'&&/^[A-Za-z0-9_-]{1,100}$/.test(proof.redisPrefix)&&int(proof.redisDatabase)<=65535,'INVALID_REDIS_SCOPE');
  const {createClient}=require('redis');
  const password=proof.redisPasswordFile?(await privateRead(proof.redisPasswordFile,4096)).toString('utf8').trim():undefined;
  requireThat(typeof proof.redisUsername==='string'&&proof.redisUsername.startsWith('connect_migration_'),'READ_ONLY_REDIS_USER_REQUIRED');
  const client=createClient({socket:{path:proof.redisSocket,connectTimeout:5000,reconnectStrategy:false},database:int(proof.redisDatabase),username:proof.redisUsername,password});
  client.on('error',()=>{}); // never log Redis payload or credential-bearing errors
  try{
    await client.connect();
    // One exact hash from the restored copy; no scan, keys, write or TTL refresh.
    const key=proof.redisPrefix+':instance:'+instanceId;
    const result=await client.sendCommand(['HGETALL',key]);
    requireThat(Array.isArray(result)&&result.length%2===0&&result.length<=200000,'INVALID_REDIS_SESSION_HASH');
    const fields=new Map();
    for(let i=0;i<result.length;i+=2){requireThat(typeof result[i]==='string'&&typeof result[i+1]==='string'&&!fields.has(result[i]),'INVALID_REDIS_SESSION_HASH');fields.set(result[i],result[i+1]);}
    const count=await client.sendCommand(['HLEN',key]);
    requireThat(int(count)===fields.size,'REDIS_SESSION_CHANGED');return fields;
  }finally{if(client.isOpen)await client.disconnect();}
}
async function readBaileys(client,proof,instance){
  requireThat(['baileys-files','baileys-prisma-redis','baileys-redis'].includes(proof.storage),'UNSUPPORTED_BAILEYS_STORAGE');
  const rows=(await client.query('SELECT "creds" FROM "public"."Session" WHERE "sessionId"=$1',[instance.id])).rows;
  requireThat(rows.length<=1,'DUPLICATE_BAILEYS_CREDENTIAL');
  let creds;const keys=Object.create(null);
  if(proof.storage==='baileys-files'){
    requireThat(rows.length===1,'MISSING_BAILEYS_CREDENTIAL');creds=jsonDecode(rows[0].creds);
    privateDir(proof.instancesDir);const dir=path.join(proof.instancesDir,instance.id);privateDir(dir);
    const names=await fsp.readdir(dir);requireThat(names.length<=100000,'SESSION_TOO_LARGE');
    for(const name of names){requireThat(name.endsWith('.json')&&name!=='creds.json','UNKNOWN_BAILEYS_FILE');addBaileysKey(keys,name.slice(0,-5),(await privateRead(path.join(dir,name))).toString('utf8'),true);}
  }else{
    const fields=await redisRead(proof,instance.id);
    if(proof.storage==='baileys-prisma-redis'){
      requireThat(rows.length===1&&!fields.has('creds'),'AMBIGUOUS_BAILEYS_CREDENTIAL');creds=jsonDecode(rows[0].creds);
    }else{
      requireThat(!rows.length&&fields.has('creds'),'AMBIGUOUS_BAILEYS_CREDENTIAL');creds=jsonDecode(fields.get('creds'));fields.delete('creds');
    }
    for(const [name,value] of fields)addBaileysKey(keys,name,value);
  }
  const counts=emptyCounts(), lids=[];
  counts.identity=counts.signedPreKey=1;counts.preKeys=countBaileys(keys,'pre-key');counts.signalIdentities=(creds.signalIdentities||[]).length;
  counts.sessions=countBaileys(keys,'session');counts.senderKeys=countBaileys(keys,'sender-key');counts.appStateSyncKeys=countBaileys(keys,'app-state-sync-key');counts.appStateVersions=countBaileys(keys,'app-state-sync-version');counts.appStateMutationMacs=Object.values(keys['app-state-sync-version']||{}).reduce((n,v)=>n+Object.keys(v.indexValueMap||{}).length,0);
  counts.contacts=creds.me?.id?1:0;counts.privacyTokens=countBaileys(keys,'tctoken');counts.deviceLists=countBaileys(keys,'device-list');counts.senderKeyDistributions=countBaileys(keys,'sender-key-memory');
  requireThat(!counts.senderKeyDistributions&&!countBaileys(keys,'identity-key'),'UNSUPPORTED_BAILEYS_KEY_STATE');
  // Baileys rc9 persists two reciprocal records per user-level LID map.
  const lidMap=keys['lid-mapping']||{};
  for(const [id,value] of Object.entries(lidMap)){
    if(id.endsWith('_reverse')){const lid=id.slice(0,-8);requireThat(/^[0-9]+$/.test(lid)&&lidMap[value]===lid,'UNPAIRED_BAILEYS_LID_MAPPING');}
    else{requireThat(/^[0-9]+$/.test(id)&&lidMap[value+'_reverse']===id,'UNPAIRED_BAILEYS_LID_MAPPING');mapping(lids,id+'@s.whatsapp.net',value+'@lid');}
  }
  ownAddress({meJid:creds.me?.id,meLid:creds.me?.lid},lids);counts.lidMappings=lids.length;
  requireThat(!counts.sessions&&!counts.senderKeys,'LOSSY_BAILEYS_RATCHET');
  const preIds=Object.keys(keys['pre-key']||{}).map(int), next=int(creds.nextPreKeyId), first=int(creds.firstUnuploadedPreKeyId);
  requireThat(next===Math.max(0,...preIds)+1&&first<=next,'UNREPRESENTABLE_PREKEY_COUNTER');
  requireThat(!creds.pairingCode,'PAIRING_IN_PROGRESS');
  return {data:{creds,keys},counts,lids,extra:{},provider:'baileys'};
}
async function readZapo(client,proof,instance){
  requireThat(proof.storage==='zapo-postgresql'&&/^[A-Za-z0-9_]{1,40}$/.test(proof.zapoPrefix),'UNSUPPORTED_ZAPO_STORAGE');
  requireThat(require('zapo-js/package.json').version==='1.9.0','ZAPO_VERSION_MISMATCH');
  const {proto}=require('zapo-js/proto'), signal=require('zapo-js/signal'), appstate=require('zapo-js/appstate');
  const prefix=proof.zapoPrefix;
  const tables=(await client.query("SELECT tablename FROM pg_catalog.pg_tables WHERE schemaname='public' AND left(tablename,length($1))=$1",[prefix])).rows.map(r=>r.tablename.slice(prefix.length));
  requireThat(tables.every(n=>KNOWN.includes(n)||n==='_migrations')&&KNOWN.every(n=>tables.includes(n)),'UNKNOWN_OR_MISSING_ZAPO_TABLE');
  const table=n=>'"public"."'+prefix+n+'"';
  const rows=async(n,columns='*')=>(await client.query('SELECT '+columns+' FROM '+table(n)+' WHERE session_id=$1',[instance.id])).rows;
  const count=async(n)=>int((await client.query('SELECT count(*) AS n FROM '+table(n)+' WHERE session_id=$1',[instance.id])).rows[0].n);
  const [a,r,s,meta]=await Promise.all(['auth_credentials','signal_registration','signal_signed_prekey','signal_meta'].map(n=>rows(n)));
  requireThat(a.length===1&&r.length===1&&s.length===1&&meta.length===1,'INCOMPLETE_ZAPO_IDENTITY');
  const c=a[0], reg=r[0], sp=s[0];
  requireThat(int(c.registration_id)===int(reg.registration_id)&&same(c.identity_pub_key,reg.identity_pub_key)&&same(c.identity_priv_key,reg.identity_priv_key)&&int(c.signed_prekey_id)===pkid(sp)&&same(c.signed_prekey_pub_key,sp.pub_key)&&same(c.signed_prekey_priv_key,sp.priv_key)&&same(c.signed_prekey_signature,sp.signature),'CONFLICTING_ZAPO_SIGNAL_IDENTITY');
  const credentials={noiseKeyPair:keypair(c.noise_pub_key,c.noise_priv_key),registrationInfo:{registrationId:int(reg.registration_id),identityKeyPair:keypair(reg.identity_pub_key,reg.identity_priv_key)},signedPreKey:{keyId:pkid(sp),keyPair:keypair(sp.pub_key,sp.priv_key),signature:bytes(sp.signature,64),uploaded:sp.uploaded},advSecretKey:bytes(c.adv_secret_key,32),signedIdentity:proto.ADVSignedDeviceIdentity.decode(bytes(c.signed_identity)),meJid:c.me_jid,meLid:c.me_lid||undefined,meDisplayName:c.me_display_name||undefined,platform:c.platform||undefined};
  const counts=emptyCounts(),lids=[];counts.identity=counts.signedPreKey=1;ownAddress(credentials,lids);
  // Provider-specific mobile transport data cannot be represented by this linked-device store.
  requireThat(!c.companion_enc_static&&!c.device_info,'UNSUPPORTED_MOBILE_TRANSPORT');
  const pre=await rows('signal_prekey'), ids=await rows('signal_identity'), ses=await rows('signal_session'), sk=await rows('sender_keys');
  const preKeys=unique(pre.map(x=>({keyId:pkid(x),keyPair:keypair(x.pub_key,x.priv_key),uploaded:x.uploaded})),x=>x.keyId);
  requireThat(preKeys.every(x=>typeof x.uploaded==='boolean'),'INVALID_ZAPO_PREKEY_STATE');
  requireThat(int(meta[0].next_prekey_id)===Math.max(0,...preKeys.map(x=>x.keyId))+1,'UNREPRESENTABLE_PREKEY_COUNTER');
  requireThat(sp.uploaded===true,'SIGNED_PREKEY_UPLOAD_PENDING');
  const identities=ids.map(x=>({address:address(x),identityKey:bytes(x.identity_key)}));
  const sessions=ses.map(x=>({address:address(x),record:signal.decodeSignalSessionRecord(bytes(x.record))}));
  const senderKeys=sk.map(x=>({groupId:x.group_id,sender:address(x,'sender_'),record:signal.decodeSenderKeyRecord(bytes(x.record),x.group_id,address(x,'sender_'))}));
  counts.preKeys=pre.length;counts.signalIdentities=ids.length;counts.sessions=ses.length;counts.senderKeys=sk.length;
  counts.senderKeyDistributions=await count('sender_key_distribution');requireThat(!counts.senderKeyDistributions,'UNSUPPORTED_SENDER_KEY_DISTRIBUTIONS');
  const k=await rows('appstate_sync_keys'),v=await rows('appstate_collection_versions'), m=await rows('appstate_collection_index_values');
  const collections=Object.create(null);
  for(const x of v){safeKey(x.collection);requireThat(!own(collections,x.collection),'DUPLICATE_SOURCE_RECORD');collections[x.collection]={version:int(x.version),hash:bytes(x.hash),indexValueMap:Object.create(null)};}
  for(const x of m){requireThat(own(collections,x.collection)&&/^[0-9a-f]{64}$/.test(x.index_mac_hex),'INVALID_APPSTATE_MUTATION_MAC');const id=Buffer.from(x.index_mac_hex,'hex').toString('base64');const map=collections[x.collection].indexValueMap;requireThat(!own(map,id),'DUPLICATE_SOURCE_RECORD');map[id]=bytes(x.value_mac);}
  const appState={keys:k.map(x=>({keyId:bytes(x.key_id),keyData:bytes(x.key_data),timestamp:int(x.timestamp),fingerprint:x.fingerprint?appstate.decodeAppStateFingerprint(bytes(x.fingerprint)):undefined})),collections};
  counts.appStateSyncKeys=k.length;counts.appStateVersions=v.length;counts.appStateMutationMacs=m.length;
  const contactsRaw=await rows('mailbox_contacts','jid,display_name,push_name,lid,phone_number,last_updated_ms,username');
  const contacts=contactsRaw.map(x=>{if(x.lid||x.phone_number){requireThat(x.lid&&x.phone_number,'PARTIAL_LID_MAPPING');const pn=/^[0-9]+$/.test(x.phone_number)?x.phone_number+'@s.whatsapp.net':x.phone_number;const lid=/^[0-9]+$/.test(x.lid)?x.lid+'@lid':x.lid;mapping(lids,pn,lid);}return{jid:x.jid,displayName:x.display_name||undefined,pushName:x.push_name||undefined,lastUpdatedMs:int(x.last_updated_ms)};});
  const p=await rows('privacy_tokens');let nctSalt=null;
  // Zapo 1.9.0's WaTrustedContactTokenCoordinator writes epoch seconds. The
  // migration library incorrectly expects milliseconds; convert explicitly.
  const timestamp=x=>{const n=int(x);requireThat(n>=946684800&&n<4102444800,'UNREPRESENTABLE_PRIVACY_TIMESTAMP');return n*1000;};
  const privacyTokens=[];
  for(const x of p){
    if(x.jid==='__nct_salt__'){
      requireThat(!nctSalt&&x.nct_salt&&!x.tc_token&&x.tc_token_timestamp==null&&x.tc_token_sender_timestamp==null,'INVALID_NCT_SALT_SENTINEL');nctSalt=bytes(x.nct_salt);continue;
    }
    requireThat(!x.nct_salt&&x.tc_token&&x.tc_token_timestamp!=null,'UNSUPPORTED_PRIVACY_TOKEN_STATE');
    privacyTokens.push({jid:x.jid,tcToken:bytes(x.tc_token),tcTokenTimestamp:timestamp(x.tc_token_timestamp),tcTokenSenderTimestamp:x.tc_token_sender_timestamp==null?undefined:timestamp(x.tc_token_sender_timestamp),updatedAtMs:int(x.updated_at_ms)});
  }
  const d=await rows('device_list_cache');const deviceLists=d.map(x=>{if(x.alt_user_jid){const a=jid(x.user_jid),b=jid(x.alt_user_jid);if(a.server!==b.server)mapping(lids,a.server==='lid'?x.alt_user_jid:x.user_jid,a.server==='lid'?x.user_jid:x.alt_user_jid);else requireThat(false,'INVALID_DEVICE_LIST_MAPPING');}const j=JSON.parse(x.device_jids_json);requireThat(Array.isArray(j)&&j.every(z=>typeof z==='string'),'CORRUPT_DEVICE_LIST');return{userJid:x.user_jid,deviceJids:j,updatedAtMs:int(x.updated_at_ms)};});
  const secretsRaw=await rows('message_secrets_cache');const scope=new Map();
  const messageSecrets=[];
  for(const x of secretsRaw){const matches=(await client.query('SELECT thread_jid,sender_jid FROM '+table('mailbox_messages')+' WHERE session_id=$1 AND message_id=$2',[instance.id,x.message_id])).rows;requireThat(matches.length===1&&matches[0].sender_jid===x.sender_jid&&typeof matches[0].thread_jid==='string'&&(/^[0-9]+(?:-[0-9]+)?@g\.us$/.test(matches[0].thread_jid)||/^[0-9]+@(s\.whatsapp\.net|lid)$/.test(matches[0].thread_jid)),'UNPROVEN_MESSAGE_SECRET_SCOPE');scope.set(x.message_id,matches[0].thread_jid);messageSecrets.push({messageId:x.message_id,senderJid:x.sender_jid,secret:bytes(x.secret)});}
  counts.contacts=contactsRaw.length;counts.privacyTokens=privacyTokens.length;requireThat(p.length===privacyTokens.length+(nctSalt?1:0),'PRIVACY_COUNT_MISMATCH');counts.deviceLists=d.length;counts.messageSecrets=secretsRaw.length;counts.lidMappings=lids.length;
  // Cache/history are not auth state; preserve original backup and audit counts only.
  const historyCounts=Object.fromEntries(await Promise.all(['retry_outbound_messages','retry_inbound_counters','mailbox_messages','mailbox_threads','group_participants_cache','chat_metadata_cache'].map(async n=>[n,await count(n)])));
  requireThat(!historyCounts.retry_outbound_messages&&!historyCounts.retry_inbound_counters,'UNFINISHED_RETRY_STATE');
  return{provider:'zapo',data:{credentials,preKeys,identities,sessions,senderKeys,appState,privacyTokens,deviceLists,contacts,messageSecrets},counts,lids,extra:{nctSalt,privacyTokens,scope,historyCounts}};
}
function base64ify(v){if(v instanceof Uint8Array)return Buffer.from(v).toString('base64');if(Array.isArray(v))return v.map(base64ify);if(obj(v))return Object.fromEntries(Object.entries(v).filter(([,x])=>x!==undefined).map(([k,x])=>[k,base64ify(x)]));return v;}
function normalizeAddr(a){const m=/^([0-9]+)@(lid|s\.whatsapp\.net):([0-9]+)$/.exec(a);requireThat(m&&int(m[3])<=65535,'UNKNOWN_CONVERTED_ADDRESS');return m[1]+(m[2]==='lid'?'_1':'')+':'+int(m[3]);}
function convert(source, migrate){
  const {data: snapshot,losses}=migrate({from:source.provider,to:'whatsmeow',data:source.data,validate:true});
  exact(source.counts,DOMAINS);requireThat(DOMAINS.every(k=>own(source.counts,k)),'MISSING_AUDIT_COUNT');
  const allowed=(losses||[]).map(x=>({domain:x.domain,severity:x.severity,count:int(x.count)}));requireThat(allowed.every(x=>x.domain==='deviceLists'&&x.severity==='drop'&&x.count===source.counts.deviceLists),'CRITICAL_CONVERSION_LOSS');
  requireThat(allowed.length===(source.counts.deviceLists?1:0),'CACHE_COUNT_MISMATCH');
  const mappingNames={preKeys:'preKeys',signalIdentities:'identities',sessions:'sessions',senderKeys:'senderKeys',appStateSyncKeys:'appStateSyncKeys',appStateVersions:'appStateVersions',appStateMutationMacs:'appStateMutationMacs',contacts:'contacts',privacyTokens:'privacyTokens',messageSecrets:'messageSecrets'};
  for(const [k,n] of Object.entries(mappingNames)){requireThat((snapshot[n]||[]).length===source.counts[k],'CONVERSION_COUNT_MISMATCH');}
  requireThat(source.counts.identity===1&&source.counts.signedPreKey===1&&!source.counts.senderKeyDistributions,'MISSING_CRITICAL_STATE');
  const dev=snapshot.device;ownAddress(dev,source.lids);requireThat(source.lids.length===source.counts.lidMappings,'LID_MAPPING_COUNT_MISMATCH');
  for(const pair of [dev.noiseKey,dev.identityKey,dev.signedPreKey.keyPair]){requireThat(bytes(pair.pubKey,32).some(x=>x)&&bytes(pair.privKey,32).some(x=>x),'EMPTY_DEVICE_KEY');}
  requireThat(bytes(dev.advSecretKey,32).some(x=>x)&&bytes(dev.signedPreKey.signature,64).some(x=>x),'EMPTY_DEVICE_SIGNATURE');
  for(const [field,length] of Object.entries({details:0,accountSignatureKey:32,accountSignature:64,deviceSignature:64}))requireThat(bytes(dev.account[field],length).some(x=>x),'MISSING_ACCOUNT_PROOF');
  for(const item of snapshot.identities||[])item.addr=normalizeAddr(item.addr);
  unique(snapshot.identities||[],x=>x.addr);
  if(source.extra.nctSalt)snapshot.nctSalt=source.extra.nctSalt;
  if(source.extra.privacyTokens)for(const token of snapshot.privacyTokens||[]){const p=source.extra.privacyTokens.find(x=>x.jid===token.userJid);requireThat(p&&token.timestampS*1000===p.tcTokenTimestamp,'PRIVACY_COUNT_MISMATCH');if(p.tcTokenSenderTimestamp!==undefined)token.senderTimestampS=p.tcTokenSenderTimestamp/1000;}
  if(source.extra.scope)for(const message of snapshot.messageSecrets||[]){const chat=source.extra.scope.get(message.messageId);requireThat(chat,'UNPROVEN_MESSAGE_SECRET_SCOPE');message.chatJid=chat;}
  snapshot.lidMappings=source.lids;
  return {snapshot:base64ify(snapshot),audit:{complete:true,unknownDomains:0,counts:source.counts,losses:allowed}};
}
async function atomicWrite(output,keyfile,payload){
  privateDir(path.dirname(path.resolve(output)));privateDir(path.dirname(path.resolve(keyfile)));
  requireThat(path.resolve(output)!==path.resolve(keyfile),'OUTPUT_CONFLICT');
  const key=crypto.randomBytes(32),nonce=crypto.randomBytes(12);let kfd,ofd,ok=false,plain;
  try{
    kfd=await fsp.open(keyfile,'wx',0o600);ofd=await fsp.open(output,'wx',0o600);plain=Buffer.from(JSON.stringify(payload));
    requireThat(plain.length<=LIMIT,'HANDOFF_TOO_LARGE');
    const cipher=crypto.createCipheriv('aes-256-gcm',key,nonce);cipher.setAAD(MAGIC);
    await kfd.writeFile(key);await kfd.sync();await ofd.writeFile(Buffer.concat([MAGIC,nonce,cipher.update(plain),cipher.final(),cipher.getAuthTag()]));await ofd.sync();ok=true;
  }finally{key.fill(0);plain?.fill(0);await kfd?.close();await ofd?.close();if(!ok){if(kfd)await fsp.unlink(keyfile);if(ofd)await fsp.unlink(output);}}
}
function args(argv){const o=Object.create(null);for(let i=0;i<argv.length;i++){const k=argv[i];requireThat(['--backup','--backup-key-file','--proof','--instance-id','--output','--handoff-key-file','--confirm-sha256'].includes(k)&&!own(o,k)&&argv[i+1]&&!argv[i+1].startsWith('--'),'INVALID_ARGUMENT');o[k]=argv[++i];}requireThat(Object.keys(o).length===7,'INVALID_ARGUMENT');return o;}
async function run(argv){
  requireThat(process.platform!=='win32'&&typeof process.getuid==='function','PRIVATE_UNIX_SOURCE_REQUIRED');
  const opt=args(argv);const id=opt['--instance-id'];requireThat(/^[A-Za-z0-9_-]{1,100}$/.test(id),'INVALID_INSTANCE_ID');
  const proof=JSON.parse((await privateRead(opt['--proof'],65536)).toString('utf8'));
  exact(proof,['sourceStopped','restoredOfflineCopy','backupSHA256','postgresSocketDir','postgresPort','postgresDatabase','postgresUser','postgresPasswordFile','storage','instancesDir','zapoPrefix','externalProviderSession','redisSocket','redisPrefix','redisDatabase','redisUsername','redisPasswordFile']);
  requireThat(proof.sourceStopped===true&&proof.restoredOfflineCopy===true&&proof.externalProviderSession===false,'OFFLINE_SOURCE_PROOF_REQUIRED');
  requireThat(!fs.existsSync(opt['--output'])&&!fs.existsSync(opt['--handoff-key-file']),'OUTPUT_ALREADY_EXISTS');
  const backup=await verifyBackup(opt['--backup'],opt['--backup-key-file']);
  requireThat(backup.sha===proof.backupSHA256&&backup.sha===opt['--confirm-sha256'],'BACKUP_PROOF_MISMATCH');
  requireThat(backup.manifest.databaseProvider==='postgresql','UNSUPPORTED_DATABASE_PROVIDER');
  requireThat(proof.storage!=='baileys-files'||backup.manifest.includes.instances===true,'MISSING_INSTANCE_ARCHIVE');
  requireThat(!['baileys-prisma-redis','baileys-redis'].includes(proof.storage)||backup.manifest.includes.redis===true,'MISSING_REDIS_ARCHIVE');
  privateDir(proof.postgresSocketDir);
  requireThat(typeof proof.postgresDatabase==='string'&&/^connect_migration_[a-zA-Z0-9_]+$/.test(proof.postgresDatabase)&&/^connect_migration_[a-zA-Z0-9_]+$/.test(proof.postgresUser)&&int(proof.postgresPort)>0&&int(proof.postgresPort)<=65535,'ISOLATED_DATABASE_REQUIRED');
  const socket=path.join(proof.postgresSocketDir,'.s.PGSQL.'+proof.postgresPort);requireThat(fs.lstatSync(socket).isSocket(),'LOCAL_SOCKET_REQUIRED');
  const {Client}=require('pg');
  const password=proof.postgresPasswordFile?(await privateRead(proof.postgresPasswordFile,4096)).toString('utf8').trim():undefined;
  const client=new Client({host:proof.postgresSocketDir,port:int(proof.postgresPort),database:proof.postgresDatabase,user:proof.postgresUser,password,ssl:false,connectionTimeoutMillis:5000,statement_timeout:30000,application_name:'connect_offline_session_export'});
  try{
    await client.connect();await client.query('BEGIN ISOLATION LEVEL REPEATABLE READ READ ONLY');await client.query("SET LOCAL search_path TO pg_catalog, public");
    const db=(await client.query('SELECT pg_catalog.current_database() AS name, pg_catalog.current_setting(\'transaction_read_only\') AS ro, pg_catalog.inet_server_addr() AS addr, current_user AS user')).rows[0];
    requireThat(db.name===proof.postgresDatabase&&db.ro==='on'&&db.addr===null&&db.user===proof.postgresUser,'READ_ONLY_LOCAL_DB_REQUIRED');
    const role=(await client.query('SELECT rolsuper,rolcreatedb,rolcreaterole,rolreplication FROM pg_catalog.pg_roles WHERE rolname=current_user')).rows[0];
    requireThat(role&&!role.rolsuper&&!role.rolcreatedb&&!role.rolcreaterole&&!role.rolreplication,'READ_ONLY_DB_USER_REQUIRED');
    const result=(await client.query('SELECT "id","integration","ownerJid" FROM "public"."Instance" WHERE "id"=$1',[id])).rows;
    requireThat(result.length===1&&result[0].id===id,'SOURCE_INSTANCE_NOT_FOUND');
    const instance=result[0];requireThat(['WHATSAPP-ZAPO','WHATSAPP-BAILEYS'].includes(instance.integration),'UNSUPPORTED_SOURCE_PROVIDER');
    const from=instance.integration==='WHATSAPP-ZAPO'?await readZapo(client,proof,instance):await readBaileys(client,proof,instance);
    const deviceJid=from.provider==='zapo'?from.data.credentials.meJid:from.data.creds.me?.id;
    requireThat(instance.ownerJid&&jid(instance.ownerJid).user===jid(deviceJid).user,'INSTANCE_OWNER_MISMATCH');
    requireThat(require('wa-store-migrate/package.json').version==='0.1.1','MIGRATOR_VERSION_MISMATCH');
    const {migrate}=require('wa-store-migrate');
    const converted=convert(from,migrate);
    await client.query('ROLLBACK');
    const payload={format:'connect-wa-session/v1',converter:'wa-store-migrate@0.1.1',sourceProvider:instance.integration,sourceInstanceId:id,sourceBackupSHA256:backup.sha,sourceStopped:true,...converted};
    await atomicWrite(opt['--output'],opt['--handoff-key-file'],payload);
    console.log(JSON.stringify({ok:true,counts:converted.audit.counts,losses:converted.audit.losses,historyPreservedInBackup:from.extra.historyCounts||{}}));
  }finally{await client.end();}
}
if(require.main===module){run(process.argv.slice(2)).catch(e=>{console.error(e instanceof SafeError?e.message:'MIGRATION_REFUSED');process.exitCode=1;});}
module.exports={readTar,verifyBackup,convert,atomicWrite,addBaileysKey,run};
