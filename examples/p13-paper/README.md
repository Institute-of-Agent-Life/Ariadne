# P13 合成論文與證據

全目錄均為合成資料。北、南兩項研究與作者、意見、撤權及鎖事件都只用於離線驗證。正式驗收狀態見 `acceptance/p13.json`。

## 驗證入口

在倉庫根執行。測試使用本機 Go、Python 標準庫、R 基礎套件和系統終端。每次實跑都在獨立暫存區建置本次原始碼的 ariadne，不讀外層同名執行檔。

```sh
export TMPDIR="$(mktemp -d)"
export GOTOOLCHAIN=local GOPROXY=off GIT_OPTIONAL_LOCKS=0 TEST_TELEMETRY_DIR="$(mktemp -d)"
d=examples/p13-paper
python3 -I "$d/generate.py"
python3 -I "$d/check.py"
for t in "$d"/test_*.py; do python3 -I "$t" -v || exit 1; done
python3 -I "$d/acceptance/check.py"
```

| 驗證 | 條目 | 檔案與計算 | 正反對照測試 |
|---|---|---|---|
| A 現在可執行 | §9 產生 | generate.py 先檢查兩份 CSV，再一次建立待寫內容。固定 ZIP 時間與儲存方式 | Paper.test_regenerate 比較檔案集合與位元組，輸入無效時不寫檔 |
| A | §9 換輸入 | live.py、estimate.py 對 old、new 分別以 baseline digest 確認清單、run、compare。逐筆重算三表、截距與標準誤 | Paper.test_live 驗證回執及 reproduced |
| A | §9 上下游 | 另跑一次新上游，封存 out/unit.csv 變為下游 input.csv。比對兩個 run_id、輸出清單、檔案及實際輸入，分數換算為百分數 | Paper.test_live 另跑使用舊輸出的下游並拒絕連結，再核對原鏈 |
| A | §9 第一步失敗 | estimate.py 的 fail 模式預期退出 1，estimate 階段失敗，stderr 含 synthetic estimate stopped before membership，run.json 為 failed | Paper.test_live 不執行其下游 |
| A | §0.15 同提案 | live.py 私有複製 P07 合成基準及核對入口。dedupe 從 text 變 all，走提案、預覽與兩個一次性授權。只對基準做 compare | Paper.test_live 核對兩份 branch run 綁定及產物，派生清單直接 run 應退出 2 |
| A | §9 三格式 | revision.read_docs 讀 Markdown、LaTeX 和 DOCX 的段落、文字節點及腳註。𠮷佔一個碼位 | Census.test_inputs、Paper.test_text |
| A | 輸入與答案普查 | test_census.py 按檔與位置計數。contrasts.py 依賴順序更新子檔、運行與引用的摘要。分開記結構、前提、語義與結果差異 | Census.test_inputs、test_answers、test_premises、test_alternatives |
| B 核對器固定預期 | §9、§0.15、§0A.17 | 下表逐項列輸入對照。§0A 優先，之後為 §0、§1 至 §7 | Design 各方法直接核對改動後的推導。Mutation.test_kill 在暫存副本植入推導錯誤，答案檔保持原樣 |
| C 驗收清單 | 全表 | acceptance/check.py 固定 scope 與 fixtures 的摘要。中間階段先驗結構，啟用後驗證當次執行證據 | Acceptance.test_scope、test_results、test_collection |

## 輸入與輸出

- `old.csv`、`new.csv` 是僅有的外部生成輸入。unit 唯一，numerator、denominator、undetermined 是十進位非負整數，score 是精確比例，measurement 如 reply@2。新表增加 lake。每個單位以一個彙總成員進入三表。估計採等權平均與樣本標準差除以樣本量平方根。實跑的參考、報告、stdout 分開核對。估計與標準誤絕對容差為 1e-12，基準清單容差為 1e-9。整數不接受布林或浮點。
- `old/`、`new/` 的 measurement.json 是旁附檔，study、measurement、csv_sha256 綁定版本與 CSV。version.json 是測量本體。Ref 的 study 含 id 與 synthetic，kind、id、version、sha256 指定版本位元組。dataset 的 units 對應 labels 的分子。definition.label、ruleset.steps 與 coding.layers 引用 fast。identity.unit、window.month、denominator 的 unit/filter/threshold、undetermined_policy 的 kind/constraints、score 的 direction/weights/aggregate/missing 固定合成口徑。
- `old/receipt.json`、`new/receipt.json` 的 run 取各自標籤產物的摘要前綴，outputs 列出 labels.json 完整摘要。這是離線編碼回執。真實命令的運行身份、輸入、授權與派生綁定由 live.py 從本次封存讀取。
- `records.py` 提供嚴格 CSV、JSON、十進位、Ref、ResultLoc 與 seq 讀取。落盤物件用原始位元組，內嵌內容用 UTF-8、鍵排序、無空白 JSON。score 先按完整詞元解析，再依分子與分母用精確分數比對。相同 seq 只允許內容相同的重放。
- `schema.py` 是巢狀結構與型別表。`premises.py` 另列合成前提。check.py 依序讀結構、驗前提、由 impact.py、revision.py、claims.py 重算，再逐欄核對 generate.py 產生的 expected.json。成稿、墓碑、結清鍵、影響路徑、剩餘來源與定位結論保留必要文字或身份。
- `graph.json` 的 nodes 是固定引用表，uses 以來源與使用者索引 ref、consumer、record 和 map，null 表示未知映射。effects、grants、reading 依次提供效力、分叉資格與閱讀事件。outputs、input 存兩個產生者與輸入的原始文字。撤回路徑由各使用紀錄反查。races 各自記錄 seq、intent、op，分開內部稿件、撤權、讀取與交付的時點。
- 同檔的 files、replace、replacements、forbidden 指定原角色、舊新摘要與來源，pending 指向前置步驟的輸出。preview 記三表、輸入摘要與 term。plan.receipts 另存各嘗試的 run、job、proposal、authorization、content_sha256、run_sha256、inputs、outputs、tables、term、n、estimate。plan.grants 一次限一筆。plan.events 重播自有授權選定與改選，switch 測換用另一來源，retry 測失敗後重試。A1 與 A2 同輸出，A3 的 unit 同值異字節。僅數值欄依精確值比，傳播依輸出位元組比。
- `comparison-0.001.json`、`comparison-0.0001.json` 各有 request 與 output。運行組相同，estimate_abs 與 se_abs 不同。cells 是列表，A 至 C 按回執核對，D 是 not_estimable。steps 記相鄰格差異與區間狀態。沒有估計的欄位保留 null。比較身份取整份檔案摘要。
- `changes.json` 的 scripts 為語言與前後文字。圖的 data 指向 `plot.csv` 及其摘要，group 為 a 或 b，score 為十進位。plot_inputs 記前後組別，edits 每次變更 spec、script 或 style 之一。citation 依次為來源、文字、頁次。
- `paper.md`、`paper.tex`、`paper.docx` 各自解析腳註位置與文字。`paper.json` 的 plans 記舊句、新句及配對索引，paragraphs、destinations、chapters、handwritten、margin、counter 標記段落和句子。incoming 帶 line、id、version、ancestor、first、table、estimate。兩個入口 writes 以 base_version 競爭同一主線。fragments 的 span 與 chapter 決定跨章移動。所有範圍採從零起算的半開 Unicode 碼位。
- 同檔的 actor 在 roles 登記。decisions 每筆含 seq、op、prev、base、item、item_version、新舊文字摘要及 spans。每段指明 span、action、text、settles。keys 按變化、句子、斷言、證據版本組合。candidates 改版後既決文字仍取日誌。caption、new_caption 和 revisit_on 控制是否再提示。card.supply 只記補件。
- `evidence.json` 的 sentence、assertions、four、three 保存原文、碼位、措辭和逐項 evidence。每份證據帶 ref、relation、primary、reviewed、scope、level、outcome_type。cases 以 sources 登記的身份組合對照。invalid 逐次剔除一份，remaining 列前後狀態和其餘支持，narrow 列收窄位置。works 記同源關係，mixed 指明欄位所用運行。mentions 帶 document、sentence、span、text 和 result，未綁者用 null。history、captions、revision、chain 記不同版本的措辭、估計和追溯路徑。
- `numbers.json` 以 from_unit、to_unit 定位測量列。forms 與 rounding 逐處綁句、範圍和結果，digits 為捨入位數，cell 定位比較格。分母為零與缺值格另驗。
- `review.json` 的 versions、dates、available、locked 供完整語義與 UTC 時序判斷。reviewers 分開 option、estimand、check。planned_checks 的 expects 指向已登記的提案或 rerun，binding 指明步驟及代次。events 重播 merge、choose。declared 的自述須與 trusted 對照。free 按段核對 confirmed。rights 以 registry、sources、uses、states、levels 逐來源解析限制。fields 對照 redact，export 區分審閱與提交內容。
- `test_census.py` 的標準改值普查以 ALLOW 登記例外，現為空。另一次停用前提的替代值檢查以現有引用、其他列舉與合法組合做對照。結構不符與引用失敗另計。未改變結論的完整路徑和理由見 [unaffected.py](unaffected.py)，多出或少掉一項都失敗。答案逐葉改動獨立計數。
- `acceptance/scope.json` 每列有 scope、required_kinds、tests。測試使用 id、type、kind、package 或 file、class（Python）、name 及 assertion。p13.json 以 final、items 記錄範圍、synthetic 狀態與 evidence 測試 id。真稿證據在 real/ 下，需檔名與 sha256。fixtures.json 固定本階段必跑的 file、class、name，CI 以實際 python.json 核對。正式 --results 另讀 go.json、vitest.json、playwright.json。合成報告只在測試暫存目錄使用。

## 待整合者確認

本目錄的劇本使用局部角色、序號、步驟代號及欄位投影。真實運行、提案、授權與派生身份在臨時工作區建立。核心接入時須將劇本代號解析到當次固定引用。合成比較格與缺口、替換提案、步驟、權限及鎖的事件均為 B。尚未驗證實際的並行寫入、撤權競態、重啟、跨階段介面或真稿。DOCX 只驗此最小子集，未回寫原版式。前階段終版檢查採 P10、P11、P12 列入 FINAL_PHASES。下表核心及端到端身份供整合者核准，均待實作。

## 逐項身份與斷言

下表的 **B** 欄從原共用的 Paper.test_counterexamples 改為 `examples/p13-paper/test_design.py` 中 Design 類別的具名方法。每行列出單獨的輸入對照與核對結果。最後兩欄屬 **C**。核心套件前綴為 `github.com/Institute-of-Agent-Life/Ariadne/internal/`，端到端檔案為 `desktop/e2e/p13.spec.ts`。破折號表示沒有該類要求。

| B 預期鍵 | 劇本來源 | 核對入口與優先段落 |
|---|---|---|
| impact、T08、rerun、preview、races | graph.json、old/、new/、兩份 CSV | impact.trace、reading、fold、check_pair、verify_receipt、race，§0A.1–4、9、14 |
| scripts、figures、page | changes.json | impact.classify、figure，§0A.5、§1 |
| align、incoming、V287、render、decisions、Q7779、Q7781、card | paper.json、三格式 | revision.align、render、decide、check.manuscript，§0A.6–8、16 |
| V285、V288、states、literature、narrow、Q7573、Q7579、Q7874、Q7881 | evidence.json、paper.json | claims.claims、state、components，§0A.11、§0.11 |
| numbers | numbers.json、new.csv | claims.numbers、compare_cell，§0A.10 |
| history、review、export | review.json | claims.history、review、expand，§0A.12、13、15 |

| 子項 | 預期鍵或範圍 | 對應斷言 | B 方法 | 變動與預期 | core 套件與測試 | e2e 測試 |
|---|---|---|---|---|---|---|
| R16.01 | incoming | 跨研究共用歸屬鎖 | `test_two_writers` | 省略重試 → 200/v2、409/v2，無 v3 | manuscript · TestP13_R16_01 | P13 R16.01 |
| R16.02 | impact | 調節與主體分開傳播 | `test_moderator` | 改主體關係 → 三句待核，調節兩句保留 | impact · TestP13_R16_02 | P13 R16.02 |
| R16.03 | T08 | 七處只接受結果句 | `test_accept_result` | 結果改議而未決 → 結果與摘要均 conflict，其他段落保持 | impact · TestP13_R16_03 | P13 R16.03 |
| R16.04 | V288 | 斷言各有缺口 | `test_three` | 移除反證 → 第三項 missing | manuscript · TestP13_R16_04 | P13 R16.04 |
| R16.05 | numbers | 逐處檢查單位和捨入 | `test_rounding` | 第二處改成 0.22 → 只列 0、2 | manuscript · TestP13_R16_05 | P13 R16.05 |
| R16.06 | V287 | 移位後拆段與腳註 | `test_footnote` | 腳註跟隨原句 → detached 為否 | manuscript · TestP13_R16_06 | P13 R16.06 |
| R16.07 | decisions | 前半撤回後半保留 | `test_half_kept` | 重播至撤回前半 → 留下「結果段已核對」 | manuscript · TestP13_R16_07 | P13 R16.07 |
| R16.08 | narrow | 復核精確收窄範圍 | `test_narrow` | 單獨失效 b → 只列缺證和子群兩個範圍 | manuscript · TestP13_R16_08 | P13 R16.08 |
| R16.09 | history | 首次組合與事後恢復 | `test_restored` | 結果延至 1 月 5 日 → 末版 confirmatory | manuscript · TestP13_R16_09 | P13 R16.09 |
| R16.10 | review | 核查回覆由可信運行推導 | `test_untested_reply` | 移除已確認說明 → 仍標自述失實，回覆尚未執行 | manuscript · TestP13_R16_10 | P13 R16.10 |
| R16.11 | incoming | 來稿數字與表號分開 | `test_incoming_number` | 復原左稿數字 → 只留表號差異 | manuscript · TestP13_R16_11 | P13 R16.11 |
| R16.12 | export | 外發與核對包分流 | `test_redact` | 漏 path → redact:path | manuscript · TestP13_R16_12 | P13 R16.12 |
| R16.13 | review | 互斥估計目標並存 | `test_same_estimand` | 統一估計目標 → 1 個方案 | manuscript · TestP13_R16_13 | P13 R16.13 |
| R03.13 | scripts | 註釋和入樣分類 | `test_py_note` | 附註同時改值 → value | impact · TestP13_R03_13 | P13 R03.13 |
| R18.07 | card | 補件不補造係數 | `test_supply` | 補 code → provided，係數仍未核 | manuscript · TestP13_R18_07 | P13 R18.07 |
| T08/rule-in-two-studies | T08 | 七處跨兩研究 | `test_two_studies` | 移除南方運行至講稿的邊 → talk 進 gap | impact · TestP13_T08_rule_in_two_studies | P13 T08/rule-in-two-studies |
| T08/stop-and-fork | T08 | 撤回後僅授權研究分叉 | `test_fork_rights` | 授權南方 → 兩研究可分叉 | impact · TestP13_T08_stop_and_fork | P13 T08/stop-and-fork |
| T08/accept-one-result-sentence | T08 | 結果句單獨採納 | `test_accept_result` | 結果改議而未決 → 結果與摘要均 conflict，其他段落保持 | impact · TestP13_T08_accept_one_result_sentence | P13 T08/accept-one-result-sentence |
| T08/single-pane-and-back | T08 | 雙欄返回結果位置 | `test_return_anchor` | 返回不存在的句子 → 拒絕 reading.sentence | impact · TestP13_T08_single_pane_and_back | P13 T08/single-pane-and-back |
| T08/states-kept | T08 | 已採納矛盾無關狀態並存 | `test_return_state` | 回到不同狀態 → 拒絕 reading.state | impact · TestP13_T08_states_kept | P13 T08/states-kept |
| V285 | V285 | 七處轉述和低信心命中 | `test_eighth_mention` | 加第八筆 → 拒絕 mentions.7 | manuscript · TestP13_V285 | P13 V285 |
| V287 | V287 | 三段移動保留原句 | `test_moved_only` | 來稿改寫 → 保留手寫文字，拆三段 | manuscript · TestP13_V287 | P13 V287 |
| V288 | V288 | 實際錄用詞界 | `test_measurement_change` | 僅第二斷言改測行為 → 清除該越界，其他組不變 | manuscript · TestP13_V288 | P13 V288 |
| Q1172 | V285 | 錨點與補撈分開 | `test_direction_bound` | 掛上第一句 → 七處已綁，解除暫停 | manuscript · TestP13_Q1172 | — |
| Q1192 | align | 先按論點後按位置 | `test_translation_anchor` | 撤去跨語錨點 → 不自動配對 | manuscript · TestP13_Q1192 | — |
| Q1202 | V288 | 四斷言獨立核查 | `test_direction_only` | 去掉方向證據 → 第一項 missing | manuscript · TestP13_Q1202 | — |
| Q7572 | V285 | 方向詞使候選暫停 | `test_direction_word` | 將方向詞改為降低 → 沒有命中 | manuscript · TestP13_Q7572 | P13 Q7572 |
| Q7573 | V285、Q7573 | 兩處圖說版本不同 | `test_caption_versions` | 改引同版本 → 一版足夠 | manuscript · TestP13_Q7573 | P13 Q7573 |
| Q7574 | V285 | 強因果詞局部標記 | `test_causal` | 以伴隨替代強動詞 → 清除因果標記 | manuscript · TestP13_Q7574 | P13 Q7574 |
| Q7575 | numbers | 百分點與相對增幅 | `test_relative` | 第二處改相對增加 1% → 僅第一處正確 | manuscript · TestP13_Q7575 | P13 Q7575 |
| Q7577 | V285 | 只換標準誤 | `test_se_only` | 同時改係數 → 清除單改標準誤標記 | manuscript · TestP13_Q7577 | P13 Q7577 |
| Q7578 | V285 | 全樣本轉述需重查 | `test_scope` | 改為本組適用 → 清除全樣本提示 | manuscript · TestP13_Q7578 | P13 Q7578 |
| Q7579 | V285、Q7579 | 引言到新估計與樣本最短鏈 | `test_chain` | 加入較短依賴 → intro 直達 sample | manuscript · TestP13_Q7579 | P13 Q7579 |
| Q7580 | V285 | 中英別名指向不同構念 | `test_alias` | 對齊構念 → 清除衝突 | manuscript · TestP13_Q7580 | P13 Q7580 |
| Q7581 | V285 | 未掛錨截圖列為未檢索 | `test_screenshot` | 掛錨 → 未檢索清單為空 | manuscript · TestP13_Q7581 | P13 Q7581 |
| Q7772 | align | 分拆跨章且手寫不變 | `test_cross_chapter` | 片段目的章相同 → 非跨章 | manuscript · TestP13_Q7772 | P13 Q7772 |
| Q7773 | incoming | 同祖先首句雙改 | `test_first_sentence` | 合併首句用詞 → 清除衝突 | manuscript · TestP13_Q7773 | P13 Q7773 |
| Q7774 | align | 跨語錨點仍可對齊 | `test_translation_anchor` | 撤去跨語錨點 → 不自動配對 | manuscript · TestP13_Q7774 | P13 Q7774 |
| Q7775 | V287 | 上一節指代移位 | `test_shift` | 還原章序 → 取消指代漂移 | manuscript · TestP13_Q7775 | P13 Q7775 |
| Q7776 | V287 | 腳註與論斷分離 | `test_footnote` | 腳註跟隨原句 → detached 為否 | manuscript · TestP13_Q7776 | P13 Q7776 |
| Q7777 | align | 一個否定詞改變語義 | `test_negation` | 還原否定詞 → 繼承決定 | manuscript · TestP13_Q7777 | P13 Q7777 |
| Q7778 | decisions | 半采半撤逐項重核 | `test_after_half` | 後半改拒絕 → 保留原文，無半撤重核 | manuscript · TestP13_Q7778 | P13 Q7778 |
| Q7779 | literature、Q7779 | 跨頁圖只在圖說變更再提示 | `test_new_caption` | 圖註維持原值 → 不提醒 | manuscript · TestP13_Q7779 | P13 Q7779 |
| Q7780 | V287 | 反證墓碑及結論凍結 | `test_counter_restored` | 補回反證 → 解凍 | manuscript · TestP13_Q7780 | P13 Q7780 |
| Q7781 | V287、Q7781 | 手批隨舊錨點移動 | `test_margin` | 更改手批來源 → 映至句 2 | manuscript · TestP13_Q7781 | P13 Q7781 |
| Q7872 | V288 | 方向支持不延伸到中介 | `test_only_mechanism` | 給中介補證 → 第三項 supported | manuscript · TestP13_Q7872 | P13 Q7872 |
| Q7873 | literature | 連通三文算一份 | `test_independent_sources` | 斷開共用資料邊 → 兩份獨立來源 | manuscript · TestP13_Q7873 | P13 Q7873 |
| Q7874 | V288、Q7874 | 意願誤作行為的版本差異 | `test_outcome_revised` | 舊稿也寫意願 → 兩版均無越界 | manuscript · TestP13_Q7874 | P13 Q7874 |
| Q7875 | literature | 兩處預印本引用 | `test_preprint` | 移除預印本關係 → 0 處沿用 | manuscript · TestP13_Q7875 | P13 Q7875 |
| Q7876 | literature | 子群相符與全樣本衝突 | `test_subgroup` | 改部分支持範圍 → west | manuscript · TestP13_Q7876 | P13 Q7876 |
| Q7877 | literature | 團隊至個人層級越界 | `test_level` | 改測團隊 → 第一項 out_of_scope | manuscript · TestP13_Q7877 | P13 Q7877 |
| Q7878 | states | 二手證據仍待核 | `test_secondary` | 換為已核一手 → supported | manuscript · TestP13_Q7878 | P13 Q7878 |
| Q7879 | literature | 模型不同凍結 | `test_mixed` | 係數改用同一運行 → 解凍 | manuscript · TestP13_Q7879 | P13 Q7879 |
| Q7880 | states | 補充反證導致衝突 | `test_supplement` | 刪除補充反證 → supported | manuscript · TestP13_Q7880 | P13 Q7880 |
| Q7881 | V285、Q7881 | 僅標過強動詞 | `test_verb` | 改成相關 → 取消越界，仍保護手寫 | manuscript · TestP13_Q7881 | P13 Q7881 |
| C15/preview-ok-member-added | preview | 入樣增加仍核驗 | `test_member_added` | 省略 lake → 拒絕 preview.tables | impact · TestP13_C15_preview_ok_member_added | P13 C15/preview-ok-member-added |
| C15/csv-only-sidecar-kept | rerun | 缺旁附檔拒絕 | `test_pair` | 單換 CSV → pair_required | impact · TestP13_C15_csv_only_sidecar_kept | P13 C15/csv-only-sidecar-kept |
| C15/levers-as-support-role | rerun | 控制檔不可換 | `test_support` | 替換控制檔 → out_of_scope | impact · TestP13_C15_levers_as_support_role | — |
| C15/rerun-without-declared-source | rerun | 缺來源須先設定 | `test_no_declaration` | 移除來源宣告 → needs_setup | impact · TestP13_C15_rerun_without_declared_source | P13 C15/rerun-without-declared-source |
| C15/one-proposal-two-trusted-runs | rerun | 授權唯一選定 | `test_owner` | 切換本步授權 → 先選 A2 | impact · TestP13_C15_one_proposal_two_trusted_runs | — |
| C15/one-element-two-parts | impact | 依映射傳播 | `test_moderator` | 改主體關係 → 三句待核，調節兩句保留 | impact · TestP13_C15_one_element_two_parts | P13 C15/one-element-two-parts |
| C15/two-runs-same-bytes | impact | 多重產生者待確認 | `test_same_bytes` | 改一份位元組 → possible 變 certain | impact · TestP13_C15_two_runs_same_bytes | P13 C15/two-runs-same-bytes |
| C15/figure-title-only | figures | 標題變更未決 | `test_figure_title` | 改為只改字體 → undecided 變 cosmetic | impact · TestP13_C15_figure_title_only | P13 C15/figure-title-only |
| C15/figure-unit-only | figures | 單位為數值變化 | `test_figure_unit` | 改為只改字體 → value 變 cosmetic | impact · TestP13_C15_figure_unit_only | P13 C15/figure-unit-only |
| C15/figure-font-only | figures | 字體為版式 | `test_figure_font` | 改為只改單位 → cosmetic 變 value | impact · TestP13_C15_figure_font_only | P13 C15/figure-font-only |
| C15/incoming-move-and-edit | align | 來稿移位與改寫分開 | `test_moved_only` | 來稿改寫 → 保留手寫文字，拆三段 | manuscript · TestP13_C15_incoming_move_and_edit | P13 C15/incoming-move-and-edit |
| C15/split-across-chapters | align | 跨章仍配對 | `test_cross_chapter` | 片段目的章相同 → 非跨章 | manuscript · TestP13_C15_split_across_chapters | P13 C15/split-across-chapters |
| C15/only-counterevidence-deleted | V287 | 刪除唯一反證留下舊文 | `test_counter_restored` | 補回反證 → 解凍 | manuscript · TestP13_C15_only_counterevidence_deleted | P13 C15/only-counterevidence-deleted |
| C15/two-items-overlap | render | 不同替換交疊衝突 | `test_distinct_overlap` | 重疊異文改相鄰 → 無衝突 | manuscript · TestP13_C15_two_items_overlap | P13 C15/two-items-overlap |
| C15/withdrawn-twice-one-settled | decisions | 第二次變化仍未結 | `test_withdraw_twice` | 改結清第三鍵 → 前兩鍵仍開啟 | manuscript · TestP13_C15_withdrawn_twice_one_settled | P13 C15/withdrawn-twice-one-settled |
| C15/revoke-between-check-and-rename | races | 改名前撤權拒發 | `test_revoke_after_rename` | 把撤權延至改名解鎖後 → 可見 | impact · TestP13_C15_revoke_between_check_and_rename | — |
| C15/revoke-after-committed-recover | races | 恢復僅補內部紀錄 | `test_internal_recovery` | 移除補發布 → 拒絕 recover | impact · TestP13_C15_revoke_after_committed_recover | — |
| C15/secondhand-plus-partial-firsthand | states | 一手部分優先 | `test_secondary_partial` | 去掉一手部分支持 → pending | manuscript · TestP13_C15_secondhand_plus_partial_firsthand | P13 C15/secondhand-plus-partial-firsthand |
| C15/all-unchecked-unrelated | states | 無關不計支持 | `test_irrelevant` | 改成未核支持 → pending | manuscript · TestP13_C15_all_unchecked_unrelated | P13 C15/all-unchecked-unrelated |
| C15/post-hoc-under-old-id | history | 沿用編號仍為探索 | `test_posthoc` | 結果提早至第一版 → exploratory | manuscript · TestP13_C15_post_hoc_under_old_id | P13 C15/post-hoc-under-old-id |
| C15/choose-before-shared-check-done | review | 共用核查阻止選定 | `test_shared_pending` | 合併後尚未執行 → shared_checks_pending | manuscript · TestP13_C15_choose_before_shared_check_done | P13 C15/choose-before-shared-check-done |
| C15/free-text-claims-done | review | 未確認自由文字不匯出 | `test_untested_reply` | 移除已確認說明 → 仍標自述失實，回覆尚未執行 | manuscript · TestP13_C15_free_text_claims_done | P13 C15/free-text-claims-done |
| C15/withdrawal-found-without-registration | impact | 不需人手登記 | `test_withdrawal` | 刪去撤回事件 → 無待復核 | impact · TestP13_C15_withdrawal_found_without_registration | P13 C15/withdrawal-found-without-registration |
| C17/preview-ok-estimate-changes | preview | 預覽不承諾估計 | `test_estimate_only` | 只改估計 → verified | impact · TestP13_C17_preview_ok_estimate_changes | P13 C17/preview-ok-estimate-changes |
| C17/one-of-two-upstream-outputs | rerun | 僅重做一側 | `test_replace_one_path` | 換來源為 A3 → B、D 換代 | impact · TestP13_C17_one_of_two_upstream_outputs | P13 C17/one-of-two-upstream-outputs |
| C17/reselect-a2-redo-downstream | rerun | 所有後代新代次 | `test_reselect` | 刪除改選 → 無舊代失效，對照 B、C、D 換代 | impact · TestP13_C17_reselect_a2_redo_downstream | P13 C17/reselect-a2-redo-downstream |
| C17/ruleset-withdrawal-reaches-figure | impact | 規則經運行到圖 | `test_figure_path` | 拆除運行至圖 → 圖、摘要、討論消失，表保留 | impact · TestP13_C17_ruleset_withdrawal_reaches_figure | P13 C17/ruleset-withdrawal-reaches-figure |
| C17/plot-script-drops-group | figures | 腳本篩點未決 | `test_group_filter` | 改回不篩點 → 拒絕 filter 與實際輸入不符 | impact · TestP13_C17_plot_script_drops_group | P13 C17/plot-script-drops-group |
| C17/two-incoming-same-base | incoming | 兩份來稿不改主線 | `test_ancestor` | 改祖先版本 → 拒絕 incoming.0.ancestor | manuscript · TestP13_C17_two_incoming_same_base | P13 C17/two-incoming-same-base |
| C17/split-85-15-moved-apart | align | 長短片段各歸原位 | `test_split_ratio` | 對調新片段 → 原範圍各映至 0、2 | manuscript · TestP13_C17_split_85_15_moved_apart | P13 C17/split-85-15-moved-apart |
| C17/one-of-two-assertions-accepted | decisions | 結清僅限明列鍵 | `test_settled_once` | 清空首筆結清鍵 → 三鍵仍開啟 | manuscript · TestP13_C17_one_of_two_assertions_accepted | P13 C17/one-of-two-assertions-accepted |
| C17/overlap-same-text | render | 同文字異範圍仍衝突 | `test_overlap` | 改成相鄰同文 → 允許成稿 | manuscript · TestP13_C17_overlap_same_text | P13 C17/overlap-same-text |
| C17/reverse-lookup-under-lock | races | 持鎖反查只見已發布 | `test_snapshot_under_lock` | 刪除快照 → 拒絕 snapshot | impact · TestP13_C17_reverse_lookup_under_lock | — |
| C17/revoke-committed-vs-export | races | 撤權交錯不補外發 | `test_revoke_recovery` | 刪除撤權恢復 → 拒絕 recover | impact · TestP13_C17_revoke_committed_vs_export | — |
| C17/cite-not-estimable-cell | numbers | 無法估計不取數 | `test_not_estimable` | 缺口格填入數值 → 仍為 no_value | manuscript · TestP13_C17_cite_not_estimable_cell | P13 C17/cite-not-estimable-cell |
| C17/unbound-direction-word | V285 | 方向待綁定 | `test_direction_word` | 將方向詞改為降低 → 沒有命中 | manuscript · TestP13_C17_unbound_direction_word | P13 C17/unbound-direction-word |
| C17/new-meaning-combination | history | 完整組合首次時間 | `test_combination` | 改成上一版組合 → 取消事後標記 | manuscript · TestP13_C17_new_meaning_combination | P13 C17/new-meaning-combination |
| C17/same-check-proposal-and-step | review | 同目標須合併確認 | `test_unmerged` | 加可信運行，未合併 → done 仍不能選 | manuscript · TestP13_C17_same_check_proposal_and_step | P13 C17/same-check-proposal-and-step |
| C17/numbers-in-free-text | review | 含數字段落須確認 | `test_free_number` | 自由段填 0.21 → unconfirmed | manuscript · TestP13_C17_numbers_in_free_text | P13 C17/numbers-in-free-text |
| C17/none-level-source-study | export | 跨研究取最嚴級別 | `test_none` | 解除可見性限制 → none:south 仍攔截 | manuscript · TestP13_C17_none_level_source_study | P13 C17/none-level-source-study |
| C17/abandon-then-render | render | 放棄後排除衝突 | `test_abandoned` | 重新開啟另一修訂 → text_conflict | manuscript · TestP13_C17_abandon_then_render | P13 C17/abandon-then-render |
| Q7576 | deferred | 腳註文句 | — | — | — | — |
| Q7774/wording | deferred | 意譯文句 | — | — | — | — |
| Q7873/wording | deferred | 同源文句 | — | — | — | — |
| real-paper | real_pending | 研究者稿件審稿答覆 | — | — | — | — |

## 修正與可重放範圍

下表列出相對 `ef2ee2a` 的變動。未提及的答案鍵保持原值。每項的變體與判斷見上表。

| 項 | 原先 | 現在 | 依據與代表測試 |
|---|---|---|---|
| F1 | 反例改答案 | 直接改輸入，另在暫存副本改推導。輸入普查分開結構、推導與固定前提 | §9，test_kill、test_inputs |
| F2 | 使用者可達集合 | impact 增加 gap、withdraw_paths、parts、certainty。閱讀日誌比對切換前後狀態 | §0A.4、14，test_missing_coding、test_return_state |
| F3 | 直接給定 selected 與 changes | rerun 分成 initial、replacement、reselect，逐代記狀態、失效與重授權。預覽與回執分存 | §0A.1–3，test_reselect、test_replace_one_path、test_retry |
| F4 | 編碼共用代號，按容差計數，決定用陣列 | 兩份編碼回執、兩份比較物件、固定祖先與事件。比較格由列表解析 | §0A.6、10，test_coding_run、test_comparison_pair、test_other_identity |
| F5 | 重排後取摘要，部分產物用寬鬆數值解析 | 原檔取摘要，核對完整數字、比例、重複鍵、欄寬與型別 | §0.2，test_compact、test_exact_ratio、test_report_duplicate |
| F6 | 腳註在反證句，後半拒絕，拆分沒有目的章 | 三格式腳註都在「上一節」句，後半接受後撤回前半。decisions 記重核，render 補跨章、候選差異，incoming.writes 列成功、衝突和重試 | §0A.6–8，test_mark_moved、test_after_half、test_two_writers |
| F7 | 以整句詞彙判越界，只列收窄項 | 逐項綁定測量與範圍。states 補標記，remaining 逐項列失效前後與剩餘支持 | §0.11，test_measurement_change、test_secondary_swap、test_independent |
| F8 | 以目標字串決定共用，外發只看級別 | review.shared 由真改為假，增加 merge_pending、false_claim。export.reasons 列每項攔截原因 | §0A.13、15，test_unmerged、test_full_still_restricted |
| F9 | 單一提交與發布旗標 | races 分意圖，增加 before、wait、repeat，分開初查、鎖內重查、改名與可讀時點 | §0A.9，test_early_check_required、test_revoke_waits、test_double_recovery |
| F10 | 搜尋字面詞，繪圖未附分組資料 | 分詞並驗 Python 語法。plot.csv 的實際篩選結果列入 dropped | §0A.5，test_comment_eval、test_partial_hex_token、test_group_filter |
| F11 | 巢狀錯型可中斷推導 | 逐欄檢查，錯誤附檔名與位置 | §9，test_text_type、test_target_type |
| F12 | 孤立終態可通過 | 逐身份核對啟動、終態和套件完成 | test_missing_run、test_skipped_package、test_package_unfinished |
| I1 | 先報統計值 | 同一錯誤保留測試身份與 stats.unexpected | test_playwright_failure |
| I2 | 按選項文字計數，部分欄位只作前提 | 按 estimand 計數。角色、候選、圖註、斷言原句、脫敏與完成自述參與推導。移除重複的 manual_note 和未綁斷言的 moderated，手批用 margin，調節用 four | R16.13、Q7781、Q1202，test_same_estimand、test_same_wording、test_alternatives |

所有狀態、鎖與重播對照均屬合成預期。四類結果的整合核對及真稿證據另由整合者驗收。
