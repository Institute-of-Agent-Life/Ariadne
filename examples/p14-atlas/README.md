# P14 合成樣例

這個目錄只有合成研究。用工作區根目錄的原始碼建置 P01 和 P04。P14 的資料是情境輸入與推導結果，沒有真實助手、真實評審或補採。

## 執行與證據

```sh
python3 -I examples/p14-atlas/check.py
for test in examples/p14-atlas/test_*.py; do python3 -I "$test" -v || exit 1; done
python3 -I examples/p14-atlas/acceptance/check.py
```

- **現在可執行**。重建時執行 `python3 -I examples/p14-atlas/generate.py`。程式先驗證腳本、記憶體內五份來源與序列化，再寫出五份 JSON 和 `expected.json`。CI 在暫存副本驗證重建與零寫入，正式資料只比對。兩個 Python 入口皆用標準庫，P01 固定以 `/usr/bin/python3` 執行原始分析。需要本機 Go、Python、P02 對照使用的 Rscript。
- **由核對器固定預期**。五份劇本由 `check.py` 分別計算，經 `premises.py` 限定實驗條件。手寫前提含固定值、列舉、已宣告引用及關係。通用計算不查前提表。劇本描述操作數與模擬條件，不可直接匯入正式工作區。五份答案沒有本機路徑、隨機運行 ID 或檔案雜湊。paper.opinions 的 Ref 帶合成物件的內容摘要。保留的原始鍵只用於判定名單、先後、首次差異、引用去向、保留版本與觸發門檻的記錄。
- **驗收清單**。見 [逐項身份表](MATRIX.md)。表中每個 fixture 列給出資料檔、核對器結果路徑、斷言和獨立反例名。每個 core 與 e2e 列為待整合身份。正式清單共 146 項，143 項 pending，3 項 deferred。合成結果測試不填入正式清單。單獨核對沒有四份結果，會印出「未驗證執行結果」。

## 資料字典

所有 JSON 以 UTF-8 編碼。劇本頂層 `synthetic` 必須為 true，時間採 UTC 秒精度。整數拒絕布林與浮點。區間和門檻使用整數百分點。P01 以十進位數重算占比和標準誤，絕對容差 1e-9。重建比位元組，數值結果按欄比。

|檔案|欄位、值域與合成例|
|---|---|
|share.json|studies 為甲乙丙丁戊己。objects 以研究、物件 ID、版本合鍵，content 為授權測試投影。Ref 固定 study、kind、id、version、sha256，內容以 UTF-8、鍵排序、緊湊 JSON 計 SHA-256。grants 的 from、to 指研究，items 指 select.ref、uses、level，expires_at 與 at 比較。after_revoke 取 keep 或 stop，fragments 例 title 與 text。|
|share.json|requests 為研究與外部號，phases 是有序的準備、提交、撤回、派發或恢復操作。version_events 單測改版。datasets、forks 是資料集與步驟名單。adoptions 的 approved、authorized 表示採用及執行資格，samples 是前後二元觀測。己沒有 samples。labels 按研究分列。borrows、copies、edits、revisions、probe 分別為來源與授權、本地版本、編輯欄、改動與小樣。refusal、sweep 是中斷綁定，batch 逐層核權，targets 的 target、events 連接四份處置。|
|atlas.json|targets 各有 results、attempts、missing、threshold。結果列依次為口徑代號、下界、上界，例如 [1,1,3]。threshold 為 null 表示未登記。combinations 引用目標序號，cells 引用組合序號。excluded、forbidden、locked 記明列排除、約束及保護。mapping 是運行到格子。seeds、platforms、batches、minimum 供重複、重疊、增量核對。moderator 空陣列對應 none。|
|atlas.json|presets 為三對維度，saved 含 y、group、layers、color、size。incoming 是新增組別，policies 取 include、ask。snapshot 為兩次核權，history 為時點與事件，selected 是區間索引。map_entries 比較 manual、assistant 兩個入口。layers 為五層開關，review 與 dispute 保留判斷、爭議。|
|explore.json|dimensions 為六個決策鍵，budget 是名額，quotas 與 excess 依文獻、適應、自由排列。first、why、planned、discovery 指首批、理由、次批原案、發現的 after、priority、evidence。locked、dropped 為額外對照，required 為超量必做數。caps 為總額與兩筆預留。actions 是名額、授權或停止，retry 為同名額嘗試。|
|explore.json|candidates 每鍵有三個維度的實質檢驗數。seed 和 override 指種子與改選。people 登記研究者及三席，attention 列參與者、紀錄類型、時間窗。challenge 含 window、falsifier、test、comments、release、edit。permissions 與 setup 為核權對照及槓桿、選區條件，report 列排除解釋與重開條件。|
|retro.json|cut、end 是歷史與現在，heads 是內部各來源序號上限。sources 各列依序為日誌、序號、寫入、資料到達或判斷自稱時間、依據鍵。then 是動作與封存時間，now、natural 為操作序列，need 引用需求來源與核准物件，owners 指支線。expensive 為預算、費用、確認。units、threshold、users 表示評論鍵、門檻與核實身份。|
|retro.json|paths 各步有 key、role、status、inputs、output、op。技術步驟按同一內容規則比較輸入和產物。只有 op 或時間改變時不計分歧。空輸出列為 unknown。traces 以固定引用連接清洗、樣本、估計輸入及句子，natural_fixed 只有起點資料和同步模型鍵。retained 對照原預測、主線與改版，sample_keys 為插入對照，logs 為序號對照，versions 比較文字與時間。revision、exposure、engine 表示修改、接管及重建者。methods 為文字與身份可核實性，models 為兩組估計，findings 按來源及有無證據區分。papers 各列為研究、版本、公開時間、是否讀過。forecasts 為預測、界值、觀測值，null 表示未測。sessions、sealed 為啟動組合與封存時間。|
|paper.json|arms 為兩因素四組，feelings 為感受配對。mechanisms、follow、destinations、decisions、confirmed 為解釋、下一檢驗、去向、決定序列、確認狀態。destinations 每項有 id、kind、core_question、overlap、missing、cost、due。|
|paper.json|seats 登記席位，rounds 分開記錄六份交回與一份缺席。每輪依封存、展開、回應、改判摺疊，pair 引用受評配對。structures 分 merged 與 split，needs 為主張所需實驗，moved、synthesis 指移動項與綜合主張。figures 是各篇圖序，unit 為舊新單位。work、common、deadline、change、goals 是選擇後分鐘、共用分鐘、期限、工期增量及目標。reply 的 id 由 by_opinion、on、evidence、pair、structure 的摘要得出，換對象即為另一份回應。revise 的 id、reply、own_opinion、action、scope 對應原評、回應與改判範圍。action 取 narrow、retain 或 withdraw。reopen 列擱置與恢復時點及兩版定義。restored、lost、placeholder 為補版內容、原摘要及佔位句。|
|expected.json|五個同名區段，只由生成器發布。例 atlas.coverage 是分子和分母，retro.first 依 then、now、natural 排列，share.propagation 按研究可查。欄位與對應測試逐項見身份表。|
|contract.json|operations 以 HTTP 方法加完整路徑或命令列名為鍵。view、use、level、cross、confirm、request、scope、response、shape 指視圖、用途、最低等級、跨研究欄位、確認、輸入、核權位置與輸出。request 以 at 和 pointer 定位，type 為 id、Ref、int、utc 等，nullable 只用於可空引用。scope 陣列每項含 at、pointer、kind、use。CLI 以 operation 指對應 HTTP。policy、paging、errors 固定用途表、分頁與錯誤。|
|acceptance/scope.json|每鍵有 scope、required_kinds、tests。在輪各項有 input、fault、expectation、responsibility、earliest。測試身份含 kind、type、package 或 file、name、assertion。Python 另有 class。六類借用的 tests 在各自 cases 內，Playwright 共用測試逐項要求 annotation。|
|acceptance/p14.json|final、items。每項有 scope、synthetic、evidence。pending 的 evidence 為空，延後項另有 reason。|
|acceptance/mandatory.json|檔案、類別、測試名三元組。與 scope 各有獨立 SHA-256 常數。CI 逐筆核對本次 python.json，任何未收集、略過、重複或失敗均拒絕。|

### 共用紀錄與核對界線

- records.py 解析版本引用，事件用 seq、op、actor 表示先後、動作與操作者。scenes.py 只建構合成輸入。已存在的封存、拒絕、掃描與工作事件由現有套件或命令產生，首次寫入的 study 由樣例模擬。
- sharing.py 和 twins.py 共用逐欄判定。phases 從事件取得鎖次序，保留提交與補發布關係。exploration.py 逐名額核對提案、授權、資源和回執，主計畫與改選示例各計各的預算。
- atlas.setting 含輸入、樣本、命令、腳本。設定摘要排除種子。session 比較收藏前後的圖例、版本、執行與主線。replay.py 逐支按批次重建可見集合，以共同子序列對齊步驟。reviews.py 核對配對、評語、採納與延期事件。
- structure.py 在推導前逐層核對必要欄位。刪欄測試驗檔名、路徑及缺少欄位的規則。兩輪普查分檔並行，各進程直接呼叫推導。第一輪逐葉與列表改動，包含接口與答案。第二輪對五份劇本優先使用另一個列舉、有效 UTC 日期、摘要格式或同型值。允許項逐欄列於 test_census.py，新增或消失都會失敗。
- 0B、0A、0、1–8 尚未完整規定 49 個 HTTP 寫入與 33 個 CLI 映射的成功回應封套。可在 contract.json 逐操作查 response_schema.unspecified。此處的工作、提案輸入與放行紀錄是合成推導條件。實際執行核對限於下表列明的既有入口。

## 合成紀錄與運行的對應

- 雙生目錄各有物件表。links、borrows、incoming、propagations 只解析劇本登記的目標、副本、主張與傳播。其餘操作用研究與操作名取得固定 Ref。incoming 的清單、詳情與 keep 需要舊版借用權。preview、accept 另需新版借用權。rerun 再加新版執行權與本研究的執行批准。compare 依次返回首個完成目標的採用、原估計與重跑回執。三者都要有 compare 授權。驗證端從 targets、copies、phases 與 grants 重算身份和許可，不讀目錄。派生段落的 fields 只能是欄位名清單。清單的 element_basis 為 plan（cells、changes、needs）或 minimum。後者包含 ref 和可空的 state，incoming 改用 target_id。grants 加 from、to，links 加 a、b，versions 加 version。跨研究只保留 ref 與獲准欄位。
- 借用腳本的許可先綁定運行回執和本目錄 estimate.py 的摘要，再讀取封存。refusal 與 sweep 各有兩筆同號、不同基準的紀錄，indexes 以內容摘要前 40 字元為 record_id。真實紀錄由兩個運行分別產生，首次 study 綁定是合成補充。
- targets 取 may、june 與 merge、split 的四種配對。每份合成重跑與結果各自綁定 target_id。phases 的四份中斷對照各有獨立目標。publication 保留發布進度與次數，dispatch 只記執行許可。目標事件依這兩個狀態決定下一步。寫入中斷後由 recover 補發布即可派發。乙與戊的真實重估另按研究核對。
- actions 的 dispatch 帶 plan_version。首批三份結果齊備且由 discovery 按實際完成次序引用後，才開放第二版的兩個名額。order 分列計畫、派發與完成次序。baseline 固定 t01，levers 記錄取值。restore_record 的 c00650 選區由 P02 產生，再以 P03 檢查有無選區的提案。
- materials 將來源綁到完整版本。natural 按需求單列出每批與 scored。model_step 與 natural_fixed 的模型都須等於 natural 路徑實際執行的模型。該步或其前置步驟未完成時為 unknown。資料限起點版本。

versions_data 的 x 是 0 到 7 和兩列 near，取值皆為 0。y 只保留一列 near，取值皆為 1。z 只將 x 的第二列 near 改為 1。merge 取同鍵第一列，split 依出現次序區分。每份 traces 都串接清洗、成員、估計、回執和句子。每個物件須屬本研究、本路徑和應有種類。contrasts 依次對照前兩列和最後兩列。

|路徑|資料|規則|模型|樣本數|估計|回執|
|---|---|---|---|---|---|---|
|origin|x|merge|m|9|0|合成|
|then|x|split|m|10|0|合成|
|now|y|split|n|9|1|合成|
|natural|y|split|m|9|1|合成|
|v104-merge|z|merge|m|9|0|另以 P01 真實運行核對|
|v104-split|z|split|m|10|0.1|另以 P01 真實運行核對|

## 計畫對照

下表按功能定位。[身份表](MATRIX.md) 將第 0A.17 與 0B.17 的每一子項展開到方法和斷言。編號後的測試名為實際方法或方法前綴。

|條目|檔案與斷言|測試|驗證|
|---|---|---|---|
|9 生成|generate.py、estimate.py，來源錯誤零寫入與重建相同|Fixture.test_zero_write_and_regenerate|現在可執行|
|9 P01、V97、V104|live.py 逐一核對封存、輸入、腳本、樣本、完整 metrics 與 stdout。20＋4＋8，乙戊各兩份，V104 的 9／10 各一份，空樣本一份，P03 對照一份|Fixture.test_live|現在可執行|
|9 雙生、0B.4|events.go、twins.py，P04 登記、作廢與再次恢復，非管理投影逐位元組相同|Fixture.test_twins|現在可執行|
|8、0A.2、0B.3、0B.14|contract.py、contract.json，82 個 HTTP 和 41 個 CLI。核對巢狀欄、用途及回應，分頁 50 至 200|Contract.test_inventory、test_fields、test_cross_fields|由核對器固定預期|
|9、0A.1–7、0B.1–7|share.json，逐欄授權、撤回順序、四個處置對象、六類三動作。乙 changed、戊 unchanged、己 not_run、丙 restricted|Cases.test_C01 至 test_C07、test_D_six_borrow_kinds、Fixture.test_ji_binding|由核對器固定預期|
|9、0B.8、V97–V102|atlas.json，11＋2、mixed、部分完成 1／2，覆蓋 8／16，20／1、5 次換種，四平台、八批。兩張收藏與五層，23:00、01:00、02:10、04:00|Cases.test_V97 至 test_V102、Contract.test_state_faults|由核對器固定預期|
|9、0A.10–11、0B.10–11、V93、V95|explore.json，六選二 15 組、6 名額、3＋2＋1、剩 9，10 對 6＋6，重試與停止|Cases.test_V93、test_V95、Contract.test_slot_recovery|由核對器固定預期|
|9 PCG|check.py，種子 14 與 18，每個 j 的整數亂數對 Go 逐筆核對|Fixture.test_pcg|現在可執行|
|9、0B.13、V100|explore.json，三席與研究者，缺席與漏列判斷，月窗與日窗|Cases.test_V100、test_C13、Fixture.test_no_falsifier|由核對器固定預期|
|9、0B.9、12、14、15、V103–V108|retro.json，00:30 補錄於 08:00、01:00 截止、04:00 與 05:00 放行。8＋2 產生 9／10，兩側 10，三支首次差異、三類文獻、兩版同源|Cases.test_V103 至 test_V108、Contract.test_guarded_release、test_reordered|由核對器固定預期|
|9、0B.16、V110–V112、V219、V292、V294|paper.json、share.json，四組、三席六評、缺一、兩種去向、一圖兩號、半年補版|Cases.test_V110 至 test_V112、test_V219、test_V292、test_V294|由核對器固定預期|
|0A.17、0B.17|acceptance/，143＋3，五項只要求 core 及 fixture，18 細項各自核對|Acceptance.test_scope、test_cases、test_results、test_collector|驗收清單|
|9 普查|test_census.py，分檔逐葉與列表，更新外層摘要，30 次另起進程|Census.test_census、test_isolated_30|現在可執行|

`check.py` 的內部步驟為結構、前提、推導、設計斷言及答案比較。用 `--json` 可寫出單次核對結果。測試由 CI 的本機方法收集器登記。`test_cases.py`、`test_revision.py` 與 `test_regressions.py` 先驗正常對照，改動單一條件並同步外層引用，直接呼叫推導函式，跳過前提表。表中「拒絕」對應具名語義錯誤，指定新值對應合法變體，同值比對用於等價變體。答案竄改另由普查與合成錯誤測試驗證。`test_contract.py` 覆蓋多種具體錯答，`test_fixture.py` 跑真實依賴。`test_acceptance.py` 在副本中寫合成報告，測試 Go、Vitest、Playwright、Python 的身份核對。

## 抽選手算

V95 自定種子 14。三維向量分別為 A (0,0,0)、B (1,0,0)、C (1,1,1)、D (2,3,4)。S 為 0、1、3、9。以 `floor(2^32 × 3 / (3 + S))` 得 4294967296、3221225472、2147483648、1073741824，合計 10737418240。占比為 40%、30%、20%、10%。首輪等權各 25%，十項等權各 10%。每次取累計值嚴格大於 r 的第一項。

|模式|候選順序|權重，以 2^30 或 1 為單位|PCG 初始值|r|累計值|中選|
|---|---|---|---|---|---|---|
|加權|ABCD|4 3 2 1|(14,0)|9832686616|4294967296 7516192768 9663676416 10737418240|D|
|加權|ABC|4 3 2|(14,1)|5696495146|4294967296 7516192768 9663676416|B|
|加權|AC|4 2|(14,2)|4834681464|4294967296 6442450944|C|
|加權|A|4|(14,3)|4147880349|4294967296|A|
|等權|ABCD|1 1 1 1|(14,0)|3|1 2 3 4|D|
|等權|ABC|1 1 1|(14,1)|1|1 2 3|B|
|等權|AC|1 1|(14,2)|0|1 2|A|
|等權|C|1|(14,3)|0|1|C|

V93 自定六鍵 a 到 f，首批 ab、ac、ad。留出兩個尚未填入的名額。在 ae、af、bc、bd、be、bf、cd、ce、cf、de、df、ef 間等權抽取，初始值 (14,0)，r 為 10，累計值從 1 到 12，df 中選。首批發現使 ae、af 改為 af、ae。V95 另設改選，保留原 D、改選 B、實際 B。

## 自定與待整合者確認

- 自定日期基準為 2026 年 1 月 1 至 2 日，03:00 加入中間解決事件。文獻與重開用相對半年及獨立的 UTC 日曆。測量用二元占比，樣本鍵 x、y 與 r1 至 r10，平台重疊採第一平台分母。區間門檻 5 個百分點，等價例為 [0,0]，口徑以數字 1、2 區分。自定的其他欄位值逐一固定於 premises.py，例如兩套工作 90、110 分，共用 60 分，增量 30 分，機制費用 8、13。
- 0B 優先於 0A，再取一般章節。跨研究詳情採 0B.3，截止外部只投影 0B.4，合成傳播的己沒有任何運行綁定。P01 的資料角色採 input。合成空樣本腳本退出 1，CLI 退出 1，run.json 為 failed，stderr 必須完整相符於 synthetic empty sample。其餘 39 份為 succeeded、退出 0、比較 reproduced 為 true。沒有 derivation 清單。
- P02 至 P13 的既有路由與命令列（含 baseline verify）由 P14-C 在疊放後依 routes.go 與子命令表核對。0B.14 列出的歸組寫入為 groups，沒有另訂撤銷路徑。CLI 的多用途命令只列已命名子命令及主要對應操作。寫入成功回應沒有完整封套規格，contract.json 的 response_schema 逐項標示 unspecified 與查核章節。V99 的 size 按第 3 節列舉採 information，原始數量仍由樣本提供。
- 雙生資料夾實際建立，P04 日誌取自原套件。時鐘與識別固定在合成投影層。P14 尚未提供真實端點，HTTP、CLI、事件及匯出目前比對合成欄位投影。回看與傳播情境用操作數描述，正式的跨研究鎖、實際介面、個別路由的真實輸出、完整使用邊與派發回執仍需各負責任務核實。
