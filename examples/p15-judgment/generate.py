"""Synthetic P15. Hand-worked outcomes plus an independent arithmetic oracle."""
import argparse
from copy import deepcopy
from decimal import Decimal as D
from pathlib import Path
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


# Source contracts are maintained separately from the construction routines.
FIELDS={
    "panel":"authors blind change control decision exposures factors filter finding invited labels missing opinions paper participating people permissions predictions reasons reveal review rubrics schedule scores series submit task texts unknown",
    "rounds":"arms attempts author challenge conditions confirmed discussion_reads evidence extra extras history history_parts issues leaked log log_round modes old opposite order other paused preference requested response roles rounds seats shared study supplement transitions triggers whitelist",
    "stop":"attempts batch budgets cap delta minimum modes pair paused progress series window",
    "habits":"cache cli conflict counts decision_seq decisions edits effective events feedback finished history include_new judgments layouts legacy locks models modes preview reason restore rules settings signals supersedes switches transitions versions views",
    "branches":"actors changes choices chronological clocks confirmed edit evidence explanations failure graph horizon intervention links materials months opposite options origin origin_types outcomes paths people planned positions reads reason rediscovery sources start_week starts step_at stop supply tone trace",
    "twin":"action_at_reveal actual anchors base before_routes before_start_edit binding blank budgets choices classification contexts costs cutoffs decision_ids due_routes early events forecast forecast_log graph grid independent marked note orphan_event participation paths peek periods person prediction prediction_ids projections questions reasons reasons_shared recent schedule sealed_events states study subjects summary today unanswered unknown versions",
    "action":"checks deadline episodes forecast_experiences forecasts max_gap observed offline plan plan_versions plans reassess reschedule sealed_plan study",
    "cross":"available bank budgets cells common confirmed cost design_ref early_answer exceptions importance joint models period questions references rubric selected sources sparse study versions",
    "gate":"access batch budgets cancel checkpoints claimed costs execution expires grants guaranteed guard handoff identities internal lookup modes now opened operations outputs owner points protects registered resolver revoke rights_log role source states token_valid usage views",
    "decisions":"actors operations",
    "daily":"after before"
}


def inspect_daily(workspace):
    files=workspace["files"]
    jobs,fees,events=[],[],[]
    reserved=set()
    for owner,rows in [("longterm",workspace["extra"]["longterm/ledger"]),("daily",files["daily/ledger.json"])]:
        names=set()
        path="daily.json "+owner+"/ledger"
        need(isinstance(rows,list) and rows,path,"ledger missing")
        for r in rows:
            need(set(r)==set("job owner charges events".split())|({"seat"} if owner=="longterm" else set())
                 and r["owner"]==owner,path,"ledger fields")
            name=r["job"]
            need(type(name) is str and name and name not in names,path+".job","unique id")
            names.add(name)
            need(isinstance(r["charges"],list) and all(type(x) is int and x>=0 for x in r["charges"]),
                 path+".charges","nonnegative integer")
            need(isinstance(r["events"],list) and all(type(x) is str and x for x in r["events"]),
                 path+".events","nonempty string")
            if owner=="daily":
                jobs.append(name)
                fees.extend(r["charges"])
                events.extend(r["events"])
            else:
                need(type(r["seat"]) is str and r["seat"],path+".seat","identity")
                reserved.update([name,r["seat"],*r["events"]])
    def scan(obj,path):
        if isinstance(obj,str):
            need(obj not in reserved,path,"longterm value")
        if isinstance(obj,dict):
            for key,value in obj.items():
                scan(value,path+"."+key)
        if isinstance(obj,list):
            for i,value in enumerate(obj):
                scan(value,path+"."+str(i))
    scan(files,"daily.json files")
    sources=dict(overview=dict(items=jobs),jobs=dict(jobs=jobs),events=dict(public=events),budget=dict(charges=fees))
    routes=set()
    for response in workspace["responses"]:
        route=response["route"]
        name=route[8:]
        path="daily/"+name+".json"
        need(route not in routes and route.startswith("GET /v1/") and path in files and
             response["reads"]==[path]+(["daily/ledger.json"] if name in sources else []),route,"reads")
        routes.add(route)
        raw=files[path]
        need(encode(raw)==encode(sources.get(name,raw)),path,"ledger projection")
        body=dict(events=dict(seq=list(range(1,len(events)+1))),budget=dict(used=sum(fees)),
                  **{"habits/effective":dict(suppress=files["daily/habits/effective.json"]["rejected"]>=2)})
        scan(response["body"],route+".body")
        need(encode(response["body"])==encode(body.get(name,raw)),route,"body")
    need(len(routes)==22 and len(files)==23,"daily.json","route coverage")


def preflight(docs,answer):
    """Check the recipe itself, even when constructing an empty destination."""
    need(set(docs)=={k+".json" for k in FIELDS},"sources","file set")
    for path,doc in docs.items():
        fields=set(FIELDS[path[:-5]].split())|{"synthetic"}
        need(set(doc)==fields,path,"fields "+str(set(doc)^fields))
        need(doc.get("synthetic") is True and answer.get(path[:-5]),path,"unmarked or unanswered")
        encode(doc)
    panel_data=docs["panel.json"]
    need(set(panel_data["invited"])==set(panel_data["people"]) and
         len(panel_data["invited"])==len(panel_data["people"]),"panel.json invited","participants")
    need(set(panel_data["scores"])==set(panel_data["authors"]),"panel.json scores","proposal set")
    for key,values in panel_data["scores"].items():
        need(len(values)==len(panel_data["invited"]) and all(type(v) is int and 0<=v<=100 for v in values)
             and panel_data["authors"][key] in panel_data["invited"],"panel.json scores."+key,"scale and rater")
    need(max(map(utc,panel_data["submit"]))<utc(panel_data["reveal"]),"panel.json reveal","early")
    rounds_data=docs["rounds.json"]
    seen=set()
    for row in rounds_data["attempts"]:
        key=(row["seat"],row["round"])
        need(key not in seen and row["seat"] in rounds_data["seats"] and row["round"] in rounds_data["rounds"],
             "rounds.json attempts","seat/round")
        seen.add(key)
    need(len(seen)==len(rounds_data["seats"])*len(rounds_data["rounds"]),"rounds.json attempts","coverage")
    stop_data=docs["stop.json"]
    need(stop_data["attempts"]>=stop_data["cap"]>=2*stop_data["window"]>0,"stop.json cap","window")
    h=docs["habits.json"]
    suggestions={}
    for row in h["feedback"]:
        ident=row["suggestion_id"]
        if row["type"]=="shown":
            need(ident not in suggestions,"habits.json shown","duplicate")
            suggestions[ident]=utc(row["at"])
        else:
            need(ident in suggestions and suggestions[ident]<=utc(row["at"]),"habits.json response","causality")
    need(all(set(j["cites"])<=suggestions.keys() for j in h["judgments"]),"habits.json cites","reference")
    branches_data=docs["branches.json"]
    for i,step in enumerate(branches_data["chronological"]):
        need(set(branches_data["graph"][step])<=set(branches_data["chronological"][:i]),"branches.json graph","later source")
    need(all(p["executed"] or p["value"] is None for p in branches_data["planned"]),"branches.json planned","unrun value")
    twin_data=docs["twin.json"]
    order=list(map(utc,twin_data["schedule"]))
    need(order==sorted(set(order)),"twin.json schedule","time order")
    size=len(twin_data["questions"])
    need(size and all(len(twin_data[k])==size for k in ("early","recent","person","contexts")),"twin.json questions","coverage")
    for row in docs["action.json"]["episodes"]:
        for k in ("work","stop","helper"):
            need(row[k]==sorted(set(row[k])),"action.json "+k,"evidence order")
    grid=docs["cross.json"]
    need(len(grid["questions"])==len(set(grid["questions"]))==len(grid["references"]),"cross.json questions","keys")
    for row in grid["cells"]:
        need(row["model"] in grid["models"] and len(row["output"])==len(grid["questions"]),
             "cross.json cells","model or answers")
    gate_data=docs["gate.json"]
    need(len(gate_data["lookup"])==len(gate_data["guaranteed"]),"gate.json lookup","provider")
    need(len(docs["decisions.json"]["operations"])==len(answer["decisions"]["matrix"]),
         "decisions.json operations","channel coverage")
    day=docs["daily.json"]
    need(day["before"]["files"]==day["after"]["files"] and day["before"]["extra"]!=day["after"]["extra"],
         "daily.json files","isolation")
    baseline=decisions()[0]["operations"]
    for route,row in docs["decisions.json"]["operations"].items():
        need(row==baseline.get(route),"decisions.json operations."+route+".cli","command binding")
    for row in rounds_data["attempts"]:
        need(row["received"]==["問題","證據","匿名方案","來源","結果"][:2+rounds_data["rounds"].index(row["round"])],
             "rounds.json attempts.received","stage whitelist")
    for phase in ("before","after"):
        inspect_daily(day[phase])
    identities=set()
    for r in panel_data["series"]:
        need(panel_data["people"].get(r["seat"])=="seat","panel.json seat","eligibility")
        for n,value in enumerate(r["answers"],1):
            ident=(r["study"],r["seat"],r["prior"],n)
            need(ident not in identities,"panel.json series","duplicate execution")
            identities.add(ident)
            need(type(value) is int and value in (0,1),"panel.json series.answers","binary")
    config=rounds_data["log_round"]
    completed=set()
    requests=set()
    need([e["op"] for e in rounds_data["log"]]==rounds_data["transitions"],"rounds.json log","order")
    for i,event in enumerate(rounds_data["log"],1):
        op=event["op"]
        need(event["seq"]==i and event["request_id"] not in requests and
             event["actor"]==("system" if op=="seal" else "researcher"),"rounds.json log","id and actor")
        requests.add(event["request_id"])
        if op=="submit":
            ident=event["execution"]
            need(ident["round"]==config["round"] and ident["panel_study"]==rounds_data["study"]
                 and ident["condition"]==config["condition"] and ident["discussion"] is None,
                 "rounds.json log.execution","binding")
            completed.add(ident["seat"])
        if op=="absent":
            completed.add(event["seat"])
        if op=="seal":
            need(completed==set(config["seats"]),"rounds.json log.seal","coverage")
    need(all(set(row)<=set("01-") for row in stop_data["series"]),"stop.json series","binary")
    preview=h["preview"]
    versions=[j["version"] for j in h["judgments"]]
    need(all(type(v) is int and v>0 for v in versions) and encode(versions)==encode(preview["habits"]),
         "habits.json preview.habits","unknown version")
    lookup={j["id"]:j for j in h["judgments"]}
    need(set(lookup)==set(h["decisions"]) and set(preview["items"])<=set(lookup)
         and preview["rule_version"] in h["rules"],"habits.json preview.items","reference")
    selected=lookup[preview["items"][0]]
    shown={r["suggestion_id"]:r for r in h["feedback"] if r["type"]=="shown"}
    base=shown[selected["cites"][0]]
    post=h["layouts"][:]
    if (selected["about"]=="layout" and h["decisions"][selected["id"]]=="confirmed"
            and base["round_id"]["node"] in h["edits"][0]):
        post.remove(base["layout_id"])
        post.insert(0,base["layout_id"])
    need(preview["output_before"]==h["layouts"],"habits.json preview.output_before","snapshot")
    need(preview["output_after"]==post,"habits.json preview.output_after","snapshot")
    b=branches_data
    need(all(a in b["people"] for a in b["actors"]),"branches.json actors","unregistered")
    recovery=b["rediscovery"]
    item=b["materials"].get(recovery["source"])
    need(item and item["evidence"]==recovery["evidence"] and
         utc(recovery["at"])>=max(utc(item["available_at"]),utc(b["step_at"])) and
         all(t is None or utc(b["step_at"])<=utc(t)<=utc(recovery["at"]) for t in b["supply"]),
         "branches.json rediscovery","availability")
    before=[dict(start=b["start_week"],conditions=x,choice=y,state="running") for x,y in zip(b["changes"],b["outcomes"])]
    for name in ("before","after_edit","after_stop"):
        if name=="after_edit":
            before[b["edit"]]["choice"]="停"
        if name=="after_stop":
            before[b["stop"]]["state"]="stopped"
        need(before==b["trace"][name],"branches.json trace."+name,"unexpected sibling edit")
    allowed={"pending":{"answer":"answered","skip":"skipped","postpone":"postponed"},
             "answered":{"retake":"answered"},"skipped":{"resume":"pending"},"postponed":{"resume":"pending"}}
    for seq in twin_data["states"]:
        state="pending"
        for op in seq:
            need(op in allowed[state],"twin.json states","invalid transition")
            state=allowed[state][op]
    need(all(type(mark) is list for mark in twin_data["marked"]),"twin.json marked","pair list")
    need(twin_data["sealed_events"]==[[i,j] for i,row in enumerate(twin_data["participation"])
                                      for j,flag in enumerate(row) if flag],"twin.json sealed_events","pair coverage")
    note=twin_data["note"]
    need(not note["formed_at"] or utc(note["formed_at"])<=utc(note["ingested_at"]),"twin.json note","formation")
    a=docs["action.json"]
    for row in a["episodes"]:
        need(not row["stop"] or row["start"] is not None and min(row["stop"])>=row["start"],
             "action.json stop","before start")
    need(set(a["forecast_experiences"])<={r["id"] for r in a["episodes"]} and
         all(0<v<=len(a["plans"]) for v in a["plan_versions"]) and
         0<=a["reassess"]["forecast"]<len(a["forecasts"]),"action.json forecasts","reference")
    need(grid["design_ref"]==bind_design(grid)[1],"cross.json design_ref","unregistered")
    for i,row in enumerate(grid["cells"]):
        need(row["model"]==grid["models"][i//len(grid["sources"])] and
             all(type(v) is int and v in (0,1) for v in row["output"]),"cross.json cells.output","binary")
    need(all(type(x) is int and x>=0 for x in gate_data["costs"]),"gate.json costs","nonnegative")
    prior=(0,1)
    for point,c in zip(gate_data["points"],gate_data["checkpoints"]):
        need(point==c["point"] and prior[0]<=c["rights"]<=len(gate_data["rights_log"])
             and prior[1]<=c["states"]<=len(gate_data["states"]),"gate.json checkpoints","cursor")
        prior=c["rights"],c["states"]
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
