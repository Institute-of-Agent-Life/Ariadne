"""Strict readers and value comparison for synthetic S01."""
import csv
from datetime import datetime,timezone
from decimal import Decimal
import hashlib
import io
import json
import math
import re


class Invalid(ValueError):
    pass


def require(ok,location,rule):
    if not ok:
        raise Invalid(f"{location}: {rule}")


def digest(raw):
    return hashlib.sha256(raw).hexdigest()


def canonical(obj):
    return digest(json.dumps(obj,sort_keys=True,ensure_ascii=False,separators=(",",":"),allow_nan=False).encode())


def unique(values,where):
    require(type(values) is list and values,where,"nonempty list")
    for i,v in enumerate(values):
        require(type(v) is str and v,where+"."+str(i),"nonempty string")
    require(len(values)==len(set(values)),where,"unique nonempty keys")
    return values


def parse(raw,where):
    def pairs(items):
        require(len(items)==len(dict(items)),where,"duplicate JSON key")
        return dict(items)
    def finite(s):
        require(math.isfinite(float(s)),where,"finite number")
        return float(s)
    try:
        return json.loads(raw,object_pairs_hook=pairs,parse_constant=finite,parse_float=finite)
    except (json.JSONDecodeError,UnicodeError) as exc:
        raise Invalid(f"{where}: JSON {exc}") from exc


def csv_rows(raw,where,empty=False):
    try:
        rows = list(csv.reader(io.StringIO(raw.decode()),strict=True))
    except (csv.Error,UnicodeError) as exc:
        raise Invalid(f"{where}: CSV {exc}") from exc
    require(rows and (empty or len(rows)>1),where,"empty CSV")
    columns = unique(rows[0],where)
    result = []
    for i,row in enumerate(rows[1:],2):
        require(len(row)==len(columns),where+"."+str(i),"CSV width")
        result.append(dict(zip(columns,row)))
    return result


def number(text,where):
    require(isinstance(text,str) and re.fullmatch(r"-?[0-9]+(?:\.[0-9]+)?(?:[eE][+-]?[0-9]+)?",text),
            where,"decimal token")
    return Decimal(text)


def utc(s,where):
    require(isinstance(s,str) and re.fullmatch(r"[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}Z",s),
            where,"UTC")
    try:
        return datetime.fromisoformat(s[:-1]).replace(tzinfo=timezone.utc)
    except ValueError as e:
        raise Invalid(where+": UTC calendar") from e


def equal(actual,want,path,rule="value"):
    if isinstance(want,dict):
        require(isinstance(actual,dict),path,"object "+rule)
        diff = actual.keys()^want.keys()
        if diff:
            raise Invalid(path+"."+str(sorted(diff)[0])+": keys "+rule)
        for k,v in want.items():
            equal(actual[k],v,path+"."+str(k),rule)
    elif isinstance(want,list):
        require(isinstance(actual,list) and len(actual)==len(want),path,"list "+rule)
        for i,v in enumerate(want):
            equal(actual[i],v,path+"."+str(i),rule)
    elif isinstance(want,float):
        require(type(actual) in (int,float) and math.isfinite(actual),path,"finite "+rule)
        matrix = ".vcov." in path
        tol = Decimal("1e-4" if matrix else "1e-6")
        zero = Decimal("1e-12" if matrix else "1e-10")
        a,b = Decimal(str(actual)),Decimal(str(want))
        require(abs(a)<=zero if abs(b)<zero else abs(a-b)<=abs(b)*tol,path,rule)
    else:
        require(type(actual) is type(want) and actual==want,path,rule)


# Closed records, tagged unions, maps and lists. Keep structural validation
# separate from the fixed synthetic scenario and from cross-record joins.
def shape(v, rule, path):
    if isinstance(rule,dict):
        require(type(v) is dict,path,"object")
        for k in v.keys()-rule.keys():
            raise Invalid(path+"."+str(k)+": unexpected key")
        for k,sub in rule.items():
            at=path+"."+k if path else k
            if k not in v:
                require(isinstance(sub,tuple) and sub[0]=="optional",at,"required key")
            else:
                shape(v[k],sub,at)
    elif isinstance(rule,list):
        require(type(v) is list,path,"list")
        if len(rule)>1:
            require(len(v)>=rule[1],path,"minimum length "+str(rule[1]))
        for i,x in enumerate(v):
            shape(x,rule[0],f"{path}.{i}")
    elif isinstance(rule,tuple):
        op,sub=rule[:2]
        if op=="map":
            require(type(v) is dict,path,"object")
            for k,x in v.items():
                require(type(k) is str and k,path,"string key")
                shape(x,sub,path+"."+k)
        elif op=="tag":
            require(type(v) is dict,path,"object")
            key=v.get(sub)
            require(type(key) is str and key in rule[2],path+"."+sub,"enum "+str(list(rule[2])))
            shape(v,dict(rule[2][key],**{sub:str}),path)
        elif op=="enum":
            require(type(v) is str and v in sub,path,"enum "+str(sub))
        elif op!="nullable" or v is not None:
            shape(v,sub,path)
    elif rule=="number":
        require(type(v) in (int,float) and math.isfinite(v),path,"finite number")
    elif rule=="positive":
        require(type(v) is int and v>0,path,"positive integer")
    elif rule=="index":
        require(type(v) is int and v>=0,path,"nonnegative integer")
    elif rule=="utc":
        utc(v,path)
    elif rule=="text":
        require(type(v) is str,path,"string")
    else:
        require(type(v) is rule and (rule is not str or v.strip()),path,rule.__name__)


def enum(*names):
    return ("enum",names)


def mapping(rule):
    return ("map",rule)


def optional(rule):
    return ("optional",rule)


def nullable(rule):
    return ("nullable",rule)


def alias(value,expected,path):
    require(value==expected,path,"identity alias "+expected)


PREVIEW=dict(version="positive",sha256=str)
ITEM=dict(proposal=str,content_sha256=str,base_run=str,base_run_sha256=str,preview=PREVIEW)
AUTH=dict(id=str,limit="positive",items=[ITEM,1])
REQUEST=dict(ITEM,request_id=str,authorization=str,item="index")
RUN=dict(run=str,run_sha256=str,status=enum("succeeded","failed"))
USAGE=dict(synthetic=bool,limit="positive",request=REQUEST,use=dict(REQUEST,result=RUN),
           receipt=dict(RUN,request_id=str),receipt_sha256=str,base=RUN)
DERIVATION=dict(authorization=str,item="index",request_id=str,base_run=str,base_run_sha256=str)
ARCHIVES=dict(synthetic=bool,runs=[dict(RUN,content_sha256=str,derivation=("nullable",DERIVATION)),1])
_POLICY=dict(seq="positive",at="utc",by=str)
_KEEP=dict(_POLICY,subject=str,keep_original=bool,keep_derived=bool,keep_citation=bool)
EVENT=("tag","kind",dict(restore=dict(_POLICY,settles="positive"),revoke=dict(_KEEP,reason=str),
                         license=dict(_KEEP,basis=str,expires_at=nullable("utc"))))
STEP=("tag","action",dict(request={},delete={},stop=dict(id=str),release=dict(id=str),
      terminal=dict(id=str,outcome=enum("access_revoked","failed","succeeded","cancelled","canceled","stopped"),
                    quarantined=bool)))
ACCESS=dict(synthetic=bool,clock=["utc",4],log=[EVENT,1],
            captures=[dict(batch=str,record=str,text=str,collected_at="utc"),1],
            files=[dict(path=str,kind=enum("original","fragment","copy","derived"),via=[str,1],
                        content=str,mixed=bool),1],
            erase=[str,1],interrupt="positive",later_missing=[str],replacements=mapping(str),
            running=[dict(id=str,kind=enum("job","export"),input=str)],steps=[STEP,1],
            authorization=dict(source=str,limit="positive"))

STUDY=dict(id=str,synthetic=bool)
REF=dict(study=STUDY,kind=enum("round","question","plan"),id=str,version="index",sha256=str)
OBLIGATION=dict(obligation=str,object=REF,origin_step="text",binding_sha256=str)
ROUND=dict(study=STUDY,request_id=str,question=REF,protected=bool,closed=bool)
RULING=dict(request_id=str,base_version="index",outcome=enum("keep","revise"),basis=[REF],proposals=[REF],reason=str)
NOTICE=dict(study=STUDY,batch=str,item=str,reason=str,id=str,kind=enum("decision"),status=enum("pending"),
            request_id=str,refers_to=OBLIGATION)
CHANGE=dict(lever=str,old=str,new=str)
PROPOSAL=dict(base=str,changes=[CHANGE,1])
GRANT=enum("run_authorization","tool_grant")
PENDING=dict(synthetic=bool,requests=mapping(PROPOSAL),bases=mapping(mapping(dict(old=str,values=[str,1]))),
             proposal=str,origin_step=str,required=[GRANT,1],previews=["positive",1])
DISPATCH=dict(synthetic=bool,request=dict(proposal=str,preview_attempts=["positive",1],needs=[GRANT,1],
              granted=[GRANT],amount="positive",available="index"),
              notices=[nullable(dict(requirement=GRANT,attempt=nullable("positive"),same_step=bool))])
_NODE=dict(id=str,question=str,parent=nullable(str))
STORY=dict(synthetic=bool,nodes=[("tag","kind",dict(branch=_NODE,run=_NODE,proposal=dict(_NODE,request=PROPOSAL))),1],
           merge=dict(cell=str,parents=[str,1],common_base=str,produced=[str,1]),alternate=dict(child=str,parent=str),
           archive=[str],rejections=mapping(str),seat=dict(role=enum("researcher","assistant"),participated=bool,exposed=bool),
           rounds=[dict(id=str,protected=bool,closed=bool,expanded=bool,ruling=nullable(str)),1],
           decisions=[str],notifications=[str],progress=[mapping("index")],
           away=dict(left="utc",returned="utc",completions=mapping(dict(at="utc",source=str,seq="positive"))),
           signals=[enum("heartbeat","receipt","decision","edit","preview")],support=mapping([mapping("positive"),1]))

_BASE=dict(run=str,sha256=str)
_FIXED=dict(period=[str,2],sample=str,engine=str,input_sha256=str,script_sha256=str,dependency_sha256=str,
            command=[str,1],sample_rule=str,model=dict(outcome=str,fixed_effects=[str],intercept=bool,correction=str),
            settings=dict(weights=nullable(str),products=str,cluster=str,se_type=str))
CASE=dict(base=_BASE,constraints=[dict(when=mapping(str),allow=mapping([str,1]))],
          observations=[dict(_FIXED,run=str,term=str,base=_BASE,argv=[str,2],terms=[str],
                             changes=[CHANGE],estimate="number",se=str),1])
COVERAGE=dict(synthetic=bool,term=str,fixed=_FIXED,flags=mapping(dict(terms=[str])),
              levers=[dict(id=str,target=enum("command_flag"),name=str,values=[str,1]),1],cases=mapping(CASE))

COLUMN=dict(file=str,column=enum("A","B"),spec=nullable(str),sample_period=[str,2],script=nullable(str),
            source=nullable(str),confirmed=bool,transcribed_by=optional(str),values=optional([str,3]))
_READING=dict(line="positive",field="positive",raw=str)
PROOF=dict(manifest=str,reproduced=bool,reference_sha256=str,readings=dict(estimate=_READING,se=_READING,n=_READING))
_COMMAND=dict(workdir=str,pipeline=[[str,1],1])
_SPEC=dict(sample=str,model=str,parameters=str)
_TARGET=dict(term=str,label=str)
_OUTPUT=dict(files=mapping(str),sample_file=str,spec=_SPEC,commands=mapping(_COMMAND),
             file_sha256=mapping(str),env=mapping(str),values=type(None),image=type(None))
MANIFEST=dict(schema=str,study=str,synthetic=bool,confirmation=nullable(dict(by=str,digest=str)),
              target=_TARGET,spec=_SPEC,files=[dict(path=str,role=enum("input","support","script"),
              sha256=str,rows=optional(dict(format=str))),1],
              env_probes=[dict(name=str,argv=[str,1],timeout_seconds="positive")],
              steps=[dict(_COMMAND,name=str,role=str,stdout=str,outputs=[str,1],timeout_seconds="positive"),1],
              extract=dict(block=dict(file=str,start=str,start_occurrence="positive",end=str,require=[str]),
                  estimate=dict(occurrence="positive",term_field="positive",estimate_field="positive",se_field="positive"),
                  n=dict(line=str,occurrence="positive",field="positive"),fit=[str],sample=dict(file=str,key_cols=[str,1])),
              tolerance=dict(estimate_abs=str,se_abs=str,block_abs=str),
              reference=("tag","kind",dict(output=_OUTPUT,none={})),
              derivation=optional(dict(ITEM,changes=[CHANGE],mode=enum("run"),request_id=str,
                                       authorization=str,item="index",sweep_key="text")))
OPERATION=dict(scale="number",exit=nullable(str),record=[["index",2]],sample_swap=[["index",2]],
               variation=bool,drop=nullable(str),sample=nullable(str))
_TERM=dict(name=str,factors=[dict(column=str,power="positive"),1])
_MODEL=dict(schema=str,output=str,stage=dict(step="index",stage="index"),
            base=dict(outcome=str,terms=[str,1],fixed_effects=[str,1],weights=nullable(str),sample=str,
                      inference=dict(se_type=str,cluster=str),engine=str,products=str),
            flags={"--spec":mapping(dict(terms=[str,1]))},engines=mapping(dict(probe=str,argv=[str],version=str,files=[str])),
            products=dict(table=str,key=str,lists=dict(original=dict(column=str),reselect=dict(rank_by=str,top="positive"))),
            variables=mapping(dict(source=str,column=str)),samples=mapping(dict(require=[str])),
            design=dict(intercept=bool,terms=[_TERM,1],candidates=[_TERM,1],correction=str))
_AUDIT=dict(schema=str,frame=dict(file=str,key=str),time=dict(column=str,format=str,range=[str,2]),
            candidates=dict(table=str,key=str,entity=str,time=str),sources=[dict(id=str,table=str,key=[str,1]),1])
_RULE=dict(label=str,dedupe=str,weights=str,missing=str,threshold=str,restore=str)
_LEVER=("tag","kind",dict(enum=dict(id=str,position="index",label=str,values=mapping(dict(argv=str,rule=_RULE))),
                          option=dict(id=str,flag=str,default=str,label=str,values=mapping(dict(label=str)))))
_LEVERS=dict(schema=str,study=str,step=str,stage="index",gap_exit=int,
             preview=dict(append=[str],outputs=[str]),levers=[_LEVER,2])
_EDGE={"id":str,"from":str,"to":str}
_LINEAGE=dict(schema=str,synthetic=bool,study=dict(id=str,question=str),
              branch=dict(id=str,label=str,parent=nullable(str),purpose=str),coefficient=_TARGET,rules=mapping(_RULE),
              levels=mapping(dict(file=str,key=str,unit=optional(str),columns=optional(mapping(str)))),
              theory=dict(nodes=[dict(id=str,kind=str,label=str)],edges=[dict(_EDGE,kind=str,term=str)]),
              flow=dict(nodes=[("tag","kind",dict(input=dict(id=str,file=str,key=str,label=str),
                        estimate=dict(id=str,label=str,terms=[str])))],edges=[_EDGE]),
              binds=[dict(theory=str,flow=str,relation=str)])
MODEL_DOCS={"manifest.json":MANIFEST,"model.json":_MODEL,"audit.json":_AUDIT,"levers.json":_LEVERS,
            "study.lineage.json":_LINEAGE,"records.csv":[dict.fromkeys("seq record unit text account positive".split(),str),1],
            "keys.csv":[dict(unit=str),1],"panel.csv":[dict.fromkeys("unit app month x w z x2 xw xz wt rare y".split(),"text"),1],
            "products.csv":[dict(app=str,included=str,score=str),1],"old.csv":[mapping("text"),1]}
