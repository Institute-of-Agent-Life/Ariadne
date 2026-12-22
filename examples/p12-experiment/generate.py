"""Deterministic synthetic inputs and an independent, finite worked example."""
from datetime import datetime, timedelta
import csv
from hashlib import sha256
import io
import json
import math
from pathlib import Path
from statistics import NormalDist
import sys

ROOT = Path(__file__).resolve().parent
STUDY = dict(id="speed", synthetic=True)
FILES = {}
CATALOG = {}
SCRIPTS = {"analyze.py":"9f8a922109bf1e7eb5532c895c1c6b89b28c993a563e19b08e755b5fea90f64e",
           "inflated.py":"c506d84838325e0192a0ec140c8913ee7685cca525a1dc9be408811f773bfe41"}


def document(name, body, kind=None, version=1):
    raw = (json.dumps(body,ensure_ascii=False,indent=2,allow_nan=False)+"\n").encode()
    FILES[name+".json"] = raw
    CATALOG[name] = kind or name,version
    return dict(study=STUDY,kind=kind or name,id=name,version=version,sha256=sha256(raw).hexdigest())


def table(name, header, rows):
    buf = io.StringIO()
    writer = csv.writer(buf,lineterminator="\n")
    writer.writerow(header.split())
    writer.writerows(rows)
    FILES[name+".csv"] = buf.getvalue().encode()


def template():
    files = [dict(path=f+".csv",role="input",rows=dict(format="csv"),sha256=None)
             for f in ("input","assignment","units")]
    files.append(dict(path="analyze.py",role="script",sha256=SCRIPTS["analyze.py"]))
    cmd = dict(workdir=".",pipeline=[["/usr/bin/python3","-I","analyze.py"]])
    probe = dict(name="python_version",argv=["/usr/bin/python3","-c",
                 "import sys; print(sys.version.split()[0])"],timeout_seconds=30)
    spec = dict(sample="complete_case",model="y ~ fast",parameters="equal team weights")
    out = "out/estimate.txt"
    ext = dict(block=dict(file=out,start="^N= ",start_occurrence=1,end="^END MODEL$",
                          require=["^term estimate se$",r"^fast\s"]),
               estimate=dict(occurrence=1,term_field=1,estimate_field=2,se_field=3),
               n=dict(line="^N= ",occurrence=1,field=2),fit=[],
               sample=dict(file="out/sample.csv",key_cols=["observe_unit"]))
    return dict(schema="ariadne.baseline/v1",synthetic=True,study="合成團隊速度試驗",
                confirmation=None,target=dict(term="fast",label="快減慢"),spec=spec,files=files,
                env_probes=[probe],steps=[dict(name="estimate",role="original",**cmd,stdout=out,
                outputs=["out/sample.csv","out/population.csv","out/model.json"],timeout_seconds=60)],
                extract=ext,tolerance=dict(estimate_abs="1e-9",se_abs="1e-9",block_abs="1e-9"),
                reference=dict(kind="output",files={out:"reference.txt"},sample_file="reference.csv",
                               spec=spec,commands=dict(estimate=cmd),file_sha256={},
                               env=dict(python_version="3.9.6"),values=None,image=None))


def design():
    material = document("material",dict(versions=[
        dict(text="您好。回覆需 5 天。",order=["notice","time"]),
        dict(text="您好。回覆需 1 天。",order=["notice","time"]),
        dict(text="快點！回覆需 1 天。",order=["notice","time"])],
        tone=dict(by="researcher",quote="快點！")))
    def obs(name, item, pair):
        return dict(observation=name,item=item,column=name,measure=None,report_term=name,
                    direction="two_sided",equivalence=None,alpha=.05,expected=dict(warm=pair[0],skill=pair[1]))
    def factor(node,kind,*values):
        return dict(node=node,kind=kind,levels=[dict(id=k,operation=op,element=node) for k,op in values])
    mechanisms = [document(k,dict(nodes=["speed",node,"intention"],edges=["speed-response","response-intention"],
                                    mediator=node),"model") for k,node in (("warm","warmth"),("skill","ability"))]
    d = document("design",dict(target="intention",path=["speed","response","intention"],
        mechanisms=mechanisms,interventions=["speed"],measures=["warmth","ability","intention","trust"],
        controls=[],primary="fast",gaps=[],material=material,
        factors=[factor("speed","manipulated",("slow","5 天"),("fast","1 天")),
                 factor("urgency","measured",("low","低"),("high","高"))],
        planned_n=None,groups=dict(n=10,price_micros=10,fixed_micros=100,exclude="none",replace="none"),
        predictions=[obs("unique","warmth","+-"),obs("second","ability","-+"),
                     obs("shared","intention","++"),obs("unknown","trust",["+","unspecified"])],
        discriminant="pass",order=["assign","present","check","trust","mediator","outcome","follow"]))
    document("variants",dict(change=dict(node="urgency",kind="manipulated"),
        delete=dict(speed="fast",urgency="high"),graph_n=240,
        duplicate=dict(item="intention",column="intention_copy",source="shared")))
    manifest = template()
    decl = dict(schema="ariadne.model-decl/v1",output="out/model.json",stage=dict(step=0,stage=0),
                base=dict(outcome="y",terms=["fast"],fixed_effects=[],weights=None,sample="complete_case",
                          inference=dict(se_type="cluster",cluster="team"),engine="python",products="original"),
                flags={},engines=dict(python=dict(probe="python_version",argv=manifest["env_probes"][0]["argv"],
                      version=r"^([0-9]+\.[0-9]+\.[0-9]+)$",files=["analyze.py"])),
                variables=dict(y=dict(source="input",column="y"),fast=dict(source="assignment",column="group")),
                samples=dict(complete_case=dict(require=["y"])))
    analysis = dict(schema="ariadne.analysis/v1",design=d,measures=[],exclusions=[],decl=decl,
                    primary=dict(outcome="y",contrast=dict(term="fast"),sides=2,direction="positive",
                                 equivalence=None,test="difference"),comparisons=[],missing="complete_case",
                    manifest=manifest)
    a = document("analysis",analysis)
    alt = document("alternative",dict(analysis,primary=dict(analysis["primary"],sides=1)), "analysis")
    return material,d,a,alt


def design_answer():
    def groups(n):
        return dict(groups=n,cost=100+n*100,complete=True,planned_n=None,lost=[])
    return dict(measured=groups(2),cross=groups(4),
                deleted=dict(groups(3),complete=False,lost=["speed","urgency","interaction"]),
                split={"slow":["slow-low","slow-high"],"fast":["fast-low","fast-high"]},
                copy=dict(distinguishable=False,kind="combined"),correlation=dict(distinguishable=False),
                unique=dict(kind="differs",results={"+":"distinguishes","-":"distinguishes","0":"supports_neither"},
                            distinguishable=True),
                second=dict(kind="differs",results={"+":"distinguishes","-":"distinguishes","0":"supports_neither"}),
                shared=dict(kind="shared",results={"+":"compatible_with_both","-":"supports_neither","0":"supports_neither"},
                            distinguishable=False),
                unknown=dict(kind="undetermined",results=dict.fromkeys("+-0","undetermined")),
                speed=dict(unintended=False,diff=[["5","1"]],counts=[0,0,0,0,0]),
                tone=dict(unintended=True,diff=[["您好。","快點！"],["5","1"]],counts=[0,0,0,-1,0]),
                recall=True,prompt=True)


def power():
    base = dict(r=[1,2],m=5,rho=.2,variance=1,alpha=.05,power=.8,delta=.4,
                min_units=10,max_units=150,team_loss=0,person_loss=0,fixed=50,team=10,person=2)
    rows = dict(ratio=base,loss=dict(base,r=[2,3],team_loss=.15,person_loss=.2),
                free=dict(base,team=0,person=0),small=dict(base,delta=2),tight=dict(base,budget=10))
    document("power",rows)
    result = dict(variance=.036)
    for name,t in rows.items():
        r,s = t["r"]
        z = 1.959963984540054+.8416212335729143
        v = (.2+.8/(5*(1-t["person_loss"])))*(1/r+1/s)
        raw = math.ceil(z*z*v/t["delta"]**2)
        q = max(math.ceil(10/r),raw)
        recruits = [math.ceil(n*q/(1-t["team_loss"])) for n in (r,s)]
        cost = 50+sum(recruits)*(0 if name=="free" else 20)
        reverse = 50 if name=="free" else q
        def point(j):
            sizes = [math.ceil(n*j/(1-t["team_loss"])) for n in (r,s)]
            return dict(feasible=True,q=j,recruit=sizes,cost=50+sum(sizes)*(0 if name=="free" else 20),
                        method="normal",detectable=z*math.sqrt(v/j))
        low = math.ceil(10/r)
        result[name] = dict(forward=point(q),minimum=point(low),formula=raw,limited=name!="free",
            choices=["minimum","simulation"] if raw<low else [],
            reverse=point(reverse) if name!="tight" else
            dict(feasible=False,q=None,recruit=[],cost=None,method="infeasible",minimum_cost=650))
    return result


def pcg(hi, lo):
    state = hi<<64 | lo
    while True:
        state = (state*47026247687942121848144207491837523525 +
                 117397592171526113268558934119004209487) % (1<<128)
        x = state>>64
        x = ((x ^ x>>32)*0xda942042e4dd58b5) % (1<<64)
        yield ((x ^ x>>48)*(state|1)) % (1<<64)


def population(material,d,a):
    teams = ["T%02d"%i for i in range(1,9)]
    rng = pcg(17,29)
    order = sorted(teams,key=lambda t:next(rng))
    assignment = {t:"fast" if t in order[:4] else "slow" for t in teams}
    units = {t+"-"+str(i):t for t in teams for i in range(1,4)}
    table("units","observe_unit assign_unit",units.items())
    table("assignment","assign_unit group",assignment.items())
    table("received","assign_unit received at reason",[(t,assignment[order[-1]] if t==order[0] else assignment[t],
          "2026-01-01T12:00:00Z","delay" if t==order[0] else "") for t in teams])
    table("attrition","observe_unit stage reason",[(k,"after_treatment" if k=="T02-2" else "none",
          "lost" if k=="T02-2" else "") for k in units])
    for filename,effect in (("formal",3),("simulation",1),("failed",None)):
        table(filename,"observe_unit y",[(k,"" if effect is None or k=="T02-2" else
              int(t[1:])+int(k[-1])+effect*(assignment[t]=="fast")) for k,t in units.items()])
    def decision(action, amount):
        return dict(action=action,scope="speed",amount_micros=amount,by="researcher",reason="合成預算")
    launch = document("launch",dict(design=d,materials=[material],analysis=a,
        assignment=dict(file="assignment.csv",seed=[17,29],unit="team"),
        handling="去識別後保存",review=dict(state="not_needed",document_sha256=None,by="researcher"),
        missing=[],hashes={f:sha256(FILES[f]).hexdigest() for f in ("units.csv","assignment.csv")}))
    received = document("received",dict(launch=launch,protocol_version=1,
        hashes={f:sha256(FILES[f]).hexdigest() for f in ("received.csv","attrition.csv")}))
    pilot = document("pilot",dict(material=material,issue="comprehension",change="說明回覆日數",
             next_version=2,batch="pilot",keys=["t02-2"],missing=["retest"]))
    alignment = document("alignment",dict(findings=[dict(outcome_kind=k,population="candidate",operation="speed",
        time="day1",measure=m,estimand=e,supports=s,direction=sign) for k,m,e,s,sign in
        [("behaviour","click","association","點擊相關","-"),("intention","survey","effect","意願差","+")]]),"alignment_map")
    source = document("source",dict(batches=[],schemas=[],products=[],joins=[],as_of="2026-01-01T13:00:00Z",
        count_basis="captures",deleted="exclude",items_sha256=sha256(FILES["formal.csv"]).hexdigest(),n=len(units)),"dataset",0)
    domain = document("domain",dict(id="person",normalize="casefold",sources=[
        dict(source=ref,columns=["observe_unit"]) for ref in (source,pilot)],confirmed_by="researcher"),"unit_domain")
    def resolve(name,kind,target,basis,value):
        return document(name,dict(kind=kind,target=target,value=value,basis=[basis],reason="合成知情確認",
            supersedes=None,by="researcher",at="2026-01-01T14:00:00Z"),"research_decision",0)
    confirm = resolve("domain_confirmed","unit_domain_confirmed",domain,source,True)
    overlap = resolve("overlap","review",pilot,domain,True)
    actions = [document(action,decision(action,n),"research_decision",0) for action,n in (("recruit",0),("pay",240))]
    document("experiment",dict(launch=launch,received=received,alignment=alignment,domain=domain,confirmation=confirm,
        decisions=actions,notice="系統不會執行",swap=[order[0],order[-1]],submitted_exclusion=order[0],
        imputation=dict(seed=23,draws=2),explore=["T03-1"],pilot=pilot,source=source,decision=overlap))
    table("independent","observe_unit y",[("C-"+k,i%5) for i,k in enumerate(units)])
    submissions = {}
    for mode in ("complete_case","impute"):
        rows = {}
        for key,team in units.items():
            missing = key=="T02-2"
            include = not missing or mode=="impute"
            rows[key] = dict(observe_unit=key,group=assignment[team],included=str(int(include)),
                             excluded_by="" if include else "missing",outcome_missing=str(int(missing)),
                             imputed=str(int(include and missing)))
        submissions[mode] = dict(population=rows)
    submissions["impute"].update(config=dict(seed=23,draws=2),
            imputations=[dict(observe_unit="T02-2",draw=i,value=7) for i in (1,2)])
    document("submissions",submissions)
    return dict(main_analysis=dict(missing="complete_case",included=23,imputed=[]),estimates=dict(formal=2.0,simulation=0.0),authorized_overlap="overlap",unaligned="unverified",n_assign=8,n_observe=24,itt=list(units),per_protocol=[k for k in units if units[k]!=order[0]],
                complete=[k for k in units if k!="T02-2"],imputed=["T02-2"],
                draws=[dict(observe_unit="T02-2",draw=n,value=7) for n in (1,2)],ignored=[order[0]],
                deviations=[order[0]],primary_received=False,swapped=False,contradiction=False,comparable=False,differences=["measure","estimand","outcome_kind"],
                pilot="redo_material",notice="一項是行為，一項是意願，不構成直接矛盾",exploration="overlap",
                automatic=[],assistant=[],single=["recruit"],both=["recruit","pay"])


def seed(key, rep):
    b = key.encode()
    h = sha256(b"ariadne.sim/v1\0"+(42).to_bytes(8,"big")+len(b).to_bytes(4,"big")+
               b+rep.to_bytes(8,"big")).digest()
    return [int.from_bytes(h[j:j+8],"big") for j in (0,8)]


def interval(k,n):
    # Reference inversion using the binomial polynomial, in the shorter tail.
    def lower(x):
        if not x:
            return 0
        lo,hi = 0.,1.
        terms = [(math.comb(n,i),i) for i in range(x,n+1)]
        for _ in range(45):
            p = (lo+hi)/2
            prob = sum(c*p**i*(1-p)**(n-i) for c,i in terms)
            if prob<.005:
                lo = p
            else:
                hi = p
        return hi
    return [lower(k),1-lower(n-k)]


def simulations(a):
    def scenario(key, kind, effect, mode="estimates", gate=True, **extra):
        return dict(id=key,kind=kind,params=dict(effect=effect,**extra),truth=effect,
                    expected={"mode":mode,"class":"low_quality" if mode=="fails" else None,
                              "flag":None,"min_share":.99 if mode=="fails" else None,"sign":None},gate=gate)
    rows = [scenario("zero","null_effect",0),scenario("known","known_effect",1),
            scenario("loss","missing",1,missing=.25),scenario("bad","low_quality",0,"fails",quality=0),
            scenario("unequal","imbalance",1,gate=False,ratio=[1,2])]
    plan = document("simulation",dict(analysis=a,generator=dict(kind="team",params=dict(noise=1,
            team_effect=.5,tail=.05,tail_z=2.5,teams=25,members=4)),scenarios=rows,alpha=.05,ci_level=.95,seed=42,
            caps=dict(reps=5000,cost_micros=10000,minutes=30),precision=dict(min_valid=400,
            max_invalid_share=.05,mc_se_power=.02),discriminate_min=.8))
    document("trials",dict(plan=plan,controls=[["x1",2],["x",12],["負",1]],negative=dict(estimate=-1.8,se=1),
        equivalence=dict(estimate=.05,se=.01,limits=[-.2,.2],nulls=[-.2,.2],power=0),
        interrupted=dict(completed=[1,3,4],through=400),short=200,deepen=[400,600],
        omitted="low_quality",bad_script=dict(file="inflated.py",sha256=SCRIPTS["inflated.py"],offset=2),
        conditions=[dict(id=key,reports=[[1,-1,m],[-1,1,20],[1,1,370-m],[0,-1,10]])
                                for key,m in (("base",360),("noise",200),("boundary",320))],
        vector=dict(condition="base",mechanism="warm",terms=["unique","second"],
                    reports=[[1,-1,360],[-1,1,20],[1,1,10],[0,-1,10]],se=.1)))
    stats = {}
    for row in rows:
        if row["kind"]=="low_quality":
            stats[row["id"]]=dict(valid=0,invalid=600,share=1,ci=interval(600,600),
                                  verdict="pass",stop="fixed",executed=600)
            continue
        zero = row["truth"]==0
        p = .05 if zero else 1.
        # V(team mean) = 1/4 + 1/m. Two groups of 25 teams except 25/50.
        variance = {"missing":7/150,"imbalance":.03}.get(row["kind"],.04)
        stats[row["id"]]=dict(valid=400,invalid=0,executed=400,rate=p,mc_se=math.sqrt(p*(1-p)/400),
            bias=0,bias_se=math.sqrt(505*variance/399/400),coverage=.95,
            ci=interval(20 if zero else 380,400),stop="precision",verdict="pass" if row["gate"] else "report_only")
    cells = []
    for key,n,threshold in [("base",360,"above"),("noise",200,"below"),("boundary",320,"undecided")]:
        for mechanism in ("warm","skill"):
            cells.append(dict(condition=key,mechanism=mechanism,valid=400,right=n,wrong=20,undecided=380-n,rate=n/400,
                              ci=interval(n,400),threshold=threshold))
    return plan,dict(cells=cells,seeds=[seed("x1",2),seed("x",12),seed("負",1)],results=stats,
         total="pass",mixed="fail",all_fails="invalid",short="inconclusive",short_reps=200,equivalence_rates=[.025,.025,1.],uncovered="inconclusive",
         low400=dict(verdict="inconclusive",lower=.005**(1/400)),
         low600=dict(verdict="pass",lower=.005**(1/600)),negative=True,equivalence="0",
         resumed=True,added=397,no_valid=dict(verdict="fail",executed=1000),
         overestimate=dict(stats["known"],verdict="fail",bias=2,coverage=0,ci=interval(0,400)),
         vector=dict(valid=400,right=360,wrong=20,undecided=20,rate=.9,ci=interval(360,400),threshold="above"))


def visibility():
    channels = "color size order notification note arrow count judgment role log".split()
    pairs = {"Q"+str(9072+i):dict(channel=k,inputs=[dict(direction=s,slot="main-1") for s in [-1,1]])
             for i,k in enumerate(channels)}
    document("twins",dict(pairs=pairs,elapsed=[599,601],ordinary_at=600,
             publish_minutes=11,statuses=["succeeded","failed"],published_n=24,
             protected=["sealed_set","protocol","validation"],token="slot-token-17"))
    return dict({k:dict(raw_different=True,neutral_equal=True) for k in pairs},duration=True,
                success_failure=True,status="status_protected",sealed="sealed_set",
                public=[[1,"dispatch",0],[2,"ordinary",600],[3,"slot_ended",660]],
                backfill=[[4,"finished",599,True],[4,"finished",601,True]])


def protocols(a,b,plan,sim):
    # Immutable simulated summaries for two distinct analyses, never run receipts.
    alt_plan = document("alt_plan",dict(json.loads(FILES["simulation.json"]),analysis=b),"simulation")
    def result(name,source,analysis,p):
        scenarios = []
        for k,row in sim["results"].items():
            rate = p if k=="zero" else row.get("rate")
            kind = next(s["kind"] for s in json.loads(FILES[source["id"]+".json"])["scenarios"] if s["id"]==k)
            scenarios.append(dict(id=k,kind=kind,stop=row["stop"],valid=row["valid"],verdict=row["verdict"],reps=row["executed"],
                                  power=rate,mc_se=math.sqrt(rate*(1-rate)/row["valid"]) if rate is not None else None))
        return document(name,dict(simulated=True,analysis=analysis,plan=source,scenarios=scenarios,cells=sim["cells"],verdict="pass"),
                        "simulation_result",0)
    main_result = result("simulation_result",plan,a,.05)
    alt_result = result("alt_result",alt_plan,b,.025)
    entries = FILES["formal.csv"].decode().splitlines()[1:]
    key_bytes = json.dumps(sorted(r.split(",")[0] for r in entries),separators=(",",":")).encode()
    ex = json.loads(FILES["experiment.json"])
    snapshot = document("snapshot",dict(source=ex["source"],files=[dict(path="formal.csv",size=len(FILES["formal.csv"]),
        sha256=sha256(FILES["formal.csv"]).hexdigest())],keys_sha256=sha256(key_bytes).hexdigest()),version=0)

    def log(words,scenario=None):
        rows = []
        for seq,entry in enumerate(words.split(),1):
            minute,action,arm = entry.split(".")
            by = "researcher" if action in ("authorize","abandon","preview","peek") else "core"
            event = dict(seq=seq,op=action,arm=arm,by=by,at="2026-01-02T12:"+minute+":00Z")
            if action=="abandon":
                event.update(reason="停止另一口徑")
            if action in ("preview","expose","peek"):
                event.update(slot=arm+"-1",scope="execution_status")
            if scenario:
                auth_id = ("authorization_alt" if arm=="alt" else
                           "authorization_retry" if scenario=="retry" and seq>=7 else "authorization")
                if action in ("authorize","dispatch"):
                    event["authorization"] = grants[auth_id]
                if action in ("dispatch","done","fail"):
                    event["request_id"] = scenario+"-"+auth_id
                if action=="done":
                    event["report"] = reports[arm]
            rows.append(event)
        return rows
    def criterion(arm):
        return dict(id="k1" if arm=="main" else "k2",arm=arm,comparison="primary",kind="mechanical",
                    test=dict(metric="estimate",op=">=",value="1"),evidence="團隊差",would_change="收窄")
    def window(steps,live=False,readable=True):
        return dict(events=log(" ".join("%02d.%s.main"%(i,op) for i,op in enumerate(steps.split()))),
                    live=live,lock_free=not live,readable=readable)
    hyp = document("hypothesis",dict(statement="快速回覆提升意願",direction="positive",synthetic=True),"hypothesis")
    blind = document("blind",dict(seats=["first"],study=STUDY),"round",0)
    protocol = document("protocol",dict(schema="ariadne.protocol/v1",
        origin=dict(exploration=[],branch="explore",reason="獨立檢驗回覆速度"),hypothesis=hyp,
        design=json.loads(FILES["launch.json"])["design"],
        arms=[dict(id="main",analysis=a,simulation_result=main_result),
              dict(id="alt",analysis=b,simulation_result=alt_result)],data=dict(snapshot=snapshot,published_n=24),
        stop_rule="one attempt",revision_criteria=[criterion("main"),criterion("alt")],
        launch=ex["launch"],received=ex["received"],pilot_overlap=[dict(source=ex["pilot"],domain=ex["domain"],
            count=1,decision=ex["decision"])],amends=None,
        reveal=dict(when="all_judged",at=None,required=[dict(round=blind,seats=["first"])],
                    absent="wait",absent_after=None),caps=dict(attempts=1,cost_micros=100,minutes=11)))
    auth = document("authorization",dict(op="authorize",by="researcher",protocol=protocol,
        purpose="confirm",arm="main",snapshot=snapshot,analysis=a,caps=json.loads(FILES["protocol.json"])["caps"]),
        "authorization",0)
    authority = json.loads(FILES["authorization.json"])
    grants = {"authorization":auth,
              "authorization_retry":document("authorization_retry",authority,"authorization",0),
              "authorization_alt":document("authorization_alt",dict(authority,arm="alt",analysis=b),"authorization",0)}
    # These four numbers come from the formal P01 archive and are checked by Live.
    reports = {"main":document("main_report",dict(arm="main",analysis=a,snapshot=snapshot,basis="real_run",
                    estimate=2,se=1.8257418583505538,ci_low=-1.5783882874343145,ci_high=5.578388287434315,n=23),"run_report",0),
               "alt":document("alt_report",dict(arm="alt",analysis=b,snapshot=snapshot,basis="synthetic",
                    estimate=-2,se=None,ci_low=None,ci_high=None,n=None),"run_report",0)}
    document("sealed_sets",dict(snapshot=snapshot,sets=[
        dict(set="judgments",owner="P07",items=["T01-1"]),dict(set="labels",owner="P11",items=["T04-2"]),
        dict(set="elsewhere",owner="P07",items=["T99-1"])]),"sealed_sets",0)
    exposures = [dict(seq=i+1,at="2026-01-02T12:%02d:00Z"%(i+6),op=op,identity="person",by="researcher")
                 for i,op in enumerate(("peek","external"))]
    acknowledgment = sha256(json.dumps(exposures,sort_keys=True,separators=(",",":")).encode()).hexdigest()
    reveal_log = [dict(by="researcher",seq=i+1,at="2026-01-02T12:%02d:00Z"%(8+i),**event)
                  for i,event in enumerate([dict(op="submitted",round=blind,seat="first"),
                          dict(op="round_opened",round=blind),dict(op="set_unsealed",set="judgments"),
                          dict(op="set_unsealed",set="labels"),
                          dict(op="acknowledged",eligibility_sha256=acknowledgment,reason="已核對兩次查看")])]
    prefix = "reserve consume copy start"
    document("story",dict(protocol=protocol,authorization=auth,
        changes=dict(data="simulation.csv",code="inflated.py",caps=101,threshold="0",override="slow"),
        correction=dict(selected="main",used="alt",viewed_by=["person"],reason="合成錯用單尾版本"),
        rounds=dict(submitted=[["other","first"]]),participants=["person"],reveal_log=reveal_log,
        actors=[dict(name=k,identity="person",window=i,label=label) for i,(k,label) in enumerate(
                [("observer","seen"),("alias","seen"),("alias","seen"),("alias","blind")])],
        events=log("00.authorize.main 01.dispatch.main 02.authorize.alt 03.dispatch.alt 04.done.main 05.done.alt","events"),
        abandon=log("00.authorize.main 01.dispatch.main 02.abandon.alt 03.done.main","abandon"),
        retry=log("00.authorize.main 01.dispatch.main 02.fail.main 12.preview.main 13.expose.main 13.peek.main 14.authorize.main 15.dispatch.main 16.done.main 17.abandon.alt","retry"),
        order=[dict(seq=i+1,op=op,by="researcher",at="2026-01-02T12:%02d:00Z"%minute)
               for i,(op,minute) in enumerate([("lock",0),("reveal",14),("amend",15)])],
        exposures=exposures,
        views=dict(A="formal.csv",B="formal.csv",C="independent.csv"),peek=dict(actor="observer",scope="result",via="A"),
        exposure=dict(source="reads.jsonl",seq=5,recorded_at="2026-01-02T11:59:00Z",
                      seen_at="2026-01-02T11:58:00Z",imported_at="2026-01-02T12:30:00Z"),
        revision=dict(locked="2026-01-02T12:00:00Z",shown="2026-01-02T12:14:00Z",
                      amended="2026-01-02T12:15:00Z",root="A",result=reports),
        recovery=dict(reserve=window("reserve"),consume=window("reserve consume"),copy=window("reserve consume copy"),
                      receipt=window(prefix+" receipt"),live=window(prefix,True),dead=window(prefix),
                      unreadable=window(prefix,False,False)),
        requests=[dict(request_id=k,arm="main",version=1,authorization=auth) for k in ("first","first","second")],
        operations=dict(copy_revoke=["copy","revoked","start"],status=["preview","expose","read_status"],
                        late_peek=["done","peek","acknowledge","reveal"]),
        candidate=dict(entry="baseline run",field="confirm"),external=dict(identity="person",keys=["T01-1"],outcome="y")))
    def state(phase,attempts):
        return dict(phase=phase,attempts=attempts)
    return dict(lock_allowed=True,unconfirmed=dict(allowed=False,reasons=["pilot_overlap decision"],independence="overlap"),hand_simulated=False,preserved=True,sealed_reveal=False,active_held=True,forged_simulation=False,manual_order="after",clock_revision="order_unverified",
        cost_retry=dict(allowed=False,reasons=["attempts_exhausted"]),analysis_swap=False,override=False,lock_edit=False,data=False,code=False,caps=False,
        status_peek=dict(retry="check_remaining",exposure="execution_status",estimate_visible=False),
        wrong_version="overlap",same_size=dict(started=False,reason="snapshot_changed",preflight=True),
        copy_revoke=dict(started=False,reason="revoked",preflight=True),double=1,hand_confirm=False,
        abandon=state("completed",1),retry=state("completed",2),stagger=state("completed",2),unrelated=False,
        mechanical=dict(main=True,alt=False),completed=dict(rerun=False,reveal=False,acknowledged=True),
        B="ready",C="new",manual="overlap",delayed="after",unknown="unverified",new_analysis="after",
        changed="criteria_added",original="criteria_met",both="both",peek="overlap",rename="overlap",
        window="overlap",reset="overlap",recovery={
            key:dict(state=status,charged=cost,reason=why,cost=100*cost,copied=key not in ("reserve","consume")) for key,status,cost,why in [
            ("reserve","released",0,"not_started"),("consume","released",0,"not_started"),
            ("copy","released",0,"not_started"),("receipt","settled",1,"receipt"),
            ("live","consumed",1,"running"),("dead","settled",1,"interrupted"),("unreadable","unknown",1,"unreadable")]})


def validate_sources():
    # Validate this generation, including the first one with no outputs on disk.
    def need(ok,where):
        if not ok:
            raise ValueError(where)
    def unique(pairs):
        need(len(pairs)==len(dict(pairs)),"duplicate key")
        return dict(pairs)
    def walk(v,path):
        if isinstance(v,list):
            for i,row in enumerate(v):
                walk(row,path+"."+str(i))
        if isinstance(v,dict):
            if "study" in v and "sha256" in v:
                name = v["id"]
                need(name in CATALOG and v["study"]==STUDY and CATALOG[name]==(v["kind"],v["version"])
                     and sha256(FILES[name+".json"]).hexdigest()==v["sha256"],path+" Ref")
            for key,val in v.items():
                walk(val,path+"."+key)
    for file in ("simulation","alt_plan"):
        rows = json.loads(FILES[file+".json"],object_pairs_hook=unique)["scenarios"]
        need({"null_effect","known_effect","missing","low_quality"}<={r["kind"] for r in rows if r["gate"]},
             file+".json mandatory gate")
    for name,raw in FILES.items():
        if name.endswith(".json"):
            try:
                walk(json.loads(raw,object_pairs_hook=unique),name)
            except ValueError as exc:
                raise ValueError(name+" "+str(exc)) from exc
        else:
            rows = list(csv.reader(io.StringIO(raw.decode()),strict=True))
            need(len(rows)>1 and len(set(rows[0]))==len(rows[0]) and
                 len({r[0] for r in rows[1:]})==len(rows)-1 and all(len(r)==len(rows[0]) for r in rows),name+" keys")
    def get(k):
        return json.loads(FILES[k+".json"])
    for key in ("simulation","alt_plan"):
        rows = get(key)["scenarios"]
        need({s["kind"] for s in rows if s["gate"]}=={"null_effect","known_effect","missing","low_quality"}
            and len({s["id"] for s in rows})==len(rows),key+".json mandatory gate")
    for key in ("events","abandon","retry"):
        states = {"main":"ready","alt":"ready"}
        for e in get("story")[key]:
            op,arm = e["op"],e["arm"]
            path = "story.json "+key+" "+op
            actor = "core" if op in ("dispatch","expose","fail","done") else "researcher"
            need(e["by"]==actor and arm in states,path+" by arm")
            if op in ("preview","expose","peek"):
                need(e["slot"]==arm+"-1" and e["scope"]=="execution_status",path+" slot scope")
            else:
                transitions = {("ready","authorize"):"authorized",("authorized","dispatch"):"running",
                               ("running","fail"):"ready",("running","done"):"done",("ready","abandon"):"abandoned"}
                need((states[arm],op) in transitions,path+" transition")
                states[arm] = transitions[states[arm],op]
        need(set(states.values())<={"done","abandoned"} and "done" in states.values(),key+" terminal")
        seq = get("story")[key]
        need(seq and [r["seq"] for r in seq]==list(range(1,len(seq)+1)) and
             all(a["at"]<=b["at"] for a,b in zip(seq,seq[1:])),"story.json "+key+" causal order")
    spec,story,design = get("protocol"),get("story"),get("design")
    stages = "reserve consume copy start receipt".split()
    for key,size in {"reserve":1,"consume":2,"copy":3,"dead":4,"receipt":5,"live":4,"unreadable":4}.items():
        w = story["recovery"][key]
        need([r["op"] for r in w["events"]]==stages[:size] and
             all(r["by"]=="core" and r["seq"]==i+1 and r["arm"]==spec["arms"][0]["id"] and
                 "cost_actual" not in r for i,r in enumerate(w["events"])) and
             w["lock_free"]!=w["live"] and w["live"]==(key=="live") and w["readable"]==(key!="unreadable"),
             "story.json recovery "+key+" events")
    need([r["op"] for r in story["exposures"]]==["peek","external"] and
         all(r["identity"] in story["participants"] for r in story["exposures"]),"story.json exposures")
    need([(e["op"],e["at"]) for e in story["order"]]==list(zip(("lock","reveal","amend"),
         (story["revision"][k] for k in ("locked","shown","amended")))),"story.json order")
    need(len(spec["arms"])==2 and spec["schema"]=="ariadne.protocol/v1" and
         spec["pilot_overlap"][0]["decision"] and "primary" not in spec,"protocol.json arms / overlap")
    for arm in spec["arms"]:
        sim = get(arm["simulation_result"]["id"])
        plan = get(sim["plan"]["id"])
        analysis = get(arm["analysis"]["id"])
        need(analysis["primary"]["contrast"]["term"]==design["primary"]==analysis["manifest"]["target"]["term"]
             and analysis["manifest"]==template(),"analysis.json primary")
        for s,out in zip(plan["scenarios"],sim["scenarios"]):
            mode = s["expected"]["mode"]
            need(s["truth"]==s["params"]["effect"] and type(s["gate"]) is bool and
                 (mode=="estimates" if s["kind"]!="low_quality" else
                  mode=="fails" and s["expected"]["min_share"]==.99) and
                 (s["kind"]!="null_effect" or s["truth"]==0) and
                 (s["kind"]!="known_effect" or s["truth"]!=0) and
                 (600 if mode=="fails" else 400)<=out["reps"]<=plan["caps"]["reps"],
                 sim["plan"]["id"]+".json scenarios truth mode reps")
        need(plan["analysis"]==arm["analysis"]==sim["analysis"] and sim["cells"] and
             [(r["id"],r["kind"]) for r in sim["scenarios"]]==[(r["id"],r["kind"]) for r in plan["scenarios"]]
             and all(r["verdict"]=="pass" and r["stop"] in ("precision","fixed")
                     for r,s in zip(sim["scenarios"],plan["scenarios"]) if s["gate"]),"simulation_result.json coverage")
    def instant(x):
        return datetime.strptime(x,"%Y-%m-%dT%H:%M:%SZ")
    locked = instant(story["revision"]["locked"])
    shown = instant(story["revision"]["shown"])
    need(locked<shown<instant(story["revision"]["amended"]) and
         all(e["by"]=="researcher" for e in story["order"]),"story.json order researcher")
    need([e["op"] for e in story["retry"]]=="authorize dispatch fail preview expose peek authorize dispatch done abandon".split(),"story.json retry order")
    need(story["operations"]==dict(status=["preview","expose","read_status"],copy_revoke=["copy","revoked","start"],
         late_peek=["done","peek","acknowledge","reveal"]),"story.json operations status late_peek copy_revoke order")
    exposures = [instant(e["at"]) for e in story["exposures"]]
    responses = sum(bool(r[1]) for r in list(csv.reader(io.StringIO(FILES["formal.csv"].decode())))[1:])
    for scenario in ("events","abandon","retry"):
        pending,authorities,ends,granted = {},{},{},{}
        used,requests = [],set()
        for e in story[scenario]:
            op,arm,at = e["op"],e["arm"],instant(e["at"])
            need(at>=locked,"story.json "+scenario+" locked")
            if op=="authorize":
                grant = get(e["authorization"]["id"])
                need(grant["arm"]==arm and grant["caps"]==spec["caps"] and grant["by"]=="researcher"
                     and grant["protocol"]==story["protocol"] and grant["snapshot"]==spec["data"]["snapshot"] and
                     grant["analysis"]==next(x["analysis"] for x in spec["arms"] if x["id"]==arm),
                     "story.json authorization binding")
                need(arm!=spec["arms"][0]["id"] or used.count(story["authorization"]["id"]) or
                     e["authorization"]==story["authorization"],"story.json "+scenario+" first authorization")
                authorities[arm],granted[arm] = e["authorization"],at
            if op=="dispatch":
                key = e["authorization"]["id"]
                need(authorities[arm]==e["authorization"],"story.json dispatch authorization")
                need(e["request_id"] not in requests,"story.json "+scenario+" request_id reused")
                need(used.count(key)<get(key)["caps"]["attempts"],"story.json "+scenario+" authorization attempts")
                need(not any(granted[arm]<=x<=at for x in exposures),"story.json "+scenario+" exposure before dispatch")
                requests.add(e["request_id"])
                used.append(key)
                pending[e["request_id"]]=arm
                ends[arm]=at+timedelta(minutes=get(authorities[arm]["id"])["caps"]["minutes"])
                need(scenario!="events" or shown>=ends[arm],"story.json revision.shown publish_at")
            if op in ("done","fail"):
                need(pending.pop(e["request_id"],None)==arm,"story.json settlement request_id")
                if op=="done":
                    report = get(e["report"]["id"])
                    need(e["report"]==story["revision"]["result"][arm] and report["arm"]==arm,"story.json done report")
                    need((report["basis"],report["n"])==(("real_run",responses) if arm==spec["arms"][0]["id"] else
                         ("synthetic",None)),e["report"]["id"]+".json basis n")
            if op=="abandon":
                need(e.get("reason","").strip(),"story.json abandon reason")
            if op in ("preview","expose","peek"):
                need(at>=ends[arm],"story.json retry publish_at")
    for w in story["recovery"].values():
        times = [instant(e["at"]) for e in w["events"]]
        need(times==sorted(times),"story.json recovery time")
    proof=story["reveal_log"]
    need([e["op"] for e in proof]==["submitted","round_opened","set_unsealed","set_unsealed","acknowledged"]
         and all(e["by"]=="researcher" and instant(e["at"])<shown for e in proof)
         and [e["at"] for e in proof]==sorted(e["at"] for e in proof)
         and proof[-1]["at"]>story["exposures"][-1]["at"]
         and proof[-1]["eligibility_sha256"]==sha256(json.dumps(story["exposures"],sort_keys=True,
                    separators=(",",":")).encode()).hexdigest(),"story.json reveal_log proof")
    submitted = {(e["round"]["id"],e["seat"]) for e in proof if e["op"]=="submitted"}
    wanted = spec["reveal"]["required"]
    need(submitted=={(r["round"]["id"],seat) for r in wanted for seat in r["seats"]} and
         [e["round"] for e in proof if e["op"]=="round_opened"]==[r["round"] for r in wanted],
         "story.json reveal_log required seats round")
    normal = {"casefold":str.casefold,"trim":str.strip,"exact":str}[get("domain")["normalize"]]
    units = {normal(line.split(",")[0]) for line in FILES["formal.csv"].decode().splitlines()[1:]}
    need([e["set"] for e in proof if e["op"]=="set_unsealed"]==
         [s["set"] for s in get("sealed_sets")["sets"] if units & set(map(normal,s["items"]))],
         "story.json reveal_log sealed_sets")
    page = get("experiment")
    need(page["launch"]==spec["launch"] and page["received"]==spec["received"] and
         page["source"]==get("snapshot")["source"] and page["alignment"]["kind"]=="alignment_map" and
         [(r["source"],r["domain"],r["decision"]) for r in spec["pilot_overlap"]]==
         [(page["pilot"],page["domain"],page["decision"])],"experiment.json references differ from protocol.json")
    need(not any(get("source")[k] for k in ("batches","schemas","products","joins")),"source.json unregistered references")
    need(set(get("twins")["statuses"])=={"succeeded","failed"} and len(set(get("twins")["elapsed"]))==2,
         "twins.json statuses elapsed")
    need(design["planned_n"] is None and [f["kind"] for f in design["factors"]]==["manipulated","measured"]
         and all(len({x["id"] for x in f["levels"] if x["operation"]})==2 for f in design["factors"])
         and len({r["observation"] for r in design["predictions"]})==4,"design.json factorial")
    need(get("material")["tone"]["quote"] in get("material")["versions"][2]["text"],"material.json tone")
    need(get("pilot")["issue"]=="comprehension" and len({r["outcome_kind"] for r in get("alignment")["findings"]})==2,
         "pilot.json alignment")
    for key in ("launch","received"):
        need(all(sha256(FILES[k]).hexdigest()==v for k,v in get(key)["hashes"].items()),key+".json hashes")
    for key in ("domain_confirmed","overlap","recruit","pay"):
        need(get(key)["by"]=="researcher" and get(key)["reason"],key+".json decision")
    auth = get("authorization")
    need(auth["by"]=="researcher" and auth["purpose"]=="confirm" and auth["caps"]==spec["caps"] and
         auth["analysis"]==spec["arms"][0]["analysis"] and auth["snapshot"]==spec["data"]["snapshot"] and
         all(x["authorization"]==story["authorization"] for x in story["requests"]),"authorization.json binding")
    need(get("overlap")["target"]==spec["pilot_overlap"][0]["source"] and get("overlap")["value"] is True and
         get("domain_confirmed")["target"]==spec["pilot_overlap"][0]["domain"],"protocol.json pilot_overlap")
    need(get("recruit")["action"]=="recruit" and get("pay")["action"]=="pay" and
         all(get(k)["scope"]==STUDY["id"] and type(get(k)["amount_micros"]) is int and
             get(k)["amount_micros"]>=0 for k in ("pay","recruit")),"experiment.json decisions")
    need(get("power")["ratio"]["r"]==[1,2] and all(p["min_units"]>=10 for p in get("power").values()),"power.json minimum")
    need(get("trials")["deepen"]==[400,600] and get("trials")["short"]<400,"trials.json repetitions")
    twins = get("twins")
    need(len(twins["pairs"])==10 and all([x["direction"] for x in v["inputs"]]==[-1,1]
         for v in twins["pairs"].values()),"twins.json direction")
    keys = sorted(row[0] for row in list(csv.reader(io.StringIO(FILES["formal.csv"].decode())))[1:])
    def table_keys(name):
        return {r[0] for r in list(csv.reader(io.StringIO(FILES[name+".csv"].decode())))[1:]}
    need(all(table_keys(name)==set(keys) for name in ("failed","simulation","units","attrition")) and
         table_keys("assignment")==table_keys("received"),"units.csv population coverage")
    need({k.casefold() for k in keys}&{k.casefold() for k in get("pilot")["keys"]}=={"t02-2"},
         "pilot.json keys overlap")
    need(get("snapshot")["files"][0]["sha256"]==sha256(FILES["formal.csv"]).hexdigest() and
         get("snapshot")["files"][0]["size"]==len(FILES["formal.csv"]),"snapshot.json files")
    need(get("snapshot")["keys_sha256"]==sha256(json.dumps(keys,separators=(",",":")).encode()).hexdigest()
         and get("source")["items_sha256"]==sha256(FILES["formal.csv"]).hexdigest(),"snapshot.json keys")


def main():
    # Closed construction. Only executable sources are external inputs. Check them
    # and the whole existing source set before publishing even the first byte.
    for name,digest in SCRIPTS.items():
        if sha256((ROOT/name).read_bytes()).hexdigest()!=digest:
            sys.exit(name+" unreviewed synthetic script")
    FILES.clear()
    CATALOG.clear()
    material,d,a,b = design()
    plan,sim = simulations(a)
    answer = dict(synthetic=True,design=design_answer(),power=power(),population=population(material,d,a),
                  simulation=sim,visibility=visibility(),protocol=protocols(a,b,plan,sim))
    validate_sources()
    for name,raw in FILES.items():
        path = ROOT/name
        if path.exists() and path.read_bytes()!=raw:
            sys.exit(name+" source differs from synthetic construction")
    document("expected",answer)
    for name,raw in FILES.items():
        (ROOT/name).write_bytes(raw)
    print("PASS synthetic P12",len(FILES),"files")


if __name__ == "__main__":
    try:
        main()
    except (ValueError, KeyError, TypeError, IndexError) as exc:
        sys.exit("FAIL synthetic sources "+str(exc))
