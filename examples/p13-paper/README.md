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
| A | 文字與語義普查 | test_census.py 每份輸入各自改值並依序更新 coding、version、measurement 引用。直接破壞摘要語法與外層摘要不符分開計算 | Census.test_inputs、test_answers、test_premises，ALLOW 為空 |
| B 核對器固定預期 | §9、§0.15、§0A.17 | 下表逐項指向預期鍵。§0A 優先，之後為 §0、§1 至 §7 | Paper.test_counterexamples 逐項錯改結論，另用 Paper.test_rules、test_text 檢查合法變體 |
| C 驗收清單 | 全表 | acceptance/check.py 固定 scope 與 fixtures 的摘要。中間階段先驗結構，啟用後驗證當次執行證據 | Acceptance.test_scope、test_results、test_collection |

## 輸入與輸出

- `old.csv`、`new.csv` 是僅有的外部生成輸入。unit 唯一，numerator、denominator、undetermined 是十進位非負整數，score 是精確比例，measurement 如 reply@2。新表增加 lake。每個單位以一個彙總成員進入三表。估計採等權平均與樣本標準差除以樣本量平方根。實跑的參考、報告、stdout 分開核對。估計與標準誤絕對容差為 1e-12，基準清單容差為 1e-9。整數不接受布林或浮點。
- `old/`、`new/` 的 measurement.json 是旁附檔，study、measurement、csv_sha256 綁定版本與 CSV。version.json 是測量本體。Ref 的 study 含 id 與 synthetic，kind、id、version、sha256 指定版本位元組。dataset 的 units 對應 labels 的分子。definition.label、ruleset.steps 與 coding.layers 引用 fast。identity.unit、window.month、denominator 的 unit/filter/threshold、undetermined_policy 的 kind/constraints、score 的 direction/weights/aggregate/missing 固定合成口徑。
- `graph.json` 的 uses 以來源索引使用者，值為部分映射，null 表示未知。effects 依 seq 折疊。locations、fork、actions、read、cursor 記位置、權限與閱讀路徑。files、replacements、pending、available、inputs 及 missing_path 指向替換檔與待解輸出。deps 以步驟索引上游與路徑，changes 的 all 表示改選，attempts 記失敗與重試。authorizations、selected 是測試代號。outputs 和 input 比對相同內容。tolerances 為兩個十進位文字。races 由左至右重播。
- `changes.json` 的 scripts 每列為語言、前文、後文。figure 分 data、spec、script、style，edits 每次只變動一處。citation 依次為來源、文字與頁次。
- `paper.md`、`paper.tex`、`paper.docx` 由同一段落與腳註產生。paper.json 的 plans 每筆為舊句、新句及人工配對索引。quotes、assertions 的 span 一律為從零起算的半開碼位範圍。incoming 固定 ancestor，first、table、estimate 為來稿值。paragraphs、destinations、chapters、margin、note_anchor、incoming_note、counter、handwritten 指向各段與句子。edits、cut、order 控制先改字、切開、移動、再合併。decisions 依序為項目、動作、範圍、替換文字和結清鍵，keys 依變化、句子、斷言、證據版本組成。roles 指定 actor 資格。card 的 supply 只表示補件。figure_pages、rejected、revisit_on 用來比對重提條件。
- `evidence.json` 的 sources 每列為關係、一手與否、已核與否、適用範圍。cases、groups、four、three 引用該表，invalid 逐次單獨失效。works 是文獻連線，mixed 按欄位指明運行。mentions 以 bound 索引已綁句，另用 variable、direction、aliases、sample、screenshots 補查。history 為估計與標準誤，captions、revision、chain 記版本、舊新用詞與證據鏈。
- `numbers.json` 的 from_unit、to_unit 引用測量列。forms 為四個句型，digits 與 rounding 對應三處顯示。locator 指到比較格，cell 只有狀態可用。分母為零另驗。
- `review.json` 的 versions 依次為關係、方向、範圍和調節。dates 與 available 用 UTC 秒。locked 是預先鎖定的完整含義。reviewers 的 option、estimand 和 target 分開，targets 把步驟和提案解析到同一代號。trusted 為可信結果，declared 是待挑戰的自述。free 與 confirmed 比對逐段文字摘要。rights 的 sources 遞迴展開，states 和 levels 分別控制回應與外發，export 和 redact 是交付清單及脫敏範圍。
- `premises.py` 手寫情境限定，固定值、列舉、引用、欄間關係與通用計算分離。check.py、impact.py、revision.py、claims.py 獨立計算。expected.json 只有生成器寫入，保留的原文字串與識別只用於成稿、墓碑、狀態鍵、影響路徑、剩餘證據和定位結論。比較不使用整份輸入回顯或來源摘要。
- `acceptance/scope.json` 每列有 scope、required_kinds、tests。測試使用 id、type、kind、package 或 file、class（Python）、name 及 assertion。p13.json 以 final、items 記錄範圍、synthetic 狀態與 evidence 測試 id。真稿證據在 real/ 下，需檔名與 sha256。fixtures.json 固定本階段必跑的 file、class、name，CI 以實際 python.json 核對。正式 --results 另讀 go.json、vitest.json、playwright.json。合成報告只在測試暫存目錄使用。

## 待整合者確認

本目錄的劇本使用局部角色、序號、步驟代號及欄位投影。真實運行、提案、授權與派生身份在臨時工作區建立。核心接入時須將劇本代號解析到當次固定引用。合成比較格與缺口、替換提案、步驟、權限及鎖的事件均為 B。尚未驗證實際的並行寫入、撤權競態、重啟、跨階段介面或真稿。DOCX 只驗此最小子集，未回寫原版式。前階段終版檢查採 P10、P11、P12 列入 FINAL_PHASES。下表核心及端到端身份供整合者核准，均待實作。

## 逐項身份與斷言

表中每個有預期鍵的項目均含 **B** 的 fixture，檔案為 `examples/p13-paper/test_paper.py`，身份為 `Paper.test_counterexamples`。最後兩欄屬 **C**。核心套件前綴為 `github.com/Institute-of-Agent-Life/Ariadne/internal/`，端到端檔案為 `desktop/e2e/p13.spec.ts`。破折號表示沒有該類要求。

| B 預期鍵 | 劇本來源 | 核對入口與優先段落 |
|---|---|---|
| impact、T08、rerun、preview、races | graph.json、old/、new/、兩份 CSV | impact.trace、replay、generations、check_pair、reconcile、race，§0A.1–4、9、14 |
| scripts、figures、page | changes.json | impact.classify、figure，§0A.5、§1 |
| align、incoming、V287、render、decisions、Q7779、Q7781、card | paper.json、三格式 | revision.align、render、decide、check.manuscript，§0A.6–8、16 |
| V285、V288、states、literature、narrow、Q7573、Q7579、Q7874、Q7881 | evidence.json、paper.json | claims.claims、state、components，§0A.11、§0.11 |
| numbers | numbers.json、new.csv | claims.numbers、compare_cell，§0A.10 |
| history、review、export | review.json | claims.history、review、expand，§0A.12、13、15 |

| 子項 | 預期鍵或範圍 | 對應斷言 | core 套件與測試 | e2e 測試 |
|---|---|---|---|---|
| R16.01 | incoming | 跨研究共用歸屬鎖 | manuscript · TestP13_R16_01 | P13 R16.01 |
| R16.02 | impact | 調節與主體分開傳播 | impact · TestP13_R16_02 | P13 R16.02 |
| R16.03 | T08 | 七處只接受結果句 | impact · TestP13_R16_03 | P13 R16.03 |
| R16.04 | V288 | 斷言各有缺口 | manuscript · TestP13_R16_04 | P13 R16.04 |
| R16.05 | numbers | 逐處檢查單位和捨入 | manuscript · TestP13_R16_05 | P13 R16.05 |
| R16.06 | V287 | 移位後拆段與腳註 | manuscript · TestP13_R16_06 | P13 R16.06 |
| R16.07 | decisions | 前半撤回後半保留 | manuscript · TestP13_R16_07 | P13 R16.07 |
| R16.08 | narrow | 復核精確收窄範圍 | manuscript · TestP13_R16_08 | P13 R16.08 |
| R16.09 | history | 首次組合與事後恢復 | manuscript · TestP13_R16_09 | P13 R16.09 |
| R16.10 | review | 核查回覆由可信運行推導 | manuscript · TestP13_R16_10 | P13 R16.10 |
| R16.11 | incoming | 來稿數字與表號分開 | manuscript · TestP13_R16_11 | P13 R16.11 |
| R16.12 | export | 外發與核對包分流 | manuscript · TestP13_R16_12 | P13 R16.12 |
| R16.13 | review | 互斥估計目標並存 | manuscript · TestP13_R16_13 | P13 R16.13 |
| R03.13 | scripts | 註釋和入樣分類 | impact · TestP13_R03_13 | P13 R03.13 |
| R18.07 | card | 補件不補造係數 | manuscript · TestP13_R18_07 | P13 R18.07 |
| T08/rule-in-two-studies | T08 | 七處跨兩研究 | impact · TestP13_T08_rule_in_two_studies | P13 T08/rule-in-two-studies |
| T08/stop-and-fork | T08 | 撤回後僅授權研究分叉 | impact · TestP13_T08_stop_and_fork | P13 T08/stop-and-fork |
| T08/accept-one-result-sentence | T08 | 結果句單獨採納 | impact · TestP13_T08_accept_one_result_sentence | P13 T08/accept-one-result-sentence |
| T08/single-pane-and-back | T08 | 雙欄返回結果位置 | impact · TestP13_T08_single_pane_and_back | P13 T08/single-pane-and-back |
| T08/states-kept | T08 | 已採納矛盾無關狀態並存 | impact · TestP13_T08_states_kept | P13 T08/states-kept |
| V285 | V285 | 七處轉述和低信心命中 | manuscript · TestP13_V285 | P13 V285 |
| V287 | V287 | 三段移動保留原句 | manuscript · TestP13_V287 | P13 V287 |
| V288 | V288 | 實際錄用詞界 | manuscript · TestP13_V288 | P13 V288 |
| Q1172 | V285 | 錨點與補撈分開 | manuscript · TestP13_Q1172 | — |
| Q1192 | align | 先按論點後按位置 | manuscript · TestP13_Q1192 | — |
| Q1202 | V288 | 四斷言獨立核查 | manuscript · TestP13_Q1202 | — |
| Q7572 | V285 | 方向詞使候選暫停 | manuscript · TestP13_Q7572 | P13 Q7572 |
| Q7573 | V285、Q7573 | 兩處圖說版本不同 | manuscript · TestP13_Q7573 | P13 Q7573 |
| Q7574 | V285 | 強因果詞局部標記 | manuscript · TestP13_Q7574 | P13 Q7574 |
| Q7575 | numbers | 百分點與相對增幅 | manuscript · TestP13_Q7575 | P13 Q7575 |
| Q7577 | V285 | 只換標準誤 | manuscript · TestP13_Q7577 | P13 Q7577 |
| Q7578 | V285 | 全樣本轉述需重查 | manuscript · TestP13_Q7578 | P13 Q7578 |
| Q7579 | V285、Q7579 | 引言到新估計與樣本最短鏈 | manuscript · TestP13_Q7579 | P13 Q7579 |
| Q7580 | V285 | 中英別名指向不同構念 | manuscript · TestP13_Q7580 | P13 Q7580 |
| Q7581 | V285 | 未掛錨截圖列為未檢索 | manuscript · TestP13_Q7581 | P13 Q7581 |
| Q7772 | align | 分拆跨章且手寫不變 | manuscript · TestP13_Q7772 | P13 Q7772 |
| Q7773 | incoming | 同祖先首句雙改 | manuscript · TestP13_Q7773 | P13 Q7773 |
| Q7774 | align | 跨語錨點仍可對齊 | manuscript · TestP13_Q7774 | P13 Q7774 |
| Q7775 | V287 | 上一節指代移位 | manuscript · TestP13_Q7775 | P13 Q7775 |
| Q7776 | V287 | 腳註與論斷分離 | manuscript · TestP13_Q7776 | P13 Q7776 |
| Q7777 | align | 一個否定詞改變語義 | manuscript · TestP13_Q7777 | P13 Q7777 |
| Q7778 | decisions | 半采半撤逐項重核 | manuscript · TestP13_Q7778 | P13 Q7778 |
| Q7779 | literature、Q7779 | 跨頁圖只在圖說變更再提示 | manuscript · TestP13_Q7779 | P13 Q7779 |
| Q7780 | V287 | 反證墓碑及結論凍結 | manuscript · TestP13_Q7780 | P13 Q7780 |
| Q7781 | V287、Q7781 | 手批隨舊錨點移動 | manuscript · TestP13_Q7781 | P13 Q7781 |
| Q7872 | V288 | 方向支持不延伸到中介 | manuscript · TestP13_Q7872 | P13 Q7872 |
| Q7873 | literature | 連通三文算一份 | manuscript · TestP13_Q7873 | P13 Q7873 |
| Q7874 | V288、Q7874 | 意願誤作行為的版本差異 | manuscript · TestP13_Q7874 | P13 Q7874 |
| Q7875 | literature | 兩處預印本引用 | manuscript · TestP13_Q7875 | P13 Q7875 |
| Q7876 | literature | 子群相符與全樣本衝突 | manuscript · TestP13_Q7876 | P13 Q7876 |
| Q7877 | literature | 團隊至個人層級越界 | manuscript · TestP13_Q7877 | P13 Q7877 |
| Q7878 | states | 二手證據仍待核 | manuscript · TestP13_Q7878 | P13 Q7878 |
| Q7879 | literature | 模型不同凍結 | manuscript · TestP13_Q7879 | P13 Q7879 |
| Q7880 | states | 補充反證導致衝突 | manuscript · TestP13_Q7880 | P13 Q7880 |
| Q7881 | V285、Q7881 | 僅標過強動詞 | manuscript · TestP13_Q7881 | P13 Q7881 |
| C15/preview-ok-member-added | preview | 入樣增加仍核驗 | impact · TestP13_C15_preview_ok_member_added | P13 C15/preview-ok-member-added |
| C15/csv-only-sidecar-kept | rerun | 缺旁附檔拒絕 | impact · TestP13_C15_csv_only_sidecar_kept | P13 C15/csv-only-sidecar-kept |
| C15/levers-as-support-role | rerun | 控制檔不可換 | impact · TestP13_C15_levers_as_support_role | — |
| C15/rerun-without-declared-source | rerun | 缺來源須先設定 | impact · TestP13_C15_rerun_without_declared_source | P13 C15/rerun-without-declared-source |
| C15/one-proposal-two-trusted-runs | rerun | 授權唯一選定 | impact · TestP13_C15_one_proposal_two_trusted_runs | — |
| C15/one-element-two-parts | impact | 依映射傳播 | impact · TestP13_C15_one_element_two_parts | P13 C15/one-element-two-parts |
| C15/two-runs-same-bytes | impact | 多重產生者待確認 | impact · TestP13_C15_two_runs_same_bytes | P13 C15/two-runs-same-bytes |
| C15/figure-title-only | figures | 標題變更未決 | impact · TestP13_C15_figure_title_only | P13 C15/figure-title-only |
| C15/figure-unit-only | figures | 單位為數值變化 | impact · TestP13_C15_figure_unit_only | P13 C15/figure-unit-only |
| C15/figure-font-only | figures | 字體為版式 | impact · TestP13_C15_figure_font_only | P13 C15/figure-font-only |
| C15/incoming-move-and-edit | align | 來稿移位與改寫分開 | manuscript · TestP13_C15_incoming_move_and_edit | P13 C15/incoming-move-and-edit |
| C15/split-across-chapters | align | 跨章仍配對 | manuscript · TestP13_C15_split_across_chapters | P13 C15/split-across-chapters |
| C15/only-counterevidence-deleted | V287 | 刪除唯一反證留下舊文 | manuscript · TestP13_C15_only_counterevidence_deleted | P13 C15/only-counterevidence-deleted |
| C15/two-items-overlap | render | 不同替換交疊衝突 | manuscript · TestP13_C15_two_items_overlap | P13 C15/two-items-overlap |
| C15/withdrawn-twice-one-settled | decisions | 第二次變化仍未結 | manuscript · TestP13_C15_withdrawn_twice_one_settled | P13 C15/withdrawn-twice-one-settled |
| C15/revoke-between-check-and-rename | races | 改名前撤權拒發 | impact · TestP13_C15_revoke_between_check_and_rename | — |
| C15/revoke-after-committed-recover | races | 恢復僅補內部紀錄 | impact · TestP13_C15_revoke_after_committed_recover | — |
| C15/secondhand-plus-partial-firsthand | states | 一手部分優先 | manuscript · TestP13_C15_secondhand_plus_partial_firsthand | P13 C15/secondhand-plus-partial-firsthand |
| C15/all-unchecked-unrelated | states | 無關不計支持 | manuscript · TestP13_C15_all_unchecked_unrelated | P13 C15/all-unchecked-unrelated |
| C15/post-hoc-under-old-id | history | 沿用編號仍為探索 | manuscript · TestP13_C15_post_hoc_under_old_id | P13 C15/post-hoc-under-old-id |
| C15/choose-before-shared-check-done | review | 共用核查阻止選定 | manuscript · TestP13_C15_choose_before_shared_check_done | P13 C15/choose-before-shared-check-done |
| C15/free-text-claims-done | review | 未確認自由文字不匯出 | manuscript · TestP13_C15_free_text_claims_done | P13 C15/free-text-claims-done |
| C15/withdrawal-found-without-registration | impact | 不需人手登記 | impact · TestP13_C15_withdrawal_found_without_registration | P13 C15/withdrawal-found-without-registration |
| C17/preview-ok-estimate-changes | preview | 預覽不承諾估計 | impact · TestP13_C17_preview_ok_estimate_changes | P13 C17/preview-ok-estimate-changes |
| C17/one-of-two-upstream-outputs | rerun | 僅重做一側 | impact · TestP13_C17_one_of_two_upstream_outputs | P13 C17/one-of-two-upstream-outputs |
| C17/reselect-a2-redo-downstream | rerun | 所有後代新代次 | impact · TestP13_C17_reselect_a2_redo_downstream | P13 C17/reselect-a2-redo-downstream |
| C17/ruleset-withdrawal-reaches-figure | impact | 規則經運行到圖 | impact · TestP13_C17_ruleset_withdrawal_reaches_figure | P13 C17/ruleset-withdrawal-reaches-figure |
| C17/plot-script-drops-group | figures | 腳本篩點未決 | impact · TestP13_C17_plot_script_drops_group | P13 C17/plot-script-drops-group |
| C17/two-incoming-same-base | incoming | 兩份來稿不改主線 | manuscript · TestP13_C17_two_incoming_same_base | P13 C17/two-incoming-same-base |
| C17/split-85-15-moved-apart | align | 長短片段各歸原位 | manuscript · TestP13_C17_split_85_15_moved_apart | P13 C17/split-85-15-moved-apart |
| C17/one-of-two-assertions-accepted | decisions | 結清僅限明列鍵 | manuscript · TestP13_C17_one_of_two_assertions_accepted | P13 C17/one-of-two-assertions-accepted |
| C17/overlap-same-text | render | 同文字異範圍仍衝突 | manuscript · TestP13_C17_overlap_same_text | P13 C17/overlap-same-text |
| C17/reverse-lookup-under-lock | races | 持鎖反查只見已發布 | impact · TestP13_C17_reverse_lookup_under_lock | — |
| C17/revoke-committed-vs-export | races | 撤權交錯不補外發 | impact · TestP13_C17_revoke_committed_vs_export | — |
| C17/cite-not-estimable-cell | numbers | 無法估計不取數 | manuscript · TestP13_C17_cite_not_estimable_cell | P13 C17/cite-not-estimable-cell |
| C17/unbound-direction-word | V285 | 方向待綁定 | manuscript · TestP13_C17_unbound_direction_word | P13 C17/unbound-direction-word |
| C17/new-meaning-combination | history | 完整組合首次時間 | manuscript · TestP13_C17_new_meaning_combination | P13 C17/new-meaning-combination |
| C17/same-check-proposal-and-step | review | 同目標須合併確認 | manuscript · TestP13_C17_same_check_proposal_and_step | P13 C17/same-check-proposal-and-step |
| C17/numbers-in-free-text | review | 含數字段落須確認 | manuscript · TestP13_C17_numbers_in_free_text | P13 C17/numbers-in-free-text |
| C17/none-level-source-study | export | 跨研究取最嚴級別 | manuscript · TestP13_C17_none_level_source_study | P13 C17/none-level-source-study |
| C17/abandon-then-render | render | 放棄後排除衝突 | manuscript · TestP13_C17_abandon_then_render | P13 C17/abandon-then-render |
| Q7576 | deferred | 腳註文句 | — | — |
| Q7774/wording | deferred | 意譯文句 | — | — |
| Q7873/wording | deferred | 同源文句 | — | — |
| real-paper | real_pending | 研究者稿件審稿答覆 | — | — |
