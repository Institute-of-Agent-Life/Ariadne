"""Synthetic semantic census. Mutations in one file never stand for another."""
from collections import Counter
import copy
from pathlib import Path
import subprocess
import sys
import tempfile
import time
import unittest

sys.dont_write_bytecode=True
ROOT=Path(__file__).resolve().parent
sys.path.insert(0,str(ROOT))
import check
import contract

# Explicit per-file survival ledger. No identifier/time/version exemptions.
ALLOW = {}


def allow(name,paths,reason):
    for path in paths.split():
        key=tuple(int(k) if k.isdigit() else k for k in path.split("."))
        ALLOW[name+".json",key]=reason


allow("share","objects.丙D1.content.name","丙未授權，名字不影響拒絕。")
allow("share","objects.甲A1.content.title objects.乙B1.content.title objects.乙B1.content.excerpt",
      "顯示文案改字仍有同一欄位，授權與確認不變。")
allow("share","objects.乙B1.content.estimates.0 objects.乙B1.content.definitions.0",
      "對照投影只驗可返回的欄位，這份主張不參與重估。")
allow("share","probe.0 probe.1 probe.2","小樣加字仍命中原條件或仍未命中。")
allow("atlas","targets.0.results.1.0","第二種口徑改號後仍與第一種不同。")
allow("atlas","targets.2.results.0.0 targets.3.results.0.0 targets.4.results.0.0 "
      "targets.11.results.0.0 targets.12.results.0.0 targets.13.results.0.0",
      "單一結果沒有第二種口徑與它比較。")
allow("atlas","targets.5.threshold targets.6.threshold targets.7.threshold targets.8.threshold "
      "targets.9.threshold targets.10.threshold","未有可信結果，門檻調高不影響嘗試狀態。")
allow("atlas","targets.11.results.0.2","未登記門檻，拉高正區間上端不改方向或到零的距離。")
allow("atlas","combinations.15.0 combinations.16.0","組合已排除，換目標不改分母。")
allow("atlas","combinations.17.0","未揭曉方案的目標不顯示。")
allow("atlas","seeds.19","換另一未用種子，仍有五次只換種子。")
allow("atlas","platforms.0.0 platforms.1.1 platforms.2.0 platforms.2.1 platforms.3.0 platforms.3.1",
      "改名的是未重疊樣本，聯集大小與交集不變。")
allow("atlas","mapping.first.0","映射改到另一有相同狀態的合法格，仍只計一次。")
allow("explore","actions.1.cost actions.1.minutes","名額已占，第二份授權不扣款。")
allow("explore","actions.23.cost actions.23.minutes","停止後不預留任何額度。")
allow("explore","caps_actions.1.minutes","第二筆先因費用超額被拒，不占分鐘。")
allow("explore","challenge.falsifier challenge.claim challenge.why","說明文字增加一字仍完整，檢驗與依據未改。")
allow("explore","report.0 report.1","報告理由增加一字，排除與重啟欄仍齊全。")
allow("retro","users.0 users.1","用戶代號改名後仍為兩人。")
allow("retro","revision.0 revision.1 revision.2","改版本名稱不合併版本，保留紀錄單獨比對。")
allow("retro","sample_keys.1.1","插入鍵改名仍不屬共同序列。")
allow("retro","papers.1.0 papers.4.0","獨立來源改名後不與其他研究歸組，日期狀態不變。")


def mutations(obj,path=(),all_rows=False):
    if isinstance(obj,dict) and obj:
        for k,v in obj.items():
            yield from mutations(v,path+(k,),all_rows)
        return
    if isinstance(obj,list):
        yield path,obj[:-1] if obj else [1]
        for i,v in enumerate(obj):
            yield from mutations(v,path+(i,),all_rows)
    elif isinstance(obj,dict):
        yield path,{"extra":1}
    elif isinstance(obj,bool):
        yield path,not obj
    elif isinstance(obj,int):
        yield path,obj+1
    else:
        yield path,"present" if obj is None else obj+"x"


def update(doc,path,value):
    node=doc
    for k in path[:-1]:
        node=node[k]
    node[path[-1]]=value


def sync(name,doc,path):
    """Repair outer references only. Never overwrite the mutated object or reference."""
    from records import KEY, reference
    if name=="retro" and path[0]=="sources" and len(path)>1:
        obj="甲"+path[1]+"1"
        doc["objects"][obj]["content"]=doc["sources"][path[1]]
        path=("objects",obj,"content")
    if name=="paper" and path[0] in ("destinations","mechanisms"):
        doc["objects"]["甲option1"]["content"][path[0]]=doc[path[0]]
        path=("objects","甲option1","content")
    if name=="paper" and path[0]=="structures" and len(path)>1:
        obj="甲"+path[1]+"1"
        doc["objects"][obj]["content"]=doc["structures"][path[1]]
        path=("objects",obj,"content")
    if path[0]!="objects" or len(path)<3 or path[2]!="content":
        return
    def fix(node,before,after):
        if isinstance(node,list):
            return sum(fix(v,before,after) for v in node)
        if isinstance(node,dict):
            if "sha256" in node and all(node.get(k)==before[k] for k in KEY):
                if node["sha256"]!=after:
                    node["sha256"]=after
                    return 1
                return 0
            return sum(fix(v,before,after) for v in node.values())
        return 0
    queue=[path[1]]
    while queue:
        key=queue.pop()
        src=doc["objects"][key]
        checksum=reference(src)["sha256"]
        for other,obj in doc["objects"].items():
            if other!=key and fix(obj["content"],src,checksum):
                queue.append(other)
        for k,v in doc.items():
            if k!="objects":
                fix(v,src,checksum)
    if name=="share" and not key.startswith("乙outcome-"):
        for i,row in enumerate(doc["targets"]):
            tid=check.digest(row["target"])[:40]
            receipt = row["events"][-1]["receipt"]
            obj = doc["objects"]["乙"+receipt["id"]+"0"]
            obj["content"]["target_id"]=tid
            receipt["sha256"]=reference(obj)["sha256"]
            for e in row["events"]:
                e["request_id"]=f"p:{tid}:{e['op']}:v2"


def raw_for(name,doc,cache={}):
    if name not in cache or cache[name][0] is not doc:
        cache[name]=doc,check.canonical(doc)
    return cache[name][1]


def classify(name,original,path,value,baseline):
    if name=="contract" and path[0]=="operations" and len(path)>2:
        key=path[1]
        row=copy.deepcopy(original["operations"][key])
        update(row,path[2:],value)
        contract.operation(key,row)
        return "survived"
    doc=check.parse(raw_for(name,original))
    update(doc,path,value)
    sync(name,doc,path)
    if name=="expected":
        check.compare(baseline,doc,"expected.json")
    elif name=="contract":
        contract.verify(doc)
    else:
        # Validate the mutated reference first. A malformed link cannot be folded.
        if path and path[-1] in ("study","id","version","kind","sha256"):
            node=doc
            for k in path[:-1]:
                node=node[k]
            if "sha256" in node:
                try:
                    check.resolve(doc,node,".".join(map(str,path)))
                except ValueError as exc:
                    raise ValueError(name+".json "+str(exc)) from exc
        if check.derive(name,doc)!=baseline:
            return "changed"
    return "survived"


def alternatives(data):
    """Prefer another domain value over a malformed token in the second pass."""
    from datetime import datetime, timedelta
    pairs = [("summary","full"),("keep","stop"),("manual","assistant"),
             ("month","days"),("judgment","filter"),("ask","include"),
             ("researcher","assistant"),("see","search"),("approve","reject"),
             ("raise","receive"),("support","oppose"),("then","now"),
             ("merged","split"),("running","awaiting"),("failed","cancelled"),
             ("data","choice"),("similar","borrow"),("veto","accept"),
             ("increase","decrease"),("甲","乙"),("problem","fixed"),
             ("extension","separate_study"),("hypothetical","executed")]
    enums = {a:b for a,b in pairs+[(y,x) for x,y in pairs]}
    for path,replacement in mutations(data):
        current=data
        for k in path:
            current=current[k]
        if isinstance(current,str):
            if current in enums:
                replacement=enums[current]
            elif len(current)==20 and current.endswith("Z"):
                fmt="%Y-%m-%dT%H:%M:%SZ"
                if path[-1]=="expires_at":
                    replacement=data["at"]
                else:
                    replacement=(datetime.strptime(current,fmt)+timedelta(days=731)).strftime(fmt)
            elif len(current)==64 and set(current)<=set("0123456789abcdef"):
                replacement=check.digest(current)
            elif current.isdecimal():
                replacement=str(int(current)+1)
        elif current is None:
            replacement={"threshold":5,"selection":"sel","parent":"parent"}.get(path[-1],"now")
        yield path,replacement


class Census(unittest.TestCase):
    def test_census(self):
        self.run_census(mutations,list(check.SOLVERS)+["contract","expected"],ALLOW)

    def test_alternative_values(self):
        allowed=ALLOW.copy()
        # A registered alternative collides with 甲 v1, unlike the independent rename.
        del allowed["retro.json",("papers",1,0)]
        for file,paths,reason in (
            ("share","grants.6.after_revoke","只有舊版借用，保留不會授予再次借用權。"),
            ("share","grants.9.after_revoke","摘要不足以對照，保留不會提高等級。"),
            ("atlas","history.4.0","區間終點跟隨最後一筆，自身後移未改入選事件。"),
            ("explore","attention.6.1","既有判斷齊全，舊視窗篩選改作同值判斷仍未觸及新視窗。"),
            ("explore","challenge.test.expects","正反方向都能由同一個比較檢驗，候選資格相同。"),
            ("retro","versions.0.1 versions.1.1","版本僅時間不同，內容相同。"),
            ("retro","papers.1.2 papers.3.2","公開日後移仍晚於預測，兩篇都不在起點。"),
            ("retro","objects.甲origin-result1.content.interval.1 objects.甲then-result1.content.interval.1",
             "樣本數已有差異，區間上限改成 1 仍為不同結果，點估計相同。"),
            ("paper","reopen.1","間隔延長仍達半年，補回同一舊版。")):
            for path in paths.split():
                allowed[file+".json",tuple(int(k) if k.isdigit() else k for k in path.split("."))]=reason
        self.run_census(alternatives,check.SOLVERS,allowed)

    def run_census(self,variants,files,allowed):
        started=time.monotonic()
        total=Counter()
        survivors={}
        for name in files:
            file=name+".json"
            data=check.read(ROOT/file)
            baseline=check.derive(name,data) if name in check.SOLVERS else data
            count=Counter()
            for path,value in variants(data):
                count["total"]+=1
                try:
                    status=classify(name,data,path,value,baseline)
                except ValueError as exc:
                    status="rejected" if file in str(exc) and "Traceback" not in str(exc) else "unnamed"
                except Exception as exc:
                    print("exception",name,path,repr(exc))
                    status="unnamed"
                if status=="unnamed": print("unnamed",file,path)
                if status=="survived":
                    k=(file,path)
                    if k in allowed:
                        status="allowed"
                        survivors[k]=allowed[k]
                    else:
                        print("survived",k)
                count[status]+=1
            total.update(count)
            self.report(file,count)
        self.report("TOTAL",total)
        self.assertEqual(total["survived"]+total["unnamed"],0)
        self.assertEqual(set(survivors),set(allowed))
        self.assertLess(time.monotonic()-started,60)

    def report(self,file,c):
        print(file,"總數、語義拒絕、結論改變、允許、存活、未具名例外",
              *(c[k] for k in ("total","rejected","changed","allowed","survived","unnamed")))

    def test_isolated_30(self):
        with tempfile.TemporaryDirectory() as tmp:
            dest=Path(tmp)
            for name in list(check.SOLVERS)+["contract","expected"]:
                (dest/(name+".json")).write_bytes((ROOT/(name+".json")).read_bytes())
            for name in check.SOLVERS:
                file=name+".json"
                original=check.read(ROOT/file)
                selected = []
                for path,value in mutations(original):
                    altered=copy.deepcopy(original)
                    update(altered,path,value)
                    sync(name,altered,path)
                    try:
                        check.derive(name,altered)
                    except ValueError:
                        selected.append((path,value))
                    if len(selected)==6:
                        break
                self.assertEqual(len(selected),6)
                for path,value in selected[::max(1,len(selected)//6)][:6]:
                    altered=copy.deepcopy(original)
                    update(altered,path,value)
                    sync(name,altered,path)
                    (dest/file).write_bytes(check.canonical(altered))
                    with self.assertRaises(ValueError) as raised:
                        check.solve(name,altered)
                    p=subprocess.run([sys.executable,"-I",ROOT/"check.py","--root",dest],capture_output=True,text=True)
                    self.assertEqual(p.returncode,1)
                    self.assertIn(str(raised.exception),p.stderr)
                (dest/file).write_bytes(check.canonical(original))


if __name__=="__main__":
    sys.path.insert(0,str(Path(__file__).resolve().parent))
    import harness
    harness.main()
