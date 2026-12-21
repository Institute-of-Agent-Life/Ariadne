"""Synthetic source mutations occur after construction, before any publication."""
from pathlib import Path
import hashlib
import os
import shutil
import subprocess
import sys
import tempfile
import unittest

ROOT=Path(__file__).resolve().parent
sys.dont_write_bytecode=True
sys.path.insert(0,str(ROOT))
from report import tests


class Publication(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        temp=tempfile.TemporaryDirectory()
        cls.addClassCleanup(temp.cleanup)
        cls.fixture=shutil.copytree(ROOT,Path(temp.name)/"fixture",ignore=shutil.ignore_patterns("._*","__pycache__"))
        cls.pcg=Path(temp.name)/"permutation"
        subprocess.run(["go","build","-o",cls.pcg,ROOT/"permutation.go"],check=True)
        cls.env=dict(os.environ)
        if not cls.env.get("ARIADNE_BIN"):
            cli=Path(temp.name)/"ariadne"
            subprocess.run(["go","build","-o",cli,"./cmd/ariadne"],check=True)
            cls.env["ARIADNE_BIN"]=str(cli)

    def fault(self,name,statement,reason,early=False):
        with tempfile.TemporaryDirectory() as td:
            root=shutil.copytree(self.fixture,Path(td)/"case")
            sentinel=root/"expected.json"
            sentinel.write_bytes(b"changed before generation")
            def inventory():
                return {p.relative_to(root):hashlib.sha256(p.read_bytes()).digest()
                        for p in root.rglob("*") if p.is_file()}
            before=inventory()
            code=f"""
import sys
sys.dont_write_bytecode=True
sys.path.insert(0,sys.argv[1])
import generate as g
g.PCG=[sys.argv[2]]
original=g.{name}
def altered(files):
    result=original(files)
    file={name!r}+".json"
    d=g.json.loads(files[file])
    {statement}
    files[file]=g.encoded(d)
    return result
altered.__name__=original.__name__
g.{name}=altered
real_publish=g.publish
def observed(*args):
    print('PUBLISH CALLED',flush=True)
    real_publish(*args)
g.publish=observed
if {early}:
    g.publish(g.ROOT,{{"expected.json":b"premature write"}})
g.main()
"""
            p=subprocess.run([sys.executable,"-I","-c",code,root,self.pcg],env=self.env,text=True,capture_output=True)
            self.assertNotIn("PUBLISH CALLED",p.stdout)
            self.assertEqual(p.returncode,1,p.stdout+p.stderr)
            self.assertNotIn("Traceback",p.stderr)
            self.assertIn(reason,p.stderr)
            self.assertEqual(before,inventory())
            self.assertEqual(sentinel.read_bytes(),b"changed before generation")

    def test_arrival(self):
        self.fault("raw",'d["batches"][-1]["arrived_at"]=g.stamp(5,1)',"arrived_at")

    def test_commit_after_withdraw(self):
        self.fault("rules",'d["actions"].insert(-1,dict(d["actions"][2],op="commit"))',"rule_withdrawn")

    def test_before_judgment(self):
        self.fault("journal",'d["attempts"][5].update(definition=2,suggestion="u2")',"judge_first")

    def test_private_seed(self):
        self.fault("sample",'file="protected/draws.json"; d=g.json.loads(files[file]); d["draws"][0]["seed"]=2',"seed")

    def test_private_projection(self):
        self.fault("sample",'d["public"][0]["excluded"]=["a"]',"sample.json.public")

    def test_assistant_batch(self):
        self.fault("journal",'d["attempts"][7]["caller"]="bot"',"caller")

    def test_lost_ack(self):
        self.fault("journal",'d["attempts"][7].pop("delivery")',"lost_ack")

    def test_item_scope(self):
        self.fault("rules",'d["accept"].pop("mode")',"accept")

    def test_identity(self):
        self.fault("labels",'d["judgments"][0]["by"]="assistant"',"researcher")

    def test_constraint(self):
        self.fault("bounds",'d["decisions"]["a1"]["quote"]=""',"quote")

    def test_frozen(self):
        self.fault("raw",'d["frozen"]["as_of"]=g.stamp(5,30)',"frozen")

    def test_join(self):
        self.fault("windows",'d["right"][2][2]=1',"right")

    def test_position(self):
        self.fault("audit",'d["large"][0]["judgments"].append(dict(position=1,outcome="error"))',"position")

    def test_reject_late_may(self):
        self.fault("raw",'d["batches"][0]["arrived_at"]=g.stamp(6,1)',"arrived_at")

    def test_reject_undefined_judgment(self):
        self.fault("journal",'d["attempts"][0]["label"]="missing"',"label")

    def test_reject_effect_gap(self):
        self.fault("rules",'next(x for x in d["actions"] if x["op"]=="withdraw")["effect_seq"]=9',"effect_seq")

    def test_reject_repeated_identity(self):
        self.fault("labels",'j=d["judgments"][0]; j["evidence"][1]["item"]="r1"; '
                   'd["group"]["judgments"][0]["sha256"]=g.digest(g.canonical(j))',"judgments")

    def test_reject_unknown_merge_member(self):
        self.fault("windows",'d["merge"][2]=42',"merge")

    def test_reject_duplicate_candidate(self):
        self.fault("audit",'c=d["large"][0]["candidates"]; c[-1]["item"]=c[-2]["item"]',"candidates")

    def test_reject_known_salt(self):
        self.fault("sample",'p="protected/draws.json"; secret=g.json.loads(files[p]); row=secret["draws"][0]; '
                   'row["salt"]=g.digest(b"fixture salt 1"); files[p]=g.encoded(secret); '
                   'd["public"][0]["items_seal"]=g.digest((row["salt"]+":"+",".join(row["items"])).encode())',"salt")

    def test_reject_stratum_disclosure(self):
        self.fault("sample",'d["strata"][0]["items"]=g.json.loads(files["protected/draws.json"])["draws"][0]["items"]',
                   "items")

    def test_reject_account_disclosure(self):
        self.fault("sample",'d["accounts"]["a"]=g.json.loads(files["protected/draws.json"])["draws"][0]["items"]',
                   "accounts.a")

    def test_reject_string_disclosure(self):
        self.fault("sample",'d["accounts"]["a"]=",".join(g.json.loads(files["protected/draws.json"])["draws"][0]["items"])',
                   "accounts.a")

    def test_early_publication_control(self):
        with self.assertRaisesRegex(AssertionError,"PUBLISH CALLED"):
            self.fault("raw",'d["batches"][-1]["arrived_at"]=g.stamp(5,1)',"arrived_at",True)


if __name__=="__main__":
    tests(__file__)
