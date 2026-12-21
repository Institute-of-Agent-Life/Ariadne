"""Hand-written synthetic P11 isolation conditions, never imported by generation."""
import re
from contracts import need


def walk(x, rule, path, structure):
    """Ordinary leaves are fixed. Tuples denote enum, ref or relation."""
    if isinstance(rule,tuple):
        kind,values=rule
        if kind=="relation":
            typ,predicate,why=values
            if structure:
                need(type(x) is typ,path,"type")
            else:
                need(predicate(x),path,why)
        elif structure:
            need(type(x) is type(values[0]),path,"type")
        else:
            need(x in values,path,kind)
        return
    need(type(x) is type(rule),path,"type")
    if isinstance(rule,dict):
        need(x.keys()==rule.keys(),path+"."+str(sorted(x.keys()^rule.keys())),"fields")
        for k,v in rule.items():
            walk(x[k],v,path+"."+k,structure)
    elif isinstance(rule,list):
        need(len(x)==len(rule),path,"cardinality")
        for i,v in enumerate(rule):
            walk(x[i],v,path+"."+str(i),structure)
    elif not structure:
        need(x==rule,path,"fixed")


def day(m,d=1):
    return "2025-%02d-%02dT00:00:00Z"%(m,d)


def declaration():
    # The first page is identical in May and June. Only May also has page two.
    batches=[]
    for i,(name,file,when) in enumerate(zip(
            ["may","june","edit","cut","fail","late"],
            ["may","june","edit","unknown1","unknown2","late"],
            [day(5,3),day(6),day(6,2),day(6,3),day(6,4),day(5,9)])):
        batches.append(dict(id=name,file=file+".csv",extra=["page2.csv"] if not i else [],
            mode="incremental" if i==5 else "full_snapshot",collected_at=when,
            arrived_at=when if i<5 else day(7),expected_pages=2,received_pages=[1] if i in (1,4) else [1,2],
            truncated=i==3,failures=[2] if i==4 else []))
    raw=dict(source="store",batches=batches,schemas=[
        dict(id="text",quantity="integer",missing_codes={"NA":"not_applicable","-99":code})
        for code in ("unknown","not_visible")],frozen=dict(batches=["may"],schema=1,as_of=day(5,31)),
        product=[dict(name="星",platform_id=k,developer="lab") for k in ["old","new"]])
    w=dict(left=[["a","A"],["b","B"]],right=[["a","A",1],["a","A",2],["b","B",("relation",(int,lambda x:x>2,"distinct right key"))]],exchange=[0,2],
           days=[25,26,27,29,30,31],asof=day(6),event=day(5,4),tz="UTC",length_days=7,
           partial="include_as_assumption",units={k:list(range(1,i)) for i,k in enumerate("xyz",10)},
           merge=["y",9,10],threshold=dict(value=10,op=">=",count_basis="post_filter",precision=0,rounding="after"))
    records=dict(r1="閃退後被迫重寫",r2="閃退後被迫重寫",r3="只好補救",r4="可用",r5="更新",r6="流暢",r7="慢",r8="尚可")
    versions=[{k:{"+":"positive","-":"negative","?":None}[v] for k,v in zip(records,line)}
              for line in ("+++-----","+?------","++-+----")]
    labels=dict(records=records,versions=versions,variant=dict(r2="undetermined"),
                group=dict(members=["r1","r2"],representative="r1",duplicate_capture="yes"),
                timeline=["閃退","修好了"])
    ids=["a1","a2","a3","a4","b1","b2","b3","b4"]
    text={k:"合成證詞"+k[-1] for k in ids}
    cases=[dict(id=name,constraints=[dict(kind="fixed",item=k,value=1,basis="researcher") for k in keys])
           for name,keys in [("free",[]),("fixA",ids[:1]),("fixB",ids[4:6])]]
    cases.append(dict(id="paired",constraints=[dict(kind="equal",item=k,other="b"+k[1],
                 basis=("enum",["normalized_text","researcher"])) for k in ids[:4]]))
    bounds=dict(groups=[dict(id="a",label="甲",positive=4,denominator=10,unknown=ids[:4]),
                        dict(id="b",label="乙",positive=2,denominator=10,unknown=ids[4:])],
                text=text,cases=cases,decisions={k:dict(value=1,quote=text[k],span=[0,5]) for k in ["a1","b1","b2"]})
    rules=dict(language="zh",exceptions=["except"],drop="略",labels=["補","補好"],
               exclusive=["negative","positive"],order=[0,1,2],steps=["dedupe:g","filter:A","dedupe:h"],
               manual=["m1","m2"],later=["new"],locked=dict(item="m3",by="researcher",reason="引用他人"),
               comments={k:"補" for k in ("m1","m2","m3","new")},studies=["jia","yi"],
               actions=["approve","prepare","withdraw","publish"],version=1,
               misuse=dict(item="old",actual="positive",reviewed="negative",version=1),
               adoptions=[dict(study=s,version=1,preview=True) for s in ("jia","yi")],
               corrections=dict(jia="keep_original",yi="accept_correction"),script=dict(min_score=1),accept=("enum",["items","rule"]),
               swap=[dict(item=k,g=g,h="h1",rank=i) for i,(k,g) in enumerate(zip("ABC",("g1","g1","g2")))],
               rows=[dict(item=k,language="en" if k=="out" else "zh",text=t,group=g,score=v)
                     for k,t,g,v in zip("out except drop dup maybe both ok none".split(),
                         ["fix","補","略","補","補","補好","補","好嗎"],"xpdamban",[1,1,0,1,None,1,2,1])])
    policy=dict(rate="0.2",min_rate="0.1",max_rate="0.2",min_n=1,clean_batches=3,max_error="0.05",
                max_undetermined="0.1",max_drift="0.15",lower_to="0.1",raise_to="0.2",
                high_risk=dict(base=1,on_raise=2))
    audit=dict(policy=policy,baseline=dict(total=200,english=0))
    for key,seeds,n in [("large",range(1,6),200),("small",range(6,9),50),("pending",[9],200),("empty",[10],0)]:
        audit[key]=[dict(applied=n,english=60 if s==4 else 0,errors=[],unjudged=[1] if s==9 else [],
                         unknown=[],seed=s) for s in seeds]
    sample=dict(accounts={k:k for k in "abcdefghij"},prior=["i"],translations=dict(j="i"),seed=1,
                random_n=4,errors=["a","c","e","h"],purposive=["g"],zero=[1,0,1],
                strata=[dict(id=k,members=list(m),n=1) for k,m in zip("XYZ",["abc","ade","fgh"])])
    return dict(raw=raw,windows=w,labels=labels,bounds=bounds,rules=rules,audit=audit,sample=sample)


def journal():
    texts=dict(u="補",v="好",w="慢",x="穩")
    def row(k,prev,label,action="judged"):
        return dict(item=k,prev=prev,type=action,by="researcher",quote=texts[k],label=label)
    seq=[row("u",0,"negative"),row("u",0,"positive"),row("u",1,None,"returned"),
         row("u",1,"negative"),row("u",2,"negative")]
    seq.append(dict(type="seen",item="u"))
    seq.extend(dict(type="batch",items=[row("v",0,"positive"),row("w",0,"negative")],delivery=d)
               for d in ("torn","lost_ack","lost_ack"))
    for i,a in enumerate(seq):
        a.update(request_id="q"+str(min(i,7)),at=day(6,min(i+1,8)),definition=1,window="B" if i in (1,3) else "A")
    first=dict(schema="ariadne.definition/v1",construct=None,
               labels=[dict(id="positive",role="topic"),dict(id="negative",role="topic")],
               statement="合成語氣分類",include=["明示"],exclude=["未表達"],confusable=[],
               examples=[],constraints=[],roles=True,parent=None,language_notes=[],
               valid={"from":day(5),"to":None,"app_versions":None,"languages":["zh"]})
    sample=dict(record=("ref",list(texts)),version=1,span=[0,1],role="boundary",note="補")
    return dict(text=texts,attempts=seq,threshold="0.90",definitions=[first,dict(first,parent=1,examples=[sample])],revision=2,
                suggestions=[dict(item=k,quote=texts[k],label=v,confidence=("relation",(str,lambda x:bool(re.fullmatch(r"0\.[0-9]{2}",x)),"confidence 0.xx"))) for k,v,c in
                             [("u","positive","0.98"),("v","positive","0.70"),("w","negative","0.85")]])


def leak():
    history={}
    for key,events in dict(rank=[(None,1,1),("A",1,8)],cycle=[("A",1,1),("B",2,2),("A",7,7)],
                           stable=[("B",1,1),("A",2,2),("A",8,8)],words=[("C",1,1)],past=[("C",1,1)],
                           near=[("A",1,1)],missing=[("C",None,1)]).items():
        history[key]=[dict(value=v,event_at=day(5),available_at=day(5,a) if a else None,arrived_at=day(5,b))
                      for v,a,b in events]
    units=[dict(unit=k,text=t,prediction_at=day(5,5),target_at=day(5,3 if k=="past" else 7),
                target=int(k!="missing")) for k,t in zip(history,["排名","循環","正常","我只给一星","已知","相同訓練樣本原句","待查"])]
    return dict(history=history,units=units,train=["相同訓練樣本原句"],patterns=["只给一星"],
                used={k:len(events)-1 for k,events in history.items()})


TABLE=declaration()
TABLE.update(journal=journal(),leak=leak())
for spec in TABLE.values():
    spec["synthetic"]=True


def validate(name, doc):
    path=name+".json"
    need(type(doc) is dict,path,"object")
    spec=TABLE[name]
    if name=="sample":
        public=doc.get("public")
        need(type(public) is list and len(public)==2,path+".public","two sealed controls")
        for i,p in enumerate(public):
            need(type(p) is dict and type(p.get("items_seal")) is str,path+f".public.{i}","seal")
        spec=dict(spec,public=[dict(names=list("XYZ"),counts=[1,1,1],role="check",
                                    items_seal=("relation",(str,lambda x:bool(re.fullmatch("[a-f0-9]{64}",x)),
                                                            "sha256 format"))) for _ in public])
    if name=="rules":
        spec=dict(spec,locked=dict(spec["locked"],reason=("relation",(str,lambda x: bool(x.strip()),"nonempty reason"))))
    for structure in (True,False):
        walk(doc,spec,path,structure)



RAW_ROWS={
    "may":[["001","閃退。仍無法登入。","03/04/2025","-99"],["1","測試","2025-05-01","NA"]],
    "page2":[["extra","第二頁","2025-05-01","2"]],
    "edit":[["001","閃退修好了。仍無法登入。新增廣告。","2025-06-02","0"]],
    "unknown1":[["",("relation",(str,lambda x:bool(x.strip()),"nonempty anonymous text")),"2025-06-03","1"]],
    "unknown2":[["",("relation",(str,lambda x:bool(x.strip()),"nonempty anonymous text")),"2025-06-03","1"]],
    "late":[["2","補錄","2025-05-09","3"]],
}
RAW_ROWS["june"]=RAW_ROWS["may"]
