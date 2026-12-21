"""Deterministic synthetic inputs and an independent, finite worked example."""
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
SCRIPTS = {"analyze.py":"9f8a922109bf1e7eb5532c895c1c6b89b28c993a563e19b08e755b5fea90f64e",
           "inflated.py":"c506d84838325e0192a0ec140c8913ee7685cca525a1dc9be408811f773bfe41"}


def document(name, body, kind=None, version=1):
    raw = (json.dumps(body,ensure_ascii=False,indent=2,allow_nan=False)+"\n").encode()
    FILES[name+".json"] = raw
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
        return dict(observation=name,item=item,column=name,expected=dict(warm=pair[0],skill=pair[1]))
    d = document("design",dict(target="intention",path=["speed","response","intention"],
        factors=[dict(node="speed",kind="manipulated",levels=["slow","fast"]),
                 dict(node="urgency",kind="measured",levels=["low","high"])],
        change=dict(node="urgency",kind="manipulated"),delete="fast-high",graph_n=240,planned_n=None,
        groups=dict(n=10,price_micros=10,fixed_micros=100,exclude="none",replace="none"),
        predictions=[obs("unique","warmth","+-"),obs("second","ability","-+"),
                     obs("shared","intention","++"),obs("unknown","trust",["+","unspecified"])],
        duplicate=dict(item="intention",column="intention_copy",source="shared"),
        discriminant="pass",order=["assign","present","check","trust","mediator","outcome","follow"],
        materials=[dict(version=i+1,text=text) for i,text in enumerate(
            ["您好。回覆需 5 天。","您好。回覆需 1 天。","快點！回覆需 1 天。"])],material=material))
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
                copy=dict(distinguishable=False,kind="undetermined"),correlation=dict(distinguishable=False),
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
        if name=="tight":
            result[name] = dict(feasible=False,minimum=650)
        else:
            reverse = 50 if name=="free" else q
            result[name] = dict(q=q,reverse=reverse,detectable=z*math.sqrt(v/reverse),cost=cost,
                                limited=name!="free",recruit=recruits,formula=raw,
                                method="needs_simulation" if raw<10/r else "normal")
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
        missing=[],decisions=[decision("recruit",0),decision("pay",240)],notice="系統不會執行",
        swap=[order[0],order[-1]],submitted_exclusion=order[0],imputation=dict(seed=23,draws=2),
        hashes={f:sha256(FILES[f]).hexdigest() for f in ("units.csv","assignment.csv")}))
    document("received",dict(launch=launch,protocol_version=1,
        hashes={f:sha256(FILES[f]).hexdigest() for f in ("received.csv","attrition.csv")}))
    document("pilot",dict(material=material,issue="comprehension",change="說明回覆日數",
             next_version=2,domain="person",batch="pilot",keys=["t02-2"],normalize="casefold",
             explore=["T03-1"],formal_batch="main",formal_domain="person",
             findings=[dict(outcome_kind=k,population="candidate",operation="speed",time="day1",
                       measure=m,estimand=e,supports=s) for k,m,e,s in
                       [("behaviour","click","association","點擊相關"),("intention","survey","effect","意願差")]]))
    table("independent","observe_unit y",[("C-"+k,i%5) for i,k in enumerate(units)])
    return dict(authorized_overlap="overlap",unaligned="unverified",n_assign=8,n_observe=24,itt=list(units),per_protocol=[k for k in units if units[k]!=order[0]],
                complete=[k for k in units if k!="T02-2"],imputed=["T02-2"],
                draws=[dict(observe_unit="T02-2",draw=n,value=7) for n in (1,2)],ignored=[order[0]],
                deviations=[order[0]],primary_received=False,swapped=False,contradiction=False,
                pilot="redo_material",pilot_lock=False,exploration="overlap",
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
    for n,threshold in [(360,"above"),(200,"below"),(320,"undecided")]:
        for _ in ("warm","skill"):
            cells.append(dict(valid=400,right=n,wrong=20,undecided=380-n,rate=n/400,
                              ci=interval(n,400),threshold=threshold))
    return plan,dict(cells=cells,seeds=[seed("x1",2),seed("x",12),seed("負",1)],results=stats,
         total="pass",mixed="fail",all_fails="invalid",short="inconclusive",uncovered="inconclusive",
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
                backfill=[[4,"finished",599],[4,"finished",601]])


def protocols(a,b,plan,sim):
    # Immutable simulated summaries for two distinct analyses, never run receipts.
    alt_plan = document("alt_plan",dict(json.loads(FILES["simulation.json"]),analysis=b),"simulation")
    def result(name,source,analysis,p):
        scenarios = []
        for k,row in sim["results"].items():
            rate = p if k=="zero" else row.get("rate")
            scenarios.append(dict(id=k,valid=row["valid"],verdict=row["verdict"],reps=row["executed"],
                                  power=rate,mc_se=math.sqrt(rate*(1-rate)/row["valid"]) if rate is not None else None))
        return document(name,dict(simulated=True,analysis=analysis,plan=source,scenarios=scenarios,verdict="pass"),
                        "simulation_result",0)
    main_result = result("simulation_result",plan,a,.05)
    alt_result = result("alt_result",alt_plan,b,.025)
    entries = FILES["formal.csv"].decode().splitlines()[1:]
    key_bytes = json.dumps(sorted(r.split(",")[0] for r in entries),separators=(",",":")).encode()
    snapshot = document("snapshot",dict(files=[dict(path="formal.csv",size=len(FILES["formal.csv"]),
        sha256=sha256(FILES["formal.csv"]).hexdigest())],keys_sha256=sha256(key_bytes).hexdigest()),version=0)

    def event(i,action,arm):
        return dict(action=action,arm=arm,at="2026-01-02T12:%02d:00Z"%i)
    def sequence(words):
        return [event(i,*w.split(".")) for i,w in enumerate(words.split())]
    def criterion(arm):
        return dict(id="k1" if arm=="main" else "k2",arm=arm,comparison="primary",kind="mechanical",
                    test=dict(metric="estimate",op=">=",value="1"),evidence="團隊差",would_change="收窄")
    def window(stage,started=False,receipt=False,live=False):
        return dict(state=stage,started=started,receipt=receipt,live=live)
    document("protocol",dict(study=STUDY,arms=[dict(id="main",analysis=a,simulation_result=main_result),
        dict(id="alt",analysis=b,simulation_result=alt_result)],data=dict(snapshot=snapshot,published_n=24),
        simulation=plan,stop_rule="one attempt",revision_criteria=[criterion("main"),criterion("alt")],
        snapshot="formal.csv",caps=dict(attempts=1,cost_micros=100,minutes=11),
        changes=dict(data="simulation.csv",code="inflated.py",caps=101,threshold="0",override="slow"),
        correction=dict(selected="main",used="alt",viewed_by=["person"],reason="合成錯用單尾版本"),
        rounds=dict(required="blind",submitted=["other"]),sealed=["T01-1"],
        actors=[dict(name=k,identity="person",window=i,label=label) for i,(k,label) in enumerate(
                [("observer","seen"),("alias","seen"),("alias","seen"),("alias","blind")])],
        events=sequence("authorize.main dispatch.main authorize.alt dispatch.alt done.main done.alt"),
        abandon=sequence("authorize.main dispatch.main abandon.alt done.main"),
        retry=sequence("authorize.main dispatch.main fail.main authorize.main dispatch.main done.main abandon.alt"),
        views=dict(A="formal.csv",B="formal.csv",C="independent.csv"),peek=dict(actor="observer",scope="result",via="A"),
        exposure=dict(source="reads.jsonl",seq=5,recorded_at="2026-01-02T11:59:00Z",
                      seen_at="2026-01-02T11:58:00Z",imported_at="2026-01-02T12:30:00Z"),
        revision=dict(locked="2026-01-02T12:00:00Z",shown="2026-01-02T12:12:00Z",
                      amended="2026-01-02T12:15:00Z",root="A",result=dict(main=2,alt=-2)),
        recovery=dict(reserve=window("reserved"),consume=window("consumed"),copy=window("consumed"),
                      receipt=window("consumed",True,True),live=window("consumed",True,False,True),
                      dead=window("consumed",True),unreadable=window("consumed",None)),
        requests=["first","first","second"],interrupt=["reserve","consume","copy","start"],
        operations=dict(copy_revoke=["copy","revoked","start"],status=["preview","expose","read_status"],
                        late_peek=["done","peek","acknowledge","reveal"]),
        candidate=dict(entry="baseline run",field="confirm"),external=dict(identity="person",keys=["T01-1"],outcome="y")))
    def state(phase,attempts):
        return dict(phase=phase,attempts=attempts)
    return dict(lock_allowed=True,preserved=True,sealed_reveal=False,active_held=True,forged_simulation=False,manual_order="after",clock_revision="order_unverified",
        cost_retry=False,analysis_swap=False,override=False,lock_edit=False,data=False,code=False,caps=False,
        status_peek=dict(retry="check_remaining",exposure="execution_status",estimate_visible=False),
        wrong_version="overlap",same_size=dict(started=False,reason="snapshot_changed",preflight=True),
        copy_revoke=dict(started=False,reason="revoked",preflight=True),double=1,hand_confirm=False,
        abandon=state("completed",1),retry=state("completed",2),stagger=state("completed",2),unrelated=False,
        mechanical=dict(main=True,alt=False),completed=dict(rerun=False,reveal=False,acknowledged=True),
        B="ready",C="new",manual="overlap",delayed="after",unknown="unverified",new_analysis="after",
        changed="criteria_added",original="criteria_met",both="both",peek="overlap",rename="overlap",
        window="overlap",reset="overlap",recovery={
            key:dict(state=status,charged=cost,reason=why) for key,status,cost,why in [
            ("reserve","released",0,"not_started"),("consume","released",0,"not_started"),
            ("copy","released",0,"not_started"),("receipt","settled",1,"receipt"),
            ("live","consumed",1,"running"),("dead","settled",1,"interrupted"),("unreadable","unknown",1,"unreadable")]})


def main():
    # Closed construction. Only executable sources are external inputs. Check them
    # and the whole existing source set before publishing even the first byte.
    for name,digest in SCRIPTS.items():
        if sha256((ROOT/name).read_bytes()).hexdigest()!=digest:
            sys.exit(name+" unreviewed synthetic script")
    material,d,a,b = design()
    plan,sim = simulations(a)
    answer = dict(synthetic=True,design=design_answer(),power=power(),population=population(material,d,a),
                  simulation=sim,visibility=visibility(),protocol=protocols(a,b,plan,sim))
    for name,raw in FILES.items():
        path = ROOT/name
        if path.exists() and path.read_bytes()!=raw:
            sys.exit(name+" source differs from synthetic construction")
    document("expected",answer)
    for name,raw in FILES.items():
        (ROOT/name).write_bytes(raw)
    print("PASS synthetic P12",len(FILES),"files")


if __name__ == "__main__":
    main()
