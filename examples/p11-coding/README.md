# P11 合成標注與測量

本目錄的資料、人物、決定、錯誤與指標全為合成。P01 運行與 P03 界限使用本機真實 CLI。P11 的計算目前只有獨立預期，尚未驗證核心、桌面、外發或真實模型。

## 重跑

從倉庫根目錄執行。Python 只用標準庫。P01 清單指定 /usr/bin/python3。需要本機 Go 與本提交的源碼，不下載依賴。

```sh
export TMPDIR="$(mktemp -d)"
export GOTOOLCHAIN=local GOPROXY=off GIT_OPTIONAL_LOCKS=0 TEST_TELEMETRY_DIR="$(mktemp -d)"
go build -o "$TMPDIR/ariadne" ./cmd/ariadne
D=examples/p11-coding
python3 -I "$D/check.py" --json "$TMPDIR/check.json"
for f in "$D"/test_*.py; do
    python3 -I "$f" -v --json "$TMPDIR/$(basename "$f").json" || exit 1
done
python3 -I "$D/acceptance/check.py"
```

只有 `python3 -I examples/p11-coding/generate.py` 更新合成輸入與答案。它從內建的劇本構造資料，先驗證腳本、抽取、設計數值和暫存清單，再由獨立行程執行暫存目錄下的 check.py。整份樣例通過後才發布。測試在副本重跑。生成端不讀運行結果、前提表或既有答案。核對端先查結構與前提，再重算並逐欄比對，不匯入生成器與測試。

## 資料字典

所有日期時間使用 UTC 的 Z 表示，日期邊界左閉右開。文字範圍按 Unicode 碼位。整數不接受布林或浮點。比例用分數保留精確值，T02 特別保留未約分的分母。Wilson 上界與指標 JSON 的絕對容差為 1e-12，P01 文字表為 1e-9。整數、分類、名單與位置精確比對。

| 檔案 | 欄位、取值與例子 |
|---|---|
| `raw.json` | `source` 為 store。各批以短名、file、extra、mode、collected_at、arrived_at 登記，expected_pages、received_pages、truncated、failures 給覆蓋依據。schemas 中 missing_codes 固定缺失語義，frozen 固定 batches、files 的逐檔 SHA-256、schema 版本、schema_sha256 與 as_of。批次依 id 取用，採集歷程按 collected_at、arrived_at、檔案序、原行號、批次 id 排序。late 到達時點須晚於 frozen.as_of。新版重放至該時點，保留舊版全部鍵，新增鍵取兩次重放結果的差集。product 以 platform_id、developer、name 判斷連續性。 |
| `history/measurement-v1.json` | binding 與原始 frozen 逐欄相等。records 以字串鍵保存 text_sha256、missing，numerator、denominator 為 1 與 3。規範 JSON 加一個 LF。重放只用 frozen，另外以補錄和第二版宣告算 1/4。 |
| `may.csv`、`page2.csv`、`june.csv`、`edit.csv`、`late.csv`、`unknown1.csv`、`unknown2.csv` | id 以文字讀入，text 為原句，date 含 03/04/2025，quantity 含 -99、NA、0。五月另有 extra，六月只拿到相同第一頁。edit 用 UTF-16LE 與 BOM，兩個匿名檔用 UTF-8 BOM，其餘 UTF-8。 |
| `windows.json` | left 為鍵與身份，right 多一個行鍵，exchange 交換兩行內容。days 為事件月的日，asof、event、tz 固定窗口，partial 指不足期假設。units 為過濾前成員，merge 給單位、代表與被合併行。threshold 的 count_basis 取 pre_filter 或 post_filter，op 為 >=，value 為 10。UTC 整筆計數只接受 precision=0、rounding=after。pre、post、eligible、reasons 以單位鍵定位，未入樣區分 below_threshold 與 merged。 |
| `labels.json` | records 以 r1–r8 編號。versions 的 positive、negative、null 分別表示正、負、沒有事件。variant 單獨加入 undetermined。group 記版本、成員、代表和 judgments 的固定引用。record_versions 綁定記錄，judgments 記研究者、逐項證據及六問 yes／no／unknown。只有 duplicate_capture 或 same_event 為 yes 才連邊，合併須連通。timeline 按 captures 的 c 加正整數編號遞增，每次採集恰有一列。每列由 capture、by、state 和 basis 組成，by 固定為 researcher，state 為 persisting 或 resolved，basis 的 span 和 quote 須涵蓋整次採集的文字。狀態取研究者判斷，其他身份與約束證據可用片段。第三層只檢驗抵消。 |
| `bounds.json` | groups 給 positive、denominator、unknown。cases 依次為 free、fixA、fixB、paired。constraints 含 item、other 或 value 及 basis，versions、definitions、coding 與 label 固定判斷範圍。decisions 的 seq、item、by、quote、span、value 綁定事件，固定約束用 event 引用。核實後只把 kind、item 與 value 或 other 交給 bounds。 |
| `rules.json`、`rule_trial.py` | rows 為固定 dataset、項目、語言、文字、組與可空分數。labels 為條件詞，exclusive 給互斥標籤，exceptions 以 dataset 與 item 指定例外。預覽與採納先排除範圍外、例外與過濾項，再按資料集分組選代表。分數高者優先，空分最後，同分取項目名 UTF-8 字節序最小者。代表若歧義或衝突，同組不遞補。swap 與 order 指向 steps。manual、later、locked、misuse 用 dataset Ref 加 item。locked 另記 label、by、reason。accept.mode 為 items 時帶 items，為 rule 時帶 ruleset 及 scope.dataset。逐項採納只允許未鎖定且唯一命中的項目。手改項不合格時整次拒絕。整條採納時，範圍內命中的新項進 next_batch，例外與歧義進 held 並列 reason，互斥命中進 conflicts 並列出命中標籤。actions 逐筆記 study、op、ruleset、scope、effect_seq、intent。script.min_score 為手改試算門檻。adoptions、actions、misuse、corrections 描述兩研究在同版的採用、撤回與修正。獨立腳本讀標準輸入，回傳項目名單。 |
| `audit.json` | policy 中比例用十進位文字。baseline 給批准時語言分布。large、small、pending、empty 分開起算。每批按 applied 展開 1 至 N，english 是英語項數，judgments 的 position 自 1 起，outcome 為 correct、error 或 unknown，缺項待判。candidates 記 item、by 與 reason。助手候選另有 review（decision、by、candidate_sha256），核准後優先，其餘依 near、low_confidence、rare 補足。high_risk.base 為 1，升率後 on_raise 為 2。重疊項共用 random_judgments 的位置引用。seed 決定 PCG 次序，不提供升降答案。 |
| `sample.json`、`permutation.go` | accounts 對應帳號字串，prior、translations 推出排除關係。所有項目均須在框內，同一份名單不可重複。strata 每列只含 id、members、n，各層 members 可以重疊，各抽 n，random_n 為獨立全框抽取數。errors 是誤判項，zero 為另一套分層抽量，purposive 為有意選取。seed 只用於開發集。public 每份只列 role、names、counts、items_seal。生成端調用 Go 標準庫，核對端獨立重放 PCG-DXSM 與 Perm。 |
| `protected/draws.json` | 合成核心私有儲存。每筆 draws 的 seed 為獨立 uint64、salt 為 32 位元組的十六進位文字，items、excluded 為揭開後的名單。兩組參數都是公開倉庫內的合成常數，不提供真實保密。先驗公開投影，再讀私有參數，確認公開鍵和值均不含私有項目識別、十進位或十六進位種子、完整鹽，檢查種子與公開整數的距離及鹽的獨立性，揭開後重算並核實摘要。沒有從公開值窮舉封存參數的測試。 |
| `journal.json` | text 為原句。callers 登記窗口 id 與 role，attempts 只以 caller 指窗口，另記request_id、at、定義版本、項目、prev、動作及輸入。delivery 的 torn 與 lost_ack 指中斷位置。definitions 為兩版定義，revision 選新版例子。suggestions 為合成候選的 id、definition、項目、引文、信心及標籤。simulate 回傳正式行與 requests，各次記 request_id、outcome、seq，衝突另記 latest，按請求次序列出每項的 item、definition、seq，整批不寫。判斷與退回都要帶 prev，退回前必須有有效判斷。批次共用外層 by、at、set、seq、request_id，全批引用同一定義版本。請求子項只含 type、item 及判斷或退回的 label、quote、prev，已見子項只含 type、item、suggestion。正式事件依操作核對 body 與巢狀欄位。outcome 可為 accepted、conflict、torn、lost_ack、replayed、content_differs。fold 只摺疊正式行，states 按版本及項目保存 seq、label、event，seen 記項目、版本、序號。event_line 展開資料集事件，set 為 null，判斷的 definition 含研究、種類、名稱、版本和該版規範 JSON 的 sha256。 |
| `leak.json` | units 給單位、原句、預測與目標時間及二元目標。history 保存 rank 各次 value、event_at、available_at、arrived_at，used 為實際採集的零起算索引。train、patterns 分別供近重複與直述比對。 |
| `metrics.py`、`before/`、`after/` | 兩邊 manifest.json 指定同一腳本、命令與產物。features.csv 為 unit、text、rank、target。預測條件為直述或 rank 等於 A。reference.txt 為 N、accuracy、se，sample.csv 為單位鍵。正式運行另產生 out/metrics.json，含 synthetic、correct、n、accuracy、se。 |
| `expected.json` | synthetic 與九組答案。原始記錄鍵、入選名單、差異鍵、原始鎖定理由、缺失碼與分子分母名單是要核對的定位結論。locked_reason 是顯示原話，普查不把它的文字變動算作結論改變。答案不含清單摘要或整份輸入副本。 |
| `contracts.py`、`premises.py`、`check.py` | 通用值檢查不依賴合成前提。前提表以檔名和巢狀欄位定位，普通葉為固定值，enum 為列舉，ref 指到已宣告鍵，relation 為關係。例子為第三個右表行鍵須大於 2。失敗列檔案、欄位和規則。 |
| `events.py`、`effects.py`、`sampling.py`、`preflight.py` | 前三個模組分別重算事件、效力和抽樣。preflight 只在生成端檢查來源。兩端共用 contracts 的值檢查及展開資格。 |
| `live.py`、`report.py`、`test_*.py` | 真實執行、結果收集與反例。--json 產生 kind=python、file、tests，逐筆含 name 和 outcome。CI 只用當次結果逐項核對 acceptance/mandatory.json 的 file、class、name。全部通過後替換 python.json 內的 P11 紀錄，保留其他樣例的結果。 |
| `acceptance/scope.json`、`acceptance/p11.json`、`acceptance/check.py` | scope 固定 required_kinds 及每項測試的 id、type、kind、位置、name、assertion。p11 以 final、items 登記 scope、synthetic、evidence。真實證據另用 real.file 與 real.sha256。獨立執行只驗結構。 |

## 計畫條目、核對器與測試

① 現在可執行。② 只固定 P11 預期。③ 驗收清單。測試名沒有前綴時在 test_fixture.py。每個反例均在暫存副本或記憶體內，正式結果不使用合成的通過證據。

| 類型 | 條目與檔案 | 核對器斷言與反例測試 |
|---|---|---|
| ① | 生成、資料品質 | test_generation 核對全目錄與無效來源零發布。test_strict 檢查重鍵、欄寬、數字與時間。test_other_inputs 改用不同合法輸入。 |
| ② | T02，labels | t02、measure 驗 8 項中 r1–3 為正，r1、r2 合併取 r1。第一版合併、都留、排除為 2/7、3/8、1/6。第二版為 1/7、缺 r2、0/6。§0.11 覆蓋 §5。未定變體為 1 正、6 負、1 未定。test_t02 另驗分時狀態、r3 轉負與 r4 轉正。 |
| ①② | T03，bounds | t03 驗兩組各 10，已判 6、未定 4，正數 4 與 2。依 §0.12–13 檢查依據再調核心。test_t03 核對下表並拒絕共享帳號與記錄線索。 |
| ② | V179、R07.09、R07.16，rules | revise、effect、corrections 檢查只採兩項、新批、原鎖定理由、兩研究的採用與修正分支。§0.1、7 用項目與規則集版本。test_v179_and_rules、test_context_controls。 |
| ② | V193，journal | journal 驗 0.90 門檻，u 的 0.98 與人判相反，新版例內 1/1、例外 1/2。缺配對者列 not_covered。test_journal_and_v193。 |
| ② | 批次、重現，raw 與各 CSV | raw、asof、deletions 驗完整、缺頁、截斷、失敗、新月，三採兩版一最新、換包、異鍵、歧義日期、缺失碼。§0.2 只讀指定批次。舊版 1/3 逐位元組重放，新版 1/4。test_raw、test_causality。 |
| ② | 連接、觀察期、門檻，windows | windows 查兩個錯鍵、擴一行、自然月、事件後滿月及七天缺 28 日只覆蓋六天。9、10、11 變 9、9、11，y:10 出樣。test_window。 |
| ①② | 規則、次序、腳本，rules | destinations 驗八向各一、互斥不提交。execute_order 計 g1={A,B}、g2={C}、h1={A,B,C}，代表 A 優先，剔 A。第 1 步分歧，原 C、換序 B，均一項。trial 與圖形差 none 一項，實跑 rule_trial.py。test_v179_and_rules、test_wire_and_scripts。 |
| ② | 抽查，audit | audit_series 依 §0.9 重抽並核對判斷，見下表。test_audit、test_context_controls。 |
| ② | 抽樣，sample | groups、probability、public_projection 核對三層、重疊、有意選取、兩個封存投影。§0.4 優先。test_sample、test_wire_and_scripts。 |
| ② | 日誌，journal | fold 按 §0.6 的項目與定義鍵檢查兩次過期、退回、殘行整批無效、落盤重送僅一次。test_causality、test_context_controls、test_journal_and_v193。 |
| ② | 洩題，leak | leak 依 §0.14 採實際取值與到達時刻，檢查直述、沿用事件時間、折返、早發目標、近重複及未知時間。test_leak、test_causality。 |
| ① | P01 配對，before 與 after | test_live 核對兩個不同運行、成功狀態、重現、輸入摘要、其餘清單相同及所有產物。反例為錯輸入及改研究。 |
| ① | 語義普查 | test_census.py 的 test_semantics 逐檔，test_all_answers 逐葉，test_processes 另取 30 例。同步清單摘要，存活例與過期允許項都失敗。 |
| ③ | §0.16，acceptance | test_acceptance.py 的 test_four_reports、test_fixed_identities、test_shared_assertions、test_go_pass_without_run、test_final_and_real。核對四類結果、缺項、略過、重複、探針、真實證據、階段與斷言。 |

### T03 數字

| 情境 | 合法 | 甲多 | 平 | 乙多 | 甲減乙百分點 |
|---|---:|---:|---:|---:|---|
| 無約束 | 256 | 219 | 28 | 9 | −20 至 +60 |
| 甲固定一項 | 128 | 120 | 7 | 1 | −10 至 +60 |
| 乙固定兩項 | 64 | 42 | 15 | 7 | −20 至 +40 |
| 四對逐對相同 | 16 | 16 | 0 | 0 | +20 至 +20 |

賦值數不表示機率。每個情境均從原始八個未定項出發。

### 抽查與入選機率

| 母體 | 隨機項 | 依據 | 結果 |
|---|---|---|---|
| 每批 200，前三批 | 0.2 × 200 = 40，合計 120 | 零錯誤，95% Wilson 上界 0.03102027 ≤ 0.05 | 第三批後降至 0.1 |
| 200，第四批 | 20 | 漂移 60/200 = 0.30 > 0.15 | 升回 0.2 |
| 200，第五批 | 40 | 新連續序列 | 不變 |
| 每批 50，共三批 | 各 10，合計 30 | 零錯誤，上界 0.11351709 > 0.05 | 不降 |
| 未判完、空批 | 40 中缺 1、N = 0 | pending、empty | 不升降 |

排除 i 與同群的 j，餘八項。a 先入 X，另命中 Y。X、Y、Z 各抽一項，互斥層大小 3、2、3，另全框抽 4。以 1 − (1 − nₕ/Nₕ)(1 − n/N) 得 2/3、3/4、2/3。f 只計一次。入樣 a、b、c、e、f、h，誤判 a、c、e、h，逆機率加權比為 (35/6)/(53/6) = 35/53。Y 不分層抽取時保留全框抽取仍有 1/2，兩者都不抽才缺層。全框有任一項入選機率為零時，main.estimate 為 null，estimable 為 false，missing 列出全層機率均為零的層。另設有意樣本 g。

依整合者對連續計數的補充，待判批次中斷降率所需的連續序列。其後尚未累積足夠乾淨批次時，未超標者維持原率且 upper 為 null，超標者仍可升率。全部未定的批次為 no_evidence，不計入也不清空先前累計。

每批抽出時即固定名單和抽量。補判後的比例只影響之後抽出的批次，既有名單、判斷和分母不變。樣例沒有抽出時點，補判重放由核心任務實作與驗收。

## 情境與直接測試對照

test_semantics.py 與 test_controls.py 直接調用推導函式。方法名中的 reject 表示預期拒絕，change 表示合法變體，same 表示等價或對照結果。手算值由 design_t02、design_t03、design_rules、design_audit、design_sample 在合成劇本核對時檢查。

| 類型 | 檔案 | 斷言與測試 |
|---|---|---|
| ② | sampling.py | PublicFrame 驗分層結構、帳號、翻譯與私有識別。Continuity 驗無證據、待判、2/40、3/40。 |
| ② | effects.py、check.py | Adoption 驗手改、鎖定、整條採納與跨資料集同名項。GeneralInputs、Derivations 用替代輸入核對手算結果。 |
| ② | events.py | FormalEvents 分別送請求和正式事件，驗作者層級、版本、連續退回及多項衝突。 |
| ② | check.py | Evidence 驗否定與疑問語境。Chronology 驗批次重排與凍結截止。 |
| ① | generate.py | Publication 的 test_reject_* 驗來源有誤時未呼叫發布且舊檔不變。 |
| ①③ | ci/checks.py、acceptance/check.py | Registry.test_reject_stale_pass、test_same_repeated_collection 核對重跑。Acceptance.test_reject_skipped_package、test_reject_evidence_object 核對套件終態與證據清單。 |

### 其他對照

| 類型 | 範圍與檔案 | 直接斷言與測試 |
|---|---|---|
| ② | sample、protected | public_sample、verify_draws 驗投影、參數隔離與揭開，Isolation.test_private_only_after_open、test_independent_same_items、test_predictable_seed_only、test_predictable_salt_only。 |
| ② | journal | simulate 與 fold 顯示 q3 過期、q4 接受、q6 殘行、q7 遺失回應後重送同一序號。Journal.test_revision_group、test_stale_window_winner、test_fold_recovery、test_seen_two_versions。 |
| ② | rules | 批准、準備、提交使用同一版本和範圍，重複發布按意圖鍵去重。Rules.test_source_withdrawn、test_duplicate_recovery、test_rule_scope、test_locked_agreement。 |
| ①② | labels、bounds | identity_group 查連通，t03 查固定證據後執行原 bounds。Evidence.test_same_event、test_other_members、test_old_coding、test_same_record。 |
| ② | history、raw、windows | History.test_history_cutoff、test_history_replay，Threshold.test_pre_filter、test_key_order、test_right_row_key。 |
| ② | audit | Audit.test_duplicate_position、test_raise_quantity、test_accepted_overlap、test_self_accepted_candidate。 |
| ① | generate、preflight | Publication.test_arrival、test_commit_after_withdraw、test_before_judgment、test_early_publication_control。 |
| ①③ | acceptance、CI | Acceptance.test_playwright_failed、test_playwright_duplicate_failure，Registry.test_removed、test_renamed、test_skipped。 |
| ① | test_census | Census.test_without_premises 逐檔停用前提，inactive_paths 列出單次改動不改結論的原因，與正式普查分開計數。 |

## 待整合者確認

* 合成劇本使用檔名、項目短名和步驟索引作為建置指令。這些輸入不充當核心落盤證據。S 應經正式入口取得實際識別與 Ref。判斷示例的版本摘要使用無尾換行、排序鍵的規範 JSON。
* PCG 採用 (seed, stream)，全框為 0，各層從 1 起。兩個未揭開的對照使用不同的項目命名空間，固定合成鹽只供可重現的離線測試，不用於實際保密。public 的 counts 是各層抽量。正式鹽由核心隨機產生。
* 同步撤回以兩種提交次序驗證。實際鎖、工作派發、腳本授予與斷電恢復待核心整合。兩個 P01 清單均無 derivation，沒有派生授權或預定失敗運行。
* P11 在 FINAL_PHASES 中時須 final。P11 宣告 final 時另要求 p10 已列入。核心與端到端身份為預約，待 S 與 E 落實。未帶 --results 時不驗執行結果，正式四套結果由整合者收集。

## 預約測試身份

套件相對於 github.com/Institute-of-Agent-Life/Ariadne/internal/。端到端檔案為 desktop/e2e/p11.spec.ts。下表為驗收契約，所有在輪項目前均為 pending。

| 子項 | core 套件 | Go 測試 | e2e 測試 | 對應斷言 |
|---|---|---|---|---|
| R04.03 | rawdata | TestP11_R04_03_Population | P11 R04.03 Population | 一行意義與排除人群 |
| R06.01 | rawdata | TestP11_R06_01_Batch | P11 R06.01 Batch | 同鍵重導不增 |
| R06.02 | rawdata | TestP11_R06_02_Temporary | P11 R06.02 Temporary | 兩檔同列異鍵 |
| R06.03/utf | rawdata | TestP11_R06_03_utf_Encoding | P11 R06.03/utf Encoding | 前導零與日期歧義 |
| R06.04 | rawdata | TestP11_R06_04_Coverage | P11 R06.04 Coverage | 缺頁不推刪除 |
| R06.05 | rawdata | TestP11_R06_05_Visibility | P11 R06.05 Visibility | 補錄不回寫 |
| R06.06 | rawdata | TestP11_R06_06_Revision | P11 R06.06 Revision | 改寫新增與刪句 |
| R06.09 | rawdata | TestP11_R06_09_Package | P11 R06.09 Package | 同名換包分段 |
| R06.10 | rawdata | TestP11_R06_10_Cardinality | P11 R06.10 Cardinality | 一對多加權警示 |
| R06.11 | rawdata | TestP11_R06_11_Carry | P11 R06.11 Carry | 調換右表錯鍵 |
| R06.12 | rawdata | TestP11_R06_12_Month | P11 R06.12 Month | 跨月參與名單 |
| R06.13 | rawdata | TestP11_R06_13_Missing | P11 R06.13 Missing | 缺失碼與零 |
| R06.14 | rawdata | TestP11_R06_14_Arrival | P11 R06.14 Arrival | 增月保留基線 |
| R06.16 | rawdata | TestP11_R06_16_Exit | P11 R06.16 Exit | 活躍分母與退出假設 |
| R06.17 | rawdata | TestP11_R06_17_Captures | P11 R06.17 Captures | 三次兩版一現況 |
| R07.01 | rawdata | TestP11_R07_01_Span | P11 R07.01 Span | 上下文定位 |
| R07.02 | rawdata | TestP11_R07_02_Issue | P11 R07.02 Issue | 同句分題狀態 |
| R07.04/lexical | ruleset | TestP11_R07_04_lexical_Similar | P11 R07.04/lexical Similar | 字面與模板對照 |
| R07.04/assistant-fixture | ruleset | TestP11_R07_04_assistant_fixture_Suggested | P11 R07.04/assistant-fixture Suggested | 類別與原句證據 |
| R07.05 | coding | TestP11_R07_05_First | P11 R07.05 First | 首批來源與抽法 |
| R07.06 | coding | TestP11_R07_06_Seen | P11 R07.06 Seen | 先判後看與已見 |
| R07.07 | coding | TestP11_R07_07_Progress | P11 R07.07 Progress | 換組斷電續判 |
| R07.08 | coding | TestP11_R07_08_Disagreements | P11 R07.08 Disagreements | 同判異因 |
| R07.09 | ruleset | TestP11_R07_09_Preview | P11 R07.09 Preview | 只採兩項 |
| R07.11 | ruleset | TestP11_R07_11_Swap | P11 R07.11 Swap | 同數換項 |
| R07.12 | ruleset | TestP11_R07_12_Queues | P11 R07.12 Queues | 八去向互斥 |
| R07.13 | ruleset | TestP11_R07_13_Wilson | P11 R07.13 Wilson | 兩種合併分母升降 |
| R07.14 | ruleset | TestP11_R07_14_Script | P11 R07.14 Script | 手改優先與差項 |
| R07.16 | ruleset | TestP11_R07_16_Withdraw | P11 R07.16 Withdraw | 撤回後禁止寫入 |
| R07.17 | rawdata | TestP11_R07_17_Template | P11 R07.17 Template | 模板個人分段 |
| R07.18 | ruleset | TestP11_R07_18_Return | P11 R07.18 Return | 僅退回一項 |
| R08.01 | coding | TestP11_R08_01_Definition | P11 R08.01 Definition | 行為非抱怨 |
| R08.02 | coding | TestP11_R08_02_Quote | P11 R08.02 Quote | 轉發者與說話人 |
| R08.05 | coding | TestP11_R08_05_Labels | P11 R08.05 Labels | 多標次數與去重 |
| R08.06 | coding | TestP11_R08_06_Seal | P11 R08.06 Seal | 雙向隔離 |
| R08.07 | measure | TestP11_R08_07_Errors | P11 R08.07 Errors | 首判與漏收代價 |
| R08.08 | measure | TestP11_R08_08_Score | P11 R08.08 Score | 權重與等號 |
| R08.09 | coding | TestP11_R08_09_Language | P11 R08.09 Language | 原文與適用期 |
| R08.11 | measure | TestP11_R08_11_Bounds | P11 R08.11 Bounds | 依據及反轉 |
| R08.12 | measure | TestP11_R08_12_Rolling | P11 R08.12 Rolling | 七日缺一日 |
| R08.13 | measure | TestP11_R08_13_Upgrade | P11 R08.13 Upgrade | 選擇升級兩項 |
| R08.15 | measure | TestP11_R08_15_Leak | P11 R08.15 Leak | 三時點與屏蔽 |
| R08.16 | measure | TestP11_R08_16_Threshold | P11 R08.16 Threshold | 十變九 |
| T02 | measure | TestP11_T02_Cross | P11 T02 Cross | 身份定義四格及缺口 |
| T03 | measure | TestP11_T03_Cases | P11 T03 Cases | 四組界限 |
| V179 | ruleset | TestP11_V179_Draft | P11 V179 Draft | 新批不套用 |
| V193 | coding | TestP11_V193_Confidence | P11 V193 Confidence | 高信心衝突分組 |
| Q112 | ruleset | TestP11_Q112_Discriminating | — | 區分案例 |
| Q252 | coding | TestP11_Q252_Stratified | — | 分層及隨機 |
