#!/usr/bin/env python3
import json,re,sys
from urllib.parse import urlsplit, unquote
def expect(condition,message):
    if not condition: raise ValueError(message)
def check_uri(uri,schemes,host,port,database,user,password,query=""):
    try:
        u=urlsplit(uri)
        return (u.scheme in schemes and u.hostname==host and u.port==port and u.path=="/"+database and unquote(u.username or "")==user and unquote(u.password or "")==password and u.query==query and not u.fragment)
    except Exception:return False
try:
    c=json.load(sys.stdin); services=c["services"]; names=set(services)-{"connect-api"}
    expect(names<={"postgres","mysql","rabbitmq","redis","minio","minio-init"} and not {"postgres","mysql"}<=names,"Selecione somente um banco local (postgres ou mysql) e RabbitMQ opcional.")
    app=services["connect-api"]["environment"];provider=app["DATABASE_PROVIDER"].lower();uri=app.get("DATABASE_CONNECTION_URI","")
    api=app["AUTHENTICATION_API_KEY"]
    expect(isinstance(api,str) and len(api)>=32 and len(set(api))>=12,"Gere chave administrativa aleatória de no mínimo 32 caracteres.")
    values=[]
    expect(provider in ("sqlite","sqlite3","postgresql","postgres","mysql"),"DATABASE_PROVIDER inválido.")
    if "postgres" in names:
        env=services["postgres"]["environment"];password=env["POSTGRES_PASSWORD"];values.append(password)
        expect(provider in ("postgresql","postgres") and app.get("DATABASE_SCHEMA")=="connect_api_go" and check_uri(uri,("postgres","postgresql"),"postgres",5432,"connect_api_go","connect_api",password,"sslmode=disable"),"Perfil postgres exige DATABASE_PROVIDER=postgresql, schema e URI locais compatíveis com POSTGRES_PASSWORD.")
    elif "mysql" in names:
        env=services["mysql"]["environment"];password=env["MYSQL_PASSWORD"];values.extend([password,env["MYSQL_ROOT_PASSWORD"]])
        expect(provider=="mysql" and app.get("DATABASE_SCHEMA")=="connect_api_go" and check_uri(uri,("mysql",),"mysql",3306,"connect_api_go","connect_api",password,"tls=false"),"Perfil mysql exige DATABASE_PROVIDER=mysql, schema e URI locais compatíveis com MYSQL_PASSWORD.")
    elif provider in ("sqlite","sqlite3"):
        expect(not uri and not app.get("DATABASE_SCHEMA"),"SQLite não aceita URI/schema de banco remoto.")
    else:
        try: host=urlsplit(uri).hostname
        except Exception:host=None
        expect(bool(host) and host not in ("postgres","mysql"),"Provedor externo exige URI válida; para banco local habilite o perfil correspondente.")
    rabbit=app.get("RABBITMQ_ENABLED","false").lower()=="true";rabbit_uri=app.get("RABBITMQ_URI","")
    if "rabbitmq" in names:
        env=services["rabbitmq"]["environment"];password=env["RABBITMQ_DEFAULT_PASS"];values.append(password)
        expect(rabbit and check_uri(rabbit_uri,("amqp",),"rabbitmq",5672,"connect_api","connect_api",password),"Perfil rabbitmq exige RABBITMQ_ENABLED=true e URI local compatível com RABBITMQ_PASSWORD.")
    elif rabbit:
        try: host=urlsplit(rabbit_uri).hostname
        except Exception:host=None
        expect(bool(host) and host!="rabbitmq","RabbitMQ externo exige URI válida; para broker local habilite o perfil rabbitmq.")
    expect(("minio" in names)==("minio-init" in names),"MinIO local requer inicializador do bucket.")
    s3=app.get("S3_ENABLED","false").lower()=="true";s3proxy=app.get("S3_INTERNAL_PROXY","false").lower()=="true"
    if "minio" in names:
        m=services["minio"]["environment"];init=services["minio-init"]["environment"];root=m["MINIO_ROOT_PASSWORD"];secret=init["MINIO_APP_PASSWORD"];values.extend([root,secret])
        expect(root==init["MINIO_ROOT_PASSWORD"] and s3 and s3proxy and app.get("S3_ENDPOINT")=="http://minio:9000" and not app.get("S3_PUBLIC_ENDPOINT") and app.get("S3_BUCKET")=="connect-api-media" and app.get("S3_ACCESS_KEY")=="connect-api-media" and app.get("S3_SECRET_KEY")==secret,"MinIO local exige configuração S3 privada e credenciais compatíveis; bucket dedicado.")
    elif s3:
        expect(app.get("S3_ENDPOINT")!="http://minio:9000","Habilite perfil minio ou configure S3 externo autorizado.")
    if "redis" in names: values.append(services["redis"]["environment"]["REDIS_PASSWORD"])
    expect(not any(not isinstance(p,str) or not re.fullmatch(r"[0-9a-fA-F]{64,}",p) or len(set(p.lower()))<12 for p in values) and len(set(values))==len(values),"Senhas de infraestrutura local devem ser hex aleatórias distintas (openssl rand -hex 32).")
    expect(not any(s.get("ports") for k,s in services.items() if k!="connect-api"),"Somente a porta do Connect API pode ser publicada.")
    if "--services" in sys.argv: print(" ".join(n for n in ("postgres","mysql","rabbitmq","redis","minio") if n in names))
    else:print("CONFIGURACAO_DEPLOY_VALIDADA")
except ValueError as e:
    if isinstance(e,json.JSONDecodeError): print("Configuração Compose inválida.",file=sys.stderr)
    else: print(str(e),file=sys.stderr)
    sys.exit(1)
except Exception:
    print("Configuração Compose inválida; revise os parâmetros em .env.",file=sys.stderr)
    sys.exit(1)
