"""Semantic mutation census on isolated, parsed JSON fixtures."""
from collections import Counter
from contextlib import contextmanager
from copy import deepcopy
from fnmatch import fnmatchcase
import hashlib
import json
import os
from pathlib import Path
import subprocess
import sys

import check
import timeline
import study
from compare import compare


def cpu():
    """Seconds of processor time, children included. The clock on the wall also counts what else the machine does."""
    return sum(os.times()[:4])


# Explicit per-path exceptions. A path that stops surviving is an error too.
ALLOW = {}


def allow(prefix,fields,reason):
    for key in fields.split():
        ALLOW[prefix+"."+key] = reason


for key in ("a","b"):
    allow("drivers/failed.json.actions."+key,"tool_error","非空故障文字，不改故障步驟")
allow("drivers/v284.json.actions.fail","tool_error","非空故障文字，不改故障步驟")
allow("executor.json","instance_id model.name model.version tool.version","同步重綁單一模擬身份，無跨模型比較")
allow("grants.json.ordinary","id","單份普通授予按類別選取，沒有其他引用")
allow("morning.json","summary","摘要文字不影響全敗判定")
allow("notifications.json.conflict.ack","request_id","單次確認沒有重送，確認的通知版本不變")
allow("pending.json.exclude.0","reason","仍有排除說明，顯示範圍相同")
allow("pending.json.items.*","evidence.note","已讀證據同步重綁，說明文字不改事項")
for name in ("abcd","calendar","claims","cycle","failed","priority","reserve","thirty","v284"):
    allow("plans/"+name+".json.items.*","goal","未承接或跨計畫比對的說明，計算命題獨立宣告")
allow("plans/alternative.json.items.3","goal","新增方向的說明，不影響共用步驟比對")
allow("model/*/*.json.turns.*.response","text usage.input_tokens usage.output_tokens","模擬文字與詞元數不作證據，依成功呼叫計費")
allow("replay.json.actions.1.pos.viewport","x y zoom","視野原樣恢復，與樹序及分叉無關")
allow("replay.json.activity.0.payload","text","草稿文字原樣恢復")
allow("replay.json","fork.request_id","一次草稿請求，無重送")
allow("replay.json.sources","2.payload.reason 4.payload.text 6.payload.reason","原文不改決定效力或順序")
allow("study/levers.json","gap_exit preview.append preview.append.0","未做缺口退出或預覽")
allow("study/levers.json.levers.0","label","不改清洗方式")
for branch in ("app","review"):
    key = "study/"+branch+".lineage.json"
    allow(key,"branch.label branch.purpose flow.nodes.*.label theory.nodes.*.label","顯示文字不改物件鍵")
allow("study/model.json.flags.--spec.both","terms","未使用雙滯後規格")
allow("study/model.json.groupchecks.main","joint joint.4.basis.researcher.products joint.4.basis.researcher.reason joint_limit loo","兩份清單均未啟用群體重估")
allow("study/model.json.products.lists.reselect","top","兩份清單均使用原名單")
allow("study/model.json.samples.common_lag","require","兩份清單均使用原樣本")
allow("study/model.json.variables","lag_active.lag.step lag_x.lag.step","兩份模型均無滯後項")
allow("study/timing.json","month_end_days window.post window.pre","夜間劇本未計算通報事件窗口")


# Explicit file and position for every non-text exemption. Only the four
# alternative revisions have no later batch referring to their version.
for name in ("changed","same","stricter","unverified"):
    allow("plans/"+name+".json","version","仍高於來源版本，尚無後續批次引用")
for name,indices in dict(abcd=[0,1,2,3],priority=[0,1,2],reserve=[0,1,2,3],cycle=[0,1],
                         calendar=[0,1],alternative=[3],failed=[0,1],claims=[0,3,4,5,7],v284=[1,2,3,4]).items():
    for i in indices:
        allow(f"plans/{name}.json.items.{i}","checks.0.id","合法自訂命題名，沒有主張引用，逐單位求值不變")
for i in range(5):
    for branch in ("app","review"):
        allow(f"study/{branch}.lineage.json.flow.edges.{i}","id","邊名仍唯一且未被引用，端點不變")
    allow(f"study/model.json.groupchecks.main.joint.{i}","id","組名仍唯一，兩份清單均未啟用群體重估")


def mutations(obj, path=()):
    if isinstance(obj,dict) and obj:
        for k,v in obj.items():
            yield from mutations(v,path+(k,))
    elif isinstance(obj,list):
        for i,v in enumerate(obj):
            yield from mutations(v,path+(i,))
        yield path,obj[:-1] if obj else ["extra"]
    elif obj is None:
        replacements = {"selection":{"id":"$s1","sha256":"$s1_sha"},"choice":"B",
                        "calendar":"synthetic-cal","deliver_by":"submit","cluster":"app",
                        "context":dict(run="$base",map="tree",branch="base"),"weights":"weight","parent":"base",
                        "discussion":dict(task_id="demo",message_id="m1",start=0,end=1),
                        "workspace":dict(path="/work",volume_uuid="work-vol",workspace_id="synthetic-a",generation=1),
                        "stop":"2026-12-21T22:41:00Z","sleep_wake":dict(sleep="2026-12-21T22:00:00Z",
                            wake="2026-12-21T23:00:00Z",sleep_ms=3600000),
                        "night":dict(plan_id="np-0123456789abcdef",version=1,item="i2")}
        yield path,replacements.get(path[-1],"other")
    elif isinstance(obj,dict):
        yield path,{"extra":1}
    elif isinstance(obj,bool):
        yield path,not obj
    elif isinstance(obj,str):
        yield path,obj+"x"
    else:
        yield path,obj+1


def field(keys):
    return ".".join(map(str,keys))


def semantic(projection):
    # Ignore transport identity, source text, frozen anchors and restored UI state.
    def strip(x):
        if isinstance(x,list):
            return [strip(v) for v in x]
        if isinstance(x,dict):
            if "precision" in x:
                # Evaluation keys name the checks. A rename alone is not a changed finding.
                return (x["precision"],[v for k,v in x.items() if k!="precision"])
            return {k:strip(v) for k,v in x.items() if k not in {
                "instruction","anchors","inputs","id","batch","position","target","draft",
                "decision_reason","revision","summary_text","run_sha256","sha256","request_id",
                "fallback","update","suggestion","speculation","carried_from","proposal","pause_at","times"}
                and not (k=="summary" and isinstance(v,str))}
        return x
    return strip(projection)


def changed(files,name,keys,value):
    patch = {name:deepcopy(files[name])}
    obj = patch[name]
    for k in keys[:-1]:
        obj = obj[k]
    assert obj[keys[-1]]!=value
    obj[keys[-1]]=value
    if name=="executor.json":
        digest = study.canonical(patch[name])
        for key in files:
            if key.startswith("plans/"):
                patch[key]=deepcopy(files[key])
                for r in patch[key]["items"]:
                    r["executor"]=digest
        g = patch["grants.json"]=deepcopy(files["grants.json"])
        g["ordinary"]["executor_fingerprint"]=digest
        for r in g["trials"].values():
            r["executor"]=digest
    if name=="pending.json" and keys[0]=="items":
        def issue(r):
            return study.canonical({k:r[k] for k in ("study","kind","object","rule")})
        for a,b in zip(files[name]["items"],patch[name]["items"]):
            for log in patch[name]["reads"]:
                ref = log["item"]
                if ref["id"]==issue(a):
                    ref.update(id=issue(b),version=study.canonical(b["evidence"]))
    if name.startswith("study/"):
        raw = json.dumps(patch[name],ensure_ascii=False).encode()
        digest = hashlib.sha256(raw).hexdigest()
        for key in files:
            if key.endswith(".manifest.json"):
                m = patch[key] = deepcopy(files[key])
                for entry in m["files"]:
                    if entry["path"]==name[6:]:
                        entry["sha256"]=m["reference"]["file_sha256"][name[6:]]=digest
                # P01 confirmation covers target/spec/tolerance/extract only.
    return patch


@contextmanager
def parsed(files):
    old = study.read
    def lookup(p):
        return files[p.relative_to(check.ROOT).as_posix()]
    study.read = timeline.read = check.read = lookup
    try:
        yield
    finally:
        study.read = timeline.read = check.read = old


def census(test):
    start = cpu()
    files = {f.relative_to(check.ROOT).as_posix():study.read(f) for f in check.ROOT.rglob("*.json")
             if "acceptance" not in f.parts and not f.name.startswith(".")}
    original = check.compute()
    models = check.reports()
    paths = check.sources()
    clean = semantic(original)
    totals = Counter()
    used = set()
    idle = Counter()
    samples = []
    def show(name,counts):
        print(name,sum(counts.values()),*(counts[x] for x in ("reject","change","allow","survive","error")),flush=True)
    print("file total reject change allow survive error")
    for name in sorted(files):
        if name.endswith(".manifest.json") or name=="expected.json":
            continue
        counts = Counter()
        parts = name.split("/")
        inactive = parts[0]=="model" and not original["results"].get(parts[1],{}).get(Path(name).stem,{}).get("calls")
        for keys,value in mutations(files[name]):
            patch = changed(files,name,keys,value)
            case = name+"."+field(keys)
            with parsed({**files,**patch}):
                try:
                    result = check.compute(None if name.startswith("study/") else models,paths,
                                           {check.ROOT/k for k in patch})
                except study.InvalidFixture as exc:
                    if not str(exc):
                        raise
                    status = "reject"
                except Exception as exc:
                    print("ERROR",case,repr(exc))
                    status = "error"
                else:
                    status = "change" if semantic(result)!=clean else "survive"
            reason = next((k for k in ALLOW if fnmatchcase(case,k)),None)
            if status=="survive":
                if reason:
                    status = "allow"
                    used.add(reason)
                else:
                    print("survivor",case)
            elif status!="error":
                samples.append((name,keys,value,status))
                if reason:
                    test.fail("stale allowance "+case)
            counts[status]+=1
        show(name,counts)
        totals.update(counts)
        if inactive:
            idle.update(counts)
    show("idle",idle)
    show("total",totals)
    print("stale",sorted(ALLOW.keys()-used),flush=True)
    test.assertFalse(totals["error"] or totals["survive"])
    test.assertEqual(used,set(ALLOW))
    # Every individual expected leaf and every array length, not a sample.
    answer = files["expected.json"]
    compare(answer,original)
    leaves = 0
    for keys,value in mutations(answer):
        node = answer
        for k in keys[:-1]:
            node=node[k]
        k = keys[-1]
        old,node[k] = node[k],value
        try:
            with test.assertRaises(ValueError,msg=str(keys)):
                compare(answer,original)
            leaves+=1
        finally:
            node[k]=old
    changed_results = [s for s in samples if s[-1]=="change"][:30]
    rejected = [s for s in samples if s[-1]=="reject"]
    count = 30-len(changed_results)
    for name,keys,value,status in changed_results+[rejected[i*len(rejected)//count] for i in range(count)]:
        patch = changed(files,name,keys,value)
        prior = {k:(test.root/k).read_bytes() for k in patch}
        try:
            for k,obj in patch.items():
                (test.root/k).write_text(json.dumps(obj,ensure_ascii=False))
            proc = subprocess.run([sys.executable,"-I",test.root/"check.py"],text=True,capture_output=True)
            test.assertNotEqual(proc.returncode,0,(name,keys))
            test.assertIn("FAIL",proc.stderr)
            test.assertEqual("projection:" in proc.stderr,status=="change",(name,keys,proc.stderr))
        finally:
            for k,data in prior.items():
                (test.root/k).write_bytes(data)
    print("expected",leaves,"independent",30)
    test.invoke()
    test.assertLess(cpu()-start,120)
