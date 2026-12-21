# P05 合成樣例與恢復劇本

本目錄的資料、評論、文獻、模型發言、提案和操作全部為合成。劇本共用一份位置表。每個劇本從空白的研究現場開始，斷點、待辦、窗口、發言與標記名稱都只在該劇本內有效。所有文字為 UTF-8，範圍採 Unicode 碼位，從零起算，含起點、不含終點。

## check.py

從倉庫根執行。使用系統 Python 3.9、標準庫、Rscript 的 base 套件和本機 Go 工具鏈。

```sh
export TMPDIR="$(mktemp -d)"
export GOTOOLCHAIN=local GOPROXY=off GIT_OPTIONAL_LOCKS=0 TEST_TELEMETRY_DIR="$(mktemp -d)"
go build -o "$TMPDIR/ariadne" ./cmd/ariadne
python3 -I examples/p05-resume/check.py --scenario v327-browse-twice
python3 -I examples/p05-resume/check.py
python3 -I examples/p05-resume/check.py --resolve "$TMPDIR/ariadne" "$(mktemp -d)"
python3 -I examples/p05-resume/test_resume.py -v
```

成功輸出 PASS 並退出 0。失敗輸出 FAIL 和原因，退出非零。前兩種模式不啟動核心。`--resolve` 使用新的空白運行目錄及獨立的臨時工作區，執行合成 setup、逐一檢查封存後經本機迴環接口定位，最後核對長句形態。運行封存留在指定目錄，工作區在檢查完成後清除。這些命令不重放桌面操作。

## scenarios.json

根物件為 `schema`、`setup`、`places`、`scenarios`。劇本有唯一的 `id`、規則編號陣列 `rules`、斷點宣告 `breakpoints`、依序操作的 `steps` 與檢查點 `expect`。以下為可獨立核對的合成範例，與整套中的首個劇本共用原文。

```json
{"schema": "ariadne.p05-scenarios/v1",
 "setup": [{"op": "baseline", "name": "t01-base", "manifest": "t01/base"}],
 "places": {
   "B": {"run": "t01-base", "map": "tree", "object": {"kind": "record", "id": "c00650"}},
   "C": {"run": "t01-base", "map": "tree", "object": {"kind": "coefficient", "id": "x"}},
   "A": {"run": "t01-base", "map": "tree", "object": {"kind": "run", "id": "t01-base"}}},
 "scenarios": [{
   "id": "v327-browse-twice",
   "rules": ["V327", "R01.24"],
   "breakpoints": [
     {"id": "bpB", "kind": "edit", "place": "B", "surface": "note"},
     {"id": "bpC", "kind": "edit", "place": "C", "surface": "note"}],
   "steps": [
     {"op": "edit", "breakpoint": "bpB"},
     {"op": "mark_set", "mark_id": "m1", "breakpoint": "bpB", "condition": {"kind": "until_start"}},
     {"op": "edit", "breakpoint": "bpC"},
     {"op": "close"},
     {"op": "reopen"}, {"op": "view", "place": "B"}, {"op": "close"},
     {"op": "reopen"}, {"op": "view", "place": "B"}, {"op": "close"},
     {"op": "reopen"}],
   "expect": [
     {"after": 11, "target": {"rule": "mark", "breakpoint": "bpB"},
      "positions": {"last_edit": "bpC", "last_discussion": null, "last_view": "B"},
      "mark": {"id": "m1", "state": "active"}}]}]}
```

### 展開規則（檢查器、Go 重放與 Playwright 共用同一份說明，寫在 `examples/p05-resume/README.md`）

- `setup` 列出劇本執行前以真實 CLI 完成的準備：`baseline`（以 `examples/p02-three-maps/` 的清單建基準運行）、`proposal`、`preview`、`authorize`、`run`（照 P03 流程建派生運行，供需要其他分支的劇本使用）。每個準備產物有名稱。
- `places` 定義具名位置。`run` 引用 `setup` 產物；`branch`、`run_sha256` 與 `context` 由該運行補上，所以分支與運行一致；`object.kind` 只能取 P02 的類型，`id` 必須存在於該運行。
- `op` 為第 1 節的事件類型，或 `close`、`reopen`、`wait`、`external`、`assert`。
  - `close` 等於送出 `leave` 並關閉；`reopen` 等於 `open_study`。
  - `wait {seconds}` 用於節流與時間相關的情形。
  - `external {kind}` 表示外部事件到達：模擬模型的回覆、`suggest` 提醒、工作完成。
  - `assert` 在步驟中間核對預期，欄位同 `expect`。
  - 任一步可帶 `window`（預設 `w1`）表示由哪個窗口操作，及 `expect_error`（如 `409`、`400`）表示該步應被拒。
- 事件欄位簡寫：`breakpoint` 引用本劇本宣告的斷點；`version` 省略時取該斷點當時的最新版（每筆 `edit`、`discuss_*` 先由執行器寫一版新內容）；`surface` 取斷點宣告；`viewport` 省略時取該位置的預設視野；`task_id`、`message_id` 以劇本內的名稱代表，執行時換成真實 id；`mark_base`、`classes_base` 省略時取當前值，只在測試衝突時寫明。
- `expect.after` 為步驟序號（從 1 起）；`positions` 以斷點 id、具名位置或 `null` 表示。
- **檢查器** `python3 -I examples/p05-resume/check.py`：`--scenario <id>` 只核對單一劇本的格式、具名位置與斷點引用、步驟序號；不帶參數時另核對整套的規則覆蓋。缺失引用、運行與分支不一致、不屬 P02 的物件類型都使檢查失敗；檢查器另有以真實核心解析全部具名位置的模式（`--resolve <ariadne> <runs>`）。
- **覆蓋**：R01.01、R01.03、R01.17、R01.18、R01.20–R01.35、R01.38、R01.39 與 V325、V327、V329 各至少一個劇本。另含：同一斷點兩項待辦；改條件後舊待辦完成；5 秒內輸入兩次後立即標記並關閉；標記後再輸入；待辦完成與改綁相撞（兩種先後）；兩個窗口依同一基準設不同標記；以初始基準 0 在設立並取消之後提交；分類兩種取值；`edit` 改為瀏覽後再編輯別處；討論草稿不改最後編輯；同一討論重讀另一句不改最後討論；`discuss_draft` 被改為研究；在兩則同文發言上先後設標記；最後輸入之後只移動游標與縮放就關閉；提醒到達時位置不變。

### 本樣例的名稱與預設值

- setup 從前往後執行。清單名 `t01/base`、`t01/user` 分別對應 P02 的同名 .manifest.json，`anchors/base` 等對應本目錄的同名清單。靜態分支為 base、user 或 long-加變體名。只有 baseline 和 run 能產生位置可用的運行。
- proposal 的 base 引用基準，scope、changes、reason 為提案輸入。preview 的 proposal 引用提案，authorize 的 preview 引用預覽，run 同時引用 proposal 和 authorization。合成對照固定為 T01 的 batch，dedupe 從 text 改為 all。檢查器只在隔離工作區以測試終端模擬 synthetic-p05 對該次成功且範圍內的預覽確認一次。不得用於真實研究。
- 派生分支在執行前以提案名 all-proposal 指代，執行時替換為實際 prop- 編號。位置可顯式寫 branch，例如 cleanB 的 base，須與其 run 一致。真實模式以該次封存的 .lineage.json 為準，run_sha256 取核對過的 run.json 摘要。
- map 取 tree、theory、flow。object.kind 取 run、coefficient、theory_node、theory_edge、flow_node、record、selection。run 物件的 id 使用運行別名。selection 的 same-text 在本機由 POST /v1/selections 建立，取 t01-base 的 c00638、c00650 各 [0,8)，依此順序，以第二條為焦點。其他 id 為封存中的鍵。context 填 study、branch、run、map、object，sample 為空陣列，time、anchor 為 null。定位時 to 用位置本身的 map，核對 back、highlight 及 missing。
- 範例的 A、B、C 都在 t01-base。跨分支情形使用 resultA（派生運行）、pairB 或 cleanB（基準）、ideaC（user）。討論斷點 talkB 與同劇本內的 bpB 共享 pairB，兩個編輯面各自保留內容。materials 中的 firstB、B 是原記錄，variableB、relationB、C 為變量、關係和係數，excerpt 指 long-base 的合成文獻。材料綁定各自的運行版本。
- 斷點 kind 為 edit 或 discussion。本套 surface 使用 note 和 discussion。草稿初始為空，游標在 0。edit 在當前選區插入 text，省略時插入「字」。focus 為插入後的 field、start、end、direction。未給 focus 時停在插入文字後。預設視野為該 map 的 x=0、y=0、zoom=1。cursor 單獨保存當時的焦點和視野。切回時逐一核對正文、選區、輸入焦點與視野。cursor-zoom-only 最後應得到「先核实对原文」，縮放 1.75。
- 每個討論名稱首次成功的 `discuss_send` 用該斷點的選區、通道、材料和問題呼叫 `POST /v1/discussions`。例如 `thread` 綁定回傳的真實 `task_id` 和討論斷點 `talkB`，`q1` 綁定首問的請求號。後續同名發言以這個任務呼叫 `POST /v1/discussions/{task_id}/messages`，把 `q2` 綁定到新請求號。省略 text 時首問用「为什么算重复？」，追問用「请再核对一次」。被拒步驟不建立任何討論或發言映射。
- `external` 的討論回覆須指向已建立的 `task_id`，以該任務的模型工作 id 登記 `a1`、`a2` 或 `late`。重讀只接受同一討論已登記的發言。每則發言預設選取首 4 個碼位，mark_set 取當前發言。重放時用發言 id 區分同文。
- `discuss_draft` 僅在已建立的討論內填入 text，不發送，message_id 為 null。兩個草稿劇本都先在 B 發出 q1，再編輯 C，最後在 B 留草稿。三個位置為 C 的編輯、B 的 q1、無瀏覽。預設恢復 C 的編輯，將草稿分類改為 research 時恢復 B 的輸入框。
- mark_set、mark_change 的 condition.kind 為 until_start、until_todo（帶 todo_id）或 pinned。classes_set 的 classes 按事件名更新 research 或 browse。步驟序號包含等待、斷言、外部事件和拒絕步驟，與活動 seq 分開。被拒步驟須核對錯誤碼、保留舊狀態。w2 的過期提交在刷新前使用劇本明列的基準。
- expect 指定的欄位逐項核對，省略不斷言，null 要求不存在。target.rule 可為 mark、last_edit、last_discussion、last_view、home；breakpoint 指斷點，message_id 限定歷史發言。positions 只記三個最後位置。mark 指 id 和 state。target 是下次恢復的目標。switch 只切換顯示，to 可為斷點 id、三個位置名或 changes。提醒前後另比對平移、縮放、選中物件、選區、焦點、游標、對話捲動及三個位置。
- v325-edit-browse-hint 在第二個字後插入「再」，切回時文字為「还需再核对」。flush-before-mark 的標記須指向「先核」版本。v329-discussion-switch 從發言點回每份材料、核對摘要後回到同一發言，再切換三個位置。檢查器驗證劇本結構與真實位置，這些界面斷言由重放端執行。

### R01.34 的共同重放要求

`discussion-releases` 第 3、5 步和 `v329-discussion-switch` 第 2、4 步各是一對 `assert`，中間只送出 q1。前一個斷言核對 positions 並保存提問前快照，後一個核對 positions 並逐項比較下表。任一項缺少核驗依據則報缺，實際不同則失敗。

| 項目 | 兩次斷言必須相同的內容 |
| --- | --- |
| 選區原始證據 | t01-base 的 c00638、c00650 兩條原記錄均存在，逐鍵核對運行版本、原文、摘要及選區範圍 |
| 清洗 | 同一版本的 text 規則、成員決定與有效採納集合 |
| 主線 | 當前分支、運行摘要、主線與節點筆記版本，包括尚未建立顯式版本的狀態 |
| 待決 | 每個待決項的 id、版本與處理狀態，以及完整鍵集合 |
| 決定 | 決定 id 集合、內容摘要及有效性 |
| 原編輯斷點 | 未送出正文、焦點欄位、選區方向及游標起訖 |

`discussion-releases` 第 8 步切回 bpB，`v329-discussion-switch` 第 8、13 步切回最後編輯。逐次以第一份快照核對草稿，分別應為「保留原句」和「理论解释」，text 欄的焦點為 [2,2)，方向 none。切換不送出。上表是既有 assert 與切回操作在這兩個劇本中的驗收語義，不另寫事件。檢查器只驗證有這些步驟和預期，實際狀態由重放端讀取。

## anchors/*.manifest.json 與 *.lineage.json

五份合成清單沿用 ariadne.baseline/v1。files 登記各自的評論 CSV、共用 units.csv、三段腳本、該分支的 lineage 聲明及文獻。原始步驟為 `/usr/bin/python3 scripts/pipeline.py text --comments data/base.csv` 等。confirmation.digest 用 CLI 計算。reference.kind 為 output，各自綁定當時的腳本和輸入雜湊。五份 ariadne.lineage/v1 的 study.id 均為 t01，branch.id 如下表，levels.record 指向該版本的封存資料。

## anchors/data/*.csv 與 scripts/

沿用 T01 的合成面板與 980 條評論。units.csv 為 unit、product、month、y、a、n。其他 CSV 為 comment_id、seq、product、month、unit、account、text、label、label_version、source_batch。seq 是採集順序，label 取 0、1。新增記錄的 source_batch 為 synthetic-p05。pipeline.py 呼叫 clean.py，再以 Rscript --vanilla 執行 estimate.R。複製的 clean.py 透過 --comments 讀取各自版本。

## anchors/anchor.json

合成錨點範本。run 是 setup 別名，執行時換為運行 id 並補上 run_sha256。record_sha256 為整條原文的 UTF-8 SHA-256。text、before、after 是原句與前後文。下表的原運行一律為 long-base，原鍵 c00981，start=9、end=88，caret=43 相對於 start，原記錄中的絕對位置為 52。

| 目標運行 | 清單 | 預期判定與游標 |
| --- | --- | --- |
| long-base | base.manifest.json | exact，原句共 79 個碼位，只出現一次 |
| long-split | split.manifest.json | split，c00981 的兩段以句號分隔，游標在交界 |
| long-across | across.manifest.json | split，c00981 結尾和緊接的 c00982 開頭，游標在交界 |
| long-rewritten | rewritten.manifest.json | rewritten，前 37、後 33 個碼位未改，游標在改寫區，等待選擇 |
| long-ambiguous | ambiguous.manifest.json | ambiguous，原鍵已換文，候選 c00982[6,85)、c00983[6,85)，等待選擇 |

## anchors/reference/

各分支的同名 .txt 是合成估計原始 stdout，首行含 N 和 R2，係數列為 term、estimate、se。共用 sample.csv 只有 unit 一欄，48 個入樣鍵。例子為 reference/split.txt 和 reference/sample.csv。

## anchors/support/excerpt.txt

合成文獻首行為標題，第二行 [22,71) 為正文。材料 kind 為 excerpt，id 使用 support/excerpt.txt，版本取 long-base 的封存版本。摘要核對整檔位元組。summary 和 excerpt 級別只在本機顯示文獻，模型側顯示省略提示。

## model/discussion.json 與 model/repeated.json

兩份合成劇本各自從第 1 回合順序消費。沿用 P04 的 turns 格式，expect.tools 為七種既有工具加 suggest，contains 必須出現在上一則使用者輸入或工具結果中。response 含 text、tool_calls、usage 與 request_id。每個工具請求有 id、name 和 arguments。

- 一般討論用 `repeated.json`。q1 的「重复」觸發 a1，q2 的「再核对」觸發 a2。兩次文字相同，請求與回覆工作 id 各自獨立。單次發問只消費首輪。回覆到達不移動研究者正在看的發言。
- `v329-discussion-switch` 的 thread 專用 `discussion.json`。第 3 步 q1「为什么把这两条算成重复？」是唯一的研究者輸入。模擬端在第 11 步 external.suggest 才放行首輪回應，該輪只請求一次 suggest，參數為 place=resultA、question、reason。執行時補齊具名位置。等該工具工作成功退出，按 job_id 核對唯一提醒。失敗或未核實不得繼續當作成功。
- 同一任務用成功工具結果觸發第 2 回合，合成配對時取 `{"outcome":"succeeded","place":"resultA"}`，核對 contains 為 succeeded。該輪 fault.slow_ms=1500。第 12 步 external.reply 等待回應，將工作 id 記為 late。兩個 external 只同步到達時機，不另發研究者訊息。提醒和遲到回覆後恢復目標仍為 q1。
- 沒有 task_id 的獨立提醒由背景模擬工作觸發，目標取該步 place，不消費 thread 的回合。

## ui-steps.json

ops 以操作名索引，每項有 testid 範本與 action。大括號代換當次名稱或實際 id。外部觸發和窗口操作的 testid 用於觀察，無須模擬點擊。w1、w2 為接回同一核心的兩個應用實例。Playwright 經真實界面操作；external 由模擬模型或工作產生，不直接寫活動日誌或斷點。

| op | testid | 操作 |
| --- | --- | --- |
| edit | `note-editor-{breakpoint}` | 在断点编辑面用键盘插入 text，按 focus 设置选区。 |
| discuss_draft | `discussion-input-{task_id}` | 在讨论输入框键入草稿，不点发送。 |
| discuss_send | `discussion-send-{task_id}` | 从选区打开讨论，附上指定材料，输入后点发送，记录发言 id。 |
| discuss_read | `discussion-message-{message_id}` | 点开已有发言并选中指定句段，不发送。 |
| cursor | `breakpoint-editor-{breakpoint}` | 只移动光标或选区，在画布上拖动和滚轮缩放到指定视野。 |
| view | `position-open-{place}` | 从画布点开指定版本的结果或记录。 |
| decide | `decision-confirm-{ref}` | 查看决定预览，点确认并等待决定回执。 |
| run_request | `session-authorize-{ref}` | 打开所指待授权项，在确认框确认本次合成运行。 |
| open_study | `session-open-{study}` | 在首页点开研究，等断点提示出现。 |
| switch | `position-switch-{to}` | 点最后位置按钮或断点清单中的目标，changes 则打开全局变化。 |
| leave | `session-leave` | 点返回研究列表，等待待写队列排空。 |
| mark_set | `mark-set-{breakpoint}` | 点明天从这里继续，选有效条件和所需待办，确认。 |
| mark_change | `mark-change-{mark_id}` | 打开当前标记，更换条件或改绑待办后确认。 |
| mark_cancel | `mark-cancel-{mark_id}` | 点当前标记的取消按钮，保持当前视野。 |
| todo_create | `breakpoint-todo-add-{breakpoint}` | 在该断点新建待办，输入 title 并保存。 |
| todo_done | `breakpoint-todo-done-{todo_id}` | 勾选该待办的完成框。 |
| classes_set | `session-classes` | 打开行为分类，逐项选择开始研究或仅浏览并保存。 |
| close | `session-window` | 关闭指定应用窗口，等离开记录提交并退出。 |
| reopen | `session-resume` | 重启该实例，打开原研究，等首屏与焦点恢复。 |
| wait | `session-window` | 保持窗口不操作，等待指定秒数。 |
| external | `session-window` | 由合成模型或后台工作触发，等对应消息、提醒或完成通知可见。 |
| assert | `session-resume` | 读取界面上已显示的恢复提示、标记、位置、选区和焦点，不改变页面。 |
| external.reply | `discussion-message-{message_id}` | 等待對應事件顯示。 |
| external.suggest | `hint-item-{job_id}` | 等待對應事件顯示。 |
| external.work_complete | `changes-work-{job_id}` | 等待對應事件顯示。 |

## test_resume.py

標準庫 unittest。測試將清單與劇本複製到專屬暫存目錄才注入反例；同一份 CLI 另跑缺失、權限與完整性反例，逐次復原再驗證。命令見開頭。

## 規則或情形 → 劇本 id

| 編號 | 劇本 id |
| --- | --- |
| R01.01 | `v325-edit-browse-hint`、`v329-discussion-switch` |
| R01.03 | `v325-edit-browse-hint`、`cursor-zoom-only` |
| R01.17 | `v325-edit-browse-hint` |
| R01.18 | `v325-edit-browse-hint`、`hint-keeps-position` |
| R01.20 | `v327-start-edit`、`flush-before-mark`、`two-windows-one-base`、`same-text-two-marks` |
| R01.21 | `v325-edit-browse-hint`、`edit-as-browse-elsewhere`、`draft-preserves-edit`、`cursor-zoom-only` |
| R01.22 | `switch-drafts` |
| R01.23 | `switch-drafts` |
| R01.24 | `v327-browse-twice` |
| R01.25 | `v327-start-edit`、`input-after-mark` |
| R01.26 | `two-todos-one-breakpoint`、`todo-done-before-rebind`、`rebind-before-todo-done` |
| R01.27 | `changed-condition-old-todo`、`v329-pinned-edit` |
| R01.28 | `changed-condition-old-todo`、`todo-done-before-rebind`、`rebind-before-todo-done` |
| R01.29 | `cancel-while-editing`、`zero-base-after-cancel` |
| R01.30 | `discussion-releases` |
| R01.31 | `reread-other-message`、`same-text-two-marks`、`reread-keeps-last-discussion` |
| R01.32 | `classes-both-values`、`edit-as-browse-elsewhere`、`draft-as-research` |
| R01.33 | `two-todos-one-breakpoint`、`changed-condition-old-todo` |
| R01.34 | `discussion-releases`、`v329-discussion-switch` |
| R01.35 | `reread-other-message`、`v329-discussion-switch`、`v329-pinned-edit`、`reread-keeps-last-discussion` |
| R01.38 | `v329-discussion-switch` |
| R01.39 | `v329-discussion-switch`、`hint-keeps-position` |
| V325 | `v325-edit-browse-hint` |
| V327 | `v327-browse-twice`、`v327-start-edit`、`two-todos-one-breakpoint`、`changed-condition-old-todo`、`cancel-while-editing` |
| V329 | `v329-discussion-switch`、`v329-pinned-edit` |

| 額外情形 | 劇本 id |
| --- | --- |
| 同斷點雙待辦 | `two-todos-one-breakpoint` |
| 變更條件後完成舊待辦 | `changed-condition-old-todo` |
| 五秒內連續輸入後立刻標記關窗 | `flush-before-mark` |
| 標記後輸入 | `input-after-mark` |
| 先完成後改綁 | `todo-done-before-rebind` |
| 先改綁後完成 | `rebind-before-todo-done` |
| 兩窗口同基準競爭 | `two-windows-one-base` |
| 取消後提交舊基準零 | `zero-base-after-cancel` |
| 分類兩種取值 | `classes-both-values` |
| 編輯歸入瀏覽後換位置輸入 | `edit-as-browse-elsewhere` |
| 討論草稿保留編輯位置 | `draft-preserves-edit` |
| 同討論重讀別句 | `reread-keeps-last-discussion` |
| 草稿歸入研究 | `draft-as-research` |
| 兩則同文分別標記 | `same-text-two-marks` |
| 只移游標與縮放後關窗 | `cursor-zoom-only` |
| 提醒抵達位置不變 | `hint-keeps-position` |

## 整套檢查的必要步驟與預期

下表對應 check.py 的 COVERAGE。前兩表按規則和額外情形索引到這些劇本。整套檢查逐步核對操作、順序、關鍵參數和指定步號的預期。單劇本仍可獨立檢查引用。每次 edit 按該斷點上次的選區替換正文，替換前後正文必須不同。表中 A、B、C 指 bpA、bpB、bpC，討論在 talkB。「標」預設為 until_start，「重開」含先關閉再打開，數字為 expect.after。切換後的目標指下次恢復位置，當下顯示仍須核對所切入的斷點。

| 劇本 | 必要步驟模式 | 必要預期 |
| --- | --- | --- |
| v327-browse-twice | 寫 B → 標 B → 寫 C → 重開只看 B 兩次 → 再重開 | 11 標 B 有效，編輯 C、無討論、瀏覽 B |
| v325-edit-browse-hint | 寫 A 設游標與縮放 → 看 cleanB → 關窗後工作完成 → 重開插字 → 提醒 → 最後瀏覽、全局、A | 5、7、10 恢復 A，5、10 瀏覽仍為 cleanB |
| v327-start-edit | 寫 B → 標 B → 寫 C → 重開 → 寫 B → 寫 C → 重開 | 5 標 B 有效，6 解除回 B，9 回 C |
| two-todos-one-breakpoint | B 建兩項 → 綁 1 → 提問 → 完成 2 → 寫 C → 重開 → 完成 1 → 重開 | 5、9 標 B 有效，12 解除回 C |
| changed-condition-old-todo | B 綁 1 → 改永久 → 完成 1 → 提問 → 寫 C → 重開 | 5、9 標 B 有效 |
| cancel-while-editing | 寫 B 並固定 → 寫 C → 取消 → 重開 → 切 B | 4、6、7 取消且恢復 C，B 草稿可續 |
| switch-drafts | 依序寫 A、B、C → 切 B、A、C、B → 重開 | 7、9 恢復 C，各自保留正文與游標 |
| flush-before-mark | B 輸入「先」→ 等 1 秒 → 輸入「核」→ 立即標 B → 重開 | 6 標 B 有效、最後編輯 B，正文「先核」 |
| input-after-mark | 寫 B → 標 B → 再輸入「再查」→ 重開 | 3、5 標記解除，恢復編輯 B |
| todo-done-before-rebind | B 綁 1 → w2 完成 2 → w1 省略 `mark_base` 取當前版本改綁 2 → 寫 C → 重開 | 6 因待辦 2 已完成而拒絕 409，6、9 標 B 有效 |
| rebind-before-todo-done | B 綁 1 → 改綁 2 → w2 完成 1 → 完成 2 → 寫 C → 重開 | 6 仍有效，7 解除回 B，10 回 C |
| two-windows-one-base | 寫 B、C → w1 基準 0 標 B → w2 基準 0 標 C → 重開 | 4 拒絕 409，4、6 均保留 m1 指向 B |
| zero-base-after-cancel | 寫 B、C → 標 B → 取消 → w2 基準 0 標 C → 重開 | 5 拒絕 409，5、7 均為 m1 已取消，恢復 C |
| discussion-releases | 寫 B 設游標 → 標 B → 斷言、q1、斷言 → 重開 → 切 B | 4、7 解除回討論，8 核對 B 草稿與游標，另按 R01.34 比對 |
| classes-both-values | 標 B → 提問算瀏覽 → q1 → 改研究 → q2 → 重開 | 4、5 有效，8 解除回討論 |
| edit-as-browse-elsewhere | 寫 B → 編輯算瀏覽 → 寫 C → 重開 | 5 恢復 B，最後編輯位置 C |
| draft-preserves-edit | q1 → 寫 C → 討論草稿 → 重開 | 5 恢復 C，最後討論 q1 |
| draft-as-research | q1 → 寫 C → 草稿算研究 → 討論草稿 → 重開 | 6 恢復輸入框，發言 id 為 null，最後編輯 C、討論 q1 |
| reread-other-message | q1 → a1 → 標 q1 → 讀 a1 → 重開 | 6 標記有效且仍指向 q1 |
| same-text-two-marks | q1 → 讀 a1 並標 → q2 → 讀同文 a2 並標 → 重讀 a1 → 重開 | 4 為 m1 指 a1，11 為 m2 指 a2 |
| cursor-zoom-only | 寫 C → 游標從文末移至 2、縮放從 1 改為 1.75 → 重開 → 插字 | 4、5 恢復 C，首字按新游標插入 |
| v329-discussion-switch | 寫 C 設游標 → 斷言、帶六項材料問 q1、斷言 → 看 resultA → 重開 → 切三位置 → 提醒、遲到回覆 → 再切三位置 | 7、8、11、12、15 恢復 q1，三位置為 C、talkB、resultA，另按 R01.34 比對 |
| v329-pinned-edit | 寫 C 並固定 → 帶材料提問 → 看 resultA → 重開 → 切討論 | 6、7 固定 C 有效，6 三位置為 C、talkB、resultA |
| hint-keeps-position | 固定 C → 看 cleanB → 提醒 → 斷言 → 重開 | 4 三位置為 C、無、cleanB，4、5、7 固定 C 有效 |
| reread-keeps-last-discussion | 寫 C → q1 → a1 → q2 → 重讀 a1 → 重開 | 7 恢復 q2，最後編輯 C |
