"""Synthetic P14 sources and worked answers. No reads from the checker or its outputs."""
import hashlib
import sys
sys.dont_write_bytecode = True
import itertools
import json
from pathlib import Path

ROOT = Path(__file__).resolve().parent


def sha(x):
    return hashlib.sha256(json.dumps(x, ensure_ascii=False, sort_keys=True,
                                     separators=(",",":")).encode()).hexdigest()


def make_share():
    objects = {}
    grants = []
    def add(study, kind, name, version, body):
        key = study+name+str(version)
        objects[key] = dict(study=study, kind=kind, id=name, version=version, content=body)
        return dict(study=study, kind=kind, id=name, version=version, sha256=sha(body))
    def grant(ref, to, uses, level="full", after="stop"):
        item = dict(select=dict(ref=ref),uses=uses.split(),level=level)
        grants.append(dict(items=[item], to=to, purposes="合成複核", after_revoke=after,
                           expires_at="2027-01-01T00:00:00Z", **{"from":ref["study"]}))
    old = add("甲","ruleset","R",1,{"steps":["keep","merge"]})
    new = add("甲","ruleset","R",2,{"steps":["keep","split"]})
    other = add("丙","definition","D",1,{"name":"未公開"})
    main = add("甲","claim","A",1,dict(title="更新",nested=other))
    second = add("乙","claim","B",1,dict(title="核對"))
    for to in "乙戊己":
        for ref in (old,new):
            grant(ref,to,"borrow run")
    grant(old,"丙","borrow")
    grant(main,"乙","see search borrow compare similar")
    grant(second,"甲","see search borrow compare similar")
    grant(other,"甲","compare","summary")
    grant(second,"戊","similar","excerpt")
    grant(main,"乙","see","summary","keep")
    adoption = {s:dict(approved=s!="丙",authorized=s in "乙戊") for s in "乙戊己丙"}
    for s,values in [("乙",[[1,0],[1,1]]),("戊",[[1,0],[0,1]])]:
        adoption[s]["samples"] = values
    types = ["definition","ruleset","measure","judgment_event","script","claim"]
    return dict(studies=list("甲乙丙丁戊己"), objects=objects, grants=grants, adoptions=adoption,
                at="2026-01-02T08:00:00Z", requests=[["甲","req"],["乙","req"]],
                phases=[["prepare","revoke","commit"],["prepare","commit","revoke","recover"],
                        ["prepare","commit","revoke","dispatch"],["prepare","commit","io_error","recover"]],
                forks=[["merge"],["split"]], datasets=["may","june"],
                samples=dict(definition={"name":"補救","include":"重試","exclude":"卸載"},
                             ruleset={"conditions":"重試","labels":["補救"],"scope":["app"]},
                             measure={"items":["費力"],"score":[1],"language":"zh","units":"point"},
                             judgment_event={"fragment":"必須重試","reason":"原路徑失效"},
                             script={"path":"estimate.py","input":"sample.json"},
                             claim={"text":"減少起草時間","conditions":"初稿","limits":"未計核查"}),
                revisions=dict(definition={"name":"自行補救","include":"重新提交","exclude":"等待"},
                               ruleset={"conditions":"重新提交","labels":["重送"],"scope":["web"]},
                               measure={"items":["effort"],"score":[2],"language":"en"},
                               judgment_event={"judgment":"undetermined"},
                               script={"content":"# synthetic local edit"},claim={"note":"另計核查"}),
                probe=["重新提交","等待","未填"],version_events=["version"],
                edits=dict(zip(types,["all","conditions labels scope","items score language",
                                      "judgment","content","note"])),
                labels={"甲":["problem","fixed"],"乙":["unknown"]},
                fragments=["title","text"], reason="stop")


def make_atlas():
    # Results use integer hundredths. No pre-registered threshold for the last example.
    series = [[[1,9,11],[2,8,10]],[[1,9,12],[1,-8,-3]],[[1,8,10]],
              [[1,-10,-7]],[[1,1,3]],[],[],[],[],[],[],[[1,11,12]],[[1,0,0]],[[1,8,9]]]
    trials = [[],[],[],[],[],["running"],["awaiting"],["failed"],["cancelled"],[],[],[],[],[]]
    targets = [dict(results=x, attempts=y, missing=["user"] if i==9 else [],
                    threshold=None if i==11 else 5) for i,(x,y) in enumerate(zip(series,trials))]
    return dict(targets=targets, combinations=[[i] for i in range(14)]+[[2,9],[2],[3],[4]],
                excluded=[16], forbidden=[15], locked=[17], cells=[[2,2+11,9],[14],[15],[17]],
                seeds=[0]*15+[1,2,3,4,5], platforms=[["x","y"],["y","z"],["u","v"],["w","t"]],
                batches=[["r"+str(i) for i in range(1,4)]]+[["r"+str(i)] for i in range(4,11)],
                minimum=10, mapping={"first":["near","exact"]}, moderator=[],
                review=["assistant:duplicate","researcher:different"], dispute=["platform"],
                presets=[["cleaning","sample"],["mechanism","moderator"],["model","test"]],
                saved=[dict(y="platform",group="edge",layers=["reviewed"],color="state",size="information"),
                       dict(y="sample",group="high",layers=["mainline","confirmed"],color="state",size="runs")],
                incoming=["edge","high"], policies=["include","ask"], snapshot=[True,False],
                history=[["2026-01-01T23:00:00Z","closed"],["2026-01-02T01:00:00Z","trial"],
                         ["2026-01-02T02:10:00Z","question"],["2026-01-02T03:00:00Z","resolved"],
                         ["2026-01-02T04:00:00Z","reopened"]], selected=[1,4],
                map_entries=[["manual",["edge-exact","edge-near"]],["assistant",["edge-exact","edge-near"]]],
                layers=[True,False,False,False,False])


def make_explore():
    return dict(dimensions=["a","b","c","d","e","f"], budget=6, quotas=[3,2,1],
                first=["ab","ac","ad"], why=[["literature","offset"],["offset"],["weak"]],
                planned=["ae","af"], discovery=dict(after="ad",priority="af",evidence="edge"),
                seed=14, candidates={"A":[0,0,0],"B":[1,0,0],"C":[1,1,1],"D":[2,3,4]},
                override="B", locked=["aa"], dropped=["bb"], excess=[4,2,1], required=7,
                caps=[10,6,6],retry=[["first",s] for s in ("begin","failed","begin")], actions=[["first","grant1"],["first","grant2"],["stop"],["second","grant2"]],
                people=dict(researcher="researcher",Claude="seat",Codex="seat",agy="seat"),
                attention=[["researcher","judgment","month"],["Claude","run","month"],
                           ["Codex","discussion","month"],["agy","filter","month"]],
                challenge=dict(window="days",falsifier="equal duplicates",test="compare rates",
                               comments=["2026-01-01T00:00:00Z","2026-01-02T00:00:00Z"],
                               release="2026-01-01T00:00:00Z",edit=7),
                permissions=[True,False], setup=["restore_record",False], report=["no effect","new batch"])


def make_retro():
    def ts(hour):
        return "2026-01-02T"+hour+":00Z"
    return dict(cut=ts("01:00"), end=ts("08:00"), heads={"raw":1,"lab":1},
                sources={"base":["raw",1,ts("00:01"),ts("00:02"),[]],
                         "comment":["raw",2,ts("04:00"),ts("00:01"),[]],
                         "summary":["lab",2,ts("05:00"),None,["comment"]],
                         "late":["lab",3,ts("08:00"),ts("00:30"),[]],
                         "slow":["lab",1,ts("00:10"),ts("04:00"),[]]},
                then=[["judge",ts("01:01")],["forecast",ts("01:02")],["release",ts("04:00")],
                      ["judge",ts("04:01")],["forecast",ts("04:02")],["release",ts("05:00")]],
                now=["judge","forecast","execute"], natural=["judge","raise","approve","receive"],
                need=["raw","comment"], owners={"comment":None,"other":"now"}, expensive=[100,10,False],
                units=[str(i) for i in range(8)]+["near","near"], threshold=10, users=["p","q"],
                revision=["old","split","split-again"], exposure=["now"], engine="assistant",
                paths={"origin":[["change","merge"],["sample","9"],["model","m"],["data","x"],["result","0"]],
                       "then":[["change","split"],["sample","10"],["model","m"],["data","x"],["result","0"]],
                       "now":[["change","split"],["sample","9"],["model","n"],["data","y"],["result","1"]],
                       "natural":[["change","split"],["sample","9"],["model","m"],["data","y"],["result","1"]]},
                sample_keys=[["one","two"],["one","insert","two"]], logs=[[1,2,3],[1,3]],
                versions=[["estimate",ts("01:00")],["estimate",ts("05:00")]],
                methods=[["draft",False],["draft",True]], models=[[2,3],[2,5]],
                findings=[["record",True],["hypothetical",False],["later",True]],
                papers=[["甲",1,"2025-12-01T00:00:00Z",False],["乙",1,"2026-07-02T01:00:00Z",False],
                        ["丙",1,"2025-12-02T00:00:00Z",True],["丙",2,"2026-08-01T00:00:00Z",False],
                        ["未知",1,None,False]],
                forecasts=[["outcome",1,2],["mechanism",1,None],["alternative",1,0]],
                sessions=[["A"],["B"],["A","B"]], sealed=ts("01:02"))


def make_paper():
    return dict(arms=list(itertools.product([0,1],repeat=2)), feelings=[[0,0],[1,1]],
                mechanisms=["effort","accuracy","confidence"], follow="independent burden",
                destinations=[dict(id="ext",kind="extension",core_question="time",overlap=["draft"],
                                   missing="check",cost=8,due="2026-07-01T00:00:00Z"),
                              dict(id="sep",kind="separate_study",core_question="motivation",overlap=["check"],
                                   missing="sample",cost=13,due="2026-08-01T00:00:00Z")],
                decisions=["ext","sep"], confirmed=False, seats=["Claude Code","Codex","agy"],
                initial=[[seat,kind,"2026-06-01T0%d:00:00Z"%i,"2026-06-01T08:00:00Z",
                          ["p1"] if kind=="merged" else ["p1","p2"]]
                         for i,(seat,kind) in enumerate(itertools.product(["Claude Code","Codex","agy"],["merged","split"]),1)],
                absent=["agy","split"],
                structures={"merged":{"p1":["draft","check","total"]},"split":{"p1":["draft"],"p2":["check"]}},
                needs={"total":["draft","check"]}, moved="check", synthesis=["total"],
                figures=[["other","plot"],["plot"]], unit=["s","min"],
                work={"joint":[30,60],"split":[50,60]}, common=60, deadline="2026-08-01T12:00:00Z",
                change=30, goals=["speed","independence"], reply=["Codex","total","draft","narrow"],
                reopen=["2026-01-01T00:00:00Z","2026-07-01T00:00:00Z","old","current"],
                restored="version A", lost=sha("version A"), placeholder="[待補]")


sys.path.insert(0, str(ROOT))
import scenes


def sources_for_examples():
    return dict(share=scenes.sharing(make_share()),atlas=scenes.maps(make_atlas()),
                explore=scenes.exploration(make_explore()),retro=scenes.replay(make_retro()),
                paper=scenes.writing(make_paper()))


def generate():
    if hashlib.sha256((ROOT/"estimate.py").read_bytes()).hexdigest() != "d169c1c1dda4223ed9f0d8ed10ac667081012a607e79d3c59f35e4ffba88fa6a":
        raise ValueError("estimate.py synthetic indicator source changed")
    sources = sources_for_examples()
    for doc in sources.values():
        doc["synthetic"] = True
    # Validate every in-memory source before publishing any file.
    for name, doc in sources.items():
        if sha(doc)!=SOURCE[name]:
            raise ValueError(name+".json synthetic source differs from approved worked example")
    sources["expected"] = answers(sources)
    encoded = {name:json.dumps(data, ensure_ascii=False, indent=2,allow_nan=False)+"\n"
               for name,data in sources.items()}
    for name,data in encoded.items():
        (ROOT/(name+".json")).write_text(data,encoding="utf8")

SOURCE = {'share': 'f08184fd1b1ae1b0a28252e9160b6b252828ef1aa44ffd1767bec346dccf4c5f', 'atlas': '9a4d607718c6ca0c817dfc1e58075e1cf592f2100609f690bc29a2834f1d71c9', 'explore': '82c1b1cac6742a1d1d6c3a2ad2406e79a1559be2ac6a445721fc30199ecea5ed', 'retro': '0a7aab192bb0fccf9a5106f04499c19ab51fb571ba9b322c45ef584ecda8e4d4', 'paper': '4e45e4219bfd902f2613adb0d583f62ac8cf9abfcc79f1b6a8c4fd628c7255af'}

def answers(sources):
    a=sources["atlas"]
    x=sources["explore"]
    r=sources["retro"]
    work=sources["paper"]["work"]
    weights=[(1<<32)*3//(3+sum(row)) for row in x["candidates"].values()]
    pool=set(itertools.combinations(x["dimensions"],2))
    def mean_difference(samples):
        left,right=samples
        return sum(left)*len(right)!=sum(right)*len(left)
    status={k:("changed" if mean_difference(entry["samples"]) else "unchanged")
            if "samples" in entry else "not_run" if entry["approved"] else "restricted"
            for k,entry in sources["share"]["adoptions"].items()}

    def target_result(row):
        events={e["op"]:e for e in row["events"]}
        if "result" not in events:
            return "not_run"
        def content(ref):
            obj=sources["share"]["objects"][ref["study"]+ref["id"]+str(ref["version"])]
            return obj["content"]
        receipt=content(events["result"]["receipt"])
        run=content(receipt["rerun"])
        if (receipt["target_id"]!=sha(row["target"])[:40] or run["target_id"]!=receipt["target_id"]
                or receipt["rerun"]!=events["rerun"]["run"]):
            raise ValueError("share.json targets result binding")
        return "changed" if mean_difference(run["samples"]) else "unchanged"

    # Synthetic worked solutions. Arithmetic in counts, discrete units and exact fractions.
    borrow = {}
    for kind, local, edit, stop in [
            ("definition","definition:parent","encode","no_auto"),
            ("ruleset","ruleset","apply","no_run"),
            ("measure","scale","units_language","no_measure"),
            ("judgment_event","borrowed_case","separate","disabled"),
            ("script","script_copy","preview","no_proposal"),
            ("claim","borrowed_claim","annotate","restricted")]:
        borrow[kind] = dict(copy=[local,True],edit=edit,stop=[stop,True])
    share = dict(retained_permissions=2,inadequate=1,probe_size=3,comparison=[True]*3,access_counts=dict(see=3,search=3,similar=4,borrow=16,run=6,export=0,cite=0,compare=6),
                 excerpt=True,checked=2,changed_labels=True,batch="ok", publications=[[0,None],[1,"撤回前已提交"],[0,"撤回前已提交"],[1,None]],
                 target_results=[target_result(row) for row in sources["share"]["targets"]],borrow=borrow,requests=2, owner=["甲","乙"],nested=False, visible=["乙"],
                 denied=[False]*3,similar=[True,False],after=["title"], fields=[2,1],
                 propagation=status,
                 stages={"己":"待授權"},summary="not_run", old_only=False,
                 effects=["void","published","committed","published"],dispatch=["blocked","blocked","blocked","allowed"], independent=True,
                 inherited=[True,False],targets=4,other_label="unknown", new_only=True,
                 private_equal=True, direct_equal=True, detail=["fields","ref"], hidden_count=False,
                 locks=["coding","share","access"], announcement=False)
    atlas = dict(no_threshold_zero_distance=[11],negative_gaps=[[hi+row["threshold"] for _,lo,hi in row["results"]]
                                  for row in a["targets"] if row["results"] and row["threshold"] is not None],
                 partial_states=[["supported","insufficient_data"]],sample_positive=1,threshold_gaps=[[lo-row["threshold"] for _,lo,hi in row["results"]]
                                   for row in a["targets"] if row["results"] and row["threshold"] is not None],
                 registered=13,mapped_cells=2,all_platforms=7,excluded_incoming=1,seed_only=5,snapshot_revoked=True,
                 intervals=["reached"]*4+["below"]+[None]*6+["unregistered","contains_zero","reached"],states="not_comparable conflicting supported not_supported unresolved running awaiting failed cancelled insufficient_data untried unresolved not_supported supported".split(),
                 partial=[1,2],
                 coverage=[8,16],progress=None, repeat=[len(a["seeds"]),1,len(set(a["seeds"][15:]))],overlap="1/2",threshold_round=8,
                 mapped=1,moderator="none",disputed=True,previous=True,judgments=["duplicate","different"],raw="r10",presets=3,
                 saved=["cleaning","platform","edge","state","information"],included=1,snapshot="restricted",
                 dynamic=["included","pending"],layers=["trial","pending","unknown","branch","unverified"],
                 isolated=True, hidden=True, entries=True,takeover=True,unchanged=True,
                 at_one=["closed","trial"], changes=["trial","question","resolved","reopened"],resume=True)
    atlas["combination_states"] = atlas["states"]+["mixed","not_applicable","not_applicable","protected"]
    atlas["cell"] = atlas["states"][:12]+["mixed","not_applicable","not_applicable","protected","mixed"]
    explore = dict(multiple_reasons=1,withheld=2,n=len(pool),allocation=[3,2,1],first=["ab","ac","ad"],changed=True,
                   adaptive=["af","ae"],order={k:["ab","ac","ad","af","ae","df"]
                                               for k in ("planned","dispatched","completed")},freedom="df",counts=[6,9],branch=True, retained=True,
                   weights=weights,percent=[w*100//sum(weights) for w in weights],uniform=[25]*4,
                   pool=True,draws=[[9832686616,5696495146,4834681464,4147880349],"DBCA"],
                   equal=[[3,1,0,0],"DBAC"],override=["D","B","B"],ten=10,reads=0,
                   excess=1,required=1,locked=True,dropped=True,cost="exploration_budget",unknown=4,remaining=[5,30,10],reserved_minutes=2,
                   registrations=7,spent=[6,36,12],available=[0,0,0],dispatch=["registered","occupied"]+["registered"]*6+["exploration_stopped"],
                   hits=[],preserved=[True,True],veto=True,setup_reason="先選一條記錄",stopped="exploration_stopped",setup="needs_setup",attempts=[1,2],
                   challenge_state="direct",challenge_next=None,remaining_days=6,challenge=True,untestable=False,attention=["confirmed","cannot_verify","already_seen"],
                   scope="cannot_verify",monthly=True,days=[0,1],authorized=[True,False],
                   back=True,modified=True,draft=True,report=True)
    retro = dict(unknown_steps={k:[] for k in r["paths"]},cut_pending=3,budget_left=90,missing_seq=[[],[2]],compared_until=[3,3],unread=1,versions_count=3,price_ok=True,scored=[False],fixed="matched",categories=["choice","choice","data"],exposed_now=True,start=["base"], at_one=["base"], late=[False,True],
                 then=[["comment","slow"],["summary"]],now=["base","comment","late","slow","summary"],
                 natural=[[],["comment"]],opening=False,foreign=False,expensive="awaiting_authorization",
                 saved=True,same_change=True,first=["sample","model","data"],counts=[len(r["units"])-1,len(r["units"])],
                 eligibility=[False,True], trace=["sample","method","result"], endings=[True,False],
                 original=True,revision=True,takeover=True,matched=["one","two"],gaps=["absent","missing"],
                 time_equal=True,human="human_change", hypothetical="unknown",
                 evidence=[10,10,False,True],method=True,model=[1,2],findings=[1,1,1],
                 initial=["甲","丙"],grouped=2,unknown=1,read_later=False,
                 verdicts=["supported","unanswered","refuted"],isolation=True,
                 modes=3,prediction_first=True,branch=True,remaining=True,protected=True)
    paper = dict(questions=2,evidence_gaps=1,critical_gap=20,unreturned=[["agy","split"]],groups=4, distinguish=False,retained=3,destinations=["extension","separate_study"],
                 costs=[8,13],waiting=True,defer=True,reviews=6,split_opinions=6,sealed=True,
                 reply=True,absent=1,unsupported=["total"],stale=True,changed=True,old=True,
                 figures=[2,1],units=["min","min"],leak=False,minutes=[sum(work["split"])+t for t in (0,sources["paper"]["change"])],
                 decide_by=["2026-08-01T10:10:00Z","2026-08-01T09:40:00Z"],
                 reuse=False,reopen=True,placeholder=True)
    paper["opinions"]=[]
    for i,log in enumerate(sources["paper"]["rounds"]):
        entries=[]
        opinions=[(row["seat"],ref) for row in log if row["op"]=="seal" for ref in row["opinions"]]
        for (seat,ref),claim in zip(opinions,["total","draft","check"]*3):
            entries.append(dict(opinion=ref,seat=seat,original=claim,history=["initial"],current=claim))
        # Claude Code answers the first opinion of Codex, the second seat.
        answer,=[row for row in log if row["op"]=="reply"]
        codex=next(ref for seat,ref in opinions if seat=="Codex")
        proof=sources["paper"]["objects"][codex["study"]+codex["id"]+str(codex["version"])]["content"]["evidence"]
        entries[0].update(current="draft",history=["initial","narrow"],revision="revision-"+str(i),
                          reply=dict(id=answer["id"],on=codex,evidence=proof,pair=sources["paper"]["pair"],
                                     structure=answer["structure"]))
        paper["opinions"].append(entries)
    return dict(share=share,atlas=atlas,explore=explore,retro=retro,paper=paper)


if __name__ == "__main__":
    generate()
