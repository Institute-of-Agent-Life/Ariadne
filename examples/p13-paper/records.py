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


def canonical(obj):
    return json.dumps(obj,ensure_ascii=False,sort_keys=True,separators=(",",":"),allow_nan=False).encode()


def read(path):
    return loads(path.read_bytes(),str(path))


def loads(raw,path):
    def unique(pairs):
        result={}
        for k,v in pairs:
            need(k not in result,str(path)+"."+k+" duplicate key")
            result[k]=v
        return result
    def invalid(token):
        raise ValueError(str(path)+" nonfinite "+token)
    try:
        def finite(value):
            import math
            result=float(value)
            need(math.isfinite(result),path+" nonfinite "+value)
            return result
        return json.loads(raw,object_pairs_hook=unique,parse_constant=invalid,parse_float=finite)
    except (UnicodeError,json.JSONDecodeError) as e:
        raise ValueError(str(path)+" JSON "+str(e)) from e


def decimal(s,field):
    need(type(s) is str and re.fullmatch(r"[+-]?[0-9]+(?:\.[0-9]+)?(?:[Ee][+-]?[0-9]+)?",s),
         field+" decimal token")
    return Decimal(s)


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
