#!/usr/bin/env python3
"""Offline contract tests: mocked GitHub API + git facts; no PR/registry writes."""
import importlib.util, os, pathlib, unittest
from unittest.mock import patch
ROOT=pathlib.Path(__file__).parent
def load(name,path):
    spec=importlib.util.spec_from_file_location(name,ROOT/path);mod=importlib.util.module_from_spec(spec);spec.loader.exec_module(mod);return mod
p=load("promotion","promote-develop.py")
HEAD="a"*40;BASE="b"*40;TREE="c"*40
CONTEXT={"GITHUB_REPOSITORY":p.REPO,"GITHUB_EVENT_NAME":"push","GITHUB_REF":"refs/heads/develop","GITHUB_SHA":HEAD,"GITHUB_RUN_ID":"123"}
def fact(*args):
    if args==("fetch","--no-tags","origin","main","develop"):return ""
    if args==("rev-parse",HEAD+"^{tree}"):return TREE
    if args==("rev-parse",BASE+"^{tree}"):return "d"*40
    if args==("merge-tree","--write-tree",BASE,HEAD):return TREE
    raise AssertionError(args)
def pr(body="manual",login="wallace"):
    return {"head":{"sha":HEAD},"number":17,"html_url":"https://github.com/"+p.REPO+"/pull/17","user":{"login":login},"body":body}

class Contract(unittest.TestCase):
    def run_main(self,existing,api,git=fact):
        with patch.dict(os.environ,CONTEXT,clear=True),patch.object(p,"ref",side_effect=lambda branch:HEAD if branch=="develop" else BASE),patch.object(p,"git",side_effect=git),patch.object(p,"candidates",return_value=existing),patch.object(p,"request",side_effect=api) as call:
            p.main()
            return call
    def test_no_pr_creates_one(self):
        c=self.run_main([],lambda path,method,body:pr())
        self.assertEqual(c.call_count,1)
        self.assertEqual(c.call_args.args[:2],("/pulls","POST"))
        self.assertEqual(c.call_args.args[2]["head"],"develop")
        self.assertEqual(c.call_args.args[2]["base"],"main")
        self.assertIn(HEAD,c.call_args.args[2]["body"])
    def test_manual_pr_never_updated(self):
        c=self.run_main([pr()],lambda *args:None)
        self.assertEqual(c.call_count,0)
    def test_automation_updates_only_marked_block(self):
        body=p.MARK+"\nManual supplemental context\n"+p.START+"old"+p.END+"\nKeep reviewer notes"
        c=self.run_main([pr(body,"github-actions[bot]")],lambda *args:None)
        self.assertEqual(c.call_args.args[:2],("/pulls/17","PATCH"))
        self.assertIn("Manual supplemental context",c.call_args.args[2]["body"])
        self.assertIn("Keep reviewer notes",c.call_args.args[2]["body"])
        self.assertNotIn("title",c.call_args.args[2])
    def test_stale_push_no_write(self):
        with patch.dict(os.environ,CONTEXT,clear=True),patch.object(p,"ref",return_value="e"*40),patch.object(p,"request") as req:
            p.main();req.assert_not_called()
    def test_different_merge_tree_no_write(self):
        def diverge(*args):return "e"*40 if args[0]=="merge-tree" else fact(*args)
        with self.assertRaises(RuntimeError):
            self.run_main([],lambda *args:None,diverge)
    def test_wrong_repo_failed_closed(self):
        with patch.dict(os.environ,{**CONTEXT,"GITHUB_REPOSITORY":"someone/other"},clear=True),patch.object(p,"request") as req:
            with self.assertRaises(RuntimeError):p.main()
            req.assert_not_called()
    def test_duplicate_candidates_fails(self):
        row={"head":{"ref":"develop","repo":{"full_name":p.REPO}},"base":{"ref":"main","repo":{"full_name":p.REPO}}}
        with patch.object(p,"request",return_value=[row,row]) as req:
            with self.assertRaises(RuntimeError):p.candidates()
            self.assertEqual(req.call_count,1)
    def test_create_conflict_reuses_existing(self):
        with patch.dict(os.environ,CONTEXT,clear=True),patch.object(p,"ref",side_effect=lambda b:HEAD if b=="develop" else BASE),patch.object(p,"git",side_effect=fact),patch.object(p,"candidates",side_effect=[[],[pr()]]),patch.object(p,"request",side_effect=p.APIError(422)) as req:
            p.main();self.assertEqual(req.call_count,1)
if __name__=="__main__":unittest.main()
