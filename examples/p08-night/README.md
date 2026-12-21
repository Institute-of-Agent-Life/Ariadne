# P08 合成夜間樣例

全部資料、排程、日曆、決定情境、助手與金額均為合成。這裡沒有研究者的真實授予、夜間交付或驗收證據。清單沿用合成研究 `p07-app@synthetic`。

## 執行與邊界

從倉庫根目錄執行。需要本機 Go、Python 3.9 或 3.12、Rscript 與可執行的系統暫存目錄。只用標準庫、R base 與本機回環。

```sh
export TMPDIR="$(mktemp -d)"
export GOTOOLCHAIN=local GOPROXY=off GIT_OPTIONAL_LOCKS=0 TEST_TELEMETRY_DIR="$(mktemp -d)"
python3 -I examples/p08-night/check.py
python3 -I examples/p08-night/acceptance/check.py
python3 -I examples/p08-night/test_night.py -v
```

- **① 現在可執行**。測試自行在新的暫存目錄建置本次原始碼，完成 P01 基準核驗、P02 兩選區與 P03 提案。無需預建執行檔。
- **② 核對器固定預期**。只對合成資料和劇本計算，供後續 P08-N、P08-R 讀取。P04 fake 的 report 接入、真實時鐘與主機探測、核心派工、回放、桌面及真實助手皆未在此驗收。P08-C 負責接上真實核心。
- **③ 驗收清單**。初始為非終版，保留待辦。對終版的正反測試全部在暫存副本中進行。

維護樣例時單獨執行 `python3 -I examples/p08-night/generate.py`。生成器按明列情境和手算表重寫劇本與 `expected.json`，不執行核對器。核對器不讀生成器、測試、估計腳本或核心輸出。CI 唯讀比對，重生測試只寫暫存副本。時間用 UTC 整秒 `2026-12-21T22:00:00Z`，解析後須能原樣格式化。整數欄拒絕布林及浮點。估計、標準誤和浮點欄採相對 1e-9、絕對 1e-12，以容納求和及引擎捨入差。其餘型別、欄位集合與陣列順序精確比較。

## 課題與動態引用

`study/` 逐檔複製 P07 的 s001、s017 及它們所列的來源、宣告與參考檔。兩份 `*.manifest.json` 的 files 列 path、role、sha256，steps 列管線，reference 指向同編號的文字估計表與樣本 CSV。app.lineage.json 定義記錄到係數的路徑，levers.json 宣告 dedupe，model.json 定義模型與引擎，audit.json、timing.json 描述輸入與事件。data 下 products 的 app、developer 識別產品，panel 的 unit、month、y、dev3、x_dev3 描述產品月，bulletins 的 notice_id、unit、seq、text、label 供同文去重。history、activity、exports、notices 保留原始合成月表和事件。scripts 下 pipeline.py 按參數呼叫 estimate.R 或 estimate.py，這兩份清單均指定 R。

`study.py` 從通報與產品月重算 x、固定效應迴歸與區間。兩份樣本各 95 列，目標 x 的估計約 −3.9005 與 +0.2574。獨立數值表只取合成輸入。`verify.py` 在獨立測試中另行核對真實運行的封存摘要、狀態、比較輸出、comparison.json 四項、membership、product_month、sample、frame、model 和 estimate.txt，並實際呼叫 serve 與 branch propose。沒有派生正式運行。

劇本使用 P04 風格的替換記號。b 指 `$base`，x 指 `$other`，1、2 是同一基準上的 `$s1`、`$s2`。帶 `_sha` 表示 run.json 或 selection.json 的實際 SHA-256，`_output` 指 out/model.json。測試把真實結果代入暫存的 bound/ 下的計畫、模型、授予與衝突輸入，`$proposal` 取實際 P03 回執。合成控制參數 `$local` 與 `$remote` 是後續驅動器要綁定的工作角色。這裡沒有手寫運行封存、選區、提案、授權、工作或事件日誌。

## 劇本欄位與第 1–9 節

| 節 | 輸入與例子 | 預期投影 |
| --- | --- | --- |
| 1 | executor.json 的 tool、model、device_id、instance_id、workdir、destinations 形成規範 JSON 摘要。plans/*.json 是 nightplan/v1 範本，plan_id 取合成別名摘要前 16 位，version、study、window、deadlines、budget、concurrency、devices、egress、risk_tolerance、review_minutes、remedy_minutes、calendar、working_hours、discussion_slots 同名。items 以 id、kind、goal、scope.units、checks、precision、forbidden、exit、channel、executor 限定，例如 i1 用 sign_differs 比較 inference.estimate | results 的 batch 和 instruction，study 的 n、estimate、se。版次身份用 plan_id@version |
| 1、3 | grants.json 的 confirmed 為 plan_id、version、item，ordinary 是普通授予輸入，trials 選擇 grant、night、action、at、unit、channel、device、executor、egress、state。例如同一普通 read_summary 改成 night 綁定。carry.json 的 from_plan、item、prior_exec 分四份互斥的改版情境 | isolation 列 allowed 或 night_forbidden、授予動作與 pending 數。carry 列 inherited、carried_from、continue、reason，先比較內容再套新退出條件 |
| 1 | calendar.json 的 grant 與 file 比對 path、volume_uuid、birthtime、plans、study 及 revoked，now 與 revoke 定義讀取時刻。plans/calendar.json 決定工作時段、期限與依賴。calendar.ics 的 UID、DTSTART、DTEND、TZID、DURATION、TRANSP、RRULE、EXDATE 描述六個 VEVENT | calendar.slots 為起訖配對，think_now 和 wait 為首個可用時間。open、monthly 在 unparsed，撤回後 invalidated 並列手動 fallback |
| 2 | plans 的 depends_on、must、deferrable、deliver_by、shake_core、value、reserve、on_dependency_failure、budget.max_minutes 和 max_micros。conflict.json 用 base_version、new_item、proposal、choice，null 表示未回覆 | schedule 的 latest.hard、all、decision、start、finish 都是相對窗口起點的分鐘，null 為無硬期限。reason 記 rule、value，dependents 列直接後繼。reserved 含前置，stops 含 batch、scope、target、reason、at 和完成、在途、待派名單。conflict 列 A、B、common、late、incomplete、choice、alternative |
| 3 | model/計畫/項目.json 逐回合提供 expect.tools、contains 以及 response.text、usage、request_id、tool_calls。呼叫的 id、name、arguments 含實際單位範本或 report 的 verdict、claims、speculation。例 `{"check":"c1","unit":{"kind":"run","run":"$other","run_sha256":"$other_sha","selection":null}}` | results.計畫.項目 記 status、reasons、flags、coverage、reads、evaluations、hits、attempt_hits、unreported_hits、false_claims、speculation、calls、successful、failed、dispatched。逐單位用十進位判定，讀取去重，attempt_hits 保留逐次結果 |
| 3、6 | drivers/*.json 的 actions 只提供外部情境。start、until、volume_uuid 指在途區間與所需卷，tool_error 供故障注入，returns 以 id 對應 sent 和 at，without_response 指未取得回應摘要的呼叫 | 逐項對帳另列 delivery 的 run、path、sha256，prepared 只列提案引用，cost 分 settled 與 unknown，intervals 列相關中斷。無報告時仍求值 |
| 4 | probe/*.json 的 samples 對應 Now→wall、Mono→mono_ms、BootSession→boot_session、SleepWake→sleep_wake、Network→network、IdleSeconds→idle_seconds、VolumeUUID→volumes，另以 workspace 表示 path、volume_uuid、workspace_id、generation。progress、deadlines、pause、request、receipts 分別注入進展、期限、暫停、原請求與回應 | tracks.sleep.events 依序為軌、事件、原戳、判斷時間。link.events 在沒有偏移時合併為一個時間。連續時鐘含休眠，offset_ms 記偵測到的漂移。late 按外部 request_id 去重，保留原工作與內容摘要。active.limits 為並行上限。same 和 moved 比對世代與 buffered UUID 的去重 |
| 2、4、6 | probe/down、night 的 core_runs 取 start、last_heartbeat、stop 與確認後窗口交集，asleep 有完整休眠起迄。period 的 periods 指 reset、at、tz，charges 指 at、micros、cost_state | tracks 的 intervals、minutes、period.daily 與 none，interruptions 列整夜未啟動原因 |
| 5 | drivers/failed 的 found 模擬本機排查結果，notifications.json 的 conflict.reason、versions 與 ack 指向衝突與所見版本 | notifications 按 study、batch、item、reason 摘要識別，列 kind 及 state，已找到原因的本機排查另記 suppressed |
| 7 | replay.json 是操作劇本。nodes 指研究、分支、運行、地圖、物件。sources 含 id、type、node、record_at、deps、payload。leave 的 events_seq 與 cutoff_seq 分開。actions 含 replay_start、pause、expand、compare、mode、collapse、resume、skip 的游標與位置。fork 指全樹與局部游標、basis | replay.sequence、times、anchors、trees 並列操作順序、時間、內容摘要與每步快照。pause、expanded、then、compare、collapsed、resume、unread、late、before、after、fork、recovery 區別局部與全樹，分叉只產生草稿 |
| 8、9 | pending.json 的 items 含 id、study、kind、object、rule、scope、branch、evidence、shake_core、latest、immediate、explained、remaining，reads 的 item.id 和 version 分別為事項和證據摘要。exclude 帶 id 與 reason，validation.until 控制中性顯示 | pending.groups 在排除前分組，old、summary、marks、first、order、approved、validation 分開。q10 僅從顯示排除。morning.json 的 source、attempt_source、primary、secondary、summary、suggestion 對應 morning 的首項、實查數、有效命中與推測欄 |

## 比較與驗收檔案

`compare.py --input 回應.json --expected 預期.json [--bindings 綁定.json]` 讀取手寫封套 `{"projection":{"order":["D","A"],"checks":1}}`。bindings 為別名到實值的對照，投影只逆換已綁定的動態值，保留其餘欄位與陣列順序。多欄、少欄、缺項、換序或型別錯誤均失敗。預設讀取 expected.json。`--core` 目前明確回報 P08-C 未接入並非零退出。

`acceptance/scope.json` 固定 53 個編號與範圍，摘要固定於 acceptance/check.py。`acceptance/p08.json` 含 final 和 items。每項記 scope、synthetic 和 evidence 測試名陣列。例 T09 是 in_round、pending。deferred 為 n/a 並附 reason。real_pending 的 synthetic 初始 pending，終版須 pass 並有可找到的測試，real 始終 pending。檢查測試名只證明有此定義。


## 第 12 節對照

表內測試名均在 test_night.py。每個反例都在暫存副本注入，核對非零退出及出錯欄位，再恢復原件。

| 類別與編號 | 檔案 | 核對器斷言 | 測試 |
| --- | --- | --- | --- |
| ① 課題 | study、study.py、verify.py | 兩個真實封存與全套輸出，改一筆 y 或成員理由即失敗 | test_baseline_bindings、test_study_values |
| ① 重生 | generate.py、expected.json | 連續兩次重生後全目錄摘要相同 | test_regenerate |
| ② T09、R14.01、R14.16 | plans/t09、drivers/t09、model/t09 | evidence、精度不足、外盤離線，i1 只留備選 | test_t09、test_script_evidence |
| ② V284、Q1162 | plans/v284、drivers/v284 | 僅 counterexample，依序覆蓋命中、無命中、部分搜尋、故障、未派。五份結果劇本逐項核對排程時刻 | test_v284、test_response_coverage、test_result_schedules |
| ② R01.14、Q7472、Q7473、Q7476、Q7480 | model/failed、thirty、morning.json | 兩項全敗只列推測，30 次讀取只命中 1 次，首要未成與次要實查並列 | test_summary_and_thirty、test_reports_and_notifications |
| ② R14.01 | model/claims、plans/claims | 無讀取、未讀或越界主張、讀一個選區、純文字、錯報、漏報、未交報告 | test_claims_and_reads、test_script_evidence |
| ② R14.01 | grants.json、carry.json、plans/changed、same、stricter、unverified | 授予雙向隔離，拒正式運行且無待授權，改版承接及重新判斷 | test_grants、test_carry、test_script_evidence |
| ② R14.02、R14.05 | plans/priority、abcd、cycle | 單槽先 pre，D→A→B→C，拒環 | test_dependency、test_schedule_inputs |
| ② R14.03、R14.04 | conflict.json、plans/alternative | A 按時，B 的 i2 晚 5 分鐘，未回覆維持 A | test_t09、test_schedule_inputs |
| ② R14.17 | plans/reserve、probe/period | input、protected 優先，已承諾 10 時停止；零點前後分記 80、20 | test_reserve_and_stops、test_shutdown_period |
| ② Q1142、Q7272/local、Q7276、Q7278 | probe/sleep、asleep | 23 時暫停仍在，睡 120 分鐘與跳 1 小時同時成立，重啟阻擋、跨期限與遲到去重 | test_host、test_clock_alignment、test_probe_inputs |
| ② V282、R14.08 | probe/link、same、moved、active | 斷網 20 分鐘、助手失聯、外盤換路徑、工作區兩種返回與 06:30 讓出 | test_network_volume、test_probe_inputs |
| ② R01.14 | probe/down、night、asleep | 40 分鐘缺口與整夜未啟動分開 | test_shutdown_period、test_host |
| ② R14.12 | notifications.json | 原因已知、仍異常、衝突及舊版本確認 | test_reports_and_notifications |
| ② T06、V166、R02.01–07、R02.14 | replay.json | 02:00 全樹、03:00 屏外、03:30 原工作、05:00 局部、撤回前後、回 A 草稿 | test_replay、test_history_inputs、test_replay_and_calendar_recovery |
| ② R01.07、R01.08、R01.15、R14.15、Q7477 | pending.json | 80 項、5 組、3 舊、2 已解釋，已讀未核准 | test_pending、test_history_inputs |
| ② R14.06 | calendar.ics、calendar.json、plans/calendar | 跨區、全天、透明、週期例外、缺結束與月重複的忙碌區間，撤回失效 | test_calendar、test_calendar_plan |
| ② 投影與型別 | compare.py、check.py | 一份手寫正例、五份錯例、時間與整數型別 | test_projection、test_types_and_causality |
| ③ 53 項 | acceptance/ | 範圍、證據、終版與兩項真實狀態限制 | test_acceptance |

## 待整合者確認

- 劇本別名、drivers 控制輸入、probe 稀疏採樣、回放操作與比較封套供測試驅動器使用。實際 API 回應的投影綁定、模型工具回應摘要及工作角色由接入任務核對。以 payload 的規範摘要定位合成回放內容，真實不可變版本仍需核心另行核驗。
- 合成排程沒有同類工期歷史，以項目上限估時與預留。單一可派項的優先原因以第 6 項識別。普通工作在保留項完成後可啟動，預計完成時間可超過窗口。對帳模型採每個成功呼叫 1 micros 的合成費率，30 次讀取之外另計一次 report。
- 事項同級以 id 決勝，先分組再套顯示排除。時間線只投影事件變化，合成輸入不展開每 15 秒的相同採樣。工作角色、停機、睡眠、離線、授予與通知的測試均未操作實體設備或使用真實助手。

