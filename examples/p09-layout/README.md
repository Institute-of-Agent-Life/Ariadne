# P09 合成布局樣例

這裡的兩項研究、輸入、螢幕、模型和劇本全為合成。本機 CLI 產生運行封存，`ariadne serve` 保存選區，Go 探針使用 `jobs.Store` 登記並完成工作。桌面痕跡、P05 活動與討論、P09 布局及設定均由測試在暫存目錄按劇本組裝。這些回放只驗證核對器。53 項本輪驗收仍為 pending。

## 離線執行

在倉庫根目錄執行。需要本機 Go、系統 Python 3.9、標準庫及可執行的系統暫存目錄。測試自行在專用暫存目錄建置 CLI 與探針，僅透過本機回環位址呼叫選區接口。合成回放的 `runs/` 連至同一份唯讀使用的暫存封存副本，刪改封存的反例另用獨立副本。缺工具即失敗。生成器使用已建置的 CLI 計算基準清單確認摘要。

```sh
export TMPDIR="$(mktemp -d)"
export GOTOOLCHAIN=local GOPROXY=off GIT_OPTIONAL_LOCKS=0 TEST_TELEMETRY_DIR="$(mktemp -d)"
go build -o "$TMPDIR/ariadne" ./cmd/ariadne
go build -o "$TMPDIR/jobs_probe" examples/p09-layout/jobs_probe.go
python3 -I examples/p09-layout/check.py --self-test
/usr/bin/python3 -I examples/p09-layout/test_layout.py -v
/opt/anaconda3/bin/python3 -I examples/p09-layout/test_layout.py -v
python3 -I examples/p09-layout/acceptance/check.py
```

維護合成樣例時才執行 `python3 -I examples/p09-layout/generate.py`。它按固定順序寫 UTF-8 JSON，只寫變動的清單與預期。CI 不執行生成器。核對器不匯入生成器或測試，失敗輸出 `FAIL` 和欄位，退出非零。

## 輸入與預期

- `baseline/{jia-a,jia-b,yi-a}.manifest.json` 各有一份同名 `.lineage.json`。前者用 `ariadne.baseline/v1`，`files` 登記 CSV、`estimate.py` 和單一來源聲明的路徑、角色、SHA-256，`steps` 執行分析，`extract` 抽取 x、標準誤、N 和樣本鍵，`reference` 指向手算的 `all.txt` 或 `text.txt` 及 `{jia,yi}-sample.csv`。後者用 `ariadne.lineage/v1`，`study.id/branch.id` 組合為 `jia/a`、`jia/b`、`yi/a`，`levels` 對應 sample、unit、membership、record，`flow` 含 `f-clean`，`theory` 和 `binds` 連到 x 與 y。
- `baseline/{jia,yi}.csv` 每列是合成記錄，`comment_id` 如 `jia1`，`unit` 是產品月鍵，`text/account/seq/source_batch` 對應原文、帳戶、採集序和批次，`label` 取 0 或 1，`y` 是單位得分，`synthetic=1`。每個研究有五個單位。x 以百分數計，即 100 × 分子 ÷ 分母。第一個單位在 all、text 下分別為 200/3、50，其餘為 0、100、0、100。兩份手算參考採含截距的 OLS，每增加一個百分點的係數和標準誤在 all 為 0.0267391304、0.0138602940，在 text 為 0.0300000000、0.0118321596。封存 `outputs/out/tables.csv` 的 `table_id=all|text`，`row_key=x`，`coefficient` 與 `N` 是對照欄。甲 A 和乙 A 以 all 作基準，甲 B 用 text。共用原始資料不共用運行號。
- `model/{one,two,three}.json` 各有兩個 P04 離線回合。按 `turns` 順序匹配 `expect.tools` 和 `expect.contains`，取 `response.text/tool_calls/usage/request_id`。工具調用為空，用量是合成整數。首輪用準備階段的問題，第二輪只供 V333-send。測試自行按劇本匹配，無外部模型連線或計費。
- `screens/single.json` 和 `dual.json` 含 `schema` 與 `displays`。各屏的 `size`、`work_area`、`scale`、`internal`、`origin` 用主屏左上為原點的 DIP。主屏 1512×982，副屏 2560×1440，依 origin 排序。去掉 work_area 後用排序鍵、緊湊 UTF-8 JSON 的 SHA-256 前 16 位作 env。`hotplug.json.sequence` 按檔名列出 dual、single、dual、single。
- `strings.json.strings` 集中保存簡體輸入。每項有 `rule/kind/text`。原句用 `source`，組合用 `derived`，後者另含 `base/at/insert`，表示把 insert 的文字插到 base 的 at 處。例如 `early` 使用 `base`、2、`first`。V331 借用 base 作起句。V332 的 complete 本身是 source，核對時也重算。變體以 `variant=order-swapped` 區分，不對應額外驗收項。光標和選區為從零開始的 UTF-16 碼元，選區採左閉右開。本組沒有輔助平面字元，與相同字串的 Unicode 碼位索引相等。`typed` 由 `conditional` 在 12 插入 `first` 得出，僅供反證閱讀狀態。整合時另以本機原文核對 source。
- `scenarios.json` 的 `studies` 登記 id、synthetic、介面 label、分支、討論分支及兩個記錄鍵。甲的畫布用 a、討論用 b，乙兩者用 a。`assistants` 對應模型檔名，`compare` 指定對照組與四個目標，`prior_feedback` 給出 V334 起點前另一節點的 accepted 記錄，`presets` 將 lab、meeting、dorm 對應到顯示名稱。`geometry` 的每組數為 [x,y,w,h]，target 包含單元格和行列標題。主窗與面板採固定合成座標，副窗在第二屏時左上為 [1580,40]。
- `cases[].initial` 給定 screen、container、draft 鍵或 null、caret、focus 和 mode。每步有唯一 `step` 和 `op`。例如 `{"step":"v332-03","op":"type","insert":"first"}`。輸入只接受字串鍵。`seconds` 指合成等待時長，`idle_seconds=5`。`clip_width` 為 200、240 或 300 DIP，`when` 指定免打擾的 surface 與 activity。
- `expected/<case>.json` 包含 synthetic、case 與有序 steps，每步是 `{op,screen,trace,delta}`。trace 逐欄對應下表，`$utc` 表示只比對 UTC 順序和規定間隔，`$str:early` 取字串值，`+0`、`+1` 等是從起點累積的整數增量。`$monotone` 指同一研究的非遞減整數。`delta.p05/messages/p04/layout/settings` 是本步的事件類型、新發言、工作及其階段、布局事件、設定變動。`delta.used` 為本研究在該 env 已用布局版本的累積增量。預期只由劇本和字串計算。

| 劇本 | 操作與核對重點 |
| --- | --- |
| V330 | tree、model、data、evidence、discussion 對應 depth 0–4。往返後 float、resize、type、view-a，leave、yi、reopen 分開核對兩個研究，再切換容器。 |
| V331 | save-lab、save-meeting、save-dorm 保存當前方案。plug、unplug 按環境恢復，type 後切換 node、right、float，decide、suggest 後 ignore，最後選 meeting、lab。 |
| V332、V332-read | start、unplug 分別從輸入和讀表出發。輸入組執行 type、preview、apply、type，再 plug、unplug。 |
| order-swapped | preview 後輸入 each，apply 後輸入 first，兩次輸入的位置分別為 2 和 4。 |
| V333 | pause、wait、type 後以 source 打開甲 B 的 jia1。decide、suggest、ignore 後寫 quiet，再 decide、repeat、preview、dismiss。兩次決策各有一筆活動。原文面板不替換甲 A 的畫布。 |
| V333-elsewhere、V333-typed | 設定與 V333 相同。第二次 decide 後，前者以 focus-discussion 移至討論，後者輸入 first，再以 focus-source 回原文，沒有新 view。兩者 repeat 均有提示，再 ignore。 |
| V333-immediate | 適配後立即展開，續寫時保持焦點。 |
| V333-idle、V333-send | near、type、tick、expire 分別觀察重計時前後。另一組 wait、type、saved、reply、send、type 區分保存、舊工作回覆、研究者發送和續寫。 |
| V334 | 每輪 all、text、all、text。narrow 後依序 widen、retry。先檢查建議、ignore、browse 與 decide，再用 quiet 重複，最後手動 preview、dismiss。 |

## 暫存證據

1. 在獨立暫存目錄建立 `runs/`。三份清單各執行 `"$TMPDIR/ariadne" baseline run -manifest <清單> -runs <目錄>/runs`，再執行 `"$TMPDIR/ariadne" baseline compare <目錄>/runs/<運行號>`。從 stdout 的 `run … sha256 …` 記錄取得運行號，核對 `ariadne.run/v1` 的摘要與 succeeded、`ariadne.comparison/v1` 的 reproduced=true 及 runs、numeric、provenance、membership 四項 pass。清冊須覆蓋 manifest.json、登記輸入、輸出、環境探測及 `evidence/reference/` 下的參考表和樣本鍵。核對器按封存中清單的 reference.files、sample_file 驗證檔案與摘要，只從封存取係數。把三個符號放入 `bindings.json` 的 `{"synthetic":true,"ids":{…}}`，例如 `"$run:jia/a":"<運行號>"`。執行 `python3 -I examples/p09-layout/check.py --bindings <目錄>`。
2. 每個 case 用單獨的暫存工作區和痕跡目錄。前者設為 `ARIADNE_WORKSPACE`，後者設為 `ARIADNE_TRACE_DIR`。準備兩個研究和各自的一場討論。由核心回應補齊 ids，包括 `$task:jia/b/1`、`$msg:jia/b/1`、`$job:jia/b/one`、`$bp:jia`、乙的同類鍵、顯示建議的 `$suggestion:<step>`，發送組另有 `$msg:v333/1` 及 `$job:v333/<助手>`。不從畫面取綁定。
3. 佇列排空後保存 `start.json`。每步採一行 `trace.jsonl`。完成後排空、正常關閉，等待核心退出，再把該次的 `runs/`（含 `runs/RECEIPTS.jsonl`）、`selections/`、`sessions/`、`layouts/`、`discussions/` 和 `events.jsonl` 複製到痕跡目錄，寫 `end.json`。執行 `python3 -I examples/p09-layout/check.py --trace <目錄>`。預期檔與暫存實測分開，`real/` 留給 P09-I，本輪不提供真機資料。

核對器優先使用 `$ARIADNE_BIN`，未設定時使用 `$TMPDIR/ariadne`。缺少可執行檔或收據即失敗。`compare_copy` 在暫存副本放入收據與運行封存，排除舊 comparison.json，重跑 baseline compare。要求退出 0、reproduced 為 true 且比較檔逐位元組一致。同一程序只重用執行檔路徑、運行號、封存內各相對檔名與內容摘要、收據摘要全相同的成功結果。

`verify_outputs` 從登記的評論按單位與同文規則重建成員、單位、樣本和雙表，逐列核對 membership.csv、units.csv、sample.csv、tables.csv 及參考樣本。另以有理數計算迴歸統計量，分別核對 estimate.txt 和封存參考表的 N、係數和標準誤，容差取自清單。選區每筆須為 ok，沿 record、membership、unit、coefficient 追至 x。甲 B 的 jia2 在各層保留排除標示。

### 運行欄位與重現判定

下表依本版 `internal/baseline` 的 Record、verify、recompute 及 provenance 整理，只說明三份合成運行。「前置」表示核心在計算 reproduced 前已要求封存與回執一致。「影響」表示欄位參與四項結果的計算。「補查」列出本樣例的額外約束。即使比較輸出逐位元組相同，也必須有 `gaps=[]`。輸入行數無法核對時，核心可以同時給出非空 gaps 和 reproduced=true。

| run.json 路徑 | 核心對 reproduced 的覆蓋 | 本樣例的核對 |
| --- | --- | --- |
| schema、run_id、manifest_sha256 | 前置，核對格式、目錄、清單摘要與回執 | 對照綁定及登記的清單原件 |
| inventory[].path、sha256 | 前置，核對重複、清冊與檔案全集及內容摘要 | 補查清單、輸入、必要產物、日誌及參考檔均已列入 |
| derivation、refusal 及其子欄位 | 派生運行走另一流程，拒絕運行不會重現成功 | 兩者均須存在且為 null |
| status | 前置並影響 runs | 必須 succeeded |
| started_at、ended_at | ended_at 參與回執，先後次序不參與四項結果 | UTC，起點不晚於終點 |
| root、host.os、host.arch、host.ariadne | 不影響 | 核對非空描述，不回讀源目錄或以核對機的主機資訊代替 |
| environment.PATH、LANG、LC_ALL、R_LIBS、R_LIBS_USER、PYTHONPATH | 不影響，環境比對使用探測輸出 | 六個字串，沒有獨立的執行時環境副本 |
| files[].path、sha256、size | 前兩者影響 provenance.files，size 未涵蓋 | 清單、清冊、實際位元組數和摘要一致 |
| files[].role、rows、rows_reason | input 行數缺失只列入 gaps，來源比對依清單角色 | role 等於清單。已登記 CSV 的 rows 為去標題資料列數且無 rows_reason。script、support 為 null 並附「輸入行數未登記」 |
| files[].git、head | 不影響 | 按核心列舉值。not_in_repo 無 head，倉庫內各檔的 head 格式有效且相同 |
| reference_files[].path、sha256、size | 數值與樣本檢查使用封存實檔，未逐欄比對此陣列 | 每項快照須與指定檔、清冊及實際大小一致 |
| env_probes[].name、stdout、exit_code、timed_out、error | 影響 provenance.env，探測成功且 stdout 內容符合登記 | 名稱與 stdout 路徑逐項相符，退出 0、無錯誤且未逾時 |
| env_probes[].argv、program、stderr、duration_ms | 不直接影響 | 命令及程式對應清單，探測日誌為 logs/probe.名稱.stdout 與 logs/probe.名稱.stderr，時長為非負整數 |
| steps[].name、role、workdir、stages[].argv | 影響 provenance.commands | 逐項對應清單 |
| steps[].previous、timed_out、duration_ms、error | 未逐欄核對 | 本例無前序，未逾時、無錯誤，耗時為非負整數且不小於任何階段 |
| steps[].stages[].program、exit_code、stderr、duration_ms、error | 不直接影響 | 程式對應 argv[0]，退出 0、無錯誤。stderr 為 logs/step.步驟名.階段序號.stderr，序號從 0 開始。無階段 stdout，步驟 stdout 依清單查產物 |
| 探測與階段的 pid、pgid、started_at | 監管執行的可選欄位，本例未產生 | 若存在，程序號為正整數，時間為 UTC。無獨立程序日誌可重建實值 |
| outputs[].path、sha256、error | 影響 runs 是否收集產物，摘要非空不保證逐項一致 | 頂層及 steps[].outputs 均逐項比對，產物大小與摘要對照清冊及檔案 |
| outputs[].size、step，以及 steps[].outputs[].path、size、sha256、step、error | 未逐欄核對 | 兩處 step 都等於所屬步驟，無錯誤，兩份快照相同 |
| steps[].before、after，evidence_changed、originals_unchanged、undeclared_files | 非空影響 provenance.work_integrity 或 originals | 均須空陣列，沒有合法的異動子項 |
| steps[].undeclared_files、errors | 未獨立涵蓋 | 步驟未宣告檔案為空，運行 errors 省略或為空 |

### 合成回放約定

起訖檔的 `synthetic/case/at/p04_seq/studies/requests` 分別記錄合成標識、劇本、排空後的 UTC 邊界時間、工作日誌末序號、各研究邊界及相對請求檔名到原始位元組 SHA-256 的映射。研究鍵形如 `jia@synthetic`，內容為 `p05_seq/layout_seq/breakpoint:{id,version}/epoch/versions`，versions 以 env 為鍵。以 start.json 的各序號切分歷史與新增。建立討論寫 v1，之後保存草稿或游標另寫 v2、v3 等。起點使用指定版本，既有事件和版本數量不固定。V330 甲從無已存布局開始。所有 seq 從 1 連續，JSONL 每行以 LF 結束。時間採 UTC 的 ISO 日期、T、時分秒、可選 1–9 位小數及 Z。整數欄位拒絕布林值和浮點數。

以下列出合成測試對接口未細定部分所採用的取值。整合前須用真實核心及桌面輸出確認。

- `jobs_probe.go` 從標準輸入讀取合成任務陣列，每項有 task、message、turns，每回合指定 actor、provider、tokens。參數為空白暫存工作區路徑。探針將各任務的同一則發言交給三位助手。測試直接複製 `jobs.Store` 寫出的 `events.jsonl`，逐工作核對 registered、reserved、intent、started、exited、settled。不同助手可交錯。
- P04 行包含 seq、at、task_id、job_id、type、data。task.study 是 jia 或 yi。各 model_turn 的 parent 為空，step_key 形如 `question-jia/one`，origin_step 各自獨立。每階段核對 request_id、task_id、job_id、step_key、origin_step、executor、context_id、context_sha256。exited 與 settled 核對 outcome，只有 settled 核對 usage.tokens。若有收據，核對其 job_id 和 outcome。未知擴充欄位忽略。登記時間不得早於相應的 discuss_send。全部 registered（含未綁定歷史工作）的 task_id、parent、step_key 組合唯一。每個 context_id 只屬一個任務，64 位十六進位 context_sha256 可以跨任務相同。只有合成自測與重放要求 context_id 等於發言號，實際 --trace 將它視為核心分配的識別。
- V333-send 的日誌使用真實事件形狀組成合成時間線。第三位助手在起點前已 started，reply 只完成舊工作。send 增加一筆 discuss_send、一個請求和三個工作。這部分時間及新增工作均屬模擬。
- `sessions/<study>/activity.jsonl` 的 seq、at、actor、type、request_id、study（`{id, synthetic}`，與所在目錄一致）配合 view、discuss_* 的 pos，決定用 place/ref，leave 用 events_seq。pos 記 place、viewport、filters、breakpoint、version、discussion。place 帶 branch、run、run_sha256、map、object、context。context 取 study、branch、run、map、object.{kind,id}、anchor、sample、time，研究識別為字串。討論用 flow/f-clean，原文為 flow/record，畫布用 tree。初始歷史可含 open_study、discuss_send、discuss_draft、discuss_read、cursor、view。核對最後畫布位置的 depth、table（含 scroll）、selection 等完整快照，討論讀取 scroll 與輸入焦點分開核對。
- `breakpoints/<id>/v<n>.json` 核對 kind、place、viewport、selection、editor.fields.draft、editor.focus、anchors、events_seq。合成 sha256 對移除 request_id 和 sha256 的規範內容計算。同一斷點若重用請求號，內容必須相同。v1 之後依序保存，首次引用新版本須為 discuss_draft 或正文不變的 cursor。閱讀與後續發送只能引用已保存版本。每次發送均須有相符的請求、發言號與位置。
- `selections/<id>/selection.json` 由 `POST /v1/selections` 取得。id 是 `sel-` 加上 `sha256(run + "\n" + request_id)` 前 32 位。selection.sha256 對檔案原始位元組計算。逐一核對 context、synthetic、items 的 run、record、unit、start、end、text、record_sha256、path_up 與狀態。材料另從對應運行封存的記錄計算。
- `discussions/requests/<id>.json` 與 `discussions/<task>/messages/<id>.json` 核對 request_id、task_id、message_id、channel、executor_sha256、selection、materials 和 question 或 text/pos。request_sha256 對去掉該欄的規範 JSON 計算。`materials/v1.json` 為兩個 record，核對 run、run_sha256、id、version、sha256、start、end、label。只新增請求檔也會改變邊界。
- `layouts/<study>/events.jsonl` 的 seq、at、request_id、type、env、actor、data 對應 env_changed、fit、window、handoff、applied、preset_applied、suggested、feedback。`envs/<env>/v<n>.json` 用 ariadne.layout/v1，逐版比對完整 displays、main、discussion 各容器尺寸、focus_mode、source、at、request_id 和 base_version。`presets/<name>/v1.json` 是布局陣列。`feedback.jsonl` 按 suggestion_id 配對 shown 和 response，每個識別只可有一次 shown 和至多一次終態。round_id 使用當時的節點、研究與最近已記錄 decide 或 run_request 的實際 seq。ignored 需要相隔至少 60 秒，或有使用者在回應之前切換焦點的事件。V334 只允許一組 prior_feedback（compare_tables/difficulty，**預置，觸發依據未核對**）。shown 與 type=response 的 accepted 均須在起點前。此組只證明接受歷史，無從推斷當時的可見性或調整次數。其他顯示均須有觸發依據。預覽不增加布局版本。
- `layouts/_researcher/settings/v1.json` 在起點前保存研究者層設定。合成版本使用 request_id、at、target、base_version、set、remove。研究者層 set 是 `{"preview":"after_idle","idle_seconds":5}` 等，preview 可取 icon、immediate、after_idle、after_send。研究層 `layouts/jia@synthetic/settings/v1.json` 加上 study，quiet 步的 set 如 `{"quiet":[{"surface":"source","activity":"read"}]}`。研究層按欄覆蓋研究者層，起始 base_version 為 0。核對逐步時間、版本與設定檔全集。
- 每步 `trace.context` 包含 ctx_seq、compare、visibility。端到端測試須直接抄錄應用 `subscribeContext` 的快照與後續事件，禁止由劇本 compare、表格切換或截圖推定。每研究 ctx_seq 不遞減。無對照時後兩欄均為 null。V334 的 compare_id 為 pair，compare.targets 包含 all、text 各自的 x 列與 coefficient、N 欄。visibility.targets 使用如 `{"id":"all/N","visible":false}` 的格式。
- V334 兩表使用相同的合成量測尺寸。含標題的矩形從側欄預設左緣減去 clip_width 處開始，y 和高度沿用 geometry.target。係數寬 200，樣本量連同行標題寬 420 DIP。初始可用寬度為 420。核對器拿主窗邊界和實測面板矩形重算遮擋。difficulty 時至少一項不可見。原文和表格情境取最近一次 view、discuss_draft、discuss_send、discuss_read、leave 或 open_study，配合當步焦點與對照組判定。決策不更新閱讀位置。

### 歷史事件與回饋

- `jobs_probe.go <工作區> history` 在標準 38 行之後以同一 Store 寫入 22 行未綁定工作。模型回合 `past-turn` 被接納後失去回覆，研究者確認供應方 `offline-turn` 的用量 8。`resolved` 保留 `cost_state=unknown`、費用 0，下一筆 `settled` 才按供應方記帳。子工作 `past-tool` 仍引用這個回合。離線查詢只對 `past-lost` 回答查無委派，放棄後 `past-retry` 以 `continues` 接續。全程不呼叫外部執行者。
- 以下行號對應 `29f883d` 的 `internal/jobs/jobs.go`。通用核對器依 633–657、720–729、751–774 檢查歷史。尚未接納、無執行紀錄且歷史完整的委派可直接放棄，`history-no-query` 實際不注入 Query，`not_found=false`。指定的 `history` 回放則另查 `not_found=true`。有執行紀錄時，查無請求也不能釋放預留費用，放棄須有 `accept_unknown_cost`，事件為 `resolved`。
- `resolution-controls` 單獨產生費用與終態對照。依 596–628、659–666、679–681、707–719、789–798，已入帳且供應方、金額與總費用相符的用量可直接核實，新用量須有 `confirm_usage`。用量衝突會阻止處置與結算。依 775–780，外部工作的 failed、stopped 可直接核實。依 730–749、782–788，離開證據和產物僅用於有可核實回執的腳本工作，成功核實時寫 exited。探針只核對日誌可見的條件，檔案與回執本體由核心檢查。
- 核心寫入完整 Job 的事件有 registered、reserved、intent、started、exited、settled、waiting、blocked、reused、stop_requested、paused、resumed、unverified、resolved、abandoned。另接受 usage_conflict 形狀的 Job。所有快照都按登記核對身份、上下文、父子關係與延續關係。未知的 Job 事件報出類型和工作號。已綁定回合另依劇本核對進度。未綁定工作可只留下部分生命週期。
- 非空 parent 指向同任務較早的登記。tool_call 必須有 model_turn 父工作，run、preview 有父工作時須為 tool_call。continues 指向較早且 origin_step 相同的登記，可跨任務。
- 歷史每版獨立核對正縮放、地圖和焦點範圍。保存活動須與該版視野、游標相符，cursor 保留正文。篩選以當版活動為準，若斷點也保存 filters，兩者必須一致。舊版可有不同視野，僅最後狀態對照劇本。每次重讀均核對所屬任務、位置、已保存版本及發言是否已存在。P05 發言按活動順序判定，助手回覆以當時已完成的同任務 model_turn 核對，scroll 也核對其發言與非負 offset。
- 歷史和新增 decide、run_request 先核對 researcher、有效 ref、完整 place 及版本。歷史非預置 shown 依顯示前最後的閱讀狀態活動判定。read_source 取評論 view，compare_tables 取已登記表格的 view，browse 取其他 view，write_draft 取 discuss_draft，discuss 取 discuss_send 或 discuss_read。leave、open_study 中斷證據。決策只更新輪次。歷史沒有調整及可見性證據，difficulty 唯一例外是 V334 的預置。新增步驟仍使用當步畫面和焦點。
- 每個研究內，情境、節點、決策序號相同的觸發只消耗一次，歷史先消耗。按情境與終態統計回饋，同一建議只計一次。歷史無終態的顯示不計接受。

### 普查識別與允許清單

`test_census.py` 的 `ALLOWED` 按來源、紀錄種類、角色與欄位路徑逐項定義理由。V332、V334、history 各自枚舉，另以 run 枚舉甲 B 真實封存。例子包括 `history.activity.discuss_read.earlier1.pos.discussion.message_id`、`history.job.unverified.unbound.data.context_id`、`V334.feedback.shown.preset.reason`、`run.files.input.rows` 和 `run.steps.[].outputs.[].step`。列表索引以 [] 合併，同名欄位只在同一來源和角色內取一值。各類痕跡另刪除與重複一筆。普查依原始副本逐次更新引用摘要及連續序號，改運行紀錄時重建回執並實際重比。未修改的清冊實檔沿用原摘要，清冊本身是改動目標時保留該改動。每個來源復原後重驗，新增存活或既有允許項失效均報錯。從 Git 工作區匯出時可能沒有可選 head，實際總數以測試輸出為準。

### 待整合者確認

- 模型回覆正文的保存位置尚未定稿。定稿後補一條斷言，按發言識別與助手 job_id 定位回覆，核對正文與指定模型回合的 response.text 逐碼位相同。目前只核對發言與工作身份及相應階段。
- P04-C 定稿實際發送內容的格式後，按每個工作的 context_id 找到該次發送的完整內容，依定稿序列化方式重算 SHA-256，與登記的 context_sha256 比對。目前只核對格式、任務歸屬與階段一致性。

## 第 11 節與第 8 節核對表

① 現在可執行，② 手寫假痕跡，③ 驗收清單。測試名均位於 `test_layout.py`，表中的函式除特別標示外均在 `check.py`。

| 類別 | 條目或痕跡欄位 | 檔案 | 斷言 | 測試或命令 |
| --- | --- | --- | --- | --- |
| ① | 研究、分支、清洗節點、雙表、評論 | baseline/*、scenarios.json | sources、archives 核對單一聲明、封存、x、N、研究分支 | test_archives_and_cross_binding |
| ① | 單雙屏、插拔順序 | screens/*.json | screens 核對描述、順序和 env | test_self_test_and_recovery |
| ① | V331–V333、order-swapped | strings.json、scenarios.json | strings、validate_case、infer 核對引用、組合、UTF-16 位置 | test_strings_and_order |
| ① | 離線助手、劇本完整性 | model/*.json、scenarios.json | models、validate_case 核對兩輪、觸發片段及動作序 | test_self_test_and_recovery |
| ① | 生成與獨立預期 | generate.py、expected/*.json | self_test 另算逐步結果和反例，重跑生成比較全檔摘要 | test_self_test_and_recovery、generate.py |
| ① | 運行、比較、清冊與參考檔 | runs/*、bindings.json | archives 核對 schema、四項 pass、產物與逐檔摘要 | test_archive_inventory_and_references、test_archive_recomparison_and_receipts、test_recomputed_run_metadata、test_percentage_selection_paths |
| ① | 同一發言的三位助手 | jobs_probe.go、events.jsonl | jobs_check 核對真實登記、步驟鍵、階段綁定和收據 | test_store_journal_and_binding、test_history_job_registration_and_context、test_job_recovery_and_ancestry |
| ① | 外部處置與結算 | jobs_probe.go、events.jsonl | resolution_check、settlement_check 核對證明、費用與次序 | test_external_exit_evidence、test_external_artifact、test_provider_mismatch、test_unconfirmed_usage、test_negative_usage、test_usage_conflict、test_resolution_settlement |
| ① | 放棄與既有結算 | jobs_probe.go、events.jsonl | Registrations 核對一般路徑，指定回放另核查詢 | test_history_requires_query、test_abandon_without_query、test_unknown_cost_hold、test_already_settled_usage、test_external_failure_or_stop |
| ①② | 選區原件及討論引用 | selections/*、discussions/*、activity.jsonl | selection_check、place 核對真實選區、材料、模擬討論與位置 | test_selection_archive_and_context、test_all_selection_paths |
| ② | 起點歷史、完整位置與版本 | start.json、activity.jsonl、breakpoints/* | prefix、checkpoint 比對原文、選區、游標、重送與版本 | test_history_and_breakpoints、test_saved_version_activity、test_version_viewports_and_earlier_reads |
| ② | 發送與工作登記 | activity.jsonl、events.jsonl | jobs_check 由發言綁定核對時序與各自階段 | test_send_causality_and_interleaving |
| ② | 決策、輪次與唯一終態 | activity.jsonl、feedback.jsonl、布局事件 | Logs、consume_layout 核對決策及回應順序、情境變化與間隔 | test_feedback_authority_and_ignore、test_historical_feedback、test_decision_authority_and_rounds、test_history_activity_scenarios |
| ② | 設定層與免打擾 | layouts/*/settings/*、expected/*.json | Settings、verify_advice 核對增量、有效設定和自動預覽 | test_settings_evidence |
| ② | context.ctx_seq/compare/visibility、原文與對照 | trace.jsonl、activity.jsonl | reading_state、context_check 核對最近活動、焦點、對照組、可見矩形 | test_reading_state_and_focus_only_mutant、test_quiet_variants_and_context |
| ② | 每步正例、反例、復原 | trace.jsonl、expected/*.json | trace_check 核對步數、次序、型別和精確欄集 | test_each_step_and_recovery |
| ② | step、at | trace.jsonl | journal、utc、verify_time 核對步號、先後和重計時 | test_clock_and_timer |
| ② | study.id、synthetic、windows[].role/display/bounds/container/geometry | trace.jsonl | compare_trace 比對研究、主副窗與 simulated 邊界 | test_rendered_identity_and_visibility |
| ② | canvas.branch/object/viewport/selection/depth/table | trace.jsonl、activity.jsonl | infer、consume_activity 核對 kind/id/version、深度、表列與可見性 | test_rendered_identity_and_visibility、test_input_preview_and_ignored |
| ② | discussion.rendered_task_id/node/header/messages/citations/read_scroll | trace.jsonl、materials/v1.json | compare_trace、Logs 比對分支、原句、兩條版本引用 | test_rendered_identity_and_visibility、test_materials_breakpoint_and_layout |
| ② | discussion.input.text/caret/selection | trace.jsonl、breakpoints/* | checkpoint、compare_trace 逐字、逐碼元及逐版核對 | test_input_preview_and_ignored |
| ② | panels[].container/window/rect/visible | trace.jsonl | compare_trace 比對矩形，檢查浮窗與可見目標交集 | test_rendered_identity_and_visibility |
| ② | preview.visible/auto_opened/options、advice.visible/suggestion_id | trace.jsonl、feedback.jsonl | infer、consume_layout 核對預覽、忽略、免打擾和候選目標 | test_clock_and_timer、test_authoritative_events_and_recovery |
| ② | focus.testid/surface、focus_events[].at/from/to/cause、owner.window/epoch | trace.jsonl、布局事件 | compare_trace、consume_layout 配對交接、焦點和 epoch | test_input_preview_and_ignored |
| ② | logs.p05_seq/p04_seq/layout_seq/breakpoint.id/version | 起訖檔、trace.jsonl、三類日誌 | prefix、consume、finish 核對連號、基準、逐步增量及尾端 | test_log_gap_start_and_end、test_wrong_step_and_bound_identity |
| ② | 任務、發言、工作綁定與新增量 | bindings.json、events.jsonl、activity.jsonl | jobs_check、consume_activity 比對任務、助手、階段與輸入 | test_extra_job_or_send、test_authoritative_events_and_recovery |
| ② | 所有建立和後續請求 | discussions/*、起訖檔 | request_hashes、request 比對全集與摘要 | test_orphan_request_only、test_request_content_and_start_digest |
| ② | 預覽、忽略、命名方案和已用版本 | layouts/* | applied、finish 比對已存幾何與實際檔案全集 | test_saved_layout_without_event、test_materials_breakpoint_and_layout |
| ①② | V332、V334、history、run 欄位普查 | test_census.py、三套暫存痕跡及真實封存副本 | 各類記錄逐路徑改值、刪除及重複，同步引用摘要和序號，存活集合須與 ALLOWED 逐項相同，復原後重驗 | test_trace_census |
| ③ | 55 項範圍與證據 | acceptance/{scope,p09}.json | acceptance/check.py 核對固定鍵、scope、終態門檻及倉庫測試名 | test_acceptance_scope_final_and_evidence |

`scope.json.rules` 固定每個 rule 的 scope。`p09.json` 含 final 和 items，逐項有 rule、scope、synthetic、evidence、real、reason。53 筆 in_round 先用 pending，real-display-hotplug 為 real_pending，q-followups 為 deferred、synthetic=n/a。evidence 初始為空陣列，pass 至少要有可找到的測試名，之後可列運行號與正整數事件序號。real 取 pending 或 n/a。final=true 時所有 in_round 必須 pass。
