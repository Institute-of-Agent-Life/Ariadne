"""Synthetic semantic census. Each document is visited separately, including indices."""
import copy
import json
from pathlib import Path
import subprocess
import sys
import tempfile
import time
import unittest

ROOT=Path(__file__).resolve().parent
sys.dont_write_bytecode=True
sys.path.insert(0,str(ROOT))
import check
from common import Invalid,read,encode,digest


CENSUS="b097ec2728e2f6a85d54350c5633a32b9284813318f1434d1e140dc8a57b8906"


def category_of(key,path):
    # Class 2 is a single-valued wire contract. Class 3 is an identity
    # derived from the parent declaration. Other paths are scenario controls.
    if path==("synthetic",):
        return 2
    if key=="rounds" and "identity" in path:
        # Initial attempts have a single condition, repetition, attempt and
        # discussion value. The other three fields reference the row or study.
        return 3 if path[-1] in ("seat","round","panel_study") else 2
    return 1


def variants(group,path,old,default):
    """Choose a boundary or another legal enum before comparing decisions."""
    first=path[0]
    if group=="habits" and first=="preview" and type(old) is int:
        return -1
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
allow("habits","events.1.at","先後已由兩本日誌行序確定")
allow("habits","feedback.0.reason feedback.2.reason feedback.4.reason","提醒提示語不作為本人理由")
allow("habits","feedback.2.round_id.decision_seq feedback.4.round_id.decision_seq","非當前節點，改輪次不參與當輪去重")
allow("habits","feedback.4.round_id.study","更名後仍屬另一研究")
allow("habits","history.3 history.4","移除孤立的關閉或忽略仍沒有拒絕")
allow("habits","judgments.1.statement judgments.2.statement","未決或保留的說明不改變已確認項")
allow("habits","legacy.clocks.0 legacy.clocks.1","同刻舊行無法建立先後")
allow("habits","legacy.env","舊提醒抑制不依賴環境")
allow("habits","locks.1","確認後才撤權，已發布的決定仍保留")
allow("habits","reason.0.text","明示為系統的註記永不進原話")
allow("habits","transitions.2.0 transitions.2.1","這個替換仍非 kept 與 undecided 互換")
allow("gate","budgets.0.1 budgets.1.0","另一層預算已不足")
allow("gate","claimed","自稱不能取代登記身份")
allow("gate","grants.1.1","換成另一新版本不使舊工作復效")
allow("gate","grants.2.0 grants.2.1 source.1","與固定來源仍不同")
allow("gate","guaranteed.0 guaranteed.1 guaranteed.2 guaranteed.5","只在 not_found 時使用保證")
allow("gate","handoff.0.1","交接前未發執行權")
allow("gate","handoff.1.0","提前停止和同號證明未送出都釋放")
allow("gate","internal","減少內部事件仍不分配公開序號")
allow("gate","modes","餘下原因仍只屬整組")
allow("gate","opened","另有推遲題，整組仍封存")
allow("gate","protects.0.0 protects.1.0 protects.2","一項仍未開或餘項已開，全開條件不變")
allow("gate","states","刪除重新啟用仍不能收入")
allow("gate","usage","同號回執重送冪等")
for phase in ("before","after"):
    for field in ("charges","charges.0","events","events.0","job","seat"):
        allow("daily",phase+".extra.longterm/ledger.0."+field,"隔離的長期明細不得改變日常回應")
allow("twin","blank","換一項留空同樣待核實")
allow("twin","classification.0.1","先後不明優先")
allow("twin","classification.1.0 classification.3.1","已發生或洩答任一成立即回測")
allow("twin","costs","兩個工作單價相同")
allow("twin","graph.另案","排除的候選不沿來源展開")
allow("twin","participation.1.1","缺封存事件時單獨補檔無效")
for group in ("action","cross","twin"):
    allow(group,"study","同一研究所有內部引用同步更名，無跨研究比較")
allow("action","checks.0.2 checks.2.2","前三階段否定不參照持續停止日")
allow("action","checks.1.3","已發生優先於否定")
allow("action","checks.3.3 checks.4.3 checks.5.3 checks.6.3 checks.7.3 checks.8.3 checks.9.3 checks.10.3 checks.11.3",
      "持續階段只依行動與明確停止")
allow("action","checks.4.1 checks.6.1 checks.11.1 checks.11.1.0","明確停止已足以判定")
allow("action","checks.5.1 checks.5.1.0 checks.8.1 checks.10.1","未建立連續覆蓋且無明確停止")
allow("action","episodes.0.helper episodes.1.helper episodes.1.helper.0 episodes.2.helper","助手證據不影響個人階段評判")
allow("action","episodes.0.work episodes.0.work.0 episodes.0.work.1","已有期限內的本人停止決定")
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
    if key!="rounds":
        return change(doc,path,value)
    if path==("study",) or path[-1]=="panel_study":
        d=change(doc,("study",),value)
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


def classify(key,source,base):
    try:
        if source["synthetic"] is not True:
            raise Invalid(key+".json synthetic marker")
        result=check.FUNCTIONS[key](source)
    except Invalid as e:
        if len(str(e).split())<2:
            raise
        return 1
    return 2 if encode(result)!=encode(base) else 4


class Census(unittest.TestCase):
    def test_semantics(self):
        start=time.monotonic()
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
        self.assertLess(time.monotonic()-start,60)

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
