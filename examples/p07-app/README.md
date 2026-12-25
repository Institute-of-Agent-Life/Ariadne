# 合成 App 月度通報

本目錄及子目錄的資料、文字、日期、清單、腳本和預期值全為合成。研究識別為 `{"id":"p07-app","synthetic":true}`。這組資料用來核對聯合刪除、樣本和時間歸屬。結果沒有真實研究含義。

## 執行與證據邊界

在倉庫根目錄執行。需要本機 Go、Rscript、/usr/bin/python3 與 Python 標準庫。R 只用隨附的基本套件。執行環境必須容許開啟本機回環服務與偽終端。

```sh
export TMPDIR="$(mktemp -d)"
export GOTOOLCHAIN=local GOPROXY=off GIT_OPTIONAL_LOCKS=0 TEST_TELEMETRY_DIR="$(mktemp -d)"
go build -o "$TMPDIR/ariadne" ./cmd/ariadne
python3 -I examples/p07-app/check.py
python3 -I examples/p07-app/test_app.py -v
```

下表用 **1** 表示現在可執行的真實 CLI、腳本與數值比對，**2** 表示獨立核對器固定的預期，**3** 表示待驗收項目。第 2 類仍待相應核心實作驗收。第 3 類見同級 `p07-deliberation/acceptance/`。

## 輸入表

- `design.py` 以固定公式重建兩批合成 CSV。`data/products.csv` 的 `app` 是單鍵，`developer` 從 dev1 至 dev4，`in_original` 為 0 或 1。`score` 降序、同分按 app 升序，取前九名。例如第一批 a04 為 dev2，原名單有它，重選名單排除它。
- `data/panel.csv` 含 `unit,app,month,y,dev3,x_dev3`。`a01-2025-01` 為一個 App 月。`dev3` 是 0/1 指示量，`x_dev3` 是基準比例乘指示量。第一批 96 格中 a12 的八月沒有觀測，故候選為 95。第二批 `batch2/data/` 延用既有值，新增九月，候選 107 個，a09 不入原名單，入樣 98 個。
- `data/bulletins.csv` 是 P02 記錄層。`notice_id` 唯一，另有 unit、text、account、seq、source 和 0/1 違規標籤 label。每個觀測有八份不同內文，部分有重複轉載。`n010108` 轉載 `n010100`。`data/notices.csv` 只列違規事件的 notice_id、app、notice_date，日期如 2025-01-31。同月可有多則。
- `data/activity.csv` 與 `data/exports/YYYY-MM.csv` 都是輸入，以 app、month 對應 active。`data/history.csv` 保存每月依基準規則計出的 x。兩個滯後量都查同產品上一個曆月。上月缺資料的觀測不進相應模型。歷史表只供 lag_x，當月 x 從單位層讀取。

## 宣告、清單與參考資料

- `app.lineage.json`、`lag_active.lineage.json` 和 `lag_x.lineage.json` 是各目標項的 P02 宣告。每份清單只帶其中一份，指定 study、branch、coefficient、rules、levels、theory 和 flow。單位鍵為 unit。`levers.json` 指定 estimate 的第 0 階段第 2 號參數，`dedupe` 可取 text 或 all。text 在產品月內同文取第一筆，all 保留每一筆。`--preview` 只寫成員、單位和樣本三表。
- `audit.json` 指定月份範圍、候選表、來源、逐月匯出及模型框。`model.json` 的 base 為 y 對 x，App 與月固定效應，原樣本、原名單、iid。`--spec` 可取 old、active、lag、both、interaction，依次為原式、加入 lag_active、加入 lag_x、兩者都加、加入 x_dev3。`--sample` 可取 original、common_lag，後者另要求有 lag_active。`--products` 取 original、reselect。`--engine` 取 r、python，兩種探針均記 argv 和完整版本正則。`--vcov` 取 iid、hc1、cluster_app。`--groupcheck main` 啟用群體診斷。`python/` 和 `batch2/python/` 的群體清單另帶以 Python 為基準的宣告。
- `generate.py` 從輸入、腳本和宣告重生 `*.manifest.json`、`reference/*.txt`（估計區塊）、`reference/*.csv`（樣本鍵）、規格與嘗試清單。P01 清單含 files 的角色與摘要、steps、探針、target、extract、容差與 reference。例為 `s001.manifest.json`。命令固定使用 /usr/bin/python3，參考環境記錄兩種探針的實際輸出。改動後執行 `python3 -I examples/p07-app/generate.py`。資料設計和獨立預期不隨這個命令重寫。
- `specgrid.json` 是工作區用陣列。每項含 spec_id、estimand 和 versions，版本含 manifest 相對路徑、manifest_sha256、supersedes 和 reason。`s003` 與 `s005` 第二版用相同旗標，目標項不同。`broken/` 的二月 y 無效，`s005` 首版失敗，修正後成功，s098 與 s099 保留失敗。`attempts.json` 的 manifests 列表順序就是 50 份清單的嘗試順序。同一規格的嘗試依此排序，修正版不可早於所取代的版本。測試把規格表寫入 `specs/p07-app@synthetic/grid/v1.json`，清單輸入不含規格表。
- `derived.json` 保留 `s100` 的 base_manifest、changes、expected_spec、expected_estimate。`requires=P06-L`，`status=not_attempted`。以 s001 改 iid 為 cluster_app。取得真實派生清單前 versions 為空。**未執行，待依賴到位後由整合者補跑並驗收**。

## 估計、產物與重跑

- `scripts/pipeline.py` 按 argv 產生 `out/membership.csv`（kept、weight、in_numerator、group 等）、`product_month.csv`（product、month、分子、分母、百分比 x、in_sample）、`sample.csv`（unit），讀回百分比乘 0.01。`out/frame.csv` 逐鍵列模型欄，包括群體指示。模型含交互項時另有交互欄，以當次 x 乘 dev3，清洗派生也逐列核對乘積；模型不含交互項時沒有這一欄，多出或缺少都拒絕。核對器另按 unit、text 分組，以最小 seq 的 notice_id 重建 group 和 representative。它從封存命令取清洗模式，推導 kept、weight、reason_code、reason、rule 及 rule_version（text/v1 或 all/v1）。in_numerator 取原始 label，label_version 固定為 v1。單位表 status 為 computable。兩表都逐鍵逐欄比對，拒絕多欄、缺欄或重複鍵。`scripts/estimate.R` 用 lm，`scripts/estimate.py` 用修正 Gram–Schmidt，讀相同 CSV，輸出引擎版本、每個 fit 的估計、標準誤、自由度及目標項殘差。
- `out/model.json` 記 term、engine、formula、weights、sample、products、n、inference。推論含估計、標準誤、群數、自由度、水平、區間、適用條件。合成常態近似的 hc1 取 90%，其餘 95%。交互模型另列 x 與 x_dev3 各自的估計、區間和 n。`out/estimate.txt` 供 P01 抽取。
- `out/groupcheck.json` 記定義摘要、base、effective_variation、leave_one_out、clean_swap、joint 和 not_run。每次重估記狀態、估計、標準誤、區間、差、樣本數與摘要。鍵排序後以換行連接再取 SHA-256，摘要不含尾端換行。`out/groupcheck/clean-a01.keys` 等檔每行一鍵。未要求的項目只記狀態及原因。
- `replay/publish.py` 經 renderer 間接呼叫 helper。`retry/{old,crash,fixed}/table.manifest.json` 先生成 frame，再寫 table。crash 的 helper 在寫完後退出 7，`replay/fixed.py` 是修正版。old 與 fixed 的清單位元組相同，因此用相對路徑辨認三次嘗試。測試核對先後時間、三個運行號、清單與 run.json 摘要、狀態及 frame 摘要。修復後逐檔重驗失敗封存。任務歸屬、retry_of、重試冪等與成功列表仍待核心驗收。

## 核對與預期

- `check.py` 只從輸入、宣告和清單重建樣本，用正規方程分別解係數和逆矩陣目標列。`expected.json` 保存 main、batch2、track、timing、specs、hypotheses 和 s054。明確更新時才用 `check.py --write`。`--artifacts <運行目錄>` 可單獨比對一次合成運行的封存輸出，含群體檢查。浮點相對容差 1e-9、絕對容差 1e-12，容納求和與分解差異。計數與鍵精確比對。兩引擎另驗點估計絕對差不超過 1e-9。
- 核對器由 products.table、key 與名單的 column 或 rank_by、top 取產品。audit.candidates 的 table、key、entity、time 定位候選記錄。各 lag 按自己的 source、value、step 回查。s054.excluded 按鍵列出 not_listed，候選表原本缺的 a12 八月另列於 missing_records。兩個核對器共用這段獨立重算，估計腳本維持現行設定。
- 八個目錄各自檢查 model、audit、levers、timing、lineage 的型別、列舉、引用與各地清單的支援檔摘要，另比對引擎和批次允許的差異。broken 的故障在候選資料。107 份清單全經 `baseline digest` 與 confirmation.digest 比對。確認範圍為 target、spec、extract、tolerance。
- 確認範圍以外，核對器驗 schema、study、synthetic、confirmation.by 和 digest、files 的路徑／角色／列格式／摘要、env_probes、steps 與 reference 的 kind、files、sample_file、spec、commands、file_sha256、env、values、image，並拒絕 derivation。steps 與 reference.commands 各按本地 model.flags 展開，對照 spec 和 reference.spec 的 parameters、model、sample 與 specgrid 所屬目標。核對器不讀腳本。它核對兩處腳本摘要，並要求同一目錄內同一路徑的所有引用一致。test_manifest_digest 另讀取 107 份清單引用的實際腳本，逐一比對 files 和 reference.file_sha256。
- 50 份按 attempts 實跑，46 份複現、4 份預期失敗。其餘 57 份只驗格式、參數、引用與摘要，沒有運行結論。P02 實際定位用 s001、s002，兩者亦各跑 P03 的 all。另查 s005 成功版、s009、s054 和四份群體清單的係數接口。
- 手寫的 `premises.py` 列出四層檔案、鍵、CSV 欄名、圖引用關係、版本探測文字和等效界限。12 份 lineage 逐份驗證，另核對每份清單的輸入與輸出。八份 model 的版本規則各須只捕獲一組，在 R 與 Python 的示例文字中分別提取 4.4.2、3.12.7，且不能命中無版本文字。
- P02 的 maps 直接覆蓋有清單引用的 11 份宣告。八份成功運行的 sample、unit、membership、record 四層均須可用。broken 的兩份 lag 宣告因缺入冊名單而遭拒，另比對其與根目錄成功宣告的原始位元組。retry/crash 宣告合格，但發布失敗，四層不可用。broken/app.lineage.json 無清單引用，只驗離線規則及根目錄副本一致性。係數接口一次回傳入樣單位，另查明細與未入樣鍵。
- `membership.csv` 的 weight 和 `product_month.csv` 的 x、numerator、denominator 接受有正負號、小數或指數的十進位文字。以精確分數核對各欄、實際分子除以分母再乘 100 的比例，以及保留成員的權重總和，絕對容差均為 1e-9。通報 seq 為正的 64 位無號整數，text 同單位同文組須有唯一最早記錄。
- 答案保留能識別診斷結果的 schema、name、term、level、definition_sha256、聯合組 id／basis、清洗 lever／value／keys、sample_sha256，以及規格嘗試的 manifest 與 settings，供核對產物、樣本、版本歸屬和變動維度。嘗試順序由 attempts 推導，不另抄全表。
- `test_census` 逐檔逐葉改動 JSON，重綁外層摘要，只重算受影響的驗證。合法輸入比較結論時排除摘要、設定、清單路徑、basis 與鍵檔路徑。答案與逐格表另逐葉破壞。輸出依序為總數、語義拒絕、結論改變、允許、存活。每目錄抽 30 例另起程序。允許路徑和理由見 `test_census.py` 的 allowances，只適用所測單一變異。清單無豁免。
- `group.json` 以 fixed 名單、dynamic.all 聯合條件、rule_version 和 exceptions 描述追蹤。例為 score ≥ 80 且 leave_one_out.diff < 10。原始名單不變。新批次先判斷是否在樣本內，再按 exclude、include、條件的順序處理。例外須有 product、action、非空 reason，同產品不得重複同一動作。正式合成例的 exceptions 為空。`timing.json` 定義產品、事件日期欄、前後各兩月與月末三日。逐一按事件鍵回查通報單位，日期須為完整 YYYY-MM-DD 並符合產品月。窗口用連續曆月計算，可跨年。`timing-expected.json` 為獨立逐格表，current、next 各有 cells 與 events。手算時同月先合併，兩中心距離不超過四個月即排除該對照，窗口越界、缺觀測或遇模糊月也排除。例為 a04 四月可用 a06、a12。
- `hypotheses.json` 的每個合成案例以 spec 指示核對運行。prediction 凍結估計問題、方向、等效界限、水平、設定和樣本摘要。另有 would_change_mind、registered_at、timing。合成時間線以 2025-11-01 UTC 為結果出現日，較晚登記的 later 為 post_hoc。零預測 wide 用 [-0.01,0.01]，invalid 缺界限。兩個目錄共用 hypothesis_format 與 validate_prediction。固定數值以十進位精確比較。按預測設定重建凍結樣本，再與所引規格獨立重建的樣本比較。只有 changed 凍結 95 筆而 s003 實際有 83 筆。六例各自核對設定、樣本及信賴水準的偏離集合。statement 與各條件 description 不可空白，條件 id 不重複，evidence_kind 取 literature、data、run 或 note，sample.kind 為 frame_keys。零預測要求有限且 low < high 的等效界限，只有 invalid 預留 null。正負方向用 null。
- `verify.py` 和 `test_app.py` 用暫存工作區。普通成功運行核對回執、摘要、狀態和 compare 兩種輸出的四項 pass 與 reproduced。清洗派生只對本目錄合成研究以偽終端完成「合成測試授權」，核對派生綁定、真實輸出和新估計。派生 reference 為 none，沒有呼叫 baseline compare。

## 第 18 節對照

| 類別 | 條目與檔案 | 核對器斷言及反例 | 測試 |
|---|---|---|---|
| 1 | data、audit、lineage、levers | 12 款、四組各三款、八個月缺一格、逐月來源、單位比例、同文轉載。刪產品、錯組、改歷史或移除重複即拒 | test_design、test_negative_design、test_real_runs |
| 1、2 | model、audit、s054 | 改排名、名額、步長或刪候選列即拒。24 個名單排除鍵與缺記錄分列 | test_sample_declarations、test_joint_model_edits、test_month_and_exclusions |
| 1 | 全部 JSON、107 份清單 | 跨副本型別、旗標列舉及合法值互換、規格歸屬、摘要與恢復 | test_census、test_rebound、test_manifest_digest、test_script_digests、test_shared_declarations |
| 1 | s001、scripts、P03 | 22 對引擎，逐列模型框、樣本、成員、單位、交互，dedupe 改 all 後重算。錯鍵、錯代表、理由、版本、單位狀態或欄位即拒 | test_real_runs、test_artifact_corruption、test_archived_tables、test_decimal_tables、test_numeric_contract |
| 1、2 | main-r、python/main-python、expected.main | FWL 分母約 3.269227。基準 −3.900500，12 次單刪均無翻轉，dev3 合刪為 +0.257407（71 筆）。改 a07 一月 y 可造成單刪翻轉，改全體斜率會消除合刪翻轉 | test_negative_design、test_real_runs、test_artifact_corruption |
| 1、2 | groupchecks.main、clean 鍵檔 | a06 殘差與刪除差絕對值 ≤ 1e-12。a12 未要求，dev4 無法確定，四組已跑，review 超限。改估計、未估狀態、鍵數、摘要、分母項或清洗改變數即拒 | test_negative_design、test_artifact_corruption |
| 1、2 | batch2、group.json | 新增九月，dev3 缺 a09。固定保留 a01、a07、a08。動態保留 a07、a08，新進 a03，a01 未達分數，a12 缺重估。改例外後核對動態成員、例外退出與缺席，拒絕空理由與重複動作 | test_exceptions、test_negative_design、test_real_runs |
| 2 | notices、timing-expected | 兩次各 96 格、18 個事件。a01 一月兩則移到二月，兩月皆模糊。a07 窗口重疊，a06、a12 無事件，a05 八月兩次都無支持。改日期、欄名、窗口、旗標或對照即拒 | test_event_inputs、test_negative_design |
| 1、2 | specgrid、attempts、broken | x、lag_active、lag_x 各 56、22、22 項。40 成功、2 失敗、58 未發起。刪規格或嘗試、錯目標、逆序或錯 supersedes 即拒 | test_attempt_order、test_real_runs、test_negative_design |
| 1 的待辦例外 | derived | s100 保留待辦，冒報成功即拒 | test_model_derivation_pending、test_negative_design |
| 2 | hypotheses | 正預測遇上界小於零、設定與樣本偏離、水平偏離、事後登記、寬區間跨零、缺界限。改方向、時間、界限、樣本種類或改判條件即拒 | test_negative_design、test_rebound、test_exact_hypotheses |
| 1、2 | retry、replay | 三個不同運行號，前序摘要相同，第二步落表後失敗，再從頭成功。刪步、漏修復或重排即拒 | test_attempt_order、test_real_runs、test_negative_design |
