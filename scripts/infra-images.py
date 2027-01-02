#!/usr/bin/env python3
"""Inspect or copy only fixed official multi-arch digests to the Go namespace."""
import argparse, hashlib, json, os, re, subprocess, sys
from pathlib import Path

REPO = "wkarts/ARGWS-Connect-API-Go"
LOCK = Path(__file__).resolve().parents[1] / "deploy/infrastructure-images.json"
ARCH = {"amd64", "arm64"}

def run(*args, fail=True):
    p=subprocess.run(args, stdout=subprocess.PIPE, stderr=subprocess.PIPE)
    if fail and p.returncode:
        raise RuntimeError("Falha em operação de manifesto/registro (detalhes omitidos).")
    return p

def load_lock():
    x=json.loads(LOCK.read_text())
    if x.get("schema")!=1 or set(x.get("images",{}))!={"postgres","mysql","rabbitmq","redis"}:
        raise ValueError("Contrato de imagens inválido.")
    for name,v in x["images"].items():
        if set(v)!={"source","tag","digest","target"} or v["source"]!="docker.io/library/"+name or v["target"]!="ghcr.io/wkarts/argws-connect-api-go-"+name:
            raise ValueError("Namespace/origem de imagem não autorizado.")
        if not re.fullmatch(r"sha256:[0-9a-f]{64}",v["digest"]) or not re.fullmatch(r"[0-9]+\.[0-9]+" if name=="postgres" else r"[0-9]+\.[0-9]+\.[0-9]+(?:-[a-z0-9.-]+)?",v["tag"]):
            raise ValueError("Origem deve ser versão e digest fixos.")
    return x["images"]

def manifest(ref):
    p=run("skopeo","inspect","--raw","docker://"+ref, fail=False)
    if p.returncode:
        detail=p.stderr.decode(errors="replace").lower()
        if any(x in detail for x in ("manifest unknown","name unknown","not found","status code 404")):
            return None,"absent"
        return None,"unavailable"
    raw=p.stdout
    try:
        index=json.loads(raw)
        arches={m["platform"]["architecture"] for m in index["manifests"] if m.get("platform",{}).get("os")=="linux"}
    except (KeyError,TypeError,ValueError):
        raise RuntimeError("Imagem não contém índice multi-arquitetura esperado.")
    if not ARCH <= arches:
        raise RuntimeError("Manifesto não contém linux/amd64 e linux/arm64.")
    return "sha256:"+hashlib.sha256(raw).hexdigest(),"present"

def checked(ref,expected,required=True):
    digest,state=manifest(ref)
    if digest is not None and digest!=expected:
        raise RuntimeError("Digest divergente: "+ref)
    if required and digest is None:
        raise RuntimeError("Manifesto esperado indisponível: "+ref)
    return digest,state

def copy(source,target,expect):
    run("skopeo","copy","--all","--preserve-digests","docker://"+source,"docker://"+target)
    checked(target,expect)

def main():
    ap=argparse.ArgumentParser()
    ap.add_argument("--publish",action="store_true")
    ap.add_argument("--require-targets",action="store_true")
    opt=ap.parse_args()
    if opt.publish and (os.getenv("GITHUB_REPOSITORY")!=REPO or os.getenv("GITHUB_EVENT_NAME")!="push" or os.getenv("GITHUB_REF")!="refs/heads/main"):
        raise RuntimeError("Publicação permitida somente por push aprovado em main do repositório Go.")
    for name,v in load_lock().items():
        src=v["source"]+"@"+v["digest"]
        tag=v["target"]+":"+v["tag"]
        alias=v["target"]+":latest"
        checked(src,v["digest"])
        existing,state=checked(tag,v["digest"],required=opt.require_targets and not opt.publish)
        if opt.publish:
            if state=="unavailable":
                raise RuntimeError("Impossível distinguir falta de acesso de ausência da tag canônica: "+tag)
            if existing is None:
                copy(src,tag,v["digest"])
            # Latest follows the reviewed canonical digest, never a floating upstream tag.
            old_alias,alias_state=manifest(alias)
            if alias_state=="unavailable":
                raise RuntimeError("Acesso ao alias latest não confirmado: "+alias)
            if old_alias!=v["digest"]:
                copy(v["target"]+"@"+v["digest"],alias,v["digest"])
            print("ESPELHO_VERIFICADO",name,v["tag"])
        elif opt.require_targets:
            checked(alias,v["digest"])
            print("ESPELHO_E_LATEST_VERIFICADOS",name,v["tag"])
        elif existing is None:
            print("ORIGEM_VERIFICADA; ESPELHO_AINDA_NAO_CONFIRMADO",name,state)
        else:
            print("ESPELHO_VERIFICADO_READ_ONLY",name,v["tag"])
    return 0
if __name__=="__main__":
    try: sys.exit(main())
    except (ValueError,RuntimeError) as e:
        print(str(e),file=sys.stderr);sys.exit(1)
