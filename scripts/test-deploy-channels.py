#!/usr/bin/env python3
"""Real Docker Compose config validation; no container runs or registry writes."""
import json, os, pathlib, subprocess, sys
ROOT=pathlib.Path(__file__).resolve().parents[1]
lock=json.loads((ROOT/"deploy/infrastructure-images.json").read_text())["images"]
synthetic={"AUTHENTICATION_API_KEY":"0123456789abcdef"*4,"POSTGRES_PASSWORD":"a1234567890bcdef"*4,"MYSQL_PASSWORD":"b1234567890acdef"*4,"MYSQL_ROOT_PASSWORD":"c1234567890abdef"*4,"RABBITMQ_PASSWORD":"d1234567890abcef"*4}

for channel,tag in (("develop","develop"),("production","latest")):
    folder=ROOT/"deploy"/channel
    for mode in ("sqlite","postgres","mysql"):
        for rabbit in (False,True):
            args=["docker","compose","--env-file",str(folder/".env.example"),"-f",str(folder/"compose.yaml")]
            if mode!="sqlite": args+=["-f",str(folder/("compose."+mode+".yaml")),"--profile",mode]
            if rabbit: args+=["-f",str(folder/"compose.rabbitmq.yaml"),"--profile","rabbitmq"]
            p=subprocess.run(args+["config","--format","json"],cwd=folder,env={**os.environ,**synthetic},capture_output=True)
            if p.returncode: raise SystemExit("Compose inválido: "+channel+"/"+mode+(" + RabbitMQ" if rabbit else ""))
            c=json.loads(p.stdout);s=c["services"];app=s["connect-api"]
            expected={"connect-api"}|({mode} if mode!="sqlite" else set())|({"rabbitmq"} if rabbit else set())
            assert set(s)==expected
            assert app["image"]=="ghcr.io/wkarts/argws-connect-api-go:"+tag
            assert app["environment"]["DATABASE_PROVIDER"]=={"sqlite":"sqlite","postgres":"postgresql","mysql":"mysql"}[mode]
            assert app["environment"]["RABBITMQ_ENABLED"].lower()==("true" if rabbit else "false")
            assert len(app["ports"])==1 and int(app["ports"][0]["target"])==8080
            assert app["read_only"] and "ALL" in app["cap_drop"]
            assert any(pathlib.Path(v["source"])==folder/"data" and v["target"]=="/data" for v in app["volumes"])
            for name in expected-{"connect-api"}:
                item=lock[name]
                assert s[name]["image"]==item["target"]+":"+item["tag"]
                assert not s[name].get("ports") and s[name].get("healthcheck") and c["networks"]["infra"]["internal"]
                assert name in app["depends_on"] and app["depends_on"][name]["condition"]=="service_healthy"
                assert any(pathlib.Path(v["source"])==folder/name for v in s[name]["volumes"])
            probe=subprocess.run([sys.executable,str(folder/"validate-config.py"),mode,"rabbitmq" if rabbit else ""],input=p.stdout,capture_output=True)
            if probe.returncode:raise SystemExit("Validação de configuração/segredos falhou.")
            if rabbit:
                bad=json.loads(p.stdout);bad["services"]["rabbitmq"]["environment"]["RABBITMQ_DEFAULT_PASS"]="weak"
                rejected=subprocess.run([sys.executable,str(folder/"validate-config.py"),mode,"rabbitmq"],input=json.dumps(bad).encode(),capture_output=True)
                assert rejected.returncode!=0 and b"weak" not in rejected.stderr
            print("PASS",channel,mode,"rabbitmq="+str(rabbit))
print("DEPLOY_CHANNELS_VERIFIED_12")
