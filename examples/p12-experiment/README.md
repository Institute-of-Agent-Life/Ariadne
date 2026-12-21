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

可將上述解譯器換成 /opt/anaconda3/bin/python3。P01 測試內封存的分析命令始終是 /usr/bin/python3 -I analyze.py。CI 只讀正式樣例。generate.py 先在記憶體構造整套合成資料，核對兩支腳本和已有來源，任何不一致都在寫入前停止。重建答案只用 generate.py。check.py 從本目錄讀取 JSON 和 CSV，先驗結構、premises.py 的固定值、列舉、引用與關係，再呼叫 design.py、simulate.py、verify.py 獨立推導。每個檔案有自己的語義普查，不共用其他副本的命中。答案不保存供比對的輸入摘要。情境名稱、分組名稱、名單、回放次序和種子對照值用來定位推導結果。

## 檔案與欄位

|檔案|欄位、取值和例子|
|---|---|
|design.json|path 是由 speed 到 intention 的節點序列。factors 列 node、kind、levels，change 把 urgency 從 measured 改為 manipulated。delete 指定移除 fast-high。groups 的 n 是試算人數，price_micros、fixed_micros 是整數。graph_n 只供參考，planned_n 為 null。predictions 的 observation、item、column 連到兩機制的 expected，取 +、−、0 或 unspecified。duplicate 記來源。order 是實際作答順序。|
|material.json|versions 按順序保存 text 和顯示 order。tone 的 by 與 quote 標記原句。速度改動為 5 天至 1 天，語氣誤改為「快點！」。|
|power.json|ratio、loss、free、small、tight 為五組假設。r 是既約隊數比，m 是隊內人數，rho、variance 為組內相關和個人總變異數。alpha、power、delta 為顯著水準、功效和目標差。team_loss、person_loss 分層計算。fixed、team、person、budget 以微單位計價。min_units 和 max_units 界定可行集合。|
|analysis.json、alternative.json|兩個固定版本的分析設定。primary 以 y、fast、difference 及 sides 指定主要檢驗，分別為雙尾和單尾。decl 記公式、樣本、引擎和輸出。manifest 是 P01 模板，輸入摘要待綁定。study、kind、id、version、sha256 指向本目錄同名版本檔，版本不可變者 version 為 0。|
|simulation.json、alt_plan.json|analysis 引用各自的分析。generator.params 指定隊數、隊員、噪聲、團隊效應及尾端。scenarios 每列含 id、kind、params、truth、expected、gate。precision 含最少有效數、無效率上限與停止精度，caps 含次數、費用與時間上限。|
|simulation_result.json、alt_result.json|simulated 為 true。plan、analysis 指向各自版本。scenarios 按 id 核對 valid、reps、power、mc_se 與 verdict。總結論重算全部 gate。|
|trials.json|controls 為情境和重複序號。negative、equivalence 是判定輸入。short、deepen、interrupted 是重複數和可續跑序號。omitted 是未覆蓋種類。vector 列術語和機制，conditions 的 reports 每列為兩個估計和頻數。bad_script 指向故意高估的腳本。|
|units.csv、assignment.csv|observe_unit 如 T02-2，assign_unit 如 T02，group 為 fast 或 slow。每個鍵恰一列。|
|received.csv、attrition.csv|按隊記 received、UTC at 和 reason，按人記 stage 與 reason。T03 漏接處置，T02-2 接受後失訪。|
|formal.csv、simulation.csv、failed.csv、independent.csv|observe_unit、y。空值為結果缺失。前三份分別是合成正式資料、合成模擬資料和全缺失的失敗輸入。C 的鍵前綴為 C-。|
|launch.json、received.json|分配種子、方法、材料、處理承諾、review 和檔案摘要。decisions 分列 recruit、pay 的 scope、amount_micros、by、reason。系統不會執行。swap 是待對調的兩隊，submitted_exclusion 為事後要求排除的隊。imputation 記 seed 和 draws。received 引用啟動版本及兩張曝光表。|
|pilot.json|issue、change、next_version 記理解錯誤和材料修正。以 domain、batch、normalize 對齊 keys、explore 和正式人群。findings 列出人群、操作、測量、時間、估計目標、結果種類和支持範圍。|
|snapshot.json、protocol.json|前者記合成檔案長度、內容和單位索引摘要。後者為操作劇本。arms 引用分析與模擬結果，data 引用快照。events、abandon、retry 各自按序演練。changes 是單欄替換。actors、views、peek、external、exposure 給查看身份和時序。revision_criteria、revision 給機械條件與結果。correction 分列原選口徑、錯用口徑和已看身份。rounds、sealed 指定未解封限制。requests、operations、interrupt、recovery、candidate 是重送、複製、提前看和中斷輸入。|
|twins.json|pairs 的鍵為 Q9072 至 Q9081，每對相同 slot，direction 分別為 −1 和 1。另給 elapsed 秒、statuses、ordinary_at、publish_minutes、published_n、protected 和測試代號 token。|
|analyze.py、inflated.py|分析腳本讀 input.csv、units.csv、assignment.csv，寫 out 下的 estimate.txt、sample.csv、population.csv、model.json。population 的 included、excluded_by、outcome_missing、imputed 逐人核對。錯誤腳本刻意加 2。|
|expected.json|design、power、population、simulation、visibility、protocol 六個推導結果。固定值精確比較，計算值的絕對容差為 1e-10。真實 P01 模板容差為 1e-9。|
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
|② R11.05–07、R11.13、§0.1、7、16|protocol.json、snapshot.json、independent.csv|同身份換名稱、窗口和標籤仍暴露。A 影響已授權 B，C 保持新樣本。外部查看、延遲匯入和完成後才看|test_exposure、test_validation_context、test_authority|
|② R11.08–09、§0.5–6、9|protocol.json|資料、程式和額度失效。同大小調包、複製撤回、兩個請求號、手寫 confirm、四個中斷窗口|test_protocol、test_recovery、test_publication_and_retry|
|② R11.10–13、§0.1、7–8|protocol.json|雙支分次授權、放棄與重新授權。無關輪次不足。錯版和時鐘失信。兩支相反、改門檻、換分析、三種改判|test_protocol、test_order、test_exposure、test_correct_and_reveal|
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

## 待整合者確認

- 此處用扁平檔名保存單一合成版本，操作劇本是送入推導的情境資料。正式工作區的版本儲存、鎖、令牌、P04 收據、真實 P12 執行事件和桌面投影待產品整合測試。時鐘、失敗和外部查看均為合成事件。
- 分配的 PCG 初值與排序方式、隊內平均插補、材料計數的中文標點和稱謂詞表、有限噪聲分布及自訂報告欄位是本例的選擇。模擬批次是獨立數值推導，沒有對每次重複建立 P01 運行。兩種口徑相反的機械條件用獨立的合成結果測試。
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
