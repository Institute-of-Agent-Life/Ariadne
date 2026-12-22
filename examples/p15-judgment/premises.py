"""Handwritten synthetic premises, indexed by document and field.

Fixed stimuli, bounded enumerations, references and relations only. No outputs.
"""
from common import need, utc, encode

SEATS=["Claude Code","Codex","agy"]
STAGES=["open","anonymous_options","sources_revealed","outcome"]
LETTERS=list("甲乙丙")
ROUTES=set("""tree selections selections/{id} jobs jobs/{id} events budget session/{study}
decisions mainline layouts layouts/feedback layouts/settings overview scene habits/effective
runs/{id}/levers runs/{id}/maps runs/{id}/coefficient runs/{id}/units/{u} runs/{id}/records/{r} runs/{id}/trace""".split())


def at(n):
    return f"2025-01-{n:02d}T00:00:00Z"


def operations():
    # Each group binds the literal suffix to its command. A dash means no CLI.
    table={}
    for line in """
authorizations branch authorize
adoptions branch adopt
judgments branch judge
policy/{study} -
budget/confirm -
tasks/{id}/takeover,handback -
jobs/{id}/resolve job resolve
decisions -
deliberations/{id}/ruling -
deliberations/{id}/rounds/{n}/unlock -
nightplans/{id}/confirm night confirm
nightplans/{id}/schedule-choice -
clock/confirm -
library/claims/{id}/adopt -
suggestions/{id}/adopt suggestion adopt
rulesets/{id}/approve,run,withdraw rule *
rulesets/{id}/adoptions rule adopt
coding/sets/{id}/seal code seal
coding/sets/{id}/open code open-set
protocols/{id}/lock,authorize,run,stop,abandon,peek,reveal,correct,close protocol *
protocols/{id}/revisions/{rev}/decisions protocol decide
designs/{id}/launch/decisions -
papers/{id}/revisions/{rev}/decide paper decide
papers/{id}/reviews/{c}/choose paper choose
papers/{id}/export paper export
share/grants share grant
share/grants/{id}/revoke share revoke
retro/mechanisms/{id}/decide retro mechanism
papers/{id}/structures/{sid}/choose paper structure
habits/{id}/confirm -
habits/corrections/{id}/decide,edit,scope,revoke habit *
longterm/settings longterm enable|disable
longterm/records/export,delete -
longterm/groups/{group}/resolve -
panel/studies/{id}/rounds panel round
panel/studies/{id}/absent,materials,discussions,open -
panel/studies/{id}/control panel control
panel/branches/{id}/choose,edit,stop,supply panel branch
panel/from-review panel new --review
panel/followups panel followup
panel/followups/{id}/verify panel followup --verify
twin/sets/{id}/fix,missing,postpone,skip,resume,retake twin set
twin/answers/start twin answer
twin/answers twin answer
twin/peek,reveal twin *
twin/amendments/{id}/decide,confirm,run,continue twin amend
benchmarks/{id}/plan,cross benchmark *
""".strip().splitlines():
        path,cmd=line.split(" ",1)
        pre,_,actions=path.rpartition("/")
        for action in actions.split(","):
            key="POST /v1/"+(pre+"/" if pre else "")+action
            need(key not in table,key,"duplicate operation")
            table[key]={"cli":None if cmd=="-" else cmd.replace("*",action),"export":action=="export"}
    return table


FIXED={
 "decisions":{"operations":operations()},
 "panel":dict(people={"我":"researcher",**dict.fromkeys(SEATS,"seat")},authors=dict(zip(LETTERS,SEATS)),
              invited=["我"]+SEATS,scores={"甲":[85,95,80,83],"乙":[90,82,96,79],"丙":[78,76,81,94]},
              missing="Codex",change=100,blind={"known":"agy","cannot":"Codex","absent":"Claude Code"},
              rubrics=["準確","可驗"],submit=list(map(at,[1,2,3,4])),reveal=at(5),
              opinions=["僅新版","僅新版","先查"],reasons=["混記","顯著","混記"],
              decision="僅新版",finding="混記",permissions=[False,True],review="review-7",task="測量",
              predictions=["可讀取混記","免返工"],texts=["僅限新版","只限新版","新版"],
              labels=[None,SEATS[0],SEATS[1]],factors=[["署名"],["署名","證據"]],
              paper=["稿一","校對"],control="pause"),
 "rounds":dict(seats=SEATS,rounds=STAGES,other=STAGES[:2],extras=["匿名方案","來源","結果","舊意見"],
               old=["結果"],shared=["問題"],challenge=["Codex","agy","可比性"],response=["agy","Codex","待證"],
               supplement=["診斷"],confirmed=False,triggers=["核心","異常","一般"],
               arms={"with":["問題","舊意見"],"without":["問題"],"opposite_history":["問題","反向"]},
               extra="新證據",conditions=[[],["結論"],["理由"],["證據"],["證據","理由"],["證據","理由","結論","討論"]],
               opposite=[["模擬","僅新版"],["模擬","新舊兩版"]],leaked="要求一致，選擇僅新版",
               history=["僅新版","限新"],modes=["free","limited","swap","random"],roles=["支持","反對","審稿"],
               preference=["乙","甲","丙"],author="Codex",order=SEATS,paused="limited",requested=None,
               transitions="rounds submit absent seal lookback question revise materials discussions recommend open".split()),
 "stop":dict(window=8,delta="0.125",minimum=10,cap=24,attempts=48,batch=[2,2],budgets=[2,4],
             modes=["fixed","auto"],pair=[[1,0,None],[1,None,0]],paused=[False,True],progress=[4,16]),
 "habits":dict(switches=[1,2,3],finished=at(5),models=["m1","m2","m3"],
               settings={"dnd":False,"scenario":"compare_tables/difficulty"},layouts=["inline","side","bottom"],
               decisions={"h1":"confirmed","h2":"undecided","h3":"kept"},edits=[["比較","討論"],["比較"],[]],
               modes=["review","this_only"],history=[["rejected","rejected",k] for k in
                    ["manual_apply","other_accept","accepted"]]+[["closed"],["ignored"]],
               legacy=dict(responses=["rejected"]*2,note="晚於忽略判定的關閉",orphan="s9",env=None,node=None,clocks=[True,False]),
               views=["full","summary","none","revoked","error"],counts=[2,3],versions=[["down","down"],["down","none"]],
               conflict=[["甲","乙","up","down"],["甲","甲","up","up"],["甲","甲","up","down"]],
               effective={"old":["甲","乙"],"another":["丙","丁"]},supersedes={"old":["甲"],"another":["丙"]},
               restore=dict(old="restore",another="leave_empty"),decision_seq=0,include_new=False,transitions=[["kept","undecided"],["undecided","kept"],["confirmed","kept"]],
               rules=[1],cli=["list","correct","attach","decide","export"],signals="response manual settings correction habit share revoke".split(),
               locks=[["revoke","confirm"],["confirm","revoke"],["commit","crash","revoke","recover"]],
               cache=dict(valid_until=at(6),now=list(map(at,[6,4,2,4])),last=at(3),stream=[True,False,True,True],timeout=2)),
 "branches":dict(origin="發言",chronological=["欄義","日誌","發言","改判","鄰句","決定"],
                 graph={"欄義":[],"日誌":[],"鄰句":[],"發言":["日誌","欄義"],"摘要":["發言"],"論文":["摘要"],
                        "改判":["發言"],"決定":["欄義"]},positions=["乙","甲","丙","丙"],actors=["Codex"]*3+["我"],
                 links=["temporal","stated"],intervention=[[],["日誌","欄義"],["先查"],["日誌","欄義","先查"]],
                 tone=["只限新版","請只限新版","新版"],paths=[["乙","乙","丙"],["乙","丙","丙"]],
                 supply=[None,at(2)],rediscovery={"at":at(3),"source":"獨立核查","evidence":"日誌"},
                 choices=["wait_me","fix_original","explore"],options=["合併","僅新"],confirmed=False,edit=1,
                 origin_types="decision event sentence experience_stage".split(),clocks=[1,1],
                 explanations=[dict(cause="測量",supports=["欄義"],against=["舊例"]),dict(cause="期限",supports=["截稿"],against=["同期反例"])],
                 evidence=[["研一","緊","投入"],["研一","鬆","拒絕"],["研三","緊","投入"]],
                 failure=at(5),opposite=at(3),reason="能區分兩種機制",months=3,changes=[[1,0,0],[0,1,0],[0,0,1],[1,1,1]],
                 start_week=2,outcomes=["續","續","停","續"],stop=2),
 "twin":dict(periods=["研一","研三","博士二年级"],events=list(map(at,[5,12,20])),cutoffs=list(map(at,[1,9,17])),
             grid=[list(map(at,v)) for v in [[2,3,21],[10,10,11],[18,18,18]]],questions=list("甲乙丙丁"),
             contexts=[[1,0],[13,0],[1,1],[13,1]],early=[0,1,0,1],recent=[0,0,1,1],person=[0,0,1,1],
             reasons=[["期限"]*4,["測量"]*4,["測量"]*4],blank=2,schedule=list(map(at,range(2,8))),
             versions=[1,2],forecast=["研一","研二"],actual="先核查",prediction="合併",today="先核查",independent="更新紀錄",
             paths=["合併","先核查"],summary="摘要：先核查",unanswered=None,reasons_shared=["欄義","欄義","期限","日誌"],peek=0,
             states=[["answer"],["postpone","resume","answer"],["skip","resume","answer"],["answer","retake"]],
             action_at_reveal=[1,1,1,2],participation=[[True,True],[True,False]],marked=[False,True],
             projections="list detail notice search compare timeline stream export".split(),
             classification=[[None,False],[True,True],[True,False],[False,False]],unknown=None,
             note=dict(formed_at=at(1),ingested_at=at(23),anchor="測量",text="先核查"),
             subjects=["測量","測量","期限"],choices=["include","exclude",None],
             graph={"預測":["舊判斷"],"比較":["預測"],"無關":[],"另案":["排除"]},base="舊判斷",
             costs=[2,2],budgets=[2,4],binding=["materials","base","candidates","graph"]),
 "action":dict(plan=[7,14,90],observed=100,max_gap=14,offline=[15,25],reschedule=26,deadline=28,plans=[90,110],
               forecasts=[["yes"]*4,["yes"]*3+["no"],["yes",None,None,None]],
               checks=[["no",[],[],14],["no",[5],[],14],["no",[],[],None],["yes",[1,15],[],None],
                       ["yes",[1],[10],None],["yes",[1],[],None],["stop",[1],[10],None],["stop",[1,15],[],None],
                       ["stop",[1],[],None],["stop",[1,20],[10],None],["yes",[1,16],[],None],["stop",[1],[60],None]]),
 "cross":dict(questions=[f"q{i:02d}" for i in range(20)],models=["舊版","新版"],sources=["研一","補筆記"],
              versions=[1,2],references=[[1,0]]*20,selected=0,rubric="首選",common=["欄義"],budgets=[8,80],
              cost=1,importance=[1,10],available=[False,True],joint=[[1,0],[1,None]],confirmed=[False,True]),
 "gate":dict(points="register start continue recover collect".split(),costs=[2,3],budgets=[[4,5],[5,4],[5,5]],
             usage=[["job-a","u1",2]]*2,states=["enabled","disabled","enabled"],source=["甲","乙"],revoke="甲",
             operations="settings list export delete cancel settle resolve start".split(),handoff=[[False,None],[True,1],[True,2],[True,None]],
             execution=1,batch=["waiting"]*2,registered=[True,False],cancel=0,
             lookup="accepted running finished not_found not_found unsupported".split(),guaranteed=[True]*4+[False]*2,
             resolver="accept_unknown",grants=[["甲",1],["甲",2],["乙",1]],expires=at(8),now=at(8),
             identities=["researcher","simulation","unknown","system",None],role="twin",claimed="researcher",
             outputs=["twin","panel"],token_valid=False,guard=["resolve","continue","grant","confirm"],
             protects=[[True,False],[True,None],[True,True]],views="jobs detail show events stream error cost notice cli records export".split(),
             internal=["lookup","debit"],opened=["answered","postponed","skipped"],owner="longterm",
             access="read start forecast judge release need edit score finish tool recover".split(),modes=["budget","disabled","failed_limit"]),
 "daily":{}
}

FIXED["cross"].update(bank="log",study="甲",period="研一",sparse=[None,None],early_answer=None)
FIXED["twin"].update(anchors=["舊判斷","排除"],orphan_event=False,before_start_edit=True)
FIXED["panel"].update(participating=["我"]+SEATS,exposures=[],filter=dict(seat="agy",version="v1"),
                      schedule=["稿一","校對"],unknown="新版漏記")
FIXED["rounds"].update(study="panel",evidence=["診斷","欄義"],issues=["可比性"],history_parts=["證據","理由","結論","討論"],
    whitelist=FIXED["rounds"]["arms"],discussion_reads=[{"closed":False,"read":False}]*4,
    log=[dict(seq=i,request_id=f"r{i}",op=op,actor="system" if op=="seal" else "researcher")
         for i,op in enumerate(FIXED["rounds"]["transitions"],1)])
FIXED["rounds"]["log_round"]=dict(round="transition",condition="independent",
    seats=["Claude Code","agy"],absent_after=at(5))
FIXED["rounds"]["log"][1]["execution"]=dict(panel_study="panel",round="transition",
    condition="independent",rep=1,seat="Claude Code",attempt=1,discussion=None)
FIXED["rounds"]["log"][2].update(seat="agy",at=at(6))
FIXED["gate"]["rights_log"]=[dict(seq=i,op=op,source="甲",version=i)
                             for i,op in enumerate(["withdraw","grant"],1)]
FIXED["gate"]["checkpoints"]=[dict(point=p,at=at(8),rights=i,states=i+1)
                              for i,p in zip([0,0,1,2,2],FIXED["gate"]["points"])]
FIXED["action"].update(study="甲",sealed_plan=0,reassess={"experience":"改期","forecast":1},
                       plan_versions=[1,1,1],forecast_experiences=["預試"]*3)
FIXED["branches"].update(sources=["欄義","舊例","同期反例","截稿"],horizon=3,starts=[2]*4,step_at=at(2),reads=dict.fromkeys(["copy","search","paragraph","summary"],["欄義"]),
                         people={"Codex":"seat","我":"researcher"},
                         materials={"獨立核查":{"evidence":"日誌","available_at":at(3)}})
FIXED["branches"]["trace"]={phase:[dict(start=2,conditions=c,choice=v,
    state="stopped" if phase=="after_stop" and n==2 else "running")
    for n,(c,v) in enumerate(zip(FIXED["branches"]["changes"],choices))]
    for phase,choices in [("before","續續停續"),("after_edit","續停停續"),("after_stop","續停停續")]}
FIXED["twin"].update(study="甲",prediction_ids=["預測","另案","無關"],decision_ids=["預測","另案","無關"],
    participation=[[True,True],[True,False],[True,True],[True,True]],marked=[[],[[1,1]]],
    sealed_events=[[i,j] for i in range(4) for j in range(2) if (i,j)!=(1,1)])
FIXED["decisions"]["actors"]=dict.fromkeys(["http","cli","tool","recovery","export"],"simulation")

FIXED["twin"].update(before_routes=["list","notice","branch"],due_routes=["question","notice","preview"])
ADDITIONAL={"twin":"forecast_log","habits":"feedback events reason judgments preview","panel":"series","rounds":"attempts",
            "branches":"planned","action":"episodes","stop":"series","cross":"cells exceptions design_ref","daily":"before after"}


def structure(key,d):
    expected={"synthetic",*FIXED[key],*ADDITIONAL.get(key,"").split()}
    need(type(d) is dict and set(d)==expected,key+".json","fields "+str(expected.symmetric_difference(d) if type(d) is dict else "object"))
    for name,v in d.items():
        typ=type(FIXED[key][name]) if name in FIXED[key] else (
            bool if name=="synthetic" else dict if name in ("preview","before","after","design_ref") else list)
        need(type(v) is typ and (typ not in (list,dict) or v or name=="exposures"),key+".json "+name,"type/empty")


def condition(key,d):
    def fixed(name,x,y):
        need(encode(x)==encode(y),key+".json "+name,"fixed stimulus")
    fixed("synthetic",d["synthetic"],True)
    for k,v in FIXED[key].items():
        fixed(k,d[k],v)
    if key=="panel":
        fixed("series",len(d["series"]),4)
        for i,r in enumerate(d["series"]):
            fixed("series."+str(i),{k:t for k,t in r.items() if k!="answers"},
                  dict(study="review-7" if i<2 else "review-6",task="測量",version="v1" if i<2 else None,question="核查",material="欄義",seat="agy",prior=i%2==0))
            need(type(r.get("answers")) is list and len(r["answers"])==(10 if i<2 else 1) and
                 all(type(a) is int and a in (0,1) for a in r["answers"]),"panel.json series.answers","binary repeats")
            if i>=2:
                fixed("series.unknown",r["answers"],[3-i])
    if key=="habits":
        fixed("feedback",len(d["feedback"]),6)
        for i,row in enumerate(d["feedback"]):
            j=i//2
            node=["比較","討論","比較"][j]
            common=dict(suggestion_id=f"s{j}",seq=i+1,env="大" if j<2 else "小",node=node,events_head=0)
            if i%2:
                fixed("feedback.response",row,dict(common,type="response",response="closed",at=at(2)))
            else:
                fixed("feedback.shown",row,dict(common,type="shown",at=at(1),scenario=d["settings"]["scenario"],
                    reason="三表",layout_id="side",round_id=dict(study="甲" if j<2 else "乙",node=node,decision_seq=0)))
        fixed("events",d["events"],[dict(seq=i+1,at=at(i+6),node=n,study="甲",type="applied",layout_id="side",via="manual")
                                   for i,n in enumerate(["比較","討論"])])
        fixed("reason",d["reason"],[dict(suggestion_id="s0",origin=o,text=t) for o,t in
                    [("system","未說明"),("researcher","当时我在写理论解释")]])
        fixed("judgments",d["judgments"],[dict(id=f"h{i+1}",version=1,about="timing" if i==1 else "layout",
              confirmed=i!=1,source="helper",effect="suppress" if i==1 else "down",
              cites=["s2" if i==2 else "s0"],statement=t) for i,t in enumerate(["我不喜欢并排布局","勿擾","缺列"])])
        fixed("preview",d["preview"],dict(version=1,researcher_setting=1,output_before=d["layouts"],
              output_after=["side","inline","bottom"],candidates=[dict(id=k,version=1) for k in d["layouts"]],
              rule_version=d["rules"][0],settings=[1,2],corrections=[1],habits=[1]*3,contexts=["比較"],items=["h1"]))
    if key=="rounds":
        fixed("attempts",len(d["attempts"]),12)
        for i,r in enumerate(d["attempts"]):
            s,j=divmod(i,4)
            fixed("attempts."+str(i),[r.get(k) for k in ("seat","round","initial","basis","revised")],
                  [SEATS[s],STAGES[j],[["可識別","限新","限新","限新"],["漏記","暫緩","暫緩","解除"],
                  ["須可比","限新","限新","推廣"]][s][j],"診斷" if i==7 else "欄義","限新" if i==11 else r["initial"]])
            need(set(r)==set("seat round initial basis revised session received revisit identity".split()) and
                 r["session"]==f"S{s}{j}","rounds.json attempts.session","execution identity")
    if key=="stop":
        need(len(d["series"])==5 and all(isinstance(s,str) and s and set(s)<=set("01-") for s in d["series"]),
             "stop.json series","binary or failure")
    if key=="action":
        fixed("episodes",d["episodes"],[dict(id=k,want=w,decide=b,start=a,work=x,helper=y,stop=z)
              for k,w,b,a,x,y,z in [("預試",1,2,5,[5,12],[],[14]),("補記",1,2,8,[8],[21],[]),("缺漏",None,None,None,[],[],[]),("改期",1,2,5,[5,12],[21],[])]])
    if key=="branches":
        fixed("planned",d["planned"],[dict(model="估計",sample=s,evidence="欄義",executed=False,value=None) for s in d["options"]])
    if key=="cross":
        fixed("cells",len(d["cells"]),4)
        for i,row in enumerate(d["cells"]):
            fixed("cells.model/visible",{k:v for k,v in row.items() if k!="output"},
                  dict(model=d["models"][i//2],visible=[d["sources"][i%2]]))
            v=row.get("output")
            need(type(v) is list and len(v)==len(d["questions"]) and all(type(x) is int and x in (0,1) for x in v),
                 "cross.json cells.output","one binary choice per question")
    if key=="daily":
        for phase in ("before","after"):
            w=d[phase]
            fixed(phase+".fields",sorted(w),["extra","files","responses"])
            fixed(phase+".extra",w["extra"],{"longterm/settings":phase=="before",
                  "longterm/ledger":[dict(owner="longterm",job="長期",charges=[7],events=["內部"],seat="agy")]})
            fixed(phase+".files",sorted(w["files"]),sorted("daily/"+r+".json" for r in ROUTES|{"ledger"}))
            fixed(phase+".responses",sorted(r["route"] for r in w["responses"]),sorted("GET /v1/"+r for r in ROUTES))
            for r in w["responses"]:
                fixed(r["route"],sorted(r),["body","reads","route"])
