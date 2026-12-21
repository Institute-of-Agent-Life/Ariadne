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
    predictions = [dict(observation=name,item=item,column=name,expected=dict(warm=a,skill=b))
                   for name,item,a,b in [("unique","warmth","+","-"),("second","ability","-","+"),
                                         ("shared","intention","+","+"),("unknown","trust","+","unspecified")]]
    power = dict(r=[1,2],m=5,rho=D(".2"),variance=1,alpha=D(".05"),power=D(".8"),delta=D(".4"),
                 min_units=10,max_units=150,team_loss=0,person_loss=0,fixed=Positive(),team=10,person=2)
    def decision(k,amount):
        return dict(action=k,scope=STUDY["id"],amount_micros=amount,by="researcher",reason="合成預算")
    return dict(analysis=assignment_rules("analysis"),alternative=assignment_rules("alternative"),
        material=dict(versions=[dict(text=s,order=["notice","time"]) for s in MATERIALS],
                      tone=dict(by=Choice("researcher","assistant"),quote="快點！")),
        design=dict(target="intention",path=["speed","response","intention"],
                    factors=[dict(node="speed",levels=["slow","fast"],kind="manipulated"),
                             dict(node="urgency",levels=["low","high"],kind="measured")],
                    change=dict(node="urgency",kind="manipulated"),delete="fast-high",
                    graph_n=240,planned_n=None,groups=dict(n=Positive(),price_micros=Positive(),fixed_micros=Positive(),
                                                        exclude="none",replace="none"),
                    predictions=predictions,duplicate=dict(item="intention",column="intention_copy",source="shared"),
                    discriminant="pass",order="assign present check trust mediator outcome follow".split(),
                    materials=[dict(version=i,text=s) for i,s in enumerate(MATERIALS,1)],material=Ref("material")),
        power=dict(ratio=power,loss=dict(power,r=[2,3],team_loss=D(".15"),person_loss=D(".2")),
                   free=dict(power,team=0,person=0),small=dict(power,delta=2),tight=dict(power,budget=10)),
        launch=dict(design=Ref("design"),materials=[Ref("material")],analysis=Ref("analysis"),
                    assignment=dict(file="assignment.csv",seed=[17,29],unit="team"),
                    handling="去識別後保存",review=dict(state="not_needed",document_sha256=None,by="researcher"),
                    missing=[],decisions=[decision("recruit",0),decision("pay",240)],notice="系統不會執行",
                    swap=["T03","T07"],submitted_exclusion="T03",imputation=dict(seed=23,draws=2),
                    hashes={k:Hash(k) for k in ("assignment.csv","units.csv")}),
        received=dict(launch=Ref("launch"),protocol_version=1,
                      hashes={k:Hash(k) for k in ("received.csv","attrition.csv")}),
        pilot=dict(material=Ref("material"),issue="comprehension",change="說明回覆日數",next_version=2,
                   domain="person",batch="pilot",keys=["t02-2"],normalize="casefold",explore=["T03-1"],
                   formal_batch="main",formal_domain="person",
                   findings=[dict(population="candidate",operation="speed",time="day1",measure="click",
                                  outcome_kind="behaviour",estimand="association",supports="點擊相關"),
                             dict(population="candidate",operation="speed",time="day1",measure="survey",
                                  outcome_kind="intention",estimand="effect",supports="意願差")]))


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
    def sequence(labels):
        actions = {"a":"authorize","d":"dispatch","x":"abandon","s":"done","f":"fail"}
        return [dict(action=actions[c.lower()],arm="main" if c.islower() else "alt",
                     at="2026-01-02T12:%02d:00Z"%i) for i,c in enumerate(labels)]
    def criterion(index,arm):
        return dict(id="k"+str(index),arm=arm,comparison="primary",kind="mechanical",
                    test=dict(metric="estimate",op=">=",value="1"),evidence="團隊差",would_change="收窄")
    def window(used,started,receipt=False,live=False):
        return dict(state="consumed" if used else "reserved",started=started,receipt=receipt,live=live)
    protocol = dict(study=STUDY,arms=[
        dict(id="main",analysis=Ref("analysis"),simulation_result=Ref("simulation_result")),
        dict(id="alt",analysis=Ref("alternative"),simulation_result=Ref("alt_result"))],
        data=dict(snapshot=Ref("snapshot"),published_n=24),
        simulation=Ref("simulation"),stop_rule="one attempt",revision_criteria=[criterion(1,"main"),criterion(2,"alt")],
        snapshot="formal.csv",caps=dict(attempts=1,cost_micros=100,minutes=11),
        changes=dict(data="simulation.csv",code="inflated.py",caps=101,threshold="0",override="slow"),
        correction=dict(selected="main",used="alt",viewed_by=["person"],reason="合成錯用單尾版本"),
        rounds=dict(required="blind",submitted=["other"]),sealed=["T01-1"],
        actors=[dict(name="observer" if i==0 else "alias",identity="person",window=i,
                     label="blind" if i==3 else "seen") for i in range(4)],
        events=sequence("adADsS"),abandon=sequence("adXs"),retry=sequence("adfadsX"),
        views=dict(A="formal.csv",B="formal.csv",C="independent.csv"),
        peek=dict(actor="observer",scope="result",via="A"),
        exposure=dict(source="reads.jsonl",seq=5,recorded_at="2026-01-02T11:59:00Z",
                      seen_at="2026-01-02T11:58:00Z",imported_at="2026-01-02T12:30:00Z"),
        revision=dict(locked="2026-01-02T12:00:00Z",shown="2026-01-02T12:12:00Z",
                      amended="2026-01-02T12:15:00Z",root="A",result=dict(main=2,alt=-2)),
        recovery=dict(reserve=window(False,False),consume=window(True,False),copy=window(True,False),
                      receipt=window(True,True,True),live=window(True,True,False,True),
                      dead=window(True,True),unreadable=window(True,None)),
        requests=["first","first","second"],interrupt=["reserve","consume","copy","start"],
        operations=dict(copy_revoke=["copy","revoked","start"],status=["preview","expose","read_status"],
                        late_peek=["done","peek","acknowledge","reveal"]),
        candidate=dict(entry="baseline run",field="confirm"),external=dict(identity="person",keys=["T01-1"],outcome="y"))
    pairs = {"Q"+str(i):dict(channel=k,inputs=[dict(slot="main-1",direction=j) for j in (-1,1)])
             for i,k in enumerate(CHANNELS,9072)}
    return dict(protocol=protocol,twins=dict(pairs=pairs,elapsed=[599,601],ordinary_at=600,publish_minutes=11,
                statuses=["succeeded","failed"],published_n=24,protected=["sealed_set","protocol","validation"],
                token="slot-token-17"))


RULES = dict(**design_rules(),**simulation_rules(),**protocol_rules())


RULES["alt_plan"] = dict(RULES["simulation"],analysis=Ref("alternative"))
for target,analysis,plan in [("simulation_result","analysis","simulation"),("alt_result","alternative","alt_plan")]:
    RULES[target] = dict(simulated=True,analysis=Ref(analysis),plan=Ref(plan),
        scenarios=[dict(id=r["id"],valid=int,reps=Positive(),verdict=Choice("pass","report_only","fail","inconclusive"),
                        power=None if r["kind"]=="low_quality" else D,
                        mc_se=None if r["kind"]=="low_quality" else D) for r in RULES[plan]["scenarios"]],
        verdict=Choice("pass","fail","inconclusive"))
RULES["snapshot"] = dict(files=[dict(path="formal.csv",size=Positive(),sha256=Hash("formal.csv"))],
                         keys_sha256=Hash("keys"))


def inspect(value,rule,path,raw,structure):
    if rule is D or rule is int:
        require(type(value) is rule,path+" numeric type")
        return
    if isinstance(rule,Ref):
        name = rule.name
        kind = {"alternative":"analysis","alt_plan":"simulation","alt_result":"simulation_result"}.get(name,name)
        rule = dict(study=STUDY,kind=kind,id=name,version=0 if kind in ("snapshot","simulation_result") else 1,
                    sha256=Hash(name+".json"))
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
    p = data["protocol"]
    e = p["exposure"]
    require(utc(e["seen_at"])<=utc(e["recorded_at"])<=utc(p["revision"]["locked"])<utc(e["imported_at"]),
            "protocol.json exposure causal order")
