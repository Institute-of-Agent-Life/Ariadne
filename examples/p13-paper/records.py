"""Strict offline readers and P13 record contracts. No scenario constants."""
import csv
from decimal import Decimal
from fractions import Fraction
from hashlib import sha256
import io
import json
import re

from revision import need


def sha(data):
    return sha256(data).hexdigest()


def plain(value):
    """Write a Decimal as a JSON number only when the binary float holds the same value."""
    need(type(value) is Decimal and Decimal(repr(float(value)))==value,"JSON number "+str(value)+" not exact")
    return float(value)


def canonical(obj):
    return json.dumps(obj,ensure_ascii=False,sort_keys=True,separators=(",",":"),allow_nan=False,default=plain).encode()


class Token(str):
    """A JSON number as written. Resolved once its field is known."""


def numbers(value,path):
    """Fractions become exact Decimals. No number passes through a binary float."""
    if type(value) is dict:
        return {k:numbers(v,path+"."+k) for k,v in value.items()}
    if type(value) is list:
        return [numbers(v,path+"."+str(i)) for i,v in enumerate(value)]
    if type(value) is Token:
        need(value not in ("NaN","Infinity","-Infinity"),path+" nonfinite "+value)
        exact=decimal(str(value),path)
        return int(value) if re.fullmatch("-?[0-9]+",value) else exact
    return value


def read(path):
    return loads(path.read_bytes(),str(path))


def loads(raw,path):
    def unique(pairs):
        result={}
        for k,v in pairs:
            need(k not in result,str(path)+"."+k+" duplicate key")
            result[k]=v
        return result
    try:
        value=json.loads(raw,object_pairs_hook=unique,parse_constant=Token,parse_float=Token,parse_int=Token)
    except (UnicodeError,json.JSONDecodeError) as e:
        raise ValueError(str(path)+" JSON "+str(e)) from e
    return numbers(value,str(path))


def decimal(s,field):
    need(type(s) is str and re.fullmatch(r"[+-]?[0-9]+(?:\.[0-9]+)?(?:[Ee][+-]?[0-9]+)?",s),
         field+" decimal token")
    mantissa,_,exponent=s.lower().partition("e")
    significant=mantissa.lstrip("+-").replace(".","").lstrip("0")
    power=exponent.lstrip("+-0")
    need(len(significant)<=400 and len(power)<=3 and int(power or 0)<=400,field+" decimal range")
    try:
        return Decimal(s)
    except ArithmeticError as exc:
        raise ValueError(field+" decimal range") from exc


def csv_rows(path,header):
    try:
        rows=list(csv.reader(io.StringIO(path.read_bytes().decode(),newline=""),strict=True))
    except (UnicodeError,csv.Error) as exc:
        raise ValueError(str(path)+" CSV "+str(exc)) from exc
    need(len(rows)>1 and rows[0]==header and len(set(header))==len(header) and all(header),
         str(path)+" unique header / rows")
    for i,row in enumerate(rows[1:],1):
        need(len(row)==len(header),str(path)+"."+str(i)+" width")
    return rows[1:]


def scores(path,measurement=True):
    header=["unit","numerator","denominator"]+(["undetermined"] if measurement else [])+["score"]
    if measurement:
        header.append("measurement")
    rows=csv_rows(path,header)
    result=[]
    units=set()
    for i,row in enumerate(rows,1):
        r=dict(zip(header,row))
        where=path.name+"."+str(i)+"."
        need(r["unit"].strip() and r["unit"] not in units,where+"unit unique")
        units.add(r["unit"])
        for k in ("numerator","denominator","undetermined"):
            if k in r:
                need(re.fullmatch("[0-9]+",r[k]),where+k+" integer")
        a,b=int(r["numerator"]),int(r["denominator"])
        need(0<=a<=b and b>0 and int(r.get("undetermined","0"))==0,where+"counts")
        need(Fraction(decimal(r["score"],where+"score"))==Fraction(a,b),where+"score numerator/denominator")
        result.append(r)
    return result


def shape(obj,schema,path):
    """Exact records, homogeneous lists/maps, tuples, literal sets and scalar types."""
    if isinstance(schema,dict):
        need(type(obj) is dict,path+" object type")
        if "*" in schema:
            need(obj,path+" nonempty mapping")
            for k,v in obj.items():
                need(isinstance(k,str) and k.strip(),path+" key")
                shape(v,schema["*"],path+"."+k)
        else:
            for k,child in schema.items():
                need(k in obj,path+"."+k+" required")
                shape(obj[k],child,path+"."+k)
            need(not obj.keys()-schema.keys(),path+" extra "+str(sorted(obj.keys()-schema.keys())))
    elif isinstance(schema,(list,tuple)):
        need(type(obj) is list,path+" list type")
        if not schema:
            need(not obj,path+" empty list")
        if isinstance(schema,tuple):
            need(len(obj)==len(schema),path+" tuple length")
        for i,v in enumerate(obj):
            shape(v,schema[i] if isinstance(schema,tuple) else schema[0],path+"."+str(i))
    elif isinstance(schema,set):
        need(any(type(obj)==type(x) and obj==x for x in schema),path+" enum")
    elif isinstance(schema,type):
        need(type(obj)==schema,path+" "+schema.__name__+" type")
        if schema is str:
            need(obj.strip(),path+" nonempty")
    else:
        schema(obj,path)


def digest_field(v,path):
    need(type(v) is str and re.fullmatch("[0-9a-f]{64}",v),path+" sha256 syntax")


def nullable(s):
    def check(v,path):
        if v is not None:
            shape(v,s,path)
    return check


def sequence(events,where):
    need(type(events) is list and events,where+" nonempty log")
    seen={}
    for i,event in enumerate(events):
        field=where+"."+str(i)
        need(type(event) is dict and type(event.get("seq")) is int and
             type(event.get("op")) is str,field+" seq/op type")
        seq=event["seq"]
        if seq in seen:
            need(canonical(event)==seen[seq],field+" seq conflicting replay")
            continue
        need(seq==len(seen)+1,field+" seq order")
        seen[seq]=canonical(event)
        yield event


STUDY=dict(id=str,synthetic={True})
REF=dict(study=STUDY,kind=str,id=str,version=int,sha256=digest_field)


def reference(ref,path,kind=None):
    shape(ref,REF,path)
    need(ref["version"]>=0 and (not kind or ref["kind"]==kind),path+" version/kind")
    return ref["id"]


def resolve(ref,registry,path,kind=None):
    key=reference(ref,path,kind)
    need(registry.get(key)==ref,path+" unresolved Ref "+key)
    return key


def locator(loc,path):
    shape(loc,dict(ref=REF,locator=dict),path)
    fields={"comparison":dict(table={"cells","steps","total"},key=str,field=str),
            "measurement":dict(row=str,column=str),"report":dict(term=str,field=str),
            "output":dict(path=str,sha256=digest_field)}
    where=loc["locator"]
    need(len(where)==1 and where.keys()<=fields.keys(),path+" locator")
    kind=next(iter(where))
    schema=fields[kind].copy()
    if kind=="comparison" and isinstance(where[kind],dict) and where[kind].get("table")=="total":
        schema.pop("key")
    shape(where[kind],schema,path+"."+kind)
    reference(loc["ref"],path+".ref","run" if kind in ("output","report") else kind)



def checked(where):
    """Turn malformed nested records into a labelled contract error for API callers."""
    from functools import wraps
    def decorate(fn):
        @wraps(fn)
        def guarded(*args,**kwargs):
            try:
                return fn(*args,**kwargs)
            except (KeyError,IndexError,TypeError,AttributeError,StopIteration,ArithmeticError) as exc:
                raise ValueError(where+"."+fn.__name__+" invalid field or reference "+str(exc)) from exc
        return guarded
    return decorate


# The step name declared by the baseline manifest that runs estimate.py.
ESTIMATE_STEP="estimate"


def archive(folder,run,checksum,*,base=False):
    """Read a P01 snapshot. The receipt digest and output digests cover raw bytes."""
    where=str(folder)+"/run.json"
    need((folder/"run.json").is_file(),where+" missing")
    raw=(folder/"run.json").read_bytes()
    info=loads(raw,where)
    need(type(info) is dict,where+" object")
    need(info.get("run_id")==run,where+".run_id binding")
    need(sha(raw)==checksum,where+" run_sha256")
    need(info.get("status")=="succeeded",where+".status succeeded")
    paths={}
    for section,extra in (("files","role"),("outputs","step")):
        rows=info.get(section)
        need(type(rows) is list and (rows or base and section=="outputs"),where+"."+section+" list")
        index={}
        for i,row in enumerate(rows):
            field=where+"."+section+"."+str(i)
            need(type(row) is dict,field+" object")
            path=row.get("path")
            need(type(path) is str and not {"",".",".."} & set(path.split("/")) and path not in index,
                 field+".path unique relative path")
            shape(row.get(extra),str,field+"."+extra)
            digest_field(row.get("sha256"),field+".sha256")
            file=folder/section/path
            if section=="files" and not file.is_file():
                file=folder/"evidence"/section/path
            need(file.is_file(),field+".path "+path+" missing")
            need(sha(file.read_bytes())==row["sha256"],field+".sha256 "+path+" bytes")
            index[path]=row
        paths[section]=index
    if base:
        return paths["files"]
    outputs=paths["outputs"]
    heads={"membership":["record","unit","kept","weight"],"sample":["unit"],
           "unit":["unit","numerator","denominator","score"]}
    tables={}
    hashes={}
    for name,header in heads.items():
        path="out/"+name+".csv"
        need(path in outputs,where+".outputs missing "+path)
        file=folder/"outputs"/path
        hashes[name]=outputs[path]["sha256"]
        if name=="unit":
            try:
                columns=next(csv.reader(io.StringIO(file.read_bytes().decode())))
            except (StopIteration,UnicodeError,csv.Error) as exc:
                raise ValueError(str(file)+" header") from exc
            need(columns[:4]==header,str(file)+" required columns")
            rows=csv_rows(file,columns)
            variables={row[0]:dict(zip(columns,row)) for row in rows}
            need(len(variables)==len(rows),str(file)+" unit unique")
            tables[name]=[row[:4] for row in rows]
        elif name=="membership":
            rows=csv_rows(file,header)
            for i,row in enumerate(rows):
                for j in (2,3):
                    need(re.fullmatch("[0-9]+",row[j]),str(file)+"."+str(i)+"."+header[j]+" integer")
                    row[j]=int(row[j])
            tables[name]=rows
        else:
            tables[name]=csv_rows(file,header)
    sample=[row[0] for row in tables["sample"]]
    need(len(set(sample))==len(sample) and set(sample)<=variables.keys(),where+" sample.csv unit.csv unit join")
    need("out/report.json" in outputs,where+".outputs report.json")
    path=folder/"outputs/out/report.json"
    report=read(path)
    need(type(report) is dict,str(path)+" object")
    for k,typ in (("term",str),("n",int)):
        shape(report.get(k),typ,str(path)+"."+k)
    need(type(report.get("estimate")) in (int,Decimal),str(path)+".estimate number")
    need(type(report.get("se")) in (int,Decimal),str(path)+".se number")
    values=[decimal(row[3],str(folder)+" unit.csv.score") for row in tables["unit"]]
    n=len(values)
    if n>1:
        mean=sum(values)/n
        se=(sum((v-mean)**2 for v in values)/(n*(n-1))).sqrt()
        need(abs(se-decimal(str(report["se"]),str(path)+".se"))<=Decimal("1e-12"),str(path)+".se sample error")
    estimate=str(report["estimate"])
    decimal(estimate,str(path)+".estimate")
    products={"out/report.json"}|{"out/"+name+".csv" for name in heads}
    for i,row in enumerate(info["outputs"]):
        need(row["path"] not in products or row["step"]==ESTIMATE_STEP,
             where+".outputs."+str(i)+".step "+row["step"]+" is not the estimate step")
    if "steps" in info:
        need(ESTIMATE_STEP in [row["name"] for row in info["steps"]],where+".steps estimate missing")
    return dict(run=run,run_sha256=checksum,outputs=hashes,tables=tables,
                inputs=[dict(path=k,sha256=v["sha256"]) for k,v in paths["files"].items() if v["role"]=="input"],
                variables=[variables[k] for k in sample],term=report["term"],n=report["n"],estimate=estimate)
