# S01 合成樣例

所有課題、研究者、資料、操作、授權與預期均為合成。A 表示本機可執行。B 表示獨立核對器算出的預期，未驗收 S01 核心與介面。C 是驗收清單，15 個本輪子項均為 `pending`，2 個延後。

## 本機執行

從倉庫根目錄開始。Python 3.9、3.12 僅用標準庫。Go 使用本機工具鏈。執行清單採用 `/usr/bin/python3`，兩版測試使用相同的執行引擎。測試自行建置所需程式，工作區、運行與變異副本只在專屬暫存目錄內，工具不足會失敗。選區由本機核心的回環接口建立，沒有外部模型請求。

```sh
export TMPDIR="$(mktemp -d)"
export GOTOOLCHAIN=local GOPROXY=off GIT_OPTIONAL_LOCKS=0 TEST_TELEMETRY_DIR="$(mktemp -d)"
python3 -I examples/s01-details/check.py
python3 -I -B -m unittest discover -s examples/s01-details -v
python3 -I examples/s01-details/acceptance/check.py
```

單跑真實封存用 `python3 -I examples/s01-details/live.py`。重建用 `python3 -I examples/s01-details/generate.py`。生成器先在暫存目錄建完整樣例，逐一驗已有來源，通過後才發布，來源不符時不覆寫現有樣例。`expected.json` 只由生成器寫入。重建核對全部檔案位元組，估計值比較另用數值容差。

## 檔案與欄位

|合成輸入|欄位、取值和例子|
|---|---|
|`story.json`|nodes 以 id、kind、question、parent 宣告節點。提案 request 以 base 案例及 changes 的 lever、old、new 配對。merge 的 cell、parents、common_base、produced 分別連到提案、兩個父提案、共同基準與產出。cell 節點的 parent 必須為空。兩個父提案只由 parents 指定。common_base 是運行。produced 必須列出 cell 產出的全部運行。祖先路徑涵蓋每個產出，與 produced 的次序無關。alternate 是另一來源的父關係。archive、rejections、seat、rounds、decisions、notifications、signals 設定樹狀態與身份。away 的 left、returned 和 completions 各項的 at 用 UTC。每項完成紀錄的 source 是 jobs/<節點>/events.jsonl，seq 必須大於該來源在 progress 的最大已見序號才算新增。缺席來源從 0 起算。support 的每組是 x 到筆數的直方圖。|
|`dispatch.json`|request 指示 proposal、先後 preview_attempts、needs、granted、amount 與 available。notices 逐筆指明 requirement、attempt、same_step 或留空。兩版預覽及工作摘要於真實運行取得。|
|`sources/question.json`、`*.round.json`、`*.round_events.jsonl`、`*.ruling.json`|P07 合成問題、輪次、展開事件、裁決。question 是固定引用。每個輪次的 study 必須等於 question.json 的 study。protected 與 closed 為布林，展開依 expanded 事件，輪次、展開與裁決的 request_id 依檔名分別加 round-、reveal-、rule-。首次裁決的 base_version 為 0。待決明細依 obligation、object、origin_step、binding_sha256 排列，同類不同綁定分列。sealed 尚未展開，argument 待裁決，decided 已裁決。|
|`sources/plan.json`、`*.notification.json`|P08 合成計畫與 decision 通知。deadline 是 UTC。通知 id 取 study、batch、item、reason 的規範 JSON 摘要。reason 為 deadline 或 conflict 的通知由計畫產生義務。其他通知只與已有義務合併。refers_to 的 obligation、object、origin_step、binding_sha256 必須全部相同才合併。來源通知與 story.json 中 notifications 的 id 必須整體唯一。缺資料時保留來源不明。|
|`project/`、`tables.json`|a 與 b 各有 analyse.R、old.csv。new.R 和 a 的腳本相同，b 有修改。absent.csv 為字面缺件，variable 為動態路徑。outside 指向課題目錄外的合成 story.json。secrets/marker.txt 的占位字串為合成的 `SYNTHETIC-S01-PRIVATE-71F`。raw.dta 是合成不透明位元組。scan.pbm 是 P1 點陣字形，table.tex 是單列 tabular。columns 按情境保存 file、column、spec、sample_period、script、source、confirmed。圖像另有 transcribed_by、values。scripts 以歷史路徑索引封存摘要，mapped 是研究者指定的改名。comparison 保存 P01 的 reproduced、清單規範摘要 manifest、參考表摘要 reference_sha256 和 readings 的 line、field、raw。|
|`models/<案例>/manifest.json`|P01 的 files、role、sha256、env_probes、steps、extract、tolerance、reference、confirmation。確認摘要經 baseline digest 取得。模型變量與 column 必須同名。old.csv 是參考表，A 與 B 各有估計、標準誤與 N，空白分隔後第 3、5 欄和 N 行第 3 欄對應 A。keys.csv 是參考樣本 unit。|
|`models/*/model.json`、`audit.json`|P06 的 base、flags、engines、products、samples、variables、stage 與 design。模型旗標 --spec 選出 terms。variables 每項的 source 必須是 audit.json 中 sources 登記的 id。該來源的 table 必須為分析表 panel.csv。design.candidates 只參與樣本內逐列乘積比較，包含 xw 與 xz。設計以 column 及整數 power 相乘，無截距，固定效果 app，按 app 聚類，correction 為 cluster_g。audit 的 candidates、sources、time、frame 固定來源、月份範圍和樣本鍵。|
|`models/*/study.lineage.json`、`levers.json`|P02 的 study、branch、coefficient、rules、levels、theory、flow、binds。P03 清洗槓桿 dedupe 位於 argv[2]，exclude 改 text，definition 由 standard 改 review。preview 只輸出成員、單位與樣本。|
|`models/*/products.csv`、`panel.csv`、`records.csv`|產品 app、included、score。候選鍵 unit 為 app-YYYY-MM。x 是解釋變量，w、z 是同值的調節量，xw、xz、x2 為設計列，rare 只有 a7 有變化，wt 是正權重，y 是結果。record、unit、text、account、seq、positive 決定同文群組、代表與分子。空白表示缺值。|
|`operations.json`、`estimate.py` 及每個模型的執行副本|scale 為 1 或 1.01，sample 是報告的覆寫值，exit 指定失敗原因，record 與 sample_swap 是目的鍵的索引替換，drop 指定刪除的產品，variation 選擇變化分解。腳本用加權常態方程，報告條件區間採八個聚類的 t 分位。|
|`coverage.json`|槓桿 id、target、name、values 與 flags 的 terms 聯動。term 是目標項 x。每案以 base.run、base.sha256 指向 observations 中的基準行，摘要不含反向引用 base。由 estimate 判定方向，零基準只列正負、零及界限。constraints 是限制。各觀測有 run、base、term、argv、terms、changes、estimate、se 與 fixed 所列欄位。fixed 包含 period、sample、engine、input_sha256、script_sha256、dependency_sha256、command、model、sample_rule、settings。三個摘要分別取自 base 的 panel.csv、estimate.py、products.csv。command 不含槓桿旗標。這是組合計算的合成輸入，不是運行封存。|
|`access.json`|log 為操作劇本，subject 用本地名稱。clock 為依序觀察到的系統時間。captures 指定 batch、record、text、collected_at。files 的 path 是合成路徑，via 指引用者，kind、mixed、content 決定保存類別、混合內容及摘要。erase 為刪除順序，interrupt 從 1 計，replacements、later_missing 與 running 分別注入變更、事後遺失及在途工作。running 以 id、kind、input 綁定在途工作和匯出登記。running 可以為空。steps 依 action 排序，terminal 另核 outcome 和 quarantined。刪除之前，同一工作的 terminal 互相矛盾時拒絕。完全相同的重複 terminal 視為重送。authorization.source 引用使用紀錄，limit 是額度上限。|
|`sources/source.json`、`feed.csv`、`*.batch.json`、`*.coverage.json`、`*.captures.jsonl`、`log.jsonl`|合成文獻、共用原檔、P11 批次、覆蓋與採集。兩次 collected_at 不同，files 指向同一位元組，previous 為固定版本引用。採集保留 record、version、file、row、original 與四個 UTC 時間。log 的 seq 連續，subject 為 kind 與 ref，license 有 expires_at，revoke 有三類 keep，restore 用 settles 指向未結撤權。|
|`expected.json`|models 為各案重算狀態、估計及診斷，flow 列退出與重疊，support 列各點鄰近數和可比較位置，coverage 列合法組合、狀態、未查及最壞值。tree、inventory、old、access 分別為圖與待決、登記差異、逐欄判定及影響清單。synthetic 是標記。祖先與待決身份、命中鍵、檔案路徑、已見序號、組合與條件對比向量是結論所需定位，無原始輸入摘要回顯。|
|`acceptance/scope.json`、`acceptance/s01.json`|前者用 scope、required_kinds 與 tests 固定身份，含 id、type、kind、package 或 file、name、assertion。後者用 final、items、synthetic、evidence 與延後原因 reason。獨立執行只核結構。帶 --results 時需要同次執行的 Go、Vitest、Playwright、Python 四份結果。|

|合成補充輸入|欄位與例子|
|---|---|
|legacy/|獨立 P01 合成基準，input.csv 的 unit、x 由 estimate.py 求均值。五份歷史 R 腳本以 script 登記，僅供封存比對。old.csv 和 keys.csv 是對照用輸出與樣本。此目錄獨立於 models/legacy。|
|sources/authorization.json|從真實授權投影 id、limit 和 items。每項用 proposal、content_sha256、base_run、base_run_sha256、preview 綁定提案、基準及預覽。access 以 grant 讀此檔，另以 usage 讀使用紀錄。|
|sources/authorization-use.json|真實合成 P03 的固定投影。request 與 use 共用 request_id、authorization、item、proposal、content_sha256、base_run、base_run_sha256、preview。use.result 為 run、run_sha256、status。receipt 另帶請求號，receipt_sha256 取規範化後的回執摘要。base 固定刪除前運行、摘要和終態。item 從 0 起，計量按已使用請求去重。基準的封存仍在、內容仍符合 archives.json，且額度未用完，才可重跑。|
|sources/archives.json|合成封存登記。runs 每項有 run、run_sha256、status、content_sha256、derivation。derivation 為 null 表示基準。派生運行的 derivation 以 authorization、item、request_id、base_run、base_run_sha256 綁定請求。content_sha256 是封存內容的實際摘要，由生成器獨立寫入。access.json 中對應檔案的 content 必須與 content_sha256 相符。未登記於 runs 的運行不能用作基準或回執結果。|
|sources/pending.json|真實合成提案和待授權項投影。bases 為槓桿舊值與領域，requests 按節點列基準與修改。proposal、origin_step、required、previews 固定提案、步驟、所需權限、預覽序列。|
|acceptance/python.json|逐列固定 file、class、name，--python 比對同次收集的 S01 結果。|

## 真實運行和獨立重算

`live.py` 對每個基準另核 run.json、步驟狀態、引擎探針、封存摘要和產物。除下表兩個特殊情境，基準預期為退出 0、succeeded，compare 也須 reproduced=true。派生清單只用 branch run，核對基準、提案、兩個 changes、預覽、授權、請求及成功終態收據，重送同一請求必須取回原結果。用 baseline run 嘗試執行派生清單必須退出 2，沒有 run.json。

|案例|CLI 退出與狀態|另核條件|
|---|---|---|
|absorbed|0，succeeded|腳本成功，報告為 not_estimable，w 沒有抽取值，保留 x 和 xw，不執行 compare。|
|script_failed|1，failed|步驟退出 1，stderr 恰為 `synthetic failure after fit`，已寫出的產物仍須核對，不執行 compare。|

腳本產物只在暫存封存中。out/estimate.txt 與 out/model.json 有目標項、N、估計與推論。fit.json 另有 terms、factors、vcov、vcov_order、固定效果、秩、自由度與吸收項。flow.json 的 steps 連到各步 in、out、hits 和 weights.csv，maps 連到 record_map.csv 與 sample_map.csv。membership.csv 記 kept、weight、reason_code 與代表，units.csv 記分子、分母、比例與入樣，sample.csv 與 frame.csv 分別記樣本鍵和設計列。legacy 與 inflated_legacy 無 fit 和 flow。

`check.py` 讀來源和宣告。`contracts.py` 核對重複鍵、表寬、UTC、型別與十進位文字。`premises.py` 手寫固定值、列舉、引用與關係，只隔離合成案例。`model_check.py` 獨立重建全部腳本產物，`numeric.py` 交替去均值後以帶主元 QR 及聚類分數重算。去均值容差 1e-12，最多 10000 次，秩容差 1e-10。係數與標準誤相對容差 1e-6，共變異矩陣 1e-4，近零改用絕對 1e-10、1e-12。舊表按顯示位數比，計數及名稱精確相等。`inventory.py` 與 `scenarios.py` 分別處理檔案和情境。

`synthetic.go` 只對本合成雙親提案經 Dispatcher 建立授權。`pending.go` 經 jobs.Store 建立本機合成工具請求、預算等待與心跳。兩者只供臨時建置。P03、P04 身份和時間隨每次實跑改變，不簽入封存。手寫 P08 通知引用實際工作、提案及預覽的原檔摘要。

### 綁定與缺口

每次實跑先以原始 id、摘要、回執交叉核對，再轉為可重播的別名。n1、n2、n3 依案例與槓桿改動一對一識別。base/run.json、child/run.json、n3/content、n3/preview/1 等字串代表已核對的動態摘要，沒有當作實際 SHA-256。工作步驟以 step_key 識別。原始封存與身份只存於本次暫存區。真實基準、使用、請求與回執均由既有核心產生，撤權後的刪除與保留為合成推導。

tree.details 按義務列四欄 identity、also_from，以及 question、options、reason、decide_by、evidence。缺少的待決說明為 null。access.refused 列在途者和空事件，after_terminal.events 列中斷、續刪的逐筆結果。runs 和 alternative_runs 分別保留刪除基準和刪除派生的身份、狀態與摘要。citations 只列允許保留引用的受限來源。old.gaps 列 metadata、column、reference、manifest、readings、comparison、target、block 等缺口。只有對照、參考檔、目標行和每個欄位都能核實才標 reproduced。

## 第 8 節對照

|類型與條目|檔案或案例|斷言|反例或驗證測試|
|---|---|---|---|
|A 重建與來源|generate.py、全部輸入|重跑逐位元組相同，來源有誤不發布|test_regeneration、test_zero_writes|
|A 反例普查|test_census.py、contracts.py|逐檔逐路徑更新外層摘要，另改答案每個葉值，30 例另開進程。直接摘要變異另計。另以 test_without_premises 停用前提並逐項核對 UNUSED|test_semantic_census、test_malformed、test_other_inputs|
|A 真實執行|live.py、models/*|14 個模型基準、獨立歷史基準、定位及區塊反例、雙親派生、P01 一位元組拒絕和復原、選區、提案、工作、回執與逐項產物|test_live|
|B R01.09、R01.10|dispatch.json、story.json、sources/|同提案兩義務，四欄一致才合併，錯步驟與舊預覽分開，來源不明、等待、待裁決、僅心跳|test_same_forged_notice、test_change_matching_notice、test_reject_second_ruling、test_live、test_counterexamples、test_false_conclusions|
|B R01.11、R01.12、R01.19|story.json|40 節點、4 組、無運行的父提案、共同基準、否決、歸檔、衝突、循環終止、離開期間完成、逐來源取最大游標|test_change_two_products、test_reject_unlisted_product、test_change_progress_after、test_change_empty_progress、test_counterexamples、test_false_conclusions|
|B R04.05、R18.06|project/、tables.json|重複與同名異檔分列，缺件、改名、外連與 secrets，輸出無占位文字與摘要|test_secrets、test_counterexamples|
|B R09.01/csv-tex|a、b/old.csv、table.tex、scan.pbm|同檔同欄、另一欄、時期、缺腳本、N、圖像和同名表分開，由估計、標準誤與 N 重建雙欄表，依 P01 抽取規則逐行逐欄比較，END 不入區塊|test_change_b_separator、test_same_end_separator、test_live|
|B R09.03|base、paths、broken_map、swapped|三層名單、kept=0、空單位、原因重疊、不同中間步、錯單位與交換目的鍵|test_counterexamples、test_live、test_false_conclusions|
|B R09.04、R09.05|base、absorbed、ambiguous|組內不變的 w、可估的乘積、同列異因子、變量來源與吸收缺值|test_reject_source_xw、test_reject_script_source_xw、test_false_conclusions、test_other_inputs、test_live|
|B 模型一致性|legacy、mismatch、inflated、inflated_legacy、script_failed|無 fit、命令矛盾、報告和抽取同步放大 1.01、腳本失敗分開|test_live、test_false_conclusions|
|B R09.07|rank_drop、weighted|刪 a7 後秩下降，加權不進入可重算狀態|test_counterexamples、test_false_conclusions|
|B R09.13|square、story.json 的 support|平方導數、相對預測與差，分離、部分重疊、中間空洞、僅一組支持參考點、範圍外鄰近數足夠|test_square_support、test_counterexamples、test_false_conclusions|
|B R10.08|coverage.json|僅切 --spec，四個組合中間反向、全同向、兩端、零值、缺結果、衝突、限制、不同樣本期與零基準|test_counterexamples、test_false_conclusions|
|B R18.08/local|access.json、sources/|撤權重疊、到期倒退、續期、共用與混合、五月六月、引用與副本、在途、第二項中斷、已變、跳過後遺失、已用次數、保留派生|test_reject_terminal_before、test_reject_unregistered_run、test_change_unlisted_copy、test_change_unlisted_base_missing、test_counterexamples、test_false_conclusions、test_other_inputs|
|C 17 個子項|acceptance/|固定摘要和身份，缺種類、探針抵充、共用無斷言、缺失、略過、失敗與重複皆拒絕|test_scope、test_ledgers、test_results、test_final_and_evidence|

## 回歸與測試定位

固定清單覆蓋本目錄的全部測試方法。14 項須有合成測試定位，R01.12 的檢索由核心與介面驗收。合成結果不改驗收狀態。test_replay.py 的 reject、change、same 分別驗證拒絕、結論改變和等價輸入。test_census.py 分開統計來源變異、停用固定前提的推導與型別替換。

## 待整合者確認

- P04 目前可產生 budget_confirm 和待授權項。researcher_input 的真實工作寫入入口尚缺，這項義務由 P07 受保護輪次示範。P08 的 refers_to 仍為合成欄位。P07 裁決的 keep、輪次檔名、計畫與通知的精簡內容需與後續套件核對。
- 目前 P03 的可用槓桿是 dedupe 和 definition。--spec 覆蓋以合成觀測計算，基準必須包含目標項，其他組合缺目標項時列為不可比較。覆蓋的 period 使用首尾月份，舊表採十進位半入，分位數線性插值。fit 的 factors 採含 column、power 的宣告形式，k、rank 是去固定效果後的可估列數。
- P11 批次鍵使用扁平的規範 JSON。暫存的提案、工作引用按不可變物件記 version=0。刪基準且保留派生與刪除已使用授權的派生是兩種保存情境。B 的刪除只重演記憶體中的檔案狀態。兩個情境從同一份含 replacements 的狀態起算。替代清單先依 erase 的次序，再依 files 的次序加上停用保留後才可刪的檔案。原本已可刪但未列入 erase 的檔案不會加入。停用保留時，grandchild 是普通派生檔，alternative_runs 只列已刪除的封存運行 base 和 child。前置 final 階段按 P07 至 P11 設定，S01 宣告 final 時才檢查。
