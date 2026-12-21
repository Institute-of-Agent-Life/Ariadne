"""Strict P11 values, independent of synthetic scenarios."""
from datetime import datetime
from decimal import Decimal
import re
import hashlib
import json


class Invalid(ValueError):
    pass


def need(ok, field, rule):
    if not ok:
        raise Invalid(f"{field} {rule}")


def integer(x, field):
    need(type(x) is int,field,"integer")
    return x


def number(x, field):
    need(type(x) is str and re.fullmatch(r"-?(?:0|[1-9][0-9]*)(?:\.[0-9]+)?(?:[eE][+-]?[0-9]+)?",x),
         field,"decimal token")
    d=Decimal(x)
    need(d.is_finite(),field,"finite")
    return d


def utc(x, field):
    need(type(x) is str and re.fullmatch(r"[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}Z",x),
         field,"UTC")
    try:
        return datetime.strptime(x,"%Y-%m-%dT%H:%M:%SZ")
    except ValueError as exc:
        raise Invalid(field+" UTC date") from exc



def digest(data):
    return hashlib.sha256(data).hexdigest()


def canonical(x):
    return json.dumps(x,ensure_ascii=False,sort_keys=True,separators=(",",":"),allow_nan=False).encode()


def complete_token(text,quote):
    # A quoted number must include its sign, decimal part and percent suffix.
    numeric=re.compile(r"[+−-]?[0-9]+(?:\.[0-9]+)?[%％]?")
    for match in re.finditer(re.escape(quote),text):
        if quote and not any(n.start()<edge<n.end() for n in numeric.finditer(text)
                             for edge in match.span()):
            return True
    return False



def eligible(label, path):
    need(label is not None,path,"judge_first")


def ref(kind, key, version, content, study="p11"):
    return dict(study=dict(id=study,synthetic=True),kind=kind,id=key,version=version,
                sha256=digest(canonical(content)))
