#!/usr/bin/env python3
"""Validate actual Compose models with synthetic credentials; never start containers."""
import itertools,json,os,pathlib,subprocess,sys
ROOT=pathlib.Path(__file__).resolve().parents[1]
synthetic={k:format(i,"02x")+"0123456789abcdef"*4 for i,k in enumerate(("AUTHENTICATION_API_KEY","POSTGRES_PASSWORD","MYSQL_PASSWORD","MYSQL_ROOT_PASSWORD","RABBITMQ_PASSWORD","REDIS_PASSWORD","MINIO_ROOT_PASSWORD","MINIO_APP_PASSWORD"),1)}
count=0
for channel,tag in (("develop","develop"),("production","latest")):
    folder=ROOT/"deploy"/channel
    for mode,rabbit,redis,minio in itertools.product(("sqlite","postgres","mysql"),(False,True),(False,True),(False,True)):
        profiles=([mode] if mode!="sqlite" else [])+([ "rabbitmq" ] if rabbit else [])+([ "redis" ] if redis else [])+([ "minio" ] if minio else [])
        uri={"sqlite":"","postgres":"postgresql://connect_api:"+synthetic["POSTGRES_PASSWORD"]+"@postgres:5432/connect_api_go?sslmode=disable","mysql":"mysql://connect_api:"+synthetic["MYSQL_PASSWORD"]+"@mysql:3306/connect_api_go?tls=false"}[mode]
        env={**os.environ,**synthetic,"COMPOSE_PROFILES":",".join(profiles),"DATABASE_PROVIDER":{"sqlite":"sqlite","postgres":"postgresql","mysql":"mysql"}[mode],"DATABASE_CONNECTION_URI":uri,"DATABASE_SCHEMA":"" if mode=="sqlite" else "connect_api_go","RABBITMQ_ENABLED":str(rabbit).lower(),"RABBITMQ_URI":"amqp://connect_api:"+synthetic["RABBITMQ_PASSWORD"]+"@rabbitmq:5672/connect_api" if rabbit else "","S3_ENABLED":str(minio).lower(),"S3_INTERNAL_PROXY":str(minio).lower(),"S3_SECRET_KEY":synthetic["MINIO_APP_PASSWORD"]}
        p=subprocess.run(["docker","compose","--env-file",str(folder/".env.example"),"-f",str(folder/"compose.yaml"),"config","--format","json"],cwd=folder,env=env,capture_output=True)
        if p.returncode:raise SystemExit("Compose inválido: "+channel+" "+str(profiles))
        c=json.loads(p.stdout);s=c["services"];app=s["connect-api"];expected={"connect-api",*profiles}|({"minio-init"} if minio else set())
        assert set(s)==expected,(set(s),expected)
        assert app["image"]=="ghcr.io/wkarts/argws-connect-api-go:"+tag
        assert len(app["ports"])==1 and int(app["ports"][0]["target"])==8080
        assert app["read_only"] and "ALL" in app["cap_drop"]
        assert any(pathlib.Path(v["source"])==folder/"data" and v["target"]=="/data" for v in app["volumes"])
        for name in expected-{"connect-api","minio-init"}:
            assert s[name]["image"]=="ghcr.io/wkarts/argws-connect-api-go-"+name+":latest"
            assert not s[name].get("ports") and s[name].get("healthcheck") and c["networks"]["infra"]["internal"]
            assert any(pathlib.Path(v["source"])==folder/name for v in s[name]["volumes"])
            if name!="redis":assert app["depends_on"][name]["condition"]=="service_healthy"
        assert "redis" not in app.get("depends_on",{})
        if minio:
            assert not s["minio-init"].get("ports")
            assert s["minio-init"]["image"]==s["minio"]["image"]
            assert app["depends_on"]["minio-init"]["condition"]=="service_completed_successfully"
        probe=subprocess.run([sys.executable,str(folder/"validate-config.py")],input=p.stdout,capture_output=True)
        assert probe.returncode==0,probe.stderr.decode()
        if minio:
            bad=json.loads(p.stdout);bad["services"]["minio-init"]["environment"]["MINIO_APP_PASSWORD"]="weak"
            rejected=subprocess.run([sys.executable,str(folder/"validate-config.py")],input=json.dumps(bad).encode(),capture_output=True)
            assert rejected.returncode!=0 and b"weak" not in rejected.stderr
        count+=1
print("DEPLOY_CHANNELS_VERIFIED_"+str(count))
