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
