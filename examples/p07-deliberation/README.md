# 合成四方判斷與重開材料

本目錄的問題、答案、通道、執行身份、時間與證據全為合成。這組樣例分開核對答案是否獨立、材料是否同源、可見樣本是否有缺口。真實三助手聯調仍待驗收。

## 執行

在倉庫根目錄使用與 `p07-app` 相同的專屬 TMPDIR 和已建好的 `$TMPDIR/ariadne`。只需 Python 標準庫，運行材料測試另需本機 Rscript。

```sh
python3 -I examples/p07-deliberation/check.py
python3 -I examples/p07-deliberation/acceptance/check.py
python3 -I examples/p07-deliberation/test_deliberation.py -v
```

`check.py` 不呼叫助手或讀估計程式。它從問題單、劇本、凍結答案與材料重算 `expected.json` 的 initial、agents、discussion、leaks、reopen。明確更新時才加 `--write`。模板摘要使用 UTF-8、鍵排序、無多餘空白的 JSON。檔案摘要取實際位元組。標記前後的比對、首次分歧層、身分、來源和覆蓋是合成驗收預期。`test_deliberation.py` 用暫存副本注入錯誤，復原後再驗。測試亦實跑兩份清單和本機 fake 程式。

## 問題單與材料

- `question.json` 使用 `ariadne.question/v1`。study 指 p07-app 合成研究，object 指基準分支。goal、checks、stop 用中性措辭。檢查 c1 至 c4 分屬 fact、definition、identification、value，c2 為文字，其他為列舉。conclusions 列 code 和 label。seats 為 s1 至 s3，對應 fake-a 至 fake-c。另列 prohibited、requires、delivery、budget、deadline、protected、hide_researcher_history、direction_terms、coverage。
- m1 為 s001 的 `outputs/out/model.json`，m2 為重選名單 s054 的 `outputs/out/frame.csv`，m3 為 `support/frame.csv`。測試將 `$base`、`$biased` 及各自帶 `_sha` 後綴的占位符替換為真實運行號與 run.json 摘要，`$report_sha`、`$sample_sha` 替換為輸出摘要。`$question_sha` 取填完的問題單摘要。`$a_sha` 等引用該次合成助手最初交出的 JSON 位元組，不含訊息換行。
- `support/report.json`、`support/biased.csv` 是兩份合成運行的掃描參考副本。離線時從相鄰 App 目錄的宣告和資料重算 s001 的樣本數、估計、標準誤及區間與 s054 的每行。實跑時兩份材料都與封存逐欄比對。浮點相對及絕對容差各 1e-9，鍵、整數和文字精確相等。等值小數可有不同寫法，摘要仍取各檔的原始位元組，掃描基線使用該次綁定的原檔。`support/frame.csv` 只給出 unit 與 developer，含 96 格。每方能看到的分析樣本為 71 格。dev2 的 24 格都因名單排除而不可見，dev4 的 a12 八月缺觀測。目標框只供計算分母。initial.excluded 來自 s054 候選表逐鍵重算，僅這些鍵能計入 sample_excluded。
- `support/summary.txt` 是初始共享摘要。`history.txt` 為研究者歷史，`new.txt` 為討論新材料。`assist/scenarios.json` 的 materials 以 id、path、sha256 凍結，時間採 UTC 整秒 Z 格式。

## 判斷與模擬通道

- `answers.json` 是答案唯一來源。answers 的 me、a、b、c 都是完整 `ariadne.judgment/v1`，有 checks、conclusion、reasons、title、risk_notes、proposal、findings、revises、changes。研究者以 id 指材料，助手以 path、content_sha256 和 keys 指向實際可見的樣本。例為 `evidence/m2.csv` 的 `a01-2025-01`。marks 中的 `me-a` 等鍵表示兩份初判的 c2 標記。初判模板與其他輸入的摘要由 generate.py 寫入 bindings.json 的 files，涵蓋 question、answers、assist/scenarios、reasoning、leaks。換稿須重核標記。
- discussion 的 b 引用新增材料改結論，c 在看到歷史後改 c4。changes 含 target、from、to、reason、new_evidence、after_seeing。手寫的 premises.py 以 b 為對照。empty 缺少變更，forged 只有新材料摘要不符，wrong-to 只有目的值不同。c 只看歷史，沒有新引用。每份有效修訂的來源由原核查證據和實際看過並引用的材料聯集得出。pattern 僅有一例，預期降為 reminder。late 沒有先前判斷，對應另一次協作先缺席後加入。
- `assist/scenarios.json` 中 scenarios 的每個 executor 有 kind、tool、model、device_id、instance_id、workdir 與 destinations，另列 answer、delivery、changes、exit 和 delay 秒數。rounds 指定席位、補位、缺席與討論順序。`assist/fake_assist.py fake-a <工作目錄>` 在預先建立的 out 內新增 judgment.json。第三個參數可指定 discussion 的鍵。fake-text 只回傳 JSON，第三個參數為 code 時只回傳程式碼。fake-offline 以 3 退出，fake-slow 等待兩秒，合成派工距截止僅一秒。這個程序用於測試副本，不連真實助手。

獨立性身份取工具名、模型廠商與模型名。交付狀態按提交方式、退出碼、開始時間、延遲和期限推導。模型未知時首輪標 same_model，不能擔任盲審。改名情形對兩個通道與正式替換者共用 eligible，要求暴露前模型可識別且與首輪不同、未參與、未暴露、能按時按指定方式交付，強制派出後依身份追蹤暴露。更換檔名和工作目錄不會清除暴露。

## 暴露與重開

- `leaks.json` 的 cases 各有 id、kind、path、text 與 order。summary 在 a 封存後送出，retro 先送出並讓 b 交卷，之後才封存 a。code 測完整 ASCII 詞，history 測開輪後再加歷史，rename 測強制派發後同身份再派。命中位置用 NFKC 小寫字串的半開碼位範圍 [start,end)，field 為 path 或 text。內容以刪除空白和標點後的連續八碼位搜尋，排除問題與原始證據已有片段，再映回位置。
- `reasoning.json` 的 decisions 為合成否決 r1、r2 與撤回 w。reason_binding 和 withdrawn_reason_binding 分別固定 r1、r2 的摘要與範圍，reasons 以 id、text、resolve_condition 列兩條理由，considered 記已看材料。evidence 各有 file、work、kind、title、added_by、at。`support/{pre,paper,intro,copy,v2,data}.txt` 依次為預印、出版、介紹、改名出版副本、增補版與獨立資料。前五份同屬 study-A，最後一份的 work 不含 id，由檔案摘要推得研究身份。即使顯式填入相同回退值也會失去這個測試條件。
- `python3 -I examples/p07-deliberation/generate.py` 從 App 的 positive、wide 生成 `hypotheses/h1/v1.json` 與 `hypotheses/h2/v1.json`。第一次寫檔前，以 App 共用的 validate_prediction 核對全部六例的凍結樣本與偏離集合。另核對 positive 與 wide 的登記時刻嚴格早於 r1、r2 的實際否決時刻。這與 timing 的事前事後分類分開檢查。核對器也直接檢查兩份版本內容，固定數值以十進位精確比較。兩份都標 synthetic，保留 statement、prediction、would_change_mind、registered_at 和 timing。target.sha256 取版本檔原始摘要，claim_sha256 取含版本號與摘要的完整目標規範摘要。requests[].rejection 固定 decision、decision_sha256、reasons_version 和 reasons_sha256。理由版本摘要涵蓋該否決的綁定、reasons 與 considered。否決與撤回均由研究者 me 決定，撤回須晚於有效否決。
- requests 的 addresses 將 reason 與 evidence、argument 對應。第一份請求去掉 pre 和 copy 後餘三份材料、兩項研究。後續依序為只重送舊材料、同研究補件、否決已撤回。有新材料時只到 pending_researcher，確認權留給研究者。這些紀錄用來重算預期，沒有對工作區寫入任何決定。

## 語義普查

`test_census` 逐檔改動驗收目錄以外的 JSON，含 support/report.json 和兩份假設版本。它重綁目標、否決、理由、請求與模板的相關摘要後再驗。答案只保留有效參與者、分歧配對、資格、覆蓋與排除鍵、修訂、命中位置和重開結果所需的識別，不收錄模板摘要、原始嘗試欄位或洩漏檔名。答案本身另逐葉破壞。每次列出總數、語義拒絕、結論改變、允許與存活，另抽 30 例獨立執行。逐項允許理由見相鄰 `p07-app/test_census.py` 的 allowances，僅限指定補字或加一未改變判定的情形。允許項增減都會使測試失敗。

## 驗收清單

`acceptance/scope.json` 以編號映射固定範圍，核對器另釘住規範內容摘要。`acceptance/p07.json` 的 final 為布林，items 每項含 scope、synthetic、evidence。37 項 in_round 和 1 項 real_pending 初始化為 pending。9 項 deferred 以 n/a 和固定 reason 記錄。真實聯調單列 real-three-assistants。

`acceptance/check.py` 核對項目集合、範圍、狀態、延期理由與證據。pass 的 evidence 是非空測試名陣列，如 `["test_answers"]`。以 Python 測試函式、Go 測試函式或桌面測試標題的定義查找。名稱存在只證明可以找到測試，執行證據須另附。final 為 true 時所有 in_round 都要 pass。測試用的終版正例只在暫存副本建立。

## 第 18 節對照

**1** 為現在可執行，**2** 為獨立重算、待核心驗收，**3** 為驗收清單狀態。

| 類別 | 條目與檔案 | 核對器斷言及反例 | 測試 |
|---|---|---|---|
| 1 | 全部非驗收 JSON | 重綁摘要，拒絕錯誤答案型別、決定人與假設版本。無效來源不寫檔 | test_census、test_rebound |
| 1、2 | question、support | 實跑 s001、s054，核對摘要、71 格與 dev2 排除。改中性措辭、席位、預算型別或不可見鍵即拒 | test_sample_declarations、test_live_materials_and_fake、test_coverage_and_agents、test_answers |
| 1、2 | assist | a、b、c 不同模型，d 與 b 同模型，e 可補位。文字、失聯和遲到實跑，改身份、未知模型、交付或延時即拒 | test_identities、test_live_materials_and_fake、test_coverage_and_agents |
| 2 | answers、marks、expected.initial | me/a/b/c 依序為 credible、credible、credible、not_credible。c1 全 yes，c3 依次 sample、sample、spec、both，c4 全 no。c2 的三個 differs 均涉及 b。改結論、任一欄、標記或計數型別即拒 | test_answers |
| 2 | initial.after.pairs 與 coverage | 六對未標記時 text_unresolved，標後整體 split。a-b 為 conclusion_only、definition，a-c 為 split、identification，b-c 為 split、definition。a-b 同源，四方共同缺 24 格。改引用、可見鍵或分母即拒 | test_answers、test_coverage_and_agents |
| 2 | discussion | b、c 修訂，三種無效稿、單例降級、s3 缺席後 late_join。刪新證據、歷史或消除反例即拒 | test_discussion、test_coverage_and_agents、test_revision_premises、test_additional_sources |
| 2 | leaks | 摘要、追溯命中、短碼、歷史、檔名與改名後暴露。拒絕首輪身份、同模型、離線、遲到與只交訊息的補位者。僅移除基準報告才命中 interval | test_leaks、test_identities、test_report_baseline、test_rebound |
| 2 | reasoning、hypotheses、support | 兩理由、同研究多份材料、內容去重、無 work.id、新版本、已撤回。改版本、目標、摘要、撤回時間、研究、理由或地址即拒 | test_rejection_bindings、test_reopen、test_frozen_sources |
| 3 | acceptance | 47 項。漏項、改範圍、fail、延期錯態、無證據、虛構測試與提前終版即拒 | test_acceptance |
