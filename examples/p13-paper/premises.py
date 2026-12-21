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
    "pending":[dict(path="upstream.csv",role="input",source=dict(pending=dict(step="A",path="unit")))],
    "available":{"A":{"unit":"fresh","sample":"same"}},"inputs":{"upstream.csv":"input"},
    "missing_path":"missing",
    "changed":["moderator"],"studies":["north","south"],
    "locations":"table figure abstract theory result discussion talk".split(),
    "effects":[dict(seq=1,kind="approved"),dict(seq=2,kind="withdrawn")],
    "fork":{"north":True,"south":False},"actions":[["result","accept"],["abstract","discuss"]],
    "read":["dual","single","dual"],"cursor":"result",
    "files":{"input.csv":"input","measurement.json":"input","levers.json":"support"},
    "replacements":[["input.csv","measurement.json"],["input.csv"],["levers.json"]],
    "deps":{"A":{},"B":{"A":["unit"]},"C":{"A":["sample"]},"D":{"B":["table"]}},
    "changes":[["A",["unit"]],["A","all"]],"authorizations":{"A1":"own","A2":"another"},
    "selected":"A2","attempts":["failed","succeeded"],"report_term":"mean",
    "tables":["membership","unit","sample"],"tolerances":["0.001","0.0001"],
    "uses.hypothesis.element":{"relation":"body","moderator":"interaction"},
    "races.check_revoke":"commit recover check revoke rename".split(),
    "races.resume":"commit revoke recover check rename".split(),
    "races.lock":"lock snapshot commit recover unlock".split(),
    "races.committed_export":"commit check revoke recover rename".split(),
    "races.after":"commit recover check rename revoke".split(),
    "races.normal":"commit recover snapshot check rename".split(),
}

PAPER={
    "destinations":[["method",2],["result",0],["discussion",1]],
    "figure_pages":[4,5],"figure_anchor":"plot","caption":"fast","new_caption":"slow",
    "rejected":["rejected","page","caption","primary","export"],
    "revisit_on":["primary","caption","export"],"paragraphs":[[0,1,2],[3]],"manual_note":"此處需要對照",
    "roles.editor":"researcher","roles.helper":"assistant","home":"north","entries":["north","south"],
    "chapters":["method","result","discussion"],"handwritten":2,"margin":2,"counter":3,
    "note_anchor":1,"incoming_note":0,"base":1,"latest":2,"cut":68,"order":[1,0],
    "incoming.0.id":"L","incoming.1.id":"R","incoming.0.estimate":"0.25",
    "incoming.0.table":2,"source.table":1,"source.estimate":"0.20",
    "card.visible":"上升","card.claim":"有因果","card.supply":["sample","data"],
    "plans.move.2":[[0,1]],"plans.translation.2":[[0,0]],"plans.split.2":[],"plans.merge.2":[],
    "keys":["withdraw1/s/a/v1","withdraw1/s/b/v1","withdraw2/s/a/v1"],
    "edits":[[0,3,"修訂"],[2,5,"修訂"]],"text":"結果段仍待核對",
    "candidates":["修訂段仍待核對","改寫段仍待核對"],
}

EVIDENCE={
    "captions":[["figure-1","old"],["figure-2","new"]],
    "revision":[["v1","behaviour"],["v2","intention"]],
    "moderated":["trust","speed"],"handwritten":"相關的理論仍須驗證",
    "introductions":["intro","sample","model"],"candidate":"回覆促進意願",
    "sources.a":["supports",True,True,"full"],"sources.c":["partly_supports",True,True,"young"],
    "sources.d":["contradicts",True,True,"full"],"sources.e":["does_not_address",False,False,"full"],
    "sources.f":["supports",False,True,"full"],"sources.g":["supports",True,False,"full"],
    "groups":[["a"],["b"],["b","c"],["a","b"]],"invalid":["a","b","c"],
    "four":[["a"],["b"],[],[]],"three":[["a"],["b"],["d"]],
    "outcomes":["intention","behaviour"],"levels":["team","individual"],
    "mixed":{"n":"old","estimate":"new"},"versions":["old","new"],
    "sample":["全樣本","年輕組"],"discussion":"全樣本皆適用","screenshots":[False,True],
    "aliases":{"回覆":"speed","reply":"length"},"direction":"越高","variable":"回覆",
    "citations":["preprint","journal","replication"],"reuse":["literature","conclusion"],
    "strengths":["相關","促進"],"subgroup":"young","history":[["0.20","0.04"],["0.20","0.07"]],
    "chain":{"intro":["interaction"],"interaction":["old","new"],"new":["sample","model"]},
}

REVIEW={
    "hypothesis":"H1","locked":[],"declared":"done","trusted":[],
    "reviewers.0":{"option":"加入控制","target":"proposal","estimand":"conditional"},
    "reviewers.1":{"option":"避免過度控制","target":"step","estimand":"total"},
    "rights.home":["north","south"],"rights.levels":{"north":"full","south":"none"},
    "rights.sources":{"draft":["comparison"],"comparison":["north","south"]},
    "rights.states":["full","neutral","revoked"],"rights.content":"係數為正 0.21，屬相關",
    "export":["paper","figure","dependencies"],"redact":["account","quote","path","person"],
    "free":["已完成穩健檢驗","估計為 0.21","謝謝提問"],
}

NUMBERS={
    "from_unit":"sun","to_unit":"moon","digits":2,"rounding":["0.21","0.215","0.23"],
    "forms":["增加 1 個百分點","相對增加 5%","增加 1%","相對增加 1%"],
    "locator.comparison":{"table":"cells","key":"D","field":"estimate"},
    "cell":{"status":"not_estimable","reason":"missing lag","estimate":None},"denominator":0,
}

CHANGES={
    "figure.data":"old.csv","figure.script":"plot(rows)","figure.style":{"font":"A"},
    "figure.spec":{"variables":["score"],"units":"share","scale":"linear","direction":"+",
                   "groups":["a","b"],"range":[0,1],"title":"合成比較","note":"合成"},
    "edits.title":{"title":"比較"},"edits.unit":{"units":"percent"},"edits.font":{"font":"B"},
    "edits.coordinates":{"range":[0,2]},"edits.filter":{"script":"plot(rows[rows.group!='a'])"},
    "citation":[["p","original",1],["p","original",2]],
}


def graph(g):
    need(set(g["outputs"])=={"source1","source2"} and
         set(g["outputs"].values())=={g["input"]},"outputs two identical producers")
    for src,links in g["uses"].items():
        need(links,"uses."+src+" empty")
        for dst,m in links.items():
            if src=="element":
                name="interaction" if dst in ("condition","conclusion") else "body"
                need(m=={name:"a"},"uses.element."+dst+" mapping")
            elif src!="hypothesis" or dst!="element":
                need(m is None,"uses."+src+"."+dst+" unknown mapping")
    for k,_ in g["actions"]:
        need(k in g["locations"],"actions location reference")
    for rate in g["tolerances"]:
        need(number(rate)>0,"tolerance positive")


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
    need(l["ancestor"]==r["ancestor"]=="main" and l["first"]==new[1] and
         r["first"]==old[0].replace("相關","正相關") and r["estimate"]==p["source"]["estimate"]
         and same(r["table"],p["source"]["table"]),"incoming ancestor/first/table")
    events=p["decisions"]
    need([x[:2] for x in events]==[["A","accept"],["B","reject"],["A","withdraw"],["B","withdraw"],
                                  ["A","edit"],["A","edit"]],"decisions sequence")
    for event in events:
        item,action,bounds,value,keys=event
        need(same(bounds,[0,3] if item=="A" else [3,6]),"decisions span")
        need(keys==([] if action=="withdraw" else p["keys"][:1]),"settles key")
        need(value=="" if action in ("reject","withdraw") else bool(value),"decisions text")
    need(events[0][3]==p["candidates"][0][:2],"candidate A frozen")


def evidence(e,docs):
    need(e["sources"]["a"]==e["sources"]["b"] and
         same(e["sources"]["a"],e["sources"]["b"]),"sources.b independent same support")
    for x in e["assertions"]:
        need(span(e["sentence"],x["span"])==x["text"],"assertions span")
    need(e["sentence"]=="，".join(x["text"] for x in e["assertions"])+"。" and
         len(e["assertions"])==len(e["groups"]),"sentence coverage")
    for k,refs in e["cases"].items():
        unique(refs,"cases."+k)
        need(set(refs)<=e["sources"].keys(),"cases."+k+" reference")
    need(e["cases"]["secondary_partial"]==["f","c"] and e["cases"]["irrelevant"]==["e"]
         and e["cases"]["subgroup"]==["c","d"],"cases isolated support")
    for pair in e["works"]:
        unique(pair,"works")
        need(set(pair)<=set(e["citations"]),"works reference")
    unique(e["bound"],"bound")
    need(all(type(i) is int and 0<=i<len(e["mentions"]) for i in e["bound"]),"bound index")
    need(e["mentions"][:2]==["回覆越快意願越高","回覆與意願相關"] and
         all(re.fullmatch(r".+ 20%",x) for x in e["mentions"][2:]),"mentions version")


def review(r):
    times=list(map(utc,r["dates"]))
    need(sorted(set(times))==times and len(times)==len(r["versions"])==4 and
         utc(r["available"])==times[2],"dates order/result equality")
    a,b,c,d=r["versions"]
    need(a==["回覆","正","全部","急迫"] and b==a[:2]+["部分","信任"] and
         c==a[:3]+b[3:] and d==a,"versions combination/restoration")
    need(len(r["reviewers"])==2 and r["targets"]["step"]==r["targets"]["proposal"],"targets shared")
    need(r["confirmed"]==r["free"][2:],"confirmed researcher text")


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


# Top-level fields covered by relationships instead of a literal in TABLE.
RELATIONAL={
    "graph":"outputs input",
    "paper":"quotes actor decisions",
    "evidence":"assertions sentence cases works mentions bound",
    "numbers":"",
    "changes":"scripts",
    "review":"versions dates available targets confirmed",
}
COLLECTIONS={
    "graph":{"races":"check_revoke resume lock committed_export after normal",
             "uses":"ruleset coding south-coding measure south-measure south-run run table figure hypothesis element"},
    "paper":{"plans":"move split merge translation","roles":"editor helper"},
    "evidence":{"sources":"a b c d e f g",
                "cases":"secondary_partial irrelevant only_secondary unchecked supplement subgroup negative positive partial"},
    "changes":{"scripts":"py_note py_literal R_note R_literal do_note do_literal indent dynamic encoding sample",
               "edits":"title unit font coordinates filter"},
    "review":{"targets":"step proposal","rights":"home levels sources states content"},
}


def fields(obj,names,path):
    need(isinstance(obj,dict),path+" object")
    difference=obj.keys()^set(names)
    need(not difference,path+" required fields "+str(sorted(difference)))


def validate(name,obj,docs):
    file=name+".json"
    table,fn=TABLE[name]
    fields(obj,{k.split(".")[0] for k in table}|set(RELATIONAL[name].split()),file)
    for key,members in COLLECTIONS.get(name,{}).items():
        fields(obj[key],members.split(),file+"."+key)
    types(obj,file)
    fixed(obj,table,file)
    if fn:
        try:
            fn(obj,docs) if name in ("paper","evidence") else fn(obj)
        except (ValueError,IndexError,KeyError,TypeError,AttributeError) as exc:
            raise ValueError(file+" structure/relationship "+str(exc)) from exc
