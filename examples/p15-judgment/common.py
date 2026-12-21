"""Synthetic P15 wire helpers. No decision logic."""
from datetime import datetime
from hashlib import sha256
import json
import re


class Invalid(ValueError):
    pass


def need(ok, path, rule):
    if not ok:
        raise Invalid(f"{path} {rule}")


def encode(obj):
    return json.dumps(obj, ensure_ascii=False, sort_keys=True, separators=(",",":"),
                      allow_nan=False).encode()


def digest(obj):
    return sha256(encode(obj)).hexdigest()


def read(path):
    def unique(pairs):
        result = {}
        for key, value in pairs:
            need(key not in result, path.name+" "+key, "duplicate key")
            result[key] = value
        return result

    def bad(text):
        raise Invalid(f"{path.name} number {text} expected integer")

    try:
        return json.loads(path.read_bytes(), object_pairs_hook=unique,
                          parse_float=bad, parse_constant=bad)
    except (json.JSONDecodeError, UnicodeError) as exc:
        raise Invalid(f"{path.name} JSON {exc}") from exc


def utc(text):
    need(type(text) is str and re.fullmatch(r"[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}Z",text),
         "at", "UTC")
    try:
        return datetime.strptime(text,"%Y-%m-%dT%H:%M:%SZ")
    except ValueError as exc:
        raise Invalid("at UTC date") from exc


def select(obj, key):
    for part in key.split("."):
        if isinstance(obj,list):
            need(part.isdigit() and int(part)<len(obj),key,"index")
            obj = obj[int(part)]
        else:
            need(isinstance(obj,dict) and part in obj,key,"missing field")
            obj = obj[part]
    return obj
