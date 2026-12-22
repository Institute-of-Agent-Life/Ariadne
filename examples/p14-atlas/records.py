"""Fixed references and append-only synthetic P14 streams."""
from hashlib import sha256
import json

KEY = ("study", "kind", "id", "version")


def require(ok, message):
    if not ok:
        raise ValueError(message)


def digest(value):
    return sha256(json.dumps(value, ensure_ascii=False, sort_keys=True,
                             separators=(",", ":"), allow_nan=False).encode()).hexdigest()


def reference(obj):
    return dict({k: obj[k] for k in KEY}, sha256=digest(obj["content"]))


def add(doc, kind, name, content, version=1, study="甲"):
    key = study + name + str(version)
    objects = doc.setdefault("objects", {})
    require(key not in objects, key + " duplicate")
    objects[key] = dict(study=study, kind=kind, id=name, version=version, content=content)
    return reference(objects[key])


def resolve(doc, ref, field, kind=None):
    require(type(ref) is dict and set(ref) == set(KEY) | {"sha256"} and
            type(ref["version"]) is int and ref["version"] >= 0, field + " Ref")
    key = ref["study"] + ref["id"] + str(ref["version"])
    obj = doc["objects"].get(key)
    require(obj and all(obj[k] == ref[k] for k in KEY), field + " not_found " + key)
    require(not kind or ref["kind"] == kind, field + " kind " + str(kind))
    require(reference(obj) == ref, field + " sha256 " + key)
    return obj["content"]


def check_refs(doc):
    used = set()

    def visit(node, path):
        if isinstance(node, dict):
            if "sha256" in node:
                resolve(doc, node, path)
                used.add(node["study"] + node["id"] + str(node["version"]))
            else:
                for k, v in node.items():
                    visit(v, path + "." + k)
        elif isinstance(node, list):
            for i, value in enumerate(node):
                visit(value, path + "." + str(i))

    visit(doc, "")
    for key, obj in doc.get("objects", {}).items():
        require(type(obj["version"]) is int and key == obj["study"] + obj["id"] + str(obj["version"]),
                "objects." + key + " identity")
        require(key in used, "objects." + key + " unreferenced")


def stream(events, field, actors=("researcher",)):
    require(type(events) is list and events, field + " empty")
    for i, event in enumerate(events, 1):
        label = f"{field}.{i-1}"
        require(type(event) is dict and type(event.get("seq")) is int and event["seq"] == i,
                label + " seq")
        require(event.get("actor") in actors, label + " actor")
        require(event.get("op"), label + " op")
        yield event


def events(*rows):
    return [dict(seq=i, actor="researcher", op=op, **data)
            for i, (op, data) in enumerate(rows, 1)]
