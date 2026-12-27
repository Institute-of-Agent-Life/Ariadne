# T04 合成 App 通報研究

本目錄的產品、通報、數值、論文表、參與者、試用與證據全部為合成。研究問題是 App 月度違規通報占比與當月結果的關聯。比較順序固定為 A → B → C。先換樣本，再加上月活躍。兩步共用觀測，差值區間由聯合運行提供。這組數值不能用來推斷因果。

## 執行與重生

在倉庫根目錄執行，需本機 Go、/usr/bin/python3 3.9 以上及 Rscript。Python 僅用標準庫，R 僅用內建套件。使用獨立的暫存目錄。

```sh
export TMPDIR="$(mktemp -d)"
export GOTOOLCHAIN=local GOPROXY=off GIT_OPTIONAL_LOCKS=0 TEST_TELEMETRY_DIR="$(mktemp -d)"
go build -o "$TMPDIR/ariadne" ./cmd/ariadne
python3 -I examples/p06-app/oracle.py
python3 -I examples/p06-app/check.py </dev/null
python3 -I examples/p06-app/test_app.py -v
```

變更資料、腳本或槓桿後執行 `python3 -I examples/p06-app/generate.py`。它從根目錄的來源檔重建右表、變體、修復材料、各清單和參考結果，重新執行版本探針與估計，並呼叫 `baseline digest`。使用相同環境時重生結果逐位元組相同。修改資料設計才需另執行 `python3 -I examples/p06-app/oracle.py --write`，檢閱變更。論文表單獨保存，不隨生成器更新。

## data/products.csv

`app` 為 a01 至 a15。整數 `in_original=1` 選出 a01 至 a12。`score` 降序、同分以 app 升序取前十。例如 a13 得 107 分。共同 a01–a07，退出 a08–a12，進入 a13–a15。

## data/panel.csv

120 個候選鍵，每列一個 App 月。`unit` 是 `app-month`，如 `a01-2025-03`，`month` 為 2025-01 至 2025-08，`y` 是結果，例如 8.7113745。沒有固定的 x 欄。

## data/notices.csv

`notice` 單欄唯一，`seq` 是收集次序，`unit` 指向面板，`text` 是合成通報，`label` 取 1（違規）或 0，`account` 與 `source` 是合成轉發者與批次。每個 App 月有三則不同內容，三月和七月各有一則同文轉載。390 則保留 360 則。a01 三月的 n0007 和 n0008 同文，僅恢復後者時，違規通報從 1/3 變成 2/4。

## data/exports/YYYY-MM.csv 和 data/activity.csv

月檔兩欄為 `app,active`，檔名決定月份。右表按月串接，三欄為 `app,month,active`，如 a02,2025-03,59.51306。月檔及右表全列為 input。a01 缺 2025-05，故六月沒有可用滯後值。資料合成採 Python 隨機種子 82，依 App、月份順序抽違規數 k（1 至 3），合成上期活躍約為 50 + 10k/3 加均勻擾動，結果含 App、月份、−0.41k/3、活躍偏離 50 的 0.085 倍與另一個獨立擾動。未觀察的活躍未寫入右表。

## t04.lineage.json

`ariadne.lineage/v1`，`study.id=t04`，`synthetic=true`，`branch.id=base`。四層依 `levels` 連接 sample.unit、unit.unit、membership.notice、record.notice。規則 text 按 App 月和完整原文分組，保留最早 seq。每則保留權重 1，其餘 0。theory、flow、binds 指向係數 x 與估計節點 f-est。

## levers.json

`ariadne.levers/v1` 指定 estimate 的 stage 0。清洗槓桿 `restore_record` 是 record 集合，例 `--restore-record n0008`。五個模型槓桿 `spec`、`sample`、`vcov`、`engine`、`products` 的 kind 為 model，取值與 model.json 的 flags 一一對應，預設值即 base。`--joint` 不是槓桿。預覽追加 `--preview`，只寫成員、單位、入樣三表，stdout 為 preview。

## model.json

`ariadne.model-decl/v1` 由 base 與 flags 給出模型設定。stage 為第 0 步第 0 段。固定效應為 app、month，無權重。variables 中 y 來自面板，x 為單位百分數乘 0.01，lag_active 取同 App 上一曆月 active。samples 中 original 無額外要求，common_lag 要求非空 lag_active。products 指向名單表與排序欄。engines 列出探針名、命令、全行版本正則與估計檔。例如 R 版本從 r_version 的完整一行取第一個捕獲組。

## audit.json

`ariadne.audit/v1` 以 time 指定月份範圍，candidates 以 unit 為鍵，sources 以 app、month 查找 panel 和 activity。activity 的 from.files 按月份索引匯出檔，例如 2025-03 對應 data/exports/2025-03.csv，再按 app 比較 active。frame 以 unit 核對。

## 清單、參考結果與命令

每個 `*.manifest.json` 是獨立的 `ariadne.baseline/v1`，路徑相對該檔所在目錄。files 含 input、script、support 及其 SHA-256。env_probes 同時含 r_version、python_version。steps 中 pipeline 第一段運行 Python，第二段 cat 傳遞估計輸出。target.term 為 x，extract.sample.key_cols 僅含 unit。reference.kind 為 output，指向 `reference/<名稱>/estimate.txt` 與 `sample.csv`，容差 1e-9。

| 格 | --spec | --sample | 原名單實際 N | 用途 |
|---|---|---|---:|---|
| A | old | original | 96 | 排除名單外 24 |
| B | old | common_lag | 83 | 排除 37 |
| C | new | common_lag | 83 | 加入 lag_active，排除 37 |
| D | new | original | 83 | 腳本自動刪行，對 A 的目標樣本為 invalid / sample_not_original |

根目錄含四格 × 三種 --vcov（cluster_app、iid、hc1）× 兩種 --engine（r、python）× 兩種 --products（original、reselect）共 48 份。檔名依序組合選用的 python 前綴、格名、iid 或 hc1 後綴、reselect 後綴，省略預設值。A 僅改一個後綴時簡寫 iid、hc1、reselect。例 `python-C-hc1-reselect.manifest.json`。另有兩份聯合、兩份命令反例。變體名下的各格共 30 份，合計 82 份。

## scripts 與 out

- `pipeline.py` 生成 `out/membership.csv`（notice、unit、kept、權重、標籤、同文組與代表、理由及版本）、`out/product_month.csv`（unit、product、month、分子、分母、百分數 x、計數、狀態、in_sample）與 `out/sample.csv`（單欄 unit）。讀回單位表套用尺度後才建立模型框。
- `out/frame.csv` 含 unit、app、month、y、x，新設定另含 lag_active。估計腳本以 stdin 接收同一份框。`estimate.R` 用 lm 的 QR；`estimate.py` 以修正 Gram-Schmidt 消去控制量與固定效應。iid 採殘差自由度 N−K，HC1 乘 N/(N−K)，App 群聚變異乘 G/(G−1) × (N−1)/(N−K)。K 含截距與虛擬變量，G 為 App 數。雙側 95% t 區間自由度為 N−K 或 G−1。
- `out/estimate.txt` 的 N 行、term estimate se 標頭與 x 行供 P01 抽取。`out/model.json` 為 ariadne.model-report/v1，含 term、engine（版本、算法、精度、缺失策略和預設）、formula、weights、sample、products、n、inference（誤差設定、組數、自由度、點估計、se、level、ci、條件）。
- `--joint sample` 從 A 到 B，`--joint spec` 從 B 到 C。joint.cells 保存兩格 settings、estimate、se、n。method 為 cluster_bootstrap，seed 6104，reps 199。每次以 App 有放回重抽，同一抽樣同時計算兩格，以後格減前格，取排序後第 5 與第 195 個差值。

## expected.json、paper/table.json 與 repair/activity.csv

`oracle.py` 不讀估計腳本或運行結果，以正規方程消元獨立求點估計和 x 的影響權重。expected.json 的 lists、kept、units、samples、exits、cells、reselect、deltas 分別為名單、保留記錄、單位（x 為比例）、各格鍵與排除、A→B 退出、各格估計及三種 se、重選結果與差值。例 a01-2025-06 的 reason 為 gap，missing 為 lag_active。paper/table.json 固定 term x 與 cells 的 A/B/C 係數。repair/activity.csv 是從原月檔重建的正確右表，用來在暫存區替換對調資料後重新執行三格。

不同 Python 版本的浮點求和順序會改變最末幾位。核對器與檢查器只對估計、標準誤、區間端點和差值使用 `math.isclose`，相對容差 1e-9，絕對容差 1e-12。兩值的絕對差須小於或等於兩個界限中較大者，接近零時用絕對界限。樣本鍵、排除原因、計數和其他離散值精確比對。相同版本、相同環境下連續兩次重寫 expected.json 必須逐位元組相同。清單與參考檔重生、聯合運行重跑的報告也保留逐位元組檢查。

基準及兩份補前期資料各須有 15 款產品，產品集合與候選面板相同。核對器按 App、月份比對全部活躍值和月檔，包含未用於當期估計的八月。prior-only 只增加 2024-12 的 15 筆，with-prior 在此基礎上再補 a01 的 2025-05。

## trials/ 合成試用

以下均為離線測例，供測試程式讀入。每份 JSON 以 synthetic 標明。證據樣本只描述輸入形態，需要實際查驗核心證據時，測試端須用本次建立的工作區紀錄和摘要替換它們。

| 檔案 | 欄位、取值與例子 |
|---|---|
| criteria/v1.json、v2.json | criteria 的 id、measure、threshold、text 和 chosen_by、at。v1 的提醒次數門檻為 0，v2 在首場開始後改為 1，after_start 為 true。 |
| materials.json | materials 列出 id、equiv 與 difficulty，例如 sample-a、a、2。 |
| sessions/*/start.json | seq、participant 的 role 和 code、task、tool、material、equiv、difficulty、pair、order_index、error_position、started_at、criteria_lock、interview。old40 為 seq 1，全部 22 場鎖定 v1 的 SHA-256。 |
| sessions/*/end.json | goal_set_at、adopted_at、adopted_confirmed_by、ended_at、segments、errors_found、help_requests、external_reminders、answers、retell、checks。每個檢核有 passed、evidence 和 confirmed_by。new40 的 checking 是 30 分鐘。 |
| evidence/*.json | 模擬的 id、kind、study、session、version、at 和核對內容。end 引用相應檔案的 SHA-256。例如 miss-june-sequence 的 exits 有兩個月，回答只列一月。 |
| adoption/interest.json | 六階段的 observed、at、evidence、payer。採購、預算、付款留 null，未觀察。 |
| decisions/*.json | criteria、decided_by、outcome、per_criterion、failing_step、retest、hypothesis_outcome、tool_outcome、reason。stop 固定原結束檔摘要，incomplete 為缺復測的 rework 反例。 |
| sessions/next-reminder/corrections/v1.json | at、reason、segments。決定後才把 checking 從 5 分鐘更正為 10 分鐘，原決定仍取舊版。 |

檢查器按任務代碼核對必答項和證據類型，逐場比對回答、證據、研究者確認與預期成敗。未完成採用的場次所有必答項都不通過。兩份決定都引用 next-reminder 的原始結束紀錄，檢查時按場次 id 找檔，再核對 SHA-256 和更正時間。

逐字比對只用於合成場次。檢查器用 sequence 的步驟順序查出兩步解釋，用 run 的記錄鍵和保留狀態查出示範中恢復了什麼。數字來源、未知事項、接手者的三項複述及否決理由也有固定答案，見 `check.py` 的 `ANSWERS`。空白記為未答，文字與證據不符記為答錯。真實試用由研究者判斷回答，檢查器不評判真實措辭。

試用紀錄的時間戳一律用 UTC，格式為 `YYYY-MM-DDTHH:MM:SSZ`。查看時間須在本場取得撤回證據之後或同時，且不得晚於採納或結束。版本號是正整數，恢復成功時 `kept` 是整數 1，布林值不算整數。

次日查驗用兩份合成證據。withdraw 的 `decided_at` 是前一天的決定時間，`from_version` 是撤回目標版本，`at` 是本場取得該決定的時間。view 的 `withdrawal` 指向同場的撤回證據，`at` 是查看時間，`viewed_version` 是實際查看版本。兩份證據的摘要均列在 old_version 中。next-ok 查到目標 v1，next-wrong 查到 v2，next-reminder 查到 v1 但用過外部提醒。

## 第 8 節條目對照

檢查器的 PASS 表示觀察結果符合預期，包含下表明列的故障。負例仍能完成 P01 運行。變體目錄名下的字母指其中同名清單，例 `variants/drop-one/B.manifest.json`。

| 條目或情形 | 檔案、清單或場次 | 核對結果 |
|---|---|---|
| 課題與 P02 結構 | data、t04.lineage.json、levers.json、A | 120 個單位與 390 條 PathUp；恢復 n0008 改變一個單位和估計 |
| 模型槓桿提案 | levers.json、A | 由 A 提案得到 B、C，樣本與估計同該格清單；清洗對照表拒絕二者，並指向分步比較 |
| 月度來源與名單 R09.16 | audit.json、products.csv、A、reselect | 12 與 10，交集、退出、新進、聯集為 7、5、3、15 |
| 三格與自動刪行 R10.04、V255 | A、B、C、D | A→B 一月整月退出 12，六月部分退出 1。未給 D 為 not_estimable，給 D 時只剩 83 |
| 兩步差值 R10.05 | joint-sample、joint-spec | 樣本一步絕對值小於設定一步的十分之一。區間包含各自的差值，重跑位元組相同 |
| 誤差與雙引擎 R09.14、R10.11 | A、iid、hc1、python-A 等 48 組合 | 24 對引擎的點估計和 se 一致，三種誤差設定的點估計相同 |
| 補齊前期 | with-prior A/B/C/D | 補 2024-12 與缺的五月，四格 96。D 未提供為 absent，提供為 ok |
| 只補前期 | prior-only A/B/C/D | A 為 96，B/C/D 為 95。未提供 D 仍缺六月一鍵 |
| swap-months | swap-months A/B/C | a02 三、六月交換 month，119 行、鍵集合、13 筆退出不變。來源錯配兩處，C 改變 |
| swap-values | swap-values C | 同兩行交換 active，月份原位，來源錯配兩處 |
| zero-fill | zero-fill A/B/C/D | D 以 0 補首月 12 鍵，仍少六月 1 筆，標記 fill_zero，判 zero_filled |
| zero-fill-silent | zero-fill-silent A/B/C/D | 同樣的 95 行及補零值，報告寫 listwise，仍判 zero_filled |
| drop-one | drop-one B/C | 都只有 82，漏 a02-2025-04，sample_mismatch |
| frame-missing、frame-dup | 各 C | 入樣均 83，frame 分別漏掉、重複 a01-2025-02 |
| report-lies | report-lies C | terms 漏 lag_active，model_mismatch |
| engine-default | engine-default A | 僅 Python 估計檔關閉群聚修正。與 R 的 A 首次分歧為預設值，se 改變 |
| y-edit | y-edit A | a01-2025-01 的 y 加 1，鍵不變，輸入不同 |
| wrong-product | wrong-product A | 重選仍 10 款，a07 被 a08 取代，sample_mismatch |
| fe-smuggle | fe-smuggle B | --sample 夾帶 fixed_effects，宣告無效 |
| stage-edit | 根目錄 stage-edit | 第二段 cat 加 -u，比較前提不符 |
| cross-study | cross-study A | 輸入相同，研究識別為 t04-other，不可混用 |
| bad-probe | 根目錄 bad-probe | R 探針只給主次版本，完整匹配失敗 |
| 修復材料 | repair/activity.csv、paper/table.json | 修復後三格逐一符合表內係數 |
| 核對與再生 | oracle.py、expected.json、generate.py | 獨立數值、樣本、排除與退出原因，所有清單與參考摘要可重生 |
| V317、V321 | old40、new40、interest.json | 40 對 20 + 30，人時多 10，等待 7 另列。未觀察的階段保留空值 |
| 任務通過與失敗 | old40 / miss-june，rescue / retell-only，next-ok / next-wrong / next-reminder，retell / no-reason，demo / demo-partial | 依序為 t04_handover、v308_rescue、v324_next_day、r18_10_retell、r18_16_demo |
| 配對與例外 | time、reverse、cross-person、cross-task、duplicate、unpaired、unfinished | 前兩對交換工具先後和錯誤位置；其餘分別跨人、跨任務、重複工具、落單或未採用 |
| 事後變更與缺證 | criteria/v2、decisions/stop、next-reminder/corrections/v1、decisions/incomplete | 首場後改條件、決定後更正、retest_missing |
| 真實 CLI 檢查 | check.py、test_app.py | 臨時反例中錯誤後綴與複合鍵不合資格；錯誤產品、月份即使 P02 合格也拒絕 |

## 檢查器與測試

`check.py` 只使用 TMPDIR 下已建置的 ariadne。逐份執行 baseline digest、run、compare。以 serve 的回環接口讀取成員路徑並建立選區。對同一份通過的合成預覽，先測管線正確句、偽終端錯句與 EOF，要求無新增授權。最後等提示後以偽終端確認，註記「合成測試授權」，使用一次額度執行 branch run。這條測試路徑只處理新建暫存工作區內的合成 T04。真實研究由研究者在終端確認。

`test_app.py` 以無終端子程序執行檢查器，在暫存副本測試重生、移除腳本後重算、變更資料、宣告與試用條件。模型報告和輸入核對依本目錄的獨立計算驗證。試用樣本供後續接入測試，未經實際參與者試用。

