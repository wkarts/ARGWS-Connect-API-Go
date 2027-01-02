#!/usr/bin/env python3
import hashlib, importlib.util, json, os, pathlib, subprocess, sys, unittest
from unittest.mock import patch
p=pathlib.Path(__file__).with_name("infra-images.py")
spec=importlib.util.spec_from_file_location("infra",p);m=importlib.util.module_from_spec(spec);spec.loader.exec_module(m)
def raw(arches):
    return json.dumps({"manifests":[{"platform":{"os":"linux","architecture":a}} for a in arches]}).encode()
class Mirrors(unittest.TestCase):
    def test_lock_preserves_postgres_minor_tag_and_digests(self):
        lock=m.load_lock();self.assertEqual(lock["postgres"]["tag"],"17.6")
        self.assertEqual(lock["mysql"]["tag"],"8.4.9");self.assertEqual(len(lock),4)
        self.assertEqual(lock["postgres"]["digest"],"sha256:00bc86618629af00d2937fdc5a5d63db3ff8450acf52f0636ec813c7f4902929")
    def test_manifest_amd64_arm64_and_digest(self):
        b=raw(("amd64","arm64"))
        with patch.object(m,"run",return_value=subprocess.CompletedProcess([],0,b,b"")):
            self.assertEqual(m.manifest("fixture"),("sha256:"+hashlib.sha256(b).hexdigest(),"present"))
    def test_missing_arm64_fails(self):
        with patch.object(m,"run",return_value=subprocess.CompletedProcess([],0,raw(("amd64",)),b"")):
            with self.assertRaises(RuntimeError):m.manifest("fixture")
    def test_absent_and_unauthorized_are_distinct(self):
        for stderr,state in [(b"manifest unknown","absent"),(b"denied: requested access","unavailable")]:
            with patch.object(m,"run",return_value=subprocess.CompletedProcess([],1,b"",stderr)):
                self.assertEqual(m.manifest("fixture"),(None,state))
    def test_canonical_digest_mismatch_fails(self):
        with patch.object(m,"manifest",return_value=("sha256:"+"0"*64,"present")):
            with self.assertRaises(RuntimeError):m.checked("fixture","sha256:"+"1"*64)
    def test_no_publish_outside_main(self):
        with patch.dict(os.environ,{"GITHUB_REPOSITORY":m.REPO,"GITHUB_EVENT_NAME":"pull_request","GITHUB_REF":"refs/pull/1/merge"},clear=True),patch.object(sys,"argv",["infra","--publish"]),patch.object(m,"run") as run:
            with self.assertRaises(RuntimeError):m.main()
            run.assert_not_called()
if __name__=="__main__":unittest.main()
