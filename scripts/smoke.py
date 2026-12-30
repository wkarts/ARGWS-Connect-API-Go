#!/usr/bin/env python3
import subprocess,tempfile,os,time,json,urllib.request,sys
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
  if os.environ.get('MANAGER_DIR'):
   with urllib.request.urlopen(base+'/manager/',timeout=5) as x: assert x.status==200 and b'/manager/assets/' in x.read()
   with urllib.request.urlopen(base+'/manager/assets/runtime-config.js',timeout=5) as x: assert b'\"docs\":true' in x.read()
  with urllib.request.urlopen(base+'/manager/docs/',timeout=5) as x:
   assert 'frame-ancestors \'self\'' in x.headers.get('Content-Security-Policy','') and b'Connect|API DOCs' in x.read()
  for path in ['openapi.json','openapi-graph-compat.json','openapi-meta-templates.json']:
   with urllib.request.urlopen(base+'/manager/docs/'+path,timeout=5) as x:
    assert x.status==200 and json.load(x)['paths']
  print('PASS binary smoke: health, create isolated real SQLite/WhatsMeow offline, scoped connectionState, no WhatsApp network connection')
 finally:
  p.terminate();p.wait(timeout=10)
