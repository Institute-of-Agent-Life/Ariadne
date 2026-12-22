"""Rebuild synthetic hypothesis versions and freeze the associated rejection references."""
from hashlib import sha256
import json
import runpy
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parent


def checksum(obj):
    raw = json.dumps(obj,sort_keys=True,separators=(",",":"),ensure_ascii=False).encode()
    return sha256(raw).hexdigest()


def save(path,obj):
    path.parent.mkdir(parents=True,exist_ok=True)
    path.write_text(json.dumps(obj,ensure_ascii=False,indent=2)+"\n",encoding="utf8")


def generate():
    app = ROOT.parent/"p07-app"
    oracle = runpy.run_path(str(app/"check.py"))
    path = ROOT/"reasoning.json"
    case = json.loads(path.read_bytes())
    decisions = {r["id"]:r for r in case["decisions"]}
    source_bytes = (app/"hypotheses.json").read_bytes()
    oracle["hypothesis_sources"](json.loads(source_bytes,parse_float=oracle["Decimal"]),decisions)
    # Serialize the same validated bytes using the original JSON number format.
    cases = {row["id"]:row for row in json.loads(source_bytes)}
    refs = {}
    for rid,hid,source,key in [("r1","h1","positive","reason_binding"),
                                ("r2","h2","wide","withdrawn_reason_binding")]:
        file = ROOT/"hypotheses"/hid/"v1.json"
        version = {k:v for k,v in cases[source].items() if k not in ("id","spec")}
        save(file,dict(synthetic=True,**version))
        target = dict(kind="hypothesis",id=hid,version=1,sha256=sha256(file.read_bytes()).hexdigest())
        rejection = decisions[rid]
        rejection.update(target=target,inputs=[target],claim_sha256=checksum(target))
        scope = {k:rejection[k] for k in ("target","claim_sha256","impact")}
        case[key] = dict(decision=rid,decision_sha256=checksum(rejection),scope=scope)
        dossier = dict(case[key],reasons=case["reasons"],considered=case["considered"])
        refs[rid] = dict(decision=rid,decision_sha256=checksum(rejection),
                         reasons_version=1,reasons_sha256=checksum(dossier))
    for request in case["requests"]:
        request["rejection"] = refs[request["decision"]]
    save(path,case)
    names = ("question.json","answers.json","assist/scenarios.json","reasoning.json","leaks.json")
    hashes = {name:checksum(json.loads((ROOT/name).read_bytes())) for name in names}
    save(ROOT/"bindings.json",dict(synthetic=True,files=hashes))


if __name__=="__main__":
    try:
        generate()
    except (ValueError,KeyError,TypeError) as err:
        sys.exit("FAIL "+str(err))
