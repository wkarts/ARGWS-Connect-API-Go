#!/usr/bin/env python3
import json, re, sys
try:
    c=json.load(sys.stdin)
    mode=sys.argv[1]
    rabbit=len(sys.argv)>2 and sys.argv[2]=='rabbitmq'
    services=c["services"]
    wanted={"connect-api"}|({"postgres"} if mode=="postgres" else {"mysql"} if mode=="mysql" else set())|({"rabbitmq"} if rabbit else set())
    if set(services)!=wanted: raise ValueError("Serviços não correspondem aos perfis selecionados. Não combine PostgreSQL e MySQL.")
    app=services["connect-api"]["environment"]
    api=app["AUTHENTICATION_API_KEY"]
    if len(api)<32 or len(set(api))<12: raise ValueError("Gere chave administrativa aleatória de no mínimo 32 caracteres.")
    expected={"sqlite":"sqlite","postgres":"postgresql","mysql":"mysql"}[mode]
    # External database via base and explicit operator environment is still allowed.
    if mode!="sqlite" and app["DATABASE_PROVIDER"]!=expected: raise ValueError("Provedor divergente.")
    values=[]
    if mode=="postgres": values.append(services["postgres"]["environment"]["POSTGRES_PASSWORD"])
    if mode=="mysql":
        m=services["mysql"]["environment"]; values.extend([m["MYSQL_PASSWORD"],m["MYSQL_ROOT_PASSWORD"]])
    if rabbit: values.append(services["rabbitmq"]["environment"]["RABBITMQ_DEFAULT_PASS"])
    if any(not re.fullmatch(r"[0-9a-fA-F]{64,}",p or "") or len(set(p.lower()))<12 for p in values) or len(set(values))!=len(values):
        raise ValueError("Senhas de infraestrutura local devem ser hex aleatórias distintas (openssl rand -hex 32).")
    if any(s.get("ports") for k,s in services.items() if k!="connect-api"):
        raise ValueError("Somente a porta do Connect API pode ser publicada.")
    print("CONFIGURACAO_DEPLOY_VALIDADA")
except ValueError as e:
    # Do not include JSON or resolved values in output.
    if isinstance(e,json.JSONDecodeError): print("Configuração Compose inválida.",file=sys.stderr)
    else: print(str(e),file=sys.stderr)
    sys.exit(1)
except Exception:
    print("Configuração Compose inválida; revise os parâmetros em .env.",file=sys.stderr)
    sys.exit(1)
