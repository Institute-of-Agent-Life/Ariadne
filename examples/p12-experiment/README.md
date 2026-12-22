# P12 合成實驗

本目錄的研究、資料、案例、模型輸入和結果全部為合成。研究識別為 speed，synthetic 為 true。沒有接觸被試、付款、採納研究結論或開啟真實封存資料。

## 執行

在倉庫根目錄使用已安裝的 Go 工具鏈及 Python 標準庫。測試會在各自的暫存目錄建立需要的執行檔，完成後自動刪除。缺工具即失敗。

~~~sh
export TMPDIR="$(mktemp -d)"
export GOTOOLCHAIN=local GOPROXY=off GIT_OPTIONAL_LOCKS=0 TEST_TELEMETRY_DIR="$(mktemp -d)"
d=examples/p12-experiment
/usr/bin/python3 -I "$d/generate.py"
/usr/bin/python3 -I "$d/check.py"
/usr/bin/python3 -I "$d/acceptance/check.py"
for f in "$d"/test_*.py; do /usr/bin/python3 -I "$f" -v || exit 1; done
~~~

可將上述解譯器換成 /opt/anaconda3/bin/python3。P01 測試內封存的分析命令始終是 /usr/bin/python3 -I analyze.py。CI 只讀正式樣例。generate.py 先在記憶體構造整套合成資料，在首次寫入前核對兩支腳本、當次構造的來源、引用、事件次序及既有檔案，任何不一致都在寫入前停止。重建答案只用 generate.py。check.py 從本目錄讀取 JSON 和 CSV，先驗結構、premises.py 的固定值、列舉、引用與關係，再呼叫 design.py、simulate.py、verify.py 獨立推導。每個檔案有自己的語義普查，不共用其他副本的命中。答案不保存供比對的輸入摘要。情境名稱、分組名稱、名單、回放次序和種子對照值用來定位推導結果。

## 檔案與欄位

|檔案|欄位、取值和例子|
|---|---|
|design.json、variants.json、warm.json、skill.json|path 是由 speed 到 intention 的節點序列。factors 列 node、kind、levels，每個水平有 id、operation、element。兩個模型列 nodes、edges 和 mediator。variants 的 change 把 urgency 從 measured 改為 manipulated。delete 指定移除 fast-high。groups 的 n 是試算人數，price_micros、fixed_micros 是整數。graph_n 只供參考，planned_n 為 null。predictions 的 observation、item、column 連到兩機制的 expected，取 +、−、0 或 unspecified。duplicate 記來源。order 是實際作答順序。|
|material.json|versions 按順序保存 text 和顯示 order。tone 的 by 與 quote 標記原句。速度改動為 5 天至 1 天，語氣誤改為「快點！」。|
|power.json|ratio、loss、free、small、tight 為五組假設。r 是既約隊數比，m 是隊內人數，rho、variance 為組內相關和個人總變異數。alpha、power、delta 為顯著水準、功效和目標差。team_loss、person_loss 分層計算。fixed、team、person、budget 以微單位計價。min_units 和 max_units 界定可行集合。|
|analysis.json、alternative.json|兩個固定版本的分析設定。primary 以 y、fast、difference 及 sides 指定主要檢驗，分別為雙尾和單尾。decl 記公式、樣本、引擎和輸出。manifest 是 P01 模板，輸入摘要待綁定。study、kind、id、version、sha256 指向本目錄同名版本檔，版本不可變者 version 為 0。|
|simulation.json、alt_plan.json|analysis 引用各自的分析。generator.params 指定隊數、隊員、噪聲、團隊效應及尾端。scenarios 每列含 id、kind、params、truth、expected、gate。precision 含最少有效數、無效率上限與停止精度，caps 含次數、費用與時間上限。|
|simulation_result.json、alt_result.json|simulated 為 true。plan、analysis 指向各自版本。cells 列 condition、mechanism、有效數、判對、判錯、未定、比率、99% 區間和 threshold。scenarios 按 id 核對 kind、stop、valid、reps、power、mc_se 與 verdict。總結論重算全部 gate。|
|trials.json|controls 為情境和重複序號。negative、equivalence 是判定輸入。short、deepen、interrupted 是重複數和可續跑序號。omitted 是未覆蓋種類。vector 列術語和機制，conditions 的 reports 每列為兩個估計和頻數。bad_script 指向故意高估的腳本。|
|units.csv、assignment.csv|observe_unit 如 T02-2，assign_unit 如 T02，group 為 fast 或 slow。每個鍵恰一列。|
|received.csv、attrition.csv|按隊記 received、UTC at 和 reason，按人記 stage 與 reason。T03 漏接處置，T02-2 接受後失訪。|
|formal.csv、simulation.csv、failed.csv、independent.csv|observe_unit、y。空值為結果缺失。前三份分別是合成正式資料、合成模擬資料和全缺失的失敗輸入。C 的鍵前綴為 C-。|
|launch.json、received.json、experiment.json、recruit.json、pay.json|分配種子、方法、材料、處理承諾、review 和檔案摘要。experiment 的 decisions 引用 recruit、pay 的 scope、amount_micros、by、reason。系統不會執行。swap 是待對調的兩隊，submitted_exclusion 為事後要求排除的隊。imputation 記 seed 和 draws。received 引用啟動版本及兩張曝光表。|
|pilot.json、alignment.json、domain.json、domain_confirmed.json、overlap.json|issue、change、next_version 記理解錯誤和材料修正。以研究者確認的 domain 對不同 batch 的 keys 和 explore 鍵先 casefold 再比對。兩筆決定以 target、basis、value、by、at 綁定鍵域和已知預試重疊。alignment 的 findings 列出人群、操作、測量、時間、估計目標、結果種類和支持範圍。|
|source.json、snapshot.json|合成資料集以 as_of、count_basis、deleted、items_sha256、n 描述這次取樣。快照固定來源、files 的 path、size、sha256 和排序後單位鍵的 keys_sha256。|
|hypothesis.json、blind.json、protocol.json、authorization.json|假設的 statement 和 direction、要求的輪次與席位由方案引用。方案有 schema、origin、hypothesis、design、arms、data、launch、received、stop_rule、caps、reveal、amends、pilot_overlap 與 revision_criteria。每支綁 analysis 和 simulation_result。授權另記 op、by、purpose、arm、摘要引用及 caps。|
|story.json|events、abandon、retry 是三次獨立回放。recovery 為各中斷的事件前綴、live、lock_free、readable。事件有 seq、at、op、by，狀態查看另帶 slot。order 記鎖定、揭曉與修訂。participants、actors、views、exposures、external、exposure 指定參與、查看與延遲補登。revision.result 逐支引用已結算報告或為 null。rounds 是無關輪次反例。reveal_log 依次保存席位提交、輪次展開、兩次集合解除與資格確認，最後一項綁定先前查看的摘要與理由。changes、correction、requests、operations、candidate 為替換、錯版、重送和拒絕輸入。|
|authorization_alt.json、authorization_retry.json|與 authorization.json 相同欄位。三份各給一次、100 微單位、11 分鐘。alt 用另一分析。主支重新授權內容相同但識別不同。authorize 與 dispatch 都用原始檔的 Ref。結算按 request_id 關聯派發，done 另帶報告 Ref 或 null。|
|sealed_sets.json|snapshot 綁定快照。sets 以 set、owner、items 記集合與單位。judgments 和 labels 含正式鍵，elsewhere 的 T99-1 不在其中。|
|main_report.json、alt_report.json|arm、analysis、snapshot 固定報告歸屬。main 的 basis 為 real_run，合成資料經真實基準執行，逐欄核對 estimate、se、ci_low、ci_high、n。alt 的 basis 為 synthetic，估計 −2 只示範相反結果的改判，未執行，其他四個數值皆為 null。|
|submissions.json|complete_case、impute 各交 population，逐個 observe_unit 比對原始分組、納入及缺失。插補另附 config 的 seed、draws 及按 observe_unit、draw 識別的 imputations。T02-2 的兩抽均為 7。插補只核對合成提交，沒有運行報告。|
|twins.json|pairs 的鍵為 Q9072 至 Q9081，每對相同 slot，direction 分別為 −1 和 1。另給 elapsed 秒、statuses、ordinary_at、publish_minutes、published_n、protected 和測試代號 token。|
|analyze.py、inflated.py|分析腳本讀 input.csv、units.csv、assignment.csv，寫 out 下的 estimate.txt、sample.csv、population.csv、model.json。population 的 included、excluded_by、outcome_missing、imputed 逐人核對。錯誤腳本刻意加 2。|
|expected.json|design、power、population、simulation、visibility、protocol 六個推導結果。population.main_analysis 列 missing、included、imputed。protocol.cost_retry 列 allowed、reasons，區分同號衝突與次數用盡。固定值精確比較，計算值的絕對容差為 1e-10。真實 P01 模板容差為 1e-9。|
|acceptance/|scope.json 固定範圍、required_kinds 和測試身份。p12.json 以 final、items、synthetic、evidence 記狀態。fixture.json 獨立釘住每輪必跑的 Python 身份。check.py 驗清單或結果。timing.py 在獨立測試中顯示每個測試耗時。|

## 第 10 節對照

① 現在可執行，② 由獨立核對器固定預期，③ 驗收清單。② 不代表產品核心或桌面已驗收。表內測試以類別省略的方式列出，完整檔名與類別見 acceptance/fixture.json。

|驗證、條目|輸入|核對器斷言|測試與反例|
|---|---|---|---|
|① 重建與解析|generate.py、expected.json|逐位元組重建，破壞來源零寫入，拒絕重複鍵、重複欄與異常數字|test_generate、test_parsers、test_answers|
|① 正式及模擬基準|formal.csv、simulation.csv、analysis.json|兩次 run 退出 0、succeeded，compare 退出 0、reproduced 為 true。驗所有產物，改分組再復原|test_formal、test_simulation、test_bad_decimal|
|① 錯誤及中斷輸入|inflated.py、failed.csv|高估腳本退出 0、succeeded，估計被拒。全缺失 run 退出 1、failed，estimate 退出 7，stderr 含 low_quality: no valid responses，無估計|test_bad_script、test_script_failure|
|② T05、R12.01–04|design.json|2 組拆 4 組，刪 1 格後主效應與交互缺對照，成本 300、500、400。圖中 240 不填入 planned_n|test_design、test_input_controls、test_rebinding|
|② R12.02、T05|design.json|共有、相異、未指定和兩者皆不支持。去重後不可靠複製題項或一次相關辨別|test_design、test_predictions|
|② R12.05–06|material.json、design.json|逐字差與五種計數差，原句語氣、回憶及提示時點|test_design、test_input_controls|
|② R12.07、Q342、V202、§0.14|power.json、units.csv|0.036、1:2、2:3、整隊取整、預算互逆、零邊際、低於 10 隊|test_power、test_power_domain|
|② R12.08–09、V202、§0.9–11|simulation.json、trials.json|零與已知、缺失、低質量、不平衡、漏測、錯誤腳本、同類混合、全部 fails、不足數和續跑|test_simulation、test_noise_and_attrition、test_gate_and_stops|
|② R12.08–09、§0.11–13|trials.json|三組種子、負向單尾、400 與 600、零有效 1000、等價優先、兩觀測整體分類|test_seed_controls、test_precision_and_equivalence、test_two_mechanisms|
|② R11.02–04、§0.9–10|analysis.json、alt_plan.json、兩份結果和 protocol.json|兩支各自綁定。拒絕 A 的結果用在 B，拒絕覆寫主要比較和鎖後修改|test_protocol、test_input_controls|
|② R11.03、V300、Q1322、Q9072–81、§0.2–4|twins.json|逐通道驗原始不同及中性相同。599、601 秒夾住普通事件，成功與失敗同投影，封存優先|test_twins、test_input_controls、test_visibility_and_order|
|② R11.05–07、R11.13、§0.1、7、16|protocol.json、story.json、snapshot.json、independent.csv|同身份換名稱、窗口和標籤仍暴露。A 影響已授權 B，C 保持新樣本。外部查看、延遲匯入和完成後才看|test_exposure、test_validation_context、test_authority|
|② R11.08–09、§0.5–6、9|protocol.json、story.json|資料、程式和額度失效。同大小調包、複製撤回、兩個請求號、手寫 confirm、四個中斷窗口|test_protocol、test_recovery、test_publication_and_retry|
|② R11.10–13、§0.1、7–8|protocol.json、story.json|雙支分次授權、放棄與重新授權。無關輪次不足。錯版和時鐘失信。兩支相反、改門檻、換分析、三種改判|test_protocol、test_order、test_exposure、test_correct_and_reveal|
|② R12.10、R12.13–14、§0.16|pilot.json|兩批同人、探索重疊、預試理解問題、意願與行為分開|test_population、test_domain_and_imputation|
|② R12.11/materials、§0.15|launch.json|研究者兩項決定各自生效，不接受自動產生、助手或推定另一項|test_decisions、test_launch_and_population、test_domain_and_imputation|
|② R12.12、§0.15|分配、映射、曝光、失訪表|逐鍵計算 ITT、依從與失訪、插補和完整案例，拒絕換隊與按曝光冒充主要比較，列明忽略的排除|test_population、test_assignment_inputs、test_launch_and_population、test_domain_and_imputation|
|① 全部合成劇本|premises.py、test_census.py|結構與前提、重綁引用、逐檔逐欄，另取 30 例跨進程|test_premises、test_census、test_subprocess|
|③ 47 項、§0.17|acceptance/|固定身份與範圍，核心、端到端、真實證據、終版及當次結果分開核對|test_pins、test_discovery、test_scope、test_results、test_final_and_real、test_mandatory、test_collector|

## 手算與設定

- 8 隊 × 3 人共 24 人。T03 的 3 人仍在原組，依從人群 21 人，失訪 1 人後完整案例 23 人。T02 的兩名可觀測成員為 6 和 8，兩次隊內平均插補均為 7。分配取 PCG(17,29) 的前 8 個輸出按值排序，前半數為 fast。
- 10 隊 × 5 人、個人變異數 1、組內相關 0.2。設計效應為 1 + 4 × 0.2 = 1.8，組平均變異數為 1.8 / 50 = 0.036。常態雙尾 0.05、功效 0.8，分位數和為 1.959963985 + 0.841621234。
- 1:2 對比變異數為 0.36 × (1 + 1/2) / q。目標 0.4 得 q = ceil(2.801585² × 0.54 / 0.16) = 27，招募 27 + 54 隊，成本 50 + 81 × 20 = 1670，反查 q = 27、差異 0.396204。
- 2:3、個人失訪 20% 後有效 m = 4，變異數為 0.4 × (1/2 + 1/3) / q。q = 17，整隊失訪 15% 後分別為 ceil(34 / 0.85) = 40 與 ceil(51 / 0.85) = 60，成本 2050，反查 0.392300。目標 2 的公式值 2 小於 10，改列最小可行 q = 10 和模擬選項。預算 10 低於最低 650。零邊際成本以 150 隊為限，反查 q = 50。
- 模擬用有限分層噪聲，200 次一批，95% 取正負 1 個標準誤，5% 取正負 2.5 個標準誤。每批以 PCG 的第一個輸出排列重複序號。每組 25 隊、每隊 4 人，團隊與個人噪聲標準差分別為 0.5、1。兩組差異變異數為 2 × (0.25 + 1/4) / 25 = 0.04。缺失四分之一時為 7/150，隊數 25:50 時為 0.03。
- 400 次中雙尾零效應拒絕 20 次，單尾 10 次。已知效應 1 的覆蓋為 380/400，偏差標準誤為 sqrt(505 × 0.04 / 399 / 400)。加 2 的腳本覆蓋為 0。負向 −1.8 小於 −1.644854。0.05 ± 1.644854 × 0.01 落在 ±0.2 內，先判為 0。兩個界限作虛無值，0 作等價功效真值。
- Clopper–Pearson 99% 下限在全符合時為 0.005^(1/M)。400 得 0.9868415461，600 得 0.9912083457。估計情境最少 400 次，零有效到 1000 次停止，每情境硬上限 5000。續跑保留 1、3、4，補 397 次。每機制分別有 360、200、320 次判對，分母皆 400，對 0.8 分別高於、低於和未定。
- 以下以種子 42 將前綴 ariadne.sim/v1、零位元組、8 位元組種子、4 位元組名稱長度、UTF-8 名稱和 8 位元組序號串接。整數均為大端序。SHA-256 前 16 位元組拆成兩個大端序無號整數。

|名稱|UTF-8 位元組數|序號|高 64 位|低 64 位|
|---|---:|---:|---:|---:|
|x1|2|2|18227952306418189918|5672602123879965608|
|x|1|12|3554849375290304412|4128359793818638299|
|負|3|1|6371273306667810522|9086223900882877572|

## 通用函式的直接對照

以下屬於②。測試在 test_revision.py 的 Revision 類別中，直接呼叫推導函式。改答案的測試保留在 test_cases.py，兩組分開計算。表列代表方法。

|情形|合成輸入與判據|獨立方法|
|---|---|---|
|鎖定與方案形狀|contracts.py 逐一解析固定引用。完整方案可鎖，未確認重疊、覆寫、少情境或缺綁定分開拒絕|test_two_lock_scenarios、test_summary、test_override、test_term、test_bind_once、test_received_binding、test_single、test_dual|
|正式資格|verify.py 對照授權檔、confirm、帳、回執與同一請求的內容|test_confirm_shape、test_confirm、test_simulated、test_auth_digest、test_request_content、test_receipt、test_allocate|
|中斷與恢復|story.json 依前綴和監管程序證據區分預留、消耗、複製、啟動後失聯|test_reserve、test_consume、test_copy、test_dead、test_live、test_held_lock、test_revoke、test_reconcile|
|公布與再次請求|主支 12:01 派出，12:12 公布。第一次查看範圍只涵蓋 main-1，12:15 派出的 main-2 在 12:26 公布|test_retry、test_no_peek、test_slot_failed_retry、test_slot_done_retry、test_slot_failed_authorize、test_slot_done_authorize|
|揭曉|分支公布、結算或有證據的釋放後放棄、輪次、封存及研究者的時間限制一起判斷|test_running、test_never_dispatched、test_no_result、test_release_abandon、test_no_live_release、test_absent_after、test_reveal_at、test_reveal_manual、test_sealed、test_round|
|改判與身份|原門檻 1 改 0，沿 amends 檢查標準和結果，另一分支報告值相反|test_wrong_lineage、test_empty、test_mechanical、test_judgment、test_unbound_confirmation、test_other_criterion_arm、test_adopt、test_no_protocol_decisions、test_criterion_analysis、test_revision_both、test_order_gap|
|暴露|系統與人工按同一鍵域比對。鍵相交，且內容含結果變量、主要比較或由兩者推出的方向時，影響資格。各次查看的內容分開建立。只看狀態不影響資格|test_content、test_casefold、test_participant、test_incomplete_log、test_unknown_domain、test_after_completed、test_view_history|
|雙生|twins.json 三組各經十通道、公開游標、補發及七入口。方向、耗時、成敗的八種組合全部交叉。入口逐秒比對成敗兩份回應與副作用，另測 12:03、12:13|test_entry_reveal、test_entry_retry、test_entry_authorize、test_entry_abandon、test_entry_acknowledge、test_entry_stop、test_entry_query、test_early_notice、test_public_gap、test_backfill_time、test_backfill_flag|
|分析與功效|simulate.py 與 design.py 推導各批結算、學生 t、等價兩界、區分向量及可行整數格點|test_cap、test_all_gates_stop、test_threshold、test_df、test_decimal、test_one_boundary、test_equivalence、test_subset、test_report_term、test_min、test_max|
|人群與對齊|曝光、失訪、插補按單位鍵核對。意願和行為分列，研究者保留結論決定權|test_extra_team、test_extra_member、test_impute、test_imputation_unit、test_identical、test_alignment_notice|
|首次生成|① 空目錄注入必測缺漏、重複鍵、壞引用與逆序。錯誤時無 JSON 或 CSV，復原後逐檔同值|test_gate、test_duplicate、test_ref、test_cause、test_generation_actor、test_generation_missing_step、test_generation_direction|
|驗收清單|③ 各測試自建狀態和四類報告，正式狀態不作測試輸入|Acceptance.test_pending、test_partial、test_all_in_round、test_legal_final、test_previous_phase、test_rollback、test_stats_and_identity、test_package_diagnostic|

### 綁定、因果與合法變體

下列測試直接改動輸入。引用重綁按 study、kind、id、version 定位，核對原始位元組摘要。判定在停用合成前提後執行。拒絕、改判、等價分別表示具名拒絕、合法輸入導致結論改變、合法輸入保留結論。

|驗證、條目|輸入及推導依據|代表方法與類別|
|---|---|---|
|② R11.04、R12.08|simulation_result、alt_result 按計畫重跑各批和六格。估計誤差與固定低品質失敗分開檢查|拒絕 test_zero_all_rejected、test_invalid_share、test_five_cells_missing、test_stop_contradiction、test_bad_share|
|② R11.04、R12.11|launch、received 的完整表集、抽取欄位、決定不晚於鎖定|拒絕 test_partial_exploration、test_assignment_pointer、test_extract_se_column、test_overlap_after_lock。等價 test_assignment_rename|
|② R11.08–09|authorization 原件與帳、工作、運行、回執逐項一致。重送先比較內容再檢查該份授權|等價 test_auth_order、test_auth_retry_order。拒絕 test_run_absent、test_auth_expanded、test_repeat_auth。改判 test_request_reason、test_other_arm_request|
|② R11.09|recovery 以實際事件前綴辨認中斷。兩項停止證據都可核實才退回|改判 test_live_null。拒絕 test_consume_absent、test_receipt_cost_negative|
|② R11.10|reveal_log 的五項證據與快照交集。席位、輪次、解除、確認缺一即停|拒絕 test_missing_submission、test_missing_open、test_missing_judgments、test_missing_labels、test_missing_ack、test_unrelated_set|
|② R11.12|已結算報告與研究者肯定決定。無結果時可以揭曉，機械標準為空|改判 test_failure_main、test_failure_alt、test_se_missing、test_alt_rebound。拒絕 test_workflow_unsettled、test_swap_reports|
|② R11.05–07|domain、experiment、story 按來源、內容與完整對比判讀樣本、結果與判斷|改判 test_no_domains、test_contrast_identity、test_status_only。拒絕 test_unknown_corrector|
|② V300、Q1322|twins 的方向、成敗、耗時共同驅動 0 至 661 秒的通道和入口，日誌逐前綴核對，僅第 660 秒發一次通知|拒絕 test_notify_minus_one、test_failure_notice_658、test_failure_with_time、test_count_bytes、test_prefix_visible|
|② R12.09|trials 每 200 次檢查首次停止點，固定模式只判 600 次|改判 test_prefix_401。拒絕 test_prefix_800、test_null_min_share|
|② R12.02、R12.07|design 和區分率共用群組及最小識別。單尾功效須大於 α，雙尾須大於 α/2|等價 test_group_order。拒絕 test_group_transform、test_power_equal_one、test_power_equal_two|
|② R12.12|submissions 由主支的分析決定，23 個完整案例或插補後 24 人。原報告不可移用|等價 test_draw_order。改判 test_main_imputed。拒絕 test_draw_extra、test_main_borrowed|
|③ R11.04、R12.11|文件內的引用按欄位規定的 kind 解析。不完整的引用也拒絕。先導樣本不可漏報|拒絕 test_page_launch、test_page_other_decision、test_source_batches、test_omitted_pilot。等價 test_disjoint_pilot|
|③ R11.08–09|授權、查看、預留、釋放、結算按同一時間順序重放。派發前看到結果，舊授權即失效，須用新授權。請求編號只預留一次|拒絕 test_view_before_dispatch、test_view_same_grant、test_released_same_request、test_exchanged_retry_grants、test_start_cost、test_receipt_other_request。等價 test_view_after_dispatch、test_view_new_grant|
|③ R11.10、R11.12|封存樣本按鍵域交集重算。報告的來源和人數由該支分析決定。沒有報告時，研究者的判斷不成立|拒絕 test_sealed_other_case、test_alt_real_run、test_adopt_other_study。改判 test_judgment_no_report、test_comparison_only|
|③ R12.02–09|計畫的類型與範圍、通過條件、識別條件各由一個函式判斷。固定次數模式不套用最少有效次數|拒絕 test_no_teams、test_summary_coverage、test_mediator_repeated、test_late_failure_color。改判 test_fixed_min_valid。等價 test_power_above_two|
|③ 重建|generate 在寫檔前獨立核對查看順序、席位、封存樣本、授權次數、請求編號與恢復分支|拒絕 test_generation_late_peek、test_generation_seat、test_generation_set、test_generation_grant、test_generation_request、test_generation_copy_arm|
|① 重建、普查|generate 獨立檢查派發與公布時限、身份、原因和前後順序。普查先驗旁支引用|拒絕 test_generation_alt_time、test_generation_retry_time、test_generation_reason、test_generation_recovery_time、test_generation_revealer、test_generation_outcomes、test_generation_status_order、test_global_hash_collision|
|③ 驗收診斷|同時保留逐項結果、報告錯誤、計數錯誤|拒絕 Acceptance.test_playwright_combined|

### 手算與界限補充

- 最低每組 10 隊時，1:2 的最小格點 q = 10，招募 10、20，成本 50 + 30 × 20 = 650。目標 0.001 所需 q = 4,238,396，超出總上限。預算 650 仍可反查 q = 10。去掉一隊也不能將正查寫成達標。
- 自由度 1 的雙尾 5% 臨界值約 12.7062，20 個絕對值為 2 的統計量在 400 次中無一拒絕。常態臨界值約 1.96，拒絕率為 20/400。等價兩界各有 10/400 向內超過單尾臨界值，真值 0 時 400/400 在界內。
- 設定上限 401，只能開始兩個 200 次的批次。失敗類的下限尚未達標。精度 0.001 時，400 次估計即使表面上符合偏差要求，也要等到精度成立才能判定。

### 重現核對

[逐檔欄位表](CENSUS.md) 是普查使用的完整分類和允許清單。每個變異都先更新所有受影響的外層引用。直接呼叫時關閉前提，不把外層摘要拒絕算作推導。逐葉改答案另測。只快取輸入完全相同的計畫與未改變的部分。

另執行 `python3 -I examples/p12-experiment/freeze.py`。它在專屬副本按原函式定義逐個替換回傳值，重載所有直接呼叫的模組。原實作必須先通過，之後只計 Influence 的同名成對對照在漏拒絕或結論不變時出現的斷言失敗。只啟動生成器的測試在替換前跑一次。測試結果和正式驗收證據分開。

## 待整合者確認

- 此處用扁平檔名保存單一合成版本，操作劇本是送入推導的情境資料。正式工作區的版本儲存、鎖、令牌、P04 收據、真實 P12 執行事件和桌面投影待產品整合測試。時鐘、失敗和外部查看均為合成事件。
- 分配的 PCG 初值與排序方式、隊內平均插補、材料計數的中文標點和稱謂詞表、有限噪聲分布及自訂報告欄位是本例的選擇。模擬批次是獨立數值推導，沒有對每次重複建立 P01 運行。兩種口徑的比較使用主支的基準報告與備選支的合成估計。
- 正式清單的產品身份是預定名稱。最終階段前置集合暫列 p10 和 p11。帶 --results 的整合檢查在同次 CI 收集四類結果後執行。單獨檢查只驗結構。合成測試報告不作產品證據。

## 產品驗收身份對照

全部待實作。core 使用 Go，套件前綴為 github.com/Institute-of-Agent-Life/Ariadne/internal/。e2e 使用 Playwright，檔案一律為 desktop/e2e/p12.spec.ts。兩類測試各自核對右欄所列情形。實際結果以同一次 CI 的四份報告為準。

|子項|core 套件|core 測試名|e2e 測試名|各自的斷言或操作|
|---|---|---|---|---|
|R11.02|verify|TestP12_R11_02_NewBranch|P12 R11.02 NewBranch|保留探索來源並檢出共用樣本|
|R11.03|verify|TestP12_R11_03_BlindCases|P12 R11.03 BlindCases|雙區並列時盲序不受結果影響|
|R11.04|verify|TestP12_R11_04_FrozenProtocol|P12 R11.04 FrozenProtocol|鎖定後改動須另立版本。設定 A 通過而分支用 B、方案覆寫 primary 都拒絕|
|R11.05|verify|TestP12_R11_05_Isolation|P12 R11.05 Isolation|身份與翻譯同源證據不全時顯示未核實|
|R11.06|verify|TestP12_R11_06_ExposureIdentity|P12 R11.06 ExposureIdentity|改名換窗口後仍追蹤暴露。已完成才暴露不重跑，確認資格後才能揭曉|
|R11.07|verify|TestP12_R11_07_PeekImpact|P12 R11.07 PeekImpact|先提示並記錄影響再開放內容。狀態查看先留暴露，未揭曉不准利用重試分辨成敗|
|R11.08|verify|TestP12_R11_08_Readiness|P12 R11.08 Readiness|準備頁不開啟封存內容。事前代號及公開摘要不受結果影響，同大小替換在複製時拒絕|
|R11.09|verify|TestP12_R11_09_Binding|P12 R11.09 Binding|派發前差異令原授權失效。單次預留防雙發，驗四個恢復窗口及複製撤回，手寫 confirm 無效|
|R11.10|verify|TestP12_R11_10_Reveal|P12 R11.10 Reveal|揭曉雙支偏離但不採納。無關輪次與尚封存集合不解鎖，放棄及重新授權分列|
|R11.11|verify|TestP12_R11_11_CorrectVersion|P12 R11.11 CorrectVersion|錯版保留並重算修正資格|
|R11.12|verify|TestP12_R11_12_Criterion|P12 R11.12 Criterion|依條件身份與先後分列三種改判。延遲匯入、時鐘待核、同文換分析及改門檻分別判定|
|R11.13|verify|TestP12_R11_13_SharedExposure|P12 R11.13 SharedExposure|共用快照影響 B 而 C 不變|
|R12.01|design|TestP12_R12_01_SourcePath|P12 R12.01 SourcePath|回到原邊並標示缺口|
|R12.02|design|TestP12_R12_02_Predictions|P12 R12.02 Predictions|共同與區分預測及相容結果。兩個區分觀測以完整向量計分|
|R12.03|design|TestP12_R12_03_Cells|P12 R12.03 Cells|移除一格後重算對照與成本|
|R12.04|design|TestP12_R12_04_Moderator|P12 R12.04 Moderator|測量改操縱後拆組|
|R12.05|design|TestP12_R12_05_Tone|P12 R12.05 Tone|保留原句並定位額外語氣差|
|R12.06|design|TestP12_R12_06_Timing|P12 R12.06 Timing|列出提示效應與回憶報告|
|R12.07|design|TestP12_R12_07_Power|P12 R12.07 Power|團隊設計效應與可行預算互逆。檢查零邊際成本和每組不足十隊|
|R12.08|simulate|TestP12_R12_08_Gates|P12 R12.08 Gates|核實錯誤分母與同類全過。拒絕全部 fails 和手寫 simulated，等價兩界及真值零各驗一次|
|R12.09|simulate|TestP12_R12_09_Resume|P12 R12.09 Resume|續跑不重複計費且達精度停止。400 次全符合加深到 600，零有效到 1000 次停止|
|R12.10|design|TestP12_R12_10_Pilot|P12 R12.10 Pilot|預試樣本相交阻止未確認鎖定。兩批同一人、鍵域未知和研究者確認重疊分列|
|R12.11/materials|design|TestP12_R12_11_materials_RecruitPayIndependent|P12 R12.11/materials RecruitPayIndependent|材料、分配、腳本、資料承諾及審查逐項核對。確認設計、清單完整、審查通過皆不自動決定。僅研究者可分別記錄 recruit 與 pay，拒絕助手及互相推定，明示系統不會執行|
|R12.12|design|TestP12_R12_12_Assigned|P12 R12.12 Assigned|人群逐鍵核對，曝光比較不得冒充原分配。換兩隊、個人失訪及不依從排除逐鍵核對|
|R12.13|design|TestP12_R12_13_Alignment|P12 R12.13 Alignment|意願與行為分開解讀|
|R12.14|design|TestP12_R12_14_Comprehension|P12 R12.14 Comprehension|理解失敗只重做材料|
|T05/speed-urgency-measured|design|TestP12_T05_speed_urgency_measured_Measured|P12 T05/speed-urgency-measured Measured|測得緊迫性保留兩組|
|T05/urgency-manipulated|design|TestP12_T05_urgency_manipulated_Crossed|P12 T05/urgency-manipulated Crossed|操縱緊迫性列出四格|
|T05/missing-cell|design|TestP12_T05_missing_cell_MissingCell|P12 T05/missing-cell MissingCell|缺少一格失去交互|
|T05/duplicated-item|design|TestP12_T05_duplicated_item_CopiedItem|P12 T05/duplicated-item CopiedItem|複製題項無法區分|
|T05/planned-n-blank|design|TestP12_T05_planned_n_blank_BlankN|P12 T05/planned-n-blank BlankN|圖中人數不預填|
|V202|simulate|TestP12_V202_TeamCounts|P12 V202 TeamCounts|隊數與人數分列且保留失敗與未覆蓋|
|V300|verify|TestP12_V300_HiddenStatus|P12 V300 HiddenStatus|方向、耗時及成敗雙生輸出一致。599 和 601 秒間的普通事件不跳號，揭曉後補發|
|Q342|design|TestP12_Q342_AssignmentUnit|—|功效以獨立隊數計|
|Q1322|verify|TestP12_Q1322_NeutralView|—|揭曉前只允許白名單|
|Q9072|verify|TestP12_Q9072_Color|P12 Q9072 Color|色標只隨階段改變|
|Q9073|verify|TestP12_Q9073_FileSize|P12 Q9073 FileSize|省略檔案大小|
|Q9074|verify|TestP12_Q9074_Order|P12 Q9074 Order|順序依鎖定次序|
|Q9075|verify|TestP12_Q9075_Notification|P12 Q9075 Notification|固定公布時間與通知|
|Q9076|verify|TestP12_Q9076_SharedNote|P12 Q9076 SharedNote|共享便箋命中後扣留|
|Q9077|verify|TestP12_Q9077_Arrow|P12 Q9077 Arrow|箭頭不洩露方向|
|Q9078|verify|TestP12_Q9078_Count|P12 Q9078 Count|只顯示事前公布人數|
|Q9079|verify|TestP12_Q9079_Judgment|P12 Q9079 Judgment|他人封存判斷拒絕讀取|
|Q9080|verify|TestP12_Q9080_Role|P12 Q9080 Role|不顯示支持者|
|Q9081|verify|TestP12_Q9081_ErrorLog|P12 Q9081 ErrorLog|日誌不顯示統計與耗時|

## 合成對照身份

全部位於 test_revision.py 的 Revision 類別。各項仍需前表指定的產品身份。

|子項|本輪新增的方法|斷言|
|---|---|---|
|R11.02|test_previously_exposed|已看過共同結果，驗證資格降為重疊|
|R11.03|test_outcome_order|盲序在成功與失敗時相同|
|R11.04|test_override、test_analysis_swap|拒絕覆寫主要項或混用分析與模擬|
|R11.05|test_incomplete_log、test_confirmation_target|記錄缺段時無法核實資格。鍵域確認須指到本鍵域|
|R11.06|test_rename、test_window、test_reset、test_after_completed|改名、窗口、標籤或完成後才看都保留暴露|
|R11.07|test_no_peek、test_status_only|公布後未確認狀態前不得重派。查看狀態不等同看到估計|
|R11.08|test_same_size|同大小變更在複製時才檢出|
|R11.09|test_confirm、test_exhausted、test_consume、test_copy、test_dead、test_reserve、test_auth_order、test_grants_separate|正式綁定、額度與四種中斷各按帳本判定。重排主授權的鍵只更新該身份的引用。查看後以新授權派發並分帳|
|R11.10|test_unrelated、test_never_dispatched、test_no_result、test_missing_labels|所需席位、放棄與無結果結算共同約束揭曉。缺少快照內的集合解除證據時阻止揭曉|
|R11.11|test_wrong_version|保留錯版並標註共同暴露|
|R11.12|test_criterion_threshold、test_revision_both、test_delayed_import、test_failure_main|門檻、舊新標準並列與延遲匯入分別核時。無可信主支報告時改判未定|
|R11.13|test_viewer_only、test_casefold|只有身份相同不足以判重疊，同人異形鍵可相交|
|R12.01|test_design_term|路徑主要對比須與分析項相符|
|R12.02|test_shared、test_subset、test_group_order|共同預測及缺少區分觀測不得判對。去重代表不隨列次序改變|
|R12.03|test_deleted_cell|缺格列出失去的對照與成本|
|R12.04|test_swap|因子次序不改變拆組|
|R12.05|test_tone|原句語氣變動獨立標示|
|R12.06|test_prompt、test_recall|檢查提示效應與刺激後回憶|
|R12.07|test_inverse、test_free、test_power_low|正反查互逆與零邊際成本。分組功效拒絕負的可識別差異|
|R12.08|test_mixed、test_all_fails、test_df、test_invalid_share|同類一敗、全失敗計畫及有限自由度的判定。無效率超限的摘要不得鎖定|
|R12.09|test_interrupted、test_cap、test_prefix_401|不足精度與批次上限不能通過。未完成批次不能通過|
|R12.10|test_lock、test_unknown_domain_lock、test_two_lock_scenarios|預試鍵重疊須有決定，鍵域不明則未核實|
|R12.11/materials|test_auto_decision、test_assistant_decision、test_single_decision|兩項決定各自生效，拒絕自動或助手代決|
|R12.12|test_received_primary、test_swap_teams、test_imputation_draw、test_main_imputed|按曝光冒充分配、互換隊伍及缺插補抽次均拒絕。由主分析重建插補人群|
|R12.13|test_intention、test_alignment_notice|意願資料不推翻行為關聯|
|R12.14|test_pilot|理解失敗只重做材料|
|T05/speed-urgency-measured|test_measured|測得特徵不增加組別|
|T05/urgency-manipulated|test_swap|改為操縱後依水平拆為四格|
|T05/missing-cell|test_deleted_cell|移除一格後失去完整對照|
|T05/duplicated-item|test_copy_item|複製同一題不增加獨立觀測|
|T05/planned-n-blank|test_planned|圖中人數不預填|
|V202|test_missing_gate|必測種類缺少時無法通過|
|V300|test_public_gap、test_prefix_visible|公開事件連號。公開日誌各前綴隱藏完成事件|
|Q342|test_variance|以隊為分配單位只套用一次設計效應|
|Q1322|test_internal_digest|中性輸出不帶受保護摘要|
|Q9072|test_outcome_color、test_elapsed_color、test_failure_with_time|顏色不得隨成敗或耗時改變。含耗時的失敗紀錄不得變色|
|Q9073|test_outcome_size、test_elapsed_size|檔案大小不得隨成敗或耗時改變|
|Q9074|test_outcome_order、test_elapsed_order|排序不得隨成敗或耗時改變|
|Q9075|test_outcome_notification、test_elapsed_notification、test_failure_notice_658|通知時機不得隨成敗或耗時改變。失敗支在公布前兩秒不得發通知|
|Q9076|test_outcome_note、test_elapsed_note|共享便箋不得隨成敗或耗時改變|
|Q9077|test_outcome_arrow、test_elapsed_arrow|箭頭不得隨成敗或耗時改變|
|Q9078|test_outcome_count、test_elapsed_count|樣本數不得隨成敗或耗時改變|
|Q9079|test_outcome_judgment、test_elapsed_judgment|判斷不得隨成敗或耗時改變|
|Q9080|test_outcome_role、test_elapsed_role|角色不得隨成敗或耗時改變|
|Q9081|test_outcome_log、test_elapsed_log|日誌不得隨成敗或耗時改變|
