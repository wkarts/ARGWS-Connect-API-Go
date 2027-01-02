#!/usr/bin/env python3
"""Verify local multiarch OCI and publish only approved main's verified archive."""
import hashlib,importlib.util,json,os,pathlib,subprocess,sys
root=pathlib.Path(__file__).resolve().parents[1]
lock=json.loads((root/"deploy/minio/build-lock.json").read_text())
spec=importlib.util.spec_from_file_location("infra",root/"scripts/infra-images.py")
infra=importlib.util.module_from_spec(spec);spec.loader.exec_module(infra)
archive=sys.argv[1]
raw=infra.run("skopeo","inspect","--raw","oci-archive:"+archive).stdout
index=json.loads(raw)
arches={x.get("platform",{}).get("architecture") for x in index["manifests"] if x.get("platform",{}).get("os")=="linux"}
assert arches=={"amd64","arm64"}, "Expected exact two Linux architectures"
digest="sha256:"+hashlib.sha256(raw).hexdigest()
print("MINIO_OCI_VERIFIED",digest)
if "--publish" in sys.argv:
    if (os.getenv("GITHUB_REPOSITORY"),os.getenv("GITHUB_EVENT_NAME"),os.getenv("GITHUB_REF"))!=("wkarts/ARGWS-Connect-API-Go","push","refs/heads/main"):
        raise RuntimeError("Publication not authorized")
    tag=lock["target"]+":"+lock["recipe"]
    alias=lock["target"]+":latest"
    current,state=infra.checked(tag,digest,required=False)
    if state=="unavailable":raise RuntimeError("Canonical MinIO tag access not confirmed")
    if current is None:
        infra.run("skopeo","copy","--all","--preserve-digests","oci-archive:"+archive,"docker://"+tag)
        infra.checked(tag,digest)
    current,state=infra.manifest(alias)
    if state=="unavailable":raise RuntimeError("MinIO latest access not confirmed")
    if current!=digest:infra.copy(lock["target"]+"@"+digest,alias,digest)
    print("MINIO_CANONICAL_AND_LATEST_VERIFIED")
