#!/usr/bin/env python3
"""Materialize the exact MPL WhatsMeow pin plus reviewed catalogue patch.
No changes to GOMODCACHE, no remote fork, no credentials. Run from any directory.
"""
import base64
import hashlib
import json
import os
from pathlib import Path, PurePosixPath
import shutil
import subprocess
import tempfile
import zipfile

ROOT = Path(__file__).resolve().parent.parent
MODULE = "go.mau.fi/whatsmeow"
VERSION = "v0.0.0-20261222190848-64f7de68a738"
UPSTREAM_SUM = "h1:CMRBw3fJePgvLuXrCs5D7KG/QmenNmuPnjqgZIUH3jI="
UPSTREAM_MOD_SUM = "h1:A3ZEl7M0cfw4/5luvHUeVwCpz0KdkhJ/ivOdzx3W2LU="
PATCH = ROOT / "patches/whatsmeow/catalog-owner.patch"
PATCH_SHA256 = "6b7fb5062213209e351286b521073f328f5a8684857e666f9f7fdd95324d3071"
CACHE = ROOT / "vendor-build-cache"
TARGET = CACHE / "whatsmeow"
SOURCE = CACHE / "whatsmeow-catalog-source.zip"

def sha(data):
    return hashlib.sha256(data).hexdigest()

def pinned_zip_hash(archive):
    # Go dirhash.HashZip/Hash1 hashes sorted file names and each file's SHA256.
    rows = []
    for info in sorted(archive.infolist(), key=lambda item: item.filename):
        name=info.filename
        if info.is_dir():
            continue
        if not name.startswith(MODULE+"@"+VERSION+"/") or "\n" in name:
            raise RuntimeError("Unexpected module ZIP path")
        rows.append((name,sha(archive.read(info))))
    if len({name for name,_ in rows})!=len(rows):
        raise RuntimeError("Duplicate module ZIP entry")
    digest=hashlib.sha256("".join(f"{h}  {name}\n" for name,h in rows).encode()).digest()
    return "h1:"+base64.b64encode(digest).decode()

def source_archive(stage, out):
    with zipfile.ZipFile(out,"w",compression=zipfile.ZIP_DEFLATED,compresslevel=9) as z:
        for path in sorted(stage.rglob("*"),key=lambda item:item.relative_to(stage).as_posix()):
            if path.is_file():
                relative=path.relative_to(stage).as_posix()
                entry=zipfile.ZipInfo("whatsmeow/"+relative,date_time=(2026,12,22,0,0,0))
                entry.compress_type=zipfile.ZIP_DEFLATED
                entry.create_system=3
                entry.external_attr=0o644<<16
                z.writestr(entry,path.read_bytes())
        for path in (PATCH, PATCH.parent/"README.md", PATCH.parent/"manifest.json"):
            entry=zipfile.ZipInfo("patch/"+path.name,date_time=(2026,12,22,0,0,0))
            entry.compress_type=zipfile.ZIP_DEFLATED
            entry.create_system=3
            entry.external_attr=0o644<<16
            z.writestr(entry,path.read_bytes())

def main():
    go_sum=(ROOT/"go.sum").read_text(encoding="utf-8")
    if f"{MODULE} {VERSION} {UPSTREAM_SUM}" not in go_sum or f"{MODULE} {VERSION}/go.mod {UPSTREAM_MOD_SUM}" not in go_sum:
        raise RuntimeError("Upstream pin/checksum changed; review and renew patch")
    if sha(PATCH.read_bytes())!=PATCH_SHA256:
        raise RuntimeError("Catalog patch SHA256 mismatch")
    CACHE.mkdir(exist_ok=True)
    with tempfile.TemporaryDirectory(prefix="whatsmeow-stage-",dir=CACHE) as temp:
        path=Path(temp)
        env={**os.environ,"GOWORK":"off","GO111MODULE":"on"}
        result=subprocess.run(["go","mod","download","-json",MODULE+"@"+VERSION],cwd=path,env=env,check=True,capture_output=True,text=True)
        meta=json.loads(result.stdout)
        if meta.get("Path")!=MODULE or meta.get("Version")!=VERSION or meta.get("Sum")!=UPSTREAM_SUM or meta.get("GoModSum")!=UPSTREAM_MOD_SUM:
            raise RuntimeError("Go module identity/checksum mismatch")
        stage=path/"module"
        stage.mkdir()
        with zipfile.ZipFile(meta["Zip"]) as archive:
            if pinned_zip_hash(archive)!=UPSTREAM_SUM:
                raise RuntimeError("Module archive contents do not match go.sum")
            prefix=MODULE+"@"+VERSION+"/"
            for info in archive.infolist():
                if info.is_dir():
                    continue
                rel=PurePosixPath(info.filename[len(prefix):])
                if rel.is_absolute() or ".." in rel.parts or "\\" in str(rel) or not rel.parts:
                    raise RuntimeError("Unsafe module ZIP entry")
                dst=stage.joinpath(*rel.parts);dst.parent.mkdir(parents=True,exist_ok=True)
                dst.write_bytes(archive.read(info))
        manifest=json.loads((PATCH.parent/"manifest.json").read_text(encoding="utf-8"))
        if manifest["module"]!=MODULE or manifest["version"]!=VERSION or manifest["license"]!="MPL-2.0":
            raise RuntimeError("Patch manifest mismatch")
        for item in manifest["files"]:
            rel=PurePosixPath(item["path"])
            if rel.is_absolute() or ".." in rel.parts or len(rel.parts)!=1:
                raise RuntimeError("Invalid patch manifest path")
            existing=stage/item["path"]
            if item["original_sha256"] is None:
                if existing.exists():raise RuntimeError("Patch should add new file")
            elif not existing.is_file() or sha(existing.read_bytes())!=item["original_sha256"]:
                raise RuntimeError("Pre-patch file mismatch")
        for mode in (["--check"],[]):
            subprocess.run(["git","-c","core.autocrlf=false","apply",*mode,"--whitespace=nowarn",str(PATCH)],cwd=stage,check=True,env={**os.environ,"GIT_CEILING_DIRECTORIES":str(path)})
        for item in manifest["files"]:
            changed=stage/item["path"]
            if not changed.is_file() or sha(changed.read_bytes())!=item["patched_sha256"] or changed.stat().st_size!=item["patched_bytes"]:
                raise RuntimeError("Patched file mismatch")
        if not (stage/"LICENSE").is_file() or not (stage/"catalog_owner.go").is_file():
            raise RuntimeError("Patched source/license missing")
        source_archive(stage,path/"source.zip")
        # Publish the fully verified staged source only; repeated runs rebuild from exact ZIP.
        if TARGET.exists():
            shutil.rmtree(TARGET)
        stage.rename(TARGET)
        os.replace(path/"source.zip",SOURCE)
    source_sha=sha(SOURCE.read_bytes())
    (CACHE/"whatsmeow-catalog-source.zip.sha256").write_bytes(f"{source_sha}  {SOURCE.name}\n".encode("ascii"))
    print("WHATSMEOW_CATALOG_PATCH_VERIFIED", VERSION, PATCH_SHA256, source_sha)

if __name__=="__main__":
    main()
