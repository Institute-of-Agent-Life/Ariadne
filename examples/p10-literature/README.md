# P10 合成文獻與模型

全部資料、人物、文章、情境及預期均為合成。這裡有三種驗證。A 可在目前的 CLI 執行，B 是獨立核對器算出的預期，C 是驗收清單。B 沒有執行未完成的核心或桌面功能。C 的 41 個本輪項目均為 pending。

## 本機重現

在倉庫根目錄執行。Python 僅用標準庫。需要本機 Go、/usr/bin/python3 與 Rscript。沒有工具時檢查失敗。重生與運行測試各自建置當前原始碼，運行及輸出副本都在專屬暫存目錄。

```sh
export TMPDIR="$(mktemp -d)"
export GOTOOLCHAIN=local GOPROXY=off GIT_OPTIONAL_LOCKS=0 TEST_TELEMETRY_DIR="$(mktemp -d)"
python3 -I examples/p10-literature/check.py
python3 -I -m unittest discover -s examples/p10-literature -v
python3 -I examples/p10-literature/acceptance/check.py
```

`generate.py` 是唯一寫入 expected.json 的程式。手動重建可執行 `python3 -I examples/p10-literature/generate.py`。測試只在暫存副本重建，逐檔核對 SHA-256。正式檢查先從原始文件、資料和操作推算，再比較答案。檔案身份用 SHA-256，帶小數的估計、標準誤和區間以絕對容差 1e-9 比較。登記的測量欄與計數仍須精確相同。

## 檔案與取值

|檔案|欄位與例子|
|---|---|
|sources/s1.pdf、s7.pdf|標準庫直接寫入單頁 PDF，前者是 Helvetica 的 Tj 行，後者僅有黑白影像 7。check.py 只解析這個子集，掃描值來自 corrected.text。|
|sources/s2.txt、s3.txt、s4.txt、s6.txt、s8.txt|每行一段，依次為正式版、共用資料、係數更正、訪談、固定題序。|
|sources/s5.html|p 是文字段，table 首列為欄名，首欄為列名。短期、長期同值。|
|literature.json|sources 按 id 登記 path、sha256、edition、data_id。links 是來源、關係、對象三元組。quotes 用 source、page、paragraph、quote、span、corrected 指定選取。頁、段、表、資料列欄從 1 開始，字元範圍從 0 起且不含右端。cell 同核對 table、row、col、row_header、col_header、text。stat 的 value、interval 保留字形，unit 為 raw 或 percent，數字範圍相對於引文。claims 列 relation、support、background，uses 是使用者到依據的鄰接表。corrections 先按 by_diff 核對係數變動，再以 passages、passage_sha256 核對原量表段的撤回，reviews 按開啟次序以 settles、keep 覆核。interview 分開記全稱命題與推論範圍。|
|data/panel.csv|unit 是分析鍵，person、month 為人及月份，record、text、seq 為回信記錄。speed、urgency 取 0 或 1，resp、warmth、ability、intent、trust 為分數。copy 複製 warmth，linear 取 20 − 2 × warmth。inside、outside 各缺一格，空格不當成零。|
|data/products.csv、data/shuffled.csv|person 對 included、score，原名單取 included=1。另一表按 unit 反序存 copy。|
|audit.json、model.json|candidates、sources、time、frame 定義候選表、鍵、時段與模型框。base 是設定，flags 的 --spec 只覆寫 terms。variables 連到原欄，products 與 samples 定義資格，engines 提供探針與版本規則，stage 指向清單命令。|
|levers.json|levers 的模型槓桿 spec，值 full、reduced、missing 各有 argv，預設 full。preview 僅列成員、單位與樣本。|
|t05.lineage.json、reduced.lineage.json、missing.lineage.json|study、branch、coefficient、rules、levels、theory、flow、binds 為 P02 宣告。三份依次對應 full、reduced、missing。reduced 的 trust 為 construct。missing 保留完整理論圖，flow 僅列實際估計項目。|
|full.manifest.json、reduced.manifest.json、missing.manifest.json|P01 清單。target.term 為 speed:urgency。files 含角色和摘要，env_probes 與 steps 指定環境和腳本，extract、tolerance、reference 指定輸出驗證。confirmation.digest 由 CLI 產生。|
|reference/{full,reduced,missing}.{txt,csv,json}|腳本輸出的估計區塊、unit 名單、模型報告。formula 列 outcome、terms、fixed_effects。engine.version 來自清單指定的解譯器。inference 含 estimate、se、df、ci。|
|graph.json|time 是節點整數時點或 null。items 為題文，dictionary 區分無定義與未落欄量表。initial 為端點對。steps 是依序執行的 id、parent、op，分支從指定父狀態重播。mapping 指定每份報告對到哪個步驟，focal 指受查方程。measurements 以 source、table、column、file_sha256 綁定估計方程的欄位與檔案。layout 的 undo 僅撤銷座標。|
|story.json|starts 區分原話、未填欄位、來源與空樹。direction 列預測、現有測量、證據、停止條件。people 記角色和參與資格。libraries 以資料庫名對應授權學科。searches 含 id、library、discipline、query、request、reply、lookup、lost、access。verification 的 client_token 對應原請求 id，at 與回覆時間相符。candidates 引用主張、目標邊與節點，aliases 解別名。|
|story.json 的草案與曝光|draft 以 id 識別，model、edges、columns 指向模型。factors、planned_contrasts、order_conditions、rule 描述操作、對照、題序與判據。draft_edits 先改 urgency 再 remove_group。display_n 只供參照。submissions 以 by、patch、basis 試送 n 或判定。runs 將顯示身份映至規格，legacy 無公式。views 記 surface、run、object。events 中 set 凍結已見集合，後補關聯用 run 和 edge。preview 的 before 與 added 依草案 id 反查 model 和 element。|
|expected.json|literature 保留來源分量、變更段、逐項判定與反查。models 以步驟索引 added、removed、pending、roles、equations、blocked、retime、before、after、excluded、readmitted、proposal、options、gap。match 分列 state、missing、extra。independent 為 yes、no 或 unknown。changes 分兩次列出直接及間接影響、保留部分和未結數。pending 保留原 id、was 與空 target，unresolved 列待處理狀態。story 含 drafts 的組別與缺失對照、rejections 的拒絕欄位、候選分組與線索原因、檢索、initial_timing 和補登後 timing。答案沒有原始輸入摘要。synthetic 是合成標記，引用 id、保留範圍及撤銷後座標是重算結論。|
|acceptance/scope.json、p10.json|前者固定 scope、required_kinds 與 tests。每筆測試含 id、type、kind、package 或 file、name、assertion，Python 加 class。後者按相同鍵填 synthetic 與 evidence 的測試 id。deferred 為 n/a 並附 reason。real_pending 要求 real.file 位於 acceptance/real/ 下，real.sha256 須符合實檔。|

### 合成劇本前提

`premises.py` 手寫 12 份輸入的欄位表。先檢查每個檔案的型別和結構，再檢查列舉、固定值、引用與跨欄關係，最後由核對器重算。表內的 `*` 表示逐項檢查，`?` 表示選填鍵。生成器與答案不使用這些表。

* 每個來源 id 固定一個版本。引文與統計量都用原段碼位檢查標記邊界。更正及撤回按來源、頁、段展開到全部引文，再沿引用反查並求出可保留部分。
* 三份清單都用等權、無固定效應、iid、空 cluster，sample 與 products 均為 original。每份 lineage 的完整理論圖與 mapping 指定的重播狀態逐一核對。Match 另按焦點方程比較。
* 五個候選以第 0 項為基準，依次只改 claim、節點別名、方向、理論欄。草案先改操縱再刪組。low 與 high 各取該層的 fast 減 slow，interaction 取兩差之差，可整體反號。
* tree 和 coefficient 在 set 前顯示有公式的運行，before 在 set 後顯示。late 在 set 前只看到無公式的運行，後補同一運行與草案邊的關聯後從 unknown 轉為 after。gap 在 set 後才顯示有公式的運行，缺 coverage_started，維持 unknown。

### 型別與比較

* 整數欄包括時點、頁段表格定位、span 端點、步驟與階段索引、抽取位置、逾時秒數、規格名單上限、退出碼、樣本量、自由度、對照權重、座標、覆核序號、答案中的計數及索引。整數不接受布林或浮點。未知時點、尚未決定的 n 可為 null。
* synthetic、participates、lost、keep_direct、undo、final 和答案中的真假判斷用 JSON 布林。報告 inference 的 estimate、se、level、ci 端點及文字估計行的估計值和標準誤才用浮點容差。文獻數字用帶符號字串精確解析。
* 名稱、身份、路徑、摘要、欄名、狀態列舉、引文、文字說明及時間戳用字串。時間格式為 UTC 的 YYYY-MM-DDTHH:MM:SSZ。CSV 數值欄解析為整數，空控制欄代表缺失。

### 腳本界線

劇本欄位是驅動測試的操作與局部別名，例如 speed-resp 代表兩端點，older 代表無報告的顯示情境。它們不作為正式 Ref、事件、決定、提案、授權或工作回執。run.json 與 comparison.json 全部來自 CLI。P06-A 與 P07-s001 在暫存目錄另跑並使用各自的核對函式。T05 三份都是獨立基準，沒有派生紀錄。P06-L 及 P10 綁定待核心驗證。

estimate.py 以修正 Gram-Schmidt 估計，check.py 用常態方程獨立消去。live.py 比較所有真實產物，包括 membership、units、sample、frame、model、estimate。replay.py 按鍵重建有效樣本，含截距的設計先去均值，以帶主元 QR 和 1e-10 相對容差判秩。測量比較至少需要 10 個共同單位，線性判準為 1 − |r| ≤ 1e-12。numbers_check.py 分開檢查數值、符號字形、百分號及區間順序。

## 第 10 節對照

|類別|條目|檔案|核對器斷言|反例或回歸測試|
|---|---|---|---|---|
|A|重生|generate.py、全目錄|逐檔 SHA-256|test_generation|
|A|既有例與 T05 三規格|三份清單、estimate.py、live.py|succeeded、reproduced、逐產物重算、改 df 後拒絕再恢復|test_runs|
|B|八篇、兩版、同源、係數更正|sources、literature.json|文字行差異、關係連通分量及分量最小 id|test_literature、test_context|
|B|調查、統計、同值異列|s5.html、numbers_check.py|逐字範圍、完整數字標記、欄列名|test_sign、test_tokens、test_boundaries、test_types、test_literature、test_quote_edges、test_numeric_context、test_unreported_number|
|B|訪談、圖像、同頁題序|s6.txt、s7.pdf、s8.txt|全稱反例、無文字層、固定題序|test_literature、test_context|
|B|反查、係數更正和量表撤回|literature.json|支持與背景分開、直接及間接依賴、未結筆數|test_corrections、test_review、test_alias_withdrawal、test_impact|
|B|四種起點、代選、競爭解釋|story.json|測量與證據分開，預測相反仍待證|test_story、test_context|
|B|檢索與失聯|story.json|完整、摘要、未取得、越權、核實、待核實、無結果、核實請求配對|test_story、test_request_evidence|
|B|T05、V190、V267|graph.json、replay.py|三支、直接邊、信任角色互轉、調節、座標撤銷、時點與方程、待指定調節|test_model、test_context、test_pending|
|B|複製、亂序、線性依賴、控制|data、model.json、audit.json|按鍵比對、秩、納入與重新納入|test_model、test_bound_inputs、test_duplicate_sets、test_text|
|B|Match、ToProposal|三份 lineage、levers.json、reference、contracts.py|match、partial、no_change、ready、spec_gap、target_removed|test_declarations、test_bindings、test_projection、test_changed_theory、test_wrong_missing、test_model、test_unsupported_settings、test_remapped_measurement、test_other_model|
|B|助手與實驗|story.json|僅相關、別名、反向、助手填 n、二組改四組及缺失對照|test_draft、test_edits、test_search_candidates、test_context、test_draft_edits、test_other_group、test_candidates、test_new_candidates|
|B|制定時間、過期|story.json|樹與係數曝光、延後關聯、覆蓋缺口、預覽引用變化|test_views、test_link_and_preview、test_story、test_gap|
|A、B、C|語義普查|test_census.py|逐欄變異、外層摘要同步、獨立進程抽核、答案逐葉、允許清單雙向核對|test_census|
|C|範圍、最低類型、最終狀態|acceptance/check.py|49 個固定鍵、範圍摘要、證據與實檔|test_scope_and_real、test_minimum、test_final_files、test_go_names|
|C|四個探針、執行身份|ci/checks.py、acceptance/check.py|每個探針僅一次且通過。跳過、缺項、移檔和重複均拒絕|test_results、test_python_binding、test_python_statuses、test_reimport、test_nested_desktop、test_empty_attempt、test_go_diagnostics、test_offline、test_pending_identities、test_registered_vitest|

普查先驗證未改動副本。交付清單只驗合法性，變異使用另建的待驗清單。全數通過時兩種 final 值均合法，要求終版時只接受 true。對所有宣告副本、劇本、報告逐葉變異，CSV 各欄抽有值與缺值，來源逐段、逐格或按 PDF 文字與影像指令改動。承載資料的檔案改動後同步重算引用。只計入具名語義拒絕及重算結論變化，摘要完整性、驗收結構及答案變異另計。test_census.py 的 ALLOW 逐路徑列出不改變結論的原因，新增或消失的例外都會失敗。逐檔列出總數、語義拒絕、結論改變、允許、存活、未具名例外，後兩欄須為零。另以 30 個獨立進程重核。

## CI 與驗收

CI 以同一次執行收集 go.json（逐行事件）、vitest.json（testResults）、playwright.json（suites）和 python.json（file、class、name、status）。Go 逐行保存事件，失敗時列出套件、測試輸出或編譯診斷。Vitest 路徑由本次 desktop 根目錄換算。Playwright 空結果、略過或重複都會失敗。Python 只收錄該檔定義的類及方法。狀態為 passed、failed、error、skipped、expected_failure。設定 ARIADNE_CI_RESULTS 指向新的空目錄可保留結果。單獨重核用 `python3 -I examples/p10-literature/acceptance/check.py --results "$ARIADNE_CI_RESULTS"`。未指定時只檢結構。列入 FINAL_PHASES 後 CI 帶 --final，清單不得回退。

離線重核先檢查各來源的失敗及未完成狀態。探針與 pass 項的全部登記身份必須各通過一次。其餘登記身份可缺席，出現時也必須各通過一次。只有表外身份可略過，限 Go skip、Python skipped、Vitest skipped 或 todo。Vitest pending 屬未完成。Playwright 每項都要唯一通過。測試時可用 `P10_SAVED_REPORTS` 指向含四份正常報告的目錄，`test_offline` 只改暫存副本。未指定時由測試建立合成報告。

## 待整合者確認

* 以下未來測試名稱與套件分配供 L、M、C、D、E 確認。核心和桌面驗收都須讀取同一份 expected.json。F 僅有合成預期及本輪可執行檢查。
* T05 採用單期、無固定效應、等權 iid，估計響應性方程。主效應缺口設在 trust。分支腳本使用局部步驟名稱，實際模型、分叉與提案身份由後續核心分配。
* 第一次更正係數，第二次撤回量表段。覆核順序是本劇本的動作。older 的顯示面先無公式，補登關聯後再判定。
* P10 使用本機合成檢索序列。未執行真實資料庫、OCR、GUI 或後續核心。

## 測試身份對照

Go 套件均以 `github.com/Institute-of-Agent-Life/Ariadne/internal/` 開頭。表中 e2e 皆為 Playwright 的 `desktop/e2e/p10.spec.ts`。破折號表示未指定該類。唯一附加的 fixture 是 `examples/p10-literature/test_numbers.py` 的 `Numbers.test_sign`，核對 R04.07 的符號與區間。探針不抵充任何驗收項目。

|子項|範圍|core 套件|Go 測試|e2e 測試|對應斷言|
|---|---|---|---|---|---|
|R01.02|in_round|library|TestP10_R01_02_Start|P10 R01.02 Start|一句話重開仍見根節點|
|R03.04|in_round|library|TestP10_R03_04_Idea|P10 R03.04 Idea|原話掛在舊版且不改圖|
|R03.06|in_round|library|TestP10_R03_06_Direction|P10 R03.06 Direction|未運行只列預測與停止條件|
|R04.01|in_round|library|TestP10_R04_01_Question|P10 R04.01 Question|五欄可空且保留原話|
|R04.02|in_round|library|TestP10_R04_02_Observation|P10 R04.02 Observation|補反證條件後才可建方向|
|R04.04|in_round|library|TestP10_R04_04_Measurement|P10 R04.04 Measurement|補資料時保留引文與反例|
|R04.06/page-image|in_round|library|TestP10_R04_06_page_image_Scan|P10 R04.06/page-image Scan|無文字層時由頁圖修訂|
|R04.07|in_round|library|TestP10_R04_07_Association|P10 R04.07 Association|相關邊標待驗且拒絕錯號|
|R04.08/fixture|in_round|library|TestP10_R04_08_fixture_Search|P10 R04.08/fixture Search|失聯查回且摘要不當全文|
|R04.09|in_round|library|TestP10_R04_09_Component|P10 R04.09 Component|八篇合為五份來源|
|R04.10|in_round|suggest|TestP10_R04_10_Recommendation|P10 R04.10 Recommendation|僅相關的推薦留在線索區|
|R04.11|in_round|library|TestP10_R04_11_Alignment|P10 R04.11 Alignment|對齊時點定義後保留衝突|
|R04.12|in_round|library|TestP10_R04_12_Prediction|P10 R04.12 Prediction|相反預測無證據時並列|
|R04.13/model|in_round|library|TestP10_R04_13_model_Impact|P10 R04.13/model Impact|改一段反查到受影響實驗|
|R04.15|in_round|library|TestP10_R04_15_Interview|P10 R04.15 Interview|反例不能估占比|
|R05.01|in_round|causal|TestP10_R05_01_Temporary|P10 R05.01 Temporary|空白構念列缺口|
|R05.02|in_round|causal|TestP10_R05_02_Column|P10 R05.02 Column|按單位鍵列取值與缺失|
|R05.03|in_round|causal|TestP10_R05_03_Edge|P10 R05.03 Edge|兩條同端點邊跨研究獨立|
|R05.04|in_round|causal|TestP10_R05_04_Insert|P10 R05.04 Insert|插入中介可保留直接邊|
|R05.05|in_round|causal|TestP10_R05_05_Hit|P10 R05.05 Hit|兩邊相近先選目標|
|R05.06|in_round|causal|TestP10_R05_06_Joint|P10 R05.06 Joint|雙調節不自動加三重項|
|R05.07|in_round|causal|TestP10_R05_07_Convert|P10 R05.07 Convert|解除交互並新增兩段|
|R05.08|in_round|causal|TestP10_R05_08_Fork|P10 R05.08 Fork|三支保留且按鍵識別複製題|
|R05.09|in_round|causal|TestP10_R05_09_Readmit|P10 R05.09 Readmit|刪除控制重新納入缺值者|
|R05.10|in_round|causal|TestP10_R05_10_Layout|P10 R05.10 Layout|座標撤銷不觸發運行|
|R05.11|in_round|causal|TestP10_R05_11_Preview|P10 R05.11 Preview|新引用使預覽過期|
|R05.12|in_round|causal|TestP10_R05_12_Cycle|P10 R05.12 Cycle|回路與逆時阻斷估計|
|R05.13|in_round|suggest|TestP10_R05_13_Group|P10 R05.13 Group|別名歸組反向分開|
|R05.14|in_round|causal|TestP10_R05_14_Experiment|P10 R05.14 Experiment|凍結量表且缺組列對照|
|R05.15|in_round|causal|TestP10_R05_15_Match|P10 R05.15 Match|缺主項只部分相符|
|T05|in_round|causal|TestP10_T05_Factorial|P10 T05 Factorial|測得改操縱後四組且招募數空白|
|V190|in_round|causal|TestP10_V190_Role|P10 V190 Role|信任角色雙向切換與撤銷|
|V267|in_round|causal|TestP10_V267_Order|P10 V267 Order|換序後仍存三支|
|R18.02|in_round|library|TestP10_R18_02_Empty|P10 R18.02 Empty|無運行可列競爭路徑|
|Q222|in_round|causal|TestP10_Q222_Import|P10 Q222 Import|拖入定義測量不加邊|
|Q992|in_round|causal|TestP10_Q992_Earlier|P10 Q992 Earlier|未覆核時序先待定|
|Q5772|in_round|causal|TestP10_Q5772_Retime|—|固定題序重定下游測點|
|Q5777|in_round|serve|TestP10_Q5777_Seen|—|科技樹先展示結果判事後|
|Q5778|in_round|causal|TestP10_Q5778_Early|—|能力先測只列假設|
|Q5780|in_round|suggest|TestP10_Q5780_Masking|—|掩蓋與提升兩支分列|
|Q5781|in_round|causal|TestP10_Q5781_Indirect|—|共同樣本只支持整體間接關聯|
|R04.06/ocr|deferred|library|TestP10_R04_06_ocr_OCR|—|掃描文字辨識|
|R04.13/manuscript|deferred|library|TestP10_R04_13_manuscript_Manuscript|—|更正反查稿件|
|Q5773|deferred|causal|TestP10_Q5773_Contrast|—|高暖低能對照|
|Q5774|deferred|causal|TestP10_Q5774_Weaken|—|換序後兩解釋同受挑戰|
|Q5775|deferred|causal|TestP10_Q5775_Material|—|核對所見材料|
|Q5776|deferred|causal|TestP10_Q5776_Judge|—|分評者復述|
|Q5779|deferred|causal|TestP10_Q5779_Spillover|—|連評溢出限制|
|R04.08/real|real_pending|library|TestP10_R04_08_real_Live|—|真實資料庫回執|
