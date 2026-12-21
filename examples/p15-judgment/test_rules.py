"""Synthetic fault injections at actual fixture inputs and read boundaries."""
import copy
import json
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest

ROOT=Path(__file__).resolve().parent
sys.dont_write_bytecode=True
sys.path.insert(0,str(ROOT))
import check
import panel
import policy
import twin
from common import Invalid,encode,read,utc,select
import replay


class Rules(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        tmp=tempfile.TemporaryDirectory()
        cls.addClassCleanup(tmp.cleanup)
        cls.root=Path(tmp.name)
        for p in ROOT.glob("[a-z]*.json"):
            (cls.root/p.name).write_bytes(p.read_bytes())
        check.compute(cls.root)

    def reject(self,key,modify,error,preflight=False):
        path=self.root/(key+".json")
        original=path.read_bytes()
        d=read(path)
        modify(d)
        path.write_bytes(encode(d))
        try:
            before={p.name:p.read_bytes() for p in self.root.glob("*.json")}
            for name in (["check","generate"] if preflight else ["check"]):
                proc=subprocess.run([sys.executable,"-I",ROOT/(name+".py"),"--root",self.root],
                                    capture_output=True,text=True)
                self.assertEqual(proc.returncode,1,proc.stderr)
                self.assertIn(error if name=="check" else path.name,proc.stderr)
                self.assertNotIn("Traceback",proc.stderr)
                self.assertEqual(before,{p.name:p.read_bytes() for p in self.root.glob("*.json")})
        finally:
            path.write_bytes(original)
        check.compute(self.root)

    def test_daily_boundaries(self):
        for route,key,value in [("jobs","jobs",["日常","長期"]),("budget","used",12),
                                ("events","seq",[1,3]),("overview","seat","agy"),
                                ("habits/effective","suppress",False)]:
            def alter(d):
                row=next(r for r in d["after"]["responses"] if r["route"]=="GET /v1/"+route)
                row["body"][key]=value
            self.reject("daily",alter,"GET /v1/"+route+" body."+key)
        self.reject("daily",lambda d:d["before"]["responses"][0]["reads"].append("panel/jobs"),"reads")

    def test_reorder(self):
        self.reject("rounds",lambda d:d["rounds"].reverse(),"rounds.json rounds")
        self.reject("habits",lambda d:d["feedback"].reverse(),"feedback")
        self.reject("twin",lambda d:d["schedule"].reverse(),"schedule",True)

    def test_ineligible(self):
        self.reject("panel",lambda d:d["people"].update({"agy":"observer"}),"people",True)
        self.reject("gate",lambda d:d.update(role="researcher"),"role")
        self.reject("rounds",lambda d:d["attempts"][1].update(session="S00"),"session")

    def test_material_exposure(self):
        for x in range(4):
            self.reject("rounds",lambda d:d["attempts"][x]["received"].append(d["extras"][x]),"received")
        for opinion in ("本人舊意見","他人舊意見"):
            self.reject("rounds",lambda d:d["shared"].append(opinion),"shared")

    def test_rank_and_ties(self):
        authors={"X":"b","Y":"a"}
        ratings={"X":{"a":71,"b":100},"Y":{"a":21,"b":71}}
        result,_=panel.rank(authors,["b","a"],ratings)
        self.assertEqual(result["means"]["X"][2],result["means"]["Y"][2])
        self.assertEqual(result["inclusive"],["X","Y"])
        self.assertEqual(result["ranks"]["primary"],{"X":1,"Y":1})
        self.assertEqual(panel.rank(authors,["b","a"],ratings,known=["b"])[0]["means"]["Y"][2],None)
        self.reject("panel",lambda d:d["scores"]["甲"].__setitem__(1,True),"scores")
        self.reject("panel",lambda d:d["scores"]["乙"].__setitem__(0,91),"scores",True)

    def test_numeric_time(self):
        for text in ("_1","1_0"," .5","0.1 ","nan","inf","-0"):
            with self.assertRaises(Invalid):
                panel.ratio(text)
        for t in ("2025-02-29T00:00:00Z","2025-02-01","2025-02-01T02:30:00+00:00"):
            with self.assertRaises(Invalid):
                utc(t)
        self.assertEqual(utc("2024-02-29T00:00:00Z").day,29)
        with self.assertRaises(Invalid):
            check.compare(1,True,"answer")

    def test_premises_and_recovery(self):
        self.reject("habits",lambda d:d["reason"][0].update(origin="researcher"),"reason")
        self.reject("habits",lambda d:d["feedback"][1].update(at="2024-12-31T00:00:00Z"),"feedback")
        self.reject("branches",lambda d:d["planned"][1].update(value=2),"planned")
        self.reject("cross",lambda d:d["cells"][0].update(model="新版"),"model")
        self.reject("cross",lambda d:d["cells"][2]["output"].pop(),"output")
        self.reject("action",lambda d:d["episodes"][1].update(helper=[]),"episodes")

    def test_decision_errors(self):
        self.reject("decisions",lambda d:d["operations"]["POST /v1/habits/corrections/{id}/scope"].update(cli=None),"operations")
        self.reject("expected",lambda d:d["decisions"]["dagger"].reverse(),"dagger")
        for index in [0,1]:
            self.reject("expected",lambda d:d["decisions"]["dagger"].__setitem__(index,d["decisions"]["dagger"][1-index]),"dagger")

    def test_progress_reassessment(self):
        source=read(ROOT/"action.json")
        results=twin.action(source)
        self.assertEqual(results["reassessment"],[None,"continue"])
        self.assertEqual(results["restart"],["對",[20]])
        altered=copy.deepcopy(source)
        altered["offline"]=[]
        self.assertEqual(twin.action(altered)["reassessment"],[None,None])
        self.assertEqual(source["episodes"][3]["work"],[5,12])
        self.reject("expected",lambda d:d["action"]["restart"].__setitem__(0,"錯"),"action.restart.0")

    def test_stage_boundaries(self):
        self.assertEqual(twin.evaluate("stop",[5,30],[8],None,9,30),"對")
        self.assertEqual(twin.evaluate("no",[8],[],10,8,9),"錯")
        self.assertEqual(twin.evaluate("yes",[2,16],[],None,16,16,13),"未知")
        self.assertEqual(twin.evaluate("stop",[],[],None,30,10),"未到期")
        self.assertEqual(twin.fold(["skip","resume","answer","retake"]),"answered")
        with self.assertRaises(Invalid):
            twin.fold(["answer","postpone"])

    def test_contrast(self):
        self.assertEqual(twin.contrast({"x":1},{"x":0,"y":1}),(["x"],-100))
        self.assertEqual(twin.contrast({"x":1},{"y":0}),([],None))
        self.assertEqual(twin.classify(None,True),"unverified")
        self.assertEqual(twin.classify(True,False),"prospective")

    def test_same_settings_context_only(self):
        common=dict(task="compare_tables",trigger="difficulty",failures=2,visible=False,preview=True)
        for edit,wanted in [({},True),({"visible":True},False),({"failures":1},False),({"preview":False},False)]:
            self.assertEqual(replay.remind(dict(common,**edit),{},[],False),wanted)
        self.assertEqual(policy.preference(["rejected","rejected","manual_apply"]),(True,False))
        self.assertEqual(policy.preference(["rejected","rejected","accepted"]),(False,False))

    def test_amendment_recovery(self):
        d=read(ROOT/"twin.json")
        result=replay.amend(d)
        self.assertEqual(result["rerun"],[1,2])
        self.assertEqual(result["attempts"],{"預測":1,"比較":1})
        d["choices"][0]="exclude"
        self.assertEqual(replay.amend(d)["rerun"],[0,0])

    def test_budget_recovery(self):
        self.assertEqual(replay.reserve([4,3],7,6,1),([],0))
        self.assertEqual(replay.reserve([4,3],7,7,1),([0],4))
        self.assertEqual(replay.resolve("not_found",False),"reserved")
        self.assertEqual(replay.resolve("not_found",True),"released")

    def test_nonempty_and_refs(self):
        self.reject("cross",lambda d:d["questions"].clear(),"questions")
        self.reject("habits",lambda d:d["judgments"][0]["cites"].append("s404"),"judgments")
        self.reject("rounds",lambda d:d["attempts"][0].update(revisit="舊意見"),"revisit")
        self.assertEqual(panel.closure({"y":["x"],"x":["y"]},["x"]),{"x","y"})


    def test_versioned_references(self):
        versions=replay.Versions()
        first=versions.put("_person","habit","h",1,{"effect":"down"})
        second=versions.put("_person","habit","h",2,{"effect":"none"})
        self.assertEqual(versions.get(first)["effect"],"down")
        self.assertNotEqual(first["sha256"],second["sha256"])
        with self.assertRaisesRegex(Invalid,"sha256"):
            versions.get(dict(first,sha256=second["sha256"]))
        with self.assertRaisesRegex(Invalid,"missing"):
            versions.get(dict(first,version=3))

    def test_correction_replay(self):
        changes=[["甲","乙"],["甲"],[]]
        result=replay.correction_log(changes,["single","side"],"side","confirmed")
        self.assertEqual(result["removed"],[[],["乙"],["甲"]])
        self.assertEqual(result["sizes"],[2,1,0])
        self.assertEqual(result["replayed"],[["side","single"],["side","single"],["single","side"]])
        self.assertEqual(replay.correction_log(changes,["single","side"],"side","kept")["sizes"],[0,0,0])
        self.assertEqual(replay.correction_log(changes,["single","side"],"side","undecided")["sizes"],[0,0,0])

    def test_per_item_unseal(self):
        hidden=replay.sealed_question("set","q","2025-01-03T00:00:00Z",{"choice":"甲"},False,True)
        self.assertEqual(set(hidden),{"set","question","due","sealed"})
        self.assertEqual(replay.sealed_question("set","q","2025-01-03T00:00:00Z",{"choice":"甲"},True,True),{"choice":"甲"})
        self.assertIsNone(replay.sealed_question("set","q","2025-01-03T00:00:00Z",{"choice":"甲"},True,True,False))
        for protection in ([True,None],[True,False],[]):
            self.assertEqual(replay.project("g",protection,{"choice":"甲","cost":2}),
                             {"group":"g","kind":"longterm","sealed":True})

    def test_authorization_points(self):
        versions=[("甲",2)]
        for phase in ("register","start","continue","recover","collect"):
            self.assertFalse(replay.authorized(phase,True,versions,[("甲",2,"withdraw")],1,10))
            self.assertTrue(replay.authorized(phase,True,versions,[("甲",1,"withdraw")],1,10))
            self.assertFalse(replay.authorized(phase,True,versions,[],10,10))
            self.assertFalse(replay.authorized(phase,True,versions,[("甲",2,"downgrade"),("甲",3,"grant")],1,10))

    def test_missing_cross(self):
        for model,available,state in [("a","a","done"),("old","new","not_run")]:
            result=replay.cross_cell(model,available,"q",None,([],[]),1)
            self.assertEqual(result["state"],state)
            self.assertIsNone(result["score"])
        for leak,graded,expected in [(True,True,"leaked"),(False,False,"unscored"),(False,True,"valid")]:
            result=replay.cross_cell("a","a","q",0,([],[]),0,leaked=leak,graded=graded)
            self.assertEqual(result["validity"],expected)
        self.assertEqual(replay.cross_cell("a","a","q",0,([1],[2]),0)["validity"],"invalid_inputs")

    def test_intervention_replay(self):
        source=read(ROOT/"branches.json")
        for i in range(4):
            trace=replay.fork(source["changes"],source["outcomes"],i,source["evidence"],source["start_week"])
            self.assertTrue(trace["unchanged"])
            self.assertEqual(trace["stopped"],[i])
            self.assertEqual(trace["simulations"],4)
            self.assertEqual(trace["real"],1)

if __name__=="__main__":
    import report
    report.run()
