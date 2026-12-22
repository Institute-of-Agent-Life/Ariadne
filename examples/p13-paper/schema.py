"""Structural contracts shared by the offline checker and input tests."""
from decimal import Decimal
from records import REF, shape, nullable, digest_field as digest, locator, need, decimal
from claims import utc


def text(x,path):
    need(type(x) is str,path+" str type")


def event(fields):
    def check(x,path):
        need(type(x) is dict and type(x.get("op")) is str and x["op"] in fields,path+".op enum")
        shape(x,dict(seq=int,op=str,**fields[x["op"]]),path)
    check.fields=fields
    return check


def dependencies(x,path):
    need(type(x) is dict,path+" predecessors object")
    for k,v in x.items():
        shape(v,[str],path+"."+k)
        need(v and len(set(v))==len(v),path+"."+k+" output paths")


def date(x,path):
    try:
        utc(x)
    except ValueError as exc:
        raise ValueError(path+" UTC date") from exc


def mapping(v):
    return {"*":v}


bounds=(int,int)
table=dict(membership=[(str,str,int,int)],unit=[(str,str,str,str)],sample=[(str,)])
preview=dict(inputs=[dict(path=str,sha256=digest)],term=str,tables=table)
receipt=dict(authorization=str,proposal=str,content_sha256=digest,job=str,run=str,run_sha256=digest)


def content(row,path):
    fields=dict(name=str,study=REF["study"],kind=str,sources=[REF])
    if type(row) is dict and row.get("kind") in ("sentence","figure","talk","table"):
        fields["state"]={"accepted","conflict","needs_review"}
    shape(row,fields,path)


def numeric(value,path):
    need(type(value) in (int,Decimal),path+" number")


attempt=event(dict(receipt=dict(run=str),failed=dict(authorization=str),retry=dict(authorization=str),
                   reselect=dict(run=str),replace=dict(run=str)))
screen=dict(document=str,sentence=str,state={"accepted","conflict","needs_review"})
reading=event(dict(decide=dict(sentence=str,action={"accept","discuss"}),dual=screen,single=screen,switch=screen))
change=dict(path=str,role={"support","input","script"},old_sha256=digest,sha256=digest,
            source=dict(measurement=REF,file={"csv","sidecar"}))
race=dict(seq=int,op=set("lock unlock wait snapshot commit interrupt recover publish precheck recheck rename read ready refuse".split()),
          intent={"lookup","paper","rights","export"})
graph=dict(contents=mapping(content),uses=mapping(mapping(dict(ref=REF,consumer=REF,map=nullable(mapping(str))))),
    changed=[str],locations=[str],outputs=mapping(str),input=str,studies=[str],nodes=mapping(REF),
    effects=[dict(seq=int,kind={"approved","withdrawn"},ref=REF)],grants=[dict(study=str,allow=bool)],
    reading=[reading],origin=str,focus=str,element=str,files=mapping({"script","input","support"}),
    replacements=[[str]],replace=[change],forbidden=change,preview=preview,
    plan=dict(bases=mapping(REF),root=str,deps=mapping(dependencies),owner=str,grants=[dict(authorization=str,job=str,proposal=str,limit={1},bound=nullable(dict(rerun=str,step=str,gen=int)))],trusted=[str],receipts=[receipt],events=[attempt],retry=[attempt]),
    switch=attempt,races=mapping(dict(required=[race["intent"]|{"wait"}],events=[race])),inputs=mapping({"input","script"}),missing_path=str,
    pending=[dict(step=str,base=REF,path=str,role={"input"},old_sha256=digest,source=dict(pending=dict(step=str,path=str)))],
    comparisons=[dict(path=str,ref=REF,estimate_abs=decimal,se_abs=decimal,new_spec=dict(variables=[str]))])
decision=dict(seq=int,op={"decide"},prev=int,item=str,item_version=int,base=REF,old_sha256=digest,
    candidate_sha256=digest,spans=[dict(span=bounds,action={"accept","reject","withdraw","discuss","edit"},
                                       text=text,settles=[str])])
source=dict(first=str,table=int,estimate=decimal)
note=dict(sentence_id=int,span=bounds,note_text=str)
paper=dict(plans=mapping(([str],[str],[bounds])),quotes=[dict(span=bounds,text=str)],
    incoming=[dict(source,id=str,line={"incoming"},version=int,ancestor=REF)],source=source,
    handwritten=int,incoming_note=note,original_note=note,chapters=[str],counter=int,margin=int,base=REF,latest=int,
    keys=[str],text=str,decisions=[decision],candidates=[dict(version=int,pieces=[dict(span=bounds,text=str)])],
    revisions=[dict(version=int,from_seq=int,candidate_sha256=digest)],branches=[{"open","abandoned","rendered"}],
    fragments=[dict(span=bounds,chapter=str)],writes=[dict(op={"write"},seq=int,entry=str,base_version=int)],
    edits=((int,int,str),(int,int,str)),cut=int,order=[int],roles=mapping({"researcher","assistant"}),
    actor=str,home=str,entries=[str],card=dict(visible=str,claim=str,supply=[{"sample","code","data"}]),
    destinations=[(str,int)],figure_pages=[int],figure_anchor=str,caption=str,new_caption=str,
    rejected=[str],revisit_on=[str],paragraphs=[[int]])
word=dict(level={"individual","team","organisation","other"},scope=str,outcome_type={"intention","behaviour","other"})
support=dict(word,ref=REF,relation={"supports","partly_supports","contradicts","does_not_address"},
             primary=bool,reviewed=bool)
assertion=dict(text=str,span=bounds,word_span=bounds,wording=word,evidence=[support])
mention=dict(document=REF,sentence=REF,text=str,span=bounds,result=nullable(locator))
evidence=dict(registration=[dict(document=REF,sentence=REF,result=nullable(locator))],claims=mapping((str,str)),sources=mapping(support),sentence=str,assertions=[assertion],cases=mapping([str]),
    invalid=[str],four=[assertion],three=[assertion],mixed=dict(n=str,estimate=str),levels=[str],
    works=[(str,str)],citations=[str],reuse=[str],subgroup=str,mentions=[mention],direction=str,variable=str,
    sample=(str,str),discussion=str,aliases=mapping(str),screenshots=[bool],versions=[str],strengths=[str],
    chain=mapping([str]),history=[(decimal,decimal)],captions=[(str,str)],revision=[(str,str)],
    handwritten=str,introductions=[str],candidate=str,document=[str],result=locator)
numbers=dict(from_unit=str,to_unit=str,forms=[mention],rounding=[mention],digits=int,cell=locator,denominator=int)
review=dict(hypothesis=str,versions=[(str,str,str,str)],dates=[date],available=date,locked=[digest],
    reviewers=[dict(option=str,estimand=str,check=str)],declared={"done","not_run","failed","running"},trusted=[REF],
    rights=dict(registry=[REF],home=[str],levels=mapping({"none","summary","excerpt","full"}),sources=mapping([str]),
        states=[{"neutral","full","revoked","sealed"}],content=str,uses=[dict(ref=REF,use={"copy","derived","citation","fragment"})]),
    free=[str],confirmed=[digest],export=[{"paper","figure","dependencies"}],redact=[str],planned_checks=[dict(id=str,expects=REF)],
    binding=dict(step=str,gen=int,proposal=REF,stream={"events","retry","switch"},event_seq=int),rerun=REF,
    events=[event(dict(choose=dict(by=str,option=str),merge=dict(by=str,checks=[str])))],fields=[str])
changes=dict(plot_inputs=dict(before=[str],after=[str]),scripts=mapping(({"py","R","do"},str,str)),
    figure=dict(data=dict(path=str,sha256=digest),spec=dict(variables=[str],units=str,scale=str,direction=str,
            groups=[str],range=bounds,title=str,note=str),script=str,style=dict(font=str)),
    edits=dict(title=dict(title=str),unit=dict(units=str),font=dict(font=str),
               coordinates=dict(range=bounds),filter=dict(script=str)),citation=((str,str,int),(str,str,int)))
comparison=dict(request=dict(original_old=REF,common_old=REF,common_new=REF,estimate_abs=decimal,se_abs=decimal),
    output=dict(schema={"ariadne.sequence/v1"},cells=[dict(cell=str,run=nullable(str),run_sha256=nullable(digest),
        status={"ok","absent","invalid","not_estimable"},estimate=nullable(numeric),n=nullable(int),
        reason=nullable(str),missing=[str],se=nullable(numeric),ci=nullable(dict),level=nullable(numeric),groups=nullable(int),se_type=nullable(str),cluster=nullable(str))],steps=[{"from":str,"to":str,"kind":{"sample","spec"},"delta":numeric,
        "interval":dict(status={"not_estimated"}),"exits":[]}],total=dict(delta=numeric),order=str,alternative={None}))
SCHEMAS=dict(graph=graph,paper=paper,evidence=evidence,numbers=numbers,review=review,changes=changes)


def validate(name,x):
    path=name+".json."
    shape(x,SCHEMAS[name],name+".json")
    relations(name,x)


def relations(name,x):
    path=name+".json."
    for key,value in x.items():
        if type(value) is list and key not in ("trusted","locked"):
            need(value,path+key+" nonempty")
    if name=="paper":
        need({"move","split","merge","translation"}<=x["plans"].keys(),path+"plans required")
        old=x["plans"]["move"][0]
        for k in ("handwritten","counter","margin"):
            need(0<=x[k]<len(old),path+k+" sentence index")
        for i,row in enumerate(x["decisions"]):
            need(0<row["item_version"]<=len(x["candidates"]) and row["spans"],
                 path+"decisions."+str(i)+" candidate version / spans")
        for k,(a,b,pairs) in x["plans"].items():
            need(a and b and all(0<=i<len(a) and 0<=j<len(b) for i,j in pairs),path+"plans."+k+" indices")
        for dest,i in x["destinations"]:
            need(dest in x["chapters"] and 0<=i<len(old),path+"destinations references")
        need(all(0<=i<len(old) for row in x["paragraphs"] for i in row),path+"paragraphs references")
    if name=="graph":
        for key in ("origin","focus","element"):
            need(x[key] in x["uses"],path+key+" reference")
        for key in ("events","receipts","retry"):
            need(x["plan"][key],path+"plan."+key+" nonempty")
        need(len(x["plan"]["events"])>1,path+"plan.events selection")
        for i,e in enumerate(x["effects"],1):
            need(i==e["seq"],path+"effects.seq order")
    if name=="review":
        need(len(x["dates"])==len(x["versions"]),path+"dates version length")
    if name=="evidence":
        need(len(x["introductions"])>=2,path+"introductions endpoints")
        need(len(x["four"])>1 and x["four"][1]["evidence"],path+"four.1 evidence")
    if name=="numbers":
        need(0<=x["digits"]<=15,path+"digits range")
        for i,r in enumerate(x["forms"]+x["rounding"]):
            need(r["result"] and ("measurement" if i<len(x["forms"]) else "comparison") in r["result"]["locator"],path+"locations."+str(i)+" locator")
        need("comparison" in x["cell"]["locator"],path+"cell comparison")
