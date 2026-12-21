# P15 合成判斷樣例

所有人名、答卷、權限、費用、時間與投影都是合成資料。資料用於固定預期與揭露錯誤。正式清單仍為 pending。沒有模型清單、P01 運行引用或派生綁定。

## 執行

在倉庫根目錄以 Python 3.9 或 3.12 執行。只需標準庫。建置測試另需本機 Go，無需供應者或網路。

```sh
p=examples/p15-judgment
python3 -I "$p/generate.py"
python3 -I "$p/check.py"
for script in "$p"/test_*.py; do python3 -I "$script" -v || exit 1; done
python3 -I "$p/acceptance/check.py"
```

- **A 現在可執行**。生成、獨立重算、數值、日常投影及反例。只有 generate.py 寫 expected.json。已有來源須先逐一符合合成配方，再寫入缺件或更新答案。用 --root 指向空目錄也能從頭產生。
- **B 核對器預期**。合成行為的計算與反例可執行。尚無相應核心或桌面結果。情境測試以同一組輸入先算通過，再在暫存副本加入 observed.json 的錯誤觀察值，重算並檢查非零退出與指名欄位。test_rules.py 另直接改來源及讀取投影。
- **C 驗收清單**。acceptance/check.py 單獨執行只查結構。--python 查本輪收集，--results 查四類執行紀錄。正式結果留給整合。測試用的四份合成報告與暫時 pass 只存在於暫存目錄。
- 0B 優先於 0A、0 與 1–8。0B.02、03 用於預覽和失效，04–08 用於交接與保護，09、10 用於討論與歸屬，11–13 用於補錄、持續及缺格。0.15、0A.16、0B.14 合併定位到下表的子項與細項。NA/16 的編號保留全部 96 個位置。

## 檔案與取值

根層 JSON 均為 synthetic=true。各情境檔是供函式測試的輸入，使用本地鍵和按序排列的欄位，並非運行封存、工作回執或既有事件日誌。下表所列時間採 UTC。金額以整數單位表示，比例以有理數或十進位求值，均值顯示兩位。無浮點文字比對。沒有 CSV。

|檔案|欄位、值與例子|
|---|---|
|habits.json|feedback 用 suggestion_id、seq、events_head 對應 shown 和 response，round_id 分研究與節點。events 是手動選用刺激，reason.origin 取 system 或 researcher。judgments 用 about、cites、effect 和 confirmed 分離時機與排序。decisions 的 h1–h3 分別取 confirmed、undecided、kept。edits 每列是當時有效節點。preview 含候選、上下文及版本。cache 存時刻與串流連通狀態。|
|panel.json|invited 為評分欄序，people 為資格，authors 為各案作者。scores 各列四個整數，change=100，missing 為去除的評審。blind 記三種異常。series 以 question、material、seat、version、prior 和 answers 分組，null 為未知版本。factors、labels、texts 是獨立對照。|
|rounds.json|seats 與 rounds 決定每筆 attempts 的 seat、round、session、received、initial、basis、revisit、revised。old 與 shared 各自給出環境材料。arms 的 with、without、opposite_history 是三種處置。modes、order、roles 定義討論。|
|stop.json|series 每字 0、1 或 -，依次為兩種選擇或失敗。window=8，delta 為十進位字串 0.125，minimum=10。batch 為逐項用量，pair 的 null 不配對。|
|branches.json|graph 將節點連至依據，chronological 為順序。intervention 是四組材料。paths 與 supply 記兩支選擇與補件日，planned 未執行時 value 為 null。changes 各列依期限、時間、協助排列，1 為改動。|
|twin.json|events、cutoffs、grid 分別為目標、資料截止和運行時刻。contexts 為時間與可比性。early、recent、person 取 0 排除或 1 納入。states 記逐題動作。classification 為先後可判值及接觸值。note 有 formed_at 與 ingested_at。choices 用 include、exclude 或 null。graph 指向依據。|
|action.json|plan 為起步、短期與長期日界。episodes 的 work、helper 和 stop 按天記錄。forecasts 四欄依意願、決定、開始和持續排序。checks 各列為斷言、行動日、停止日、否定涵蓋日。|
|cross.json|models、sources 依模型在外、資料在內展開 cells。questions 與 references 逐題對齊，selected 指答卷索引。visible 是各格可見材料。output 逐題取 0 或 1。joint 以 null 表示不可用。|
|gate.json|points 是核對時點。budgets 每列是總額與專額。usage 依工作與用量鍵去重。handoff 存交接旗標與執行號。lookup 和 guaranteed 配對。protects 的 null 表示未知。|
|decisions.json|operations 以 HTTP 路徑索引。cli 為子命令或 null，export 為布林。答案矩陣欄序為 HTTP、命令列、助手工具、背景恢復、匯出投稿，各為 reject 或 no_entry。只核定本輪的操作，全部入口由 P15-C 依 routes.go 和子命令表的 decides 核驗。|
|daily.json|before、after 是兩份記憶體工作區。files 含日常紀錄，extra 含長期開關。responses 的 route、reads、body 逐項重建。例為 budget 的 charges=[3,2]，used=5。日常內容與回應均以規範 JSON 的 UTF-8 位元組比較。|
|expected.json|各區與輸入同名。下表最後一欄前的點號路徑是可核對的結論。ranking.means 每案依次列主分母、全分母、主均分、全均分、差。matched 依題、選擇或理由或條件、版本排列。pp 依兩個橫差、兩個縱差、交互排列。|
|observed.json|只在測試副本存在。field 如 panel.memory.pp，value 為故意錯報的值。|
|acceptance/scope.json|每個 id 固定 scope、entry、owner、required_kinds、tests。cases 的 source 指來源，stimulus 列主要輸入欄位，input 指待核對的結論，fault、expect 和可選 inject 標出故障與預期。多細項共用介面測試時 annotation 為細項編號。|
|acceptance/p15.json|final 為布林。items 的 synthetic 表示狀態，evidence 為身份清單，延後項另記 reason。|
|acceptance/mandatory.json|由 file、class、name 指定必跑身份。清單和 scope 都由驗收器的 SHA-256 常數固定。|
|identities.tsv|合成子項、類型、套件或檔案、測試名、斷言。fixture 的類別為 Scenarios。core 及 e2e 欄是待實作的名稱。|
|results.tsv|雙版本實跑的測試名、結果和秒數。此表不送入驗收器。|

common.py 處理 JSON、摘要和 UTC。premises.py 手寫固定情境、列舉、引用與關係。panel.py、policy.py、twin.py 和 replay.py 負責獨立運算。check.py 先驗結構與前提，重算後核對設計數字及逐葉答案。report.py 支援各測試的 --json，tests 各列為 name、outcome、seconds。CI 使用既有收集器。

普查逐檔處理每個葉值及列表，空白允許清單。輸入檔間沒有外層摘要欄位。答案中保留的識別值限於結論本身，例如命中的判斷和候選、排名、有效題目、可追溯的理由與來源、重建時點、恢復日、介面矩陣的路徑。測試不以原始資料摘要充作結論。

## 自定與待整合者確認

- V335、V336 的節點短名、s0–s2、h1–h3、顯示代號和模擬時刻為自定。評分缺席選 Codex。V127 的 v1、逐次選擇順序與未知版本回答自定。V125 上限 24，嘗試 48。V134 的模擬角色用固定排列，未執行產品隨機抽樣。
- V143–V155 的日期、題號 q00–q19、二值編碼、補錄費用、抽查 2 題、擴大 20 題及用量單位為自定。V150 依數值例以資料為欄、模型為列，與 6 的軸向用語有異。V157–V159 的補記和改期分屬兩個合成經歷。改期一例由缺少停止證據開始，新增本人行動後更新首次偏離。以 90 天模擬三個月，另取第 5、8、15、25、26、28 天作對照。
- 日常工作區、授權與預留、討論材料等採合成輸入投影。欄位到正式物件、正式測試名稱與主進程路由仍需整合確認。未使用真實評審、歷史、舊模型或外部工作。R17.05/real_reviewers、R17.10/real_history、R17.12/real_old_model 都待驗。

## 條目對照

|類別|編號|檔案|斷言|測試名|
|---|---|---|---|---|
|A|8|generate.py|重建、無效零寫入|Fixture.test_regenerate|
|A|8|check.py|數值|Fixture.test_numeric_examples|
|A|8|action.json|補件與偏離|Rules.test_progress_reassessment|
|A|8|daily.json|五處污染與來源隔離|Rules.test_daily_boundaries|
|A|8|premises.py|葉值及答案、跨進程|Census.test_semantics、Census.test_subprocess_30|
|A|8|test_fixture.py|本地建置與命令入口|Fixture.test_isolated_cli|
|C|0.15、0A.16、0B.14|acceptance/check.py|身份與細項|Ledger.test_valid_streams、Ledger.test_scope_faults、Ledger.test_annotation_missing、Ledger.test_annotation_duplicate|
|B|R01.81|habits.json|關閉樣本 · habits.single|test_R01_81_habits_single|
|B|R01.82|habits.json|採用次序 · habits.followed|test_R01_82_habits_followed|
|B|R01.83|habits.json|推測標籤 · habits.inferred_separate|test_R01_83_habits_inferred_separate|
|B|R01.84|habits.json|原話 · habits.said|test_R01_84_habits_said|
|B|R01.85|habits.json|反例 · habits.questioned|test_R01_85_habits_questioned|
|B|R01.86|habits.json|反查 · habits.direct|test_R01_86_habits_direct|
|B|R01.87|habits.json|限本條 · habits.this_only|test_R01_87_habits_this_only|
|B|R01.88|habits.json|同研究 · habits.similar_here|test_R01_88_habits_similar_here|
|B|R01.89|habits.json|跨研究 · habits.similar_elsewhere|test_R01_89_habits_similar_elsewhere|
|B|R01.90|habits.json|差異 · habits.difference|test_R01_90_habits_difference|
|B|R01.91|habits.json|同境預覽 · habits.same_context|test_R01_91_habits_same_context|
|B|R01.92|habits.json|逐項決定 · habits.states|test_R01_92_habits_states|
|B|R01.93|habits.json|各版 · habits.history|test_R01_93_habits_history|
|B|R01.94|habits.json|縮小 · habits.shrink|test_R01_94_habits_shrink|
|B|R01.95|habits.json|撤銷 · habits.undo|test_R01_95_habits_undo|
|B|R17.05|rounds.json|分輪材料 · rounds.receipts|test_R17_05_rounds_receipts|
|A|R17.06|panel.json|匿名排名 · panel.ranking|test_R17_06_panel_ranking|
|B|R17.07|branches.json|影響圖 · branches.trace|test_R17_07_branches_trace|
|B|R17.08|branches.json|發言拆分 · branches.arms|test_R17_08_branches_arms|
|B|R17.09|panel.json|追查 · panel.follow|test_R17_09_panel_follow|
|B|R17.10|twin.json|逐題對照 · twin.matched|test_R17_10_twin_matched|
|B|R17.11|twin.json|補錄影響 · twin.indirect|test_R17_11_twin_indirect|
|A|R17.12|cross.json|模型資料 · cross.full|test_R17_12_cross_full|
|A|R17.13|twin.json|時期 · twin.grid|test_R17_13_twin_grid|
|B|R17.14|action.json|經歷 · action.stages|test_R17_14_action_stages|
|B|R17.15|panel.json|改判因素 · panel.attributes|test_R17_15_panel_attributes|
|B|Q11582|habits.json|關閉後改判 · habits.questioned|test_Q11582_habits_questioned|
|B|Q11583|habits.json|回查授權 · habits.states|test_Q11583_habits_states|
|B|V336/01|habits.json|本人說明 · habits.said|test_V336_01_habits_said|
|B|V336/02|habits.json|雙引用 · habits.direct|test_V336_02_habits_direct|
|B|V336/03|habits.json|相似差異 · habits.difference|test_V336_03_habits_difference|
|B|V336/04|habits.json|預覽排序 · habits.after|test_V336_04_habits_after|
|B|V336/05|habits.json|確認與保留 · habits.states|test_V336_05_habits_states|
|B|V336/06|habits.json|重開範圍 · habits.reopened|test_V336_06_habits_reopened|
|B|V336/07|habits.json|撤銷 · habits.undo|test_V336_07_habits_undo|
|B|V336/08|habits.json|單項模式 · habits.this_only|test_V336_08_habits_this_only|
|B|V335/01|habits.json|關閉留空 · habits.no_reason|test_V335_01_habits_no_reason|
|B|V335/02|habits.json|三次切表 · habits.reminders|test_V335_02_habits_reminders|
|B|V335/03|habits.json|手動採用 · habits.manual|test_V335_03_habits_manual|
|B|V335/04|habits.json|依據頁 · habits.followed|test_V335_04_habits_followed|
|B|V335/05|habits.json|推測失效 · habits.questioned|test_V335_05_habits_questioned|
|B|V335/06|habits.json|重開設定 · habits.no_dnd|test_V335_06_habits_no_dnd|
|A|V127/01|panel.json|追蹤篩選 · panel.memory.filtered|test_V127_01_panel_memory_filtered|
|A|V127/02|panel.json|單例重複 · panel.memory|test_V127_02_panel_memory|
|A|V127/03|panel.json|版本未知 · panel.memory.unknown|test_V127_03_panel_memory_unknown|
|B|V127/04|panel.json|暫停隔離 · panel.paused_paper|test_V127_04_panel_paused_paper|
|A|V131/01|panel.json|首輪兩榜 · panel.ranking|test_V131_01_panel_ranking|
|A|V131/02|panel.json|自評滿分 · panel.hundred|test_V131_02_panel_hundred|
|A|V131/03|panel.json|缺評 · panel.missing|test_V131_03_panel_missing|
|B|V131/04|panel.json|原件 · panel.original|test_V131_04_panel_original|
|B|V121/01|rounds.json|三席四輪 · rounds.receipts|test_V121_01_rounds_receipts|
|B|V121/02|rounds.json|分輪越界 · rounds.extra_invalid|test_V121_02_rounds_extra_invalid|
|B|V121/03|rounds.json|舊會話 · rounds.exposed|test_V121_03_rounds_exposed|
|B|V121/04|rounds.json|另設輪次 · rounds.unchanged|test_V121_04_rounds_unchanged|
|B|V122/01|rounds.json|解除與缺口 · rounds.diagnosis|test_V122_01_rounds_diagnosis|
|B|V122/02|rounds.json|質疑回應 · rounds.dialogue|test_V122_02_rounds_dialogue|
|B|V122/03|rounds.json|補件修訂 · rounds.supplemental|test_V122_03_rounds_supplemental|
|B|V122/04|rounds.json|樣本待確認 · rounds.formal|test_V122_04_rounds_formal|
|B|V123/01|rounds.json|獨立提交 · rounds.isolated|test_V123_01_rounds_isolated|
|B|V123/02|rounds.json|本人舊意見 · rounds.own_only|test_V123_02_rounds_own_only|
|B|V123/03|rounds.json|回看改判 · rounds.reconsider|test_V123_03_rounds_reconsider|
|B|V123/04|rounds.json|首輪 · rounds.no_history|test_V123_04_rounds_no_history|
|B|V124/01|rounds.json|觸發條件 · rounds.parallel|test_V124_01_rounds_parallel|
|B|V124/02|rounds.json|隔離記憶 · rounds.matched|test_V124_02_rounds_matched|
|B|V124/03|rounds.json|材料差異 · rounds.confounded|test_V124_03_rounds_confounded|
|A|V124/04|stop.json|暫停進度 · stop.paused_both|test_V124_04_stop_paused_both|
|B|V124/05|rounds.json|單次分歧 · rounds.causal|test_V124_05_rounds_causal|
|A|V125/01|stop.json|波動對照 · stop.volatile|test_V125_01_stop_volatile|
|A|V125/02|stop.json|繼續判據 · stop.continuing|test_V125_02_stop_continuing|
|A|V125/03|stop.json|次數模式 · stop.resumed|test_V125_03_stop_resumed|
|A|V125/04|stop.json|額度暫停 · stop.budget|test_V125_04_stop_budget|
|B|V126/01|rounds.json|歷史拆分 · rounds.history_sizes|test_V126_01_rounds_history_sizes|
|B|V126/02|rounds.json|方向隔離 · rounds.direction_only|test_V126_02_rounds_direction_only|
|B|V126/03|rounds.json|理由重疊 · rounds.leak|test_V126_03_rounds_leak|
|B|V126/04|rounds.json|模擬隔離 · rounds.export_isolated|test_V126_04_rounds_export_isolated|
|A|V128/01|panel.json|四方初評 · panel.ranking.counts|test_V128_01_panel_ranking_counts|
|B|V128/02|panel.json|揭開時刻 · panel.hidden|test_V128_02_panel_hidden|
|A|V128/03|panel.json|已知與缺評 · panel.blind|test_V128_03_panel_blind|
|B|V128/04|panel.json|標準改版 · panel.rubric_groups|test_V128_04_panel_rubric_groups|
|B|V129/01|panel.json|三個理由 · panel.supported|test_V129_01_panel_supported|
|B|V129/02|panel.json|選擇一致 · panel.agreement|test_V129_02_panel_agreement|
|B|V129/03|panel.json|混記支持 · panel.supported.0|test_V129_03_panel_supported_0|
|B|V129/04|panel.json|未知項 · panel.unknown_reason|test_V129_04_panel_unknown_reason|
|B|V130/01|panel.json|未採納分支 · panel.follow_origin|test_V130_01_panel_follow_origin|
|B|V130/02|panel.json|缺件補件 · panel.follow.0|test_V130_02_panel_follow_0|
|B|V130/03|panel.json|推演區分 · panel.follow|test_V130_03_panel_follow|
|B|V130/04|panel.json|主線隔離 · panel.mainline|test_V130_04_panel_mainline|
|B|V132/01|panel.json|風格標籤 · panel.controls|test_V132_01_panel_controls|
|B|V132/02|panel.json|限定詞 · panel.styles|test_V132_02_panel_styles|
|B|V132/03|panel.json|作者固定 · panel.self_unchanged|test_V132_03_panel_self_unchanged|
|B|V133/01|rounds.json|建議改變 · rounds.separated|test_V133_01_rounds_separated|
|B|V133/02|branches.json|最終取捨 · branches.decision|test_V133_02_branches_decision|
|B|V133/03|panel.json|原稿隔離 · panel.paused_paper|test_V133_03_panel_paused_paper|
|B|V134/01|rounds.json|四方式 · rounds.discussions|test_V134_01_rounds_discussions|
|B|V134/02|rounds.json|交換立場 · rounds.default|test_V134_02_rounds_default|
|B|V134/03|rounds.json|三種立場 · rounds.separated|test_V134_03_rounds_separated|
|B|V134/04|rounds.json|保留初評 · rounds.no_overwrite|test_V134_04_rounds_no_overwrite|
|B|V135/01|branches.json|欄義歸因 · branches.trace|test_V135_01_branches_trace|
|B|V135/02|branches.json|相鄰發言 · branches.adjacent|test_V135_02_branches_adjacent|
|B|V135/03|branches.json|連線更正 · branches.versions|test_V135_03_branches_versions|
|B|V136/01|branches.json|單支補件 · branches.divergence|test_V136_01_branches_divergence|
|B|V136/02|branches.json|復評分歧 · branches.unresolved|test_V136_02_branches_unresolved|
|B|V136/03|branches.json|原線保留 · branches.original|test_V136_03_branches_original|
|B|V136/04|branches.json|未作決定 · branches.without_choice|test_V136_04_branches_without_choice|
|B|V137/01|branches.json|原句回放 · branches.trace|test_V137_01_branches_trace|
|B|V137/02|branches.json|雙對照 · branches.matched|test_V137_02_branches_matched|
|B|V137/03|branches.json|整段移除 · branches.arms.0|test_V137_03_branches_arms_0|
|B|V137/04|branches.json|語氣對照 · branches.tone|test_V137_04_branches_tone|
|B|V138/01|branches.json|衍生閉包 · branches.removed|test_V138_01_branches_removed|
|B|V138/02|branches.json|提前不可見 · branches.hidden|test_V138_02_branches_hidden|
|B|V138/03|branches.json|獨立找回 · branches.rediscovered|test_V138_03_branches_rediscovered|
|B|V139/01|branches.json|選擇分流 · branches.alternatives|test_V139_01_branches_alternatives|
|B|V139/02|branches.json|樣本模型 · branches.traceable|test_V139_02_branches_traceable|
|B|V139/03|branches.json|未跑空值 · branches.numbers|test_V139_03_branches_numbers|
|B|V139/04|branches.json|改稿隔離 · branches.edit_isolated|test_V139_04_branches_edit_isolated|
|B|V140/01|branches.json|移除後入口 · branches.hidden|test_V140_01_branches_hidden|
|B|V140/02|branches.json|合理選項 · branches.waiting.2|test_V140_02_branches_waiting_2|
|B|V140/03|branches.json|等待固定 · branches.waiting|test_V140_03_branches_waiting|
|B|V140/04|branches.json|正式隔離 · branches.adopted|test_V140_04_branches_adopted|
|B|V141/01|twin.json|作答順序 · twin.chronological|test_V141_01_twin_chronological|
|B|V141/02|twin.json|封存清單 · twin.hidden|test_V141_02_twin_hidden|
|B|V141/03|twin.json|附理由 · twin.history|test_V141_03_twin_history|
|B|V141/04|twin.json|提前看 · twin.peek|test_V141_04_twin_peek|
|B|V142/01|twin.json|移除發言 · twin.trace.1|test_V142_01_twin_trace_1|
|B|V142/02|twin.json|分列追溯 · twin.trace|test_V142_02_twin_trace|
|B|V142/03|twin.json|洩答摘要 · twin.leaked|test_V142_03_twin_leaked|
|B|V142/04|twin.json|無人作答 · twin.unanswered|test_V142_04_twin_unanswered|
|B|V143/01|twin.json|雙版本 · twin.matched|test_V143_01_twin_matched|
|B|V143/02|twin.json|截止時點 · twin.visible|test_V143_02_twin_visible|
|B|V143/03|twin.json|舊版隔離 · twin.old_intact|test_V143_03_twin_old_intact|
|B|V143/04|twin.json|整組順序 · twin.chronological|test_V143_04_twin_chronological|
|B|V143/05|twin.json|改題保留 · twin.new_set|test_V143_05_twin_new_set|
|B|V144/01#1|twin.json|甲選擇 · twin.matched.0.0|test_V144_01_1_twin_matched_0_0|
|B|V144/01#2|twin.json|甲理由 · twin.matched.0.1|test_V144_01_2_twin_matched_0_1|
|B|V144/01#3|twin.json|甲條件 · twin.matched.0.2|test_V144_01_3_twin_matched_0_2|
|B|V144/01#4|twin.json|乙選擇 · twin.matched.1.0|test_V144_01_4_twin_matched_1_0|
|B|V144/01#5|twin.json|乙理由 · twin.matched.1.1|test_V144_01_5_twin_matched_1_1|
|B|V144/01#6|twin.json|乙條件 · twin.matched.1.2|test_V144_01_6_twin_matched_1_2|
|B|V144/01#7|twin.json|丙選擇 · twin.matched.2.0|test_V144_01_7_twin_matched_2_0|
|B|V144/01#8|twin.json|丙理由 · twin.matched.2.1|test_V144_01_8_twin_matched_2_1|
|B|V144/01#9|twin.json|丙條件 · twin.matched.2.2|test_V144_01_9_twin_matched_2_2|
|B|V144/01#10|twin.json|丁選擇 · twin.matched.3.0|test_V144_01_10_twin_matched_3_0|
|B|V144/01#11|twin.json|丁理由 · twin.matched.3.1|test_V144_01_11_twin_matched_3_1|
|B|V144/01#12|twin.json|丁條件 · twin.matched.3.2|test_V144_01_12_twin_matched_3_2|
|B|V144/01#13|twin.json|早版選對 · twin.correct|test_V144_01_13_twin_correct|
|B|V144/01#14|twin.json|改判差異 · twin.different|test_V144_01_14_twin_different|
|B|V144/02|twin.json|甲的兩種理由 · twin.reason_pair|test_V144_02_twin_reason_pair|
|B|V144/03|twin.json|空理由 · twin.blank|test_V144_03_twin_blank|
|B|V145/01|branches.json|跨期條件 · branches.comparable|test_V145_01_branches_comparable|
|B|V145/02|branches.json|同期反例 · branches.counter|test_V145_02_branches_counter|
|B|V145/03|branches.json|缺真實決定 · branches.missing|test_V145_03_branches_missing|
|B|V145/04|branches.json|歸因修訂 · branches.attribution_versions|test_V145_04_branches_attribution_versions|
|B|V146/01|twin.json|同期補錄 · twin.late_found|test_V146_01_twin_late_found|
|B|V146/02|twin.json|當年視圖 · twin.old_intact|test_V146_02_twin_old_intact|
|B|V146/03|twin.json|修正版來源 · twin.visible|test_V146_03_twin_visible|
|B|V146/04|twin.json|重建洩答 · twin.leaked|test_V146_04_twin_leaked|
|B|V147/01|twin.json|直接引用 · twin.direct|test_V147_01_twin_direct|
|B|V147/02|twin.json|間接比較 · twin.indirect|test_V147_02_twin_indirect|
|B|V147/03|twin.json|資源等待 · twin.remaining|test_V147_03_twin_remaining|
|B|V148/01|branches.json|同期證據 · branches.counter|test_V148_01_branches_counter|
|B|V148/02|branches.json|共同作用 · branches.joint|test_V148_02_branches_joint|
|B|V148/03|branches.json|可比時期 · branches.comparable|test_V148_03_branches_comparable|
|B|V148/04|branches.json|其他支 · branches.unaffected|test_V148_04_branches_unaffected|
|A|V149/01|cross.json|固定因素 · cross.full.common|test_V149_01_cross_full_common|
|A|V149/02|cross.json|早期答卷 · cross.personal|test_V149_02_cross_personal|
|A|V149/03|cross.json|上輪 · cross.history|test_V149_03_cross_history|
|A|V150/01|cross.json|二十題 · cross.full.correct|test_V150_01_cross_full_correct|
|A|V150/02|cross.json|差值交互 · cross.full.pp|test_V150_02_cross_full_pp|
|A|V150/03|cross.json|共同答卷 · cross.full.common|test_V150_03_cross_full_common|
|A|V151/01|cross.json|模型更新 · cross.plan|test_V151_01_cross_plan|
|A|V151/02|cross.json|抽查擴大 · cross.usage|test_V151_02_cross_usage|
|A|V151/03|cross.json|舊版缺口 · cross.unavailable|test_V151_03_cross_unavailable|
|A|V152/01|cross.json|補件洩答 · cross.statuses.3|test_V152_01_cross_statuses_3|
|A|V152/02|cross.json|獨立範圍 · cross.valid_only|test_V152_02_cross_valid_only|
|A|V152/03|cross.json|舊題保留 · cross.history|test_V152_03_cross_history|
|A|V153/01|twin.json|時期九格 · twin.grid|test_V153_01_twin_grid|
|B|V153/02|twin.json|橫縱時期 · twin.visible|test_V153_02_twin_visible|
|B|V153/03|twin.json|當時與今天 · twin.recorded|test_V153_03_twin_recorded|
|B|V153/04|twin.json|未答 · twin.unanswered|test_V153_04_twin_unanswered|
|B|V154/01|twin.json|重測到期 · twin.future|test_V154_01_twin_future|
|B|V154/02|twin.json|到期通知 · twin.hidden|test_V154_02_twin_hidden|
|B|V154/03|twin.json|提交順序 · twin.chronological|test_V154_03_twin_chronological|
|B|V154/04|twin.json|推遲跳過 · twin.opened|test_V154_04_twin_opened|
|B|V154/05|twin.json|舊版可查 · twin.new_set|test_V154_05_twin_new_set|
|B|V155/01|twin.json|跨年追加 · twin.future|test_V155_01_twin_future|
|B|V155/02|twin.json|版本日期 · twin.recorded|test_V155_02_twin_recorded|
|B|V155/03|twin.json|舊預測 · twin.retained|test_V155_03_twin_retained|
|B|V156/01|branches.json|失敗前反例 · branches.early|test_V156_01_branches_early|
|B|V156/02|branches.json|解釋核查 · branches.counter|test_V156_02_branches_counter|
|B|V156/03|branches.json|修正歸因 · branches.temporal|test_V156_03_branches_temporal|
|B|V157/01|action.json|三版預測 · action.stages|test_V157_01_action_stages|
|B|V157/02|action.json|持續判定 · action.stages.1|test_V157_02_action_stages_1|
|B|V157/03|action.json|同一經歷 · action.unique|test_V157_03_action_unique|
|B|V158/01|action.json|第二週後 · action.helper|test_V158_01_action_helper|
|B|V158/02|action.json|個人待核 · action.unknown|test_V158_02_action_unknown|
|B|V158/03|action.json|線下補件 · action.reassessment|test_V158_03_action_reassessment|
|B|V158/04|action.json|期限矛盾 · action.conflict|test_V158_04_action_conflict|
|B|V159/01#1|branches.json|期限 · branches.factors.0|test_V159_01_1_branches_factors_0|
|B|V159/01#2|branches.json|時間 · branches.factors.1|test_V159_01_2_branches_factors_1|
|B|V159/01#3|branches.json|協助 · branches.factors.2|test_V159_01_3_branches_factors_2|
|B|V159/01#4|branches.json|組合 · branches.factors.3|test_V159_01_4_branches_factors_3|
|B|V159/02|branches.json|共同起點 · branches.same_start|test_V159_02_branches_same_start|
|B|V159/03|branches.json|模擬不計 · branches.real_cases|test_V159_03_branches_real_cases|
|B|V129/loser|panel.json|乙無支持 · panel.unsupported|test_V129_loser_panel_unsupported|
|B|V159/unchanged|branches.json|逐位元組隔離 · branches.unaffected|test_V159_unchanged_branches_unaffected|
|B|N0/01#1|habits.json|手動仍抑制 · habits.suppression.0|test_N0_01_1_habits_suppression_0|
|B|N0/01#2|habits.json|異境仍抑制 · habits.suppression.1|test_N0_01_2_habits_suppression_1|
|B|N0/01#3|habits.json|同境解除 · habits.suppression.2|test_N0_01_3_habits_suppression_2|
|B|N0/01#4|habits.json|下移停止 · habits.moved|test_N0_01_4_habits_moved|
|B|N0/01#5|habits.json|本地一致 · habits.p09|test_N0_01_5_habits_p09|
|B|N0/order-down#1|habits.json|域內降序 · habits.ranking.0|test_N0_order_down_1_habits_ranking_0|
|B|N0/order-down#2|habits.json|域外原序 · habits.ranking.1|test_N0_order_down_2_habits_ranking_1|
|B|N0/order-down#3|habits.json|反例復序 · habits.ranking.2|test_N0_order_down_3_habits_ranking_2|
|B|N0/02#1|habits.json|同行序 · habits.ordered|test_N0_02_1_habits_ordered|
|B|N0/02#2|habits.json|先後未知 · habits.unknown|test_N0_02_2_habits_unknown|
|B|N0/02#3|habits.json|原話 · habits.said|test_N0_02_3_habits_said|
|B|N0/02#4|habits.json|舊註記 · habits.legacy_system|test_N0_02_4_habits_legacy_system|
|B|N0/02#5|habits.json|行摘要 · habits.digest_reject|test_N0_02_5_habits_digest_reject|
|B|N0/03#1|habits.json|研究隔離 · habits.study_visible|test_N0_03_1_habits_study_visible|
|B|N0/03#2|habits.json|摘要隱文 · habits.summary|test_N0_03_2_habits_summary|
|B|N0/03#3|habits.json|查詢失敗 · habits.admin_error|test_N0_03_3_habits_admin_error|
|B|N0/03#4|habits.json|撤權遮蔽 · habits.revoked|test_N0_03_4_habits_revoked|
|B|N0/03#5|habits.json|局部受限 · habits.restricted|test_N0_03_5_habits_restricted|
|B|N0/04#1|habits.json|快照變更 · habits.preview|test_N0_04_1_habits_preview|
|B|N0/04#2|habits.json|不交疊 · habits.conflicts.0|test_N0_04_2_habits_conflicts_0|
|B|N0/04#3|habits.json|同效果 · habits.conflicts.1|test_N0_04_3_habits_conflicts_1|
|B|N0/04#4|habits.json|衝突 · habits.conflicts.2|test_N0_04_4_habits_conflicts_2|
|B|N0/04#5|habits.json|升版待查 · habits.updates.1|test_N0_04_5_habits_updates_1|
|B|N0/04#6|habits.json|無改動 · habits.updates.0|test_N0_04_6_habits_updates_0|
|B|N0/04#7|habits.json|禁止自復 · habits.auto_restore|test_N0_04_7_habits_auto_restore|
|B|N0/04#8|habits.json|歷史快照 · habits.stored|test_N0_04_8_habits_stored|
|B|N0/05#1|habits.json|超時回退 · habits.fallback|test_N0_05_1_habits_fallback|
|B|N0/05#2|habits.json|本地排序 · habits.fallback_order|test_N0_05_2_habits_fallback_order|
|B|N0/05#3|habits.json|仍可提醒 · habits.unblocked|test_N0_05_3_habits_unblocked|
|B|N0/05#4|habits.json|同摘要 · habits.refresh|test_N0_05_4_habits_refresh|
|B|N0/05#5|habits.json|輪內去重 · habits.dedup|test_N0_05_5_habits_dedup|
|B|N0/06#1|gate.json|登記拒絕 · gate.points.0|test_N0_06_1_gate_points_0|
|B|N0/06#2|gate.json|外發拒絕 · gate.points.1|test_N0_06_2_gate_points_1|
|B|N0/06#3|gate.json|續跑恢復 · gate.points.2|test_N0_06_3_gate_points_2|
|B|N0/06#4|gate.json|收入拒絕 · gate.points.4|test_N0_06_4_gate_points_4|
|B|N0/06#5|gate.json|停用結算 · gate.settled|test_N0_06_5_gate_settled|
|B|N0/06#6|gate.json|用量冪等 · gate.debits|test_N0_06_6_gate_debits|
|B|N0/06#7|gate.json|總額不足 · gate.budget.0|test_N0_06_7_gate_budget_0|
|B|N0/06#8|gate.json|專額不足 · gate.budget.1|test_N0_06_8_gate_budget_1|
|B|N0/06#9|gate.json|停用拒絕 · gate.disabled|test_N0_06_9_gate_disabled|
|B|N0/07#1|decisions.json|HTTP分身 · decisions.matrix|test_N0_07_1_decisions_matrix|
|B|N0/07#2|decisions.json|命令列分身 · decisions.dagger|test_N0_07_2_decisions_dagger|
|B|N0/07#3|gate.json|工具直呼 · gate.tools|test_N0_07_3_gate_tools|
|B|N0/07#4|gate.json|恢復身份 · gate.replay|test_N0_07_4_gate_replay|
|B|N0/07#5|decisions.json|匯出拒絕 · decisions.matrix|test_N0_07_5_decisions_matrix|
|B|N0/07#6|gate.json|自稱無效 · gate.spoof|test_N0_07_6_gate_spoof|
|B|N0/07#7|gate.json|模擬輸出 · gate.own|test_N0_07_7_gate_own|
|B|N0/08#1|rounds.json|先交席位 · rounds.blind.0|test_N0_08_1_rounds_blind_0|
|B|N0/08#2|rounds.json|研究者盲態 · rounds.blind.1|test_N0_08_2_rounds_blind_1|
|B|N0/08#3|rounds.json|跳過回看 · rounds.no_history|test_N0_08_3_rounds_no_history|
|B|N0/08#4|rounds.json|無記憶污染 · rounds.contaminated|test_N0_08_4_rounds_contaminated|
|B|N0/08#5|rounds.json|指定處置 · rounds.exposure|test_N0_08_5_rounds_exposure|
|B|N0/08#6|panel.json|標準隔離 · panel.rubric_groups|test_N0_08_6_panel_rubric_groups|
|A|N0/08#7|panel.json|六項分母 · panel.blind|test_N0_08_7_panel_blind|
|A|N0/09#1|stop.json|整批額度 · stop.budget.0|test_N0_09_1_stop_budget_0|
|A|N0/09#2|stop.json|交替分裂 · stop.alternate|test_N0_09_2_stop_alternate|
|A|N0/09#3|stop.json|上限 · stop.volatile|test_N0_09_3_stop_volatile|
|A|N0/09#4|stop.json|連敗 · stop.failures|test_N0_09_4_stop_failures|
|A|N0/09#5|stop.json|自動續算 · stop.resumed|test_N0_09_5_stop_resumed|
|A|N0/09#6|stop.json|共同序號 · stop.pairs|test_N0_09_6_stop_pairs|
|B|N0/10#1|branches.json|衍生隔離 · branches.hidden|test_N0_10_1_branches_hidden|
|B|N0/10#2|branches.json|新來源 · branches.rediscovered|test_N0_10_2_branches_rediscovered|
|B|N0/10#3|branches.json|等待 · branches.waiting.0|test_N0_10_3_branches_waiting_0|
|B|N0/10#4|branches.json|原選擇 · branches.waiting.1|test_N0_10_4_branches_waiting_1|
|B|N0/10#5|branches.json|各開一支 · branches.waiting.2|test_N0_10_5_branches_waiting_2|
|B|N0/10#6|branches.json|單支停止 · branches.unaffected|test_N0_10_6_branches_unaffected|
|B|N0/10#7|branches.json|合併解釋 · branches.joint|test_N0_10_7_branches_joint|
|B|N0/10#8|branches.json|先後待核 · branches.temporal|test_N0_10_8_branches_temporal|
|B|N0/11#1|twin.json|未齊 · twin.ready.0|test_N0_11_1_twin_ready_0|
|B|N0/11#2|twin.json|標缺可答 · twin.ready.1|test_N0_11_2_twin_ready_1|
|B|N0/11#3|twin.json|推遲封存 · twin.opened|test_N0_11_3_twin_opened|
|B|N0/11#4|twin.json|無事件 · twin.orphan|test_N0_11_4_twin_orphan|
|B|N0/11#5|twin.json|共用理由 · twin.peek|test_N0_11_5_twin_peek|
|B|N0/11#6|twin.json|八種讀取 · twin.readings|test_N0_11_6_twin_readings|
|B|N0/11#7|twin.json|延遲同步 · twin.classes.1|test_N0_11_7_twin_classes_1|
|B|N0/11#8|twin.json|先後不明 · twin.classes.0|test_N0_11_8_twin_classes_0|
|B|N0/11#9|twin.json|新題組 · twin.new_set|test_N0_11_9_twin_new_set|
|B|N0/12#1|action.json|助手證據 · action.helper|test_N0_12_1_action_helper|
|B|N0/12#2|action.json|無紀錄 · action.unknown|test_N0_12_2_action_unknown|
|B|N0/12#3|action.json|原計畫 · action.original|test_N0_12_3_action_original|
|B|N0/12#4|action.json|時序錯誤 · action.conflict|test_N0_12_4_action_conflict|
|B|N0/12#5|action.json|先有未知 · action.uncertain|test_N0_12_5_action_uncertain|
|B|N0/12#6|action.json|補件保留 · action.history|test_N0_12_6_action_history|
|B|N0/12#7|action.json|經歷去重 · action.unique|test_N0_12_7_action_unique|
|B|N0/12#8|action.json|未到期 · action.not_due|test_N0_12_8_action_not_due|
|A|N0/13#1|cross.json|兩格交集 · cross.pair|test_N0_13_1_cross_pair|
|A|N0/13#2|cross.json|四格交集 · cross.interaction|test_N0_13_2_cross_interaction|
|A|N0/13#3|cross.json|空交集 · cross.empty|test_N0_13_3_cross_empty|
|A|N0/13#4|cross.json|缺格 · cross.unavailable|test_N0_13_4_cross_unavailable|
|A|N0/13#5|cross.json|洩答零差 · cross.pair.1|test_N0_13_5_cross_pair_1|
|A|N0/13#6|cross.json|原比例警示 · cross.raw_warning|test_N0_13_6_cross_raw_warning|
|A|N0/14#1|cross.json|版本不可變 · cross.redesign|test_N0_14_1_cross_redesign|
|B|N0/14#2|twin.json|直接影響 · twin.direct|test_N0_14_2_twin_direct|
|B|N0/14#3|twin.json|間接影響 · twin.indirect|test_N0_14_3_twin_indirect|
|A|N0/14#4|cross.json|失效引用 · cross.version_missing|test_N0_14_4_cross_version_missing|
|B|NA/01#1|habits.json|無原提醒 · habits.missing|test_NA_01_1_habits_missing|
|B|NA/01#2|habits.json|缺環境 · habits.old_suppression|test_NA_01_2_habits_old_suppression|
|B|NA/01#3|habits.json|舊節點空 · habits.old_node|test_NA_01_3_habits_old_node|
|B|NA/02#1|habits.json|摘要有效 · habits.summary_effect|test_NA_02_1_habits_summary_effect|
|B|NA/02#2|habits.json|不足停止 · habits.remaining.0|test_NA_02_2_habits_remaining_0|
|B|NA/02#3|habits.json|足夠延續 · habits.remaining.1|test_NA_02_3_habits_remaining_1|
|B|NA/02#4|habits.json|本人保留 · habits.confirmed_disabled|test_NA_02_4_habits_confirmed_disabled|
|B|NA/02#5|habits.json|個人歸屬 · habits.admin_only|test_NA_02_5_habits_admin_only|
|B|NA/03#1|habits.json|新增回應 · habits.preview.0|test_NA_03_1_habits_preview_0|
|B|NA/03#2|habits.json|候選變更 · habits.preview.2|test_NA_03_2_habits_preview_2|
|B|NA/03#3|habits.json|規則變更 · habits.preview.3|test_NA_03_3_habits_preview_3|
|B|NA/03#4|habits.json|重算標記 · habits.recompute|test_NA_03_4_habits_recompute|
|B|NA/03#5|habits.json|僅歷史 · habits.recompute.2|test_NA_03_5_habits_recompute_2|
|B|NA/04#1|habits.json|非生效互換 · habits.base_only.0|test_NA_04_1_habits_base_only_0|
|B|NA/04#2|habits.json|須預覽 · habits.base_only.2|test_NA_04_2_habits_base_only_2|
|B|NA/04#3|habits.json|部分取代 · habits.partial.0|test_NA_04_3_habits_partial_0|
|B|NA/04#4|habits.json|多條取代 · habits.partial|test_NA_04_4_habits_partial|
|B|NA/04#5|habits.json|選擇恢復 · habits.revoke.0|test_NA_04_5_habits_revoke_0|
|B|NA/04#6|habits.json|保留空白 · habits.revoke.1|test_NA_04_6_habits_revoke_1|
|B|NA/04#7|habits.json|未來研究 · habits.new_study|test_NA_04_7_habits_new_study|
|B|NA/05#1|gate.json|交接前釋放 · gate.released.0|test_NA_05_1_gate_released_0|
|B|NA/05#2|gate.json|未發送釋放 · gate.released.1|test_NA_05_2_gate_released_1|
|B|NA/05#3|gate.json|異號保留 · gate.released.2|test_NA_05_3_gate_released_2|
|B|NA/05#4|gate.json|外發中斷 · gate.interrupt|test_NA_05_4_gate_interrupt|
|B|NA/06#1|gate.json|重開仍失效 · gate.invalidated|test_NA_06_1_gate_invalidated|
|B|NA/06#2|gate.json|來源局部 · gate.affected|test_NA_06_2_gate_affected|
|B|NA/06#3|gate.json|半批恢復 · gate.recovered|test_NA_06_3_gate_recovered|
|B|NA/06#4|gate.json|單項釋放 · gate.remaining|test_NA_06_4_gate_remaining|
|B|NA/06#5|gate.json|預留不重計 · gate.budget.2|test_NA_06_5_gate_budget_2|
|B|NA/07#1|gate.json|缺身份 · gate.missing|test_NA_07_1_gate_missing|
|B|NA/07#2|gate.json|令牌失效 · gate.invalid|test_NA_07_2_gate_invalid|
|B|NA/07#3|gate.json|顯示名 · gate.spoof|test_NA_07_3_gate_spoof|
|B|NA/07#4|gate.json|先驗身份 · gate.replay|test_NA_07_4_gate_replay|
|B|NA/07#5|gate.json|子工作 · gate.inherited|test_NA_07_5_gate_inherited|
|B|NA/08#1|gate.json|工作遮蔽 · gate.sealed.0|test_NA_08_1_gate_sealed_0|
|B|NA/08#2|gate.json|串流遮蔽 · gate.sealed.3|test_NA_08_2_gate_sealed_3|
|B|NA/08#3|gate.json|費用遮蔽 · gate.sealed.6|test_NA_08_3_gate_sealed_6|
|B|NA/08#4|gate.json|通知遮蔽 · gate.sealed.7|test_NA_08_4_gate_sealed_7|
|B|NA/08#5|gate.json|匯出遮蔽 · gate.sealed.10|test_NA_08_5_gate_sealed_10|
|B|NA/08#6|gate.json|公開序號 · gate.internal|test_NA_08_6_gate_internal|
|B|NA/08#7|gate.json|整組原因 · gate.group|test_NA_08_7_gate_group|
|B|NA/09#1|rounds.json|新會話 · rounds.isolated|test_NA_09_1_rounds_isolated|
|B|NA/09#2|rounds.json|清單外 · rounds.contaminated|test_NA_09_2_rounds_contaminated|
|B|NA/09#3|rounds.json|清單內 · rounds.exposure|test_NA_09_3_rounds_exposure|
|B|NA/09#4|rounds.json|十一轉移 · rounds.transitions|test_NA_09_4_rounds_transitions|
|B|NA/09#5|rounds.json|重送 · rounds.replay_once|test_NA_09_5_rounds_replay_once|
|B|NA/09#6|rounds.json|分開保存 · rounds.distinct|test_NA_09_6_rounds_distinct|
|A|NA/10#1|stop.json|有效配對 · stop.pairs|test_NA_10_1_stop_pairs|
|A|NA/10#2|stop.json|無共同 · stop.unpaired|test_NA_10_2_stop_unpaired|
|A|NA/10#3|stop.json|活動席位 · stop.active|test_NA_10_3_stop_active|
|A|NA/10#4|stop.json|五級優先 · stop.priority|test_NA_10_4_stop_priority|
|A|NA/10#5|stop.json|整組暫停 · stop.paused_both|test_NA_10_5_stop_paused_both|
|B|NA/11#1|branches.json|四起點 · branches.origins|test_NA_11_1_branches_origins|
|B|NA/11#2|branches.json|待核 · branches.uncertain|test_NA_11_2_branches_uncertain|
|B|NA/11#3|branches.json|閉包排除 · branches.hidden|test_NA_11_3_branches_hidden|
|B|NA/11#4|branches.json|找回標記 · branches.rediscovered|test_NA_11_4_branches_rediscovered|
|B|NA/11#5|branches.json|推演隔離 · branches.adopted|test_NA_11_5_branches_adopted|
|B|NA/12#1|twin.json|逐題轉移 · twin.legal|test_NA_12_1_twin_legal|
|B|NA/12#2|twin.json|待答阻擋 · twin.blocked|test_NA_12_2_twin_blocked|
|B|NA/12#3|twin.json|事後單開 · twin.after_group|test_NA_12_3_twin_after_group|
|B|NA/12#4|twin.json|重回預測 · twin.reset|test_NA_12_4_twin_reset|
|B|NA/12#5|twin.json|逾時另存 · twin.late|test_NA_12_5_twin_late|
|B|NA/13#1|twin.json|未知優先 · twin.classes.0|test_NA_13_1_twin_classes_0|
|B|NA/13#2|twin.json|已發生 · twin.classes.3|test_NA_13_2_twin_classes_3|
|B|NA/13#3|twin.json|兩版事前 · twin.prospective_pair|test_NA_13_3_twin_prospective_pair|
|B|NA/13#4|twin.json|形成早 · twin.late_found|test_NA_13_4_twin_late_found|
|B|NA/13#5|twin.json|日期不明 · twin.excluded_unknown|test_NA_13_5_twin_excluded_unknown|
|B|NA/13#6|twin.json|舊版固定 · twin.old_intact|test_NA_13_6_twin_old_intact|
|B|NA/13#7|twin.json|確認擴展 · twin.candidates|test_NA_13_7_twin_candidates|
|B|NA/14#1|action.json|十四日 · action.checks.3|test_NA_14_1_action_checks_3|
|B|NA/14#2|action.json|十五日 · action.checks.10|test_NA_14_2_action_checks_10|
|B|NA/14#3|action.json|重開新段 · action.resumed|test_NA_14_3_action_resumed|
|B|NA/14#4|action.json|六十日 · action.checks.11|test_NA_14_4_action_checks_11|
|B|NA/14#5|action.json|首日不足 · action.checks.5|test_NA_14_5_action_checks_5|
|B|NA/14#6|action.json|五級順序 · action.priority|test_NA_14_6_action_priority|
|A|NA/15#1|cross.json|固定答卷 · cross.selected|test_NA_15_1_cross_selected|
|A|NA/15#2|cross.json|另立設計 · cross.redesign|test_NA_15_2_cross_redesign|
|A|NA/15#3|cross.json|設計隔離 · cross.same_design|test_NA_15_3_cross_same_design|
|A|NA/15#4|cross.json|輸入摘要 · cross.statuses.2|test_NA_15_4_cross_statuses_2|
|B|NA/16#1|habits.json|切表採用 · habits.manual|test_NA_16_1_habits_manual|
|B|NA/16#2|habits.json|提醒排序 · habits.moved|test_NA_16_2_habits_moved|
|B|NA/16#3|habits.json|原話隔離 · habits.inferred_separate|test_NA_16_3_habits_inferred_separate|
|B|NA/16#4|habits.json|舊欄位 · habits.old_node|test_NA_16_4_habits_old_node|
|B|NA/16#5|habits.json|範圍外 · habits.ranking.1|test_NA_16_5_habits_ranking_1|
|B|NA/16#6|habits.json|回查 · habits.direct|test_NA_16_6_habits_direct|
|B|NA/16#7|habits.json|逐項狀態 · habits.states|test_NA_16_7_habits_states|
|B|NA/16#8|habits.json|部分取代 · habits.partial|test_NA_16_8_habits_partial|
|B|NA/16#9|habits.json|新增回應 · habits.preview.0|test_NA_16_9_habits_preview_0|
|B|NA/16#10|habits.json|版本重現 · habits.history|test_NA_16_10_habits_history|
|B|NA/16#11|rounds.json|四輪材料 · rounds.receipts|test_NA_16_11_rounds_receipts|
|B|NA/16#12|rounds.json|提前接觸 · rounds.exposed|test_NA_16_12_rounds_exposed|
|B|NA/16#13|rounds.json|輪次隔離 · rounds.other_rounds|test_NA_16_13_rounds_other_rounds|
|B|NA/16#14|rounds.json|追問 · rounds.diagnosis|test_NA_16_14_rounds_diagnosis|
|B|NA/16#15|rounds.json|質疑 · rounds.dialogue|test_NA_16_15_rounds_dialogue|
|B|NA/16#16|rounds.json|補件 · rounds.supplemental|test_NA_16_16_rounds_supplemental|
|B|NA/16#17|rounds.json|提交前遮蔽 · rounds.isolated|test_NA_16_17_rounds_isolated|
|B|NA/16#18|rounds.json|首輪 · rounds.no_history|test_NA_16_18_rounds_no_history|
|B|NA/16#19|rounds.json|三條件 · rounds.exposure|test_NA_16_19_rounds_exposure|
|B|NA/16#20|rounds.json|異質輸入 · rounds.confounded|test_NA_16_20_rounds_confounded|
|A|NA/16#21|stop.json|波動與穩定 · stop.volatile|test_NA_16_21_stop_volatile|
|A|NA/16#22|stop.json|切回自動 · stop.resumed|test_NA_16_22_stop_resumed|
|A|NA/16#23|stop.json|半批 · stop.budget|test_NA_16_23_stop_budget|
|B|NA/16#24|rounds.json|洩露 · rounds.leak|test_NA_16_24_rounds_leak|
|B|NA/16#25|rounds.json|歷史隔離 · rounds.export_isolated|test_NA_16_25_rounds_export_isolated|
|A|NA/16#26|panel.json|評分總數 · panel.ranking.counts|test_NA_16_26_panel_ranking_counts|
|A|NA/16#27|panel.json|自評滿分 · panel.hundred|test_NA_16_27_panel_hundred|
|A|NA/16#28|panel.json|缺評 · panel.missing|test_NA_16_28_panel_missing|
|A|NA/16#29|panel.json|已知與未定 · panel.blind|test_NA_16_29_panel_blind|
|B|NA/16#30|panel.json|改標準 · panel.rubric_groups|test_NA_16_30_panel_rubric_groups|
|B|NA/16#31|panel.json|限定語 · panel.styles|test_NA_16_31_panel_styles|
|B|NA/16#32|panel.json|三種標籤 · panel.controls|test_NA_16_32_panel_controls|
|B|NA/16#33|rounds.json|排名與推薦 · rounds.separated|test_NA_16_33_rounds_separated|
|B|NA/16#34|rounds.json|討論方式 · rounds.discussions|test_NA_16_34_rounds_discussions|
|B|NA/16#35|rounds.json|交換立場 · rounds.separated|test_NA_16_35_rounds_separated|
|B|NA/16#36|rounds.json|初評保護 · rounds.no_overwrite|test_NA_16_36_rounds_no_overwrite|
|B|NA/16#37|branches.json|追句 · branches.trace|test_NA_16_37_branches_trace|
|B|NA/16#38|branches.json|鄰句 · branches.adjacent|test_NA_16_38_branches_adjacent|
|B|NA/16#39|branches.json|改線 · branches.versions|test_NA_16_39_branches_versions|
|B|NA/16#40|branches.json|單支補件 · branches.divergence|test_NA_16_40_branches_divergence|
|B|NA/16#41|branches.json|不代決 · branches.without_choice|test_NA_16_41_branches_without_choice|
|B|NA/16#42|branches.json|四組 · branches.arms|test_NA_16_42_branches_arms|
|B|NA/16#43|branches.json|條件配平 · branches.matched|test_NA_16_43_branches_matched|
|B|NA/16#44|branches.json|雙移除 · branches.arms.0|test_NA_16_44_branches_arms_0|
|B|NA/16#45|branches.json|換語氣 · branches.tone|test_NA_16_45_branches_tone|
|B|NA/16#46|branches.json|閉包 · branches.removed|test_NA_16_46_branches_removed|
|B|NA/16#47|branches.json|獨立找回 · branches.rediscovered|test_NA_16_47_branches_rediscovered|
|B|NA/16#48|branches.json|無虛數 · branches.numbers|test_NA_16_48_branches_numbers|
|B|NA/16#49|branches.json|三選 · branches.waiting|test_NA_16_49_branches_waiting|
|B|NA/16#50|branches.json|反例 · branches.counter|test_NA_16_50_branches_counter|
|B|NA/16#51|branches.json|共同作用 · branches.joint|test_NA_16_51_branches_joint|
|B|NA/16#52|branches.json|條件拆分 · branches.factors|test_NA_16_52_branches_factors|
|B|NA/16#53|panel.json|未採納 · panel.follow_origin|test_NA_16_53_panel_follow_origin|
|B|NA/16#54|panel.json|獲准記錄 · panel.follow.1|test_NA_16_54_panel_follow_1|
|B|NA/16#55|panel.json|分開展示 · panel.follow|test_NA_16_55_panel_follow|
|B|NA/16#56|panel.json|可核驗 · panel.verifiable|test_NA_16_56_panel_verifiable|
|A|NA/16#57|panel.json|同題歸組 · panel.memory.groups|test_NA_16_57_panel_memory_groups|
|B|NA/16#58|panel.json|復核入口 · panel.from_review|test_NA_16_58_panel_from_review|
|A|NA/16#59|panel.json|單例差距 · panel.memory|test_NA_16_59_panel_memory|
|A|NA/16#60|panel.json|未知版本 · panel.memory.unknown|test_NA_16_60_panel_memory_unknown|
|B|NA/16#61|panel.json|暫停隔離 · panel.paused_paper|test_NA_16_61_panel_paused_paper|
|B|NA/16#62|panel.json|一致非正確 · panel.agreement|test_NA_16_62_panel_agreement|
|B|NA/16#63|twin.json|封存次序 · twin.chronological|test_NA_16_63_twin_chronological|
|B|NA/16#64|twin.json|揭曉前 · twin.hidden|test_NA_16_64_twin_hidden|
|B|NA/16#65|twin.json|雙版本 · twin.matched|test_NA_16_65_twin_matched|
|B|NA/16#66|twin.json|摘要洩答 · twin.leaked|test_NA_16_66_twin_leaked|
|B|NA/16#67|twin.json|理由空 · twin.blank|test_NA_16_67_twin_blank|
|B|NA/16#68|twin.json|四方追溯 · twin.trace|test_NA_16_68_twin_trace|
|B|NA/16#69|twin.json|補錄 · twin.late_found|test_NA_16_69_twin_late_found|
|B|NA/16#70|twin.json|候選決定 · twin.candidates|test_NA_16_70_twin_candidates|
|B|NA/16#71|twin.json|引用鏈 · twin.indirect|test_NA_16_71_twin_indirect|
|B|NA/16#72|twin.json|待跑 · twin.remaining|test_NA_16_72_twin_remaining|
|A|NA/16#73|cross.json|四格 · cross.full|test_NA_16_73_cross_full|
|A|NA/16#74|cross.json|單因素 · cross.full.pp|test_NA_16_74_cross_full_pp|
|A|NA/16#75|cross.json|只列組合 · cross.plan|test_NA_16_75_cross_plan|
|A|NA/16#76|cross.json|低額 · cross.usage.0|test_NA_16_76_cross_usage_0|
|A|NA/16#77|cross.json|擴大 · cross.usage.1|test_NA_16_77_cross_usage_1|
|A|NA/16#78|cross.json|不可用 · cross.not_run|test_NA_16_78_cross_not_run|
|A|NA/16#79|cross.json|題庫版本 · cross.history|test_NA_16_79_cross_history|
|A|NA/16#80|twin.json|九格 · twin.grid|test_NA_16_80_twin_grid|
|B|NA/16#81|twin.json|重建日期 · twin.recorded|test_NA_16_81_twin_recorded|
|B|NA/16#82|twin.json|跳過恢復 · twin.opened|test_NA_16_82_twin_opened|
|B|NA/16#83|twin.json|三時期 · twin.future|test_NA_16_83_twin_future|
|B|NA/16#84|action.json|三版本 · action.stages|test_NA_16_84_action_stages|
|B|NA/16#85|action.json|助手紀錄 · action.helper|test_NA_16_85_action_helper|
|B|NA/16#86|action.json|改期 · action.revised|test_NA_16_86_action_revised|
|B|NA/16#87|action.json|期限矛盾 · action.conflict|test_NA_16_87_action_conflict|
|B|NA/16#88|action.json|經歷計次 · action.unique|test_NA_16_88_action_unique|
|B|NA/16#89|panel.json|多因素 · panel.attributes.1|test_NA_16_89_panel_attributes_1|
|B|NA/16#90|panel.json|單因素 · panel.attributes.0|test_NA_16_90_panel_attributes_0|
|B|NA/16#91|gate.json|投影 · gate.protection|test_NA_16_91_gate_protection|
|B|NA/16#92|decisions.json|五途徑 · decisions.matrix|test_NA_16_92_decisions_matrix|
|B|NA/16#93|gate.json|停用再開 · gate.invalidated|test_NA_16_93_gate_invalidated|
|B|NA/16#94|panel.json|新建 · panel.from_review|test_NA_16_94_panel_from_review|
|B|NA/16#95|panel.json|後續核驗 · panel.follow|test_NA_16_95_panel_follow|
|A|NA/16#96|cross.json|先列後派 · cross.plan|test_NA_16_96_cross_plan|
|B|NB/01#1|habits.json|撤權先後 · habits.lock|test_NB_01_1_habits_lock|
|B|NB/01#2|habits.json|提交補發 · habits.lock.2|test_NB_01_2_habits_lock_2|
|B|NB/01#3|habits.json|補發受限 · habits.recovered_restricted|test_NB_01_3_habits_recovered_restricted|
|B|NB/02#1|habits.json|核心重讀 · habits.mismatch|test_NB_02_1_habits_mismatch|
|B|NB/02#2|habits.json|未知規則 · habits.unregistered|test_NB_02_2_habits_unregistered|
|B|NB/02#3|habits.json|桌面限定 · habits.cli_block|test_NB_02_3_habits_cli_block|
|B|NB/02#4|habits.json|五操作 · habits.cli_allowed|test_NB_02_4_habits_cli_allowed|
|B|NB/02#5|habits.json|原樣留存 · habits.stored|test_NB_02_5_habits_stored|
|B|NB/03#1|habits.json|到期 · habits.cache.0|test_NB_03_1_habits_cache_0|
|B|NB/03#2|habits.json|斷流 · habits.cache.1|test_NB_03_2_habits_cache_1|
|B|NB/03#3|habits.json|倒退 · habits.cache.2|test_NB_03_3_habits_cache_2|
|B|NB/03#4|habits.json|讀前回退 · habits.fallback_order|test_NB_03_4_habits_fallback_order|
|B|NB/03#5|habits.json|七種寫入 · habits.signals|test_NB_03_5_habits_signals|
|B|NB/04#1|gate.json|待啟動 · gate.waiting|test_NB_04_1_gate_waiting|
|B|NB/04#2|gate.json|整批恢復 · gate.recovered|test_NB_04_2_gate_recovered|
|B|NB/04#3|gate.json|啟動冪等 · gate.idempotent|test_NB_04_3_gate_idempotent|
|B|NB/04#4|gate.json|撤一份 · gate.remaining|test_NB_04_4_gate_remaining|
|B|NB/05#1|gate.json|查得三態 · gate.lookup|test_NB_05_1_gate_lookup|
|B|NB/05#2|gate.json|保證查無 · gate.lookup.3|test_NB_05_2_gate_lookup_3|
|B|NB/05#3|gate.json|無保證 · gate.lookup.4|test_NB_05_3_gate_lookup_4|
|B|NB/05#4|gate.json|待本人 · gate.lookup.5|test_NB_05_4_gate_lookup_5|
|B|NB/05#5|gate.json|未知費用 · gate.unknown|test_NB_05_5_gate_unknown|
|B|NB/05#6|gate.json|停用整組 · gate.resolve|test_NB_05_6_gate_resolve|
|B|NB/06#1|gate.json|重授權 · gate.renewed|test_NB_06_1_gate_renewed|
|B|NB/06#2|gate.json|無事件到期 · gate.expired|test_NB_06_2_gate_expired|
|B|NB/06#3|gate.json|降級 · gate.downgrade|test_NB_06_3_gate_downgrade|
|B|NB/06#4|gate.json|無關撤回 · gate.unrelated|test_NB_06_4_gate_unrelated|
|B|NB/07#1|gate.json|四處身份 · gate.missing|test_NB_07_1_gate_missing|
|B|NB/07#2|gate.json|自動轉移 · gate.automatic|test_NB_07_2_gate_automatic|
|B|NB/07#3|gate.json|繼承角色 · gate.inherited|test_NB_07_3_gate_inherited|
|B|NB/08#1|gate.json|部分揭開 · gate.protection.0|test_NB_08_1_gate_protection_0|
|B|NB/08#2|gate.json|查無 · gate.protection.1|test_NB_08_2_gate_protection_1|
|B|NB/08#3|gate.json|未答不開 · gate.opened|test_NB_08_3_gate_opened|
|B|NB/08#4|gate.json|三公開事件 · gate.public|test_NB_08_4_gate_public|
|B|NB/09#1|rounds.json|方式隔離 · rounds.isolated_modes|test_NB_09_1_rounds_isolated_modes|
|B|NB/09#2|rounds.json|交換預設 · rounds.default|test_NB_09_2_rounds_default|
|B|NB/09#3|rounds.json|支間不可見 · rounds.independent|test_NB_09_3_rounds_independent|
|B|NB/09#4|rounds.json|獨立暫停 · rounds.paused_others|test_NB_09_4_rounds_paused_others|
|B|NB/10#1|gate.json|未註冊 · gate.owner_denied|test_NB_10_1_gate_owner_denied|
|B|NB/10#2|gate.json|停用三操作 · gate.allowed|test_NB_10_2_gate_allowed|
|B|NB/10#3|gate.json|省略歸屬 · gate.absent|test_NB_10_3_gate_absent|
|B|NB/10#4|gate.json|十一入口 · gate.owner_denied|test_NB_10_4_gate_owner_denied|
|B|NB/11#1|twin.json|預覽零版 · twin.preview_versions|test_NB_11_1_twin_preview_versions|
|B|NB/11#2|twin.json|未決阻擋 · twin.pending|test_NB_11_2_twin_pending|
|B|NB/11#3|twin.json|快照變更 · twin.stale|test_NB_11_3_twin_stale|
|B|NB/11#4|twin.json|排除傳遞 · twin.excluded|test_NB_11_4_twin_excluded|
|B|NB/11#5|twin.json|續跑去重 · twin.rerun|test_NB_11_5_twin_rerun|
|B|NB/12#1|action.json|否定對 · action.checks.0|test_NB_12_1_action_checks_0|
|B|NB/12#2|action.json|否定錯 · action.checks.1|test_NB_12_2_action_checks_1|
|B|NB/12#3|action.json|否定未知 · action.checks.2|test_NB_12_3_action_checks_2|
|B|NB/12#4|action.json|持續對 · action.checks.3|test_NB_12_4_action_checks_3|
|B|NB/12#5|action.json|持續錯 · action.checks.4|test_NB_12_5_action_checks_4|
|B|NB/12#6|action.json|持續未知 · action.checks.5|test_NB_12_6_action_checks_5|
|B|NB/12#7|action.json|停止對 · action.checks.6|test_NB_12_7_action_checks_6|
|B|NB/12#8|action.json|停止錯 · action.checks.7|test_NB_12_8_action_checks_7|
|B|NB/12#9|action.json|停止未知 · action.checks.8|test_NB_12_9_action_checks_8|
|B|NB/12#10|action.json|停止重啟 · action.restart|test_NB_12_10_action_restart|
|A|NB/13#1|cross.json|無參照 · cross.statuses.0|test_NB_13_1_cross_statuses_0|
|A|NB/13#2|cross.json|未運行 · cross.not_run|test_NB_13_2_cross_not_run|
|A|NB/13#3|cross.json|各格摘要 · cross.inputs_different|test_NB_13_3_cross_inputs_different|
|A|NB/13#4|cross.json|輸入不符 · cross.statuses.2|test_NB_13_4_cross_statuses_2|
|A|NB/13#5|cross.json|洩題未評 · cross.statuses|test_NB_13_5_cross_statuses|
|A|NB/13#6|cross.json|共同有效 · cross.valid_only|test_NB_13_6_cross_valid_only|
|C|R17.05/real_reviewers|acceptance/p15.json|維持延後|Ledger.test_deferred|
|C|R17.10/real_history|acceptance/p15.json|維持延後|Ledger.test_deferred|
|C|R17.12/real_old_model|acceptance/p15.json|維持延後|Ledger.test_deferred|
