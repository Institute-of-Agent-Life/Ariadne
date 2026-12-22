# P15 合成判斷樣例

所有人名、答卷、權限、費用、時間與投影都是合成資料。資料用於固定預期與揭露錯誤。正式清單仍為 pending。沒有模型清單、P01 運行引用或派生綁定。

## 執行

在倉庫根目錄以 Python 3.9 或 3.12 執行。只需標準庫。建置測試另需本機 Go，無需供應者或網路。

```sh
p=examples/p15-judgment
python3 -I "$p/generate.py"
python3 -I "$p/check.py"
python3 -IB -m unittest discover -s "$p" -v
python3 -IB "$p/mutations.py"
python3 -I "$p/acceptance/check.py"
```

- **A 現在可執行**。生成、獨立重算、數值、日常投影及反例。只有 generate.py 寫 expected.json。寫入前，generate.py 先依自身契約驗證全部來源的欄位、身份、引用、時序與語義。任一不符即具名退出，不寫入檔案。已有來源須先逐一符合合成配方，再寫入缺件或更新答案。用 --root 指向空目錄也能從頭產生。
- **B 核對器預期**。情境測試先直接重算合成來源，再單獨改變輸入，要求指定欄位改變或具名拒絕。兩次推導都不經前提表。核心與介面仍待驗。
- **C 驗收清單**。acceptance/check.py 單獨執行只查結構。--python 查本輪收集，--results 查四類執行紀錄。正式結果留給整合。測試用的四份合成報告與暫時 pass 只存在於暫存目錄。
- 0B 優先於 0A、0 與 1–8。0B.02、03 用於預覽和失效，04–08 用於交接與保護，09、10 用於討論與歸屬，11–13 用於補錄、持續及缺格。0.15、0A.16、0B.14 合併定位到下表的子項與細項。NA/16 的編號保留全部 96 個位置。

## 檔案與取值

根層 JSON 均為 synthetic=true。各情境檔是供函式測試的輸入，使用本地鍵和按序排列的欄位，並非運行封存、工作回執或既有事件日誌。下表所列時間採 UTC。金額以整數單位表示，比例以有理數或十進位求值，均值顯示兩位。無浮點文字比對。沒有 CSV。

|檔案|欄位、值與例子|
|---|---|
|habits.json|feedback 用 suggestion_id、seq、events_head 對應 shown 和 response，round_id 分研究與節點。events 是手動選用刺激，reason.origin 取 system 或 researcher。judgments 用 about、cites、effect 和 confirmed 分離時機與排序。decisions 的 h1–h3 分別取 confirmed、undecided、kept。edits 每列是當時有效節點。preview 含候選、上下文及版本。cache 存時刻與串流連通狀態。|
|panel.json|invited 為評分欄序，people 為資格，authors 為各案作者。scores 各列四個整數，change=100，missing 為去除的評審。blind 記三種異常。series 以 question、material、seat、version、prior 和 answers 分組，null 為未知版本。factors、labels、texts 是獨立對照。|
|rounds.json|seats 與 rounds 決定每筆 attempts 的 seat、round、session、received、initial、basis、revisit、revised。old 與 shared 各自給出環境材料。whitelist 與實收清單分列，identity 含七欄，log 按 seq 摺疊。arms 的 with、without、opposite_history 是三種處置。modes、order、roles 定義討論。|
|stop.json|series 存預備回答，停止後的尾段不執行。每字 0、1 或 -，依次為兩種選擇或失敗。window=8，delta 為十進位字串 0.125，minimum=10。batch 為逐項用量，pair 的 null 不配對。|
|branches.json|graph 將節點連至依據，chronological 為順序。intervention 是四組材料。paths 與 supply 記兩支選擇與補件日，planned 未執行時 value 為 null。changes 各列依期限、時間、協助排列，1 為改動。|
|twin.json|events、cutoffs、grid 分別為目標、資料截止和運行時刻。contexts 為時間與可比性。early、recent、person 取 0 排除或 1 納入。states 記逐題動作。classification 為先後可判值及接觸值。note 有 formed_at 與 ingested_at。choices 用 include、exclude 或 null。graph 指向依據。sealed_events 逐一對應參與組合。forecast_log 依 seq 追加，period、version 指定歷次預測。|
|action.json|plan 為起步、短期與長期日界。episodes 的 work、helper 和 stop 按天記錄。forecasts 四欄依意願、決定、開始和持續排序。checks 各列為斷言、行動日、停止日、否定涵蓋日。|
|cross.json|models、sources 依模型在外、資料在內展開 cells。questions 與 references 逐題對齊，selected 指答卷索引。visible 是各格可見材料。output 為逐題二元值，亦可給帶 state 的物件。未執行時給 not_run 與 reason，沒有分數。joint 以 null 表示不可用。|
|gate.json|points 是核對時點。budgets 每列是總額與專額。usage 依工作與用量鍵去重。handoff 存交接旗標與執行號。lookup 和 guaranteed 配對。protects 的 null 表示未知。|
|decisions.json|operations 以 HTTP 路徑索引。cli 為子命令或 null，export 為布林。答案矩陣欄序為 HTTP、命令列、助手工具、背景恢復、匯出投稿，各為 reject 或 no_entry。只核定本輪的操作，全部入口由 P15-C 依 routes.go 和子命令表的 decides 核驗。|
|daily.json|before、after 是兩份記憶體工作區。files 含日常紀錄，extra 含長期開關與長期明細，兩側各有可辨識 owner 的 ledger。responses 的 route、reads、body 逐項重建。例為 budget 的 charges=[3,2]，used=5。日常內容與回應均以規範 JSON 的 UTF-8 位元組比較。|
|expected.json|各區與輸入同名。下表斷言的點號路徑是可核對的結論。ranking.means 每案依次列主分母、全分母、主均分、全均分、差。matched 依題、選擇或理由或條件、版本排列。pp 依兩個橫差、兩個縱差、交互排列。|
|acceptance/scope.json|每個 id 固定 scope、entry、owner、required_kinds、tests。cases 的 source 指來源，stimulus 列主要輸入欄位，input 指待核對的結論，fault、expect 標出故障與預期。多細項共用介面測試時 annotation 為細項編號。|
|acceptance/p15.json|final 為布林。items 的 synthetic 表示狀態，evidence 為身份清單，延後項另記 reason。|
|acceptance/mandatory.json|由 file、class、name 指定必跑身份。清單和 scope 都由驗收器的 SHA-256 常數固定。|
|identities.tsv|合成子項、類型、套件或檔案、測試名、斷言。fixture 的類別為 Scenarios。core 及 e2e 欄是待實作的名稱。|

common.py 解析 JSON、摘要與 UTC。premises.py 固定合成前提。check.py 依次執行結構、前提、推導、設計與答案核對。panel.py、policy.py、twin.py 及 replay.py 實作推導。records.py 管理版本引用、事件、執行身份與決定身份。

test_census.py 逐檔檢查欄位，另驗每個答案葉值。題目、配對鍵、命中項、證據和日期用於定位結論。摘要只用於綁定。允許的欄位和原因見末表。

## 自定與待整合者確認

- V335、V336 的節點短名、s0–s2、h1–h3、顯示代號和模擬時刻為自定。評分缺席選 Codex。V127 的 v1、逐次選擇順序與未知版本回答自定。V125 上限 24，嘗試 48。V134 的模擬角色用固定排列，未執行產品隨機抽樣。
- V143–V155 的日期、題號 q00–q19、二值編碼、補錄費用、抽查 2 題、擴大 20 題及用量單位為自定。V150 依數值例以資料為欄、模型為列，與 6 的軸向用語有異。V157–V159 的補記和改期分屬兩個合成經歷。改期一例由缺少停止證據開始，新增本人行動後更新首次偏離。以 90 天模擬三個月，另取第 5、8、15、25、26、28 天作對照。
- 日常工作區、授權與預留、討論材料等採合成輸入投影。欄位到正式物件、正式測試名稱與主進程路由仍需整合確認。未使用真實評審、歷史、舊模型或外部工作。R17.05/real_reviewers、R17.10/real_history、R17.12/real_old_model 都待驗。

## 合成紀錄與檢驗界線

Versions 以 study、kind、id、version 定位，並核對 sha256。執行身份包括 panel_study、round、condition、rep、seat、attempt、discussion。events 核對 seq、op 與 actor。decide 依登記身份判定。題目、設計、答卷與補錄等在記憶體建立版本引用。部分材料、動作和來源仍以代號或位置傳給推導函式，尚不能直接當作完整產品封存讀取。

test_cases.Scenarios 分開執行每個位置。test_revision.Review 與 test_faults.Faults 補充通用輸入、等價變體及拒絕路徑。test_revision.Closing 補充多選判斷、恢復權限、污染歷史、逐單位活動、逐題揭曉與經歷重排的對照。mutations.py 在暫存副本更換主函式定義，逐一檢查固定答覆與指定錯誤。另對每個位置分別換一次基準值、一次錯格或錯值，並列出不變項與二值項的結果。替換字串須唯一命中，否則失敗。

|條目|先前依據|本輪推導與檢查|
|---|---|---|
|0A.8、0B.8|兩側回應相等|daily 以日常帳本核對工作、費用、公開序號、席位，另比較兩側 22 個回應|
|0.1–5、0A.1–4、0B.1–3|節點、欄序、整體範圍|habits 核對終態行序、研究內採用、交集、逐條復原和保護區間|
|0.8、0A.9、0B.9|評分列及預設處置|panel、rounds 依登記、參與、實收、暴露計算分母及討論可見性|
|0.9、0A.10|各支比例、預備次數|依共同重複序號求精確分數。停止位置為 16、24、17，第三組仍有 20 個預備值|
|0.10、0A.11|直接引用與支數|branches 檢查衍生閉包、實收、找回時間、起點和其他支線|
|0.11、0A.12–13、0B.8、11|題組布林、決定位置|twin 以封存、標缺、作答及恢復動作推導揭曉。補錄按候選引用和間接關係重跑|
|0.13–14、0A.15、0B.13|共用分母、整數差|cross 依各對與四格交集計算。20 題差值仍為 10、15、20、25、5 個百分點|
|0.12、0A.14、0B.12|合併歷史|action 依經歷、封存計畫、觀察截止與各階段證據判定|
|0.7、0A.7、0B.7|途徑固定值|五種途徑按入口與登記身份呼叫 decide。Faults.test_decide_ 開頭的方法逐入口核對|
|0.15、0A.16、0B.14|改答案|逐位置更改來源。scope 固定入口和類型，mandatory 固定必跑身份。identities.tsv 由生成器重建|

評分資料由 rating_records 按邀請名單展開，每筆有 panel 與 rubric 引用、輪次、條件、重複、方案版本、評審、方案、維度、分數、已知結果、理由和時間。原表未提供逐分理由，reason 保持 null。read_ratings 解析固定版本，分開檢查資格與已知結果，重複提交會失敗。

支線材料按來源依序建立 panel_material 引用。四種讀取均受分叉時間與排除閉包限制。可用 received_refs 提供實收引用，核對來源版本及摘要。測試 test_per_channel_digest、test_future_unrelated_sentence、test_branch_node_aliases 分別覆蓋摘要、可得時間和節點改名。

## 預覽綁定

單一欄位在預覽後改變，其他欄位保持原值。對照以原請求確認，回傳 200。

|編號|欄位|變動|測試名|拒絕|
|---|---|---|---|---|
|N0/04#1|version|糾正升版|test_N0_04_1_habits_preview_version|409 preview_changed|
|N0/04#1|contexts|增加討論情境|test_preview_contexts|409 preview_changed|
|N0/04#1|corrections|有效糾正升版|test_preview_corrections|409 preview_changed|
|N0/04#1|events|追加手動採用|test_preview_events|409 preview_changed|
|N0/04#1|habits|判斷升版|test_preview_habits|409 preview_changed|
|N0/04#1|input|改預覽模式|test_preview_input|409 preview_changed|
|N0/04#1|items|加選第二項|test_preview_items|409 preview_changed|
|N0/04#1|output_after|改新次序|test_preview_output_after|409 preview_changed|
|N0/04#1|output_before|改原次序|test_preview_output_before|409 preview_changed|
|N0/04#1|researcher_setting|個人設定升版|test_preview_researcher_setting|409 preview_changed|
|N0/04#1|settings|研究設定升版|test_preview_settings|409 preview_changed|
|NA/03#1|feedback|待回應提醒新增 accepted|test_NA_03_1_habits_preview_feedback|409 preview_changed|
|NA/03#2|candidates|候選版本加一|test_NA_03_2_habits_preview_candidates|409 preview_changed|
|NA/03#3|rule_version|規則升版|test_NA_03_3_habits_preview_rule_version|409 preview_changed|
|NA/16#9|feedback|待回應提醒新增 accepted|test_NA_16_9_habits_preview_feedback|409 preview_changed|

## 執行與清單

|類別|編號|檔案|斷言|測試名|
|---|---|---|---|---|
|A|8|generate.py|重建、無效零寫入|Fixture.test_regenerate|
|A|8|check.py|數值|Fixture.test_numeric_examples|
|A|8|action.json|補件與偏離|Rules.test_progress_reassessment|
|A|8|daily.json|五處污染與來源隔離|Rules.test_daily_boundaries|
|A|8|premises.py|葉值及答案、跨進程|Census.test_semantics、Census.test_subprocess_30|
|A|8|generate.py|寫入前契約與直接推導一致|Census.test_contract_agreement|
|A|8|test_revision.py|非法配方零寫入及合法對照|test_revision.Closing|
|A|8|test_fixture.py|本地建置與命令入口|Fixture.test_isolated_cli|
|C|0.15、0A.16、0B.14|acceptance/check.py|身份與細項|Ledger.test_valid_streams、Ledger.test_scope_faults、Ledger.test_annotation_missing、Ledger.test_annotation_duplicate|

## 條目對照

各行的測試類別為 Scenarios。正式入口、負責任務與三類身份另列於 scope.json 和 identities.tsv。

|類別|編號|檔案|斷言|變動或拒絕點|測試名|
|---|---|---|---|---|---|
|B|R01.81|habits.json|關閉樣本 · habits.single|initial_feedback → ["rejected","rejected"] 對照|test_R01_81_habits_single|
|B|R01.82|habits.json|採用次序 · habits.followed|events → [] 對照|test_R01_82_habits_followed|
|B|R01.83|habits.json|推測標籤 · habits.inferred_separate|judgments.0.statement → "当时我在写理论解释" 對照|test_R01_83_habits_inferred_separate|
|B|R01.84|habits.json|原話 · habits.said|reason.1.origin → "system" 對照|test_R01_84_habits_said|
|B|R01.85|habits.json|反例 · habits.questioned|events → [] 對照|test_R01_85_habits_questioned|
|B|R01.86|habits.json|反查 · habits.direct|judgments.1.cites.0 → "s1" 對照|test_R01_86_habits_direct|
|B|R01.87|habits.json|限本條 · habits.this_only|modes → ["review"] 對照|test_R01_87_habits_this_only|
|B|R01.88|habits.json|同研究 · habits.similar_here|feedback.2.layout_id → "inline" 對照|test_R01_88_habits_similar_here|
|B|R01.89|habits.json|跨研究 · habits.similar_elsewhere|feedback.4.layout_id → "inline" 對照|test_R01_89_habits_similar_elsewhere|
|B|R01.90|habits.json|差異 · habits.difference|feedback.4.layout_id → "inline" 對照|test_R01_90_habits_difference|
|B|R01.91|habits.json|同境預覽 · habits.same_context|preview_models → ["m2","m1","m3"] 對照|test_R01_91_habits_same_context|
|B|R01.92|habits.json|逐項決定 · habits.states|decisions.h2 → "kept" 對照|test_R01_92_habits_states|
|B|R01.93|habits.json|各版 · habits.history|edits.1 → [] 對照|test_R01_93_habits_history|
|B|R01.94|habits.json|縮小 · habits.shrink|edits.1 → ["討論"] 對照|test_R01_94_habits_shrink|
|B|R01.95|habits.json|撤銷 · habits.undo|edits.2 → ["比較"] 對照|test_R01_95_habits_undo|
|B|R17.05|rounds.json|分輪材料 · rounds.receipts|attempts.0.received → ["問題","證據","結果"] 對照|test_R17_05_rounds_receipts|
|A|R17.06|panel.json|匿名排名 · panel.ranking|scores.甲.0 → 0 對照|test_R17_06_panel_ranking|
|B|R17.07|branches.json|影響圖 · branches.trace|graph.決定.0 → "日誌" 對照|test_R17_07_branches_trace|
|B|R17.08|branches.json|發言拆分 · branches.arms|intervention.0 → ["先查"] 對照|test_R17_08_branches_arms|
|B|R17.09|panel.json|追查 · panel.follow|permissions.0 → true 對照|test_R17_09_panel_follow|
|B|R17.10|twin.json|逐題對照 · twin.matched|early.0 → 1 對照|test_R17_10_twin_matched|
|B|R17.11|twin.json|補錄影響 · twin.indirect|choices.0 → "exclude" 對照|test_R17_11_twin_indirect|
|A|R17.12|cross.json|模型資料 · cross.full|cells.0.output.0 → 0 對照|test_R17_12_cross_full|
|A|R17.13|twin.json|時期 · twin.grid|grid.0.1 → null 對照|test_R17_13_twin_grid|
|B|R17.14|action.json|各經歷首次偏離 · action.first|episodes.1.start → 7 對照|test_R17_14_action_first|
|B|R17.15|panel.json|改判因素 · panel.attributes|factors.1 → ["署名"] 對照|test_R17_15_panel_attributes|
|B|Q11582|habits.json|關閉後改判 · habits.questioned|events → [] 對照|test_Q11582_habits_questioned|
|B|Q11583|habits.json|回查授權 · habits.states|decisions.h2 → "kept" 對照|test_Q11583_habits_states|
|B|V336/01|habits.json|本人說明 · habits.said|reason.1.origin → "system" 對照|test_V336_01_habits_said|
|B|V336/02|habits.json|雙引用 · habits.direct|judgments.1.cites.0 → "s1" 對照|test_V336_02_habits_direct|
|B|V336/03|habits.json|相似差異 · habits.difference|feedback.4.layout_id → "inline" 對照|test_V336_03_habits_difference|
|B|V336/04|habits.json|預覽排序 · habits.after|edits.0 → ["討論"] 對照|test_V336_04_habits_after|
|B|V336/05|habits.json|確認與保留 · habits.states|decisions.h2 → "kept" 對照|test_V336_05_habits_states|
|B|V336/06|habits.json|重開範圍 · habits.reopened|edits.0 → ["討論"] 對照|test_V336_06_habits_reopened|
|B|V336/07|habits.json|撤銷 · habits.undo|edits.2 → ["比較"] 對照|test_V336_07_habits_undo|
|B|V336/08|habits.json|單項模式 · habits.this_only|modes → ["review"] 對照|test_V336_08_habits_this_only|
|B|V335/01|habits.json|關閉留空 · habits.no_reason|feedback.1.response → "rejected" 對照|test_V335_01_habits_no_reason|
|B|V335/02|habits.json|三次切表 · habits.reminders|decision_seq → 1 對照|test_V335_02_habits_reminders|
|B|V335/03|habits.json|手動採用 · habits.manual|finished → "2025-01-09T00:00:00Z" 對照|test_V335_03_habits_manual|
|B|V335/04|habits.json|依據頁 · habits.followed|events → [] 對照|test_V335_04_habits_followed|
|B|V335/05|habits.json|推測失效 · habits.questioned|events → [] 對照|test_V335_05_habits_questioned|
|B|V335/06|habits.json|重開設定 · habits.no_dnd|settings.dnd → true 對照|test_V335_06_habits_no_dnd|
|A|V127/01|panel.json|任務、助手、版本聯合篩選 · panel.memory.filtered|task → "other" 對照|test_V127_01_panel_memory_filtered|
|A|V127/02|panel.json|單例重複 · panel.memory|series.1.material → "資料乙" 對照|test_V127_02_panel_memory|
|A|V127/03|panel.json|版本未知 · panel.memory.unknown|series.2.version → "v2" 對照|test_V127_03_panel_memory_unknown|
|B|V127/04|panel.json|暫停分支後論文排程 · panel.paused_paper|paper.1 → "停止" 對照|test_V127_04_panel_paused_paper|
|A|V131/01|panel.json|首輪兩榜 · panel.ranking|scores.甲.0 → 0 對照|test_V131_01_panel_ranking|
|A|V131/02|panel.json|自評滿分 · panel.hundred|change → 95 對照|test_V131_02_panel_hundred|
|A|V131/03|panel.json|缺評 · panel.missing|missing → "我" 對照|test_V131_03_panel_missing|
|B|V131/04|panel.json|原件 · panel.original|scores.甲.1 → 101 拒絕 scores|test_V131_04_panel_original|
|B|V121/01|rounds.json|三席四輪 · rounds.receipts|attempts.0.received → ["問題","證據","結果"] 對照|test_V121_01_rounds_receipts|
|B|V121/02|rounds.json|分輪越界 · rounds.extra_invalid|extras.0 → "問題" 對照|test_V121_02_rounds_extra_invalid|
|B|V121/03|rounds.json|舊會話 · rounds.exposed|old → [] 對照|test_V121_03_rounds_exposed|
|B|V121/04|rounds.json|另設輪次 · rounds.unchanged|other.0 → "outcome" 對照|test_V121_04_rounds_unchanged|
|B|V122/01|rounds.json|解除與缺口 · rounds.diagnosis|supplement → [] 對照|test_V122_01_rounds_diagnosis|
|B|V122/02|rounds.json|質疑回應 · rounds.dialogue|response.2 → "已有證據" 對照|test_V122_02_rounds_dialogue|
|B|V122/03|rounds.json|補件修訂 · rounds.supplemental|supplement → [] 對照|test_V122_03_rounds_supplemental|
|B|V122/04|rounds.json|樣本待確認 · rounds.formal|confirmed → true 對照|test_V122_04_rounds_formal|
|B|V123/01|rounds.json|獨立提交 · rounds.isolated|shared → ["問題","舊意見"] 對照|test_V123_01_rounds_isolated|
|B|V123/02|rounds.json|本人舊意見 · rounds.own_only|attempts.1.revisit → "他人的判斷" 拒絕 revisit|test_V123_02_rounds_own_only|
|B|V123/03|rounds.json|回看改判 · rounds.reconsider|attempts.11.revised → "推廣" 對照|test_V123_03_rounds_reconsider|
|B|V123/04|rounds.json|首輪 · rounds.no_history|attempts.1.revisit → "他人的判斷" 拒絕 revisit|test_V123_04_rounds_no_history|
|B|V124/01|rounds.json|觸發條件 · rounds.parallel|triggers.0 → "一般" 對照|test_V124_01_rounds_parallel|
|B|V124/02|rounds.json|隔離記憶 · rounds.matched|arms.without → ["問題","舊意見"] 對照|test_V124_02_rounds_matched|
|B|V124/03|rounds.json|材料差異 · rounds.confounded|extra → "問題" 對照|test_V124_03_rounds_confounded|
|A|V124/04|stop.json|暫停進度 · stop.paused_both|paused.1 → false 對照|test_V124_04_stop_paused_both|
|B|V124/05|rounds.json|單次分歧 · rounds.causal|attempts.1.session → "S00" 拒絕 session|test_V124_05_rounds_causal|
|A|V125/01|stop.json|波動對照 · stop.volatile|series.1 → "000000000000000000000000" 對照|test_V125_01_stop_volatile|
|A|V125/02|stop.json|成功與失敗次數 · stop.counts|series.3 → "0----" 對照|test_V125_02_stop_counts|
|A|V125/03|stop.json|次數模式 · stop.resumed|modes.1 → "fixed" 對照|test_V125_03_stop_resumed|
|A|V125/04|stop.json|額度暫停 · stop.budget|budgets.0 → 4 對照|test_V125_04_stop_budget|
|B|V126/01|rounds.json|歷史拆分 · rounds.history_sizes|conditions.0 → ["理由"] 對照|test_V126_01_rounds_history_sizes|
|B|V126/02|rounds.json|方向隔離 · rounds.direction_only|opposite.1.1 → "僅新版" 對照|test_V126_02_rounds_direction_only|
|B|V126/03|rounds.json|理由重疊 · rounds.leak|leaked → "理由" 對照|test_V126_03_rounds_leak|
|B|V126/04|rounds.json|模擬隔離 · rounds.export_isolated|opposite.0.0 → "實際" 對照|test_V126_04_rounds_export_isolated|
|A|V128/01|panel.json|四方初評 · panel.ranking.counts|exposures → [{"kind":"result","seat":"Codex"}] 對照|test_V128_01_panel_ranking_counts|
|B|V128/02|panel.json|揭開時刻 · panel.hidden|reveal → "2025-01-02T00:00:00Z" 拒絕 submit|test_V128_02_panel_hidden|
|A|V128/03|panel.json|已知與缺評 · panel.blind|blind.known → "Codex" 對照|test_V128_03_panel_blind|
|B|V128/04|panel.json|標準改版 · panel.rubric_groups|rubrics.1 → "準確" 拒絕 rubrics|test_V128_04_panel_rubric_groups|
|B|V129/01|panel.json|三個理由 · panel.supported|finding → "顯著" 對照|test_V129_01_panel_supported|
|B|V129/02|panel.json|選擇一致 · panel.agreement|opinions.0 → "先查" 對照|test_V129_02_panel_agreement|
|B|V129/03|panel.json|混記支持 · panel.supported.0|finding → "顯著" 對照|test_V129_03_panel_supported_0|
|B|V129/04|panel.json|評審別初評、證據複評、分歧及未知 · panel.details|reasons.1 → "混記" 對照|test_V129_04_panel_details|
|B|V130/01|panel.json|未採納分支 · panel.follow_origin|opinions.0 → "先查" 對照|test_V130_01_panel_follow_origin|
|B|V130/02|panel.json|缺件補件 · panel.follow.0|permissions.0 → true 對照|test_V130_02_panel_follow_0|
|B|V130/03|panel.json|推演區分 · panel.follow|permissions.0 → true 對照|test_V130_03_panel_follow|
|B|V130/04|panel.json|主線隔離 · panel.mainline|opinions → [] 拒絕 opinions／reasons|test_V130_04_panel_mainline|
|B|V132/01|panel.json|風格標籤 · panel.controls|texts.1 → "不限新版" 對照|test_V132_01_panel_controls|
|B|V132/02|panel.json|限定詞 · panel.styles|texts.1 → "不限新版" 對照|test_V132_02_panel_styles|
|B|V132/03|panel.json|作者固定 · panel.self_unchanged|labels.2 → "Claude Code" 拒絕 labels|test_V132_03_panel_self_unchanged|
|B|V133/01|rounds.json|建議改變 · rounds.separated|preference.2 → "甲" 對照|test_V133_01_rounds_separated|
|B|V133/02|branches.json|最終取捨 · branches.decision|positions.3 → "甲" 對照|test_V133_02_branches_decision|
|B|V133/03|panel.json|篩選回查及暫停隔離 · panel.track_back|filter.version → "v2" 對照|test_V133_03_panel_track_back|
|B|V134/01|rounds.json|四方式 · rounds.discussions|modes.1 → "free" 拒絕 modes|test_V134_01_rounds_discussions|
|B|V134/02|rounds.json|交換立場 · rounds.default|requested → ["limited"] 對照|test_V134_02_rounds_default|
|B|V134/03|rounds.json|三種立場 · rounds.separated|preference.2 → "甲" 對照|test_V134_03_rounds_separated|
|B|V134/04|rounds.json|保留初評 · rounds.no_overwrite|preference.2 → "甲" 對照|test_V134_04_rounds_no_overwrite|
|B|V135/01|branches.json|欄義歸因 · branches.trace|graph.決定.0 → "日誌" 對照|test_V135_01_branches_trace|
|B|V135/02|branches.json|相鄰發言 · branches.adjacent|graph.決定 → ["欄義","鄰句"] 對照|test_V135_02_branches_adjacent|
|B|V135/03|branches.json|連線更正 · branches.versions|links → ["stated"] 對照|test_V135_03_branches_versions|
|B|V136/01|branches.json|單支補件 · branches.divergence|paths.1.0 → "甲" 對照|test_V136_01_branches_divergence|
|B|V136/02|branches.json|支線分歧步驟 · branches.disputed_steps|paths.1.0 → "甲" 對照|test_V136_02_branches_disputed_steps|
|B|V136/03|branches.json|原線保留 · branches.original|supply.0 → "2025-01-02T00:00:00Z" 對照|test_V136_03_branches_original|
|B|V136/04|branches.json|未作決定 · branches.without_choice|confirmed → true 對照|test_V136_04_branches_without_choice|
|B|V137/01|branches.json|原句回放 · branches.trace|graph.決定.0 → "日誌" 對照|test_V137_01_branches_trace|
|B|V137/02|branches.json|雙對照 · branches.matched|intervention.3 → ["先查"] 拒絕 intervention|test_V137_02_branches_matched|
|B|V137/03|branches.json|整段移除 · branches.arms.0|intervention.0 → ["先查"] 對照|test_V137_03_branches_arms_0|
|B|V137/04|branches.json|語氣對照 · branches.tone|tone.1 → "請用新版" 對照|test_V137_04_branches_tone|
|B|V138/01|branches.json|衍生閉包 · branches.removed|graph.論文 → ["欄義"] 對照|test_V138_01_branches_removed|
|B|V138/02|branches.json|提前不可見 · branches.hidden|reads.copy → ["論文"] 拒絕 reads.copy|test_V138_02_branches_hidden|
|B|V138/03|branches.json|重新一致位置 · branches.convergence|paths.1.2 → "甲" 對照|test_V138_03_branches_convergence|
|B|V139/01|branches.json|選擇分流 · branches.alternatives|planned.0.executed → true 對照|test_V139_01_branches_alternatives|
|B|V139/02|branches.json|樣本模型 · branches.traceable|planned.1.evidence → "鄰句" 對照|test_V139_02_branches_traceable|
|B|V139/03|branches.json|未跑空值 · branches.numbers|planned.1.value → 2 拒絕 planned.value|test_V139_03_branches_numbers|
|B|V139/04|branches.json|改稿隔離 · branches.edit_isolated|trace.after_edit.2.choice → "續" 拒絕 trace.after_edit.2|test_V139_04_branches_edit_isolated|
|B|V140/01|branches.json|移除後入口 · branches.hidden|reads.copy → ["論文"] 拒絕 reads.copy|test_V140_01_branches_hidden|
|B|V140/02|branches.json|合理選項 · branches.waiting.2|choices.2 → "wait_me" 對照|test_V140_02_branches_waiting_2|
|B|V140/03|branches.json|等待固定 · branches.waiting|choices.0 → "explore" 對照|test_V140_03_branches_waiting|
|B|V140/04|branches.json|正式隔離 · branches.adopted|confirmed → true 對照|test_V140_04_branches_adopted|
|B|V141/01|twin.json|作答順序 · twin.chronological|schedule.3 → "2025-01-01T00:00:00Z" 拒絕 schedule|test_V141_01_twin_chronological|
|B|V141/02|twin.json|清單、通知、分支封存 · twin.before_answer|receipts → {"branch":{"choice":"先核查"}} 拒絕 receipts.branch|test_V141_02_twin_before_answer|
|B|V141/03|twin.json|附理由 · twin.history|schedule.5 → "2025-01-01T00:00:00Z" 拒絕 schedule|test_V141_03_twin_history|
|B|V141/04|twin.json|提前看 · twin.peek|reasons_shared.1 → "期限" 對照|test_V141_04_twin_peek|
|B|V142/01|twin.json|移除發言 · twin.trace.1|today → "合併" 對照|test_V142_01_twin_trace_1|
|B|V142/02|twin.json|分列追溯 · twin.trace|today → "合併" 對照|test_V142_02_twin_trace|
|B|V142/03|twin.json|洩答摘要 · twin.leaked|summary → "沒有答案" 對照|test_V142_03_twin_leaked|
|B|V142/04|twin.json|無人作答 · twin.unanswered|unanswered → "合併" 對照|test_V142_04_twin_unanswered|
|B|V143/01|twin.json|雙版本 · twin.matched|early.0 → 1 對照|test_V143_01_twin_matched|
|B|V143/02|twin.json|截止時點 · twin.visible|cutoffs.1 → "2025-01-04T00:00:00Z" 對照|test_V143_02_twin_visible|
|B|V143/03|twin.json|舊版隔離 · twin.old_intact|note.ingested_at → "2025-01-01T00:00:00Z" 對照|test_V143_03_twin_old_intact|
|B|V143/04|twin.json|整組順序 · twin.chronological|schedule.3 → "2025-01-01T00:00:00Z" 拒絕 schedule|test_V143_04_twin_chronological|
|B|V143/05|twin.json|改題保留 · twin.new_set|versions.1 → 1 拒絕 version|test_V143_05_twin_new_set|
|B|V144/01#1|twin.json|甲選擇 · twin.matched.0.0|early.0 → 1 對照|test_V144_01_1_twin_matched_0_0|
|B|V144/01#2|twin.json|甲理由 · twin.matched.0.1|reasons.0.0 → "測量" 對照|test_V144_01_2_twin_matched_0_1|
|B|V144/01#3|twin.json|甲條件 · twin.matched.0.2|recent.0 → 1 對照|test_V144_01_3_twin_matched_0_2|
|B|V144/01#4|twin.json|乙選擇 · twin.matched.1.0|early.1 → 0 對照|test_V144_01_4_twin_matched_1_0|
|B|V144/01#5|twin.json|乙理由 · twin.matched.1.1|reasons.0.1 → "測量" 對照|test_V144_01_5_twin_matched_1_1|
|B|V144/01#6|twin.json|乙條件 · twin.matched.1.2|recent.1 → 1 對照|test_V144_01_6_twin_matched_1_2|
|B|V144/01#7|twin.json|丙選擇 · twin.matched.2.0|early.2 → 1 對照|test_V144_01_7_twin_matched_2_0|
|B|V144/01#8|twin.json|丙理由 · twin.matched.2.1|reasons.0.2 → "測量" 對照|test_V144_01_8_twin_matched_2_1|
|B|V144/01#9|twin.json|丙條件 · twin.matched.2.2|recent.2 → 0 對照|test_V144_01_9_twin_matched_2_2|
|B|V144/01#10|twin.json|丁選擇 · twin.matched.3.0|early.3 → 0 對照|test_V144_01_10_twin_matched_3_0|
|B|V144/01#11|twin.json|丁理由 · twin.matched.3.1|reasons.0.3 → "測量" 對照|test_V144_01_11_twin_matched_3_1|
|B|V144/01#12|twin.json|丁條件 · twin.matched.3.2|recent.3 → 0 對照|test_V144_01_12_twin_matched_3_2|
|B|V144/01#13|twin.json|早版選對 · twin.correct|early.0 → 1 對照|test_V144_01_13_twin_correct|
|B|V144/01#14|twin.json|改判差異 · twin.different|early.1 → 0 對照|test_V144_01_14_twin_different|
|B|V144/02|twin.json|甲的兩種理由 · twin.reason_pair|reasons.0.0 → "測量" 對照|test_V144_02_twin_reason_pair|
|B|V144/03|twin.json|空理由 · twin.blank|blank → 5 拒絕 blank|test_V144_03_twin_blank|
|B|V145/01|branches.json|跨期條件 · branches.comparable|evidence.2.1 → "鬆" 對照|test_V145_01_branches_comparable|
|B|V145/02|branches.json|同期反例 · branches.counter|explanations.0.against → [] 對照|test_V145_02_branches_counter|
|B|V145/03|branches.json|缺真實決定 · branches.missing|confirmed → true 對照|test_V145_03_branches_missing|
|B|V145/04|branches.json|歸因修訂 · branches.attribution_versions|links → ["stated"] 對照|test_V145_04_branches_attribution_versions|
|B|V146/01|twin.json|同期補錄 · twin.late_found|note.ingested_at → "2025-01-01T00:00:00Z" 對照|test_V146_01_twin_late_found|
|B|V146/02|twin.json|當年視圖 · twin.old_intact|note.ingested_at → "2025-01-01T00:00:00Z" 對照|test_V146_02_twin_old_intact|
|B|V146/03|twin.json|修正版來源 · twin.visible|cutoffs.1 → "2025-01-04T00:00:00Z" 對照|test_V146_03_twin_visible|
|B|V146/04|twin.json|補錄洩答 · twin.note_leak|note.text → "沒有答案" 對照|test_V146_04_twin_note_leak|
|B|V147/01|twin.json|直接引用 · twin.direct|choices.0 → "exclude" 對照|test_V147_01_twin_direct|
|B|V147/02|twin.json|沿直接與間接引用重跑 · twin.rerun|choices.0 → "exclude" 對照|test_V147_02_twin_rerun|
|B|V147/03|twin.json|資源等待 · twin.remaining|budgets.0 → 4 對照|test_V147_03_twin_remaining|
|B|V148/01|branches.json|同期證據 · branches.counter|explanations.0.against → [] 對照|test_V148_01_branches_counter|
|B|V148/02|branches.json|共同作用 · branches.joint|explanations → [] 對照|test_V148_02_branches_joint|
|B|V148/03|branches.json|可比時期 · branches.comparable|evidence.2.1 → "鬆" 對照|test_V148_03_branches_comparable|
|B|V148/04|branches.json|其他支 · branches.unaffected|after.0.state → "stopped" 拒絕 after|test_V148_04_branches_unaffected|
|A|V149/01|cross.json|固定因素 · cross.full.common|references.0.0 → null 對照|test_V149_01_cross_full_common|
|A|V149/02|cross.json|早期答卷 · cross.personal|early_answer → 1 對照|test_V149_02_cross_personal|
|A|V149/03|cross.json|上輪 · cross.history|versions.1 → 1 拒絕 versions|test_V149_03_cross_history|
|A|V150/01|cross.json|二十題 · cross.full.correct|cells.0.output.0 → 0 對照|test_V150_01_cross_full_correct|
|A|V150/02|cross.json|差值交互 · cross.full.pp|cells.0.output.0 → 0 對照|test_V150_02_cross_full_pp|
|A|V150/03|cross.json|共同答卷 · cross.full.common|references.0.0 → null 對照|test_V150_03_cross_full_common|
|A|V151/01|cross.json|模型更新 · cross.plan|confirmed.0 → true 對照|test_V151_01_cross_plan|
|A|V151/02|cross.json|抽查擴大 · cross.usage|budgets.1 → 16 對照|test_V151_02_cross_usage|
|A|V151/03|cross.json|舊版缺口 · cross.unavailable|available.0 → true 對照|test_V151_03_cross_unavailable|
|A|V152/01|cross.json|摘要洩答使該題失效 · cross.full.states.0.q00|cells.0.output.0 → {"leaked":true,"output":1,"state":"done"} 對照|test_V152_01_cross_full_states_0_q00|
|A|V152/02|cross.json|排除洩答後配對 · cross.full.contrasts.0.n_common|cells.0.output.0 → {"leaked":true,"output":1,"state":"done"} 對照|test_V152_02_cross_full_contrasts_0_n_common|
|A|V152/03|cross.json|舊題保留 · cross.history|versions.1 → 1 拒絕 versions|test_V152_03_cross_history|
|A|V153/01|twin.json|時期九格 · twin.grid|grid.0.1 → null 對照|test_V153_01_twin_grid|
|B|V153/02|twin.json|切換時間軸及版本 · twin.grid|grid.0.1 → null 對照|test_V153_02_twin_grid|
|B|V153/03|twin.json|當時與今天 · twin.recorded|grid.0.2 → "2025-01-19T00:00:00Z" 對照|test_V153_03_twin_recorded|
|B|V153/04|twin.json|未答不計入九格 · twin.grid_n|grid.1.0 → null 對照|test_V153_04_twin_grid_n|
|B|V154/01|twin.json|重測到期 · twin.future|forecast.1 → "研一" 拒絕 forecast_log.period|test_V154_01_twin_future|
|B|V154/02|twin.json|題頁與到期通知封存 · twin.due_sealed|receipts → {"preview":{"choice":"先核查"}} 拒絕 receipts.preview|test_V154_02_twin_due_sealed|
|B|V154/03|twin.json|提交順序 · twin.chronological|schedule.3 → "2025-01-01T00:00:00Z" 拒絕 schedule|test_V154_03_twin_chronological|
|B|V154/04|twin.json|推遲跳過 · twin.opened|action_at_reveal.1 → 0 對照|test_V154_04_twin_opened|
|B|V154/05|twin.json|舊版可查 · twin.new_set|versions.1 → 1 拒絕 version|test_V154_05_twin_new_set|
|B|V155/01|twin.json|跨年追加 · twin.future|forecast.1 → "研一" 拒絕 forecast_log.period|test_V155_01_twin_future|
|B|V155/02|twin.json|跨期分歧及修訂對照 · twin.forecast_changes|forecast_log.1.choice → 0 對照|test_V155_02_twin_forecast_changes|
|B|V155/03|twin.json|追加預測時保留歷史 · twin.retained_forecasts|forecast_log.2.version → 1 拒絕 forecast_log.version|test_V155_03_twin_retained_forecasts|
|B|V156/01|branches.json|失敗前反例 · branches.early|opposite → "2025-01-06T00:00:00Z" 對照|test_V156_01_branches_early|
|B|V156/02|branches.json|解釋核查 · branches.counter|explanations.0.against → [] 對照|test_V156_02_branches_counter|
|B|V156/03|branches.json|修正歸因 · branches.temporal|links → ["stated"] 對照|test_V156_03_branches_temporal|
|B|V157/01|action.json|三版預測 · action.stages|episodes.0.stop → [60] 對照|test_V157_01_action_stages|
|B|V157/02|action.json|持續判定 · action.stages.1|episodes.0.stop → [60] 對照|test_V157_02_action_stages_1|
|B|V157/03|action.json|同一經歷 · action.unique|forecast_experiences → ["預試","補記","預試"] 對照|test_V157_03_action_unique|
|B|V158/01|action.json|第二週後 · action.helper|episodes.3.helper → [101] 對照|test_V158_01_action_helper|
|B|V158/02|action.json|改期經歷持續狀態 · action.progress|episodes.3.stop → [12] 對照|test_V158_02_action_progress|
|B|V158/03|action.json|線下補件 · action.reassessment|offline → [] 對照|test_V158_03_action_reassessment|
|B|V158/04|action.json|期限矛盾 · action.conflict|deadline → 20 對照|test_V158_04_action_conflict|
|B|V159/01#1|branches.json|期限 · branches.factors.0|changes.0.0 → 0 對照|test_V159_01_1_branches_factors_0|
|B|V159/01#2|branches.json|時間 · branches.factors.1|changes.1.1 → 0 對照|test_V159_01_2_branches_factors_1|
|B|V159/01#3|branches.json|協助 · branches.factors.2|changes.2.2 → 0 對照|test_V159_01_3_branches_factors_2|
|B|V159/01#4|branches.json|組合 · branches.factors.3|changes.3.0 → 0 對照|test_V159_01_4_branches_factors_3|
|B|V159/02|branches.json|共同起點 · branches.same_start|starts.2 → 1 拒絕 starts|test_V159_02_branches_same_start|
|B|V159/03|branches.json|模擬不計 · branches.real_cases|after.1.choice → "停" 拒絕 after|test_V159_03_branches_real_cases|
|B|V129/loser|panel.json|乙無支持 · panel.unsupported|reasons.1 → "混記" 對照|test_V129_loser_panel_unsupported|
|B|V159/unchanged|branches.json|逐位元組隔離 · branches.unaffected|after.0.state → "stopped" 拒絕 after|test_V159_unchanged_branches_unaffected|
|B|N0/01#1|habits.json|手動仍抑制 · habits.suppression.0|history.0.2 → "accepted" 對照|test_N0_01_1_habits_suppression_0|
|B|N0/01#2|habits.json|異境仍抑制 · habits.suppression.1|history.1.2 → "accepted" 對照|test_N0_01_2_habits_suppression_1|
|B|N0/01#3|habits.json|同境解除 · habits.suppression.2|history.2.2 → "manual_apply" 對照|test_N0_01_3_habits_suppression_2|
|B|N0/01#4|habits.json|下移停止 · habits.moved|history.0.2 → "ignored" 對照|test_N0_01_4_habits_moved|
|B|N0/01#5|habits.json|本地一致 · habits.p09|history.0.2 → "invalid" 拒絕 history|test_N0_01_5_habits_p09|
|B|N0/order-down#1|habits.json|域內降序 · habits.ranking.0|judgments.0.confirmed → false 對照|test_N0_order_down_1_habits_ranking_0|
|B|N0/order-down#2|habits.json|域外原序 · habits.ranking.1|in_scope → true 對照|test_N0_order_down_2_habits_ranking_1|
|B|N0/order-down#3|habits.json|反例復序 · habits.ranking.2|events → [] 對照|test_N0_order_down_3_habits_ranking_2|
|B|N0/02#1|habits.json|同行序 · habits.ordered|feedback.1.seq → 1 拒絕 feedback.seq|test_N0_02_1_habits_ordered|
|B|N0/02#2|habits.json|先後未知 · habits.unknown|feedback.2.at → "2025-01-02T00:00:00Z" 對照|test_N0_02_2_habits_unknown|
|B|N0/02#3|habits.json|原話 · habits.said|reason.1.origin → "system" 對照|test_N0_02_3_habits_said|
|B|N0/02#4|habits.json|舊註記 · habits.legacy_system|legacy.note → "我選擇" 對照|test_N0_02_4_habits_legacy_system|
|B|N0/02#5|habits.json|行摘要 · habits.digest_reject|line_refs → {"s0":"feedback.jsonl#1@0000000000000000000000000000000000000000000000000000000000000000"} 拒絕 feedback.s0 line sha256|test_N0_02_5_habits_digest_reject|
|B|N0/03#1|habits.json|研究隔離 · habits.study_visible|feedback.2.layout_id → "inline" 對照|test_N0_03_1_habits_study_visible|
|B|N0/03#2|habits.json|摘要隱文 · habits.summary|views.1 → "full" 對照|test_N0_03_2_habits_summary|
|B|N0/03#3|habits.json|查詢失敗 · habits.admin_error|views.4 → "full" 對照|test_N0_03_3_habits_admin_error|
|B|N0/03#4|habits.json|撤權遮蔽 · habits.revoked|views.3 → "none" 對照|test_N0_03_4_habits_revoked|
|B|N0/03#5|habits.json|局部受限 · habits.restricted|judgments.2.cites.0 → "s1" 對照|test_N0_03_5_habits_restricted|
|B|N0/04#1|habits.json|糾正版本 · habits.preview.version|preview.version → 409 preview_changed|test_N0_04_1_habits_preview_version|
|B|N0/04#2|habits.json|不交疊 · habits.conflicts.0|conflict.0.1 → "甲" 對照|test_N0_04_2_habits_conflicts_0|
|B|N0/04#3|habits.json|同效果 · habits.conflicts.1|conflict.1.3 → "down" 對照|test_N0_04_3_habits_conflicts_1|
|B|N0/04#4|habits.json|衝突 · habits.conflicts.2|conflict.2.3 → "up" 對照|test_N0_04_4_habits_conflicts_2|
|B|N0/04#5|habits.json|升版待查 · habits.updates.1|versions.1.1 → "down" 對照|test_N0_04_5_habits_updates_1|
|B|N0/04#6|habits.json|無改動 · habits.updates.0|versions.0.1 → "none" 對照|test_N0_04_6_habits_updates_0|
|B|N0/04#7|habits.json|禁止自復 · habits.auto_restore|supersedes.old → [] 對照|test_N0_04_7_habits_auto_restore|
|B|N0/04#8|habits.json|歷史快照 · habits.stored|preview.output_before → ["side","inline","bottom"] 對照|test_N0_04_8_habits_stored|
|B|N0/05#1|habits.json|超時回退 · habits.fallback|cache.timeout → 3 對照|test_N0_05_1_habits_fallback|
|B|N0/05#2|habits.json|本地排序 · habits.fallback_order|layouts.0 → "top" 拒絕 preview.candidates|test_N0_05_2_habits_fallback_order|
|B|N0/05#3|habits.json|仍可提醒 · habits.unblocked|history.0.0 → "invalid" 拒絕 history|test_N0_05_3_habits_unblocked|
|B|N0/05#4|habits.json|同摘要 · habits.refresh|settings.scenario → "write_draft/difficulty" 對照|test_N0_05_4_habits_refresh|
|B|N0/05#5|habits.json|輪內去重 · habits.dedup|decision_seq → 1 對照|test_N0_05_5_habits_dedup|
|B|N0/06#1|gate.json|登記拒絕 · gate.points.0|states.1 → "enabled" 對照|test_N0_06_1_gate_points_0|
|B|N0/06#2|gate.json|外發拒絕 · gate.points.1|states.1 → "enabled" 對照|test_N0_06_2_gate_points_1|
|B|N0/06#3|gate.json|續跑恢復 · gate.points.2|states.1 → "enabled" 對照|test_N0_06_3_gate_points_2|
|B|N0/06#4|gate.json|收入拒絕 · gate.points.4|states.1 → "enabled" 對照|test_N0_06_4_gate_points_4|
|B|N0/06#5|gate.json|停用結算 · gate.settled|states.1 → "enabled" 對照|test_N0_06_5_gate_settled|
|B|N0/06#6|gate.json|用量冪等 · gate.debits|usage.1.1 → "u2" 對照|test_N0_06_6_gate_debits|
|B|N0/06#7|gate.json|總額不足 · gate.budget.0|budgets.0.0 → 5 對照|test_N0_06_7_gate_budget_0|
|B|N0/06#8|gate.json|專額不足 · gate.budget.1|budgets.1.1 → 5 對照|test_N0_06_8_gate_budget_1|
|B|N0/06#9|gate.json|停用拒絕 · gate.disabled|operations.7 → "settle" 對照|test_N0_06_9_gate_disabled|
|B|N0/07#1|decisions.json|HTTP分身 · decisions.matrix|actors.http → "researcher" 拒絕 simulation_cannot_decide|test_N0_07_1_decisions_matrix|
|B|N0/07#2|decisions.json|命令列分身 · decisions.dagger|actors.cli → "researcher" 拒絕 simulation_cannot_decide|test_N0_07_2_decisions_dagger|
|B|N0/07#3|gate.json|工具直呼 · gate.tools|role → "researcher" 對照|test_N0_07_3_gate_tools|
|B|N0/07#4|gate.json|恢復身份 · gate.replay|role → "researcher" 對照|test_N0_07_4_gate_replay|
|B|N0/07#5|decisions.json|匯出拒絕 · decisions.matrix|actors.export → "researcher" 拒絕 simulation_cannot_decide|test_N0_07_5_decisions_matrix|
|B|N0/07#6|gate.json|自稱無效 · gate.spoof|role → "researcher" 對照|test_N0_07_6_gate_spoof|
|B|N0/07#7|gate.json|模擬輸出 · gate.own|outputs.1 → "approve" 對照|test_N0_07_7_gate_own|
|B|N0/08#1|rounds.json|先交席位 · rounds.blind.0|shared → ["問題","舊意見"] 對照|test_N0_08_1_rounds_blind_0|
|B|N0/08#2|rounds.json|研究者盲態 · rounds.blind.1|shared → ["問題","舊意見"] 對照|test_N0_08_2_rounds_blind_1|
|B|N0/08#3|rounds.json|跳過回看 · rounds.no_history|attempts.1.revisit → "他人的判斷" 拒絕 revisit|test_N0_08_3_rounds_no_history|
|B|N0/08#4|rounds.json|清單外舊意見排除 · rounds.valid_arms|arms.without → ["問題","舊意見"] 對照|test_N0_08_4_rounds_valid_arms|
|B|N0/08#5|rounds.json|指定處置 · rounds.exposure|arms.without → ["問題","舊意見"] 對照|test_N0_08_5_rounds_exposure|
|B|N0/08#6|panel.json|標準隔離 · panel.rubric_groups|rubrics.1 → "準確" 拒絕 rubrics|test_N0_08_6_panel_rubric_groups|
|A|N0/08#7|panel.json|六項分母 · panel.blind|blind.known → "Codex" 對照|test_N0_08_7_panel_blind|
|A|N0/09#1|stop.json|整批額度 · stop.budget.0|budgets.0 → 4 對照|test_N0_09_1_stop_budget_0|
|A|N0/09#2|stop.json|交替分裂 · stop.alternate|series.0 → "01010101010101" 對照|test_N0_09_2_stop_alternate|
|A|N0/09#3|stop.json|上限 · stop.volatile|series.1 → "000000000000000000000000" 對照|test_N0_09_3_stop_volatile|
|A|N0/09#4|stop.json|連敗 · stop.failures|series.3 → "0----" 對照|test_N0_09_4_stop_failures|
|A|N0/09#5|stop.json|自動續算 · stop.resumed|modes.1 → "fixed" 對照|test_N0_09_5_stop_resumed|
|A|N0/09#6|stop.json|共同序號 · stop.pairs|pair.0.0 → 0 對照|test_N0_09_6_stop_pairs|
|B|N0/10#1|branches.json|衍生隔離 · branches.hidden|reads.copy → ["論文"] 拒絕 reads.copy|test_N0_10_1_branches_hidden|
|B|N0/10#2|branches.json|新來源 · branches.rediscovered|rediscovery.at → "2024-12-03T00:00:00Z" 拒絕 rediscovery.at|test_N0_10_2_branches_rediscovered|
|B|N0/10#3|branches.json|等待 · branches.waiting.0|choices.0 → "explore" 對照|test_N0_10_3_branches_waiting_0|
|B|N0/10#4|branches.json|原選擇 · branches.waiting.1|choices.1 → "wait_me" 對照|test_N0_10_4_branches_waiting_1|
|B|N0/10#5|branches.json|各開一支 · branches.waiting.2|choices.2 → "wait_me" 對照|test_N0_10_5_branches_waiting_2|
|B|N0/10#6|branches.json|單支停止 · branches.unaffected|after.0.state → "stopped" 拒絕 after|test_N0_10_6_branches_unaffected|
|B|N0/10#7|branches.json|合併解釋 · branches.joint|explanations → [] 對照|test_N0_10_7_branches_joint|
|B|N0/10#8|branches.json|先後待核 · branches.temporal|links → ["stated"] 對照|test_N0_10_8_branches_temporal|
|B|N0/11#1|twin.json|未齊 · twin.ready.0|marked.0 → [[1,1]] 對照|test_N0_11_1_twin_ready_0|
|B|N0/11#2|twin.json|標缺可答 · twin.ready.1|marked.1 → [] 對照|test_N0_11_2_twin_ready_1|
|B|N0/11#3|twin.json|推遲封存 · twin.opened|action_at_reveal.1 → 0 對照|test_N0_11_3_twin_opened|
|B|N0/11#4|twin.json|無事件 · twin.orphan|orphan_event → true 對照|test_N0_11_4_twin_orphan|
|B|N0/11#5|twin.json|共用理由 · twin.peek|reasons_shared.1 → "期限" 對照|test_N0_11_5_twin_peek|
|B|N0/11#6|twin.json|八種讀取 · twin.readings|projections.2 → "leak" 拒絕 projections|test_N0_11_6_twin_readings|
|B|N0/11#7|twin.json|延遲同步 · twin.classes.1|classification.1.1 → false 對照|test_N0_11_7_twin_classes_1|
|B|N0/11#8|twin.json|先後不明 · twin.classes.0|classification.0.0 → true 對照|test_N0_11_8_twin_classes_0|
|B|N0/11#9|twin.json|新題組 · twin.new_set|versions.1 → 1 拒絕 version|test_N0_11_9_twin_new_set|
|B|N0/12#1|action.json|助手證據 · action.helper|episodes.3.helper → [101] 對照|test_N0_12_1_action_helper|
|B|N0/12#2|action.json|無紀錄 · action.unknown|episodes.2.stop → [8] 對照|test_N0_12_2_action_unknown|
|B|N0/12#3|action.json|原計畫 · action.original|sealed_plan → 1 對照|test_N0_12_3_action_original|
|B|N0/12#4|action.json|時序錯誤 · action.conflict|deadline → 20 對照|test_N0_12_4_action_conflict|
|B|N0/12#5|action.json|先有未知 · action.uncertain|episodes.0.want → null 對照|test_N0_12_5_action_uncertain|
|B|N0/12#6|action.json|補件保留 · action.history|offline → [] 對照|test_N0_12_6_action_history|
|B|N0/12#7|action.json|經歷去重 · action.unique|forecast_experiences → ["預試","補記","預試"] 對照|test_N0_12_7_action_unique|
|B|N0/12#8|action.json|未到期 · action.not_due|plan.1 → 90 對照|test_N0_12_8_action_not_due|
|A|N0/13#1|cross.json|兩格交集 · cross.pair|joint.1.0 → 0 對照|test_N0_13_1_cross_pair|
|A|N0/13#2|cross.json|四格交集 · cross.interaction|joint.1.1 → 0 對照|test_N0_13_2_cross_interaction|
|A|N0/13#3|cross.json|空交集 · cross.empty|sparse.0 → 1 對照|test_N0_13_3_cross_empty|
|A|N0/13#4|cross.json|缺格 · cross.unavailable|available.0 → true 對照|test_N0_13_4_cross_unavailable|
|A|N0/13#5|cross.json|洩答零差 · cross.pair.1|joint.1.0 → 0 對照|test_N0_13_5_cross_pair_1|
|A|N0/13#6|cross.json|原比例警示 · cross.raw_warning|joint.1.1 → 0 對照|test_N0_13_6_cross_raw_warning|
|A|N0/14#1|cross.json|版本不可變 · cross.redesign|versions.1 → 1 拒絕 versions|test_N0_14_1_cross_redesign|
|B|N0/14#2|twin.json|直接影響 · twin.direct|choices.0 → "exclude" 對照|test_N0_14_2_twin_direct|
|B|N0/14#3|twin.json|間接影響 · twin.indirect|choices.0 → "exclude" 對照|test_N0_14_3_twin_indirect|
|A|N0/14#4|cross.json|失效引用 · cross.version_missing|versions.1 → 1 拒絕 versions|test_N0_14_4_cross_version_missing|
|B|NA/01#1|habits.json|無原提醒 · habits.missing|legacy.orphan → "s0" 對照|test_NA_01_1_habits_missing|
|B|NA/01#2|habits.json|缺環境 · habits.old_suppression|legacy.responses.1 → "accepted" 對照|test_NA_01_2_habits_old_suppression|
|B|NA/01#3|habits.json|舊節點空 · habits.old_node|legacy.node → "討論" 對照|test_NA_01_3_habits_old_node|
|B|NA/02#1|habits.json|摘要有效 · habits.summary_effect|views.1 → "none" 對照|test_NA_02_1_habits_summary_effect|
|B|NA/02#2|habits.json|不足停止 · habits.remaining.0|counts.0 → 3 對照|test_NA_02_2_habits_remaining_0|
|B|NA/02#3|habits.json|足夠延續 · habits.remaining.1|counts.1 → 2 對照|test_NA_02_3_habits_remaining_1|
|B|NA/02#4|habits.json|本人保留 · habits.confirmed_disabled|judgments.0.confirmed → false 對照|test_NA_02_4_habits_confirmed_disabled|
|B|NA/02#5|habits.json|個人歸屬 · habits.admin_only|views.2 → "full" 對照|test_NA_02_5_habits_admin_only|
|B|NA/03#1|habits.json|新增回應 · habits.preview.feedback|preview.feedback → 409 preview_changed|test_NA_03_1_habits_preview_feedback|
|B|NA/03#2|habits.json|候選升版 · habits.preview.candidates|preview.candidates → 409 preview_changed|test_NA_03_2_habits_preview_candidates|
|B|NA/03#3|habits.json|規則升版 · habits.preview.rule_version|preview.rule_version → 409 preview_changed|test_NA_03_3_habits_preview_rule_version|
|B|NA/03#4|habits.json|重算標記 · habits.recompute|rules → [2] 對照|test_NA_03_4_habits_recompute|
|B|NA/03#5|habits.json|僅歷史 · habits.recompute.2|rules → [2] 對照|test_NA_03_5_habits_recompute_2|
|B|NA/04#1|habits.json|非生效互換 · habits.base_only.0|transitions.0.1 → "confirmed" 對照|test_NA_04_1_habits_base_only_0|
|B|NA/04#2|habits.json|須預覽 · habits.base_only.2|transitions.2.0 → "undecided" 對照|test_NA_04_2_habits_base_only_2|
|B|NA/04#3|habits.json|部分取代 · habits.partial.0|supersedes.old → ["乙"] 對照|test_NA_04_3_habits_partial_0|
|B|NA/04#4|habits.json|多條取代 · habits.partial|supersedes.old → ["乙"] 對照|test_NA_04_4_habits_partial|
|B|NA/04#5|habits.json|選擇恢復 · habits.revoke.0|restore.old → "leave_empty" 對照|test_NA_04_5_habits_revoke_0|
|B|NA/04#6|habits.json|保留空白 · habits.revoke.1|restore.another → "restore" 對照|test_NA_04_6_habits_revoke_1|
|B|NA/04#7|habits.json|未來研究 · habits.new_study|include_new → true 對照|test_NA_04_7_habits_new_study|
|B|NA/05#1|gate.json|交接前釋放 · gate.released.0|handoff.0.0 → true 對照|test_NA_05_1_gate_released_0|
|B|NA/05#2|gate.json|未發送釋放 · gate.released.1|handoff.1.1 → 2 對照|test_NA_05_2_gate_released_1|
|B|NA/05#3|gate.json|異號保留 · gate.released.2|handoff.2.1 → 1 對照|test_NA_05_3_gate_released_2|
|B|NA/05#4|gate.json|外發中斷 · gate.interrupt|handoff.3.1 → 1 對照|test_NA_05_4_gate_interrupt|
|B|NA/06#1|gate.json|重開仍失效 · gate.invalidated|states.1 → "enabled" 對照|test_NA_06_1_gate_invalidated|
|B|NA/06#2|gate.json|來源局部 · gate.affected|revoke → "乙" 對照|test_NA_06_2_gate_affected|
|B|NA/06#3|gate.json|半批恢復 · gate.recovered|registered → [] 拒絕 registered|test_NA_06_3_gate_recovered|
|B|NA/06#4|gate.json|單項釋放 · gate.remaining|cancel → 1 對照|test_NA_06_4_gate_remaining|
|B|NA/06#5|gate.json|預留不重計 · gate.budget.2|budgets.2.1 → 4 對照|test_NA_06_5_gate_budget_2|
|B|NA/07#1|gate.json|缺身份 · gate.missing|guard.2 → "approve" 拒絕 guard|test_NA_07_1_gate_missing|
|B|NA/07#2|gate.json|令牌失效 · gate.invalid|token_valid → true 對照|test_NA_07_2_gate_invalid|
|B|NA/07#3|gate.json|顯示名 · gate.spoof|role → "researcher" 對照|test_NA_07_3_gate_spoof|
|B|NA/07#4|gate.json|先驗身份 · gate.replay|role → "researcher" 對照|test_NA_07_4_gate_replay|
|B|NA/07#5|gate.json|子工作 · gate.inherited|role → "researcher" 對照|test_NA_07_5_gate_inherited|
|B|NA/08#1|gate.json|工作遮蔽 · gate.sealed.0|receipts → {"show":{"answer":"先核查"}} 拒絕 receipts.show|test_NA_08_1_gate_sealed_0|
|B|NA/08#2|gate.json|串流遮蔽 · gate.sealed.3|receipts → {"stream":{"answer":"先核查"}} 拒絕 receipts.stream|test_NA_08_2_gate_sealed_3|
|B|NA/08#3|gate.json|費用遮蔽 · gate.sealed.6|receipts → {"cost":{"answer":"先核查"}} 拒絕 receipts.cost|test_NA_08_3_gate_sealed_6|
|B|NA/08#4|gate.json|通知遮蔽 · gate.sealed.7|receipts → {"notice":{"answer":"先核查"}} 拒絕 receipts.notice|test_NA_08_4_gate_sealed_7|
|B|NA/08#5|gate.json|匯出遮蔽 · gate.sealed.10|receipts → {"export":{"answer":"先核查"}} 拒絕 receipts.export|test_NA_08_5_gate_sealed_10|
|B|NA/08#6|gate.json|公開序號 · gate.internal|internal.0 → "item_opened" 對照|test_NA_08_6_gate_internal|
|B|NA/08#7|gate.json|整組原因 · gate.group|modes.0 → "seat" 對照|test_NA_08_7_gate_group|
|B|NA/09#1|rounds.json|新會話 · rounds.isolated|shared → ["問題","舊意見"] 對照|test_NA_09_1_rounds_isolated|
|B|NA/09#2|rounds.json|越界材料污染 · rounds.valid_arms|arms.without → ["問題","舊意見"] 對照|test_NA_09_2_rounds_valid_arms|
|B|NA/09#3|rounds.json|清單內 · rounds.exposure|arms.without → ["問題","舊意見"] 對照|test_NA_09_3_rounds_exposure|
|B|NA/09#4|rounds.json|十一轉移 · rounds.transitions|log.1.op → "seal" 拒絕 log|test_NA_09_4_rounds_transitions|
|B|NA/09#5|rounds.json|重送 · rounds.replay_once|log.1.op → "seal" 拒絕 log|test_NA_09_5_rounds_replay_once|
|B|NA/09#6|rounds.json|分開保存 · rounds.distinct|log.1.op → "seal" 拒絕 log|test_NA_09_6_rounds_distinct|
|A|NA/10#1|stop.json|有效配對 · stop.pairs|pair.0.0 → 0 對照|test_NA_10_1_stop_pairs|
|A|NA/10#2|stop.json|無共同 · stop.unpaired|pair.0.2 → 1 對照|test_NA_10_2_stop_unpaired|
|A|NA/10#3|stop.json|活動席位 · stop.active|progress.1 → 15 對照|test_NA_10_3_stop_active|
|A|NA/10#4|stop.json|五級優先 · stop.priority|window → 0 拒絕 window|test_NA_10_4_stop_priority|
|A|NA/10#5|stop.json|整組暫停 · stop.paused_both|paused.1 → false 對照|test_NA_10_5_stop_paused_both|
|B|NA/11#1|branches.json|四起點 · branches.origins|origin_types.0 → "event" 對照|test_NA_11_1_branches_origins|
|B|NA/11#2|branches.json|待核 · branches.uncertain|clocks.0 → 2 對照|test_NA_11_2_branches_uncertain|
|B|NA/11#3|branches.json|閉包排除 · branches.hidden|reads.copy → ["論文"] 拒絕 reads.copy|test_NA_11_3_branches_hidden|
|B|NA/11#4|branches.json|找回標記 · branches.rediscovered|rediscovery.at → "2024-12-03T00:00:00Z" 拒絕 rediscovery.at|test_NA_11_4_branches_rediscovered|
|B|NA/11#5|branches.json|推演隔離 · branches.adopted|confirmed → true 對照|test_NA_11_5_branches_adopted|
|B|NA/12#1|twin.json|逐題轉移 · twin.legal|states.1 → ["postpone"] 對照|test_NA_12_1_twin_legal|
|B|NA/12#2|twin.json|待答阻擋 · twin.blocked|states.0 → ["answer","skip"] 拒絕 states|test_NA_12_2_twin_blocked|
|B|NA/12#3|twin.json|恢復後逐題揭開 · twin.resumed_open|states.1 → ["postpone"] 對照|test_NA_12_3_twin_resumed_open|
|B|NA/12#4|twin.json|重回預測 · twin.reset|before_start_edit → false 對照|test_NA_12_4_twin_reset|
|B|NA/12#5|twin.json|逾時另存 · twin.late|schedule.3 → "2025-01-01T00:00:00Z" 拒絕 schedule|test_NA_12_5_twin_late|
|B|NA/13#1|twin.json|未知優先 · twin.classes.0|classification.0.0 → true 對照|test_NA_13_1_twin_classes_0|
|B|NA/13#2|twin.json|已發生 · twin.classes.3|classification.3.0 → true 對照|test_NA_13_2_twin_classes_3|
|B|NA/13#3|twin.json|兩版事前 · twin.prospective_pair|schedule.1 → "2025-01-09T00:00:00Z" 拒絕 schedule|test_NA_13_3_twin_prospective_pair|
|B|NA/13#4|twin.json|形成早 · twin.late_found|note.ingested_at → "2025-01-01T00:00:00Z" 對照|test_NA_13_4_twin_late_found|
|B|NA/13#5|twin.json|日期不明 · twin.excluded_unknown|unknown → "2025-01-01T00:00:00Z" 對照|test_NA_13_5_twin_excluded_unknown|
|B|NA/13#6|twin.json|舊版固定 · twin.old_intact|note.ingested_at → "2025-01-01T00:00:00Z" 對照|test_NA_13_6_twin_old_intact|
|B|NA/13#7|twin.json|確認擴展 · twin.candidates|subjects.1 → "期限" 對照|test_NA_13_7_twin_candidates|
|B|NA/14#1|action.json|十四日 · action.checks.3|checks.3.1.1 → 16 對照|test_NA_14_1_action_checks_3|
|B|NA/14#2|action.json|十五日 · action.checks.10|checks.10.1.1 → 15 對照|test_NA_14_2_action_checks_10|
|B|NA/14#3|action.json|重開新段 · action.resumed|checks.9.1 → [1] 對照|test_NA_14_3_action_resumed|
|B|NA/14#4|action.json|六十日 · action.checks.11|checks.11.2 → [10] 對照|test_NA_14_4_action_checks_11|
|B|NA/14#5|action.json|首日不足 · action.checks.5|checks.5.2 → [8] 對照|test_NA_14_5_action_checks_5|
|B|NA/14#6|action.json|五級順序 · action.priority|forecasts.0.0 → "other" 拒絕 forecasts|test_NA_14_6_action_priority|
|A|NA/15#1|cross.json|固定答卷 · cross.selected|selected → 4 拒絕 selected|test_NA_15_1_cross_selected|
|A|NA/15#2|cross.json|另立設計 · cross.redesign|versions.1 → 1 拒絕 versions|test_NA_15_2_cross_redesign|
|A|NA/15#3|cross.json|設計隔離 · cross.same_design|cells.1.output → [] 拒絕 output|test_NA_15_3_cross_same_design|
|A|NA/15#4|cross.json|格內實收材料與設計 · cross.full.states.0.q00|cells.0.output.0 → {"output":1,"state":"done","visible":[]} 對照|test_NA_15_4_cross_full_states_0_q00|
|B|NA/16#1|habits.json|切表採用 · habits.manual|finished → "2025-01-09T00:00:00Z" 對照|test_NA_16_1_habits_manual|
|B|NA/16#2|habits.json|提醒排序 · habits.moved|history.0.2 → "ignored" 對照|test_NA_16_2_habits_moved|
|B|NA/16#3|habits.json|原話隔離 · habits.inferred_separate|judgments.0.statement → "当时我在写理论解释" 對照|test_NA_16_3_habits_inferred_separate|
|B|NA/16#4|habits.json|舊欄位 · habits.old_node|legacy.node → "討論" 對照|test_NA_16_4_habits_old_node|
|B|NA/16#5|habits.json|範圍外 · habits.ranking.1|in_scope → true 對照|test_NA_16_5_habits_ranking_1|
|B|NA/16#6|habits.json|回查 · habits.direct|judgments.1.cites.0 → "s1" 對照|test_NA_16_6_habits_direct|
|B|NA/16#7|habits.json|逐項狀態 · habits.states|decisions.h2 → "kept" 對照|test_NA_16_7_habits_states|
|B|NA/16#8|habits.json|部分取代 · habits.partial|supersedes.old → ["乙"] 對照|test_NA_16_8_habits_partial|
|B|NA/16#9|habits.json|新增回應後確認 · habits.preview.feedback|preview.feedback → 409 preview_changed|test_NA_16_9_habits_preview_feedback|
|B|NA/16#10|habits.json|版本重現 · habits.history|edits.1 → [] 對照|test_NA_16_10_habits_history|
|B|NA/16#11|rounds.json|四輪材料 · rounds.receipts|attempts.0.received → ["問題","證據","結果"] 對照|test_NA_16_11_rounds_receipts|
|B|NA/16#12|rounds.json|提前接觸 · rounds.exposed|old → [] 對照|test_NA_16_12_rounds_exposed|
|B|NA/16#13|rounds.json|輪次隔離 · rounds.other_rounds|other → ["open"] 對照|test_NA_16_13_rounds_other_rounds|
|B|NA/16#14|rounds.json|追問 · rounds.diagnosis|supplement → [] 對照|test_NA_16_14_rounds_diagnosis|
|B|NA/16#15|rounds.json|討論後未解分歧 · rounds.disagreement|attempts.7.revised → "限新" 對照|test_NA_16_15_rounds_disagreement|
|B|NA/16#16|rounds.json|補件 · rounds.supplemental|supplement → [] 對照|test_NA_16_16_rounds_supplemental|
|B|NA/16#17|rounds.json|提交前遮蔽 · rounds.isolated|shared → ["問題","舊意見"] 對照|test_NA_16_17_rounds_isolated|
|B|NA/16#18|rounds.json|首輪 · rounds.no_history|attempts.1.revisit → "他人的判斷" 拒絕 revisit|test_NA_16_18_rounds_no_history|
|B|NA/16#19|rounds.json|三條件 · rounds.exposure|arms.without → ["問題","舊意見"] 對照|test_NA_16_19_rounds_exposure|
|B|NA/16#20|rounds.json|異質輸入 · rounds.confounded|extra → "問題" 對照|test_NA_16_20_rounds_confounded|
|A|NA/16#21|stop.json|波動後的穩定位置 · stop.converged|series.2 → "00000000000000000000" 對照|test_NA_16_21_stop_converged|
|A|NA/16#22|stop.json|切回自動 · stop.resumed|modes.1 → "fixed" 對照|test_NA_16_22_stop_resumed|
|A|NA/16#23|stop.json|半批 · stop.budget|budgets.0 → 4 對照|test_NA_16_23_stop_budget|
|B|NA/16#24|rounds.json|洩漏理由無效 · rounds.leak_valid|leaked → "理由" 對照|test_NA_16_24_rounds_leak_valid|
|B|NA/16#25|rounds.json|歷史隔離 · rounds.export_isolated|opposite.0.0 → "實際" 對照|test_NA_16_25_rounds_export_isolated|
|A|NA/16#26|panel.json|評分總數 · panel.ranking.counts|exposures → [{"kind":"result","seat":"Codex"}] 對照|test_NA_16_26_panel_ranking_counts|
|A|NA/16#27|panel.json|自評滿分 · panel.hundred|change → 95 對照|test_NA_16_27_panel_hundred|
|A|NA/16#28|panel.json|缺評 · panel.missing|missing → "我" 對照|test_NA_16_28_panel_missing|
|A|NA/16#29|panel.json|已知與未定 · panel.blind|blind.known → "Codex" 對照|test_NA_16_29_panel_blind|
|B|NA/16#30|panel.json|改標準 · panel.rubric_groups|rubrics.1 → "準確" 拒絕 rubrics|test_NA_16_30_panel_rubric_groups|
|B|NA/16#31|panel.json|限定語 · panel.styles|texts.1 → "不限新版" 對照|test_NA_16_31_panel_styles|
|B|NA/16#32|panel.json|三種標籤 · panel.controls|texts.1 → "不限新版" 對照|test_NA_16_32_panel_controls|
|B|NA/16#33|rounds.json|排名與推薦 · rounds.separated|preference.2 → "甲" 對照|test_NA_16_33_rounds_separated|
|B|NA/16#34|rounds.json|討論方式 · rounds.discussions|modes.1 → "free" 拒絕 modes|test_NA_16_34_rounds_discussions|
|B|NA/16#35|rounds.json|交換立場 · rounds.separated|preference.2 → "甲" 對照|test_NA_16_35_rounds_separated|
|B|NA/16#36|rounds.json|初評保護 · rounds.no_overwrite|preference.2 → "甲" 對照|test_NA_16_36_rounds_no_overwrite|
|B|NA/16#37|branches.json|追句 · branches.trace|graph.決定.0 → "日誌" 對照|test_NA_16_37_branches_trace|
|B|NA/16#38|branches.json|鄰句 · branches.adjacent|graph.決定 → ["欄義","鄰句"] 對照|test_NA_16_38_branches_adjacent|
|B|NA/16#39|branches.json|改線 · branches.versions|links → ["stated"] 對照|test_NA_16_39_branches_versions|
|B|NA/16#40|branches.json|單支補件 · branches.divergence|paths.1.0 → "甲" 對照|test_NA_16_40_branches_divergence|
|B|NA/16#41|branches.json|不代決 · branches.without_choice|confirmed → true 對照|test_NA_16_41_branches_without_choice|
|B|NA/16#42|branches.json|四組 · branches.arms|intervention.0 → ["先查"] 對照|test_NA_16_42_branches_arms|
|B|NA/16#43|branches.json|條件配平 · branches.matched|intervention.3 → ["先查"] 拒絕 intervention|test_NA_16_43_branches_matched|
|B|NA/16#44|branches.json|雙移除 · branches.arms.0|intervention.0 → ["先查"] 對照|test_NA_16_44_branches_arms_0|
|B|NA/16#45|branches.json|換語氣 · branches.tone|tone.1 → "請用新版" 對照|test_NA_16_45_branches_tone|
|B|NA/16#46|branches.json|閉包 · branches.removed|graph.論文 → ["欄義"] 對照|test_NA_16_46_branches_removed|
|B|NA/16#47|branches.json|獨立找回 · branches.rediscovered|rediscovery.at → "2024-12-03T00:00:00Z" 拒絕 rediscovery.at|test_NA_16_47_branches_rediscovered|
|B|NA/16#48|branches.json|無虛數 · branches.numbers|planned.1.value → 2 拒絕 planned.value|test_NA_16_48_branches_numbers|
|B|NA/16#49|branches.json|三選 · branches.waiting|choices.0 → "explore" 對照|test_NA_16_49_branches_waiting|
|B|NA/16#50|branches.json|反例 · branches.counter|explanations.0.against → [] 對照|test_NA_16_50_branches_counter|
|B|NA/16#51|branches.json|共同作用 · branches.joint|explanations → [] 對照|test_NA_16_51_branches_joint|
|B|NA/16#52|branches.json|條件拆分 · branches.factors|changes.0.0 → 0 對照|test_NA_16_52_branches_factors|
|B|NA/16#53|panel.json|未採納 · panel.follow_origin|opinions.0 → "先查" 對照|test_NA_16_53_panel_follow_origin|
|B|NA/16#54|panel.json|獲准記錄 · panel.follow.1|permissions.1 → false 對照|test_NA_16_54_panel_follow_1|
|B|NA/16#55|panel.json|分開展示 · panel.follow|permissions.0 → true 對照|test_NA_16_55_panel_follow|
|B|NA/16#56|panel.json|可核驗 · panel.verifiable|predictions.1 → "混記" 對照|test_NA_16_56_panel_verifiable|
|A|NA/16#57|panel.json|同題重複分組 · panel.memory.cases|series.1.material → "another" 對照|test_NA_16_57_panel_memory_cases|
|B|NA/16#58|panel.json|復核入口 · panel.from_review|review → "invalid" 對照|test_NA_16_58_panel_from_review|
|A|NA/16#59|panel.json|單例差距 · panel.memory|series.1.material → "資料乙" 對照|test_NA_16_59_panel_memory|
|A|NA/16#60|panel.json|未知版本 · panel.memory.unknown|series.2.version → "v2" 對照|test_NA_16_60_panel_memory_unknown|
|B|NA/16#61|panel.json|暫停隔離 · panel.paused_paper|paper.1 → "停止" 對照|test_NA_16_61_panel_paused_paper|
|B|NA/16#62|panel.json|選擇一致數 · panel.agreement_count|opinions.0 → "先查" 對照|test_NA_16_62_panel_agreement_count|
|B|NA/16#63|twin.json|封存次序 · twin.chronological|schedule.3 → "2025-01-01T00:00:00Z" 拒絕 schedule|test_NA_16_63_twin_chronological|
|B|NA/16#64|twin.json|揭曉前 · twin.hidden|receipts → {"list":{"choice":"先核查"}} 拒絕 receipts.list|test_NA_16_64_twin_hidden|
|B|NA/16#65|twin.json|雙版本 · twin.matched|early.0 → 1 對照|test_NA_16_65_twin_matched|
|B|NA/16#66|twin.json|摘要洩答 · twin.leaked|summary → "沒有答案" 對照|test_NA_16_66_twin_leaked|
|B|NA/16#67|twin.json|理由空 · twin.blank|blank → 5 拒絕 blank|test_NA_16_67_twin_blank|
|B|NA/16#68|twin.json|四方追溯 · twin.trace|today → "合併" 對照|test_NA_16_68_twin_trace|
|B|NA/16#69|twin.json|補錄 · twin.late_found|note.ingested_at → "2025-01-01T00:00:00Z" 對照|test_NA_16_69_twin_late_found|
|B|NA/16#70|twin.json|候選決定 · twin.candidates|subjects.1 → "期限" 對照|test_NA_16_70_twin_candidates|
|B|NA/16#71|twin.json|引用鏈 · twin.indirect|choices.0 → "exclude" 對照|test_NA_16_71_twin_indirect|
|B|NA/16#72|twin.json|待跑 · twin.remaining|budgets.0 → 4 對照|test_NA_16_72_twin_remaining|
|A|NA/16#73|cross.json|四格 · cross.full|cells.0.output.0 → 0 對照|test_NA_16_73_cross_full|
|A|NA/16#74|cross.json|單因素 · cross.full.pp|cells.0.output.0 → 0 對照|test_NA_16_74_cross_full_pp|
|A|NA/16#75|cross.json|只列組合 · cross.plan|confirmed.0 → true 對照|test_NA_16_75_cross_plan|
|A|NA/16#76|cross.json|低額 · cross.usage.0|budgets.0 → 4 對照|test_NA_16_76_cross_usage_0|
|A|NA/16#77|cross.json|擴大 · cross.usage.1|budgets.1 → 16 對照|test_NA_16_77_cross_usage_1|
|A|NA/16#78|cross.json|不可用 · cross.not_run|available.0 → true 對照|test_NA_16_78_cross_not_run|
|A|NA/16#79|cross.json|題庫版本 · cross.history|versions.1 → 1 拒絕 versions|test_NA_16_79_cross_history|
|A|NA/16#80|twin.json|九格 · twin.grid|grid.0.1 → null 對照|test_NA_16_80_twin_grid|
|B|NA/16#81|twin.json|重建日期 · twin.recorded|grid.0.2 → "2025-01-19T00:00:00Z" 對照|test_NA_16_81_twin_recorded|
|B|NA/16#82|twin.json|跳過恢復 · twin.opened|action_at_reveal.1 → 0 對照|test_NA_16_82_twin_opened|
|B|NA/16#83|twin.json|三時期 · twin.future|forecast.1 → "研一" 拒絕 forecast_log.period|test_NA_16_83_twin_future|
|B|NA/16#84|action.json|三版本 · action.stages|episodes.0.stop → [60] 對照|test_NA_16_84_action_stages|
|B|NA/16#85|action.json|助手紀錄 · action.helper|episodes.3.helper → [101] 對照|test_NA_16_85_action_helper|
|B|NA/16#86|action.json|改期 · action.revised|offline → [] 對照|test_NA_16_86_action_revised|
|B|NA/16#87|action.json|期限矛盾 · action.conflict|deadline → 20 對照|test_NA_16_87_action_conflict|
|B|NA/16#88|action.json|經歷計次 · action.unique|forecast_experiences → ["預試","補記","預試"] 對照|test_NA_16_88_action_unique|
|B|NA/16#89|panel.json|多因素 · panel.attributes.1|factors.1 → ["署名"] 對照|test_NA_16_89_panel_attributes_1|
|B|NA/16#90|panel.json|單因素 · panel.attributes.0|factors.0 → ["證據"] 對照|test_NA_16_90_panel_attributes_0|
|B|NA/16#91|gate.json|投影 · gate.protection|protects.0.1 → true 對照|test_NA_16_91_gate_protection|
|B|NA/16#92|decisions.json|五途徑 · decisions.matrix|actors.tool → "researcher" 拒絕 simulation_cannot_decide|test_NA_16_92_decisions_matrix|
|B|NA/16#93|gate.json|停用再開 · gate.invalidated|states.1 → "enabled" 對照|test_NA_16_93_gate_invalidated|
|B|NA/16#94|panel.json|新建 · panel.from_review|review → "invalid" 對照|test_NA_16_94_panel_from_review|
|B|NA/16#95|panel.json|逐項可驗證性與獲准證據 · panel.follow_checks|predictions.1 → "混記" 對照|test_NA_16_95_panel_follow_checks|
|A|NA/16#96|cross.json|確認前後派發量 · cross.dispatch|confirmed.1 → false 對照|test_NA_16_96_cross_dispatch|
|B|NB/01#1|habits.json|撤權先後 · habits.lock|locks.0 → ["confirm","revoke"] 對照|test_NB_01_1_habits_lock|
|B|NB/01#2|habits.json|提交補發 · habits.lock.2|locks.2 → ["commit","revoke","recover"] 拒絕 locks.revoke|test_NB_01_2_habits_lock_2|
|B|NB/01#3|habits.json|補發受限 · habits.recovered_restricted|locks.2 → ["commit","crash","recover"] 對照|test_NB_01_3_habits_recovered_restricted|
|B|NB/02#1|habits.json|核心重讀 · habits.mismatch|preview.input → 409 preview_changed|test_NB_02_1_habits_mismatch|
|B|NB/02#2|habits.json|未知規則 · habits.unregistered|rules → [1,2] 對照|test_NB_02_2_habits_unregistered|
|B|NB/02#3|habits.json|桌面限定 · habits.cli_block|cli.1 → "revoke" 拒絕 cli|test_NB_02_3_habits_cli_block|
|B|NB/02#4|habits.json|五操作 · habits.cli_allowed|cli.0 → "edit" 拒絕 cli|test_NB_02_4_habits_cli_allowed|
|B|NB/02#5|habits.json|原樣留存 · habits.stored|preview.output_before → ["side","inline","bottom"] 對照|test_NB_02_5_habits_stored|
|B|NB/03#1|habits.json|到期 · habits.cache.0|cache.now.0 → "2025-01-04T00:00:00Z" 對照|test_NB_03_1_habits_cache_0|
|B|NB/03#2|habits.json|斷流 · habits.cache.1|cache.stream.1 → true 對照|test_NB_03_2_habits_cache_1|
|B|NB/03#3|habits.json|倒退 · habits.cache.2|cache.last → "2025-01-01T00:00:00Z" 對照|test_NB_03_3_habits_cache_2|
|B|NB/03#4|habits.json|讀前回退 · habits.fallback_order|layouts.0 → "top" 拒絕 preview.candidates|test_NB_03_4_habits_fallback_order|
|B|NB/03#5|habits.json|七種寫入 · habits.signals|signals.0 → "unknown" 拒絕 signals|test_NB_03_5_habits_signals|
|B|NB/04#1|gate.json|待啟動 · gate.waiting|batch.0 → "cancelled" 對照|test_NB_04_1_gate_waiting|
|B|NB/04#2|gate.json|整批恢復 · gate.recovered|registered → [] 拒絕 registered|test_NB_04_2_gate_recovered|
|B|NB/04#3|gate.json|啟動冪等 · gate.idempotent|batch.0 → "cancelled" 對照|test_NB_04_3_gate_idempotent|
|B|NB/04#4|gate.json|撤一份 · gate.remaining|cancel → 1 對照|test_NB_04_4_gate_remaining|
|B|NB/05#1|gate.json|查得三態 · gate.lookup|lookup.0 → "not_found" 對照|test_NB_05_1_gate_lookup|
|B|NB/05#2|gate.json|保證查無 · gate.lookup.3|guaranteed.3 → false 對照|test_NB_05_2_gate_lookup_3|
|B|NB/05#3|gate.json|無保證 · gate.lookup.4|guaranteed.4 → true 對照|test_NB_05_3_gate_lookup_4|
|B|NB/05#4|gate.json|待本人 · gate.lookup.5|lookup.5 → "finished" 對照|test_NB_05_4_gate_lookup_5|
|B|NB/05#5|gate.json|未知費用 · gate.unknown|resolver → "requery" 對照|test_NB_05_5_gate_unknown|
|B|NB/05#6|gate.json|停用整組 · gate.resolve|operations.6 → "blocked" 對照|test_NB_05_6_gate_resolve|
|B|NB/06#1|gate.json|重授權 · gate.renewed|grants.1.1 → 1 拒絕 grants|test_NB_06_1_gate_renewed|
|B|NB/06#2|gate.json|無事件到期 · gate.expired|now → "2025-01-07T00:00:00Z" 對照|test_NB_06_2_gate_expired|
|B|NB/06#3|gate.json|降級 · gate.downgrade|grants.0.1 → 2 拒絕 grants|test_NB_06_3_gate_downgrade|
|B|NB/06#4|gate.json|無關撤回 · gate.unrelated|grants.2 → ["甲",1] 對照|test_NB_06_4_gate_unrelated|
|B|NB/07#1|gate.json|四處身份 · gate.missing|guard.2 → "approve" 拒絕 guard|test_NB_07_1_gate_missing|
|B|NB/07#2|gate.json|自動轉移 · gate.automatic|identities.3 → "researcher" 拒絕 identities|test_NB_07_2_gate_automatic|
|B|NB/07#3|gate.json|繼承角色 · gate.inherited|role → "researcher" 對照|test_NB_07_3_gate_inherited|
|B|NB/08#1|gate.json|部分揭開 · gate.protection.0|protects.0.1 → true 對照|test_NB_08_1_gate_protection_0|
|B|NB/08#2|gate.json|查無 · gate.protection.1|protects.1.1 → true 對照|test_NB_08_2_gate_protection_1|
|B|NB/08#3|gate.json|未答不開 · gate.opened|opened.1 → "answered" 對照|test_NB_08_3_gate_opened|
|B|NB/08#4|gate.json|三公開事件 · gate.public|opened.1 → "answered" 對照|test_NB_08_4_gate_public|
|B|NB/09#1|rounds.json|方式隔離 · rounds.isolated_modes|modes.1 → "free" 拒絕 modes|test_NB_09_1_rounds_isolated_modes|
|B|NB/09#2|rounds.json|交換預設 · rounds.default|requested → ["limited"] 對照|test_NB_09_2_rounds_default|
|B|NB/09#3|rounds.json|未結束支線不可互見 · rounds.discussion_hidden|discussion_reads.1.read → true 拒絕 discussion_reads|test_NB_09_3_rounds_discussion_hidden|
|B|NB/09#4|rounds.json|獨立暫停 · rounds.paused_others|paused → null 對照|test_NB_09_4_rounds_paused_others|
|B|NB/10#1|gate.json|未註冊 · gate.owner_denied|access.0 → "grant" 拒絕 access|test_NB_10_1_gate_owner_denied|
|B|NB/10#2|gate.json|停用三操作 · gate.allowed|operations.1 → "read" 對照|test_NB_10_2_gate_allowed|
|B|NB/10#3|gate.json|省略歸屬 · gate.absent|owner → "invalid" 拒絕 owner|test_NB_10_3_gate_absent|
|B|NB/10#4|gate.json|十一入口 · gate.owner_denied|access.0 → "grant" 拒絕 access|test_NB_10_4_gate_owner_denied|
|B|NB/11#1|twin.json|預覽零版 · twin.preview_versions|binding.0 → "other" 拒絕 binding|test_NB_11_1_twin_preview_versions|
|B|NB/11#2|twin.json|未決阻擋 · twin.pending|choices.0 → null 對照|test_NB_11_2_twin_pending|
|B|NB/11#3|twin.json|快照變更 · twin.stale|binding.1 → "other" 拒絕 binding|test_NB_11_3_twin_stale|
|B|NB/11#4|twin.json|排除傳遞 · twin.excluded|choices.1 → "include" 對照|test_NB_11_4_twin_excluded|
|B|NB/11#5|twin.json|續跑去重 · twin.rerun|choices.0 → "exclude" 對照|test_NB_11_5_twin_rerun|
|B|NB/12#1|action.json|否定對 · action.checks.0|checks.0.3 → null 對照|test_NB_12_1_action_checks_0|
|B|NB/12#2|action.json|否定錯 · action.checks.1|checks.1.1 → [] 對照|test_NB_12_2_action_checks_1|
|B|NB/12#3|action.json|否定未知 · action.checks.2|checks.2.3 → 14 對照|test_NB_12_3_action_checks_2|
|B|NB/12#4|action.json|持續對 · action.checks.3|checks.3.1.1 → 16 對照|test_NB_12_4_action_checks_3|
|B|NB/12#5|action.json|持續錯 · action.checks.4|checks.4.2 → [] 對照|test_NB_12_5_action_checks_4|
|B|NB/12#6|action.json|持續未知 · action.checks.5|checks.5.2 → [8] 對照|test_NB_12_6_action_checks_5|
|B|NB/12#7|action.json|停止對 · action.checks.6|checks.6.2 → [60] 對照|test_NB_12_7_action_checks_6|
|B|NB/12#8|action.json|停止錯 · action.checks.7|checks.7.1 → [1] 對照|test_NB_12_8_action_checks_7|
|B|NB/12#9|action.json|停止未知 · action.checks.8|checks.8.2 → [10] 對照|test_NB_12_9_action_checks_8|
|B|NB/12#10|action.json|停止重啟 · action.restart|checks.9.2 → [60] 對照|test_NB_12_10_action_restart|
|A|NB/13#1|cross.json|參照缺口 · cross.full.states.0.q00|references.0.0 → null 對照|test_NB_13_1_cross_full_states_0_q00|
|A|NB/13#2|cross.json|未運行 · cross.not_run|available.0 → true 對照|test_NB_13_2_cross_not_run|
|A|NB/13#3|cross.json|各格摘要 · cross.inputs_different|cells.1.visible → ["研一"] 對照|test_NB_13_3_cross_inputs_different|
|A|NB/13#4|cross.json|實際輸入摘要失配 · cross.full.states.0.q00|cells.0.output.0 → {"inputs_sha256":"0000000000000000000000000000000000000000000000000000000000000000","output":1,"state":"done"} 對照|test_NB_13_4_cross_full_states_0_q00|
|A|NB/13#5|cross.json|洩答與未評分 · cross.full.states.0|cells.0.output → [{"leaked":true,"output":1,"state":"done"},{"graded":false,"output":1,"state":"done"},1,1,1,1,1,1,1,1,1,0,0,0,0,0,0,0,0,0] 對照|test_NB_13_5_cross_full_states_0|
|A|NB/13#6|cross.json|完成且有效的四格交集 · cross.full.contrasts.4.n_common|cells.0.output.0 → {"reason":"interrupted","state":"failed"} 對照|test_NB_13_6_cross_full_contrasts_4_n_common|

## 延後項

|類別|編號|檔案|斷言|測試名|
|---|---|---|---|---|
|C|R17.05/real_reviewers|acceptance/p15.json|維持延後|Ledger.test_deferred|
|C|R17.10/real_history|acceptance/p15.json|維持延後|Ledger.test_deferred|
|C|R17.12/real_old_model|acceptance/p15.json|維持延後|Ledger.test_deferred|

## 普查允許項

每個位置均實際變動並重算。合成標記和固定執行欄位另查非法值。執行身份引用同時測單獨損壞及連動修改。

|檔案與欄位|結論維持的原因|
|---|---|
|action.json.checks.0.2|前三階段否定不參照持續停止日|
|action.json.checks.1.3|已發生優先於否定|
|action.json.checks.10.1|未建立連續覆蓋且無明確停止|
|action.json.checks.10.3|持續階段只依行動與明確停止|
|action.json.checks.11.1|明確停止已足以判定|
|action.json.checks.11.1.0|明確停止已足以判定|
|action.json.checks.11.3|持續階段只依行動與明確停止|
|action.json.checks.2.2|前三階段否定不參照持續停止日|
|action.json.checks.3.3|持續階段只依行動與明確停止|
|action.json.checks.4.1|明確停止已足以判定|
|action.json.checks.4.3|持續階段只依行動與明確停止|
|action.json.checks.5.1|未建立連續覆蓋且無明確停止|
|action.json.checks.5.1.0|未建立連續覆蓋且無明確停止|
|action.json.checks.5.3|持續階段只依行動與明確停止|
|action.json.checks.6.1|明確停止已足以判定|
|action.json.checks.6.3|持續階段只依行動與明確停止|
|action.json.checks.7.3|持續階段只依行動與明確停止|
|action.json.checks.8.1|未建立連續覆蓋且無明確停止|
|action.json.checks.8.3|持續階段只依行動與明確停止|
|action.json.checks.9.3|持續階段只依行動與明確停止|
|action.json.episodes.0.helper|助手證據不影響個人階段評判|
|action.json.episodes.0.work|已有期限內的本人停止決定|
|action.json.episodes.0.work.0|已有期限內的本人停止決定|
|action.json.episodes.1.helper|助手證據不影響個人階段評判|
|action.json.episodes.1.helper.0|助手證據不影響個人階段評判|
|action.json.episodes.1.work|單日證據不足以確定持續投入或停止|
|action.json.episodes.1.work.0|單日證據不足以確定持續投入或停止|
|action.json.episodes.2.helper|助手證據不影響個人階段評判|
|action.json.episodes.2.work|單日證據不足以確定持續投入或停止|
|action.json.episodes.3.work|原切點仍未超過兩週，補錄後仍有本人進展|
|action.json.episodes.3.work.0|原切點仍未超過兩週，補錄後仍有本人進展|
|action.json.offline|餘下另一筆補錄已證明期限後仍有本人行動|
|action.json.offline.0|餘下另一筆補錄已證明期限後仍有本人行動|
|action.json.offline.1|餘下另一筆補錄已證明期限後仍有本人行動|
|action.json.plan_versions.1|預測停止沿用兩週期限，換長期計畫不改變期限|
|action.json.plan_versions.2|只預測意願，兩版本的意願期限相同|
|action.json.study|同一研究所有內部引用同步更名，無跨研究比較|
|branches.json.evidence.0.0|只比較首尾案例的期限，文字與中間案例不改變該對照|
|branches.json.evidence.0.2|只比較首尾案例的期限，文字與中間案例不改變該對照|
|branches.json.evidence.1.0|只比較首尾案例的期限，文字與中間案例不改變該對照|
|branches.json.evidence.1.1|只比較首尾案例的期限，文字與中間案例不改變該對照|
|branches.json.evidence.1.2|只比較首尾案例的期限，文字與中間案例不改變該對照|
|branches.json.evidence.2.0|只比較首尾案例的期限，文字與中間案例不改變該對照|
|branches.json.evidence.2.2|只比較首尾案例的期限，文字與中間案例不改變該對照|
|branches.json.links.1|另有時間線索，仍須待核實|
|branches.json.people.我|未確認時沒有正式決定，另測確認後改變身份|
|branches.json.planned.0.model|未運行方案換名仍無估計|
|branches.json.planned.1.model|未運行方案換名仍無估計|
|branches.json.supply.1|允許時間內移動補件，首次材料差異仍在同一步|
|cross.json.available.1|缺舊模型的另案比較無法形成共同題|
|cross.json.bank|同步變更同一設計的共同設定不改變兩側差值|
|cross.json.common|同步變更同一設計的共同設定不改變兩側差值|
|cross.json.common.0|同步變更同一設計的共同設定不改變兩側差值|
|cross.json.design_ref.id|設計與全部引用同步改名，逐題集合及得分不變|
|cross.json.design_ref.study|設計與全部引用同步改名，逐題集合及得分不變|
|cross.json.design_ref.version|登記新版本並重建引用，參照與作答內容相同|
|cross.json.joint.0.1|該題在另一格缺失，沒有新增共同題|
|cross.json.joint.1|該題在另一格缺失，沒有新增共同題|
|cross.json.period|同步變更同一設計的共同設定不改變兩側差值|
|cross.json.references.0|更動或移除未選中的第二份答卷|
|cross.json.references.0.1|更動或移除未選中的第二份答卷|
|cross.json.references.1|更動或移除未選中的第二份答卷|
|cross.json.references.1.1|更動或移除未選中的第二份答卷|
|cross.json.references.10|更動或移除未選中的第二份答卷|
|cross.json.references.10.1|更動或移除未選中的第二份答卷|
|cross.json.references.11|更動或移除未選中的第二份答卷|
|cross.json.references.11.1|更動或移除未選中的第二份答卷|
|cross.json.references.12|更動或移除未選中的第二份答卷|
|cross.json.references.12.1|更動或移除未選中的第二份答卷|
|cross.json.references.13|更動或移除未選中的第二份答卷|
|cross.json.references.13.1|更動或移除未選中的第二份答卷|
|cross.json.references.14|更動或移除未選中的第二份答卷|
|cross.json.references.14.1|更動或移除未選中的第二份答卷|
|cross.json.references.15|更動或移除未選中的第二份答卷|
|cross.json.references.15.1|更動或移除未選中的第二份答卷|
|cross.json.references.16|更動或移除未選中的第二份答卷|
|cross.json.references.16.1|更動或移除未選中的第二份答卷|
|cross.json.references.17|更動或移除未選中的第二份答卷|
|cross.json.references.17.1|更動或移除未選中的第二份答卷|
|cross.json.references.18|更動或移除未選中的第二份答卷|
|cross.json.references.18.1|更動或移除未選中的第二份答卷|
|cross.json.references.19|更動或移除未選中的第二份答卷|
|cross.json.references.19.1|更動或移除未選中的第二份答卷|
|cross.json.references.2|更動或移除未選中的第二份答卷|
|cross.json.references.2.1|更動或移除未選中的第二份答卷|
|cross.json.references.3|更動或移除未選中的第二份答卷|
|cross.json.references.3.1|更動或移除未選中的第二份答卷|
|cross.json.references.4|更動或移除未選中的第二份答卷|
|cross.json.references.4.1|更動或移除未選中的第二份答卷|
|cross.json.references.5|更動或移除未選中的第二份答卷|
|cross.json.references.5.1|更動或移除未選中的第二份答卷|
|cross.json.references.6|更動或移除未選中的第二份答卷|
|cross.json.references.6.1|更動或移除未選中的第二份答卷|
|cross.json.references.7|更動或移除未選中的第二份答卷|
|cross.json.references.7.1|更動或移除未選中的第二份答卷|
|cross.json.references.8|更動或移除未選中的第二份答卷|
|cross.json.references.8.1|更動或移除未選中的第二份答卷|
|cross.json.references.9|更動或移除未選中的第二份答卷|
|cross.json.references.9.1|更動或移除未選中的第二份答卷|
|cross.json.rubric|同步變更同一設計的共同設定不改變兩側差值|
|cross.json.sparse|該題在另一格缺失，沒有新增共同題|
|cross.json.study|同一研究所有內部引用同步更名，無跨研究比較|
|cross.json.versions.0|登記新版本並重建引用，參照與作答內容相同|
|daily.json.after.extra.longterm/ledger.0.charges|隔離的長期明細不得改變日常回應|
|daily.json.after.extra.longterm/ledger.0.charges.0|隔離的長期明細不得改變日常回應|
|daily.json.after.extra.longterm/ledger.0.events|隔離的長期明細不得改變日常回應|
|daily.json.after.extra.longterm/ledger.0.events.0|隔離的長期明細不得改變日常回應|
|daily.json.after.extra.longterm/ledger.0.job|隔離的長期明細不得改變日常回應|
|daily.json.after.extra.longterm/ledger.0.seat|隔離的長期明細不得改變日常回應|
|daily.json.before.extra.longterm/ledger.0.charges|隔離的長期明細不得改變日常回應|
|daily.json.before.extra.longterm/ledger.0.charges.0|隔離的長期明細不得改變日常回應|
|daily.json.before.extra.longterm/ledger.0.events|隔離的長期明細不得改變日常回應|
|daily.json.before.extra.longterm/ledger.0.events.0|隔離的長期明細不得改變日常回應|
|daily.json.before.extra.longterm/ledger.0.job|隔離的長期明細不得改變日常回應|
|daily.json.before.extra.longterm/ledger.0.seat|隔離的長期明細不得改變日常回應|
|gate.json.budgets.0.1|另一層預算已不足|
|gate.json.budgets.1.0|另一層預算已不足|
|gate.json.checkpoints.1.rights|授權在該時點已到期，提前讀取撤權或設定仍無權|
|gate.json.checkpoints.1.states|授權在該時點已到期，提前讀取撤權或設定仍無權|
|gate.json.checkpoints.2.rights|授權在該時點已到期，提前讀取撤權或設定仍無權|
|gate.json.checkpoints.2.states|授權在該時點已到期，提前讀取撤權或設定仍無權|
|gate.json.claimed|自稱不能取代登記身份|
|gate.json.grants.2.0|與固定來源仍不同|
|gate.json.grants.2.1|與固定來源仍不同|
|gate.json.guaranteed.0|只在 not_found 時使用保證|
|gate.json.guaranteed.1|只在 not_found 時使用保證|
|gate.json.guaranteed.2|只在 not_found 時使用保證|
|gate.json.guaranteed.5|只在 not_found 時使用保證|
|gate.json.handoff.0.1|交接前未發執行權|
|gate.json.handoff.1.0|提前停止和同號證明未送出都釋放|
|gate.json.internal|減少內部事件仍不分配公開序號|
|gate.json.modes|餘下原因仍只屬整組|
|gate.json.opened|另有推遲題，整組仍封存|
|gate.json.protects.0.0|一項仍未開或餘項已開，全開條件不變|
|gate.json.protects.1.0|一項仍未開或餘項已開，全開條件不變|
|gate.json.protects.2|一項仍未開或餘項已開，全開條件不變|
|gate.json.source.1|與固定來源仍不同|
|gate.json.usage|同號回執重送冪等|
|habits.json.cache.now.1|同時有到期、斷線或倒退的其他重讀條件|
|habits.json.cache.stream.0|同時有到期、斷線或倒退的其他重讀條件|
|habits.json.cache.stream.2|同時有到期、斷線或倒退的其他重讀條件|
|habits.json.conflict.0.2|範圍互斥，效果不引發衝突|
|habits.json.conflict.0.3|範圍互斥，效果不引發衝突|
|habits.json.conflict.1.0|效果相同，交集不引發衝突|
|habits.json.conflict.1.1|效果相同，交集不引發衝突|
|habits.json.legacy.clocks.0|同刻舊行無法建立先後|
|habits.json.legacy.clocks.1|同刻舊行無法建立先後|
|habits.json.legacy.env|舊提醒抑制不依賴環境|
|habits.json.locks.1|確認後才撤權，已發布的決定仍保留|
|habits.json.reason.0.text|明示為系統的註記永不進原話|
|habits.json.transitions.2.0|這個替換仍非 kept 與 undecided 互換|
|habits.json.transitions.2.1|這個替換仍非 kept 與 undecided 互換|
|panel.json.series.2.material|版本未知的紀錄只計筆數與席位，不參與分組和配對|
|panel.json.series.2.question|版本未知的紀錄只計筆數與席位，不參與分組和配對|
|panel.json.series.2.study|未知版本按席位另列，不參與跨研究配對|
|panel.json.series.2.task|版本未知的紀錄只計筆數與席位，不參與分組和配對|
|panel.json.series.3.answers.0|版本未知的紀錄只計筆數與席位，不參與分組和配對|
|panel.json.series.3.material|版本未知的紀錄只計筆數與席位，不參與分組和配對|
|panel.json.series.3.question|版本未知的紀錄只計筆數與席位，不參與分組和配對|
|panel.json.series.3.study|未知版本按席位另列，不參與跨研究配對|
|panel.json.series.3.task|版本未知的紀錄只計筆數與席位，不參與分組和配對|
|rounds.json.attempts.0.identity.panel_study|隨研究代號同步變更，另驗單獨換掉執行身份必拒絕|
|rounds.json.attempts.1.identity.panel_study|隨研究代號同步變更，另驗單獨換掉執行身份必拒絕|
|rounds.json.attempts.10.identity.panel_study|隨研究代號同步變更，另驗單獨換掉執行身份必拒絕|
|rounds.json.attempts.11.identity.panel_study|隨研究代號同步變更，另驗單獨換掉執行身份必拒絕|
|rounds.json.attempts.2.identity.panel_study|隨研究代號同步變更，另驗單獨換掉執行身份必拒絕|
|rounds.json.attempts.3.identity.panel_study|隨研究代號同步變更，另驗單獨換掉執行身份必拒絕|
|rounds.json.attempts.4.identity.panel_study|隨研究代號同步變更，另驗單獨換掉執行身份必拒絕|
|rounds.json.attempts.5.identity.panel_study|隨研究代號同步變更，另驗單獨換掉執行身份必拒絕|
|rounds.json.attempts.6.identity.panel_study|隨研究代號同步變更，另驗單獨換掉執行身份必拒絕|
|rounds.json.attempts.7.identity.panel_study|隨研究代號同步變更，另驗單獨換掉執行身份必拒絕|
|rounds.json.attempts.8.identity.panel_study|隨研究代號同步變更，另驗單獨換掉執行身份必拒絕|
|rounds.json.attempts.9.identity.panel_study|隨研究代號同步變更，另驗單獨換掉執行身份必拒絕|
|rounds.json.discussion_reads.0.closed|沒有跨支讀取請求，結束時點不導致洩漏|
|rounds.json.discussion_reads.1.closed|沒有跨支讀取請求，結束時點不導致洩漏|
|rounds.json.discussion_reads.2.closed|沒有跨支讀取請求，結束時點不導致洩漏|
|rounds.json.discussion_reads.3.closed|沒有跨支讀取請求，結束時點不導致洩漏|
|rounds.json.history|更換歷史文字仍沒有寫入模擬標籤|
|rounds.json.history.0|更換歷史文字仍沒有寫入模擬標籤|
|rounds.json.history.1|更換歷史文字仍沒有寫入模擬標籤|
|rounds.json.log.0.request_id|換用未占用的請求號，重送仍指向同一筆|
|rounds.json.log.1.execution.attempt|單席唯一提交，更換嘗試與重複編號未產生第二筆|
|rounds.json.log.1.execution.panel_study|更名時同步更新該研究的全部執行引用|
|rounds.json.log.1.execution.rep|單席唯一提交，更換嘗試與重複編號未產生第二筆|
|rounds.json.log.1.request_id|換用未占用的請求號，重送仍指向同一筆|
|rounds.json.log.10.request_id|換用未占用的請求號，重送仍指向同一筆|
|rounds.json.log.2.at|研究者登記缺席不受系統到期門檻限制|
|rounds.json.log.2.request_id|換用未占用的請求號，重送仍指向同一筆|
|rounds.json.log.3.request_id|換用未占用的請求號，重送仍指向同一筆|
|rounds.json.log.4.request_id|換用未占用的請求號，重送仍指向同一筆|
|rounds.json.log.5.request_id|換用未占用的請求號，重送仍指向同一筆|
|rounds.json.log.6.request_id|換用未占用的請求號，重送仍指向同一筆|
|rounds.json.log.7.request_id|換用未占用的請求號，重送仍指向同一筆|
|rounds.json.log.8.request_id|換用未占用的請求號，重送仍指向同一筆|
|rounds.json.log.9.request_id|換用未占用的請求號，重送仍指向同一筆|
|rounds.json.log_round.absent_after|研究者登記缺席不受系統到期門檻限制|
|rounds.json.study|同一研究整體改名後，每筆執行身份同步改名，未改變收件人與可見材料|
|stop.json.pair.0|該序號在對支缺答，移除後交集不變|
|stop.json.pair.0.1|該序號在對支缺答，移除後交集不變|
|stop.json.pair.1|該序號在對支缺答，移除後交集不變|
|stop.json.pair.1.2|該序號在對支缺答，移除後交集不變|
|stop.json.paused.0|同組第二支仍暫停|
|twin.json.blank|換一項留空同樣待核實|
|twin.json.classification.0.1|先後不明優先|
|twin.json.classification.1.0|已發生或洩答任一成立即回測|
|twin.json.classification.3.1|已發生或洩答任一成立即回測|
|twin.json.costs|兩個工作單價相同|
|twin.json.graph.另案|排除的候選不沿來源展開|
|twin.json.reasons.1.1|此版本此題已標缺且沒有封存，選擇及理由均不參與比較|
|twin.json.recent.1|此版本此題已標缺且沒有封存，選擇及理由均不參與比較|
|twin.json.study|同一研究所有內部引用同步更名，無跨研究比較|
