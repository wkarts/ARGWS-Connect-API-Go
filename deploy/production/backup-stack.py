#!/usr/bin/env python3
"""Offline, encrypted backup of the self-contained Connect API Docker stack.
Run as the host administrator. No Docker socket is exposed to the app.
"""
import argparse
import datetime
import fcntl
import getpass
import hashlib
import json
import os
from pathlib import Path, PurePosixPath
import re
import shutil
import stat
import subprocess
import sys
import tarfile
import tempfile

FORMAT = "connect-api-docker-backup-1"
SERVICES = {"connect-api", "postgres", "rabbitmq", "minio", "minio-init"}
VOLUMES = {"connect-api": ("data", "/data"), "postgres": ("postgres", "/var/lib/postgresql/data"),
           "rabbitmq": ("rabbitmq", "/var/lib/rabbitmq"), "minio": ("minio", "/data")}
FILES = {"stack.json", "source.env", "source.compose.yaml", "postgres.dump",
         "data.tar", "minio.tar", "objects.json", "store.json"}
MAX_FILES = 1000000
MAX_BYTES = 1 << 40
# Compose interpolation must not depend on environment values supplied by sudo
# or a calling CI. The source .env (and exact running container) is authoritative.
ENV = {k: v for k, v in os.environ.items() if k in ("PATH", "HOME", "LANG", "LC_ALL", "DOCKER_CONFIG")}
ENV["COMPOSE_PROFILES"] = "postgres,rabbitmq,minio"

class Guard(Exception):
    pass

def require(ok, message):
    if not ok:
        raise Guard(message)

def run(args, *, inp=None, out=None, capture=True):
    try:
        p = subprocess.run(args, stdin=inp, stdout=out if out is not None else subprocess.PIPE if capture else subprocess.DEVNULL,
                           stderr=subprocess.DEVNULL, env=ENV, check=False)
    except OSError:
        raise Guard("Comando de manutenção indisponível.") from None
    require(p.returncode == 0, "Etapa falhou: " + " ".join(args[:2]) + ". Consulte os serviços sem divulgar segredos.")
    return p.stdout

def sha(path):
    h = hashlib.sha256()
    with path.open("rb") as f:
        for b in iter(lambda: f.read(1024 * 1024), b""):
            h.update(b)
    return h.hexdigest()

def write_json(path, value):
    path.write_text(json.dumps(value, ensure_ascii=True, sort_keys=True, separators=(",", ":")) + "\n", encoding="utf-8")

def private_regular(path, limit=MAX_BYTES):
    st = path.lstat()
    require(stat.S_ISREG(st.st_mode) and st.st_nlink == 1 and st.st_size <= limit, "Arquivo inválido ou link não permitido.")
    return st

def directory(path):
    require(path.is_dir() and not path.is_symlink() and path.resolve() == path, "Diretório de manutenção inválido.")

def secret(confirm=False, stdin=False):
    def read(prompt):
        return sys.stdin.readline(1026).rstrip("\r\n") if stdin else getpass.getpass(prompt)
    a = read("Senha do backup (16 ou mais caracteres): ")
    require(16 <= len(a.encode()) <= 1024 and "\n" not in a and "\r" not in a, "Senha inválida.")
    if confirm:
        require(a == read("Confirme a senha: "), "Senhas divergentes.")
    return a.encode() + b"\n"

def gpg(action, src, dst, passphrase):
    # A private temporary GNUPGHOME avoids user keyrings, config/plugins, or
    # persistence of the passphrase. GPG verifies MDC before we inspect tar.
    with tempfile.TemporaryDirectory(prefix="connect-gpg-", dir=dst.parent) as home:
        args = ["gpg", "--no-options", "--homedir", home, "--batch", "--yes",
                "--pinentry-mode", "loopback", "--passphrase-fd", "0",
                "--output", str(dst)]
        args += ["--symmetric", "--cipher-algo", "AES256", "--s2k-mode", "3",
                 "--s2k-digest-algo", "SHA256", "--s2k-count", "65011712", "--compress-algo", "none"] if action == "encrypt" else ["--decrypt"]
        p = subprocess.run(args + [str(src)], input=passphrase, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, env=ENV)
        require(p.returncode == 0, "Falha na criptografia/autenticação do backup; senha incorreta ou arquivo corrompido.")

def inspect_json(args):
    return json.loads(run(args))

def compose(root, project, *args, **kwargs):
    return run(["docker", "compose", "--project-directory", str(root), "--env-file", str(root / ".env"),
                "-p", project, "-f", str(root / "compose.yaml"), *args], **kwargs)

def image_info(ref):
    r = inspect_json(["docker", "image", "inspect", ref])[0]
    require(re.fullmatch(r"sha256:[0-9a-f]{64}", r["Id"]), "Imagem inválida.")
    return {"id": r["Id"], "digests": r.get("RepoDigests") or []}

def config(root, project, isolated=False):
    raw = compose(root, project, "config", "--format", "json")
    c = json.loads(raw)
    services = c["services"]
    require(set(services) == SERVICES, "Backup requer stack local completa PostgreSQL/RabbitMQ/MinIO.")
    # Invoke the bundled validator without ever printing its input (secrets).
    vpath = Path(__file__).resolve().with_name("validate-config.py")
    p = subprocess.run([sys.executable, str(vpath)], input=raw, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, env=ENV)
    require(p.returncode == 0, "Stack inválida. Verifique configuração antes do backup.")
    for name, (rel, target) in VOLUMES.items():
        mounts = services[name].get("volumes", [])
        require(len(mounts) == 1 and mounts[0]["type"] == "bind" and mounts[0]["target"] == target
                and Path(mounts[0]["source"]) == root / rel, "Volume externo ou caminho não canônico.")
    require(services["minio-init"]["image"] == services["minio"]["image"], "Imagens MinIO divergentes.")
    require(set(c["networks"]) == ({"infra"} if isolated else {"default", "infra"}) and c["networks"]["infra"].get("internal") is True,
            "Rede de infraestrutura deve ser isolada.")
    require(not any(s.get("privileged") or s.get("network_mode") or s.get("devices") or s.get("build") for s in services.values()), "Configuração Docker não canônica.")
    return c

def project_containers(project):
    ids = run(["docker", "ps", "-aq", "--filter", "label=com.docker.compose.project=" + project]).decode().split()
    return inspect_json(["docker", "inspect", *ids]) if ids else []

def source_check(root, project, c, images, minio_running=True):
    found = {}
    for x in project_containers(project):
        labels = x["Config"]["Labels"]
        name = labels.get("com.docker.compose.service")
        require(name in SERVICES and name not in found and not labels.get("com.docker.compose.oneoff", "").lower() == "true",
                "Há réplica, container avulso ou serviço desconhecido no projeto.")
        found[name] = x
        require(labels.get("com.docker.compose.project.working_dir") == str(root), "Projeto pertence a outro diretório.")
        require(x["Image"] == images[name]["id"], "Imagem do container difere da configuração local; fixe a revisão correta.")
        current_env = dict(s.split("=", 1) for s in x["Config"]["Env"] if "=" in s)
        require(all(current_env.get(k) == str(v) for k, v in c["services"][name]["environment"].items()),
                "Configuração do container diverge do .env resolvido.")
        if name in VOLUMES:
            rel, target = VOLUMES[name]
            require(any(m["Type"] == "bind" and m["Source"] == str(root / rel) and m["Destination"] == target for m in x["Mounts"]),
                    "Container usa volume diferente.")
    require(set(VOLUMES) <= set(found), "Containers da instalação incompletos.")
    require(not found["connect-api"]["State"]["Running"] and found["connect-api"]["State"]["ExitCode"] in (0,143), "Pare Connect API antes do backup; não há snapshot online.")
    require(found["postgres"]["State"]["Running"] and found["rabbitmq"]["State"]["Running"] and found["minio"]["State"]["Running"] == minio_running and (minio_running or found["minio"]["State"]["ExitCode"] in (0,143)),
            "Estado PostgreSQL/MinIO inesperado.")
    # Do not back up a shared infra network or another tenant's mount.
    net = c["networks"]["infra"]["name"]
    conns = inspect_json(["docker", "network", "inspect", net])[0].get("Containers") or {}
    require(set(conns) <= {x["Id"] for x in found.values()}, "Rede de infraestrutura compartilhada com outro container.")
    return found

def tar_names(path, flat=None):
    with tarfile.open(path, "r:") as t:
        names = set(); size = 0
        for m in t:
            p = PurePosixPath(m.name)
            require(m.name != "" and not p.is_absolute() and ".." not in p.parts and str(p) == m.name
                    and (m.isfile() or m.isdir()) and m.name not in names, "Entrada tar não permitida.")
            if flat is not None:
                require(m.isfile() and m.name in flat, "Arquivo inesperado no backup.")
            require(m.size >= 0 and m.uid >= 0 and m.gid >= 0 and m.uid < 2**31 and m.gid < 2**31
                    and not m.mode & 0o7000, "Metadado de arquivo não permitido.")
            names.add(m.name); size += m.size
            require(len(names) <= MAX_FILES and size <= MAX_BYTES, "Backup excede limite de segurança.")
        if flat is not None: require(names == flat, "Backup incompleto.")
        return names

def archive_tree(src, path):
    directory(src)
    with tarfile.open(path, "w", format=tarfile.PAX_FORMAT) as t:
        def add(p):
            st = p.lstat()
            require(stat.S_ISDIR(st.st_mode) or stat.S_ISREG(st.st_mode) and st.st_nlink == 1,
                    "Volume contém link/arquivo especial; não será copiado.")
            require(not st.st_mode & 0o7000, "Permissões especiais não permitidas.")
            name = p.relative_to(src).as_posix()
            t.add(p, arcname=name, recursive=False)
            if stat.S_ISDIR(st.st_mode):
                for child in sorted(p.iterdir()): add(child)
        for p in sorted(src.iterdir()): add(p)
    tar_names(path)

def extract_tree(archive, dest, flat=None):
    tar_names(archive, flat)
    # No links/special files; explicit extraction with exclusive writes,
    # new private target, original volume ownership only for nested trees.
    with tarfile.open(archive, "r:") as t:
        folders = []
        for m in t:
            p = dest / m.name
            if m.isdir():
                p.mkdir(mode=0o700, parents=True, exist_ok=True)
                folders.append((p,m))
            else:
                p.parent.mkdir(mode=0o700, parents=True, exist_ok=True)
                with p.open("xb") as f, t.extractfile(m) as src:
                    shutil.copyfileobj(src, f, 1024 * 1024)
                if flat is None:
                    os.chown(p, m.uid, m.gid)
                    os.chmod(p, m.mode & 0o777)
        for p,m in reversed(folders):
            os.chown(p,m.uid,m.gid);os.chmod(p,m.mode & 0o777)

def minio(root, project, command, *args):
    # Credentials never enter argv; read only from existing container env.
    return compose(root, project, "exec", "-T", "minio", "sh", "-ec",
                   'export MC_HOST_local="http://$MINIO_ROOT_USER:$MINIO_ROOT_PASSWORD@127.0.0.1:9000"; exec mc "$@"',
                   "backup", command, *args)

def object_inventory(root, project):
    result = []
    buckets=[json.loads(line) for line in minio(root,project,"ls","--json","local/").splitlines()]
    require(len(buckets)==1 and buckets[0].get("status")=="success" and buckets[0].get("key","").rstrip("/")=="connect-api-media","MinIO deve ser dedicado ao bucket da aplicação.")
    data = minio(root, project, "ls", "--json", "--recursive", "local/connect-api-media/")
    for line in data.splitlines():
        row = json.loads(line)
        require(row.get("status") == "success" and row.get("type") == "file", "Inventário de objetos inválido.")
        k = row.get("key")
        require(isinstance(k,str) and k and not k.startswith("/") and "\x00" not in k and len(k.encode()) <= 1024,
                "Chave de objeto inválida.")
        size = row["size"]
        require(isinstance(size,int) and 0 <= size <= MAX_BYTES, "Tamanho de objeto inválido.")
        cmd = ["docker","compose","--project-directory",str(root),"--env-file",str(root/".env"),"-p",project,
               "-f",str(root/"compose.yaml"),"exec","-T","minio","sh","-ec",
               'export MC_HOST_local="http://$MINIO_ROOT_USER:$MINIO_ROOT_PASSWORD@127.0.0.1:9000"; exec mc cat "$1"',
               "backup","local/connect-api-media/"+k]
        h=hashlib.sha256();count=0
        with subprocess.Popen(cmd, stdout=subprocess.PIPE, stderr=subprocess.DEVNULL, env=ENV) as p:
            for b in iter(lambda:p.stdout.read(1024*1024),b""):
                h.update(b);count+=len(b)
            require(p.wait()==0 and count==size,"Objeto MinIO ilegível ou modificado.")
        result.append({"key":k,"size":size,"sha256":h.hexdigest()})
        require(len(result)<=MAX_FILES,"Excesso de objetos.")
    require(len({r["key"] for r in result})==len(result),"Objetos duplicados.")
    return sorted(result,key=lambda r:r["key"])

def require_drained_broker(root,project):
    queues=json.loads(compose(root,project,"exec","-T","rabbitmq","rabbitmqctl","-q","list_queues","-p","connect_api","name","messages_ready","messages_unacknowledged","--formatter","json"))
    require(isinstance(queues,list),"Não foi possível verificar filas RabbitMQ.")
    for q in queues:
        # Only disposable media wake hints may be discarded. External event
        # messages already accepted by Rabbit must be drained before backup.
        n=q["name"];pending=int(q["messages_ready"])+int(q["messages_unacknowledged"])
        require(pending==0 or re.fullmatch(r"connect-api-go\.media\.wake\.v1\.[0-9a-f]{32}",n),
                "RabbitMQ contém eventos externos ainda não consumidos; drene antes do backup.")

def store_verify(root, project):
    # This mode opens only exclusive DB/store, never server or WhatsApp sockets.
    result = compose(root, project, "run", "--rm", "--no-deps", "-T", "--pull", "never",
                     "connect-api", "--backup-verify-docker-store")
    return json.loads(result)

def read_manifest(stage):
    private_regular(stage/"manifest.json",32*1024*1024)
    m=json.loads((stage/"manifest.json").read_text())
    require(m.get("format")==FORMAT and set(m.get("files",{}))==FILES,"Formato de backup incompatível.")
    for name,v in m["files"].items():
        st=private_regular(stage/name)
        require(v=={"size":st.st_size,"sha256":sha(stage/name)},"Hash/tamanho não confere.")
    tar_names(stage/"data.tar");tar_names(stage/"minio.tar")
    return m

def backup(root, project, archive, password):
    directory(root)
    require(archive.parent.resolve()==archive.parent and archive.parent.is_dir() and not archive.exists()
            and not archive.is_symlink() and not archive.is_relative_to(root), "Destino deve ser novo, fora da instalação.")
    for n in (".env","compose.yaml"):private_regular(root/n,16*1024*1024)
    require(not (root/".env").stat().st_mode & 0o077,"Proteja .env com chmod 600 antes do backup.")
    require(sha(root/"compose.yaml")==sha(Path(__file__).resolve().with_name("compose.yaml")), "Use o arquivo Compose canônico do canal para o backup.")
    for n in ("data","postgres","rabbitmq","minio"):directory(root/n)
    c=config(root,project)
    images={k:image_info(v["image"]) for k,v in c["services"].items()}
    source_check(root,project,c,images)
    # Probe store exclusively, then hold the same flock for the entire snapshot.
    verification=store_verify(root,project)
    private_regular(root/"data"/".server.lock")
    with os.fdopen(os.open(root/"data"/".server.lock",os.O_RDONLY|os.O_NOFOLLOW),"rb") as lock:
        fcntl.flock(lock,fcntl.LOCK_EX|fcntl.LOCK_NB)
        source_check(root,project,c,images)
        require_drained_broker(root,project)
        with tempfile.TemporaryDirectory(prefix=".connect-backup-",dir=archive.parent) as wd:
            stage=Path(wd)
            write_json(stage/"stack.json",c)
            write_json(stage/"store.json",verification)
            shutil.copyfile(root/".env",stage/"source.env")
            shutil.copyfile(root/"compose.yaml",stage/"source.compose.yaml")
            # Record private object content before stopping MinIO; no other
            # app/container is permitted on this network during maintenance.
            objects=object_inventory(root,project)
            require(objects==object_inventory(root,project),"Inventário MinIO mudou durante o backup.")
            write_json(stage/"objects.json",objects)
            compose(root,project,"stop","-t","120","minio")
            try:
                source_check(root,project,c,images,minio_running=False)
                with (stage/"postgres.dump").open("xb") as f:
                    compose(root,project,"exec","-T","postgres","pg_dump","-U","connect_api","-Fc","connect_api_go",out=f)
                with (stage/"postgres.dump").open("rb") as f:
                    compose(root,project,"exec","-T","postgres","pg_restore","-l",inp=f)
                archive_tree(root/"data",stage/"data.tar")
                archive_tree(root/"minio",stage/"minio.tar")
                source_check(root,project,c,images,minio_running=False)
                require_drained_broker(root,project)
            finally:
                # Only MinIO was stopped by this command; the app remains stopped.
                compose(root,project,"start","minio")
            manifest={"format":FORMAT,"created_at":datetime.datetime.now(datetime.timezone.utc).isoformat(),
                      "source_project":project,"images":images,"root_metadata":{n:{"uid":(root/n).stat().st_uid,"gid":(root/n).stat().st_gid,
                      "mode":stat.S_IMODE((root/n).stat().st_mode)} for n in ("data","minio")},
                      "files":{n:{"size":(stage/n).stat().st_size,"sha256":sha(stage/n)} for n in FILES}}
            write_json(stage/"manifest.json",manifest)
            plain=stage/"bundle.tar"
            with tarfile.open(plain,"w") as t:
                for n in sorted(FILES|{"manifest.json"}):t.add(stage/n,arcname=n,recursive=False)
            encrypted=stage/"encrypted"
            gpg("encrypt",plain,encrypted,password)
            # Publish only complete, fsynced archive; no overwrites.
            with encrypted.open("rb") as f:os.fsync(f.fileno())
            os.chmod(encrypted,0o600)
            os.link(encrypted,archive)
            fd=os.open(archive.parent,os.O_RDONLY|os.O_DIRECTORY)
            try:os.fsync(fd)
            finally:os.close(fd)

def normalized_config(x):
    x.pop("name",None)
    for net in x["networks"].values():net.pop("name",None)
    for name,(rel,dst) in VOLUMES.items():x["services"][name]["volumes"][0]["source"]=rel
    return x

def isolated_config(c):
    c.pop("name",None)
    for net in c["networks"].values():net.pop("name",None)
    c["services"]["connect-api"]["environment"]["AUTO_CONNECT"]="false"
    c["services"]["connect-api"]["ports"]=[]
    c["services"]["connect-api"]["networks"]={"infra":None}
    return c

def restore(stage, target, project, m):
    require(not target.exists() and not target.is_symlink() and target.parent.resolve()==target.parent,
            "Restauração exige diretório inexistente.")
    require(project != m["source_project"] and not project_containers(project),"Projeto destino deve ser novo e diferente da origem.")
    existing=run(["docker","network","ls","-q","--filter","label=com.docker.compose.project="+project]).strip()
    require(not existing,"Projeto destino já possui rede; não será reutilizada.")
    require(sha(stage/"source.compose.yaml")==sha(Path(__file__).resolve().with_name("compose.yaml")), "Use ferramenta do mesmo canal/revisão do backup.")
    c=json.loads((stage/"stack.json").read_text())
    require(set(c["services"])==SERVICES and set(m["images"])==SERVICES,"Composição do backup incompatível.")
    for k,v in c["services"].items():
        require(image_info(v["image"])["id"]==m["images"][k]["id"],"Imagem original não está disponível localmente; fixe o digest correto.")
    # Restore the resolved config from the trusted Compose renderer, which
    # emits escaped dollar signs for re-ingestion (verified in contract test).
    # Never execute an archived arbitrary Compose. Re-render the trusted
    # bundled template under the preserved .env; require exact source
    # configuration (apart from project and mount locations).
    target.mkdir(mode=0o700)
    (target/"RESTORE-INCOMPLETE").write_text("Não inicie a aplicação.\n")
    shutil.copyfile(stage/"source.env",target/".env")
    shutil.copyfile(Path(__file__).resolve().with_name("compose.yaml"),target/"compose.yaml")
    trusted=config(target,project)
    require(normalized_config(json.loads(json.dumps(trusted)))==normalized_config(c),"Configuração restaurada diverge do Compose canônico.")
    c=isolated_config(trusted)
    shutil.copyfile(stage/"source.env",target/"source.env")
    shutil.copyfile(stage/"source.compose.yaml",target/"source.compose.yaml")
    (target/".env").write_text("COMPOSE_PROFILES=postgres,rabbitmq,minio\n")
    (target/"compose.yaml").write_text(json.dumps(c,indent=2,ensure_ascii=True)+"\n")
    # Explicit project labels, exact mounted dirs, no app network egress.
    cfg=config(target,project,isolated=True)
    require(cfg["services"]["connect-api"].get("ports",[])==[],"Restauração exporia porta.")
    for name in ("data","minio"):
        rootmeta=m["root_metadata"][name]
        require(set(rootmeta)=={"uid","gid","mode"} and 0 <= rootmeta["uid"] < 2**31 and 0 <= rootmeta["gid"] < 2**31
                and 0 <= rootmeta["mode"] <= 0o777,"Metadados do volume inválidos.")
        p=target/name;p.mkdir(mode=0o700)
        extract_tree(stage/(name+".tar"),p)
        os.chown(p,rootmeta["uid"],rootmeta["gid"]);os.chmod(p,rootmeta["mode"])
    # PostgreSQL/RabbitMQ are brand-new. Rabbit volume is intentionally not
    # copied: SQL outbox/media jobs are authoritative. No producer starts.
    (target/"postgres").mkdir(mode=0o700)
    (target/"rabbitmq").mkdir(mode=0o700)
    try:
        compose(target,project,"up","-d","--no-build","--pull","never","--wait","--wait-timeout","300","postgres","minio")
        result=compose(target,project,"exec","-T","postgres","psql","-U","connect_api","-d","connect_api_go","-Atqc",
                       "SELECT count(*) FROM information_schema.schemata WHERE schema_name NOT LIKE 'pg_%' AND schema_name NOT IN ('public','information_schema')")
        require(result.strip()==b"0","Banco destino contém schemas; restore recusado.")
        with (stage/"postgres.dump").open("rb") as f:
            compose(target,project,"exec","-T","postgres","pg_restore","-U","connect_api","-d","connect_api_go",
                    "--single-transaction","--exit-on-error",inp=f)
        require(store_verify(target,project)==json.loads((stage/"store.json").read_text()),"Identidade/contagens da base restaurada divergentes.")
        require(object_inventory(target,project)==json.loads((stage/"objects.json").read_text()),"Objetos MinIO restaurados divergentes.")
        # Recheck dedicated principal/policy and private bucket using idempotent
        # initializer; this never starts application or external requests.
        compose(target,project,"run","--rm","--no-deps","-T","--pull","never","minio-init")
        compose(target,project,"stop","-t","120","postgres","minio")
    except BaseException:
        try:compose(target,project,"stop","-t","120","postgres","minio","rabbitmq")
        except Guard:pass
        raise
    (target/"RESTORE-INCOMPLETE").rename(target/"RESTORE-VERIFIED")
    (target/"RESTORE-VERIFIED").write_text("Banco/auth e objetos verificados. Aplicação NÃO iniciada.\n"
        "Desligue a origem definitivamente antes do cutover; leia o guia.\n")
    print("RESTAURACAO_ISOLADA_VERIFICADA; aplicação não iniciada.")

def main():
    os.umask(0o077)
    parser=argparse.ArgumentParser(description=__doc__)
    parser.add_argument("action",choices=["create","verify","restore"])
    parser.add_argument("--archive",required=True,type=Path)
    parser.add_argument("--root",type=Path,default=Path.cwd())
    parser.add_argument("--project")
    parser.add_argument("--target",type=Path)
    parser.add_argument("--confirm",default="")
    parser.add_argument("--passphrase-stdin",action="store_true",help="Receber senha de stream protegido; nunca argv/environment.")
    args=parser.parse_args()
    require(args.action=="verify" or os.geteuid()==0,"Execute como administrador local (sudo), em host Docker Linux.")
    if args.action != "verify":
        ctx=inspect_json(["docker","context","inspect"])[0]
        require(ctx.get("Endpoints",{}).get("docker",{}).get("Host","").startswith("unix://"),"Use somente Docker local; contextos remotos recusados.")
    archive=args.archive.absolute()
    require(archive.parent.resolve()==archive.parent,"Caminho do backup deve ser canônico.")
    if args.action=="create":
        require(args.confirm=="SOURCE-STOPPED" and args.project,"Confirme SOURCE-STOPPED e informe --project.")
        require(re.fullmatch("[a-z0-9][a-z0-9_-]*",args.project),"Projeto inválido.")
        backup(args.root.absolute(),args.project,archive,secret(True,args.passphrase_stdin))
        print("BACKUP_DOCKER_CRIPTOGRAFADO_CONCLUIDO; aplicação permanece parada.")
    else:
        private_regular(archive,MAX_BYTES+1024**3)
        if args.action=="restore":
            require(args.confirm=="NEW-ISOLATED" and args.target and args.project and re.fullmatch("[a-z0-9][a-z0-9_-]*",args.project),"Confirme NEW-ISOLATED e informe destino/projeto.")
        with tempfile.TemporaryDirectory(prefix=".connect-restore-",dir=archive.parent) as wd:
            stage=Path(wd);plain=stage/"bundle.tar"
            gpg("decrypt",archive,plain,secret(False,args.passphrase_stdin))
            extract_tree(plain,stage,FILES|{"manifest.json"})
            m=read_manifest(stage)
            if args.action=="restore":restore(stage,args.target.absolute(),args.project,m)
            else:print("BACKUP_AUTENTICADO_E_HASHES_VERIFICADOS (não equivale a restore).")
if __name__=="__main__":
    try:main()
    except (Guard,OSError,ValueError,KeyError,tarfile.TarError,subprocess.SubprocessError):
        # Never dump raw exceptions, environment, object keys, or connection strings.
        e=sys.exc_info()[1];print(str(e) if isinstance(e,Guard) else "Falha de manutenção; nenhum destino existente foi sobrescrito.",file=sys.stderr)
        sys.exit(1)
