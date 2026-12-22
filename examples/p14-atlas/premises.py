"""Handwritten synthetic isolation conditions. No production functions import this table."""
from check import compare, digest, need, utc

# File, field -> fixed value, enum, reference or relationship.
FIXED = {
    "share":dict(studies=list("甲乙丙丁戊己"),at="2026-01-02T08:00:00Z",
                 requests=[["甲","req"],["乙","req"]],datasets=["may","june"],
                 labels={"甲":["problem","fixed"],"乙":["unknown"]},fragments=["title","text"],
                 forks=[["merge"],["split"]],
                 edits=dict(definition="all",ruleset="conditions labels scope",measure="items score language",
                            judgment_event="judgment",script="content",claim="note")),
    "atlas":dict(minimum=10,moderator=[],mapping=dict(first=[2,16]),
                 seeds=[0]*15+[1,2,3,4,5],platforms=[list(s) for s in ("xy","yz","uv","wt")],
                 review=["assistant:duplicate","researcher:different"],dispute=["platform"],
                 presets=[["cleaning","sample"],["mechanism","moderator"],["model","test"]],
                 incoming=["edge","high"],policies=["include","ask"],snapshot=[True,False],
                 layers=[True,False,False,False,False],selected=[1,4],
                 excluded=[16],forbidden=[15],locked=[17],
                 map_entries=[[s,["edge-exact","edge-near"]] for s in ("manual","assistant")]),
    "explore":dict(dimensions=list("abcdef"),budget=6,quotas=[3,2,1],seed=14,
                   locked=["aa"],dropped=["bb"],required=7,excess=[4,2,1],caps=[10,6,6],
                   first=["ab","ac","ad"],why=[["literature","offset"],["offset"],["weak"]],
                   planned=["ae","af"],discovery=dict(after="ad",priority="af",evidence="edge"),
                   override="B",setup=dict(lever="restore_record",selection=None),permissions=[True,False],
                   people=dict(researcher="researcher",Claude="seat",Codex="seat",agy="seat"),
                   report=["no effect","new batch"],
                   retry=[["first","begin"],["first","failed"],["first","begin"]],
                   ),
    "retro":dict(cut="2026-01-02T01:00:00Z",end="2026-01-02T08:00:00Z",heads=dict(raw=1,lab=1),
                 expensive=[100,10,False,"hypothetical"],
                 threshold=10,users=["p","q"],revision=["old","split","split-again"],exposure=["now"],
                 engine="assistant",sample_keys=[["one","two"],["one","insert","two"]],logs=[[1,2,3],[1,3]],
                 methods=[["draft",False],["draft",True]],models=[[2,3],[2,5]],
                 findings=[["record",True],["hypothetical",False],["later",True]],
                 forecasts=[["outcome",1,2],["mechanism",1,None],["alternative",1,0]],
                 sessions=[["A"],["B"],["A","B"]],sealed="2026-01-02T01:02:00Z"),
    "paper":dict(feelings=[[0,0],[1,1]],mechanisms=["effort","accuracy","confidence"],
                 follow="independent burden",confirmed=False,
                 seats=["Claude Code","Codex","agy"],needs={"total":["draft","check"]},
                 moved="check",synthesis=["total"],figures=[["other","plot"],["plot"]],
                 unit=["s","min"],work={"joint":[30,60],"split":[50,60]},common=60,
                 deadline="2026-08-01T12:00:00Z",change=30,goals=["speed","independence"],
                 placeholder="[待補]",
                 reopen=["2026-01-01T00:00:00Z","2026-07-01T00:00:00Z","old","current"],
                 restored="version A")
}

RELATIONS = dict(share="indexes objects grants adoptions borrows revisions probe version_events copies purpose batch phases targets refusal sweep",
                 atlas="session setting cells history targets combinations batches saved",
                 explore="baseline levers resources objects proposals actions caps_actions review readable record_seq challenge attention candidates",
                 retro="versions_data contrasts objects materials owners access model_step natural_fixed retained traces now natural sources then paths versions papers units",
                 paper="objects pair decisions rounds history arms structures destinations lost")


def arity(seq,n,path):
    need(type(seq) is list and len(seq)==n,path+" cardinality")


def share(d):
    compare(["version"],d["version_events"],"version_events")
    compare(["重新提交","等待","未填"],d["probe"],"probe")
    compare(dict(definition=dict(name="自行補救",include="重新提交",exclude="等待"),
                 ruleset=dict(conditions="重新提交",labels=["重送"],scope=["web"]),
                 measure=dict(items=["effort"],score=[2],language="en"),
                 judgment_event=dict(judgment="undetermined"),
                 script=dict(content="# synthetic local edit"),claim=dict(note="另計核查")),
            d["revisions"],"revisions")
    for i,phase in enumerate(d["phases"]):
        compare(["prepare revoke commit","prepare commit revoke recover","prepare commit revoke dispatch",
                 "prepare commit io_error recover"][i].split(),[r["op"] for r in phase],"phases")
    need(set(d["borrows"])==set(d["edits"]),"borrows six kinds")
    for g in d["grants"]:
        need(g["purposes"]=="合成複核" and g["expires_at"]=="2027-01-01T00:00:00Z","grants purposes expires_at")
    for s,rows in (("乙",[[1,0],[1,1]]),("戊",[[1,0],[0,1]])):
        compare(rows,d["adoptions"][s]["samples"],"adoptions."+s+" rerun")
    for s in "己丙":
        need(set(d["adoptions"][s])=={"authorized","approved"},"adoptions."+s+" no binding")


def atlas(d):
    compare([[i] for i in range(14)]+[[2,9],[2],[3],[4]],d["combinations"],"combinations target references")
    arity(d["targets"],14,"targets")
    attempts = {5:"running",6:"awaiting",7:"failed",8:"cancelled"}
    for i,row in enumerate(d["targets"]):
        path = "targets."+str(i)
        need(type(row) is dict and set(row)=={"results","attempts","missing","threshold"},path+" keys")
        compare([attempts[i]] if i in attempts else [],row["attempts"],path+".attempts")
        compare(["user"] if i==9 else [],row["missing"],path+".missing")
        compare(None if i==11 else 5,row["threshold"],path+".threshold")
        arity(row["results"],2 if i<2 else 0 if 5<=i<=10 else 1,path+".results")
        for j,interval in enumerate(row["results"]):
            arity(interval,3,path+".results")
            need(all(type(x) is int for x in interval) and interval[0]==1+int(i==0 and j==1),
                 path+".results estimand")
    compare([["r1","r2","r3"]]+[["r%d"%i] for i in range(4,11)],d["batches"],"batches V97")
    compare([dict(y="platform",group="edge",layers=["reviewed"],color="state",size="information"),
             dict(y="sample",group="high",layers=["mainline","confirmed"],color="state",size="runs")],
            d["saved"],"saved V99")
    compare([[("2026-01-01T" if i==0 else "2026-01-02T")+h+":00Z",v]
             for i,(h,v) in enumerate(zip(["23:00","01:00","02:10","03:00","04:00"],
                                            ["closed","trial","question","resolved","reopened"]))],
            d["history"],"history V102")


def explore(d):
    c=d["challenge"]
    need(c["falsifier"]=="equal duplicates" and c["window"]=="days" and c["edit"]==7,
         "challenge.falsifier window edit")
    compare(["2026-01-01T00:00:00Z","2026-01-02T00:00:00Z"],c["comments"],"challenge.comments")
    need(type(d["candidates"]) is dict and set(d["candidates"])==set("ABCD"),"candidates keys")
    for key,n in zip("ABCD",[0,1,3,9]):
        v = d["candidates"][key]
        arity(v,3,"candidates D")
        need(all(type(x) is int and x>=0 for x in v) and sum(v)==n,"candidates."+key+" V95 S")


def retro(d):
    need(all(type(row) is list and len(row)==5 and all(type(r) is dict and "id" in r for r in row[4])
             for row in d["sources"].values()),"sources structure")
    def ts(hour):
        return "2026-01-02T"+hour+":00Z"
    compare([str(i) for i in range(8)]+["near"]*2,d["units"],"units V104")
    compare({"base":["raw",1,ts("00:01"),ts("00:02"),[]],
             "comment":["raw",2,ts("04:00"),ts("00:01"),[]],
             "summary":["lab",2,ts("05:00"),None,["comment"]],
             "late":["lab",3,ts("08:00"),ts("00:30"),[]],
             "slow":["lab",1,ts("00:10"),ts("04:00"),[]]},{k:v[:4]+[[p["id"] for p in v[4]]] for k,v in d["sources"].items()},"sources V103")
    compare([[a,ts(h)] for a,h in zip(["judge","forecast","release"]*2,
                                        ["01:01","01:02","04:00","04:01","04:02","05:00"])],
            [[e["op"],e["at"]] for e in d["then"]],"then order")
    compare([["estimate",ts(h)] for h in ("01:00","05:00")],d["versions"],"versions")
    compare([["甲",1,"2025-12-01T00:00:00Z",False],["乙",1,"2026-07-02T01:00:00Z",False],
             ["丙",1,"2025-12-02T00:00:00Z",True],["丙",2,"2026-08-01T00:00:00Z",False],
             ["未知",1,None,False]],d["papers"],"papers V107")
    need(type(d["paths"]) is dict and set(d["paths"])=={"origin","then","now","natural","v104-merge","v104-split"},"paths")
    for arm in d["paths"]:
        compare(["change:14","sample","model","data","result"],[s["key"] for s in d["paths"][arm]],"paths."+arm)


def paper(d):
    compare([[0,0],[0,1],[1,0],[1,1]],d["arms"],"arms V110")
    compare({"merged":{"p1":["draft","check","total"]},"split":{"p1":["draft"],"p2":["check"]}},
            d["structures"],"structures V111")
    compare([dict(id="ext",kind="extension",core_question="time",overlap=["draft"],missing="check",
                  cost=8,due="2026-07-01T00:00:00Z"),
             dict(id="sep",kind="separate_study",core_question="motivation",overlap=["check"],missing="sample",
                  cost=13,due="2026-08-01T00:00:00Z")],[dict(o,overlap=[v["id"] for v in o["overlap"]]) for o in d["destinations"]],"destinations")
    need(digest(d["restored"])==d["lost"],"lost V294 identity")


def validate(name,d):
    need(type(d) is dict and set(d)==set(FIXED[name])|set(RELATIONS[name].split())|{"synthetic"},
         name+" declaration fields")
    need(d["synthetic"] is True,"synthetic")
    for path,value in FIXED[name].items():
        compare(value,d[path],path+" fixed")
    {"share":share,"atlas":atlas,"explore":explore,"retro":retro,"paper":paper}[name](d)


def design(out):
    a,x,r,p,s = (out[k] for k in ("atlas","explore","retro","paper","share"))
    compare([15,[3,2,1],[6,9]], [x["n"],x["allocation"],x["counts"]],"explore.json V93")
    compare([4294967296,3221225472,2147483648,1073741824],x["weights"],"explore.json V95 weights")
    need(sum(x["weights"])==10737418240 and x["percent"]==[40,30,20,10] and
         x["uniform"]==[25]*4 and x["ten"]==10,"explore.json V95 probabilities")
    need(a["intervals"][4]=="below","atlas.json targets.4 interval excludes zero below threshold")
    need(a["intervals"][11]=="unregistered","atlas.json targets.11 interval excludes zero unregistered")
    need(len(set(a["states"]))==11 and set(a["states"])<=set(a["cell"]) and
         a["cell"].count("mixed")>=2 and "protected" in a["cell"] and a["cell"].count("not_applicable")==2,
         "atlas.json states")
    need(a["repeat"]==[20,1,5] and a["threshold_round"]==8 and a["presets"]==3,"atlas.json V97")
    need(r["counts"]==[9,10] and r["evidence"][:2]==[10,10],"retro.json V104 V106")
    need(p["groups"]==4 and p["reviews"]==6 and p["absent"]==1,"paper.json V110 V111")
    need(s["requests"]==2 and s["targets"]==4 and s["private_equal"],"share.json twins")
