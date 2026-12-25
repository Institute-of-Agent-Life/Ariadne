"""Synthetic semantic census. Each document is visited separately, including indices."""
import copy
import json
import os
from pathlib import Path
import re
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
import generate
import policy
import records
import replay
from common import Invalid,read,encode,digest


CENSUS="43e4b25a271346d64504ab8b187ed24a4a2871082181c63bbb4c459ff91ac92b"


def category_of(key,path):
    # Class 2 is a single-valued wire contract. Class 3 is an identity
    # derived from the parent declaration. Other paths are scenario controls.
    if path==("synthetic",):
        return 2
    if key=="cross" and path[0]=="design_ref":
        return 3
    if key=="habits" and path[:2]==("preview","habits") and len(path)==3:
        return 3
    if key=="rounds" and "identity" in path:
        # Initial attempts have a single condition, repetition, attempt and
        # discussion value. The other three fields reference the row or study.
        return 3 if path[-1] in ("seat","round","panel_study") else 2
    return 1


def variants(group,path,old,default):
    """Choose a boundary or another legal enum before comparing decisions."""
    first=path[0]
    if group=="habits" and first=="preview" and type(old) is int:
        return 2 if old==1 else 1
    if group=="cross" and first=="design_ref" and path[-1]=="version":
        return 2
    if group=="branches" and first=="supply" and old:
        return "2025-01-03T00:00:00Z"
    if group=="branches" and first=="people":
        return "simulation" if old=="researcher" else "system"
    if group=="rounds" and path[-1] in ("at","absent_after") and first in ("log","log_round"):
        return "2025-01-04T23:59:59Z"
    if group=="gate" and first=="checkpoints" and path[-1]=="at":
        return "2025-01-07T00:00:00Z"
    if group=="action" and first=="offline" and type(old) is int:
        return 101
    if group=="gate" and first=="handoff" and len(path)==3 and path[-1]==1:
        return 1 if old!=1 else 2
    if group=="stop" and first=="budgets" and type(old) is int:
        return 4 if old<4 else 0
    if group=="habits" and first=="models" and type(old) is str:
        return "m2" if old!="m2" else "m1"
    if group=="habits" and first=="views" and path[-1]==0:
        return "none"
    if group=="habits" and first=="feedback" and path[-1]=="scenario":
        return "discuss/difficulty"
    if group=="branches" and first=="reason":
        return ""
    if group=="branches" and first=="paths" and type(old) is str:
        return "乙" if old=="丙" else "丙"
    if group=="branches" and first=="reads" and type(old) is list:
        return old+["論文"]
    if group=="twin" and first=="independent":
        return ""
    if group=="gate" and first=="internal" and type(old) is str:
        return "item_opened"
    if type(old) is bool:
        return not old
    if isinstance(old,list):
        return default
    if group=="decisions" and path[-1]=="cli":
        return None if old else "other"
    if group=="panel":
        if first=="review":
            return "unknown"
        if first=="opinions":
            return "先查" if old=="僅新版" else "僅新版"
        if first=="texts":
            return "新版" if old!="新版" else "只限新版"
        if first=="predictions":
            return "無記錄" if "混記" in old else "混記"
        if first=="rubrics":
            return "可驗" if old=="準確" else "準確"
    if group=="rounds":
        if first=="extras":
            return "問題"
        if first=="leaked":
            return "中性說明"
        if first=="old":
            return "問題"
        if first=="opposite" and path[-1]==1:
            return "僅新版" if path[1] else "新舊兩版"
        if first=="triggers":
            return "核心" if old=="一般" else "一般"
        if first=="attempts" and path[-1]=="session":
            return "S00" if old!="S00" else "S01"
    if group=="habits":
        if first=="conflict":
            return (("甲" if old=="乙" else "乙") if path[-1]<2 else ("up" if old=="down" else "down"))
        if first=="counts":
            return 3 if old<3 else 2
        if first=="settings" and path[-1]=="scenario":
            return "write_draft/difficulty"
        if first=="transitions":
            return "kept" if old!="kept" else "undecided"
        if first=="versions":
            return "none" if old=="down" else "down"
        if first=="legacy" and path[-1]=="orphan":
            return "s0"
        if first=="judgments" and path[-1]=="statement":
            return "当时我在写理论解释"
        if first=="views":
            return "full" if old!="full" else "none"
        if first=="feedback" and path[-1]=="events_head":
            return 3
    if group=="twin":
        if first=="forecast_log" and path[-1]=="choice":
            return 1-old
        if first=="grid":
            return None
        if first in ("early","person","recent"):
            return 1-old
        if first=="contexts":
            return (1 if old==13 else 13) if not path[-1] else 1-old
        if first=="reasons":
            return "測量" if old=="期限" else "期限"
        if first=="reasons_shared":
            return "欄義" if old!="欄義" else "日誌"
        if first in ("subjects","note") and old in ("測量","期限"):
            return "測量" if old=="期限" else "期限"
        if first=="summary" or path[-1]=="text":
            return "無關記錄"
        if first=="prediction":
            return "先核查"
        if first=="peek":
            return 3
        if first=="forecast":
            return "研一" if old!="研一" else "研二"
        if first=="paths":
            return "先核查" if old!="先核查" else "合併"
        if first=="versions":
            return 1 if old!=1 else 2
        if first=="periods":
            return "研三" if old!="研三" else "研一"
        if first=="budgets":
            return 0
        if first=="costs":
            return 5
    if group in ("cross","gate","stop") and first=="budgets":
        return 0 if old>=5 else 8
    if group=="cross":
        if first in ("references","joint","cells") and type(old) is int:
            return 1-old
        if first=="versions":
            return 1 if old!=1 else 2
        if first=="importance":
            return 0
    if group=="stop":
        if first in ("minimum","attempts"):
            return 30 if first=="minimum" else 14
        if first=="progress":
            return 16 if old==4 else 4
        if first=="pair":
            return 1 if old is None else None
    if group=="action":
        if first=="checks" and len(path)>2:
            if path[2]==1:
                return 1 if old>14 else 20
            if path[2]==2:
                return 61 if old<=14 else 10
            if path[2]==3:
                return 14 if old is None else None
        if first=="episodes":
            if path[-1]=="id":
                return "改期" if old!="改期" else "預試"
            if path[-1] in ("want","decide","start"):
                return 1 if old is None or old>7 else 12
            if path[2]=="helper":
                return 101
            if path[2]=="work":
                return 25 if path[3] else 1
        if first in ("reschedule","deadline"):
            return 40 if first=="reschedule" else 10
        if first=="observed":
            return 6
        if first=="plans":
            return 90 if old!=90 else 100
        if first=="offline":
            return 5
    if group=="branches":
        if first=="tone":
            return "只限新版" if old=="新版" else "新版"
        if first=="edit":
            return 0
        if first=="positions":
            return "甲" if old!="甲" else "乙"
        if first=="origin_types":
            return "event" if old!="event" else "sentence"
        if first=="links":
            return "stated" if old=="temporal" else "temporal"
        if first=="intervention":
            return "先查" if old!="先查" else "日誌"
        if first=="actors":
            return "我" if old!="我" else "Codex"
    return default


def enumerate_paths(group,doc):
    for path,default in edits(doc):
        value=doc
        for part in path:
            value=value[part]
        if group=="expected":
            yield path,default
        else:
            alternate=variants(group,path,value,default)
            yield path,alternate if encode(value)!=encode(alternate) else default


# Exact addresses. Removing an exception or starting to detect it requires review.
ALLOW={}


def allow(group,paths,reason):
    for path in paths.split():
        label=group+".json."+path
        if label in ALLOW:
            raise ValueError("duplicate "+label)
        ALLOW[label]=reason


allow("panel","series.2.material series.2.question series.2.task series.3.material series.3.question series.3.task series.3.answers.0",
      "版本未知的紀錄只計筆數與席位，不參與分組和配對")
allow("rounds","discussion_reads.0.closed discussion_reads.1.closed discussion_reads.2.closed discussion_reads.3.closed",
      "沒有跨支讀取請求，結束時點不導致洩漏")
allow("rounds","study","同一研究整體改名後，每筆執行身份同步改名，未改變收件人與可見材料")
for i in range(12):
    allow("rounds",f"attempts.{i}.identity.panel_study","隨研究代號同步變更，另驗單獨換掉執行身份必拒絕")
allow("rounds","history history.0 history.1","更換歷史文字仍沒有寫入模擬標籤")
allow("stop","pair.0 pair.0.1 pair.1 pair.1.2","該序號在對支缺答，移除後交集不變")
allow("stop","paused.0","同組第二支仍暫停")
allow("habits","cache.now.1 cache.stream.0 cache.stream.2","同時有到期、斷線或倒退的其他重讀條件")
allow("habits","conflict.0.2 conflict.0.3","範圍互斥，效果不引發衝突")
allow("habits","conflict.1.0 conflict.1.1","效果相同，交集不引發衝突")
allow("habits","legacy.clocks.0 legacy.clocks.1","同刻舊行無法建立先後")
allow("habits","legacy.env","舊提醒抑制不依賴環境")
allow("habits","locks.1","確認後才撤權，已發布的決定仍保留")
allow("habits","reason.0.text","明示為系統的註記永不進原話")
allow("habits","transitions.2.0 transitions.2.1","這個替換仍非 kept 與 undecided 互換")
allow("gate","budgets.0.1 budgets.1.0","另一層預算已不足")
allow("gate","claimed","自稱不能取代登記身份")
allow("gate","grants.2.0 grants.2.1 source.1","與固定來源仍不同")
allow("gate","guaranteed.0 guaranteed.1 guaranteed.2 guaranteed.5","只在 not_found 時使用保證")
allow("gate","handoff.0.1","交接前未發執行權")
allow("gate","handoff.1.0","提前停止和同號證明未送出都釋放")
allow("gate","internal","減少內部事件仍不分配公開序號")
allow("gate","modes","餘下原因仍只屬整組")
allow("gate","opened","另有推遲題，整組仍封存")
allow("gate","protects.0.0 protects.1.0 protects.2","一項仍未開或餘項已開，全開條件不變")
allow("gate","usage","同號回執重送冪等")
for phase in ("before","after"):
    for field in ("charges","charges.0","events","events.0","job","seat"):
        allow("daily",phase+".extra.longterm/ledger.0."+field,"隔離的長期明細不得改變日常回應")
allow("twin","blank","換一項留空同樣待核實")
allow("twin","classification.0.1","先後不明優先")
allow("twin","classification.1.0 classification.3.1","已發生或洩答任一成立即回測")
allow("twin","costs","兩個工作單價相同")
allow("twin","graph.另案","排除的候選不沿來源展開")
for group in ("action","cross","twin"):
    allow(group,"study","同一研究所有內部引用同步更名，無跨研究比較")
allow("action","checks.0.2 checks.2.2","前三階段否定不參照持續停止日")
allow("action","checks.1.3","已發生優先於否定")
allow("action","checks.3.3 checks.4.3 checks.5.3 checks.6.3 checks.7.3 checks.8.3 checks.9.3 checks.10.3 checks.11.3",
      "持續階段只依行動與明確停止")
allow("action","checks.4.1 checks.6.1 checks.11.1 checks.11.1.0","明確停止已足以判定")
allow("action","checks.5.1 checks.5.1.0 checks.8.1 checks.10.1","未建立連續覆蓋且無明確停止")
allow("action","episodes.0.helper episodes.1.helper episodes.1.helper.0 episodes.2.helper","助手證據不影響個人階段評判")
allow("action","episodes.0.work episodes.0.work.0","已有期限內的本人停止決定")
allow("action","episodes.1.work episodes.1.work.0 episodes.2.work","單日證據不足以確定持續投入或停止")
allow("action","episodes.3.work episodes.3.work.0","原切點仍未超過兩週，補錄後仍有本人進展")
allow("action","offline offline.0 offline.1","餘下另一筆補錄已證明期限後仍有本人行動")
allow("cross","available.1","缺舊模型的另案比較無法形成共同題")
allow("cross","bank common common.0 period rubric","同步變更同一設計的共同設定不改變兩側差值")
allow("cross","joint.0.1 joint.1 sparse","該題在另一格缺失，沒有新增共同題")
for i in range(20):
    allow("cross",f"references.{i} references.{i}.1","更動或移除未選中的第二份答卷")
allow("branches","evidence.0.0 evidence.0.2 evidence.1.0 evidence.1.1 evidence.1.2 evidence.2.0 evidence.2.2",
      "只比較首尾案例的期限，文字與中間案例不改變該對照")
allow("branches","links.1","另有時間線索，仍須待核實")
allow("branches","planned.0.model planned.1.model","未運行方案換名仍無估計")





allow("panel","series.2.study series.3.study","未知版本按席位另列，不參與跨研究配對")
for i in range(11):
    allow("rounds",f"log.{i}.request_id","換用未占用的請求號，重送仍指向同一筆")
allow("rounds","log.1.execution.panel_study","更名時同步更新該研究的全部執行引用")
allow("rounds","log.1.execution.attempt log.1.execution.rep","單席唯一提交，更換嘗試與重複編號未產生第二筆")
allow("rounds","log.2.at log_round.absent_after","研究者登記缺席不受系統到期門檻限制")
allow("gate","checkpoints.1.rights checkpoints.1.states checkpoints.2.rights checkpoints.2.states",
      "授權在該時點已到期，提前讀取撤權或設定仍無權")
allow("twin","recent.1 reasons.1.1","此版本此題已標缺且沒有封存，選擇及理由均不參與比較")
allow("action","plan_versions.1","預測停止沿用兩週期限，換長期計畫不改變期限")
allow("action","plan_versions.2","只預測意願，兩版本的意願期限相同")
allow("cross","design_ref.id design_ref.study","設計與全部引用同步改名，逐題集合及得分不變")
allow("cross","versions.0 design_ref.version","登記新版本並重建引用，參照與作答內容相同")
allow("branches","people.我","未確認時沒有正式決定，另測確認後改變身份")
allow("branches","supply.1","允許時間內移動補件，首次材料差異仍在同一步")


def edits(x,path=()):
    if isinstance(x,dict):
        if not x:
            yield path,{"extra":1}
        for key,v in x.items():
            yield from edits(v,path+(key,))
    elif isinstance(x,list):
        yield path,x[:-1] if x else [1]
        for i,v in enumerate(x):
            yield from edits(v,path+(i,))
    else:
        yield path,(not x if type(x) is bool else x+1 if type(x) is int else
                    x+"x" if isinstance(x,str) else 1)


def change(d,path,new):
    result=copy.deepcopy(d)
    obj=result
    for key in path[:-1]:
        obj=obj[key]
    obj[path[-1]]=new
    return result


def linked(key,doc,path,value):
    if key=="cross":
        if path[0]=="design_ref":
            attr=path[1]
            if attr in ("version","id","study"):
                path={"version":("versions",0),"id":("bank",),"study":("study",)}[attr]
            else:
                path,value=("references",0,0),0
        d=change(doc,path,value)
        if path[0]=="versions" and path[-1]==0:
            d["versions"]=[2,3]
        if path[0] in ("study","bank","common","models","sources","period","questions",
                       "references","rubric","versions","selected"):
            if (len(d["questions"])!=len(d["references"]) or not d["versions"] or
                    any(not row or d["selected"]>=len(row) for row in d["references"])):
                return d
            d["design_ref"]=records.bind_design(d)[1]
        return d
    if key=="habits":
        d=change(doc,path,value)
        if path[:2]==("preview","habits") and len(path)==3:
            d["judgments"][path[2]]["version"]=value
        if path[0]=="judgments" and path[-1]=="version":
            d["preview"]["habits"][path[1]]=value
        return d
    if key!="rounds":
        return change(doc,path,value)
    if path==("study",) or path[-1]=="panel_study":
        d=change(doc,("study",),value)
        d["log"][1]["execution"]["panel_study"]=value
        for row in d["attempts"]:
            row["identity"]["panel_study"]=value
        return d
    if path[0]=="attempts" and path[-1] in ("round","seat"):
        name=path[-1]
        options=doc[name+"s"]
        prior=doc["attempts"][path[1]][name]
        other=options[(options.index(prior)+1)%len(options)]
        d=change(doc,("attempts",path[1],name),other)
        d["attempts"][path[1]]["identity"][name]=other
        return d
    return change(doc,path,value)


BASE_BINDING=policy.preview_inputs(read(ROOT/"habits.json"))


def classify(key,source,base):
    try:
        if source["synthetic"] is not True:
            raise Invalid(key+".json synthetic marker")
        result=check.FUNCTIONS[key](source)
        if key=="habits" and replay.confirm(BASE_BINDING,source)==(409,"preview_changed"):
            return 2
    except Invalid as e:
        if len(str(e).split())<2:
            raise
        return 1
    return 2 if encode(result)!=encode(base) else 4


# The generator writes one clean recipe, so its contract is narrower than the reducers in
# these places. Anything else that only one side refuses is a defect.
STRICTER=[(key,re.compile(key+r"\.json[ .](?:"+pattern+")")) for key,pattern in [
    ("panel",r"factors\.\d\.\d none|series\.[23]\.version none"),     # unread label or malformed version
    ("rounds",r"(attempts\.\d+\.received|shared) stage whitelist"),    # contamination is a direct input
    ("rounds",r"requested none|(log\.\d+\.at|log_round\.absent_after) UTC time"),
    ("stop",r"cap window|pair\.\d\.\d none"),
    ("habits",r"preview\.rule_version withdrawn rule|rules empty"),    # a withdrawn rule is a 409, not an error
    ("habits",r"(cache\.now\.\d|events\.\d+\.at) UTC time|(decisions\.h[23]|legacy\.(env|node)) none|edits\.2\.0 text"),
    ("twin",r"sealed_events pair coverage"),                       # an unsealed cell is a group that is not ready
    ("twin",r"(classification\.0\.0|unanswered|unknown) none|(early|recent|person)\.\d binary"),
    ("daily",r"files isolation"),
    ("decisions",r"operations\..*command binding"),                # the recipe also fixes every command name
]]


class Census(unittest.TestCase):
    def test_contract_agreement(self):
        def outcome(fn,*args):
            try:
                fn(*copy.deepcopy(args))
            except Invalid as e:
                return str(e)
        disagreed=[]
        used=set()
        for key,reduce in check.FUNCTIONS.items():
            doc=read(ROOT/(key+".json"))
            self.assertIsNone(outcome(generate.contract,key,doc))
            for path,value in enumerate_paths(key,doc):
                if path==("synthetic",):
                    continue
                edited=linked(key,doc,path,value)
                derived,contract=outcome(reduce,edited),outcome(generate.contract,key,edited)
                if bool(derived)==bool(contract):
                    continue
                rules=[p for k,p in STRICTER if k==key and contract and p.match(contract)]
                used.update(rules)
                if not rules:
                    disagreed.append((key,path,derived,contract))
        self.assertEqual(disagreed,[])
        self.assertEqual(used,{p for _,p in STRICTER})

    def test_semantics(self):
        start=cpu()
        expected=check.compute(ROOT)
        total=[0]*6
        inventory=[]
        allowed=set()
        failures=[]
        print("檔案 總數 語義拒絕 結論改變 允許 存活 未具名例外")
        for key in list(check.FUNCTIONS)+["expected"]:
            file=key+".json"
            doc=read(ROOT/file)
            count=[0]*6
            for path,value in enumerate_paths(key,doc):
                label=file+"."+ ".".join(map(str,path))
                if key!="expected":
                    inventory.append([key,list(path),category_of(key,path)])
                modified=change(doc,path,value)
                count[0]+=1
                if key=="expected":
                    with self.assertRaises(Invalid,msg=label):
                        check.compare(expected,modified,"expected.json")
                    category=1
                else:
                    try:
                        kind=category_of(key,path)
                        if kind in (2,3):
                            self.assertEqual(classify(key,modified,expected[key]),1,label)
                        category=classify(key,linked(key,doc,path,value),expected[key])
                    except Exception as exc:
                        failures.append((label,repr(exc)))
                        category=5
                    if category==4:
                        if label in ALLOW:
                            allowed.add(label)
                            category=3
                        else:
                            failures.append((label,"survived"))
                count[category]+=1
            print(file,*count)
            total=[a+b for a,b in zip(total,count)]
        print("合計",*total)
        self.assertEqual(digest(inventory),CENSUS,"unclassified field or removed contract")
        print("未歸類 0")
        self.assertFalse(failures,failures[:30])
        self.assertEqual(allowed,set(ALLOW))
        self.assertLess(cpu()-start,60)

    def test_subprocess_30(self):
        probes=[]
        for key in check.FUNCTIONS:
            doc=read(ROOT/(key+".json"))
            paths=list(enumerate_paths(key,doc))
            for path,value in [paths[len(paths)//3],paths[len(paths)//2],paths[-1]]:
                probes.append((key,linked(key,doc,path,value)))
        with tempfile.TemporaryDirectory() as tmp:
            for key,d in probes[:30]:
                path=Path(tmp)/(key+".json")
                path.write_bytes(encode(d))
                result=classify(key,d,check.derive(key,read(ROOT/path.name)))
                run=subprocess.run([sys.executable,"-I",__file__,"--probe",key,path],capture_output=True,text=True)
                self.assertEqual(run.returncode,0,run.stderr)
                self.assertEqual(int(run.stdout),result)


if __name__=="__main__":
    if sys.argv[1:2]==["--probe"]:
        key,path=sys.argv[2:]
        print(classify(key,read(Path(path)),check.derive(key,read(ROOT/(key+".json")))))
    else:
        unittest.main()
