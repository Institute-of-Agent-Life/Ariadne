"""Synthetic P12 controls separate from the fixed cases."""
from pathlib import Path
import sys
import unittest

sys.dont_write_bytecode = True
ROOT = Path(__file__).resolve().parent
sys.path.insert(0,str(ROOT))


def registry():
    import contracts,check
    raw = check.inputs()
    return contracts.fixture_registry(check.parse(raw),raw)


class Rules(unittest.TestCase):
    def test_power_domain(self):
        from design import power
        args = dict(r=[1,1],m=1,rho=0,variance=1,alpha=.05,power=.8,delta=.5,
                    min_units=10,max_units=500,team_loss=0,person_loss=0,fixed=0,team=1,person=0)
        self.assertEqual(power(args)["forward"]["q"],63)
        self.assertEqual(power(dict(args,budget=100))["reverse"]["q"],50)
        self.assertEqual(power(dict(args,max_units=19))["forward"]["method"],"needs_simulation")
        with self.assertRaises(ValueError):
            power(dict(args,r=[2,2]))

    def test_predictions(self):
        from design import distinguish
        pair = dict(A="+",B="-")
        rows = [dict(item="p",column="a",expected=pair,values=[3,1]),
                dict(item="q",column="b",expected=pair,values=[3,2])]
        self.assertTrue(distinguish(rows,True,False,True)["distinguishable"])
        for changes in [dict(values=[3,1]),dict(column="a"),dict(source="a"),dict(item="p")]:
            self.assertFalse(distinguish([rows[0],dict(rows[1],**changes)],True,True)["distinguishable"])

    def test_gate_and_stops(self):
        from simulate import overall, verdict, interval, stop, valid, classify
        from check import decode
        plan = decode((ROOT/"simulation.json").read_bytes())
        rows = plan["scenarios"]
        passed = ["pass"]*len(rows)
        self.assertEqual(overall(rows,passed),"pass")
        self.assertEqual(overall(rows,passed,True),"inconclusive")
        self.assertEqual(overall(rows[:-2],passed[:-2]),"inconclusive")
        self.assertEqual(overall(rows,["fail"]+passed[1:],True),"fail")
        self.assertLess(interval(400,400)[0],.99)
        self.assertGreater(interval(600,600)[0],.99)
        self.assertEqual(stop(plan,"estimates",1000,0,0),"invalid")
        self.assertIsNone(stop(plan,"estimates",400,400,200))
        self.assertEqual(stop(plan,"estimates",800,800,400),"precision")
        self.assertEqual(classify(.05,.01,.05,[-.2,.2]),"0")
        self.assertEqual(classify(.05,.01,.05,None),"+")
        self.assertFalse(valid(dict(estimate=0,se=0,level=.95,df=12),.95))
        self.assertFalse(valid(dict(estimate=0,se=1,level=.9,df=12),.95))
        self.assertEqual(verdict(rows[3],plan,[dict(error="wrong")]*600)["verdict"],"fail")

    def test_authority(self):
        from design import decisions,align
        from verify import recover,phase,eligibility
        self.assertIsNone(align("company","person","exact",["a"],["a"]))
        self.assertEqual(decisions([dict(action="pay",by="researcher")]),["pay"])
        self.assertEqual(decisions([dict(action="recruit",by="agent")]),[])
        self.assertEqual(eligibility(["1"],["1"],"x","y",True),"new")
        self.assertEqual(eligibility(["1"],["2"],"x","x",False),"unverified")
        self.assertEqual(phase("running",True),"running")
        self.assertEqual(phase("done",True),"done")
        self.assertEqual(phase("authorized",True),"ready")
        import check
        w = check.decode((ROOT/"story.json").read_bytes())["recovery"]["live"]
        self.assertEqual(recover(w,1)["state"],"consumed")

    def test_order(self):
        from verify import fold
        import check
        doc = check.decode((ROOT/"protocol.json").read_bytes())
        seq = check.decode((ROOT/"story.json").read_bytes())["events"]
        with self.assertRaisesRegex(ValueError,"story.json"):
            fold(doc,seq[1:2]+seq[:1]+seq[2:],registry())
        with self.assertRaisesRegex(ValueError,"story.json"):
            fold(doc,seq+[seq[-1]],registry())

    def test_precision_and_equivalence(self):
        from simulate import admissible,distinguish,report,valid,can_resume
        import check
        d = check.decode((ROOT/"simulation.json").read_bytes())
        primary = dict(test="equivalence",equivalence=[-.2,.2],direction="zero",sides=2)
        def scenario(key,kind,value):
            return dict(id=key,kind=kind,params=dict(effect=value),truth=value,gate=True,expected=dict(mode="estimates"))
        rows = [scenario("left","null_effect",-.2),scenario("power","known_effect",0)]
        self.assertFalse(admissible(rows,primary))
        rows.append(scenario("right","null_effect",.2))
        self.assertTrue(admissible(rows,primary))
        self.assertFalse(can_resume(d,dict(d,seed=43)))
        self.assertTrue(can_resume(d,dict(d,precision=dict(d["precision"],mc_se_power=.01))))
        self.assertFalse(can_resume(d,dict(d,precision=dict(d["precision"],min_valid=1000))))
        for bad in (0,-1,True):
            self.assertFalse(valid(dict(estimate=1,se=1,df=bad,level=.95),.95))

    def test_launch_and_population(self):
        from design import launch_actions,population_rows
        import check
        launch = check.decode((ROOT/"launch.json").read_bytes())
        actions = [check.decode((ROOT/(k+".json")).read_bytes()) for k in ("recruit","pay")]
        for readiness in ("not_needed","approved","pending"):
            for confirmed in (True,False):
                self.assertEqual(launch_actions([],readiness,confirmed,True),[])
        for action in actions:
            self.assertEqual(launch_actions([action],"approved",True,True),[action["action"]])
            for wrong in (dict(action,by="assistant"),dict(action,automatic=True)):
                with self.assertRaisesRegex(ValueError,"decision"):
                    launch_actions([wrong],"approved",True,True)
        itt,per,rows = population_rows({"x":"first","y":"second"},{"first":"a","second":"b"},
            {"first":"b","second":"b"},{"x":"","y":"8"},{"y"},"impute")
        self.assertEqual((itt,per),(["x"],[]))
        self.assertEqual(rows["x"]["imputed"],"1")
        self.assertEqual(rows["y"]["excluded_by"],"rule")

    def test_visibility_and_order(self):
        from verify import public_view,public_events,order,utc,confirmed,acknowledge,criterion
        a = dict(slot="main-1",estimate=1,error="failed",sha256="secret")
        b = dict(a,estimate=-1,error=None,sha256="other")
        for instant in (0,599,600,601,660,661):
            output = public_view(a,instant,660,"abc",24,"log")
            self.assertEqual(output,public_view(b,instant,660,"abc",24,"log"))
            self.assertEqual(output["retry"],"not_yet" if instant<660 else "status_protected")
            self.assertEqual(set(output["result"]),{"slot","kind","phase","note","publish_at"})
            self.assertNotIn("secret",str(output))
        self.assertFalse(confirmed({"confirm":{"arm":"main"}},{},{},{},{},None,True,registry())["allowed"])
        t = utc("2026-02-01T15:00:00Z")
        self.assertEqual(order(t,t),"after")
        self.assertEqual(order(t,t,manual=True),"unverified")
        with self.assertRaisesRegex(ValueError,"researcher"):
            acknowledge("new","overlap","assistant")
        self.assertNotIn("reveal",acknowledge("new","overlap","researcher"))
        self.assertNotEqual(criterion("x",{},"a",dict(arm="a")),criterion("y",{},"a",dict(arm="a")))

    def test_rebinding(self):
        import check
        from test_census import rebind,encoded
        raw = check.inputs()
        import json
        design = json.loads(raw["design.json"])
        design["groups"]["price_micros"] += 1
        actual = check.compute(rebind(raw,"design.json",encoded(design)))
        self.assertEqual(actual["design"]["cross"]["cost"],540)
        with self.assertRaisesRegex(ValueError,"reference design.json"):
            check.compute(dict(raw,**{"design.json":encoded(design)}))

    def test_two_mechanisms(self):
        import check,simulate
        t = check.decode((ROOT/"trials.json").read_bytes())
        rows = simulate.cells(t["conditions"],t["vector"],check.parse(check.inputs()),.05,.8)
        self.assertEqual([r["threshold"] for r in rows],["above","above","below","below","undecided","undecided"])
        self.assertEqual([r["right"] for r in rows],[360,360,200,200,320,320])

    def test_seed_controls(self):
        import simulate
        vectors = [("x1",2,18227952306418189918,5672602123879965608),
                   ("x",12,3554849375290304412,4128359793818638299),
                   ("負",1,6371273306667810522,9086223900882877572)]
        for key,rep,a,b in vectors:
            self.assertEqual(simulate.seeds(42,key,rep),[a,b])

    def test_publication_and_retry(self):
        import verify
        self.assertEqual(verify.peek_status(False,True)["retry"],"status_protected")
        self.assertEqual(verify.peek_status(True,False)["retry"],"status_protected")
        self.assertEqual(verify.peek_status(True,True)["exposure"],"execution_status")
        ledger = {}
        for key in ("1","2","1"):
            self.assertTrue(verify.allocate(ledger,dict(request_id=key,arm="a",authorization=registry().data["story"]["authorization"]),2)["allowed"])
        self.assertEqual(len(ledger),2)
        self.assertEqual(verify.advance("consumed",["copy","revoked","start"])["reason"],"revoked")
        self.assertTrue(verify.advance("consumed",["copy","start"])["started"])

    def test_correct_and_reveal(self):
        from verify import correct,reveal_allowed,fold,utc
        wrong = dict(id="wrong",analysis="B",visible=["person"])
        corrected = correct("A",wrong)
        self.assertEqual(corrected["preserved"],wrong)
        self.assertEqual(corrected["affected"],["person"])
        self.assertEqual(corrected["analysis"],"A")
        with self.assertRaisesRegex(ValueError,"wrong"):
            correct("B",wrong)
        import check
        data = check.parse(check.inputs())
        p = data["protocol"]
        s = fold(p,data["story"]["events"],registry())
        def allowed(submitted,sealed=()):
            log = [r for r in s["reveal_log"] if not (r["op"]=="submitted" and
                   [r["round"]["id"],r["seat"]] not in submitted or r["op"]=="set_unsealed" and sealed)]
            return reveal_allowed(s,p["reveal"],utc(data["story"]["revision"]["shown"]),
                                  [dict(r,seq=i) for i,r in enumerate(log,1)])["allowed"]
        self.assertFalse(allowed([["other","first"]]))
        self.assertFalse(allowed([["blind","first"]],["sealed_set"]))
        self.assertTrue(allowed([["blind","first"]]))

    def test_validation_context(self):
        import verify
        a = dict(identity="A",domain="person",snapshot="1",term="fast",keys=["x"],outcome="y")
        cases = [(dict(a,snapshot="2",keys=["z"]),"new"),
                 (dict(a,snapshot="2",outcome="other",term="other"),"new"),
                 (dict(a,snapshot="2",outcome="other"),"overlap"),
                 (dict(a,snapshot="2"),"overlap"),(dict(a,identity="B"),"new"),
                 (dict(a,complete=False),"unverified")]
        for seen,expected in cases:
            self.assertEqual(verify.affected(a,seen),expected)
        self.assertEqual(verify.exposure_id("log",dict(seq=2),2),"log#2")
        self.assertNotEqual(verify.exposure_id("log",dict(name="a"),2),verify.exposure_id("log",dict(name="b"),2))

    def test_noise_and_attrition(self):
        import check,simulate
        d = check.decode((ROOT/"simulation.json").read_bytes())
        known,loss,_,unequal = d["scenarios"][1:]
        a,b,c = [simulate.report(d,r,1) for r in (known,loss,unequal)]
        self.assertAlmostEqual(a["se"],.2)
        self.assertGreater(b["se"],a["se"])
        self.assertLess(c["se"],a["se"])
        self.assertEqual((a["n"],b["n"],c["n"]),(200,150,300))
        self.assertEqual(simulate.report(d,known,1),a)

    def test_domain_and_imputation(self):
        from design import align,impute
        self.assertEqual(align("people","people","trim",[" abc"],["abc "]),{"abc"})
        draws = impute({"A":"", "B":"2","C":"1"}, {"A":"x","B":"x","C":"y"},23,2)
        self.assertEqual([r["value"] for r in draws],[2,2])
        self.assertEqual([r["observe_unit"] for r in draws],["A","A"])

if __name__ == "__main__":
    sys.path.insert(0,str(ROOT))
    import timing
    timing.main()
