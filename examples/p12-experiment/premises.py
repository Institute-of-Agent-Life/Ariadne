"""Handwritten P12 synthetic premises. These constraints do not govern real inputs."""
from decimal import Decimal as D
from hashlib import sha256
import re

from check import number, require
from simulate import random64
from verify import utc

STUDY = {"id":"speed","synthetic":True}
CHANNELS = "color size order notification note arrow count judgment role log".split()
MATERIALS = ["您好。回覆需 5 天。","您好。回覆需 1 天。","快點！回覆需 1 天。"]
PROBE = ["/usr/bin/python3","-c","import sys; print(sys.version.split()[0])"]
COMMAND = dict(workdir=".",pipeline=[["/usr/bin/python3","-I","analyze.py"]])
SPEC = dict(sample="complete_case",model="y ~ fast",parameters="equal team weights")
TEXT = "out/estimate.txt"
CSV = {"units.csv":"observe_unit assign_unit","assignment.csv":"assign_unit group",
       "received.csv":"assign_unit received at reason","attrition.csv":"observe_unit stage reason",
       **{f+".csv":"observe_unit y" for f in ("failed","simulation","formal","independent")}}


class Ref:
    def __init__(self,name):
        self.name = name


class Hash:
    def __init__(self,name):
        self.name = name


class Positive:
    """Free synthetic price or quantity. Its effect is checked in the projection."""


class Choice:
    def __init__(self,*options):
        self.options = options


def assignment_rules(name):
    primary = dict(test="difference",sides=2 if name=="analysis" else 1,direction="positive",
                   contrast={"term":"fast"},equivalence=None,outcome="y")
    decl = dict(schema="ariadne.model-decl/v1",output="out/model.json",stage=dict(step=0,stage=0),
                base=dict(outcome="y",terms=["fast"],fixed_effects=[],weights=None,sample=SPEC["sample"],
                          inference=dict(se_type="cluster",cluster="team"),engine="python",products="original"),
                flags={},engines={"python":dict(probe="python_version",argv=PROBE,
                    version=r"^([0-9]+\.[0-9]+\.[0-9]+)$",files=["analyze.py"])},
                variables={"fast":{"source":"assignment","column":"group"},"y":{"source":"input","column":"y"}},
                samples={"complete_case":{"require":["y"]}})
    manifest = dict(schema="ariadne.baseline/v1",study="合成團隊速度試驗",synthetic=True,
                    confirmation=None,target=dict(label="快減慢",term="fast"),spec=SPEC,
                    files=[dict(role="input",sha256=None,path=f+".csv",rows={"format":"csv"})
                           for f in ("input","assignment","units")]+[
                               dict(role="script",path="analyze.py",sha256=Hash("analyze.py"))],
                    env_probes=[dict(name="python_version",argv=PROBE,timeout_seconds=30)],
                    steps=[dict(**COMMAND,name="estimate",role="original",timeout_seconds=60,stdout=TEXT,
                                outputs=["out/sample.csv","out/population.csv","out/model.json"])],
                    extract=dict(block=dict(file=TEXT,start="^N= ",start_occurrence=1,end="^END MODEL$",
                                            require=["^term estimate se$",r"^fast\s"]),
                                 n=dict(line="^N= ",field=2,occurrence=1),
                                 estimate=dict(occurrence=1,term_field=1,estimate_field=2,se_field=3),
                                 fit=[],sample=dict(file="out/sample.csv",key_cols=["observe_unit"])),
                    tolerance=dict.fromkeys(("estimate_abs","se_abs","block_abs"),"1e-9"),
                    reference=dict(kind="output",files={TEXT:"reference.txt"},sample_file="reference.csv",
                                   spec=SPEC,commands=dict(estimate=COMMAND),file_sha256={},
                                   env=dict(python_version="3.9.6"),values=None,image=None))
    return dict(schema="ariadne.analysis/v1",design=Ref("design"),measures=[],exclusions=[],decl=decl,
                primary=primary,comparisons=[],missing="complete_case",manifest=manifest)


def design_rules():
    predictions = [dict(observation=name,item=item,column=name,measure=None,report_term=name,alpha=D(".05"),direction="two_sided",equivalence=None,expected=dict(warm=a,skill=b))
                   for name,item,a,b in [("unique","warmth","+","-"),("second","ability","-","+"),
                                         ("shared","intention","+","+"),("unknown","trust","+","unspecified")]]
    power = dict(r=[1,2],m=5,rho=D(".2"),variance=1,alpha=D(".05"),power=D(".8"),delta=D(".4"),
                 min_units=10,max_units=150,team_loss=0,person_loss=0,fixed=Positive(),team=10,person=2)
    def decision(k,amount):
        return dict(action=k,scope=STUDY["id"],amount_micros=amount,by="researcher",reason="合成預算")
    return dict(analysis=assignment_rules("analysis"),alternative=assignment_rules("alternative"),
        material=dict(versions=[dict(text=s,order=["notice","time"]) for s in MATERIALS],
                      tone=dict(by=Choice("researcher","assistant"),quote="快點！")),
        design=dict(target="intention",path=["speed","response","intention"],primary="fast",gaps=[],controls=[],
                    mechanisms=[Ref("warm"),Ref("skill")],interventions=["speed"],measures=["warmth","ability","intention","trust"],
                    factors=[dict(node=node,kind=kind,levels=[dict(id=k,element=node,operation=op) for k,op in levels])
                             for node,kind,levels in [("speed","manipulated",[("slow","5 天"),("fast","1 天")]),
                                                     ("urgency","measured",[("low","低"),("high","高")])]],
                    planned_n=None,groups=dict(n=Positive(),price_micros=Positive(),fixed_micros=Positive(),
                                             exclude="none",replace="none"),
                    predictions=predictions,discriminant="pass",order="assign present check trust mediator outcome follow".split(),
                    material=Ref("material")),
        variants=dict(delete=dict(speed="fast",urgency="high"),change=dict(node="urgency",kind="manipulated"),graph_n=240,
                      duplicate=dict(item="intention",column="intention_copy",source="shared")),
        power=dict(ratio=power,loss=dict(power,r=[2,3],team_loss=D(".15"),person_loss=D(".2")),
                   free=dict(power,team=0,person=0),small=dict(power,delta=2),tight=dict(power,budget=10)),
        launch=dict(design=Ref("design"),materials=[Ref("material")],analysis=Ref("analysis"),
                    assignment=dict(file="assignment.csv",seed=[17,29],unit="team"),
                    handling="去識別後保存",review=dict(state="not_needed",document_sha256=None,by="researcher"),
                    missing=[],hashes={k:Hash(k) for k in ("assignment.csv","units.csv")}),
        experiment=dict(launch=Ref("launch"),received=Ref("received"),alignment=Ref("alignment"),domain=Ref("domain"),
                        confirmation=Ref("domain_confirmed"),decisions=[Ref("recruit"),Ref("pay")],decision=Ref("overlap"),
                        notice="系統不會執行",swap=["T03","T07"],submitted_exclusion="T03",imputation=dict(seed=23,draws=2),
                        explore=["T03-1"],source=Ref("source"),pilot=Ref("pilot")),
        recruit=decision("recruit",0),pay=decision("pay",240),
        received=dict(launch=Ref("launch"),protocol_version=1,
                      hashes={k:Hash(k) for k in ("received.csv","attrition.csv")}),
        pilot=dict(material=Ref("material"),issue="comprehension",change="說明回覆日數",next_version=2,
                   batch="pilot",keys=["t02-2"],missing=["retest"]),
        alignment=dict(findings=[dict(population="candidate",operation="speed",time="day1",measure="click",
                              outcome_kind="behaviour",estimand="association",supports="點擊相關",direction="-"),
                             dict(population="candidate",operation="speed",time="day1",measure="survey",
                                  outcome_kind="intention",estimand="effect",supports="意願差",direction="+")]))


def simulation_rules():
    scenarios = []
    for name,kind,params in [
            ("zero","null_effect",dict(effect=0)),("known","known_effect",dict(effect=1)),
            ("loss","missing",dict(effect=1,missing=D(".25"))),("bad","low_quality",dict(effect=0,quality=0)),
            ("unequal","imbalance",dict(effect=1,ratio=[1,2]))]:
        bad = kind=="low_quality"
        scenarios.append(dict(id=name,kind=kind,params=params,truth=params["effect"],gate=kind!="imbalance",
            expected={"mode":"fails" if bad else "estimates","class":"low_quality" if bad else None,
                      "flag":None,"min_share":D(".99") if bad else None,"sign":None}))
    return dict(simulation=dict(analysis=Ref("analysis"),generator=dict(kind="team",params=dict(noise=1,
                    team_effect=D(".5"),tail=D(".05"),tail_z=D("2.5"),teams=25,members=4)),
                    scenarios=scenarios,alpha=D(".05"),ci_level=D(".95"),seed=42,
                    caps=dict(reps=5000,cost_micros=10000,minutes=30),
                    precision=dict(min_valid=400,max_invalid_share=D(".05"),mc_se_power=D(".02")),
                    discriminate_min=D(".8")),
                trials=dict(plan=Ref("simulation"),controls=[["x1",2],["x",12],["負",1]],
                    negative=dict(estimate=D("-1.8"),se=1),
                    equivalence=dict(estimate=D(".05"),se=D(".01"),limits=[D("-.2"),D(".2")],
                                     nulls=[D("-.2"),D(".2")],power=0),
                    interrupted=dict(completed=[1,3,4],through=400),short=200,deepen=[400,600],
                    omitted="low_quality",bad_script=dict(file="inflated.py",sha256=Hash("inflated.py"),offset=2),
                    conditions=[dict(id=key,reports=[[1,-1,m],[-1,1,20],[1,1,370-m],[0,-1,10]])
                                for key,m in (("base",360),("noise",200),("boundary",320))],
                    vector=dict(condition="base",mechanism="warm",terms=["unique","second"],
                                reports=[[1,-1,360],[-1,1,20],[1,1,10],[0,-1,10]],se=D(".1"))))


def protocol_rules():
    def sequence(labels,times=None):
        actions = {"a":"authorize","d":"dispatch","x":"abandon","s":"done","f":"fail",
                   "p":"preview","e":"expose","k":"peek"}
        rows = []
        for i,c in enumerate(labels):
            op = actions[c.lower()]
            r = dict(op=op,seq=i+1,arm="main" if c.islower() else "alt",
                     by="researcher" if c.lower() in "axpk" else "core",
                     at="2026-01-02T12:%02d:00Z"%(times[i] if times else i))
            auth = "authorization_alt" if c.isupper() else "authorization_retry" if times and i>=6 else "authorization"
            if op in ("authorize","dispatch"):
                r["authorization"] = Ref(auth)
            if op in ("dispatch","done","fail"):
                r["request_id"] = ("retry" if times else "abandon" if "X" in labels else "events")+"-"+auth
            if op=="done":
                r["report"] = Ref(r["arm"]+"_report")
            if c in "pek":
                r.update(slot="main-1",scope="execution_status")
            if c=="X":
                r["reason"]="停止另一口徑"
            rows.append(r)
        return rows
    def criterion(index,arm):
        return dict(id="k"+str(index),arm=arm,comparison="primary",kind="mechanical",
                    test=dict(metric="estimate",op=">=",value="1"),evidence="團隊差",would_change="收窄")
    def window(n,live=False,readable=True):
        return dict(live=live,lock_free=not live,readable=readable,
               events=[dict(seq=i+1,op=k,by="core",arm="main",at="2026-01-02T12:0%d:00Z"%i)
                       for i,k in enumerate("reserve consume copy start receipt".split()[:n])])
    protocol = dict(schema="ariadne.protocol/v1",origin=dict(branch="explore",reason="獨立檢驗回覆速度",exploration=[]),
        hypothesis=Ref("hypothesis"),design=Ref("design"),arms=[
        dict(id="main",analysis=Ref("analysis"),simulation_result=Ref("simulation_result")),
        dict(id="alt",analysis=Ref("alternative"),simulation_result=Ref("alt_result"))],
        data=dict(snapshot=Ref("snapshot"),published_n=24),amends=None,
        stop_rule="one attempt",revision_criteria=[criterion(1,"main"),criterion(2,"alt")],
        launch=Ref("launch"),received=Ref("received"),pilot_overlap=[dict(source=Ref("pilot"),domain=Ref("domain"),
                 count=1,decision=Ref("overlap"))],caps=dict(attempts=1,cost_micros=100,minutes=11),
        reveal=dict(when="all_judged",at=None,required=[dict(round=Ref("blind"),seats=["first"])],
                    absent="wait",absent_after=None))
    story = dict(protocol=Ref("protocol"),authorization=Ref("authorization"),
        changes=dict(data="simulation.csv",code="inflated.py",caps=101,threshold="0",override="slow"),
        correction=dict(selected="main",used="alt",viewed_by=["person"],reason="合成錯用單尾版本"),
        rounds=dict(submitted=[["other","first"]]),participants=["person"],
        actors=[dict(name="observer" if i==0 else "alias",identity="person",window=i,
                     label="blind" if i==3 else "seen") for i in range(4)],
        events=sequence("adADsS"),abandon=sequence("adXs"),retry=sequence("adfpekadsX",[0,1,2,12,13,13,14,15,16,17]),
        order=[dict(seq=i+1,op=label,at="2026-01-02T12:"+minute+":00Z",by="researcher")
               for i,(label,minute) in enumerate(zip(("lock","reveal","amend"),("00","14","15")))],
        exposures=[dict(seq=i+1,at="2026-01-02T12:0%d:00Z"%(6+i),op=op,by="researcher",identity="person")
                   for i,op in enumerate(("peek","external"))],
        views=dict(A="formal.csv",B="formal.csv",C="independent.csv"),
        peek=dict(actor="observer",scope="result",via="A"),
        exposure=dict(source="reads.jsonl",seq=5,recorded_at="2026-01-02T11:59:00Z",
                      seen_at="2026-01-02T11:58:00Z",imported_at="2026-01-02T12:30:00Z"),
        revision=dict(locked="2026-01-02T12:00:00Z",shown="2026-01-02T12:14:00Z",
                      amended="2026-01-02T12:15:00Z",root="A",result=dict(main=Ref("main_report"),alt=Ref("alt_report"))),
        recovery=dict(reserve=window(1),consume=window(2),copy=window(3),receipt=window(5),live=window(4,True),
                      dead=window(4),unreadable=window(4,False,False)),
        requests=[dict(request_id=k,arm="main",version=1,authorization=Ref("authorization")) for k in ("first","first","second")],
        operations=dict(copy_revoke=["copy","revoked","start"],status=["preview","expose","read_status"],
                        late_peek=["done","peek","acknowledge","reveal"]),
        candidate=dict(entry="baseline run",field="confirm"),external=dict(identity="person",keys=["T01-1"],outcome="y"))
    from verify import digest
    story["reveal_log"] = [dict(e,seq=i+1,at="2026-01-02T12:%02d:00Z"%(8+i),by="researcher")
        for i,e in enumerate([dict(op="submitted",round=Ref("blind"),seat="first"),
                              dict(op="round_opened",round=Ref("blind")),
                              dict(op="set_unsealed",set="judgments"),dict(op="set_unsealed",set="labels"),
                              dict(op="acknowledged",eligibility_sha256=digest(story["exposures"]),reason="已核對兩次查看")])]
    pairs = {"Q"+str(i):dict(channel=k,inputs=[dict(slot="main-1",direction=j) for j in (-1,1)])
             for i,k in enumerate(CHANNELS,9072)}
    return dict(protocol=protocol,story=story,
        authorization=dict(op="authorize",by="researcher",protocol=Ref("protocol"),purpose="confirm",arm="main",
                           snapshot=Ref("snapshot"),analysis=Ref("analysis"),caps=protocol["caps"]),
        twins=dict(pairs=pairs,elapsed=[599,601],ordinary_at=600,publish_minutes=11,
                statuses=["succeeded","failed"],published_n=24,protected=["sealed_set","protocol","validation"],
                token="slot-token-17"))


RULES = dict(**design_rules(),**simulation_rules(),**protocol_rules())


RULES["authorization_retry"] = dict(RULES["authorization"])
RULES["authorization_alt"] = dict(RULES["authorization"],arm="alt",analysis=Ref("alternative"))
RULES["sealed_sets"] = dict(snapshot=Ref("snapshot"),sets=[
    dict(set=name,owner=owner,items=[unit]) for name,owner,unit in (
        ("judgments","P07","T01-1"),("labels","P11","T04-2"),("elsewhere","P07","T99-1"))])
RULES["main_report"] = dict(arm="main",analysis=Ref("analysis"),snapshot=Ref("snapshot"),basis="real_run",
                            estimate=2,se=D,ci_low=D,ci_high=D,n=23)
RULES["alt_report"] = dict(arm="alt",analysis=Ref("alternative"),snapshot=Ref("snapshot"),basis="synthetic",
                           estimate=-2,se=None,ci_low=None,ci_high=None,n=None)
RULES["submissions"] = {}
for mode in ("complete_case","impute"):
    pop = {}
    for team in range(1,9):
        for person in range(1,4):
            key = "T%02d-%d"%(team,person)
            missing = key=="T02-2"
            filled = missing and mode=="impute"
            pop[key] = dict(observe_unit=key,group=Choice("fast","slow"),included=str(int(not missing or filled)),
                            excluded_by="missing" if missing and not filled else "",outcome_missing=str(int(missing)),imputed=str(int(filled)))
    RULES["submissions"][mode] = dict(population=pop)
RULES["submissions"]["impute"].update(config=dict(seed=23,draws=2),
    imputations=[dict(observe_unit="T02-2",draw=i,value=7) for i in (1,2)])
RULES["alt_plan"] = dict(RULES["simulation"],analysis=Ref("alternative"))
for target,analysis,plan in [("simulation_result","analysis","simulation"),("alt_result","alternative","alt_plan")]:
    RULES[target] = dict(simulated=True,analysis=Ref(analysis),plan=Ref(plan),
        cells=[dict(condition=c,mechanism=m,valid=int,right=int,wrong=int,undecided=int,
            rate=D,ci=[D,D],threshold=Choice("above","below","undecided")) for c in ("base","noise","boundary")
            for m in ("warm","skill")],
        scenarios=[dict(id=r["id"],kind=r["kind"],stop=Choice("precision","fixed"),valid=int,reps=Positive(),verdict=Choice("pass","report_only","fail","inconclusive"),
                        power=None if r["kind"]=="low_quality" else D,
                        mc_se=None if r["kind"]=="low_quality" else D) for r in RULES[plan]["scenarios"]],
        verdict=Choice("pass","fail","inconclusive"))
RULES["source"] = dict(batches=[],schemas=[],products=[],joins=[],as_of="2026-01-01T13:00:00Z",
    count_basis="captures",deleted="exclude",items_sha256=Hash("formal.csv"),n=24)
RULES["domain"] = dict(id="person",normalize="casefold",sources=[dict(source=Ref(k),columns=["observe_unit"])
                        for k in ("source","pilot")],confirmed_by="researcher")
for name,kind,target,basis in (("domain_confirmed","unit_domain_confirmed","domain","source"),
                               ("overlap","review","pilot","domain")):
    RULES[name] = dict(kind=kind,target=Ref(target),basis=[Ref(basis)],value=True,reason="合成知情確認",
                       by="researcher",at="2026-01-01T14:00:00Z",supersedes=None)
RULES["blind"] = dict(seats=["first"],study=STUDY)
RULES["hypothesis"] = dict(statement="快速回覆提升意願",direction="positive",synthetic=True)
for name,node in (("warm","warmth"),("skill","ability")):
    RULES[name] = dict(mediator=node,nodes=["speed",node,"intention"],edges=["speed-response","response-intention"])
RULES["snapshot"] = dict(source=Ref("source"),files=[dict(path="formal.csv",size=Positive(),sha256=Hash("formal.csv"))],
                         keys_sha256=Hash("keys"))


def inspect(value,rule,path,raw,structure):
    if rule is D or rule is int:
        require(type(value) is rule,path+" numeric type")
        return
    if isinstance(rule,Ref):
        name = rule.name
        from contracts import fixture_registry
        kind,version = fixture_registry({},{}).catalog[name]
        rule = dict(study=STUDY,kind=kind,id=name,version=version,sha256=Hash(name+".json"))
    if isinstance(rule,Hash):
        require(type(value)==str and re.fullmatch("[a-f0-9]{64}",value),path+" sha256 format")
        if not structure and rule.name!="keys":
            require(value==sha256(raw[rule.name]).hexdigest(),path+" reference "+rule.name)
        return
    if isinstance(rule,Positive):
        require(type(value) is int and value>0,path+" positive integer")
        return
    if isinstance(rule,Choice):
        require(type(value)==str and value in rule.options,path+" enum")
        return
    require(type(value) is type(rule),path+" type "+type(rule).__name__)
    if isinstance(rule,dict):
        require(value.keys()==rule.keys(),path+" fields "+str(sorted(value.keys()^rule.keys())))
        for key,v in rule.items():
            inspect(value[key],v,path+"."+key,raw,structure)
    elif isinstance(rule,list):
        require(len(value)==len(rule),path+" scenario roles")
        for i,v in enumerate(rule):
            inspect(value[i],v,path+"."+str(i),raw,structure)
    elif not structure:
        require(value==rule,path+" fixed synthetic premise "+str(rule))


def validate(data,raw):
    names = set(CSV)|set(RULES)
    require(data.keys()==names,"P12 inputs missing/extra "+str(data.keys()^names))
    for script in ("analyze.py","inflated.py"):
        require(script in raw,script+" required")
    for name,header in CSV.items():
        for key,row in data[name].items():
            require(list(row)==header.split(),name+" header "+header)
    from verify import wire
    raw = dict(raw,keys=wire(sorted(data["formal.csv"])))
    for structure in (True,False):
        for name,rule in RULES.items():
            inspect(data[name],rule,name+".json",raw,structure)
    teams = ["T%02d"%i for i in range(1,9)]
    units = {t+"-"+str(i):t for t in teams for i in range(1,4)}
    rng = random64(*data["launch"]["assignment"]["seed"])
    order = sorted(teams,key=lambda t:next(rng))
    expected = {t:("fast" if t in order[:len(teams)//2] else "slow") for t in teams}
    for name in CSV:
        keys = set(teams) if name in ("assignment.csv","received.csv") else set(units)
        if name=="independent.csv":
            keys = {"C-"+k for k in units}
        require(data[name].keys()==keys,name+" unit coverage "+str(sorted(keys^data[name].keys())))
    for t,g in expected.items():
        require(data["assignment.csv"][t]["group"]==g,"assignment.csv "+t+" group PCG")
        r = data["received.csv"][t]
        changed = t==order[0]
        require(r["received"]==(expected[order[-1]] if changed else g),"received.csv "+t+" received deviation")
        require(r["reason"]==("delay" if changed else ""),"received.csv "+t+" reason")
        require(r["at"]=="2026-01-01T12:00:00Z","received.csv "+t+" at UTC")
    for k,t in units.items():
        require(data["units.csv"][k]["assign_unit"]==t,"units.csv "+k+" assign_unit")
        require(data["independent.csv"]["C-"+k]["y"]==str(((int(t[1:])-1)*3+int(k[-1])-1)%5),
                "independent.csv "+k+" separate batch y")
        lost = k=="T02-2"
        attr = data["attrition.csv"][k]
        require(attr["stage"]==("after_treatment" if lost else "none"),"attrition.csv "+k+" stage")
        require(attr["reason"]==("lost" if lost else ""),"attrition.csv "+k+" reason")
        for name,delta in [("failed.csv",None),("formal.csv",3),("simulation.csv",1)]:
            y = data[name][k]["y"]
            if delta is None or lost:
                require(y=="",name+" "+k+" y missing")
            else:
                target = int(t[1:])+int(k[-1])+delta*(expected[t]=="fast")
                try:
                    value = number(y)
                except ValueError as exc:
                    raise ValueError(name+" "+k+" y decimal token") from exc
                require(value==target,name+" "+k+" y team + observation + assigned effect")
    snapshot = data["snapshot"]
    require(snapshot["files"][0]["size"]==len(raw["formal.csv"]),"snapshot.json files.0.size")
    require(snapshot["keys_sha256"]==sha256(raw["keys"]).hexdigest(),"snapshot.json keys_sha256 reference unit index")
    p = data["story"]
    e = p["exposure"]
    require(utc(e["seen_at"])<=utc(e["recorded_at"])<=utc(p["revision"]["locked"])<utc(e["imported_at"]),
            "story.json exposure causal order")
