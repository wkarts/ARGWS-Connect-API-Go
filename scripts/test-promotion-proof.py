#!/usr/bin/env python3
import importlib.util, json, os, pathlib, tempfile, unittest
from unittest.mock import patch
path=pathlib.Path(__file__).with_name("promotion-proof.py")
spec=importlib.util.spec_from_file_location("proof",path);p=importlib.util.module_from_spec(spec);spec.loader.exec_module(p)
REPO="wkarts/ARGWS-Connect-API-Go";HEAD="a"*40;BASE="b"*40;MERGE="c"*40
class Response:
    def __init__(self,data):self.data=json.dumps(data).encode()
    def __enter__(self):return self
    def __exit__(self,*args):pass
    def read(self,*args):return self.data
class Proof(unittest.TestCase):
    def run_case(self,merge_tree,head_tree,run,event="pull_request",head_repo=REPO):
        with tempfile.NamedTemporaryFile(mode="w",encoding="utf8") as fp:
            json.dump({"pull_request":{"head":{"repo":{"full_name":head_repo},"ref":"develop","sha":HEAD},"base":{"repo":{"full_name":REPO},"ref":"main","sha":BASE}}},fp);fp.flush()
            env={"GITHUB_EVENT_NAME":event,"GITHUB_EVENT_PATH":fp.name,"GITHUB_REPOSITORY":REPO,"GITHUB_SHA":MERGE,"GH_TOKEN":"synthetic"}
            data={"workflow_runs":[{"head_sha":HEAD,"head_branch":"develop","head_repository":{"full_name":REPO},"event":"push","run_number":10,"id":11,"status":"completed","conclusion":run}]}
            with patch.dict(os.environ,env,clear=True),patch.object(p,"git",side_effect=lambda *a:head_tree if HEAD in a[1] else merge_tree),patch.object(p.urllib.request,"urlopen",return_value=Response(data)) as api,patch.object(p,"output") as out:
                p.main();return out.call_args.args[0],api.call_count
    def test_identical_green_exact(self):self.assertEqual(self.run_case("tree","tree","success"),(True,1))
    def test_different_tree_not_reused(self):self.assertEqual(self.run_case("other","tree","success"),(False,0))
    def test_failed_push_not_reused(self):self.assertEqual(self.run_case("tree","tree","failure"),(False,1))
    def test_other_repository_not_reused(self):self.assertEqual(self.run_case("tree","tree","success",head_repo="fork/repo"),(False,0))
    def test_push_still_validates(self):self.assertEqual(self.run_case("tree","tree","success",event="push"),(False,0))
if __name__=="__main__":unittest.main()
