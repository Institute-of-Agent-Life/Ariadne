"""Hand-written scenario preconditions. Never imported by the authoring program."""
import re
from claims import utc, number
from revision import span, need


def same(a,b):
    if type(a)!=type(b):
        return False
    if isinstance(a,list):
        return len(a)==len(b) and all(same(x,y) for x,y in zip(a,b))
    if isinstance(a,dict):
        return a.keys()==b.keys() and all(same(a[k],b[k]) for k in a)
    return a==b


def types(v,path):
    if isinstance(v,dict):
        for k,x in v.items():
            need(k.strip(),path+" key")
            types(x,path+"."+k)
    elif isinstance(v,list):
        for i,x in enumerate(v):
            types(x,path+"."+str(i))
    elif v is not None:
        need(type(v) in (str,int,bool) and (type(v)!=str or v.strip() or ".decisions." in path),path+" type/nonempty")


def at(data,path):
    for p in path.split("."):
        data=data[int(p)] if isinstance(data,list) else data[p]
    return data


def fixed(doc,table,file):
    for path,want in table.items():
        try:
            valid=same(at(doc,path),want)
        except (IndexError,KeyError,ValueError,TypeError):
            valid=False
        need(valid,file+"."+path+" fixed scenario")


def unique(seq,field):
    need(type(seq)==list and seq and len(set(seq))==len(seq),field+" unique/nonempty")


GRAPH={
    "pending.0.source.pending":{"step":"A","path":"unit"},"inputs":{"upstream.csv":"input"},
    "missing_path":"missing","changed":["moderator"],"studies":["north","south"],
    "locations":"table figure abstract theory result discussion talk".split(),
    "files":{"input.csv":"input","measurement.json":"input","levers.json":"support"},
    "replacements":[["input.csv","measurement.json"],["input.csv"],["levers.json"]],
    "plan.deps":{"A":{},"B":{"A":["unit"]},"C":{"A":["sample"]},"D":{"B":["table"]}},
    "uses.hypothesis.element.map":{"relation":"body","moderator":"interaction"},
    "plan.grants.0.bound":{"rerun":"upgrade","step":"A","gen":1},
    "plan.grants.1.bound":None,"plan.grants.2.bound":None,
    "plan.grants.3.bound":{"rerun":"upgrade","step":"A","gen":2},
    "plan.root":"A","preview.term":"mean","effects.0.kind":"approved","effects.1.kind":"withdrawn",
    "reading.0.action":"accept","reading.1.action":"discuss",
    # What each scenario must contain, stated here and not read back from its events.
    **{"races."+k+".required":v.split() for k,v in {
        "before":"export paper rights","check_revoke":"export paper rights","resume":"export paper rights",
        "repeat":"export paper rights","lock":"lookup paper","committed_export":"export paper rights",
        "wait":"export paper rights wait","after":"export paper rights","normal":"export lookup paper"}.items()},
}
# The manuscript all seven mentions quote, and the cell each one is bound to.
MANUSCRIPT={"id":"paper/mentions","kind":"document","version":1,"study":{"id":"north","synthetic":True}}
PLACEMENTS=[None]+[{"table":"cells","key":"A","field":"estimate"}]*6
PAPER={
    "destinations":[["method",2],["result",0],["discussion",1]],
    "figure_pages":[4,5],"figure_anchor":"plot","caption":"fast","new_caption":"slow",
    "rejected":["rejected","page","caption","primary","export"],
    "revisit_on":["primary","caption","export"],"paragraphs":[[0,1,2],[3]],
    "roles.editor":"researcher","roles.helper":"assistant","home":"north","entries":["north","south"],
    "chapters":["method","result","discussion"],"handwritten":2,"margin":2,"counter":3,
    "incoming_note.sentence_id":0,"original_note.sentence_id":1,"base.version":1,"latest":2,"cut":68,"order":[1,0],
    "incoming.0.id":"paper/body@L","incoming.1.id":"paper/body@R","incoming.0.estimate":"0.25",
    "incoming.0.table":2,"source.table":1,"source.estimate":"0.20",
    "card.visible":"上升","card.claim":"有因果","card.supply":["sample","data"],
    "plans.move.2":[[0,1]],"plans.translation.2":[[0,0]],"plans.split.2":[],"plans.merge.2":[],
    "keys":["withdraw1/s/a/v1","withdraw1/s/b/v1","withdraw2/s/a/v1"],
    "edits":[[0,3,"修訂"],[2,5,"修訂"]],"text":"結果段仍待核對",
    "candidates.0.pieces.0.span":[0,3],"candidates.0.pieces.1.span":[3,7],
    "candidates.1.pieces.0.span":[0,3],"candidates.1.pieces.1.span":[3,7],
    "candidates.0.pieces.0.text":"修訂段","candidates.0.pieces.1.text":"已核對",
    "candidates.1.pieces.0.text":"改寫段","candidates.1.pieces.1.text":"待補充",
}

EVIDENCE={
    "captions":[["figure-1","old"],["figure-2","new"]],
    "revision":[["v1","behaviour"],["v2","intention"]],
    "handwritten":"相關的理論仍須驗證",
    "introductions":["intro","sample","model"],"candidate":"回覆促進意願",
    "invalid":["a","b","c"],"levels":["team","individual"],
    "mixed":{"n":"old","estimate":"new"},"versions":["old","new"],
    "sample":["全樣本","年輕組"],"discussion":"全樣本皆適用","screenshots":[False,True],
    "aliases":{"回覆":"speed","reply":"length"},"direction":"越高","variable":"回覆",
    "citations":["preprint","journal","replication"],"reuse":["literature","conclusion"],
    "strengths":["相關","促進"],"subgroup":"young","history":[["0.20","0.04"],["0.20","0.07"]],
    "chain":{"intro":["interaction"],"interaction":["old","new"],"new":["sample","model"]},
}

REVIEW={
    "hypothesis":"H1","locked":[],"declared":"done","trusted":[],
    "reviewers.0":{"option":"加入控制","check":"left","estimand":"conditional"},
    "reviewers.1":{"option":"避免過度控制","check":"right","estimand":"total"},
    "rights.home":["north","south"],"rights.levels":{"north":"full","south":"none"},
    "rights.sources":{"draft":["comparison"],"comparison":["north","south"]},
    "rights.states":["full","neutral","revoked"],"rights.content":"係數為正 0.21，屬相關",
    "export":["paper","figure","dependencies"],"redact":["account","quote","path","person"],
    "free":["已完成穩健檢驗","估計為 0.21","謝謝提問"],
}

NUMBERS={"from_unit":"sun","to_unit":"moon","digits":2,"denominator":0,
         "cell.locator.comparison":{"table":"cells","key":"D","field":"estimate"}}
CHANGES={
    "figure.data.path":"plot.csv","figure.script":"plot(rows)","figure.style":{"font":"A"},
    "figure.spec":{"variables":["score"],"units":"share","scale":"linear","direction":"+",
                   "groups":["a","b"],"range":[0,1],"title":"合成比較","note":"合成"},
    "edits.title":{"title":"比較"},"edits.unit":{"units":"percent"},"edits.font":{"font":"B"},
    "edits.coordinates":{"range":[0,2]},"edits.filter":{"script":"plot(rows[rows.group!='a'])"},
    "citation":[["p","original",1],["p","original",2]],
}


def graph(g):
    need(len(g["grants"])==2 and len(g["effects"])==2,"grants/effects studies")
    need(g["input"] and list(g["outputs"].values())==[g["input"]]*2,"outputs same bytes")
    need([x["op"] for x in g["reading"]]==["decide","decide","dual","single","switch","dual"],"reading modes")
    plan=g["plan"]
    need([x["op"] for x in plan["events"]]==["receipt","receipt","reselect"],"plan.events")
    need(plan["events"][-1]["run"]==plan["receipts"][1]["run"],"plan.events selected")
    need([(x["estimate_abs"],x["se_abs"]) for x in g["comparisons"]]==
         [(s,s) for s in ("0.001","0.0001")],"comparisons tolerance pair")
    need(len(g["locations"])==len(set(g["locations"]))==7,"locations seven")
    need(g["nodes"]["figure"]["kind"]=="figure","nodes.figure.kind")
    need(set(plan["trusted"])=={x["run"] for x in plan["receipts"]},"plan.trusted coverage")
    for name in ("background","method","summary"):
        need(g["uses"]["element"][name]["map"]=={"body":"a"},"uses.element."+name+" body mapping")
    need(len(g["comparisons"])==2,"comparisons pair")


def paper(p,docs):
    need(p["roles"].get(p["actor"])=="researcher","actor research permission")
    quotes=p["quotes"]
    need([q["text"] for q in quotes]==["快覆提升溫暖","溫暖促實際錄用率","中介成立","急迫時更強"],
         "quotes four assertions")
    for q in quotes:
        need(span(docs[0],q["span"])==q["text"],"quotes span")
    plans=p["plans"]
    old,new,_=plans["move"]
    need(len(old)==4 and "".join(old[:3])==docs[1] and old[3]==docs[2] and
         p["source"]["first"]==old[0],"plans.move source")
    need(new==[old[2],old[0].replace("相關","不相關"),old[1]],"plans.move negation")
    (long,line),pieces,_=plans["split"]
    need(line==old[0] and len(long)==80 and pieces==[long[68:],line,long[:68]] and
         plans["merge"][:2]==[[pieces[2],pieces[0]],[long]],"plans.split 85/15 inverse merge")
    need(plans["translation"][:2]==[[old[2]],["Other explanations remain possible."]],"translation anchor")
    l,r=p["incoming"]
    need(l["ancestor"]==r["ancestor"]==p["base"] and l["first"]==new[1] and
         r["first"]==old[0].replace("相關","正相關") and r["estimate"]==p["source"]["estimate"]
         and same(r["table"],p["source"]["table"]),"incoming ancestor/first/table")
    need(all(x["version"]==1 for x in p["incoming"]),"incoming initial versions")
    events=p["decisions"]
    need([(r["item"],r["spans"][0]["action"]) for r in events]==
         [("A","accept"),("B","accept"),("A","withdraw"),("B","withdraw"),("A","edit"),("A","edit")],
         "decisions sequence")
    for row in events:
        part,=row["spans"]
        need(part["span"]==([0,3] if row["item"]=="A" else [3,7]),"decisions span")
        need(part["settles"]==([] if part["action"]=="withdraw" else p["keys"][:1]),"decisions settles")
    need(events[0]["spans"][0]["text"]==p["candidates"][0]["pieces"][0]["text"],"candidate A frozen")
    need([x["base_version"] for x in p["writes"]]==[1,1,2],"writes conflict and retry")


def evidence(e,docs):
    for key,v in e["sources"].items():
        need(e["claims"][key]==[key,v["scope"]],"sources."+key+".scope claims declared population")
        need(v["ref"]["id"]==key and v["ref"]["version"]==1 and v["ref"]["study"]["id"]=="north",
             "sources."+key+" claim identity")
        need(v["scope"]==("young" if key=="c" else "full") and v["primary"]==(key not in "ef")
             and v["reviewed"]==(key not in "eg"),"sources."+key+" individual evidence")
    for k,groups in {"assertions":[["a"],["b"],["b","c"],["a","b"]],
                     "four":[["a"],["b"],[],[]],"three":[["a"],["b"],["d"]]}.items():
        need(all(row["wording"]["scope"]=="full" for row in e[k]),k+" scope")
        need([row["evidence"] for row in e[k]]==[[e["sources"][x] for x in group] for group in groups],
             k+" evidence per assertion")
    need(e["three"][1]["word_span"]==e["four"][1]["word_span"],"three word_span same phrase")
    need(e["sentence"]=="，".join(x["text"] for x in e["assertions"])+"。","sentence coverage")
    need(e["cases"]==dict(secondary_partial=["f","c"],irrelevant=["e"],only_secondary=["f"],unchecked=["g"],
         supplement=["a","d"],subgroup=["c","d"],negative=["d"],positive=["a"],partial=["c"]),"cases support")
    need(e["document"]==["回覆越快意願越高","回覆與意願相關","回覆 20%","正文 20%","圖說 20%","演講 20%","表 20%"],
         "document seven mentions")
    need(e["works"]==[["preprint","journal"],["journal","replication"]],"works common data")


def placements(e,g):
    """Each mention against the fixed design, not against the registration stored beside it."""
    ref=next(x["ref"] for x in g["comparisons"] if x["estimate_abs"]=="0.001")
    need(len(e["mentions"])==len(PLACEMENTS),"evidence.json.mentions fixed count")
    for i,(row,cell) in enumerate(zip(e["mentions"],PLACEMENTS)):
        path="evidence.json.mentions."+str(i)
        need(all(same(row["document"][k],v) for k,v in MANUSCRIPT.items()),path+".document fixed manuscript")
        need(same(row["result"],cell and dict(ref=ref,locator=dict(comparison=cell))),path+".result fixed placement")


def review(r):
    need(r["fields"]==r["redact"],"fields redact coverage")
    for i,item in enumerate(r["rights"]["uses"]):
        ref=item["ref"]
        need(ref["kind"]=="claim" and ref["version"]==1 and ref["id"]=="source-"+str(i),"rights.uses identity")
    times=list(map(utc,r["dates"]))
    need(sorted(set(times))==times and len(times)==len(r["versions"])==4 and
         utc(r["available"])==times[2],"dates order/result equality")
    a,b,c,d=r["versions"]
    need(a==["回覆","正","全部","急迫"] and b==a[:2]+["部分","信任"] and
         c==a[:3]+b[3:] and d==a,"versions combination/restoration")
    need(len(r["reviewers"])==2 and len(r["planned_checks"])==2,"targets shared")
    need(r["confirmed"]==[sha(r["free"][2].encode())],"confirmed researcher text")


def scripts(c):
    for k,(lang,a,b) in c["scripts"].items():
        need(lang in ("py","R","do") and a!=b,"scripts."+k+" language/change")
        if "_" in k:
            need(k.startswith(lang+"_"),"scripts."+k+" language")
        else:
            need(lang=="py","scripts."+k+" Python")
        if k.endswith("_note"):
            need(a.endswith(" old") and b==a[:-3]+"new","scripts."+k+" comment")
        elif k.endswith("_literal"):
            need(b==a.replace("//" if lang=="do" else "#","!"),"scripts."+k+" string")
        else:
            need({"indent":a.replace("\n y","\ny"),"dynamic":a+" # note",
                  "encoding":a.replace("utf-8","latin-1"),"sample":a.replace(">0",">1")}[k]==b,
                 "scripts."+k+" isolated change")


TABLE={"graph":(GRAPH,graph),"paper":(PAPER,paper),"review":(REVIEW,review),
       "evidence":(EVIDENCE,evidence),"numbers":(NUMBERS,None),"changes":(CHANGES,scripts)}


from records import sha

SETS={"graph.races":"before check_revoke resume repeat lock committed_export wait after normal",
      "graph.uses":"ruleset coding south-coding measure south-measure south-run run table figure hypothesis element aside",
      "paper.plans":"move split merge translation","evidence.sources":"a b c d e f g",
      "changes.scripts":"py_note py_literal R_note R_literal do_note do_literal indent dynamic encoding sample"}


def validate(name,obj,docs):
    file=name+".json"
    for k,v in SETS.items():
        group,key=k.split(".")
        if group==name:
            need(set(obj[key])==set(v.split()),file+"."+key+" design keys")
    table,fn=TABLE[name]
    fixed(obj,table,file)
    if fn:
        try:
            fn(obj,docs) if name in ("paper","evidence") else fn(obj)
        except (ValueError,IndexError,KeyError,TypeError,AttributeError) as exc:
            raise ValueError(file+" scenario "+str(exc)) from exc


def measurements(root,old,new):
    from records import read
    for i,(k,values) in enumerate((("old",old),("new",new)),1):
        folder=root/k
        units=dict(sun=20,moon=21,pine=15)
        if i==2:
            units["lake"]=30
        need({x:v*100 for x,v in values.items()}==units,k+".csv cohort")
        rule=read(folder/"coding.json")["layers"][0]["sources"][0]["ruleset"]
        need(rule["id"]=="reply" and rule["version"]==1,k+"/coding.json.layers.0.sources.0.ruleset identity")
        need(read(folder/"receipt.json")["run"]=="labels-"+sha((folder/"labels.json").read_bytes())[:16],
             k+"/receipt.json.run coding identity")
        for field,r in read(folder/"version.json").items():
            if field not in ("schema","score"):
                need(r["id"]=="reply" and r["version"]==(i if field in ("coding","dataset") else 1),
                     k+"/version.json."+field+" component")
        need(read(folder/"measurement.json")["measurement"]["version"]==i,k+"/measurement.json.measurement.version")
