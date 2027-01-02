#!/usr/bin/env python3
"""Validate one real Compose per channel without running containers."""
import itertools,json,os,pathlib,subprocess,sys
ROOT=pathlib.Path(__file__).resolve().parents[1]
synthetic={k:format(i,"02x")+"0123456789abcdef"*4 for i,k in enumerate(("AUTHENTICATION_API_KEY","POSTGRES_PASSWORD","RABBITMQ_PASSWORD","MINIO_ROOT_PASSWORD","MINIO_APP_PASSWORD"),1)}
count=0
for channel,tag in (("develop","develop"),("production","latest")):
    folder=ROOT/"deploy"/channel
    args=["docker","compose","--env-file",str(folder/".env.example"),"-f",str(folder/"compose.yaml")]
    default=subprocess.run(args+["config","--services"],cwd=folder,env={**os.environ,**synthetic},capture_output=True,check=True).stdout.decode().split()
    assert set(default)=={"connect-api","postgres","minio","minio-init","rabbitmq"},default
    for rabbit,minio in itertools.product((False,True),repeat=2):
        profiles=["postgres"]+(["rabbitmq"] if rabbit else [])+(["minio"] if minio else [])
        env={**os.environ,**synthetic,"COMPOSE_PROFILES":",".join(profiles),"DATABASE_PROVIDER":"postgresql","WHATSAPP_SESSION_PROVIDER":"postgresql","DATABASE_CONNECTION_URI":"postgresql://connect_api:"+synthetic["POSTGRES_PASSWORD"]+"@postgres:5432/connect_api_go?sslmode=disable","DATABASE_SCHEMA":"connect_api_go","RABBITMQ_ENABLED":str(rabbit).lower(),"RABBITMQ_URI":"amqp://connect_api:"+synthetic["RABBITMQ_PASSWORD"]+"@rabbitmq:5672/connect_api" if rabbit else "","RABBITMQ_MEDIA_ENABLED":str(rabbit and minio).lower(),"S3_ENABLED":str(minio).lower(),"S3_INTERNAL_PROXY":str(minio).lower(),"S3_SECRET_KEY":synthetic["MINIO_APP_PASSWORD"]}
        p=subprocess.run(args+["config","--format","json"],cwd=folder,env=env,capture_output=True)
        if p.returncode:raise SystemExit("Compose inválido: "+channel+" "+str(profiles))
        c=json.loads(p.stdout);s=c["services"];app=s["connect-api"];expected={"connect-api",*profiles}|({"minio-init"} if minio else set())
        assert set(s)==expected,(set(s),expected)
        assert app["image"]=="ghcr.io/wkarts/argws-connect-api-go:"+tag
        assert len(app["ports"])==1 and int(app["ports"][0]["target"])==8080
        assert app["read_only"] and "ALL" in app["cap_drop"]
        assert app["environment"]["DATABASE_PROVIDER"]=="postgresql" and app["environment"]["WHATSAPP_SESSION_PROVIDER"]=="postgresql"
        assert any(pathlib.Path(v["source"])==folder/"data" and v["target"]=="/data" for v in app["volumes"])
        for name in expected-{"connect-api","minio-init"}:
            assert s[name]["image"]=="ghcr.io/wkarts/argws-connect-api-go-"+name+":latest"
            assert not s[name].get("ports") and s[name].get("healthcheck") and c["networks"]["infra"]["internal"]
            assert any(pathlib.Path(v["source"])==folder/name for v in s[name]["volumes"])
            assert app["depends_on"][name]["condition"]=="service_healthy"
        if minio:
            assert not s["minio-init"].get("ports")
            assert s["minio-init"]["image"]==s["minio"]["image"]
            assert app["depends_on"]["minio-init"]["condition"]=="service_completed_successfully"
        probe=subprocess.run([sys.executable,str(folder/"validate-config.py")],input=p.stdout,capture_output=True)
        assert probe.returncode==0,probe.stderr.decode()
        for field,value in (("DATABASE_PROVIDER","sqlite"),("WHATSAPP_SESSION_PROVIDER","sqlite")):
            bad=json.loads(p.stdout);bad["services"]["connect-api"]["environment"][field]=value
            invalid=subprocess.run([sys.executable,str(folder/"validate-config.py")],input=json.dumps(bad).encode(),capture_output=True)
            assert invalid.returncode!=0,"SQLite accepted in new Docker channel"
        if minio:
            bad=json.loads(p.stdout);bad["services"]["minio-init"]["environment"]["MINIO_APP_PASSWORD"]="weak"
            invalid=subprocess.run([sys.executable,str(folder/"validate-config.py")],input=json.dumps(bad).encode(),capture_output=True)
            assert invalid.returncode!=0 and b"weak" not in invalid.stderr
        count+=1
print("DEPLOY_POSTGRES_CHANNELS_VERIFIED_"+str(count))
