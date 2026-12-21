"""Semantic mutation census on isolated, parsed JSON fixtures."""
from collections import Counter, defaultdict
from contextlib import contextmanager
from copy import deepcopy
import hashlib
import json
from pathlib import Path
import subprocess
import sys
import time

import check
import timeline
import study
from compare import compare

# Explicit per-path exceptions. A path that stops surviving is an error too.
ALLOW = {}


def allow(prefix,fields,reason):
    for key in fields.split():
        ALLOW[prefix+"."+key] = reason


allow("drivers.actions","a.tool_error b.tool_error fail.tool_error","非空故障文字，仍在同一工具失敗")
allow("executor.json","instance_id model.name model.version tool.version","同步更新全部指紋後仍是同一模擬通道，無跨身份比較")
allow("grants.json.ordinary","id","普通授予只有一份，試例以 grant 類別選取")
allow("grants.json.ordinary.limits","max_micros max_minutes","放寬未耗盡的普通唯讀額度，綁定拒絕不變")
for role in ("executed","idle"):
    prefix = "model."+role+".*.turns.[].response"
    allow(prefix,"text","工具參數以外的模擬文字，不作證據")
    allow(prefix+".usage","input_tokens output_tokens","按成功呼叫收費，未按詞元計價")
allow("morning.json","summary","全敗時任意摘要均只列推測")
allow("notifications.json.conflict.ack","request_id","同一版本只有一次確認，合法請求號無重送")
allow("pending.json.exclude.[]","reason","非空的顯示排除說明，未更動被排除者")
allow("pending.json.items.[]","evidence.note","說明與已讀版本同步更新，單位及事項相同")
allow("plans.items.[].exit.[]","count","較嚴門檻由二升三，承接的一條命中仍不足")
allow("replay.json.actions.[].pos","filters viewport.x viewport.y viewport.zoom","暫停視野原樣恢復，與事件排序、分叉無關")
allow("replay.json.activity.[].payload","text","草稿內容原樣恢復，編輯位置與樹序不變")
allow("replay.json","fork.request_id","單次草稿請求無重送，基準不變")
allow("replay.json.sources.[].payload","reason text","顯示原文，決定效力與版本順序不變")
allow("study/levers.json","gap_exit preview.append preview.append.[]","本例只提案，未執行預覽或缺口退出")
allow("study/levers.json.levers.[]","label","名稱不參與 dedupe 取值")
allow("study/lineage","branch.label branch.purpose flow.nodes.[].label theory.nodes.[].label","顯示文案，定位取物件鍵")
allow("study/lineage.flow.edges.[]","id","無外部引用的唯一邊名，端點未變")
allow("study/model.json.flags.--spec.both","terms","兩份清單均未使用雙滯後規格")
allow("study/model.json.groupchecks.main","joint joint.[].basis.researcher.products joint.[].basis.researcher.reason joint.[].id joint_limit loo","兩份清單均未啟用群體重估")
allow("study/model.json.products.lists.reselect","top","兩份清單均使用原名單")
allow("study/model.json.samples.common_lag","require","兩份清單均使用原樣本")
allow("study/model.json.variables","lag_active.lag.step lag_x.lag.step","兩份模型均無滯後項")
allow("study/timing.json","month_end_days window.post window.pre","夜間劇本未計算通報事件窗口")


def mutations(obj, path=(), every=False):
    if isinstance(obj,dict) and obj:
        for k,v in obj.items():
            yield from mutations(v,path+(k,),every)
        return
    if isinstance(obj,list):
        if obj:
            seen = set()
            for i,v in enumerate(obj):
                for keys,new in mutations(v,path+(i,),every):
                    token = field(keys)
                    # Also exercise boundary values that are not in the first row.
                    boundary = ((keys[-1]=="remaining" and isinstance(v,dict) and v.get("explained"))
                                or (keys[-1]=="shake_core" and new==2)
                                or (keys[-1]=="idle_seconds" and new==301))
                    if every or token not in seen or boundary:
                        seen.add(token)
                        yield keys,new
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
    return ".".join("[]" if isinstance(k,int) else k for k in keys)


def semantic(projection):
    # Ignore transport identity, source text, frozen anchors and restored UI state.
    def strip(x):
        if isinstance(x,list):
            return [strip(v) for v in x]
        if isinstance(x,dict):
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
    start = time.monotonic()
    files = {f.relative_to(check.ROOT).as_posix():study.read(f) for f in check.ROOT.rglob("*.json")
             if "acceptance" not in f.parts and not f.name.startswith(".")}
    original = check.compute()
    models = check.reports()
    paths = check.sources()
    clean = semantic(original)
    groups = defaultdict(list)
    samples = []
    raw = Counter()
    for name in sorted(files):
        if name.endswith(".manifest.json") or name=="expected.json":
            continue
        parts = name.split("/")
        group = "study/lineage" if name.endswith(".lineage.json") else name
        if parts[0] in ("model","plans","drivers","probe"):
            group = parts[0]
        if group=="model":
            outcome = original["results"].get(parts[1],{}).get(Path(name).stem,{})
            group += (".executed." if outcome.get("calls") else ".idle.")+parts[1]
        for keys,value in mutations(files[name]):
            patch = changed(files,name,keys,value)
            case = group+"."+field(keys)
            with parsed({**files,**patch}):
                try:
                    result = check.compute(None if name.startswith("study/") else models,paths,
                                           {check.ROOT/k for k in patch})
                except study.InvalidFixture as exc:
                    if not str(exc):
                        raise
                    status = "reject"
                except Exception as exc:
                    print("ERROR",name,field(keys),repr(exc))
                    status = "error"
                else:
                    status = "change" if semantic(result)!=clean else "survive"
            raw[status]+=1
            groups[case].append(status)
            if status in ("reject","change"):
                samples.append((name,keys,value,status))
    labels = {}
    inert=set()
    for case,results in groups.items():
        # Test each model subdirectory separately. Only the three metadata
        # exemptions are shared between subdirectories with the same role.
        identity = case
        if case.startswith("model."):
            parts = case.split(".")
            parts[2]="*"
            identity = ".".join(parts)
        label = ("error" if "error" in results else "reject" if "reject" in results else
                 "change" if "change" in results else "allow" if identity in ALLOW else "survive")
        labels[case]=label
        if label in ("allow","survive"):
            inert.add(identity)
            if label=="survive":
                print("survivor",case)
        elif identity in ALLOW:
            test.fail("stale allowance "+case)
    print("inputs",sum(raw.values()),raw,flush=True)
    for title,prefix in (("total",""),("idle","model.idle.")):
        summary = Counter(label for case,label in labels.items() if case.startswith(prefix))
        print(title,sum(summary.values()),"reject",summary["reject"],"change",summary["change"],
              "allow",summary["allow"],"survive",summary["survive"],"error",summary["error"],flush=True)
    print("unlisted",sorted(inert-ALLOW.keys()),"stale",sorted(ALLOW.keys()-inert),flush=True)
    test.assertNotIn("error",labels.values())
    test.assertEqual(inert,set(ALLOW))
    # Every individual expected leaf and every array length, not a sample.
    answer = files["expected.json"]
    compare(answer,original)
    leaves = 0
    for keys,value in mutations(answer,every=True):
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
    for i in range(30):
        name,keys,value,status = samples[i*len(samples)//30]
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
    test.assertLess(time.monotonic()-start,120)
