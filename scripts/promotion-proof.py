#!/usr/bin/env python3
"""Reuse exactly the successful develop-push CI only for its identical PR tree."""
import json, os, subprocess, time, urllib.parse, urllib.request

def git(*args):
    return subprocess.check_output(["git",*args],text=True,stderr=subprocess.PIPE).strip()

def output(reuse,reason):
    print("PROMOTION_PROOF",reuse,reason)
    with open(os.environ["GITHUB_OUTPUT"],"a") as out:out.write("reuse="+str(reuse).lower()+"\n")

def main():
    if os.getenv("GITHUB_EVENT_NAME")!="pull_request":
        return output(False,"standard push/dispatch validation")
    with open(os.environ["GITHUB_EVENT_PATH"],encoding="utf8") as event_file: event=json.load(event_file)
    pr=event["pull_request"]
    repo=os.environ["GITHUB_REPOSITORY"]
    if repo!="wkarts/ARGWS-Connect-API-Go" or pr["head"]["repo"]["full_name"].lower()!=repo.lower() or pr["base"]["repo"]["full_name"].lower()!=repo.lower() or pr["head"]["ref"]!="develop" or pr["base"]["ref"]!="main":
        return output(False,"standard pull request validation")
    head=pr["head"]["sha"];base=pr["base"]["sha"]
    if git("rev-parse",os.environ["GITHUB_SHA"]+"^{tree}")!=git("rev-parse",head+"^{tree}"):
        return output(False,"merge tree differs: full CI required")
    # No publication or auto-merge; a duplicate heavy build is skipped only
    # after the exact push workflow completed successfully. A missing/failed
    # proof falls back to ordinary validation on the PR's actual merge tree.
    q=urllib.parse.urlencode({"event":"push","branch":"develop","head_sha":head,"per_page":10})
    url="https://api.github.com/repos/"+repo+"/actions/workflows/ci.yml/runs?"+q
    deadline=time.monotonic()+1200
    while time.monotonic()<deadline:
        req=urllib.request.Request(url,headers={"Authorization":"Bearer "+os.environ["GH_TOKEN"],"Accept":"application/vnd.github+json","X-GitHub-Api-Version":"2022-11-28"})
        with urllib.request.urlopen(req,timeout=20) as res:runs=json.load(res)["workflow_runs"]
        exact=[r for r in runs if r["head_sha"]==head and r["head_branch"]=="develop" and r["event"]=="push" and r["head_repository"]["full_name"].lower()==repo.lower()]
        if exact:
            current=max(exact,key=lambda r:r["run_number"])
            if current["status"]=="completed":
                if current["conclusion"]=="success":
                    return output(True,"exact develop push approved; equal tested merge tree; CI "+str(current["id"])+"; base "+base)
                return output(False,"exact push not approved: full PR validation")
        time.sleep(30)
    output(False,"exact push proof timed out: full validation")
if __name__=="__main__":
    try: main()
    except Exception: output(False,"proof unavailable: full validation")
