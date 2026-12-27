"""Synthetic P11 semantic mutations, separately keyed by file and leaf."""
from collections import Counter
from copy import deepcopy
from decimal import Decimal
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import unittest


def cpu():
    """Seconds of processor time, children included. The clock on the wall also counts what else the machine does."""
    return sum(os.times()[:4])


ROOT=Path(__file__).resolve().parent
sys.dont_write_bytecode=True
sys.path.insert(0,str(ROOT))
import check
from report import tests


ALLOW={
    "unknown1.csv.0.text":"第一檔匿名評論加字不建立可靠標識，臨時鍵仍由批次、檔序與行號決定",
    "unknown2.csv.0.text":"第二檔匿名評論加字既不與第一檔對齊，也不在五月凍結窗口內",
    "rules.json.locked.reason":"原理由仍非空，僅詳情顯示的原話不同，鎖定與去向不變",
}
COLUMNS=("total","semantic","changed","allowed","survived","exception")


def mutations(v,path=()):
    if isinstance(v,dict):
        if not v:
            yield path,{"extra":1}
        for k,child in v.items():
            yield from mutations(child,path+(k,))
        return
    if isinstance(v,list):
        for i,child in enumerate(v):
            yield from mutations(child,path+(i,))
        other=v[:-1] if v else ["extra"]
    elif v is None:
        other="filled"
    elif isinstance(v,bool):
        other=not v
    elif isinstance(v,str):
        other=v+"x"
    else:
        other=v+1
    yield path,other


def modified(obj,path,value):
    if not path:
        return value
    new=obj.copy()
    field=path[0]
    new[field]=modified(new[field],path[1:],value)
    return new


def refresh(data,name,path):
    if name=="labels.json" and path[0]=="judgments":
        obj=data[name]=deepcopy(data[name])
        for link,decision in zip(obj["group"]["judgments"],obj["judgments"]):
            link["sha256"]=check.digest(check.canonical(decision))
    if name=="bounds.json" and path[0]=="decisions":
        obj=data[name]=deepcopy(data[name])
        for case in obj["cases"]:
            for c in case["constraints"]:
                if "event" in c:
                    c["event"]["sha256"]=check.digest(check.canonical(obj["decisions"][c["item"]]))
    if name=="audit.json" and "candidates" in path and "review" not in path:
        obj=data[name]=deepcopy(data[name])
        for c in obj[path[0]][path[1]]["candidates"]:
            if isinstance(c,dict) and c.get("review"):
                c["review"]["candidate_sha256"]=check.digest(check.canonical(
                    {k:c[k] for k in ("item","by","reason")}))
    if name=="raw.json" and path[0]=="schemas" and data[name]["schemas"]:
        obj=data[name]=deepcopy(data[name])
        obj["frozen"]["schema_sha256"]=check.digest(check.canonical(obj["schemas"][0]))
    if name=="rules.json" and path[0] in ("language","labels","order","steps","exclusive"):
        obj=data[name]=deepcopy(data[name])
        body={k:obj[k] for k in ("language","labels","order","steps","exclusive")}
        for row in [obj]+obj["actions"]+obj["adoptions"]:
            row["ruleset"]["sha256"]=check.digest(check.canonical(body))
    if name.endswith("/features.csv"):
        manifest=name.replace("features.csv","manifest.json")
        m=data[manifest]=deepcopy(data[manifest])
        sha=check.digest(check.export(data[name]))
        m["files"][0]["sha256"]=m["reference"]["file_sha256"]["features.csv"]=sha
    if name.endswith("/manifest.json"):
        m=data[name]=deepcopy(data[name])
        if path[0] in ("target","spec","tolerance","extract"):
            m["confirmation"]["digest"]=check.digest(check.canonical(
                {k:m[k] for k in ("target","spec","tolerance","extract")}))
        if path[0]=="files":
            for f in m["files"]:
                if f["path"] in m["reference"]["file_sha256"]:
                    m["reference"]["file_sha256"][f["path"]]=f["sha256"]


def mutation(data,name,path,value):
    new=dict(data)
    new[name]=modified(data[name],path,value)
    refresh(new,name,path)
    return new


def conclusions(result):
    # The original reason is a required display assertion, not independent evidence.
    return dict(result,rules={k:v for k,v in result["rules"].items() if k not in ("locked_reason","conflicts")})


def verdict(data,original):
    try:
        result=check.derive(data)
    except check.Invalid as exc:
        return "semantic",str(exc)
    return ("changed" if conclusions(result)!=conclusions(original) else "survived"),""


def inactive_paths():
    """Exact exceptions to the second, premise-free, single-mutation census."""
    entries=dict(ALLOW)
    def add(name,paths,why):
        for path in paths.split():
            entries[name+".json."+path]=why

    add("raw","batches.1.expected_pages batches.1.received_pages.0 batches.1.truncated",
        "仍缺一頁，不能推定刪除")
    add("raw","batches.3.expected_pages batches.3.received_pages","截斷仍成立，覆蓋不完整")
    add("raw","batches.4.expected_pages batches.4.truncated batches.4.failures","仍缺第二頁，覆蓋不完整")
    add("raw","product.0.name product.0.platform_id product.0.developer "
        "product.1.name product.1.platform_id product.1.developer","改動後產品鍵仍不同，仍分兩段")
    add("windows","exchange.0","同一左鍵的另一右行與 b 對調，錯鍵集合仍是 a、b")
    add("windows","units.x.8 units.z.10","末筆改為未占用的行號，不在合併對中，計數相同")
    add("labels","records.r1 records.r2","引文以外加字，原證據範圍和已作判斷仍有效")
    add("labels","records.r3 records.r4 records.r5 records.r6 records.r7 records.r8",
        "此項未作身份依據，既有判斷不由原文重新分類")
    add("labels","group.version group.judgments.0.id","改動識別不影響連通成員和代表")
    add("labels","record_versions.r3 record_versions.r4 record_versions.r5 record_versions.r6 "
        "record_versions.r7 record_versions.r8","不在身份判斷的兩筆記錄內")
    add("bounds","versions","刪去未被任何約束採用的備用版本")
    add("rules","rows.0.language rows.0.text rows.0.group rows.0.score","仍在語言範圍外")
    add("rules","rows.1.text rows.1.group rows.1.score","例外先於下游規則")
    add("rules","rows.2.text rows.2.group rows.2.score","仍命中剔除詞，未交給去重")
    add("rules","rows.3.text rows.4.text rows.5.text rows.6.text rows.7.text "
        "comments.m1 comments.m2 comments.m3 comments.new","加字未改變任何條件詞命中")
    add("rules","rows.4.group rows.5.group rows.7.group swap.2.g","改名後仍是單項組")
    add("rules","rows.5.score rows.6.score rows.7.score","加一未改變代表、衝突或腳本門檻")
    add("rules","swap.0.h","A 在 h 步之前已被剔除")
    add("rules","swap.0.rank swap.1.rank swap.2.rank","同分按項目鍵決定，代表仍相同")
    add("audit","policy.min_n","非空批的比例抽量都超過 2")
    add("audit","baseline.total","基準英語數為零，比例仍為零")
    add("audit","empty.0.seed","空批沒有抽選")
    for series,indices in (("large",range(5)),("small",range(3)),("pending",[0])):
        for i in indices:
            base=f"{series}.{i}.candidates"
            add("audit",base,"刪去最後的備選者後仍足額，已選次序不變")
            for j in (1,2,3,4,5):
                if (series,i,j) in (("large",4,2),("small",0,5)):
                    continue
                add("audit",f"{base}.{j}.item","候補項位置變動，既未入選也未與其他候選重複")
    add("sample","accounts.a accounts.b accounts.c accounts.d accounts.e accounts.f accounts.g accounts.h "
        "accounts.i accounts.j","帳號仍互異，翻譯連結與排除集合相同")
    add("sample","zero.0 zero.2","非零層加一不改變唯一的零抽量層")
    add("journal","text.x","尚未判斷的原句，沒有引用")
    add("journal","attempts.6.items attempts.6.definition","殘行未落盤，沒有任何狀態更新")
    add("journal","callers.A.id callers.B.id callers.bot.id","更換登記識別但角色不變，作者按角色寫入")
    for v in (0,1):
        for k in ("statement","include.0","include","exclude.0","exclude","confusable","valid.languages.0","language_notes"):
            add("journal",f"definitions.{v}.{k}","定義說明或適用註記變更，事件重綁同版，未改標籤與用例分組")
    add("journal","definitions.1.examples.0.note","例子註記未改用例成員")
    add("journal","suggestions.1.id suggestions.2.id suggestions.3.id suggestions.4.id suggestions.5.id",
        "未被展開引用，建議識別變動不影響項目與版本")
    add("leak","history.rank.0.value history.cycle.0.value history.cycle.1.value history.stable.0.value",
        "仍有不同的舊值，最後連續同值段與可見時點不變")
    add("leak","train.0","末尾加字後相似度仍達門檻")
    entries["late.csv.0.text"]="新增字未命中閃退，記錄仍僅入新版分母"
    return entries



class Census(unittest.TestCase):
    def test_semantics(self):
        started=cpu()
        data=check.documents(ROOT)
        original=check.derive(data)
        totals=Counter()
        allowed=set()
        problems=[]
        print("file",*COLUMNS)
        for name,value in sorted(data.items()):
            if name.endswith(".py"):  # Executable program, not a data file.
                continue
            stats=Counter()
            for path,other in mutations(value):
                stats["total"]+=1
                key=name+"."+".".join(map(str,path))
                try:
                    result,reason=verdict(mutation(data,name,path,other),original)
                    if result=="semantic":
                        self.assertIn(name,reason)
                        self.assertNotIn("digest mismatch",reason)
                        if path and path[0]!="confirmation":
                            self.assertNotIn("confirmation.digest",reason)
                    if result=="survived":
                        if key in ALLOW:
                            allowed.add(key)
                            result="allowed"
                        else:
                            problems.append(key)
                except Exception as exc:
                    problems.append((key,repr(exc)))
                    result="exception"
                stats[result]+=1
            totals.update(stats)
            print(name,*(stats[k] for k in COLUMNS))
        print("TOTAL",*(totals[k] for k in COLUMNS))
        self.assertFalse(problems,problems[:15])
        self.assertEqual(allowed,set(ALLOW))
        self.assertLess(cpu()-started,60)

    def test_without_premises(self):
        start=cpu()
        data=check.documents(ROOT)
        original=conclusions(check.derive(data,premises=False))
        known=inactive_paths()
        found=set()
        problems=[]
        total=Counter()
        print("without premises",*COLUMNS)
        for name,doc in sorted(data.items()):
            if name.endswith(".py"):
                continue
            stats=Counter()
            for path,other in mutations(doc):
                stats["total"]+=1
                key=name+"."+".".join(map(str,path))
                try:
                    changed=mutation(data,name,path,other)
                    result=conclusions(check.derive(changed,premises=False))
                except check.Invalid as exc:
                    if not str(exc).strip():
                        problems.append(key)
                    stats["semantic"]+=1
                except Exception as exc:
                    stats["exception"]+=1
                    problems.append((key,repr(exc)))
                else:
                    if result!=original:
                        stats["changed"]+=1
                    elif key in known:
                        found.add(key)
                        stats["allowed"]+=1
                    else:
                        problems.append(key)
                        stats["survived"]+=1
            total.update(stats)
            print(name,*(stats[k] for k in COLUMNS))
        print("NO_PREMISES",*(total[k] for k in COLUMNS))
        for path in sorted(found):
            print("I2",path,known[path])
        self.assertFalse(problems,problems[:20])
        self.assertEqual(found,set(known))
        self.assertLess(cpu()-start,60)

    def test_all_answers(self):
        original=check.derive(check.documents(ROOT))
        want=check.decode((ROOT/"expected.json").read_bytes(),"expected.json")
        check.equal(original,want,"expected.json")
        n=0
        for path,other in mutations(want):
            with self.assertRaises(check.Invalid,msg=path):
                check.equal(original,modified(want,path,other),"expected.json")
            n+=1
        print("expected.json rejected",n)

    def test_processes(self):
        data=check.documents(ROOT)
        original=check.derive(data)
        # Select designed input failures, not mutations of the answer or an outer digest.
        chosen={
            "labels":"versions.0.r1 versions.1.r2 versions.2.r4 timeline.1.state",
            "bounds":"cases.3.constraints.0.basis groups.0.positive",
            "raw":"batches.1.received_pages batches.3.truncated batches.4.failures product.1.platform_id frozen.schema",
            "windows":"right.2.2 exchange.1 days merge.2",
            "rules":"manual order script.min_score actions.2.op misuse.actual corrections.jia",
            "audit":"large.3.english small.1.applied pending.0.judgments empty.0.applied",
            "sample":"random_n zero.1 public.1.names",
            "journal":"suggestions.0.confidence",
            "leak":"history.rank.1.arrived_at",
        }
        cases=[]
        for stem,fields in chosen.items():
            name=stem+".json"
            index={".".join(map(str,k)):(k,v) for k,v in mutations(data[name])}
            cases.extend((name,*index[field]) for field in fields.split())
        self.assertEqual(len(cases),30)
        with tempfile.TemporaryDirectory() as tmp:
            root=shutil.copytree(ROOT,Path(tmp)/"trial",ignore=shutil.ignore_patterns("._*","__pycache__"))
            for name,path,value in cases:
                changed=mutation(data,name,path,value)
                status,reason=verdict(changed,original)
                self.assertIn(status,("changed","semantic"),(name,path))
                file=root/name
                file.write_text(json.dumps(changed[name],ensure_ascii=False))
                p=subprocess.run([sys.executable,"-I",root/"check.py"],capture_output=True,text=True)
                self.assertEqual(p.returncode,1,(name,path,p.stderr))
                self.assertIn(reason if status=="semantic" else "expected.json.windows.pairs",p.stderr)
                shutil.copyfile(ROOT/name,file)
            print("PASS 30 independent processes")


if __name__=="__main__":
    tests(__file__)
