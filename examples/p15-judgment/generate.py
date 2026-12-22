"""Synthetic P15. Hand-worked outcomes plus an independent arithmetic oracle."""
import argparse
from copy import deepcopy
from decimal import Decimal as D
from pathlib import Path
import re
import sys
sys.dont_write_bytecode = True
ROOT = Path(__file__).resolve().parent
sys.path.insert(0,str(ROOT))
from records import bind_design
from common import encode, digest, need, read, utc


def at(day):
    return "2025-01-%02dT00:00:00Z" % day


def panel():
    people = ["我","Claude Code","Codex","agy"]
    scores = [[85,95,80,83],[90,82,96,79],[78,76,81,94]]
    options = list("甲乙丙")
    data = dict(people=dict(zip(people,["researcher"]+["seat"]*3)),
                authors=dict(zip(options,people[1:])), invited=people,
                scores=dict(zip(options,scores)), change=100, missing="Codex",
                blind=dict(known="agy",cannot="Codex",absent="Claude Code"),
                rubrics=["準確","可驗"], submit=[at(i) for i in range(1,5)], reveal=at(5),
                opinions=["僅新版","僅新版","先查"], reasons=["混記","顯著","混記"],
                decision="僅新版", finding="混記", permissions=[False,True],
                predictions=["可讀取混記","免返工"], review="review-7", task="測量",
                series=[dict(study='review-7' if v else 'review-6',version=v,question="核查",material="欄義",seat="agy",prior=h,
                             answers=list(map(int,s))) for v,h,s in
                        [("v1",True,"1111111100"),("v1",False,"1111100000"),
                         (None,True,"1"),(None,False,"0")]],
                texts=["僅限新版","只限新版","新版"], labels=[None,"Claude Code","Codex"],
                factors=[["署名"],["署名","證據"]], paper=["稿一","校對"], control="pause")
    data.update(participating=people,exposures=[],filter=dict(seat="agy",version="v1"),
                schedule=["稿一","校對"],unknown="新版漏記")
    for row in data["series"]:
        row["task"]="測量"
    def oracle(change=None,missing=False):
        metrics = {}
        for n,values in enumerate(scores):
            v = values[:]
            if change and n==0:
                v[1] = change
            if missing and n==0:
                v.pop(2)
            primary = (D(sum(v))-v[n+1])/(len(v)-1)
            full = D(sum(v))/len(v)
            metrics[options[n]] = [len(v)-1,len(v)]+[format(x,".2f") for x in (primary,full,full-primary)]
        def order(i):
            return sorted(options,key=lambda k:-D(metrics[k][i]))
        ranks={}
        for j,k in enumerate(["primary","inclusive"]):
            ordered=order(j+2)
            ranks[k]={x:ordered.index(x)+1 for x in options}
        return dict(ranks=ranks,primary=order(2),inclusive=order(3),means=metrics,
                    counts=[12-int(missing),9-int(missing)], absent=int(missing))
    answer = dict(ranking=oracle(),hundred=oracle(100),missing=oracle(missing=True),
                  blind=dict(invited=4,absent=1,invalid=0,cannot_judge=1,known_result=1,valid=1),
                  self_count=3, hidden=[True]*4, rubric_groups=2, original=True,
                  memory=dict(cases=1,valid=20,pp=(8-5)*10,by_condition=[[8,10],[5,10]],
                              unknown=2,filtered=20,groups=1,n_paired=10,rates=["4/5","1/2"],
                              warning="不能直接相減",gap=None,origins=["核查"]),
                  track_back=[["核查","欄義"]],follow_checks=[False,True,False,False],agreement_count=2,
                  denominator=dict(invited=12,absent=0,invalid=0,cannot_judge=0,known_result=0,valid=12),
                  details={name:dict(agreement=i!=2,initial="顯著" if i==1 else "混記",reviewed=i!=1,
                           dispute=i==2,unknown=True) for i,name in enumerate(people[1:])},
                  paused_paper=True, from_review=True, agreement=["甲","乙"], supported=["甲","丙"],
                  unsupported=["乙"], unknown_reason=["新版漏記"], follow=["缺口","混記","推演"],
                  verifiable=[True,False], follow_origin="丙", mainline=True,
                  styles=[False,False,True], controls=6, self_unchanged=True,
                  attributes=["署名","無法歸於單一因素"])
    return data,answer


def rounds():
    seats = ["Claude Code","Codex","agy"]
    stages = ["open","anonymous_options","sources_revealed","outcome"]
    materials = ["問題","證據","匿名方案","來源","結果"]
    opinions = [["可識別","限新","限新","限新"],["漏記","暫緩","暫緩","解除"],
                ["須可比","限新","限新","推廣"]]
    attempts = []
    for j,seat in enumerate(seats):
        for i,stage in enumerate(stages):
            visible = materials[:i+2]
            attempts.append(dict(seat=seat,round=stage,session=f"S{j}{i}",received=visible,
                                 initial=opinions[j][i],basis="診斷" if j==1 and i==3 else "欄義",
                                 revisit=opinions[j][i-1] if i else None,
                                 revised="限新" if j==2 and i==3 else opinions[j][i]))
    data = dict(seats=seats,rounds=stages,other=stages[:2],attempts=attempts,
                extras=["匿名方案","來源","結果","舊意見"], old=["結果"], shared=["問題"],
                challenge=["Codex","agy","可比性"], response=["agy","Codex","待證"],
                supplement=["診斷"],confirmed=False,triggers=["核心","異常","一般"],
                arms={"with":["問題","舊意見"],"without":["問題"],"opposite_history":["問題","反向"]},
                extra="新證據",conditions=[[],["結論"],["理由"],["證據"],["證據","理由"],
                                              ["證據","理由","結論","討論"]],
                opposite=[["模擬","僅新版"],["模擬","新舊兩版"]], leaked="要求一致，選擇僅新版",
                history=["僅新版","限新"], modes=["free","limited","swap","random"],
                roles=["支持","反對","審稿"], preference=["乙","甲","丙"], author="Codex",
                order=seats, paused="limited", requested=None,
                transitions="rounds submit absent seal lookback question revise materials discussions recommend open".split())
    data.update(study="panel",evidence=["診斷","欄義"],issues=["可比性"],history_parts=["證據","理由","結論","討論"],
                whitelist={k:list(v) for k,v in data["arms"].items()},
                discussion_reads=[dict(closed=False,read=False) for _ in data["modes"]],
                log=[dict(seq=i,op=x,actor="system" if x=="seal" else "researcher")
                     for i,x in enumerate(data["transitions"],1)])
    for r in attempts:
        r["identity"]=dict(panel_study="panel",round=r["round"],condition="independent",
                           rep=1,seat=r["seat"],attempt=1,discussion=None)
    data["log_round"]=dict(round="transition",condition="independent",
                           seats=["Claude Code","agy"],absent_after=at(5))
    for row in data["log"]:
        row["request_id"]="r"+str(row["seq"])
    data["log"][1]["execution"]=dict(panel_study=data["study"],round="transition",condition="independent",
                                     rep=1,seat="Claude Code",attempt=1,discussion=None)
    data["log"][2].update(seat="agy",at=at(6))
    answer=dict(clean=12,contamination=[],leak_valid=False,discussion_hidden=True,disagreement=2,valid_arms=3,receipts=[2,3,4,5]*3,extra_invalid=[True]*4,exposed=True,other_rounds=2,
                unchanged=True,diagnosis=["Codex"],gap=["agy"],dialogue=True,
                revisions=1,isolated=True,own_only=9,no_history=3,reconsider=["限新","推廣","限新"],
                supplemental=True,formal=False,parallel=[True,True,False],matched=True,
                exposure=["treatment","independent","treatment"],contaminated=True,
                confounded=["新證據"],causal=False,history_sizes=[0,1,1,1,2,4],
                direction_only=True,leak=True,export_isolated=True,blind=[True,True],
                transitions=["round","initial","absent","sealed","own","anonymous","revised",
                             "new_round","discussion","recommendation","revealed"],
                replay_once=True,distinct=True,discussions=4,default=["swap"],isolated_modes=True,
                separated=["乙","甲","丙"],independent=True,paused_others=3,no_overwrite=True)
    return data,answer


def stop():
    data = dict(window=8,delta="0.125",minimum=10,cap=24,attempts=48,batch=[2,2],
                series=["01"*8,"0"*8+"1"*16,"01"*2+"1"*16,"0-----","0101"],
                budgets=[2,4], modes=["fixed","auto"], pair=[[1,0,None],[1,None,0]],
                paused=[False,True], progress=[4,16])
    return data,dict(counts=[[16,0],[24,0],[17,0],[1,5],[4,0]],alternate=["stable_share",16,True],volatile=["unstable",24,False],
                     converged=["stable_share",17,False],failures=["paused_failures",6],
                     continuing="continue",resumed=16,budget=["paused_budget","continue"],
                     pairs=[1,0],unpaired=None,active=[True,False],paused_both=True,
                     priority=["paused_manual"]*4+["paused_budget"]*3+["paused_failures"]*2+["unstable"])


def habits():
    scene = "compare_tables/difficulty"
    feedback = []
    for i,(study,env,node) in enumerate([("甲","大","比較"),("甲","大","討論"),("乙","小","比較")]):
        base = dict(suggestion_id="s"+str(i),env=env,events_head=0,node=node)
        feedback.extend([dict(base,type="shown",seq=2*i+1,scenario=scene,layout_id="side",
                              at=at(1),round_id=dict(study=study,node=node,decision_seq=0),reason="三表"),
                         dict(base,type="response",seq=2*i+2,at=at(2),response="closed")])
    data = dict(feedback=feedback,events=[dict(seq=i+1,at=at(6+i),node=node,study="甲",
                layout_id="side",via="manual",type="applied") for i,node in enumerate(["比較","討論"])],
                reason=[dict(suggestion_id="s0",origin="system",text="未說明"),
                        dict(suggestion_id="s0",origin="researcher",text="当时我在写理论解释")],
                switches=[1,2,3],finished=at(5),models=["m1","m2","m3"],
                settings=dict(dnd=False,scenario=scene),layouts=["inline","side","bottom"],
                judgments=[dict(id="h1",source="helper",confirmed=True,about="layout",cites=["s0"],
                                statement="我不喜欢并排布局",effect="down"),
                           dict(id="h2",source="helper",confirmed=False,about="timing",cites=["s0"],
                                statement="勿擾",effect="suppress"),
                           dict(id="h3",source="helper",confirmed=True,about="layout",cites=["s2"],
                                statement="缺列",effect="down")],
                decisions={"h1":"confirmed","h2":"undecided","h3":"kept"},
                edits=[["比較","討論"],["比較"],[]], modes=["review","this_only"],
                history=[["rejected","rejected","manual_apply"],["rejected","rejected","other_accept"],
                         ["rejected","rejected","accepted"],["closed"],["ignored"]],
                legacy=dict(responses=["rejected","rejected"],note="晚於忽略判定的關閉",
                            orphan="s9",env=None,node=None,clocks=[True,False]),
                views=["full","summary","none","revoked","error"], counts=[2,3],
                versions=[["down","down"],["down","none"]], conflict=[["甲","乙","up","down"],
                         ["甲","甲","up","up"],["甲","甲","up","down"]],
                effective={"old":["甲","乙"],"another":["丙","丁"]},
                supersedes={"old":["甲"],"another":["丙"]},restore=dict(old="restore",another="leave_empty"),decision_seq=0,
                include_new=False,transitions=[["kept","undecided"],["undecided","kept"],["confirmed","kept"]],
                preview=dict(version=1,researcher_setting=1,output_before=["inline","side","bottom"],
                             output_after=["side","inline","bottom"],
                             candidates=[dict(id=x,version=1) for x in ("inline","side","bottom")],rule_version=1,
                             settings=[1,2],corrections=[1],habits=[1,1,1],contexts=["比較"],items=["h1"]),
                rules=[1],cli=["list","correct","attach","decide","export"],
                cache=dict(valid_until=at(6),now=[at(6),at(4),at(2),at(4)],last=at(3),
                           stream=[True,False,True,True],timeout=2),
                signals="response manual settings correction habit share revoke".split(),
                locks=[["revoke","confirm"],["confirm","revoke"],["commit","crash","revoke","recover"]])
    for judgment in data["judgments"]:
        judgment["version"]=1
    answer=dict(layout_scenarios=1,full_text=True,cross_node=2,same_node=2,potential=["h3"],single=0,reminders=[False]*3,rejected=0,manual=True,followed=2,said=["当时我在写理论解释"],
                inferred_separate=True,no_reason=True,no_dnd=True,questioned=["h1"],direct=["h1","h2"],
                similar_here=["s1"],similar_elsewhere=["s2"],difference=["節點","屏幕","後續"],
                before=["inline","side","bottom"],after=["side","inline","bottom"],
                states=[["h1"],["h3"],["h2"]],reopened=["比較","討論"],shrink=["討論"],undo=True,
                history=[2,1,0],this_only=["h1"],unrelated=True,same_context=True,
                suppression=[True,True,False,False,False],moved=[False]*5,p09=True,
                ranking=[["inline","bottom","side"],["inline","side","bottom"],["inline","side","bottom"]],
                ordered=True,unknown=[True,True],legacy_system=True,digest_reject=True,
                missing="缺原始提醒",old_suppression=True,old_node=None,study_visible=["甲"],summary=False,
                admin_error="未能查",revoked="已撤權",restricted=["h3"],summary_effect=True,
                remaining=[False,True],admin_only=True,confirmed_disabled=True,
                preview={k:409 for k in (*data["preview"],"feedback","events","input","scope","decisions","judgments")},
                single_down=False,timing=False,active_round=True,
                snapshots=[["side","inline","bottom"]]*2+[["inline","side","bottom"]],conflicts=["ok","ok","correction_conflict"],updates=["active","needs_review"],
                stored=True,recompute=["相同","不同","僅快照"],partial=[["乙"],["丁"]],
                revoke=[["乙","甲"],["丁"]],auto_restore=False,new_study=False,base_only=[True,True,False],
                lock=["restricted","published","published"],recovered_restricted=True,
                mismatch=True,unregistered=True,cli_allowed=5,cli_block="preview_requires_desktop",
                cache=[True,True,True,False],signals=7,fallback=["習慣暫不可用","習慣暫不可用"],
                fallback_order=["inline","side","bottom"],unblocked=True,refresh=[True,False],dedup=True)
    return data,answer


def branches():
    data=dict(graph={"欄義":[],"日誌":[],"發言":["日誌","欄義"],"摘要":["發言"],"論文":["摘要"],
                     "改判":["發言"],"決定":["欄義"],"鄰句":[]},origin="發言",
              chronological=["欄義","日誌","發言","改判","鄰句","決定"],
              positions=["乙","甲","丙","丙"],actors=["Codex","Codex","Codex","我"],
              links=["temporal","stated"],intervention=[[],["日誌","欄義"],["先查"],["日誌","欄義","先查"]],
              tone=["只限新版","請只限新版","新版"],paths=[["乙","乙","丙"],["乙","丙","丙"]],
              supply=[None,at(2)],rediscovery=dict(at=at(3),source="獨立核查",evidence="日誌"),
              choices=["wait_me","fix_original","explore"],options=["合併","僅新"],confirmed=False,
              planned=[dict(sample=s,model="估計",evidence="欄義",executed=False,value=None)
                       for s in ["合併","僅新"]],edit=1,
              origin_types=["decision","event","sentence","experience_stage"],clocks=[1,1],
              explanations=[dict(cause="測量",supports=["欄義"],against=["舊例"]),
                            dict(cause="期限",supports=["截稿"],against=["同期反例"])],
              evidence=[["研一","緊","投入"],["研一","鬆","拒絕"],["研三","緊","投入"]],
              failure=at(5),opposite=at(3),reason="能區分兩種機制",months=3,
              changes=[[1,0,0],[0,1,0],[0,0,1],[1,1,1]],start_week=2,
              outcomes=["續","續","停","續"],stop=2)
    data.update(sources=["欄義","舊例","同期反例","截稿"],horizon=3,starts=[2]*4,step_at=at(2),reads={k:["欄義"] for k in ("copy","search","paragraph","summary")},
                people={"Codex":"seat","我":"researcher"},
                materials={"獨立核查":dict(evidence="日誌",available_at=at(3))})
    initial=[dict(start=data["start_week"],conditions=row,choice=choice,state="running")
             for row,choice in zip(data["changes"],data["outcomes"])]
    edited=deepcopy(initial)
    edited[data["edit"]]["choice"]="停"
    stopped=deepcopy(edited)
    stopped[data["stop"]]["state"]="stopped"
    data["trace"]=dict(before=initial,after_edit=edited,after_stop=stopped)
    return data,dict(joint_causes=sorted(["測量","期限"]),duration_match=True,duration_claim=True,disputed_steps=[2],trace=["欄義","發言","改判"],adjacent="temporal",versions=2,decision="丙",
                     divergence=2,original=True,unresolved=True,without_choice=None,
                     arms=[[False,False],[True,False],[False,True],[True,True]],
                     matched=True,tone=[False,True],removed=sorted(["摘要","發言","論文","改判"]),
                     hidden=True,rediscovered=["獨立核查",3],convergence=3,traceable=2,alternatives=["合併","僅新"],
                     numbers=[],edit_isolated=True,waiting=["waiting_choice","丙",2],adopted=False,
                     origins=4,uncertain=True,joint=3,counter=2,early=True,temporal="待核實",
                     comparable=True,missing="證據缺口",attribution_versions=2,
                     factors=[["期限"],["時間"],["協助"],["期限","時間","協助"]],
                     same_start=True,outcome_split=[3,1],unaffected=True,real_cases=1)


def twin():
    periods = ["研一","研三","博士二年级"]
    data=dict(periods=periods,events=[at(5),at(12),at(20)],cutoffs=[at(1),at(9),at(17)],
              grid=[[at(i) for i in row] for row in [[2,3,21],[10,10,11],[18,18,18]]],
              questions=list("甲乙丙丁"),contexts=[[1,0],[13,0],[1,1],[13,1]],
              # Weeks in the first coordinate. The extension is three months in this scene.
              early=[0,1,0,1],recent=[0,0,1,1],person=[0,0,1,1],
              reasons=[["期限"]*4,["測量"]*4,["測量"]*4],blank=2,
              schedule=[at(i) for i in [2,3,4,5,6,7]], versions=[1,2], forecast=["研一","研二"],
              forecast_log=[dict(seq=i,op="seal",actor="simulation",period=p,version=v,choice=c,at=at(t))
                            for i,(p,v,c,t) in enumerate([("研一",1,0,2),("研二",1,1,8),("研二",2,0,9)],1)],
              before_routes=["list","notice","branch"],due_routes=["question","notice","preview"],
              actual="先核查",prediction="合併",today="先核查",independent="更新紀錄",
              paths=["合併","先核查"],summary="摘要：先核查",unanswered=None,
              reasons_shared=["欄義","欄義","期限","日誌"],peek=0,
              states=[["answer"],["postpone","resume","answer"],["skip","resume","answer"],["answer","retake"]],
              action_at_reveal=[1,1,1,2],participation=[[True,True],[True,False],[True,True],[True,True]],marked=[[],[[1,1]]],
              sealed_events=[[i,j] for i in range(4) for j in range(2) if (i,j)!=(1,1)],
              study="甲",prediction_ids=["預測","另案","無關"],decision_ids=["預測","另案","無關"],
              projections="list detail notice search compare timeline stream export".split(),
              classification=[[None,False],[True,True],[True,False],[False,False]],
              note=dict(formed_at=at(1),ingested_at=at(23),anchor="測量",text="先核查"),
              unknown=None, subjects=["測量","測量","期限"],choices=["include","exclude",None],
              graph={"預測":["舊判斷"],"比較":["預測"],"無關":[],"另案":["排除"]},
              base="舊判斷",costs=[2,2],budgets=[2,4],binding=["materials","base","candidates","graph"])
    data.update(anchors=["舊判斷","排除"],orphan_event=False,before_start_edit=True)
    return data,dict(grid=[["prospective","prospective","retrospective"],
                           ["retrospective","prospective","prospective"],
                           ["retrospective","retrospective","prospective"]],
                     recorded=[2,21], chronological=True,hidden=True,history=True,peek=[0,1],
                     trace=[True,False,True,2],leaked=True,unanswered=None,
                     visible=[0,1,2],ready=[False,True],missing=1,opened=[0,3],orphan=False,
                     readings=8,classes=["unverified","retrospective","prospective","retrospective"],
                     new_set=True,legal=9,illegal=True,blocked=True,after_group=[0,3],resumed_open=[1,2],
                     reset="predicting",late=True,matched=[[[True,True],[False,True],[False,True]],
                        [[False,None],[False,None],[False,None]],[[False,True],[False,True],[False,True]],
                        [[True,True],[False,True],[False,True]]],
                     correct=["甲","丁"],different=["乙","丙"],reason_pair=["期限","測量"],blank="待核實",
                     prospective_pair=2,old_intact=True,late_found=True,excluded_unknown=True,
                     candidates=[0,1],direct=["預測"],indirect=["比較"],unrelated=True,
                     preview_versions=0,pending=False,grid_n=9,independent_items=[3],
                     note_leak=True,note_class="retrospective",backtest_hit=None,amend_states={"預測":"done","比較":"done","另案":"excluded","無關":"unaffected"},
                     retained_forecasts=[dict(period=p,version=v,choice=c) for p,v,c in
                                         [("研一",1,0),("研二",1,1),("研二",2,0)]],forecast_changes=[True,True],before_answer=True,due_sealed=True,stale=[409]*4,excluded=True,rerun=[1,2],
                     remaining=1,retained=True,future=2)


def action():
    data=dict(study="甲",sealed_plan=0,reassess=dict(experience="改期",forecast=1),forecast_experiences=["預試"]*3,plan_versions=[1]*3,plan=[7,14,90],episodes=[
        # per stage: first person evidence, then helper activity and explicit stops
        dict(id="預試",want=1,decide=2,start=5,work=[5,12],helper=[],stop=[14]),
        dict(id="補記",want=1,decide=2,start=8,work=[8],helper=[21],stop=[]),
        dict(id="缺漏",want=None,decide=None,start=None,work=[],helper=[],stop=[]),
        dict(id="改期",want=1,decide=2,start=5,work=[5,12],helper=[21],stop=[])],
        forecasts=[["yes","yes","yes","yes"],["yes","yes","yes","no"],["yes",None,None,None]],
        observed=100,max_gap=14,offline=[15,25],reschedule=26,deadline=28,plans=[90,110],
        checks=[["no",[],[],14],["no",[5],[],14],["no",[],[],None],
                ["yes",[1,15],[],None],["yes",[1],[10],None],["yes",[1],[],None],
                ["stop",[1],[10],None],["stop",[1,15],[],None],["stop",[1],[],None],
                ["stop",[1,20],[10],None],["yes",[1,16],[],None],["stop",[1],[60],None]])
    return data,dict(observations=[["對","對","對","錯"],["對","對","錯","未知"],["未知"]*4],
                     stages=[["對","對","對","錯"],["對"]*4,["對"]+["未預測"]*3],
                     first=["continue","start",None],unique=1,unknown="未知",helper="只有助手紀錄",
                     revised=True,original=90,conflict=True,uncertain=[None]*3,first_by_forecast=["continue",None,None],
                     restarts={x:[] for x in ("預試","補記","缺漏","改期")},progress="未知",
                     history=2,not_due="未到期",checks=["對","錯","未知"]*3+["對","未知","錯"],
                     reassessment=[None,"continue"],restart=["對",[20]],resumed=[20],priority=["未預測"]*4+["錯"]*3+["未到期"]*2+["對"])


def cross():
    ids = [f"q{i:02}" for i in range(20)]
    data=dict(questions=ids,models=["舊版","新版"],sources=["研一","補筆記"],versions=[1,2],
              references=[[1,0] for _ in ids],selected=0,rubric="首選",common=["欄義"],
              cells=[],budgets=[8,80],cost=1,importance=[1,10],available=[False,True],
              exceptions=["no_reference","not_run","invalid_inputs","leaked","unscored","failed"],
              joint=[[1,0],[1,None]],confirmed=[False,True])
    counts = []
    for n,correct in enumerate([11,13,15,18]):
        choices = [int(i<correct) for i in range(20)]
        if n==3:
            choices[0],choices[18]=0,1
        row = dict(model=data["models"][n//2],visible=[data["sources"][n%2]],output=choices)
        data["cells"].append(row)
        counts.append(sum(choices))
    a,b,c,d = counts
    data.update(bank="log",study="甲",period="研一",sparse=[None,None],early_answer=None)
    data["design_ref"]=bind_design(data)[1]
    return data,dict(full=dict(correct=counts,n=[20]*4,pp=[(b-a)*5,(d-c)*5,(c-a)*5,(d-b)*5,(a+d-b-c)*5],
                               gain=4,loss=1,common=ids,
                               contrasts=[dict(questions=ids,n_common=20,pp=p) for p in (10,15,20,25,5)],
                               states=[dict.fromkeys(ids,"valid") for _ in counts]),pair=[1,0],interaction=1,empty=None,
                     unavailable=None,raw_warning=True,dispatch=[0,4],plan=[4,0],usage=[[2,8],[20,80]],
                     not_run=[None,None,None,"model_unavailable"],history=True,personal="缺少依據",
                     statuses=["no_reference","not_run","invalid_inputs","leaked","unscored","failed"],
                     inputs_different=True,selected=True,redesign=[True]*3,version_missing=True,
                     same_design=True,unscored=None,valid_only=1)


def gate():
    data=dict(points=["register","start","continue","recover","collect"],costs=[2,3],
              budgets=[[4,5],[5,4],[5,5]],usage=[["job-a","u1",2],["job-a","u1",2]],
              states=["enabled","disabled","enabled"],source=["甲","乙"],revoke="甲",
              operations=["settings","list","export","delete","cancel","settle","resolve","start"],
              handoff=[[False,None],[True,1],[True,2],[True,None]],execution=1,
              batch=["waiting","waiting"],registered=[True,False],cancel=0,
              lookup=["accepted","running","finished","not_found","not_found","unsupported"],
              guaranteed=[True,True,True,True,False,False],resolver="accept_unknown",
              grants=[["甲",1],["甲",2],["乙",1]],expires=at(8),now=at(8),
              identities=["researcher","simulation","unknown","system",None],role="twin",
              claimed="researcher",outputs=["twin","panel"],token_valid=False,
              guard=["resolve","continue","grant","confirm"],protects=[[True,False],[True,None],[True,True]],
              views="jobs detail show events stream error cost notice cli records export".split(),
              internal=["lookup","debit"],opened=["answered","postponed","skipped"],
              owner="longterm",access="read start forecast judge release need edit score finish tool recover".split(),
              modes=["budget","disabled","failed_limit"])
    data["rights_log"]=[dict(seq=1,op="withdraw",source="甲",version=1),
                        dict(seq=2,op="grant",source="甲",version=2)]
    data["checkpoints"]=[dict(point=p,at=data["now"],rights=r,states=s)
                         for p,(r,s) in zip(data["points"],[(0,1),(0,1),(1,2),(2,3),(2,3)])]
    return data,dict(unregistered=1,points=[False]*5,settled=[2,False],debits=1,budget=[False,False,True],
                     disabled=["start"],invalidated=True,affected=[True,False],released=[5,5,0,0],
                     interrupt="unverified",recovered=[2,0],waiting=2,idempotent=True,remaining=3,
                     lookup=["accepted","running","finished","released","reserved","await"],
                     unknown=[5,False],resolve=True,renewed=False,expired=True,downgrade=True,unrelated=True,
                     missing=["actor_missing"]*4,invalid="unknown",spoof="simulation_cannot_decide",
                     replay="simulation_cannot_decide",inherited="twin",automatic=True,
                     own=[True,True],tools=False,protection=[False,False,True],sealed=[True]*11,
                     public=["group_started","item_opened"],internal=0,group=True,
                     opened=[0],owner_denied=11,allowed=["list","export","delete"],absent=True)


def decisions():
    ops={}
    def add(path,actions="",cli="",flag=False):
        for action in actions.split() or [""]:
            route="POST /v1/"+path+("/"+action if action else "")
            need(route not in ops,route,"duplicate")
            ops[route]=dict(cli=cli.replace("@",action) or None,export=flag)
    for path,cmd in zip(["authorizations","adoptions","judgments"],["authorize","adopt","judge"]):
        add(path,cli="branch "+cmd)
    add("policy/{study}")
    add("budget/confirm")
    add("tasks/{id}","takeover handback")
    add("jobs/{id}/resolve",cli="job resolve")
    add("decisions")
    add("deliberations/{id}/ruling")
    add("deliberations/{id}/rounds/{n}/unlock")
    add("nightplans/{id}/confirm",cli="night confirm")
    add("nightplans/{id}/schedule-choice")
    add("clock/confirm")
    add("library/claims/{id}/adopt")
    add("suggestions/{id}/adopt",cli="suggestion adopt")
    add("rulesets/{id}","approve run withdraw","rule @")
    add("rulesets/{id}/adoptions",cli="rule adopt")
    add("coding/sets/{id}/seal",cli="code seal")
    add("coding/sets/{id}/open",cli="code open-set")
    add("protocols/{id}","lock authorize run stop abandon peek reveal correct close","protocol @")
    add("protocols/{id}/revisions/{rev}/decisions",cli="protocol decide")
    add("designs/{id}/launch/decisions")
    add("papers/{id}/revisions/{rev}/decide",cli="paper decide")
    add("papers/{id}/reviews/{c}/choose",cli="paper choose")
    add("papers/{id}/export",cli="paper export",flag=True)
    add("share/grants",cli="share grant")
    add("share/grants/{id}/revoke",cli="share revoke")
    add("retro/mechanisms/{id}/decide",cli="retro mechanism")
    add("papers/{id}/structures/{sid}/choose",cli="paper structure")
    add("habits/{id}/confirm")
    add("habits/corrections/{id}","decide edit scope revoke","habit @")
    add("longterm/settings",cli="longterm enable|disable")
    add("longterm/records/export",flag=True)
    add("longterm/records/delete")
    add("longterm/groups/{group}/resolve")
    add("panel/studies/{id}/rounds",cli="panel round")
    add("panel/studies/{id}","absent materials discussions open")
    add("panel/studies/{id}/control",cli="panel control")
    add("panel/branches/{id}","choose edit stop supply","panel branch")
    add("panel/from-review",cli="panel new --review")
    add("panel/followups",cli="panel followup")
    add("panel/followups/{id}/verify",cli="panel followup --verify")
    add("twin/sets/{id}","fix missing postpone skip resume retake","twin set")
    add("twin/answers/start",cli="twin answer")
    add("twin/answers",cli="twin answer")
    add("twin","peek reveal","twin @")
    add("twin/amendments/{id}","decide confirm run continue","twin amend")
    add("benchmarks/{id}","plan cross","benchmark @")
    result={}
    for route,row in ops.items():
        result[route]=["reject","reject" if row["cli"] else "no_entry","reject","reject",
                       "reject" if row["export"] else "no_entry"]
    return dict(operations=ops,actors=dict.fromkeys("http cli tool recovery export".split(),"simulation")),dict(matrix=result,dagger=["simulation_cannot_decide","preview_requires_desktop","ok"])


def daily():
    routes="tree selections selections/{id} jobs jobs/{id} events budget session/{study} decisions mainline layouts layouts/feedback layouts/settings overview scene habits/effective".split()
    routes+=["runs/{id}/"+x for x in "levers maps coefficient units/{u} records/{r} trace".split()]
    files={"daily/"+r+".json":dict(items=[r]) for r in routes}
    files["daily/overview.json"]=dict(items=["日常"])
    files["daily/jobs.json"]={"jobs":["日常"]}
    files["daily/budget.json"]={"charges":[3,2]}
    files["daily/events.json"]={"public":["建立","完成"]}
    files["daily/habits/effective.json"]={"rejected":2}
    files["daily/ledger.json"]=[dict(owner="daily",job="日常",charges=[3,2],events=["建立","完成"])]
    responses=[]
    for r in routes:
        key="daily/"+r+".json"
        body=deepcopy(files[key])
        body={"events":{"seq":[1,2]},"budget":{"used":5},"habits/effective":{"suppress":True}}.get(r,body)
        responses.append(dict(route="GET /v1/"+r,reads=[key]+(["daily/ledger.json"] if r in ("jobs","events","budget","overview") else []),body=body))
    return {phase:dict(files=deepcopy(files),extra={"longterm/settings":enabled,
                  "longterm/ledger":[dict(owner="longterm",job="長期",charges=[7],events=["內部"],seat="agy")]},responses=deepcopy(responses))
            for phase,enabled in [("before",True),("after",False)]},dict(equal=22,isolated=True)


def build():
    docs={}
    answer={"synthetic":True}
    for recipe in (panel,rounds,stop,habits,branches,twin,action,cross,gate,decisions,daily):
        data,result=recipe()
        key=recipe.__name__
        docs[key+".json"]=dict(synthetic=True,**data)
        answer[key]=result
    return docs,answer


# Source contracts are maintained separately from the construction routines and from
# the reducers. Shapes come first, so every later rule reads fields of a known type.
TEXT,DAY,NAT,POS,BIT=("text","date","natural","positive","binary")
YES=("up","down","none")
STATE=("confirmed","kept","undecided")
ACTS=("closed","ignored","accepted","manual_apply","other_accept","rejected")


def shape(value,form,path):
    """A tuple lists alternatives, a one-item list repeats, "*" repeats a mapping, "?" marks an optional key."""
    if type(form) is tuple:
        for option in form:
            try:
                return shape(value,option,path)
            except ValueError:
                pass
        need(False,path,"none of the registered forms")
    if type(form) is list:
        need(type(value) is list,path,"list")
        for i,item in enumerate(value):
            shape(item,form[0],path+"."+str(i))
    elif type(form) is dict:
        need(type(value) is dict,path,"object")
        if "*" in form:
            form=dict.fromkeys(value,form["*"])
        names={k.strip("?") for k in form}
        required={k for k in form if k[-1:]!="?"}
        need(required<=set(value)<=names,path,"fields "+" ".join(sorted((required-set(value))|(set(value)-names))))
        for key,item in value.items():
            shape(item,form[key] if key in form else form[key+"?"],path+"."+key)
    elif form==DAY:
        need(type(value) is str,path,"UTC time")
        try:
            utc(value)
        except ValueError as error:
            raise type(error)(path+" UTC time") from error
    elif form in (TEXT,NAT,POS,BIT):
        need({TEXT:type(value) is str and value!="",NAT:type(value) is int and value>=0,
              POS:type(value) is int and value>0,BIT:type(value) is int and value in (0,1)}[form],path,form)
    elif type(form) is type:
        need(type(value) is form,path,form.__name__)
    else:
        need(type(value) is type(form) and value==form,path,"expected "+str(form))


IDENTITY=dict(panel_study=TEXT,round=TEXT,condition=TEXT,rep=POS,seat=TEXT,attempt=POS,discussion=None)
ANSWER=(BIT,dict(state="done",output=BIT,**{"leaked?":bool,"graded?":bool,"visible?":[TEXT],"inputs_sha256?":TEXT}),
        {"state":"not_run","reason":TEXT,"run?":None,"output?":None,"score?":None,"validity?":None},
        {"state":"failed","reason":TEXT,"run?":(None,TEXT),"output?":None,"score?":None,"validity?":None})
LEDGER=dict(job=TEXT,owner=TEXT,charges=[NAT],events=[TEXT])
ARM=dict(start=int,conditions=[BIT],choice=TEXT,state=TEXT)
# Rows written before the log carried positions lack the optional fields.
LINE={"suggestion_id":TEXT,"at":DAY,"seq?":POS,"events_head?":NAT,"env?":(None,TEXT),"node?":TEXT}
SHAPES=dict(
    panel=dict(authors={"*":TEXT},blind=dict(known=TEXT,cannot=TEXT,absent=TEXT),change=NAT,control=TEXT,
               decision=TEXT,exposures=[dict(seat=TEXT,kind=("contaminated","result"))],
               factors=[[("署名","證據")]],filter=dict(seat=TEXT,version=TEXT),finding=TEXT,invited=[TEXT],
               labels=[(None,TEXT)],missing=TEXT,opinions=[TEXT],paper=[TEXT],participating=[TEXT],
               people={"*":("researcher","seat")},permissions=[bool],predictions=[TEXT],reasons=[TEXT],
               reveal=DAY,review=TEXT,rubrics=[TEXT],schedule=[TEXT],scores={"*":[(NAT,"cannot_judge")]},
               series=[dict(study=TEXT,version=(None,TEXT),question=TEXT,material=TEXT,seat=TEXT,prior=bool,task=TEXT,
                            answers=[(None,BIT,dict(rep=POS,attempt=POS,value=(None,BIT)))])],
               submit=[DAY],task=TEXT,texts=[TEXT],unknown=TEXT),
    rounds=dict(arms={"with":[TEXT],"without":[TEXT],"opposite_history":[TEXT]},
                attempts=[dict(seat=TEXT,round=TEXT,session=TEXT,received=[TEXT],initial=TEXT,basis=TEXT,
                               revisit=(None,TEXT),revised=TEXT,identity=IDENTITY)],
                author=TEXT,challenge=[TEXT],conditions=[[TEXT]],confirmed=bool,
                discussion_reads=[dict(closed=bool,read=bool)],evidence=[TEXT],extra=TEXT,extras=[TEXT],
                history=[TEXT],history_parts=[TEXT],issues=[TEXT],leaked=TEXT,
                log=[{"seq":POS,"request_id":TEXT,"op":TEXT,"actor":TEXT,"execution?":IDENTITY,"seat?":TEXT,"at?":DAY}],
                log_round={"round":TEXT,"condition":TEXT,"seats":[TEXT],"absent_after?":DAY},
                modes=[("swap","random","free","limited")],old=[TEXT],opposite=[[TEXT]],order=[TEXT],other=[TEXT],
                paused=(None,TEXT),preference=[TEXT],requested=(None,[TEXT]),response=[TEXT],roles=[TEXT],
                rounds=[("open","anonymous_options","sources_revealed","outcome")],seats=[TEXT],shared=[TEXT],
                study=TEXT,supplement=[TEXT],transitions=[TEXT],triggers=[TEXT],
                whitelist={"with":[TEXT],"without":[TEXT],"opposite_history":[TEXT]}),
    stop=dict(attempts=POS,batch=[NAT],budgets=[NAT],cap=POS,delta=TEXT,minimum=NAT,modes=[("fixed","auto")],
              pair=[[(None,BIT)]],paused=[bool],progress=[NAT],series=[TEXT],window=POS),
    habits=dict(cache=dict(valid_until=DAY,now=[DAY],last=DAY,stream=[bool],timeout=NAT),cli=[TEXT],
                conflict=[[(TEXT,[TEXT])]],counts=[NAT],decision_seq=NAT,decisions={"*":STATE},edits=[[TEXT]],
                effective={"*":[TEXT]},
                events=[{"seq":POS,"at":DAY,"node?":TEXT,"study":TEXT,"layout_id":TEXT,
                         "via":("manual","suggestion"),"type":"applied"}],
                feedback=[(dict(LINE,type="shown",scenario=TEXT,layout_id=TEXT,reason=TEXT,
                                round_id=dict(study=TEXT,node=TEXT,decision_seq=NAT)),
                           dict(LINE,type="response",response=("closed","ignored","rejected","accepted")))],
                finished=DAY,history=[[ACTS]],include_new=bool,
                judgments=[dict(id=TEXT,source=("core_rule","helper","p09_setting"),confirmed=bool,
                                about=("layout","timing"),cites=[TEXT],statement=TEXT,effect=YES+("suppress",),version=POS)],
                layouts=[TEXT],legacy=dict(responses=[TEXT],note=TEXT,orphan=TEXT,env=(None,TEXT),node=(None,TEXT),clocks=[bool]),
                locks=[[("revoke","check","commit","confirm","publish","crash","recover")]],models=[TEXT],
                modes=[("review","this_only")],
                preview=dict(version=POS,researcher_setting=POS,output_before=[TEXT],output_after=[TEXT],
                             candidates=[dict(id=TEXT,version=POS)],rule_version=POS,settings=[POS],corrections=[POS],
                             habits=[POS],contexts=[TEXT],items=[TEXT]),
                reason=[dict(suggestion_id=TEXT,origin=("system","researcher"),text=TEXT)],
                restore={"*":("restore","leave_empty")},rules=[POS],settings=dict(dnd=bool,scenario=TEXT),signals=[TEXT],
                supersedes={"*":[TEXT]},switches=[POS],transitions=[[STATE]],versions=[[TEXT]],views=[TEXT]),
    branches=dict(actors=[TEXT],changes=[[BIT]],choices=[("wait_me","fix_original","explore")],chronological=[TEXT],
                  clocks=[int],confirmed=bool,edit=NAT,evidence=[[TEXT]],
                  explanations=[dict(cause=TEXT,supports=[TEXT],against=[TEXT])],failure=DAY,graph={"*":[TEXT]},
                  horizon=NAT,intervention=[[TEXT]],links=[("temporal","experimental","stated")],
                  materials={"*":dict(evidence=TEXT,available_at=DAY)},months=NAT,opposite=DAY,options=[TEXT],
                  origin=TEXT,origin_types=[TEXT],outcomes=[TEXT],paths=[[TEXT]],people={"*":TEXT},
                  planned=[dict(sample=TEXT,model=TEXT,evidence=TEXT,executed=bool,value=(None,int))],positions=[TEXT],
                  reads=dict(copy=[TEXT],search=[TEXT],paragraph=[TEXT],summary=[TEXT]),reason=str,
                  rediscovery=dict(at=DAY,source=TEXT,evidence=TEXT),sources=[TEXT],start_week=int,starts=[int],
                  step_at=DAY,stop=NAT,supply=[(None,DAY)],tone=[TEXT],
                  trace=dict(before=[ARM],after_edit=[ARM],after_stop=[ARM])),
    twin=dict(action_at_reveal=[NAT],actual=TEXT,anchors=[TEXT],base=TEXT,before_routes=[TEXT],before_start_edit=bool,
              binding=[TEXT],blank=NAT,budgets=[NAT],choices=[(None,"include","exclude")],
              classification=[[(None,bool)]],contexts=[[NAT]],costs=[POS],cutoffs=[DAY],decision_ids=[TEXT],
              due_routes=[TEXT],early=[BIT],events=[DAY],forecast=[TEXT],
              forecast_log=[dict(seq=POS,op="seal",actor="simulation",period=TEXT,version=POS,choice=BIT,at=DAY)],
              graph={"*":[TEXT]},grid=[[(None,DAY)]],independent=str,marked=[[[NAT]]],
              note=dict(formed_at=(None,DAY),ingested_at=DAY,anchor=TEXT,text=TEXT),orphan_event=bool,
              participation=[[bool]],paths=[TEXT],peek=NAT,periods=[TEXT],person=[BIT],prediction=TEXT,
              prediction_ids=[TEXT],projections=[TEXT],questions=[TEXT],reasons=[[TEXT]],reasons_shared=[TEXT],
              recent=[BIT],schedule=[DAY],sealed_events=[[NAT]],
              states=[[("answer","postpone","skip","resume","retake")]],study=TEXT,subjects=[TEXT],summary=TEXT,
              today=TEXT,unanswered=(None,TEXT),unknown=(None,DAY),versions=[NAT]),
    action=dict(checks=[[(None,"by","no","stop","yes",NAT,[NAT])]],deadline=NAT,
                episodes=[dict(id=TEXT,want=(None,NAT),decide=(None,NAT),start=(None,NAT),work=[NAT],helper=[NAT],stop=[NAT])],
                forecast_experiences=[TEXT],forecasts=[[(None,"yes","no")]],max_gap=NAT,observed=NAT,offline=[NAT],
                plan=[NAT],plan_versions=[POS],plans=[NAT],reassess=dict(experience=TEXT,forecast=NAT),reschedule=NAT,
                sealed_plan=NAT,study=TEXT),
    cross=dict(available=[bool],bank=TEXT,budgets=[NAT],cells=[dict(model=TEXT,visible=[TEXT],output=[ANSWER])],
               common=[TEXT],confirmed=[bool],cost=POS,
               design_ref=dict(study=TEXT,kind="cross_design",id=TEXT,version=NAT,sha256=TEXT),early_answer=(None,BIT),
               exceptions=[TEXT],importance=[NAT],joint=[[(None,BIT)]],models=[TEXT],period=TEXT,questions=[TEXT],
               references=[(None,[(None,BIT)])],rubric=TEXT,selected=NAT,sources=[TEXT],sparse=[(None,BIT)],study=TEXT,
               versions=[NAT]),
    gate=dict(access=[TEXT],batch=[TEXT],budgets=[[NAT]],cancel=NAT,
              checkpoints=[dict(point=TEXT,at=DAY,rights=NAT,states=POS)],claimed=TEXT,costs=[POS],execution=NAT,
              expires=(None,DAY),grants=[[(TEXT,NAT)]],guaranteed=[bool],guard=[TEXT],handoff=[[(bool,None,NAT)]],
              identities=[(None,TEXT)],internal=[TEXT],
              lookup=[("accepted","running","finished","not_found","unsupported")],modes=[TEXT],now=DAY,
              opened=[("answered","postponed","skipped")],operations=[TEXT],outputs=[TEXT],owner=(None,"longterm"),
              points=[TEXT],protects=[[(None,bool)]],registered=[bool],resolver=TEXT,revoke=TEXT,
              rights_log=[dict(seq=POS,op=("withdraw","grant","downgrade"),source=TEXT,version=NAT)],role=(None,TEXT),
              source=[TEXT],states=[("enabled","disabled")],token_valid=bool,usage=[[(TEXT,NAT)]],views=[TEXT]),
    decisions=dict(actors=dict.fromkeys("http cli tool recovery export".split(),"simulation"),
                   operations={"*":dict(cli=(None,TEXT),export=bool)}),
    daily=dict.fromkeys(("before","after"),dict(files={"*":(dict,list)},
        extra={"longterm/settings":bool,"longterm/ledger":[dict(LEDGER,seat=TEXT)]},
        responses=[dict(route=TEXT,reads=[TEXT],body=dict)])),
)
# These lists may be empty in a legal recipe.
EMPTY=dict(panel="exposures",rounds="old conditions other requested history supplement triggers",
           habits="events reason cli history transitions versions conflict counts locks modes supersedes restore",
           branches="explanations choices clocks origin_types options planned",twin="forecast_log sealed_events",
           action="offline",cross="sparse common",gate="rights_log internal modes")


def covers(rows,names,say,field,exact=True):
    names=names.split()
    say(set(rows)==set(names) and (not exact or len(rows)==len(names)),field,"coverage of "+" ".join(names))


def equal_size(d,say,*keys):
    for key in keys[1:]:
        say(len(d[key])==len(d[keys[0]]),key,"aligned with "+keys[0])


def distinct(rows,say,field):
    say(len({encode(r) for r in rows})==len(rows),field,"repeated entry")


def check_panel(d,say):
    people,authors=d["people"],d["authors"]
    distinct(d["invited"],say,"invited")
    for key in ("invited","participating"):
        say(set(d[key])==set(people) and len(d[key])==len(people),key,"participants")
    say(len(authors)>=2 and all(people.get(a)=="seat" for a in authors.values()),"authors","two seats")
    say(set(d["scores"])==set(authors),"scores","proposal set")
    for key,row in d["scores"].items():
        say(len(row)==len(d["invited"]) and all(v=="cannot_judge" or v<=100 for v in row),"scores."+key,"scale and rater")
    say(d["change"]<=100,"change","scale")
    for key in ("opinions","reasons"):
        say(len(d[key])==len(authors),key,"one per proposal")
    distinct(d["rubrics"],say,"rubrics")
    distinct(d["labels"],say,"labels")
    say(len(d["labels"])>=3 and set(d["labels"])<={None,*authors.values()},"labels","anonymous and authors")
    for key,who in dict(d["blind"],missing=d["missing"]).items():
        say(who in people,key,"not invited")
    say(all(r["seat"] in people for r in d["exposures"]),"exposures","not invited")
    say(len(d["submit"])==len(people) and max(map(utc,d["submit"]))<utc(d["reveal"]),"submit","reveal before submission")
    runs,repeats=set(),set()
    for i,r in enumerate(d["series"]):
        path="series."+str(i)
        say(people.get(r["seat"])=="seat",path+".seat","ineligible")
        say(r["answers"],path+".answers","empty")
        for n,a in enumerate(r["answers"],1):
            a=a if type(a) is dict else dict(rep=n,attempt=1,value=a)
            run=(r["study"],r["prior"],r["seat"],a["rep"],a["attempt"])
            say(run not in runs,path,"duplicate execution")
            runs.add(run)
            if a["value"] is not None and r["version"] is not None:
                repeat=run[:4]+(r["question"],r["material"],r["version"])
                say(repeat not in repeats,path+".answers","duplicate valid repeat")
                repeats.add(repeat)


def check_rounds(d,say):
    seats,stages=d["seats"],d["rounds"]
    distinct(stages,say,"rounds")
    distinct(d["modes"],say,"modes")
    say("swap" in d["modes"],"modes","swap discussion")
    equal_size(d,say,"rounds","extras")
    equal_size(d,say,"modes","discussion_reads")
    say(all(r["closed"] or not r["read"] for r in d["discussion_reads"]),"discussion_reads","read before close")
    say(sorted(d["order"])==sorted(set(seats)) and d["author"] in seats,"order","participants")
    say(len(d["roles"])==len(d["order"]) and set(d["roles"])=={"支持","反對","審稿"},"roles","assignment")
    for key in ("challenge","response","preference"):
        say(len(d[key])==3,key,"three parts")
    say(d["challenge"][:2]==[d["response"][1],d["response"][0]] and d["challenge"][2] in d["issues"],
        "challenge","question and response")
    say(len(d["opposite"])==2 and all(len(r)==2 for r in d["opposite"]),"opposite","direction pair")
    say(all(set(c)<=set(d["history_parts"]) for c in d["conditions"]),"conditions","unknown material")
    visible=["問題","證據"]
    say(set(d["shared"])<=set(visible),"shared","stage whitelist")
    history,sessions,places={},set(),[]
    for stage in stages:
        visible=visible+{"anonymous_options":["匿名方案"],"sources_revealed":["來源"],"outcome":["結果"]}.get(stage,[])
        for i,r in enumerate(d["attempts"]):
            if r["round"]!=stage:
                continue
            path,seat="attempts."+str(i),r["seat"]
            places.append((stage,seat))
            say(r["session"] not in sessions,path+".session","reused")
            sessions.add(r["session"])
            say(r["received"]==visible,path+".received","stage whitelist")
            say(r["revisit"]==history.get(seat),path+".revisit","own prior opinion")
            say(r["basis"] in d["evidence"],path+".basis","missing evidence")
            history[seat]=r["initial"]
            wanted=dict(panel_study=d["study"],round=stage,condition="independent",rep=1,seat=seat,attempt=1,discussion=None)
            say(encode(r["identity"])==encode(wanted),path+".identity","another execution")
    say(places==[(s,k) for s in stages for k in seats] and len(places)==len(d["attempts"]),"attempts","coverage")
    check_log(d,say)


def check_log(d,say):
    """Replay the append-only log: a request first, then who may write it and when."""
    config=d["log_round"]
    distinct(config["seats"],say,"log_round.seats")
    stages="rounds participants seal lookback question revise materials discussions recommend open".split()
    owners=dict(rounds=("researcher",),absent=("researcher","system"),seal=("system",),materials=("researcher",),
                discussions=("researcher",),open=("researcher",),
                **dict.fromkeys("submit lookback question revise recommend".split(),("researcher","seat")))
    kept,ops,answered,reached={},[],set(),-1
    for i,row in enumerate(d["log"]):
        path,op="log."+str(i),row["op"]
        if row["request_id"] in kept:
            say(encode(kept[row["request_id"]])==encode(row),path+".request_id","different retry")
            continue
        kept[row["request_id"]]=row
        say(op in owners and row["actor"] in owners[op],path+".actor","operation role")
        say(row["seq"]==len(kept),path+".seq","append order")
        taking=op in ("submit","absent")
        stage=stages.index("participants" if taking else op)
        say(stage>reached or taking and stage==reached,path+".op","order")
        say(reached>=0 or op=="rounds",path+".op","round not opened")
        say(stage<=2 or "seal" in ops,path+".op","before seal")
        reached=stage
        ops.append(op)
        if taking:
            if op=="submit":
                run=row.get("execution")
                say(run and (run["panel_study"],run["round"],run["condition"])==(d["study"],config["round"],config["condition"]),
                    path+".execution","another round")
            elif row["actor"]=="system":
                say("at" in row and "absent_after" in config and utc(row["at"])>=utc(config["absent_after"]),
                    path+".at","absence before the deadline")
            seat=row["execution"]["seat"] if op=="submit" else row.get("seat")
            say(seat in config["seats"] and seat not in answered,path+".seat","unknown or already recorded")
            answered.add(seat)
        if op=="seal":
            say(answered==set(config["seats"]),path+".seal","missing participant")
    say(list(dict.fromkeys(ops))==d["transitions"],"transitions","log order")


def check_stop(d,say):
    say(re.fullmatch(r"(0|[1-9][0-9]*)(\.[0-9]+)?",d["delta"]),"delta","decimal")
    say(d["attempts"]>=d["cap"]>=2*d["window"],"cap","window")
    say(len(d["series"])>=4 and all(set(s)<=set("01-") for s in d["series"]),"series","binary cases")
    say(len(d["pair"])==2,"pair","conditions")


def check_feedback(d,say):
    """Return shown reminders and answered ones. An answer without its reminder is kept as an orphan."""
    shown,ended,known,head={},{},set(),0
    legacy=any(not {"seq","events_head"}<=set(r) for r in d["feedback"])
    for i,r in enumerate(d["feedback"]):
        path,ident="feedback."+str(i),r["suggestion_id"]
        known.add(ident)
        origin=shown.get(ident,{})
        r=dict(dict(seq=i+1,events_head=0,env=origin.get("env"),node=origin.get("node")),**r)
        say(r["seq"]==i+1 and r["events_head"]<=len(d["events"]) and (legacy or head<=r["events_head"]),path+".seq","append order")
        head=r["events_head"]
        if r["type"]=="shown":
            say(ident not in shown,path+".suggestion_id","duplicate shown")
            r["node"]=r["node"] or r["round_id"]["node"]
            say(r["round_id"]["node"]==r["node"],path+".round_id","node")
            shown[ident]=r
            continue
        say(ident not in ended,path+".suggestion_id","duplicate terminal")
        if origin:
            say((r["node"],r["env"])==(origin["node"],origin["env"]) and utc(r["at"])>=utc(origin["at"]),
                path,"response before or outside its reminder")
            ended[ident]=r
    say(len(d["feedback"])>=3,"feedback","legacy pair")
    for i,r in enumerate(d["reason"]):
        say(r["suggestion_id"] in known,"reason."+str(i),"reference")
        say(r["origin"]=="system" or r["text"] not in ("未說明","晚於忽略判定的關閉"),"reason."+str(i)+".origin","system annotation")
    return shown,ended


def check_habits(d,say):
    shown,ended=check_feedback(d,say)
    say([e["seq"] for e in d["events"]]==list(range(1,len(d["events"])+1)),"events.seq","append order")
    lookup={j["id"]:j for j in d["judgments"]}
    distinct([j["id"] for j in d["judgments"]],say,"judgments.id")
    say(set(d["decisions"])==set(lookup),"decisions","judgment coverage")
    for key,j in lookup.items():
        say(j["cites"] and set(j["cites"])<=set(shown),"judgments."+key+".cites","reference")
    p,layouts=d["preview"],d["layouts"]
    say(p["items"] and set(p["items"])<=set(lookup),"preview.items","reference")
    distinct(p["items"],say,"preview.items")
    chosen=[lookup[k] for k in p["items"]]
    say(any(c in ended for j in chosen for c in j["cites"]),"judgments.cites","no answered reminder")
    say(all(len(shown[c]["scenario"].split("/"))==2 for j in chosen for c in j["cites"] if c in ended),"feedback.scenario","task/trigger")
    say(all(shown[c]["layout_id"] in layouts for j in chosen for c in j["cites"]),"feedback.layout_id","unknown layout")
    say(p["habits"]==[j["version"] for j in d["judgments"]],"preview.habits","unknown version")
    say(p["rule_version"] in d["rules"],"preview.rule_version","withdrawn rule")
    say(p["candidates"]==[dict(id=k,version=1) for k in layouts],"preview.candidates","unknown version")
    say(p["settings"]==[1,2] and p["researcher_setting"]==1,"preview.settings","unknown version")
    say(len(p["corrections"])==1 and max(p["corrections"]+[p["version"]])<=len(d["edits"]),"preview.corrections","unknown version")
    say(p["contexts"] and set(p["contexts"])<={r["node"] for r in shown.values()},"preview.contexts","unknown node")
    scope=d["edits"][p["corrections"][0]-1]
    raised={shown[c]["layout_id"] for j in chosen if j["about"]=="layout" and d["decisions"][j["id"]]=="confirmed"
            for c in j["cites"] if shown[c]["node"] in scope}
    say(p["output_before"]==layouts,"preview.output_before","snapshot")
    say(p["output_after"]==[k for k in layouts if k in raised]+[k for k in layouts if k not in raised],"preview.output_after","snapshot")
    covers(d["cli"],"list correct attach decide export",say,"cli",False)
    covers(d["signals"],"response manual settings correction habit share revoke",say,"signals",False)
    distinct(d["models"],say,"models")
    distinct(layouts,say,"layouts")
    say(d["switches"]==list(range(1,len(d["models"])+1)),"switches","table progression")
    say(len(d["cache"]["now"])==len(d["cache"]["stream"])>0,"cache","aligned readings")
    say(len(d["edits"])>=2 and len(d["views"])>=3,"edits","correction and view cases")
    say(all(len(r)==4 and set(r[2:])<=set(YES) for r in [[*c[:2],*map(str,c[2:])] for c in d["conflict"]]),"conflict","two scopes, two effects")
    for key in ("versions","transitions"):
        say(all(len(r)==2 for r in d[key]),key,"pair")
    say(set(d["restore"])==set(d["supersedes"])<=set(d["effective"]) and
        all(set(v)<=set(d["effective"][k]) for k,v in d["supersedes"].items()),"restore","one decision per superseded correction")
    moves={("initial","check"):"checked",("initial","commit"):"committed",("checked","commit"):"committed",
           ("initial","confirm"):"done",("checked","confirm"):"done",("checked","check"):"checked",
           ("committed","publish"):"done",("committed","crash"):"lost",("lost","recover"):"done"}
    for i,steps in enumerate(d["locks"]):
        state,revoked=("initial",False)
        for op in steps:
            if op=="revoke":
                say(state not in ("checked","committed"),"locks."+str(i),"revoked inside the protected interval")
                revoked=True
            else:
                say((state,op) in moves,"locks."+str(i),"invalid step")
                state="refused" if revoked and state in ("initial","checked") else moves[state,op]
        say(state in ("done","refused"),"locks."+str(i),"unfinished")


def check_branches(d,say):
    graph,line=d["graph"],d["chronological"]
    distinct(line,say,"chronological")
    say(set(line)<=set(graph) and all(set(v)<=set(graph) for v in graph.values()),"graph","missing source")
    settled=set()
    while settled!=set(graph):
        ready={k for k in graph if k not in settled and set(graph[k])<=settled}
        say(ready,"graph","cycle")
        settled|=ready
    for i,step in enumerate(line):
        say(set(graph[step])<=set(line[:i]),"graph."+step,"later source")
    say(d["origin"] in line[:-2],"origin","revision and decision must follow")
    cut=line.index(d["origin"])
    say(graph[line[-1]] and graph[line[cut+1]],"graph","decision or revision without a source")
    derived={d["origin"]}
    while any(k not in derived and derived&set(v) for k,v in graph.items()):
        derived|={k for k,v in graph.items() if derived&set(v)}
    for channel,names in d["reads"].items():
        say(set(names)<=set(line[:cut])-derived,"reads."+channel,"material after the cut")
    find=d["rediscovery"]
    item=d["materials"].get(find["source"])
    say(item and find["source"] not in graph and item["evidence"]==find["evidence"] and find["evidence"] in graph[d["origin"]]
        and utc(find["at"])>=max(utc(item["available_at"]),utc(d["step_at"])),"rediscovery","availability")
    say(len(d["supply"])==2 and all(t is None or utc(d["step_at"])<=utc(t)<=utc(find["at"]) for t in d["supply"]),"supply","availability")
    voices,seats=d["positions"],d["actors"]
    say(len(voices)==len(seats)>=4 and len(set(seats[:3]))==1 and seats[-1]!=seats[0] and
        voices[0]!=voices[1] and voices[1]!=voices[2],"actors","swapped seat and own decision")
    say(set(seats)<=set(d["people"]) and all(d["people"][a]=="seat" for a in seats[:-1]),"actors","unregistered")
    say(all(p["executed"] or p["value"] is None for p in d["planned"]),"planned","unrun value")
    say(len(d["paths"])==2 and any(a!=b for a,b in zip(*d["paths"])) and any(a==b for a,b in zip(*d["paths"])),"paths","comparison")
    say(all(len(r)==3 for r in d["evidence"]),"evidence","three columns")
    say(len(d["clocks"])>=2,"clocks","comparison")
    distinct([e["cause"] for e in d["explanations"]],say,"explanations")
    say(all(set(e["supports"]+e["against"])<=set(d["sources"]) for e in d["explanations"]),"explanations","missing source")
    arms=d["intervention"]
    say(len(arms)==4 and all(set(a)<=set(arms[-1]) for a in arms) and arms[1] and arms[2] and not set(arms[1])&set(arms[2]),
        "intervention","factorial sources")
    trials=d["changes"]
    say(sorted(trials)==[[0,0,1],[0,1,0],[1,0,0],[1,1,1]],"changes","three single factors and their combination")
    say(len(d["outcomes"])==len(d["starts"])==4 and set(d["starts"])=={d["start_week"]},"starts","same origin")
    say(d["edit"]<4 and d["stop"]<4 and d["edit"]!=d["stop"] and d["outcomes"][d["edit"]] in ("續","停"),"edit","two distinct arms")
    rows=[dict(start=d["start_week"],conditions=c,choice=v,state="running") for c,v in zip(trials,d["outcomes"])]
    for name in ("before","after_edit","after_stop"):
        if name=="after_edit":
            rows[d["edit"]]["choice"]="續" if rows[d["edit"]]["choice"]=="停" else "停"
        if name=="after_stop":
            rows[d["stop"]]["state"]="stopped"
        say(d["trace"][name]==rows,"trace."+name,"unexpected sibling edit")


def check_questions(d,say):
    size,versions=len(d["questions"]),len(d["versions"])
    equal_size(d,say,"questions","states","action_at_reveal","participation","contexts","person","early","recent","reasons_shared")
    say(all(len(r)==versions for r in d["participation"]),"participation","versions")
    cells={(i,j) for i in range(size) for j in range(versions)}
    present={(i,j) for i,j in cells if d["participation"][i][j]}
    say(all(len(p)==2 for p in d["sealed_events"]),"sealed_events","pair")
    sealed=list(map(tuple,d["sealed_events"]))
    say(len(set(sealed))==len(sealed) and set(sealed)==present,"sealed_events","pair coverage")
    for i,mark in enumerate(d["marked"]):
        pairs=[tuple(p) for p in mark]
        say(len(set(pairs))==len(pairs) and set(pairs)<=cells-present,"marked."+str(i),"missing mark on a sealed or unknown pair")
    moves={("pending","answer"):"answered",("pending","skip"):"skipped",("pending","postpone"):"postponed",
           ("answered","retake"):"answered",("skipped","resume"):"pending",("postponed","resume"):"pending"}
    current,later=[],[]
    for i,(row,cut) in enumerate(zip(d["states"],d["action_at_reveal"])):
        say(cut<=len(row),"action_at_reveal."+str(i),"action range")
        seen=["pending"]
        for op in row:
            say((seen[-1],op) in moves,"states."+str(i),"invalid transition")
            seen.append(moves[seen[-1],op])
        current.append(seen[cut])
        later.append(list(zip(row[cut:],seen[cut+1:])))
    if set(map(tuple,d["marked"][-1]))==cells-present and "pending" not in current:
        for i,steps in enumerate(later):
            for op,state in steps:
                current[i]=state
                say(op!="answer" or "pending" not in current,"states."+str(i),"submission with a pending question")


def check_twin(d,say):
    check_questions(d,say)
    size=len(d["questions"])
    say(all(len(r)==2 for r in d["contexts"]) and all(len(r)==2 for r in d["classification"]),"contexts","two columns")
    say(len(d["reasons"])==3 and all(len(r)==size for r in d["reasons"]),"reasons","predictors and person")
    say(d["blank"]<size,"blank","unknown question")
    say(d["peek"]<size,"peek","unknown question")
    equal_size(d,say,"periods","events","cutoffs","grid")
    for key in ("periods","paths","versions","prediction_ids"):
        distinct(d[key],say,key)
    for i,(cut,row) in enumerate(zip(d["cutoffs"],d["grid"])):
        say(len(row)==len(d["events"]) and all(t is None or utc(t)>=utc(cut) for t in row),"grid."+str(i),"cutoff")
    times=list(map(utc,d["schedule"]))
    say(len(times)>=5 and times==sorted(set(times)),"schedule","time order")
    covers(d["projections"],"list detail notice search compare timeline stream export",say,"projections",False)
    covers(d["before_routes"],"list notice branch",say,"before_routes")
    covers(d["due_routes"],"question notice preview",say,"due_routes")
    covers(d["binding"],"materials base candidates graph",say,"binding",False)
    count,moment={},None
    for i,row in enumerate(d["forecast_log"]):
        path="forecast_log."+str(i)
        count[row["period"]]=count.get(row["period"],0)+1
        say(row["seq"]==i+1 and row["version"]==count[row["period"]],path+".version","append only")
        say(row["period"] in d["forecast"],path+".period","unknown participant")
        say(moment is None or utc(row["at"])>moment,path+".at","time order")
        moment=utc(row["at"])
    note,graph=d["note"],d["graph"]
    say(note["formed_at"] is None or utc(note["formed_at"])<=utc(note["ingested_at"]),"note.ingested_at","before formation")
    equal_size(d,say,"prediction_ids","subjects","events","decision_ids","choices")
    say(set(d["decision_ids"])==set(d["prediction_ids"])<=set(graph),"decision_ids","one decision per registered prediction")
    say(all(set(v)<=set(graph)|set(d["anchors"]) for v in graph.values()) and d["base"] in d["anchors"],"graph","missing source")


def check_action(d,say):
    experiences={r["id"]:r for r in d["episodes"]}
    distinct([r["id"] for r in d["episodes"]],say,"episodes.id")
    for name,r in experiences.items():
        for key in ("work","stop","helper"):
            say(r[key]==sorted(set(r[key])),"episodes."+name+"."+key,"evidence order")
        say(not r["stop"] or r["start"] is not None and r["stop"][0]>=r["start"],"episodes."+name+".stop","before start")
    say(len(d["plan"])==3 and d["plan"][-1]==d["plans"][0],"plan","sealed horizon")
    say(d["sealed_plan"]<len(d["plans"]),"sealed_plan","unknown plan")
    equal_size(d,say,"forecasts","forecast_experiences","plan_versions")
    say(all(len(r)==4 for r in d["forecasts"]),"forecasts","four stages")
    say(set(d["forecast_experiences"])<=set(experiences),"forecast_experiences","unknown experience")
    say(max(d["plan_versions"])<=len(d["plans"]),"plan_versions","unknown plan")
    say(d["reassess"]["experience"] in experiences,"reassess.experience","unknown experience")
    say(d["reassess"]["forecast"]<len(d["forecasts"]),"reassess.forecast","unknown prediction")
    say(len(d["checks"])>=10,"checks","restart control")
    for i,row in enumerate(d["checks"]):
        say(len(row)==4 and row[0] in (None,"by","no","stop","yes") and all(type(v) is list and v==sorted(set(v)) for v in row[1:3])
            and (row[3] is None or type(row[3]) is int),"checks."+str(i),"claim, dated actions, stops, coverage")


def check_cross(d,say):
    questions,models,sources=d["questions"],d["models"],d["sources"]
    for key in ("questions","models","sources","versions"):
        distinct(d[key],say,key)
    equal_size(d,say,"questions","references")
    equal_size(d,say,"models","available")
    equal_size(d,say,"confirmed","importance","budgets")
    say(all(r is None or d["selected"]<len(r) for r in d["references"]),"selected","reference answer")
    say(encode(d["design_ref"])==encode(bind_design(d)[1]),"design_ref","unregistered")
    say(len(d["cells"])==len(models)*len(sources)==4,"cells","design coverage")
    for i,r in enumerate(d["cells"]):
        say(r["model"]==models[i//len(sources)],"cells."+str(i)+".model","fixed design")
        say(len(r["output"])==len(questions),"cells."+str(i)+".output","one per question")
    say(len(d["joint"])==2 and len(d["sparse"])<=len(questions),"joint","pair")
    say(d["exceptions"]==["no_reference","not_run","invalid_inputs","leaked","unscored","failed"],"exceptions","coverage")


def check_gate(d,say):
    for key,names in dict(guard="resolve continue grant confirm",access="read start forecast judge release need edit score finish tool recover",
                          views="jobs detail show events stream error cost notice cli records export",
                          points="register start continue recover collect").items():
        covers(d[key],names,say,key)
    say(set(d["identities"])=={"researcher","simulation","unknown","system",None},"identities","principals")
    equal_size(d,say,"costs","batch","registered")
    equal_size(d,say,"lookup","guaranteed")
    equal_size(d,say,"points","checkpoints")
    for key,forms in dict(budgets=(int,int),grants=(str,int),usage=(str,str,int)).items():
        say(all(tuple(map(type,r))==forms for r in d[key]),key,"columns")
    say(all(len(r)==2 and type(r[0]) is bool and (r[1] is None or type(r[1]) is int) for r in d["handoff"]),"handoff","columns")
    paid={}
    say(all(paid.setdefault((job,use),n)==n for job,use,n in d["usage"]),"usage","receipt mismatch")
    grants=d["grants"]
    say(len(grants)==3==len(d["source"])+1 and grants[0][0]==grants[1][0] and grants[0][1]<grants[1][1],"grants","renewal")
    for i,r in enumerate(d["rights_log"]):
        say(r["seq"]==i+1,"rights_log."+str(i)+".seq","append order")
        say([r["source"],r["version"]] in grants,"rights_log."+str(i)+".version","unknown grant")
    before=(None,0,1)
    for i,(point,c) in enumerate(zip(d["points"],d["checkpoints"])):
        path="checkpoints."+str(i)
        say(c["point"]==point and before[1]<=c["rights"]<=len(d["rights_log"]) and before[2]<=c["states"]<=len(d["states"]),path,"cursor")
        say(before[0] is None or utc(c["at"])>=before[0],path+".at","time order")
        before=utc(c["at"]),c["rights"],c["states"]


def check_decisions(d,say):
    table=decisions()[0]["operations"]
    for route,row in d["operations"].items():
        say(row==table.get(route),"operations."+route+".cli","command binding")
    say(set(d["operations"])==set(table),"operations","channel coverage")


def check_daily(d,say):
    for phase in ("before","after"):
        check_workspace(d[phase],lambda ok,field,rule:say(ok,phase+" "+field,rule))
    say(encode(d["before"]["files"])==encode(d["after"]["files"]) and
        encode(d["before"]["extra"])!=encode(d["after"]["extra"]),"files","isolation")


def check_workspace(workspace,say):
    files,hidden=workspace["files"],workspace["extra"]["longterm/ledger"]
    say("daily/ledger.json" in files,"daily/ledger","missing")
    ledger=files["daily/ledger.json"]
    shape(ledger,[LEDGER],"daily.json daily/ledger")
    for owner,rows in (("daily",ledger),("longterm",hidden)):
        say(rows and all(r["owner"]==owner for r in rows),owner+"/ledger","owner")
        distinct([r["job"] for r in rows],say,owner+"/ledger.job")
    reserved={v for r in hidden for v in (r["job"],r["seat"],*r["events"])}
    def scan(obj,path):
        if type(obj) is str:
            say(obj not in reserved,path,"longterm value")
        for key,value in obj.items() if type(obj) is dict else enumerate(obj) if type(obj) is list else ():
            scan(value,path+"."+str(key))
    scan(files,"files")
    jobs=[r["job"] for r in ledger]
    fees,events=([v for r in ledger for v in r[k]] for k in ("charges","events"))
    sources=dict(overview=dict(items=jobs),jobs=dict(jobs=jobs),events=dict(public=events),budget=dict(charges=fees))
    habit=files.get("daily/habits/effective.json")
    shape(habit,dict(rejected=NAT),"daily.json daily/habits/effective")
    bodies={"events":dict(seq=list(range(1,len(events)+1))),"budget":dict(used=sum(fees)),
            "habits/effective":dict(suppress=habit["rejected"]>=2)}
    routes=set()
    for r in workspace["responses"]:
        route,name=r["route"],r["route"][8:]
        path="daily/"+name+".json"
        say(route not in routes and route[:8]=="GET /v1/" and path in files and
            r["reads"]==[path]+["daily/ledger.json"]*(name in sources),route,"reads")
        routes.add(route)
        say(encode(files[path])==encode(sources.get(name,files[path])),path,"ledger projection")
        scan(r["body"],route+".body")
        say(encode(r["body"])==encode(bodies.get(name,files[path])),route,"body")
    say(len(routes)==22 and len(files)==23,"responses","route coverage")


def contract(key,doc):
    """The whole contract of one source. It raises before anything is written."""
    path=key+".json"
    need(type(doc) is dict and doc.get("synthetic") is True,path,"unmarked")
    d={k:v for k,v in doc.items() if k!="synthetic"}
    shape(d,SHAPES[key],path)
    for field,value in d.items():
        need(value or type(value) not in (list,dict,str) or field in EMPTY.get(key,"").split() or
             (key,field) in (("branches","reason"),("twin","independent")),path+" "+field,"empty")
    globals()["check_"+key](d,lambda ok,field,rule:need(ok,path+" "+field,rule))
    encode(doc)


def preflight(docs,answer):
    """Check the recipe itself, even when constructing an empty destination."""
    need(set(docs)=={k+".json" for k in SHAPES},"sources","file set")
    for key in SHAPES:
        contract(key,docs[key+".json"])
        need(answer.get(key),key+".json","unanswered")
    need(len(docs["decisions.json"]["operations"])==len(answer["decisions"]["matrix"]),
         "decisions.json operations","channel coverage")
    encode(answer)


def main(root):
    docs,answer=build()
    preflight(docs,answer)
    scope=root/"acceptance/scope.json"
    if scope.is_file():
        from records import identities
        table=identities(read(scope)).encode()
    for name,obj in docs.items():
        path=root/name
        if path.exists():
            need(encode(read(path))==encode(obj),name,"synthetic source differs from recipe")
    for name,obj in dict(docs,**{"expected.json":answer}).items():
        raw=encode(obj)+b"\n"
        if not (root/name).exists() or (root/name).read_bytes()!=raw:
            (root/name).write_bytes(raw)
    if scope.is_file():
        path=root/"identities.tsv"
        if not path.exists() or path.read_bytes()!=table:
            path.write_bytes(table)
    print("PASS synthetic P15",len(docs),"sources + expected.json")


if __name__=="__main__":
    arg=argparse.ArgumentParser()
    arg.add_argument("--root",type=Path,default=ROOT)
    try:
        main(arg.parse_args().root)
    except (ValueError,OSError) as exc:
        sys.exit("FAIL "+str(exc))
