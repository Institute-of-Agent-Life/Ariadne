"""Strict P11 values, independent of synthetic scenarios."""
from datetime import datetime
from decimal import Decimal
import re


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
