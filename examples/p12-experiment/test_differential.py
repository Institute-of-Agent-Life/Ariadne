"""Paired inputs for the constant-return audit. Never load expected.json or premises."""
from copy import deepcopy
import itertools
from pathlib import Path
import sys
import unittest

sys.dont_write_bytecode = True
ROOT = Path(__file__).resolve().parent
sys.path.insert(0,str(ROOT))
import check
import contracts as c
import design as d
import simulate as s
import verify as v
from test_census import rebind, encoded
import json


class Influence(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.raw = check.inputs()
        cls.data = check.parse(cls.raw)

    def setUp(self):
        self.plan = self.data["simulation"]
        self.story = self.data["story"]
        self.p = self.data["protocol"]
        self.registry = c.fixture_registry(self.data,self.raw)
        self.design = self.data["design"]
        self.t = self.data["trials"]
        self.primary = self.data["analysis"]["primary"]

    def pair(self,fn,a,b,rule=None):
        self.assertNotEqual(a,b)
        def invoke(args):
            result = fn(*args)
            if fn is v.ordered:
                return list(result)
            if fn is s.random64:
                return list(itertools.islice(result,8))
            return result
        good = invoke(a)
        self.capture(fn,good)
        if rule:
            with self.assertRaisesRegex(ValueError,rule,msg="missing semantic rejection"):
                invoke(b)
        else:
            alt = invoke(b)
            if good==alt:
                self.fail("unchanged conclusion: "+fn.__name__)

    def capture(self,fn,answer):
        pass

    def test_compute(self):
        obj = json.loads(self.raw["design.json"])
        obj["groups"]["n"] += 1
        self.pair(check.compute,(self.raw,False),(rebind(self.raw,"design.json",encoded(obj)),False))

    def test_estimate(self):
        orig = self.data["formal.csv"]
        rest = self.data["assignment.csv"],self.data["units.csv"]
        self.pair(check.estimate,(orig,*rest),(dict(orig,**{"T01-1":dict(y="7")}),*rest))

    def test_variance(self):
        self.pair(d.variance,(10,5,1,.2),(10,5,1,0))

    def test_power(self):
        x = self.data["power"]["ratio"]
        self.pair(d.power,(x,),(dict(x,budget=650),))

    def test_power_cases(self):
        x = self.data["power"]
        self.pair(d.power_cases,(x,),(dict(x,tight=dict(x["tight"],budget=650)),))

    def test_prediction(self):
        self.pair(d.prediction,(["+","-"],),(["+","+"],))

    def test_distinguish(self):
        obs = self.design["predictions"]
        self.pair(d.distinguish,(obs,True,True),(obs,False,True))

    def test_evaluate(self):
        self.pair(d.evaluate,(self.data,),(dict(self.data,design=dict(self.design,discriminant="fail")),))

    def test_groups(self):
        axes = self.design["factors"]
        self.pair(d.groups,(axes,self.design["groups"],None),
                  ([axes[0],dict(axes[1],kind="manipulated")],self.design["groups"],None))

    def test_material(self):
        a,b,z = [x["text"] for x in self.data["material"]["versions"]]
        self.pair(d.material,(a,b,"快點！"),(a,z,"快點！"))
        self.pair(d.material,(a,b,"快點！"),(a,b,b))

    def test_decisions(self):
        self.pair(d.decisions,([self.data["pay"]],),([],))

    def test_launch_actions(self):
        self.pair(d.launch_actions,([self.data["recruit"]],"approved",True,True),([],"approved",True,True))

    def test_align(self):
        self.pair(d.align,("d","d","exact",["a"],["a"]),("d","d","exact",["a"],["A"]))

    def test_pop_rows(self):
        a = {"x":"t"},{"t":"f"},{"t":"f"},{"x":""},set()
        self.pair(d.population_rows,(*a,"complete_case"),(*a,"impute"))

    def test_impute(self):
        groups = {"a":"t","b":"t"}
        self.pair(d.impute,({"a":"","b":"1"},groups,1,1),({"a":"","b":"3"},groups,1,1))

    def test_findings(self):
        x,y = self.data["alignment"]["findings"]
        self.pair(d.compare_findings,(x,y),(x,x))

    def test_verify_population(self):
        a = {"u":dict(imputed="0")}
        self.pair(d.verify_population,(a,a),(a,{}),"primary_not_as_assigned")

    def test_population(self):
        self.pair(d.population,(self.data,),(dict(self.data,pilot=dict(self.data["pilot"],issue="scale")),))

    def test_seeds(self):
        self.pair(s.seeds,(42,"x",12),(42,"x1",12))

    def test_pcg(self):
        self.pair(s.random64,(17,29),(17,30))

    def test_interval(self):
        self.pair(s.interval,(400,400),(399,400))

    def test_critical(self):
        self.pair(s.critical,(.025,"normal"),(.025,1))

    def test_classify(self):
        self.pair(s.classify,(.05,.01,.05,[-.2,.2]),(.05,.01,.05,None))

    def test_rejected(self):
        a = 2,1,.05,self.primary
        self.pair(s.rejected,a,(*a,1))

    def test_admissible(self):
        rows = self.plan["scenarios"]
        self.pair(s.admissible,(rows,self.primary),(rows[1:],self.primary))

    def test_can_resume(self):
        self.pair(s.can_resume,(self.plan,self.plan),(self.plan,dict(self.plan,seed=41)))

    def test_overall(self):
        r = self.plan["scenarios"]
        self.pair(s.overall,(r,["pass"]*len(r)),(r,["fail"]+["pass"]*(len(r)-1)))

    def test_stop(self):
        self.pair(s.stop,(self.plan,"estimates",400,400,20),(self.plan,"estimates",400,400,200))

    def test_valid(self):
        r = dict(estimate=1,se=.3,df=1,level=.95,ci=[0,2])
        self.pair(s.valid,(r,.95),(r,.9))

    def test_verdict(self):
        a = self.plan["scenarios"][3],self.plan
        self.pair(s.verdict,(*a,[dict(error="low_quality")]*600),(*a,[dict(error="low_quality")]*400))

    def test_ranks(self):
        self.pair(s.ranks,(42,"zero",0),(42,"known",0))

    def test_report(self):
        a = self.plan,self.plan["scenarios"][1],1
        self.pair(s.report,a,(*a,2))

    def test_vector(self):
        vector = self.t["vector"]
        rest = self.data,.05,.8
        self.pair(s.distinguish,(vector,*rest),(dict(vector,reports=[[1,1,400]]),*rest))

    def test_cells(self):
        args = self.t["conditions"],self.t["vector"],self.data,.05
        self.pair(s.cells,(*args,.8),(*args,.98))

    def test_scenarios(self):
        changed = dict(self.plan,caps=dict(self.plan["caps"],reps=401))
        self.pair(s.run_scenarios,(self.plan,self.primary),(changed,self.primary))

    def test_summary(self):
        summary = self.data["simulation_result"]
        args = s.run_scenarios(self.plan,self.primary)[0],self.plan,"simulation_result",self.data
        self.pair(s.verify_summary,(summary,*args),(dict(summary,verdict="fail"),*args),"verdict")

    def test_simulation(self):
        self.pair(s.evaluate,(self.data,),(dict(self.data,trials=dict(self.t,short=100)),))

    def test_channel(self):
        self.pair(v.raw_channel,("color",dict(direction=1)),("color",dict(direction=-1)))

    def test_public(self):
        events = [dict(seq=1,at=4,op="done",protected=True)]
        self.pair(v.public_events,(events,False),(events,True))

    def test_guard(self):
        self.pair(v.guarded,(3,12),(13,12))

    def test_view(self):
        x = dict(slot="main-1")
        self.pair(v.public_view,(x,3,12,"t",24,"color"),(x,13,12,"t",24,"color"))

    def test_twins(self):
        t = self.data["twins"]
        self.pair(v.twins,(t,),(dict(t,ordinary_at=599),))

    def test_check_plan(self):
        self.pair(s.check_plan,(self.plan,),(dict(self.plan,alpha=1),),"alpha")

    def test_meets(self):
        zero = self.plan["scenarios"][0]
        self.pair(s.meets,(zero,self.plan,self.primary,400,20,None,None,None),(zero,self.plan,self.primary,400,400,None,None,None))

    def test_credible(self):
        row = self.plan["scenarios"][1]
        r = s.run_scenarios(self.plan,self.primary)[0]["known"]
        self.pair(s.credible,(row,self.plan,self.primary,r,"p.json "),(row,self.plan,self.primary,dict(r,stop="cap"),"p.json "),"stop")

    def test_proof(self):
        self.pair(d.proof,(self.data,),(dict(self.data,skill=dict(self.data["skill"],mediator="warmth")),))

    def test_quantile_gap(self):
        from decimal import Decimal as D
        self.pair(d.quantile_gap,(D(".025"),D(".8")),(D(".025"),D(".9")))

    def test_sample(self):
        other = dict(self.data,analysis=dict(self.data["analysis"],missing="impute"))
        self.pair(d.sample,(self.data,dict(id="analysis")),(other,dict(id="analysis")))

    def test_included(self):
        self.pair(d.included,(dict(a=dict(included="1")),),(dict(a=dict(included="0")),))

    def test_experiment_sources(self):
        page = self.data["experiment"]
        rest = self.p,self.data["snapshot"],self.p["launch"]
        self.pair(c.experiment_sources,(page,*rest),(dict(page,source=page["pilot"]),*rest),"source")

    def peeked(self,**change):
        story = dict(self.story,peek=dict(self.story["peek"],**change))
        return c.fixture_registry(dict(self.data,story=story),self.raw)

    def test_context(self):
        a = self.data["analysis"]
        self.pair(v.context,(self.registry,"p","formal.csv",a),(self.registry,"p","independent.csv",a))

    def test_views(self):
        self.pair(v.views,(self.registry,self.p),(self.peeked(via="C"),self.p))

    def test_exposure_effects(self):
        self.pair(v.exposure_effects,(self.registry,self.p),(self.peeked(via="C"),self.p))

    def test_snapshot_file(self):
        snap = dict(self.data["snapshot"],files=[dict(self.data["snapshot"]["files"][0],path="independent.csv")])
        raw = rebind(self.raw,"snapshot.json",encoded(json.loads(encoded(snap),parse_float=float)))
        data = check.parse(raw)
        self.pair(v.snapshot_file,(self.registry,self.p),(c.fixture_registry(data,raw),data["protocol"]))

    def test_phase(self):
        self.pair(v.phase,("authorized",False),("authorized",True))

    def test_eligibility(self):
        self.pair(v.eligibility,(["x"],["x"],"y","y",True),(["x"],["x"],"y","z",True))

        self.pair(v.eligibility,(["x"],["x"],"y","y",True),(["x"],["z"],"y","y",True))

    def test_affected(self):
        a = dict(identity="person",domain="p",keys=["x"],snapshot="s",outcome="y",term="fast")
        self.pair(v.affected,(a,a),(a,dict(a,outcome="z",term="slow")))

    def test_exposure_id(self):
        self.pair(v.exposure_id,("reads",{},1),("reads",{},2))

    def test_recover(self):
        w = self.story["recovery"]["copy"]
        self.pair(v.recover,(w,100),(dict(w,live=True),100))

    def test_peek(self):
        self.pair(v.peek_status,(True,True),(True,False))

    def test_advance(self):
        self.pair(v.advance,("consumed",["copy","start"]),("consumed",["copy","revoked","start"]))

    def test_prestart(self):
        self.pair(v.prestart,(b"x",b"x"),(b"x",b"y"))

    def test_criterion(self):
        k = self.p["revision_criteria"][0]
        self.pair(v.criterion,("r",self.primary,{},k),("r",dict(self.primary,sides=1),{},k))

    def test_order(self):
        t = v.utc(self.story["revision"]["locked"])
        self.pair(v.order,(t,t),(t,t,False))

    def test_revision(self):
        self.pair(v.revision,(["before"],True),([],True))

    def test_metric(self):
        k = self.p["revision_criteria"][0]
        self.pair(v.test_metric,(k,dict(estimate=2)),(k,dict(estimate=-2)))

    def test_correct(self):
        wrong = dict(analysis="b",visible=["r"])
        self.pair(v.correct,("a",wrong),("b",wrong),"wrong analysis")

    def test_ack(self):
        self.pair(v.acknowledge,("new","overlap","researcher"),("new","overlap","agent"),"researcher")

    def test_reveal(self):
        state = v.fold(self.p,self.story["events"],self.registry)
        args = state,self.p["reveal"],v.utc(self.story["revision"]["shown"])
        self.pair(v.reveal_allowed,(*args,state["reveal_log"]),(*args,[]))

    def test_entry(self):
        state = v.fold(self.p,self.story["events"],self.registry)
        fresh = v.fold(self.p,self.story["events"][:1],self.registry)
        args = "main","dispatch",v.utc(self.story["revision"]["shown"]),self.p["reveal"]
        self.pair(v.entry,(fresh,*args),(state,*args))

    def test_clusters(self):
        rows = self.design["predictions"]
        self.pair(d.clusters,(rows,),([dict(rows[0],source=rows[1]["column"])]+rows[1:],))

    def test_fold(self):
        seq = self.story["events"]
        self.pair(v.fold,(self.p,seq,self.registry),(self.p,seq[:-1],self.registry))

    def test_allocate(self):
        req = self.story["requests"][0]
        self.pair(v.allocate,({},req,1),({},req,1,False))

    def test_confirmed(self):
        case = v.binding_case(self.story["protocol"],self.p,self.story["requests"][0],"r",self.story["authorization"])
        a = tuple(case[k] for k in ("manifest","settled","receipt","authorization","request","run"))
        self.pair(v.confirmed,(*a,True,self.registry),(*a,False,self.registry))

    def test_authorized(self):
        self.pair(v.authorized,(self.p,self.p,True),(self.p,self.p,False))

    def test_prior(self):
        self.pair(v.prior_samples,(self.data,),(dict(self.data,pilot=dict(self.data["pilot"],keys=[])),))

    def test_revise(self):
        report = {"main":{"estimate":2}}
        k = self.p["revision_criteria"][0]
        history = [dict(version=1,root="x",primary=self.primary,comparison={},criterion=k,
                        locked=v.utc(self.story["revision"]["locked"]))]
        cite = dict(id=k["id"],version=1,criterion_sha256=v.criterion("x",self.primary,{},k))
        args = history,v.utc(self.story["revision"]["shown"]),report
        self.pair(v.revise,([cite],*args),([],*args))

    def test_lock(self):
        a = c.fixture_registry(self.data,self.raw),v.prior_samples(self.data)
        self.pair(c.lockable,(self.p,*a),(dict(self.p,primary="x"),*a))

    def test_ordered(self):
        seq = self.story["events"]
        self.pair(v.ordered,(seq,"story.json"),(seq[::-1],"story.json"),"order")

    def test_binding_case(self):
        args = self.story["protocol"],self.p,self.story["requests"][0]
        auth = self.story["authorization"]
        self.pair(v.binding_case,(*args,"r",auth),(*args,"other",auth))

    def test_summary_ok(self):
        result = self.data["simulation_result"]
        args = self.plan,self.data["analysis"],self.plan["analysis"],"simulation_result.json",self.data
        self.pair(c.summary_ok,(result,*args),(dict(result,scenarios=result["scenarios"][:1]),*args),"incomplete")

    def test_check_analysis(self):
        design = self.design,"analysis.json"
        a = self.data["analysis"]
        self.pair(c.check_analysis,(a,*design),(dict(a,primary=dict(self.primary,outcome="z")),*design),"outcome")

    def test_artifacts(self):
        import tempfile,subprocess,shutil
        with tempfile.TemporaryDirectory() as tmp:
            home = Path(tmp)
            for name in ("assignment","units","input"):
                shutil.copyfile(ROOT/(("formal" if name=="input" else name)+".csv"),home/(name+".csv"))
            (home/"out").mkdir()
            text = subprocess.check_output(["/usr/bin/python3","-I",ROOT/"analyze.py"],cwd=home)
            (home/"out/estimate.txt").write_bytes(text)
            truth = check.estimate(self.data["formal.csv"],self.data["assignment.csv"],self.data["units.csv"])
            self.pair(check.artifacts,(home/"out",truth),(home/"out",dict(truth,estimate=0.0)),"estimate")

    def test_relationships(self):
        change = dict(self.data,experiment=dict(self.data["experiment"],swap=["T99","T01"]))
        self.pair(c.relationships,(self.data,self.raw),(change,self.raw),"swap")

    def test_evidence(self):
        rows = self.design["predictions"]
        self.pair(d.evidence,(rows,),(rows[1:],))

    def test_bound_files(self):
        launch = self.data["launch"]
        self.pair(c.bound_files,(self.raw,launch),(self.raw,dict(launch,hashes={})),"hashes")

    def test_authority(self):
        args = self.registry,self.story["authorization"]
        self.pair(v.authority,(*args,"main"),(*args,"alt"),"arm")

    def test_reports_for(self):
        state = v.fold(self.p,self.story["events"],self.registry)
        refs = self.story["revision"]["result"]
        self.pair(v.reports_for,(state,self.p,refs,self.registry),
                  (state,self.p,dict(refs,alt=None),self.registry),"report mismatch")

    def test_public_binding(self):
        self.pair(v.public_binding,("alpha",1),("beta",1))

    def test_block(self):
        row = dict(keys=["p"],estimate=1,se=.2)
        self.pair(check.block,(row,),(dict(row,estimate=2),))

    def test_workflow(self):
        t = dict(self.story,revision=dict(self.story["revision"],shown="2026-01-02T12:03:00Z"))
        self.pair(v.workflow,(self.data,self.raw,{}),(dict(self.data,story=t),self.raw,{}),"revision.shown")


if __name__=="__main__":
    import timing
    timing.main()
