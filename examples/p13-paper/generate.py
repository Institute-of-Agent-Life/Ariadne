"""Synthetic P13 authoring program. No checker imports or mutable answers."""
import csv
from decimal import Decimal
import hashlib
from io import BytesIO
import json
from pathlib import Path
import re
from xml.sax.saxutils import escape
from zipfile import ZipFile, ZipInfo, ZIP_STORED

ROOT = Path(__file__).resolve().parent
FILES = {}
STUDY = dict(id="north",synthetic=True)


def sha(data):
    return hashlib.sha256(data).hexdigest()


def put(path, obj):
    raw = obj if isinstance(obj,bytes) else (json.dumps(obj,ensure_ascii=False,indent=2)+"\n").encode()
    FILES[path] = raw
    return sha(raw)


def measurements():
    result = {}
    for i, name in enumerate(("old","new"),1):
        path = ROOT/(name+".csv")
        with path.open(newline="") as f:
            header,*rows = csv.reader(f)
        if header!="unit numerator denominator undetermined score measurement".split() or not rows:
            raise ValueError(path.name+" columns")
        panel = {}
        for r in rows:
            if (len(r)!=6 or not re.fullmatch("[a-z]+",r[0]) or r[0] in panel or
                any(not re.fullmatch("[0-9]+",s) for s in r[1:4]) or int(r[2])<=0 or r[3]!="0"
                or not re.fullmatch(r"0\.\d{2}",r[4]) or Decimal(r[4])*int(r[2])!=int(r[1])
                or r[5]!=f"reply@{i}"):
                raise ValueError(path.name+" score or unit")
            panel[r[0]]=int(r[1])
        wanted = dict(sun=20,moon=21,pine=15)
        if i==2:
            wanted.update(lake=30)
        if panel!=wanted or any(r[2]!="100" for r in rows):
            raise ValueError(path.name+" synthetic cohort")
        def ref(kind,body,version=1):
            digest = put(f"{name}/{kind}.json",body)
            return dict(study=STUDY,kind=kind,id="reply",version=version,sha256=digest)
        dataset = ref("dataset",dict(units=list(panel)),i)
        definition = ref("definition",dict(label="fast"))
        rule = ref("ruleset",dict(steps=["fast"]))
        labels = put(name+"/labels.json",panel)
        coding = ref("coding",dict(dataset=dataset,layers=[dict(definition=definition,
                     sources=[dict(ruleset=rule,run="synthetic-labels",output_sha256=labels)],
                     label_map=None,labels_sha256=labels)]),i)
        measure = ref("measurement",dict(schema="ariadne.measurement/v1",dataset=dataset,
                      definition=definition,coding=coding,identity=ref("identity",dict(unit="record")),
                      window=ref("window",dict(month="2026-01")),
                      denominator=ref("denominator",dict(unit="record",filter="all",threshold=1)),
                      undetermined_policy=ref("undetermined_policy",dict(kind="exclude_both",constraints=[])),
                      score=dict(direction="+",weights={},aggregate="share",missing="exclude")),i)
        FILES[name+"/version.json"]=FILES.pop(name+"/measurement.json")
        put(name+"/measurement.json",dict(study=STUDY,measurement=measure,csv_sha256=sha(path.read_bytes())))
        result[name]=dict(n=len(panel),mean=sum(panel.values())/(100*len(panel)))
    return result


def documents(lines,note):
    md="\n\n".join(lines)+"[^1]\n\n[^1]: "+note+"\n"
    tex="\n\n".join(lines)+r"\footnote{"+note+"}\n"
    put("paper.md",md.encode())
    put("paper.tex",tex.encode())
    ns="http://schemas.openxmlformats.org/wordprocessingml/2006/main"
    rel="http://schemas.openxmlformats.org/officeDocument/2006/relationships/"
    def relationship(kind,target):
        return ('<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">'
                f'<Relationship Id="rId1" Type="{rel}{kind}" Target="{target}"/></Relationships>')
    def run(s):
        return "<w:r><w:t>"+escape(s)+"</w:t></w:r>"
    paragraphs=["<w:p>"+run(x[:2])+run(x[2:])+"</w:p>" for x in lines]
    paragraphs[-1]=paragraphs[-1][:-6]+'<w:r><w:footnoteReference w:id="1"/></w:r></w:p>'
    files={"[Content_Types].xml":'<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types">'
           '<Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/>'
           '<Override PartName="/word/document.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml"/>'
           '<Override PartName="/word/footnotes.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.footnotes+xml"/></Types>',
           "_rels/.rels":relationship("officeDocument","word/document.xml"),
           "word/_rels/document.xml.rels":relationship("footnotes","footnotes.xml"),
           "word/document.xml":f'<w:document xmlns:w="{ns}"><w:body>'+"".join(paragraphs)+"</w:body></w:document>",
           "word/footnotes.xml":f'<w:footnotes xmlns:w="{ns}"><w:footnote w:id="1"><w:p><w:r><w:footnoteRef/></w:r>'+run(note)+"</w:p></w:footnote></w:footnotes>"}
    buf=BytesIO()
    with ZipFile(buf,"w",ZIP_STORED) as doc:
        for k,v in files.items():
            doc.writestr(ZipInfo(k,(2000,1,1,0,0,0)),v.encode())
    put("paper.docx",buf.getvalue())


def dependencies(ans):
    places="table figure abstract theory result discussion talk".split()
    body=["background","method","summary"]
    moderators=["condition","conclusion"]
    uses={
        "ruleset":{"coding":None,"south-coding":None},
        "coding":{"measure":None},"south-coding":{"south-measure":None},
        "measure":{"run":None},"south-measure":{"south-run":None},
        "south-run":{"talk":None},"run":{"table":None,"figure":None,"hypothesis":None},
        "table":{"result":None},"figure":{"abstract":None,"discussion":None},
        "hypothesis":{"element":{"relation":"body","moderator":"interaction"},"theory":None},
        "element":{k:{"body" if k in body else "interaction":"a"} for k in body+moderators}}
    graph=dict(uses=uses,changed=["moderator"],locations=places,
               outputs={"source1":"a,b\n1,2\n","source2":"a,b\n1,2\n"},input="a,b\n1,2\n",
               effects=[dict(seq=1,kind="approved"),dict(seq=2,kind="withdrawn")],
               studies=["north","south"],fork={"north":True,"south":False},
               actions=[["result","accept"],["abstract","discuss"]],
               read=["dual","single","dual"],cursor="result")
    # Compute reachability by closing a relation, separately for each source.
    def closure(src):
        s=set()
        while True:
            more={x for y in s|{src} for x in uses.get(y,{})}-s
            if not more:
                return s
            s.update(more)
    active=[k for k in uses["element"] if "interaction" in uses["element"][k]]
    impacted=active+["element","theory"]
    ans["impact"]=dict(sentences=sorted(active),review=sorted(impacted),unknown=["theory"],unaffected=sorted(body),
        shared_basis=sorted(closure("run")-closure("hypothesis")-{"hypothesis"}),
        paths={x:[["hypothesis"]+(["element"] if x in active else [])+[x]] for x in impacted},
        withdraw=sorted(closure("ruleset")),places=sorted(closure("ruleset")&set(places)),
        producer="maybe_stale" if list(graph["outputs"].values()).count(graph["input"])>1 else "certain")
    ans["T08"]=dict(forks=[k for k,v in graph["fork"].items() if v],
                    states={k:{"accept":"accepted","discuss":"conflict"}.get(dict(graph["actions"]).get(k),"needs_review")
                            for k in places},unrelated="unchanged",returned=graph["read"][0]==graph["read"][-1],
                    auto_apply=False)
    graph.update(files={"input.csv":"input","measurement.json":"input","levers.json":"support"},
                 replacements=[["input.csv","measurement.json"],["input.csv"],["levers.json"]],
                 deps={"A":{},"B":{"A":["unit"]},"C":{"A":["sample"]},"D":{"B":["table"]}},
                 changes=[["A",["unit"]],["A","all"]],
                 authorizations={"A1":"own","A2":"another"},selected="A2",
                 attempts=["failed","succeeded"],report_term="mean",
                 tables=["membership","unit","sample"],tolerances=["0.001","0.0001"])
    gens=dict.fromkeys(graph["deps"],1)
    snapshots=[]
    for step,changed in graph["changes"]:
        touched={step}
        for k,inputs in graph["deps"].items():
            if any(dep in touched and (dep!=step or changed=="all" or
                   set(changed).intersection(paths)) for dep,paths in inputs.items()):
                touched.add(k)
                gens[k]+=1
        snapshots.append(gens.copy())
    pair={"input.csv","measurement.json"}
    checks=[]
    for paths in graph["replacements"]:
        if any(graph["files"][k]!="input" for k in paths):
            checks.append("out_of_scope")
        else:
            checks.append("ready" if set(paths)==pair else "pair_required")
    first,=[r for r,grant in graph["authorizations"].items() if grant=="own"]
    initial=graph["attempts"][0]
    ans["rerun"]=dict(replace=checks,undeclared="needs_setup",first=first,
        selected=graph["selected"],generations=snapshots,
        failure=[initial,"blocked" if initial=="failed" else "waiting"],
        retry=next(i for i,s in enumerate(graph["attempts"],1) if s=="succeeded"),
        comparisons=len(set(graph["tolerances"])))
    ans["preview"]=dict(entered=["lake"],estimate_changed=ans["old"]["mean"]!=ans["new"]["mean"],
                        formal="verified",altered={k:"preview_mismatch" for k in graph["tables"]})
    graph["races"]={
        "check_revoke":["commit","recover","check","revoke","rename"],
        "resume":["commit","revoke","recover","check","rename"],
        "lock":["lock","snapshot","commit","recover","unlock"],
        "committed_export":["commit","check","revoke","recover","rename"],
        "after":["commit","recover","check","rename","revoke"],
        "normal":["commit","recover","snapshot","check","rename"]}
    ans["races"]={}
    for k,v in graph["races"].items():
        ok="rename" in v and ("revoke" not in v or v.index("rename")<v.index("revoke"))
        ans["races"][k]=dict(internal=v.index("commit")<v.index("recover"),ready=ok,
            refused="rename" in v and not ok,
            visible="snapshot" in v and v.index("snapshot")>v.index("recover") and "revoke" not in v)
    graph["pending"]=[dict(path="upstream.csv",role="input",source=dict(pending=dict(step="A",path="unit")))]
    graph["available"]={"A":{"unit":"fresh","sample":"same"}}
    graph["inputs"]={"upstream.csv":"input"}
    graph["missing_path"]="missing"
    ans["rerun"]["resolved"]={"used":["unit"],"missing":"source_missing"}
    put("graph.json",graph)
    scripts={}
    expected={}
    for lang,comment,expr in [("py","#","s = '#'"),("R","#",'s <- "#"'),("do","//",'local s "//"')]:
        scripts[lang+"_note"]=[lang,expr+" "+comment+" old",expr+" "+comment+" new"]
        scripts[lang+"_literal"]=[lang,expr,expr.replace(comment,"!")]
        expected[lang+"_note"]="cosmetic"
        expected[lang+"_literal"]="value"
    scripts.update(indent=["py","if a:\n x=1\n y=2","if a:\n x=1\ny=2"],
                   dynamic=["py","eval(s)","eval(s) # note"],
                   encoding=["py","# coding: utf-8\nx=1","# coding: latin-1\nx=1"],
                   sample=["py","keep=x>0","keep=x>1"])
    expected.update(indent="value",dynamic="undecided",encoding="undecided",sample="sample")
    spec=dict(variables=["score"],units="share",scale="linear",direction="+",groups=["a","b"],
              range=[0,1],title="合成比較",note="合成")
    fig=dict(data="old.csv",spec=spec,script="plot(rows)",style=dict(font="A"))
    edits=dict(title={"title":"比較"},unit={"units":"percent"},font={"font":"B"},
               coordinates={"range":[0,2]},filter={"script":"plot(rows[rows.group!='a'])"})
    put("changes.json",dict(scripts=scripts,figure=fig,edits=edits,citation=[["p","original",1],["p","original",2]]))
    ans["scripts"]=expected
    ans["figures"]={k:("value" if set(v)&{"units","range"} else
                        "cosmetic" if "font" in v else "undecided") for k,v in edits.items()}
    ans["page"]="cosmetic"


def manuscript(ans):
    four="𠮷快覆提升溫暖，溫暖促實際錄用率，中介成立，急迫時更強。"
    parts=["快覆提升溫暖","溫暖促實際錄用率","中介成立","急迫時更強"]
    line="合成研究的回覆速度和意願相關。"
    earlier="上一節列出同一群人的觀察。"
    manual="手寫推理仍需要排除其他解釋。"
    counter="唯一反證是另一組的反向訪談。"
    note="合成註記只適用於原觀察。"
    documents([four,line+earlier+manual,counter],note)
    head="本研究比較快覆和慢覆時的錄用意願，只有核對樣本資料與原始紀錄後，才能判斷分組差異是否來自回覆速度，並且必須區分錄用意願與錄用行為的差異，"
    tail="仍需另行查證實際錄用情形"
    long=head+tail
    if len(head)!=68 or len(tail)!=12:
        raise ValueError(f"split lengths {len(head)} {len(tail)}")
    old=[line,earlier,manual,counter]
    incoming=[manual,line.replace("相關","不相關"),earlier]
    plans=dict(move=[old,incoming,[[0,1]]],
               split=[[long,line],[long[68:],line,long[:68]],[]],
               merge=[[long[:68],long[68:]],[long],[]],
               translation=[[manual],["Other explanations remain possible."],[[0,0]]])
    ans["align"]={}
    for name,(a,b,anchors) in plans.items():
        links=[]
        for i,x in enumerate(a):
            for j,y in enumerate(b):
                if x==y or [i,j] in anchors:
                    how="same" if x==y else "edited"
                elif y in x:
                    how="split"
                elif x in y:
                    how="merged"
                else:
                    continue
                start=max(x.find(y),0)
                end=max(y.find(x),0)
                links.append(dict(old=i,new=j,source=[start,start+min(len(x),len(y))],
                            target=[end,end+(len(y) if how=="edited" else min(len(x),len(y)))],how=how,
                            meaning_changed=("不" in x)!=("不" in y),
                            decision="inherited" if how=="same" else "needs_reconfirm"))
        ans["align"][name]=links
    spans=[[four.index(x),four.index(x)+len(x)] for x in parts]
    keys=["withdraw1/s/a/v1","withdraw1/s/b/v1","withdraw2/s/a/v1"]
    decisions=[["A","accept",[0,3],"修訂",keys[:1]],["B","reject",[3,6],"",keys[:1]],
               ["A","withdraw",[0,3],"",[]],["B","withdraw",[3,6],"",[]],
               ["A","edit",[0,3],"手改",keys[:1]],["A","edit",[0,3],"再改",keys[:1]]]
    text="結果段仍待核對"
    active={}
    ans["decisions"]=[]
    for name,action,(a,b),value,settles in decisions:
        active[name]=(value,settles) if action!="withdraw" else ("",[])
        remaining=set(keys)-{k for _,ks in active.values() for k in ks}
        ans["decisions"].append(dict(text=(active["A"][0] or text[:3])+text[3:],open=sorted(remaining)))
    paper=dict(plans=plans,quotes=[dict(text=x,span=s) for x,s in zip(parts,spans)],
               incoming=[dict(id=x,ancestor="main",first=line.replace("相關",v),table=n,estimate=b)
                         for x,v,n,b in [("L","不相關",2,"0.25"),("R","正相關",1,"0.20")]],
               source=dict(first=line,table=1,estimate="0.20"),handwritten=2,note_anchor=1,
               incoming_note=0,chapters=["method","result","discussion"],counter=3,
               margin=2,base=1,latest=2,keys=keys,text=text,decisions=decisions,
               candidates=["修訂段仍待核對","改寫段仍待核對"],
               edits=[[0,3,"修訂"],[2,5,"修訂"]],cut=68,order=[1,0],
               roles={"editor":"researcher","helper":"assistant"},actor="editor",
               home="north",entries=["north","south"],card=dict(visible="上升",claim="有因果",supply=["sample","data"]))
    paper.update(destinations=[["method",2],["result",0],["discussion",1]],
                 figure_pages=[4,5],figure_anchor="plot",caption="fast",new_caption="slow",
                 rejected=["rejected","page","caption","primary","export"],
                 revisit_on=["primary","caption","export"],
                 paragraphs=[[0,1,2],[3]],manual_note="此處需要對照")
    put("paper.json",paper)
    order=[old[k] for _,k in paper["destinations"]]
    ans["V287"]=dict(order=order,split=len({c for c,_ in paper["destinations"]}),
                     detached=order.index(earlier)!=paper["incoming_note"],
                     shifted=old.index(earlier)!=order.index(earlier),
                     protected=old[paper["handwritten"]],tombstone=next(s for s in old if s not in order),
                     frozen=[old.index(line),old.index(counter)],margin_to=order.index(old[paper["margin"]]))
    ans["render"]=dict(fragments=[long[68:],long[:68]],same_text="text_conflict",
        different="text_conflict",within="range_conflict",cross_cut="cut_conflict",
        abandoned="rendered",stale_base=409,retained=paper["candidates"][0][:2]+text[3:])
    ans["incoming"]=dict(conflict=len({x["first"] for x in paper["incoming"]})>1,
        missing=[x["id"] for x in paper["incoming"] if x["estimate"]!=paper["source"]["estimate"]],
        renumbered=[x["id"] for x in paper["incoming"] if x["table"]!=paper["source"]["table"]],
        locks=[paper["home"]],main_advanced=False)
    ans["card"]=dict(parts={k:"provided" if k in paper["card"]["supply"] else "absent"
                            for k in ["sample","code","data"]},coefficient="unverified")
    ans["Q7779"]=dict(cross_page=len(set(paper["figure_pages"]))>1,
                        reminded=[k in paper["revisit_on"] for k in paper["rejected"]],
                        anchor_kept=paper["figure_anchor"] not in old)
    ans["Q7781"]=dict(original=paper["margin"],mapped=incoming.index(manual))
    ans["formats"]=dict(paragraphs=3,sentences=5,notes=1,cross_node=True)
    return four,spans


def evidence(ans,four,spans):
    # Evidence codebook: relation, primary, reviewed, coverage.
    sources=dict(a=["supports",True,True,"full"],b=["supports",True,True,"full"],
                 c=["partly_supports",True,True,"young"],d=["contradicts",True,True,"full"],
                 e=["does_not_address",False,False,"full"],f=["supports",False,True,"full"],
                 g=["supports",True,False,"full"])
    groups=[["a"],["b"],["b","c"],["a","b"]]
    words=["方向相關","中介成立","所有人","回覆速度"]
    assertion="，".join(words)+"。"
    def interval(word):
        start=assertion.index(word)
        return [start,start+len(word)]
    ans["narrow"]={}
    for lost in "abc":
        narrow=[]
        for i,refs in enumerate(groups):
            remain=sorted(set(refs)-{lost})
            if not set(remain)&{"a","b"}:
                narrow.append(dict(assertion=i,span=interval(words[i]),remaining=remain,
                                   reason="young" if remain else "missing"))
        ans["narrow"][lost]=narrow
    cases=dict(secondary_partial=["f","c"],irrelevant=["e"],only_secondary=["f"],unchecked=["g"],
               supplement=["a","d"],subgroup=["c","d"],negative=["d"],positive=["a"],partial=["c"])
    ans["states"]={}
    for name,refs in cases.items():
        votes=set(refs)
        status=("conflict" if len(votes)>1 else "refuted") if "d" in votes else (
            "supported" if "a" in votes else "partial" if "c" in votes else
            "pending" if votes&{"f","g"} else "missing")
        ans["states"][name]=[status,status in ("conflict","pending")]
    ans["V288"]=dict(states=["supported","out_of_scope","missing","missing"],
                      words=[four.index("實際錄用率"),four.index("實際錄用率")+5],
                      three=["supported","out_of_scope","refuted"])
    mentions=["回覆越快意願越高","回覆與意願相關","回覆 20%","正文 20%","圖說 20%","演講 20%","表 20%"]
    evidence=dict(sources=sources,groups=groups,sentence=assertion,
                  assertions=[dict(text=x,span=interval(x)) for x in words],cases=cases,
                  invalid=["a","b","c"],outcomes=["intention","behaviour"],
                  four=[["a"],["b"],[],[]],three=[["a"],["b"],["d"]],
                  mixed=dict(n="old",estimate="new"),levels=["team","individual"],
                  works=[["preprint","journal"],["journal","replication"]],citations=["preprint","journal","replication"],
                  reuse=["literature","conclusion"],subgroup="young",
                  mentions=mentions,bound=[1,2,3,4,5,6],direction="越高",variable="回覆",
                  sample=["全樣本","年輕組"],discussion="全樣本皆適用",aliases={"回覆":"speed","reply":"length"},
                  screenshots=[False,True],versions=["old","new"],strengths=["相關","促進"],
                  chain={"intro":["interaction"],"interaction":["old","new"],"new":["sample","model"]},
                  history=[["0.20","0.04"],["0.20","0.07"]])
    evidence.update(captions=[["figure-1","old"],["figure-2","new"]],
                    revision=[["v1","behaviour"],["v2","intention"]],
                    moderated=["trust","speed"],handwritten="相關的理論仍須驗證",
                    introductions=["intro","sample","model"],candidate="回覆促進意願")
    put("evidence.json",evidence)
    ans["Q7874"]=[v!=evidence["outcomes"][0] for _,v in evidence["revision"]]
    ans["Q7573"]=dict(distinct=len(set(x[1] for x in evidence["captions"])),single_sufficient=False)
    ans["Q7881"]=dict(flag=[2,4],protected=True)
    ans["Q7579"]=[["intro","interaction","new",k] for k in evidence["introductions"][1:]]
    ans["V285"]=dict(bound=len(evidence["bound"]),unresolved=[0],suspended=True,
        no_numbers=[i for i,s in enumerate(mentions) if "%" not in s],scope=True,alias_conflict=True,
        unsearched=[0],versions=2,causal=[1],se_only=True,chain=["intro","interaction","new","sample"])
    ans["literature"]=dict(independent=1,preprint_uses=2,mixed="mixed_runs",frozen=True,
                         level="out_of_scope",subgroup="young",revisit=["primary","caption","export"])
    a,b=20,21
    diff=b-a
    rel=100*diff//a
    forms=["增加 1 個百分點","相對增加 5%","增加 1%","相對增加 1%"]
    ans["numbers"]=dict(points=diff,relative=rel,
        valid=[f in (f"增加 {diff} 個百分點",f"相對增加 {rel}%") for f in forms],
        rounding=[0,1,2],cell="no_value",zero="no_value")
    put("numbers.json",dict(from_unit="sun",to_unit="moon",forms=forms,
        rounding=["0.21","0.215","0.23"],digits=2,cell=dict(status="not_estimable",reason="missing lag",estimate=None),
        locator=dict(comparison=dict(table="cells",key="D",field="estimate")),denominator=0))


def review(ans):
    versions=[["回覆","正","全部","急迫"],["回覆","正","部分","信任"],
              ["回覆","正","全部","信任"],["回覆","正","全部","急迫"]]
    dates=[f"2026-01-0{i}T00:00:00Z" for i in range(1,5)]
    rights=dict(home=["north","south"],levels={"north":"full","south":"none"},
                sources={"draft":["comparison"],"comparison":["north","south"]},
                states=["full","neutral","revoked"],content="係數為正 0.21，屬相關")
    story=dict(hypothesis="H1",versions=versions,dates=dates,available=dates[2],locked=[],
               reviewers=[dict(option="加入控制",target="proposal",estimand="conditional"),
                          dict(option="避免過度控制",target="step",estimand="total")],
               targets={"proposal":"p","step":"p"},declared="done",trusted=[],rights=rights,
               free=["已完成穩健檢驗","估計為 0.21","謝謝提問"],confirmed=["謝謝提問"],
               export=["paper","figure","dependencies"],redact=["account","quote","path","person"])
    put("review.json",story)
    ans["history"]=[]
    for i,v in enumerate(versions):
        first=versions.index(v)
        post=dates[first]>=story["available"]
        restored=first<i and dates[i]>story["available"] and versions[i-1]!=v
        ans["history"].append(dict(post_hoc=post,restored=restored,
            role="exploratory" if post or restored else "confirmatory"))
    ans["review"]=dict(options=len({r["estimand"] for r in story["reviewers"]}),shared=True,
                       choose="shared_checks_pending",state="not_run",reply="尚未執行",
                       free=[s in story["confirmed"] for s in story["free"]])
    ans["export"]=dict(visible=[True,False,False],copy=False,restricted=["依據已受限","依據已受限"],
                       submission=["paper","figure"],review_files=len(story["export"]),sent=False)


def main():
    answers=measurements()
    dependencies(answers)
    evidence(answers,*manuscript(answers))
    review(answers)
    put("expected.json",answers)
    for path,data in FILES.items():
        target=ROOT/path
        target.parent.mkdir(exist_ok=True)
        target.write_bytes(data)
    print("PASS synthetic P13",len(FILES),"generated files")


if __name__=="__main__":
    main()
