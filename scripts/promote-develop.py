#!/usr/bin/env python3
"""Create exactly one same-repo develop→main promotion proposal after green push."""
import json, os, re, subprocess, sys, urllib.error, urllib.parse, urllib.request

REPO="wkarts/ARGWS-Connect-API-Go"
MARK="<!-- argws:promotion:auto -->"
START="<!-- argws:validation:start -->"
END="<!-- argws:validation:end -->"
API="https://api.github.com/repos/"+REPO
class APIError(Exception):
    def __init__(self,status): self.status=status

def request(path, method="GET", body=None):
    r=urllib.request.Request(API+path,data=json.dumps(body).encode() if body is not None else None,method=method,
      headers={"Authorization":"Bearer "+os.environ["GH_TOKEN"],"Accept":"application/vnd.github+json","Content-Type":"application/json","X-GitHub-Api-Version":"2022-11-28"})
    try:
        with urllib.request.urlopen(r,timeout=20) as response: return json.load(response)
    except urllib.error.HTTPError as e: raise APIError(e.code) from None

def ref(branch): return request("/git/ref/heads/"+branch)["object"]["sha"]
def git(*args): return subprocess.check_output(["git",*args],stderr=subprocess.PIPE,text=True).strip()
def candidates():
    found=[]
    for page in range(1,101):
        q=urllib.parse.urlencode({"state":"open","head":"wkarts:develop","base":"main","per_page":100,"page":page})
        rows=request("/pulls?"+q)
        for pr in rows:
            if pr.get("head",{}).get("ref")=="develop" and pr.get("base",{}).get("ref")=="main" and (pr["head"].get("repo") or {}).get("full_name","").lower()==REPO.lower() and (pr["base"].get("repo") or {}).get("full_name","").lower()==REPO.lower():
                found.append(pr)
        if len(rows)<100: break
    else: raise RuntimeError("Paginação excedida; nenhuma PR alterada.")
    if len(found)>1: raise RuntimeError("Há mais de uma PR develop→main; resolve manualmente, nenhuma PR alterada.")
    return found

def section(sha,base,tree,run):
    return f"{START}\nValidação exata do push develop: `{sha}` ([CI aprovado]({run})).\nBase main: `{base}`; árvore de merge prevista: `{tree}`, idêntica à árvore validada.\nRevisão e merge são manuais. Se a base/head mudar, aguarde nova validação.\n{END}"

def main():
    if os.getenv("GITHUB_REPOSITORY")!=REPO or os.getenv("GITHUB_EVENT_NAME")!="push" or os.getenv("GITHUB_REF")!="refs/heads/develop":
        raise RuntimeError("Promoção só pode ser proposta por push develop aprovado do repositório exato.")
    sha=os.environ["GITHUB_SHA"];runid=os.environ["GITHUB_RUN_ID"]
    if not re.fullmatch("[a-f0-9]{40}",sha) or not runid.isdigit(): raise RuntimeError("Contexto de execução inválido.")
    if ref("develop")!=sha:
        print("Push superado por outro commit; nenhuma PR alterada.");return
    base=ref("main")
    git("fetch","--no-tags","origin","main","develop")
    tested=git("rev-parse",sha+"^{tree}")
    if git("rev-parse",base+"^{tree}")==tested:
        print("Main já possui a mesma árvore; nenhuma PR necessária.");return
    try: merge=git("merge-tree","--write-tree",base,sha).splitlines()[0]
    except subprocess.CalledProcessError: raise RuntimeError("Main/develop conflitam; exige validação manual, nenhuma PR criada.") from None
    if merge!=tested:
        raise RuntimeError("Árvore resultante difere do develop validado; exige validação da PR convencional.")
    run=f"https://github.com/{REPO}/actions/runs/{runid}"
    block=section(sha,base,tested,run)
    matches=candidates()
    if ref("develop")!=sha or ref("main")!=base:
        print("Refs mudaram durante a validação; nenhuma PR alterada.");return
    if not matches:
        body=MARK+"\nPromoção dos commits homologados de develop para main.\n\n"+block
        try:
            pr=request("/pulls","POST",{"head":"develop","base":"main","title":"Promover Connect API Go de develop para main","body":body})
            print("PR de promoção criada:",pr["html_url"]);return
        except APIError as e:
            if e.status!=422: raise
            matches=candidates()
            if not matches: raise
    pr=matches[0]
    if pr["head"]["sha"]!=sha:
        print("Head da PR já evoluiu; não atualizando metadados.");return
    body=pr.get("body") or ""
    # A PR manual never has its title/body overwritten. For the automation's
    # own PR, replace only the explicitly marked validation block.
    if pr.get("user",{}).get("login")=="github-actions[bot]" and MARK in body and body.count(START)==1 and body.count(END)==1 and body.index(START)<body.index(END):
        before=body[:body.index(START)];after=body[body.index(END)+len(END):]
        new=before+block+after
        if new!=body and ref("develop")==sha and ref("main")==base: request("/pulls/"+str(pr["number"]),"PATCH",{"body":new})
    print("PR existente reaproveitada:",pr["html_url"])

if __name__=="__main__":
    try: main()
    except APIError as e:
        if e.status in (401,403):
            print("GitHub recusou permissão. Verifique Settings > Actions > General > Workflow permissions > Allow GitHub Actions to create and approve pull requests; nenhum PAT foi usado.",file=sys.stderr)
        else: print("GitHub recusou proposta/consulta (HTTP "+str(e.status)+").",file=sys.stderr)
        sys.exit(1)
    except RuntimeError as e:
        print(str(e),file=sys.stderr);sys.exit(1)
    except (subprocess.CalledProcessError,KeyError):
        print("Promoção não criada/alterada; verifique árvore, refs e permissões.",file=sys.stderr);sys.exit(1)
