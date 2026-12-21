# P09 合成布局樣例

這裡的兩項研究、輸入、螢幕、模型和劇本全為合成。運行封存由本機 CLI 真正執行產生。桌面痕跡與 P04、P05、P09 紀錄只在測試的暫存目錄手寫組裝。所有驗收結果保留待核狀態。

## 離線執行

在倉庫根目錄執行。需要本機 Go、系統 Python 3.9、標準庫及可執行的系統暫存目錄。測試自行在專用暫存目錄建置 CLI，缺工具即失敗。生成器使用已建置的 CLI 計算基準清單確認摘要。

```sh
export TMPDIR="$(mktemp -d)"
export GOTOOLCHAIN=local GOPROXY=off GIT_OPTIONAL_LOCKS=0 TEST_TELEMETRY_DIR="$(mktemp -d)"
go build -o "$TMPDIR/ariadne" ./cmd/ariadne
python3 -I examples/p09-layout/check.py --self-test
/usr/bin/python3 -I examples/p09-layout/test_layout.py -v
/opt/anaconda3/bin/python3 -I examples/p09-layout/test_layout.py -v
python3 -I examples/p09-layout/acceptance/check.py
```

維護合成樣例時才執行 `python3 -I examples/p09-layout/generate.py`。它按固定順序寫 UTF-8 JSON，只寫變動的清單與預期。CI 不執行生成器。核對器不匯入生成器或測試，失敗輸出 `FAIL` 和欄位，退出非零。

## 輸入與預期

- `baseline/{jia-a,jia-b,yi-a}.manifest.json` 各有一份同名 `.lineage.json`。前者用 `ariadne.baseline/v1`，`files` 登記 CSV、`estimate.py` 和單一來源聲明的路徑、角色、SHA-256，`steps` 執行分析，`extract` 抽取 x、標準誤、N 和樣本鍵，`reference` 指向手算的 `all.txt` 或 `text.txt` 及 `{jia,yi}-sample.csv`。後者用 `ariadne.lineage/v1`，`study.id/branch.id` 組合為 `jia/a`、`jia/b`、`yi/a`，`levels` 對應 sample、unit、membership、record，`flow` 含 `f-clean`，`theory` 和 `binds` 連到 x 與 y。
- `baseline/{jia,yi}.csv` 每列是合成記錄，`comment_id` 如 `jia1`，`unit` 是產品月鍵，`text/account/seq/source_batch` 對應原文、帳戶、採集序和批次，`label` 取 0 或 1，`y` 是單位得分，`synthetic=1`。每個研究有五個單位。固定設計下前一單位的 x 分別是 2/3、1/2，其餘為 0、1、0、1。兩份手算參考採含截距的 OLS。封存 `outputs/out/tables.csv` 的 `table_id=all|text`，`row_key=x`，`coefficient` 與 `N` 是對照欄。甲 A 和乙 A 以 all 作基準，甲 B 用 text。共用原始資料不共用運行號。
- `model/{one,two,three}.json` 各有兩個 P04 離線回合。按 `turns` 順序匹配 `expect.tools` 和 `expect.contains`，取 `response.text/tool_calls/usage/request_id`。工具調用為空，用量是合成整數。首輪用準備階段的問題，第二輪只供 V333-send。測試自行按劇本匹配，沒有連接服務或計費。
- `screens/single.json` 和 `dual.json` 含 `schema` 與 `displays`。各屏的 `size`、`work_area`、`scale`、`internal`、`origin` 用主屏左上為原點的 DIP。主屏 1512×982，副屏 2560×1440，依 origin 排序。去掉 work_area 後用排序鍵、緊湊 UTF-8 JSON 的 SHA-256 前 16 位作 env。`hotplug.json.sequence` 按檔名列出 dual、single、dual、single。
- `strings.json.strings` 集中保存簡體輸入。每項有 `rule/kind/text`。原句用 `source`，組合用 `derived`，後者另含 `base/at/insert`，表示把 insert 的文字插到 base 的 at 處。例如 `early` 使用 `base`、2、`first`。V331 借用 base 作起句。V332 的 complete 本身是 source，核對時也重算。變體以 `variant=order-swapped` 區分，不對應額外驗收項。光標和選區為從零開始的 UTF-16 碼元，選區採左閉右開。本組沒有輔助平面字元，與相同字串的 Unicode 碼位索引相等。整合時另以本機原文核對 source。
- `scenarios.json` 的 `studies` 登記 id、synthetic、介面 label、分支、討論分支及兩個記錄鍵。甲的畫布用 a、討論用 b，乙兩者用 a。`assistants` 對應模型檔名，`compare` 指定對照組與四個目標，`prior_feedback` 給出 V334 起點前另一節點的 accepted 記錄，`presets` 將 lab、meeting、dorm 對應到顯示名稱。`geometry` 的每組數為 [x,y,w,h]，target 包含單元格和行列標題。主窗與面板採固定合成座標，副窗在第二屏時左上為 [1580,40]。
- `cases[].initial` 給定 screen、container、draft 鍵或 null、caret、focus 和 mode。每步有唯一 `step` 和 `op`。例如 `{"step":"v332-03","op":"type","insert":"first"}`。輸入只接受字串鍵。`seconds` 指合成等待時長，`idle_seconds=5`。`clip_width` 為 200、240 或 300 DIP，`when` 指定免打擾的 surface 與 activity。
- `expected/<case>.json` 包含 synthetic、case 與有序 steps，每步是 `{op,screen,trace,delta}`。trace 逐欄對應下表，`$utc` 表示只比對 UTC 順序和規定間隔，`$str:early` 取字串值，`+0`、`+1` 等是從起點累積的整數增量。`delta.p05/messages/p04/layout` 是本步的事件類型、新發言、工作及其階段、布局事件。`delta.used` 為本研究在該 env 已用布局版本的累積增量。預期只由劇本和字串計算。

| 劇本 | 操作與核對重點 |
| --- | --- |
| V330 | tree、model、data、evidence、discussion 對應 depth 0–4。往返後 float、resize、type、view-a，leave、yi、reopen 分開核對兩個研究，再切換容器。 |
| V331 | save-lab、save-meeting、save-dorm 保存當前方案。plug、unplug 按環境恢復，type 後切換 node、right、float，suggest 後 ignore，最後選 meeting、lab。 |
| V332、V332-read | start、unplug 分別從輸入和讀表出發。輸入組執行 type、preview、apply、type，再 plug、unplug。 |
| order-swapped | preview 後輸入 each，apply 後輸入 first，兩次輸入的位置分別為 2 和 4。 |
| V333、V333-immediate | pause、wait、type 後注入合成建議，ignore、quiet、repeat、preview、dismiss 依序核對。immediate 的自動預覽緊接適配。 |
| V333-idle、V333-send | near、type、tick、expire 分別觀察重計時前後。另一組 wait、type、saved、reply、send、type 區分保存、舊工作回覆、研究者發送和續寫。 |
| V334 | 每輪 all、text、all、text。narrow 後依序 widen、retry。先檢查建議、ignore、browse 與 decide，再用 quiet 重複，最後手動 preview、dismiss。 |

## 暫存證據

1. 在獨立暫存目錄建立 `runs/`。三份清單各執行 `"$TMPDIR/ariadne" baseline run -manifest <清單> -runs <目錄>/runs`，再執行 `"$TMPDIR/ariadne" baseline compare <目錄>/runs/<運行號>`。從 stdout 的 `run … sha256 …` 記錄取得運行號，核對 run.json 的摘要與狀態、comparison.json 的 reproduced。把三個符號放入 `bindings.json` 的 `{"synthetic":true,"ids":{…}}`，例如 `"$run:jia/a":"<運行號>"`。執行 `python3 -I examples/p09-layout/check.py --bindings <目錄>`。
2. 每個 case 用單獨的暫存工作區和痕跡目錄。前者設為 `ARIADNE_WORKSPACE`，後者設為 `ARIADNE_TRACE_DIR`。準備兩個研究和各自的一場討論。由核心回應補齊 ids，包括 `$task:jia/b/1`、`$msg:jia/b/1`、`$job:jia/b/one`、`$bp:jia`、乙的同類鍵、顯示建議的 `$suggestion:<step>`，發送組另有 `$msg:v333/1` 及 `$job:v333/<助手>`。不從畫面取綁定。
3. 佇列排空後保存 `start.json`。每步採一行 `trace.jsonl`。完成後排空、正常關閉，等待核心退出，再複製該次運行封存、sessions、layouts、discussions 和 events.jsonl，寫 `end.json`。執行 `python3 -I examples/p09-layout/check.py --trace <目錄>`。預期檔與暫存實測分開，`real/` 留給 P09-I，本輪不提供真機資料。

### 合成回放約定

起訖檔的 `synthetic/case/p04_seq/studies/requests` 分別記錄合成標識、劇本、工作日誌末序號、各研究邊界及相對請求檔名到原始位元組 SHA-256 的映射。研究鍵形如 `jia@synthetic`，內容為 `p05_seq/layout_seq/breakpoint:{id,version}/epoch/versions`，versions 以 env 為鍵。範例起始斷點為 v1，已保存環境各有一版，V330 甲從無已存布局開始。所有 seq 從 1 連續，JSONL 每行以 LF 結束。時間採 UTC 的 ISO 日期、T、時分秒、可選 1–9 位小數及 Z。整數欄位拒絕布林值和浮點數。

以下列出合成測試對接口未細定部分所採用的取值。整合前須用真實核心及桌面輸出確認。

- `events.jsonl` 的 seq、at、task_id、job_id、type、data 來自 P04。初始 task、每位助手的 model_turn 都在起點核對。每個工作分 registered、reserved、intent、started、exited、settled，按工作各自核序。data 的 step_key 指向輸入發言、executor 指向助手，終態核對 outcome、usage 和 note。V333-send 的第三位助手在準備階段已 started，reply 只完成舊工作。send 增加一筆 discuss_send、一個請求和三個工作。
- `sessions/<study>/activity.jsonl` 的 seq、at、actor、type、request_id 配合 view、discuss_* 的 pos，決定用 place/ref，leave 用 events_seq。pos 記 place、viewport、filters、breakpoint、version、discussion。place 帶 branch、run、run_sha256、map、object、context。討論用 flow/f-clean，畫布用 tree。初始為 open_study、discuss_send、有草稿時的 discuss_draft、discuss_read、view。`breakpoints/<id>/v<n>.json` 核對 kind、place、viewport、selection、editor.fields.draft、editor.focus、anchors、events_seq。合成 sha256 對移除 request_id 和 sha256 的規範內容計算。
- `discussions/requests/<id>.json` 與 `discussions/<task>/messages/<id>.json` 核對 request_id、task_id、message_id、channel、executor_sha256、selection、materials 和 question 或 text/pos。request_sha256 對去掉該欄的規範 JSON 計算。`materials/v1.json` 為兩個 record，核對 run、run_sha256、id、version、sha256、start、end、label。只新增請求檔也會改變邊界。
- `layouts/<study>/events.jsonl` 的 seq、at、request_id、type、env、actor、data 對應 env_changed、fit、window、handoff、applied、preset_applied、suggested、feedback。`envs/<env>/v<n>.json` 用 ariadne.layout/v1，逐版比對完整 displays、main、discussion 各容器尺寸、focus_mode、source、at、request_id 和 base_version。`presets/<name>/v1.json` 是布局陣列。`feedback.jsonl` 按 suggestion_id 配對 shown 和 response，示例終態為 ignored。預覽不增加布局版本。

## 第 11 節與第 8 節核對表

① 現在可執行，② 手寫假痕跡，③ 驗收清單。測試名均位於 `test_layout.py`，表中的函式除特別標示外均在 `check.py`。

| 類別 | 條目或痕跡欄位 | 檔案 | 斷言 | 測試或命令 |
| --- | --- | --- | --- | --- |
| ① | 研究、分支、清洗節點、雙表、評論 | baseline/*、scenarios.json | sources、archives 核對單一聲明、封存、x、N、研究分支 | test_archives_and_cross_binding |
| ① | 單雙屏、插拔順序 | screens/*.json | screens 核對描述、順序和 env | test_self_test_and_recovery |
| ① | V331–V333、order-swapped | strings.json、scenarios.json | strings、validate_case、infer 核對引用、組合、UTF-16 位置 | test_strings_and_order |
| ① | 離線助手、劇本完整性 | model/*.json、scenarios.json | models、validate_case 核對兩輪、觸發片段及動作序 | test_self_test_and_recovery |
| ① | 生成與獨立預期 | generate.py、expected/*.json | self_test 另算逐步結果和反例，重跑生成比較全檔摘要 | test_self_test_and_recovery、generate.py |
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
| ③ | 55 項範圍與證據 | acceptance/{scope,p09}.json | acceptance/check.py 核對固定鍵、scope、終態門檻及倉庫測試名 | test_acceptance_scope_final_and_evidence |

`scope.json.rules` 固定每個 rule 的 scope。`p09.json` 含 final 和 items，逐項有 rule、scope、synthetic、evidence、real、reason。53 筆 in_round 先用 pending，real-display-hotplug 為 real_pending，q-followups 為 deferred、synthetic=n/a。evidence 初始為空陣列，pass 至少要有可找到的測試名，之後可列運行號與正整數事件序號。real 取 pending 或 n/a。final=true 時所有 in_round 必須 pass。
