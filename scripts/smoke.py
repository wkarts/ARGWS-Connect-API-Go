#!/usr/bin/env python3
import subprocess,tempfile,os,time,json,urllib.request,urllib.error,sys,hashlib
with tempfile.TemporaryDirectory() as d:
 env={**os.environ,"AUTHENTICATION_API_KEY":"local-smoke-fixture-key","DATA_DIR":d,"LISTEN_ADDR":"127.0.0.1:18081","AUTO_CONNECT":"false"}
 p=subprocess.Popen([sys.argv[1] if len(sys.argv)>1 else './dist/connect-api'],env=env,stdout=subprocess.PIPE,stderr=subprocess.PIPE)
 try:
  base='http://127.0.0.1:18081'
  for _ in range(50):
   try:
    with urllib.request.urlopen(base+'/health',timeout=1) as x: health=json.load(x)
    break
   except Exception:time.sleep(.1)
  else:raise RuntimeError('health unavailable')
  assert health['status']=='ok'
  data=json.dumps({'instanceName':'offline-fixture','integration':'WHATSAPP-WHATSMEOW','qrcode':False}).encode()
  req=urllib.request.Request(base+'/instance/create',data=data,headers={'Content-Type':'application/json','apikey':'local-smoke-fixture-key'})
  with urllib.request.urlopen(req) as r: body=json.load(r);assert r.status==201 and body['instance']['status']=='close'
  req=urllib.request.Request(base+'/instance/connectionState/offline-fixture',headers={'apikey':body['hash']})
  with urllib.request.urlopen(req) as r: assert json.load(r)['instance']['state']=='close'
  # Actual portable executable: capability is conditional, offline catalogue must refuse.
  req=urllib.request.Request(base+'/business/capabilities/offline-fixture',headers={'apikey':body['hash']})
  with urllib.request.urlopen(req,timeout=5) as r:
   capability=json.load(r); assert capability['status']=='experimental' and capability['readCatalog'] and capability['readCollections'] and capability['writeCatalog'] is True and capability['writeReady'] is False and capability['writeCollections'] is False
  for method,endpoint,token,data,expected in [('GET','capabilities','wrong-fixture-key',None,401),('POST','getCatalog',body['hash'],b'{}',409),('POST','getCollections',body['hash'],b'{}',409),('POST','getCatalog',body['hash'],b'{"limit":0}',400)]:
   req=urllib.request.Request(base+'/business/'+endpoint+'/offline-fixture',data=data,method=method,headers={'apikey':token,'Content-Type':'application/json'})
   try:
    urllib.request.urlopen(req,timeout=5);raise AssertionError('offline catalog unexpectedly succeeded')
   except urllib.error.HTTPError as e: assert e.code==expected,(endpoint,e.code,expected)
  req=urllib.request.Request(base+'/business/productDelete/offline-fixture',data=json.dumps({'requestId':'offline-catalog-0001','expectedOwnerJid':'5511999999999@s.whatsapp.net','productId':'12345','confirm':True}).encode(),method='POST',headers={'apikey':body['hash'],'Content-Type':'application/json'})
  try:
   urllib.request.urlopen(req,timeout=5);raise AssertionError('offline catalogue mutation unexpectedly succeeded')
  except urllib.error.HTTPError as e: assert e.code==409,e.code
  print('PASS native catalog capability, scope and disconnected mutation guard; no WhatsApp connection')
  if os.environ.get('MANAGER_DIR'):
   with urllib.request.urlopen(base+'/manager/',timeout=5) as x: assert x.status==200 and b'/manager/assets/' in x.read()
   with urllib.request.urlopen(base+'/manager/assets/runtime-config.js',timeout=5) as x: assert b'\"docs\":true' in x.read()
  with urllib.request.urlopen(base+'/manager/docs/',timeout=5) as x:
   assert 'frame-ancestors \'self\'' in x.headers.get('Content-Security-Policy','') and b'Connect|API DOCs' in x.read()
  for path in ['openapi.json','openapi-graph-compat.json','openapi-meta-templates.json']:
   with urllib.request.urlopen(base+'/manager/docs/'+path,timeout=5) as x:
    assert x.status==200 and json.load(x)['paths']
  # Exercise the actual running Manager's maintenance coordinator with
  # synthetic SQLite data; never starts an authenticated WhatsApp session.
  key='local-smoke-fixture-key'
  passphrase='local-smoke-backup-fixture-password'
  def backup_json(path, data=None):
   req=urllib.request.Request(base+'/manager-api/v1/backups'+path,data=None if data is None else json.dumps(data).encode(),headers={'apikey':key,'Content-Type':'application/json'})
   with urllib.request.urlopen(req,timeout=10) as response: return json.load(response)
  def backup_job():
   for _ in range(160):
    job=backup_json('')['job']
    if job['state']!='running': return job
    time.sleep(.15)
   raise RuntimeError('backup smoke timed out')
  backup_json('',{'passphrase':passphrase,'confirmation':'CRIAR BACKUP COM MANUTENCAO'})
  job=backup_job()
  assert job['state']=='complete' and job.get('backupId'),job.get('message')
  req=urllib.request.Request(base+'/manager-api/v1/backups/'+job['backupId']+'/download',headers={'apikey':key})
  with urllib.request.urlopen(req,timeout=10) as r: assert r.read().startswith(b'CONNECT-GO-BACKUP-1\n')
  backup_json('/'+job['backupId']+'/restore',{'passphrase':passphrase,'confirmation':'RESTAURAR EM AREA ISOLADA'})
  restored=backup_job()
  assert restored['state']=='complete' and restored.get('activationPlan') and os.path.isfile(os.path.join(d,'restores',restored['restoreId'],'storage-migration.pending')),restored.get('message')
  with urllib.request.urlopen(base+'/health',timeout=5) as r: assert json.load(r)['status']=='ok'
  print('PASS Manager backup and staged restore, source remains active')
  print('PASS binary smoke: health, create isolated real SQLite/WhatsMeow offline, scoped connectionState, no WhatsApp network connection')
 finally:
  p.terminate();p.wait(timeout=10)
