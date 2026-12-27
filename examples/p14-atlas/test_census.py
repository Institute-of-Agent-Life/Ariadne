"""Synthetic semantic census. Mutations in one file never stand for another."""
from collections import Counter
import copy
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest


def cpu():
    """Seconds of processor time, children included. The clock on the wall also counts what else the machine does."""
    return sum(os.times()[:4])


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
allow("explore","actions.24.cost actions.24.minutes","停止後不預留任何額度。")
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
    if name=="share" and path[0]=="indexes" and len(path)>2 and path[2]=="record":
        row=doc["indexes"].pop(path[1])
        row["checksum"]=check.digest(row["record"])
        rid=row["checksum"][:40]
        for binding in doc["refusal"]+doc["sweep"]:
            if binding["record_id"]==path[1]:
                binding["record_id"]=rid
        doc["indexes"][rid]=row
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
    if name=="share":
        for binding in doc["refusal"]+doc["sweep"]:
            row=doc["indexes"].pop(binding["record_id"])
            row["checksum"]=check.digest(row["record"])
            binding["record_id"]=row["checksum"][:40]
            doc["indexes"][binding["record_id"]]=row
    if name=="paper":
        from reviews import reply_id
        for log in doc["rounds"]:
            for row in log:
                if row["op"]=="reply":
                    old,row["id"]=row["id"],reply_id(row)
                    for later in log:
                        if later.get("reply")==old:
                            later["reply"]=row["id"]
    if name=="share" and path[1].startswith(("乙fork","乙may","乙june","甲R")):
        for i,row in enumerate(doc["targets"]):
            tid=check.digest(row["target"])[:40]
            run=row["events"][-2]["run"]
            obj=doc["objects"]["乙"+run["id"]+"0"]
            obj["content"]["target_id"]=tid
            run["sha256"]=reference(obj)["sha256"]
            receipt=row["events"][-1]["receipt"]
            doc["objects"]["乙"+receipt["id"]+"0"]["content"]["rerun"]=run
            obj = doc["objects"]["乙"+receipt["id"]+"0"]
            obj["content"]["target_id"]=tid
            receipt["sha256"]=reference(obj)["sha256"]
            fix(doc["grants"],obj,receipt["sha256"])
            for e in row["events"]:
                e["request_id"]=f"p:{tid}:{e['op']}:v2"


def raw_for(name,doc,cache={}):
    if name not in cache or cache[name][0] is not doc:
        cache[name]=doc,check.canonical(doc)
    return cache[name][1]


def copy_branch(original,path):
    """Isolate the edited branch. All other branches are read-only to the solver."""
    branch=original.copy()
    cursor=branch
    for key in path[:-1]:
        cursor[key]=cursor[key].copy()
        cursor=cursor[key]
    return branch


def classify(name,original,path,value,baseline):
    if name=="contract" and path[0]=="operations" and len(path)>2:
        key=path[1]
        row=copy.deepcopy(original["operations"][key])
        update(row,path[2:],value)
        contract.operation(key,row)
        return "survived"
    # Reference repair can touch siblings anywhere in the graph.
    repairs=path[0] in ("objects","sources","destinations","mechanisms","structures","indexes")
    doc=check.parse(raw_for(name,original)) if repairs else copy_branch(original,path)
    update(doc,path,value)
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
        sync(name,doc,path)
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
    for group in ("narrow withdraw retain","seal absent open reply revise","adopt defer",
                  "commit revoke publish recover io_error prepare dispatch","start result void failed",
                  "preview check approve rerun","judge forecast release execute receive raise",
                  "choice data result technical human","replayed executed hypothetical awaiting_authorization",
                  "run discussion filter judgment","researcher assistant","Claude Code Codex agy",
                  "merge split","may june","month days week","see search similar compare borrow run cite export",
                  "text all user","edge high","dedupe restore_record","excerpt summary full","keep stop",
                  "literature weak offset","manual assistant","modify accept reject","m n","x y z",
                  "problem fixed unknown","confirmed reviewed mainline","state direction evidence",
                  "information runs none","cleaning mechanism model","sample moderator test",
                  "closed trial question resolved reopened","raw lab","then now natural","collection experiment literature",
                  "time motivation accuracy","check draft sample","effort accuracy confidence",
                  "speed independence quality","s min hours","short long","plot other","p1 p2",
                  "base comment slow late summary","old current","甲 乙 丙 丁 戊 己"):
        words=group.split()
        enums.update(zip(words,words[1:]+words[:1]))
    enums.update(summary="full",role="seat",seat="researcher",succeeded="failed",reply="revise",
                 dedupe="restore_record",approved="declined",failed="cancelled",share="coding",
                 access="share",coding="access",merged="split",version="revoke",ext="sep",sep="ext",
                 approve="raise",discovery="stop",indicator="count",product="user",fraction="percent",
                 **{"assistant:duplicate":"assistant:different","researcher:different":"researcher:duplicate"})
    from records import reference
    refs=[reference(o) for o in data.get("objects",{}).values()]
    enums.update(begin="void",refusal="sweep",sweep="refusal",platform="sample",
                 app="web",web="app",zh="en",en="zh",undetermined="fixed",
                 Claude="Codex",A="B",B="A",record="later",later="record",
                 origin="then",title="text",total="draft",ab="ac",ac="ad",ad="ae",
                 ae="af",af="ab",df="bd",**{"edge-near":"edge-exact","edge-exact":"edge-near",
                 "v104-merge":"v104-split","v104-split":"v104-merge"})
    for path,replacement in mutations(data):
        current=data
        for k in path:
            current=current[k]
        if path[-1]=="sha256":
            node=data
            for k in path[:-1]:
                node=node[k]
            other=next((r for r in refs if r["kind"]==node["kind"] and r!=node),None)
            if other is None:
                other=next(r for r in refs if r!=node)
            yield path[:-1],other
        if isinstance(current,str):
            if path[-1]=="op":
                domain={"phases":"prepare commit publish revoke recover dispatch io_error",
                        "targets":"preview check approve prepare commit publish dispatch rerun result",
                        "actions":"dispatch start result stop discovery","caps_actions":"dispatch start",
                        "rounds":"seal absent open reply revise","decisions":"adopt defer",
                        "paths":"change sample model data result","then":"judge forecast release",
                        "now":"judge forecast execute","natural":"judge raise approve receive"}
                values=domain.get(path[0],"model score").split()
                replacement=values[(values.index(current)+1)%len(values)]
            elif path[-1]=="kind" and current in {r["kind"] for r in refs}:
                replacement=next(r["kind"] for r in refs if r["kind"]!=current)
            elif "uses" in path:
                replacement="cite" if current!="cite" else "borrow"
            elif path[-1]=="after_revoke":
                replacement="stop" if current=="keep" else "keep"
            elif path[0]=="fragments":
                replacement="title" if current=="text" else "text"
            elif path[0]=="retry" and path[-1]==1:
                replacement="void" if current=="failed" else "done"
            elif path[-1]=="actor" and path[0]=="rounds":
                replacement="Codex" if current!="Codex" else "agy"
            elif path[-1]=="reply":
                replacement=next(x["id"] for log in data["rounds"] for x in log
                                 if x["op"]=="reply" and x["id"]!=current)
            elif path[-1]=="role":
                replacement="technical" if current!="technical" else "data"
            elif path[-1]=="status":
                replacement=("hypothetical" if current!="hypothetical" else "executed") if path[0]=="paths" else "failed"
            elif path[0]=="attention" and path[-1]==1:
                replacement="filter" if current!="filter" else "judgment"
            elif current in enums:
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
            replacement={"threshold":5,"selection":"c00650","parent":next((r for r in refs if r["kind"]=="proposal_input"),"parent")}.get(path[-1],"now")
        yield path,replacement


def file_census(name,variants):
    found=[]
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
            found.append(k)
        count[status]+=1
    if data!=check.read(ROOT/file):
        raise AssertionError(file+" census modified the original")
    return file,count,found


class Census(unittest.TestCase):
    def test_census(self):
        self.run_census(mutations,list(check.SOLVERS)+["contract","expected"],ALLOW)

    def test_alternative_values(self):
        allowed=ALLOW.copy()
        # A registered alternative collides with 甲 v1, unlike the independent rename.
        del allowed["retro.json",("papers",1,0)]
        for i,j in ((0,0),(1,1)):
            del allowed["atlas.json",("platforms",i,j)]
        for file,paths,reason in (
            ("atlas","dispute.0","平台或樣本爭議都未解決，綜合狀態只顯示有無爭議。"),
            ("explore","attention.4.0","換成另一名已提交判斷的席位，運行觀察的仍是月窗口。"),
            ("explore","retry.1.1","失敗與作廢都釋放名額，本例額度足夠，第二次登記仍為第 2 次嘗試。"),
            ("paper","history.review","初稿與總耗時均為合稿內待復核項，重開前提未變。"),
            ("share","labels.甲.1","改為未定與改為已解決都異於首個標籤，乙沒有變動。"),
            ("atlas","platforms.0.1","第一平台的 y 換為 z，仍與第二平台共享一個單位。"),
            ("explore","why.1.0","第二組改依微小影響入選，三種依據仍齊全，各組理由數不變。"),
            ("explore","attention.5.0 attention.6.0","討論或篩選改由另一位已提交者執行，兩者都只見過原窗口。"),
            ("explore","attention.5.1","討論改為篩選，仍是同一舊窗口且沒有缺席。"),
            ("explore","actions.24.grant","停止後同一提案的另一份有效授權也不會登記。"),
            ("explore","caps_actions.0.grant","改用同提案的另一份有效授權，只有一份參加費用上限對照。"),
            ("retro","sources.late.0","改到同樣已有兩筆且起點只可見首筆的日誌，補錄時刻與截止均不變。"),
            ("paper","destinations.0.missing","待補項由核查改成初稿，兩項都已列入合稿，缺口總數不變。"),
            ("paper","destinations.1.core_question","獨立問題由動機改成準確性，仍與延伸的時間問題不同。"),
            ("paper","moved","移走初稿或核查都使綜合主張失去必要證據。"),
            ("paper","goals.1","獨立性或品質都不同於首版的速度目標。"),
            ("share","grants.6.after_revoke","只有舊版借用，保留不會授予再次借用權。"),
            ("share","grants.9.after_revoke","摘要不足以對照，保留不會提高等級。"),
            ("atlas","history.4.0","區間終點跟隨最後一筆，自身後移未改入選事件。"),
            ("explore","attention.6.1","既有判斷齊全，舊視窗篩選改作同值判斷仍未觸及新視窗。"),
            ("explore","challenge.test.expects","正反方向都能由同一個比較檢驗，候選資格相同。"),
            ("retro","versions.0.1 versions.1.1","版本僅時間不同，內容相同。"),
            ("retro","papers.1.2 papers.3.2","公開日後移仍晚於預測，兩篇都不在起點。"),
            ("paper","reopen.1","間隔延長仍達半年，補回同一舊版。")):
            for path in paths.split():
                allowed[file+".json",tuple(int(k) if k.isdigit() else k for k in path.split("."))]=reason
        self.run_census(alternatives,check.SOLVERS,allowed)

    def run_census(self,variants,files,allowed):
        started=cpu()
        total=Counter()
        survivors={}
        # Each worker independently reads, mutates and derives one file at a time.
        from concurrent.futures import ProcessPoolExecutor
        with ProcessPoolExecutor(max_workers=3) as pool:
            jobs=[pool.submit(file_census,name,variants) for name in files]
            for job in jobs:
                file,count,found=job.result()
                for key in found:
                    if key in allowed:
                        count["survived"]-=1
                        count["allowed"]+=1
                        survivors[key]=allowed[key]
                    else:
                        print("survived",key)
                total.update(count)
                self.report(file,count)
        self.report("TOTAL",total)
        self.assertEqual(total["survived"]+total["unnamed"],0)
        self.assertEqual(set(survivors),set(allowed))
        self.assertLess(cpu()-started,60)

    def report(self,file,c):
        print(file,"總數、語義拒絕、結論改變、允許、存活、未具名例外",
              *(c[k] for k in ("total","rejected","changed","allowed","survived","unnamed")))

    def test_required_fields(self):
        def fields(node,path=()):
            if isinstance(node,dict):
                for k,v in node.items():
                    yield path+(k,)
                    yield from fields(v,path+(k,))
            elif isinstance(node,list):
                for i,v in enumerate(node):
                    yield from fields(v,path+(i,))
        for name in check.SOLVERS:
            data=check.read(ROOT/(name+".json"))
            cases=list(fields(data))
            for path in cases:
                d=copy_branch(data,path)
                parent=d
                for k in path[:-1]:
                    parent=parent[k]
                del parent[path[-1]]
                if path[0]=="natural" and path[-1]=="forecast":
                    self.assertEqual(check.derive(name,d)["scored"],[False])
                    continue
                label=name+".json "+".".join(map(str,path))+" required"
                with self.assertRaises(ValueError,msg=label) as error:
                    check.derive(name,d)
                self.assertIn(label,str(error.exception))
            print(name+".json deletion",len(cases))

    def test_isolated_30(self):
        from concurrent.futures import ThreadPoolExecutor
        with ThreadPoolExecutor(max_workers=3) as pool:
            self.assertEqual(sum(pool.map(self.isolated_file,check.SOLVERS)),30)

    def isolated_file(self,subject):
        with tempfile.TemporaryDirectory() as tmp:
            dest=Path(tmp)
            for other in list(check.SOLVERS)+["contract","expected"]:
                (dest/(other+".json")).write_bytes((ROOT/(other+".json")).read_bytes())
            name=subject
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
            for path,value in selected:
                altered=copy.deepcopy(original)
                update(altered,path,value)
                sync(name,altered,path)
                (dest/file).write_bytes(check.canonical(altered))
                with self.assertRaises(ValueError) as raised:
                    check.solve(name,altered)
                p=subprocess.run([sys.executable,"-I",ROOT/"check.py","--root",dest],capture_output=True,text=True)
                self.assertEqual(p.returncode,1)
                self.assertIn(str(raised.exception),p.stderr)
            return len(selected)


if __name__=="__main__":
    sys.path.insert(0,str(Path(__file__).resolve().parent))
    import harness
    harness.main()
