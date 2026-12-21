# P11 合成樣例本機核對紀錄

基準為 p11/f 的 ffeaa850e225b3b0219678007bde942853407911。本表記合成測試與本機命令，正式清單未更改。沒有執行四類結果的整合驗收。F1 的公開參數窮舉未執行。

## 修正前

在原工作區只改測試後首次執行，再從 HEAD 匯出原始實作覆跑擴充後的測試。下表基準欄為後一次的結果。ERROR 表示舊版缺少欄位、檔案或函式等執行錯誤。FAILED 包括測試子進程缺少新接口時的斷言失敗，不能單獨作為語義錯誤的證據。「—」表示未列舊版結果。

```sh
D=examples/p11-coding
for f in test_revision test_acceptance test_publication test_registry; do
    /usr/bin/python3 -I "$D/$f.py" -v
done
```

```text
test_acceptance.red rc=1 Ran 7 tests in 12.702s FAILED (failures=4)
test_publication.red rc=1 Ran 13 tests in 33.014s FAILED (failures=12)
test_registry.red rc=1 Ran 8 tests in 0.174s FAILED (errors=8)
test_revision.red rc=1 Ran 89 tests in 1.103s FAILED (failures=32, errors=53)
test_acceptance.red2 rc=1 Ran 7 tests in 5.607s FAILED (failures=4)
test_publication.red2 rc=1 Ran 14 tests in 26.998s FAILED (failures=14)
test_registry.red2 rc=1 Ran 8 tests in 0.128s FAILED (errors=8)
test_revision.red2 rc=1 Ran 95 tests in 0.580s FAILED (failures=32, errors=59)
```

以下為直接以舊版函式核實的輸出。True 分別表示改動前後相等、舊版自報重放相同或無效來源仍產生內容。

```text
journal 3 {'prev': 2} True
journal 7 {'delivery': 'normal'} True
journal 7 {'caller': 'assistant'} True
positive {'correct': 0, 'n': 1}
negative {'correct': 0, 'n': 1}
formal KeyError('definition')
effect ['yi'] ['yi', 'yi']
later {'accepted': ['m1', 'm2'], 'next_batch': ['m1'], 'locked_reason': '引用他人'}
unresolved ['persisting', 'resolved']
wrong schema True
pre_filter ['y:10']
duplicate hold
raw invalid generated True
rules invalid generated True
journal invalid generated True
```

## 修正後

```sh
go build -o "$TMPDIR/ariadne" ./cmd/ariadne
D=examples/p11-coding
for py in /usr/bin/python3 /opt/anaconda3/bin/python3; do
    "$py" -I "$D/check.py" -v --json "$TMPDIR/check.json"
    "$py" -I "$D/acceptance/check.py"
    for f in "$D"/test_*.py; do
        "$py" -I "$f" -v --json "$TMPDIR/$(basename "$f").json"
    done
done
```

```text
3.9.6 check.py rc=0 PASS synthetic P11 raw t02 t03 windows rules audit sample journal leak
3.9.6 acceptance/check.py rc=0 PASS synthetic P11 52 final False 未驗證執行結果
3.9.6 examples/p11-coding/test_acceptance.py rc=0 OK
3.9.6 examples/p11-coding/test_census.py rc=0 OK
3.9.6 examples/p11-coding/test_fixture.py rc=0 OK
3.9.6 examples/p11-coding/test_publication.py rc=0 OK
3.9.6 examples/p11-coding/test_registry.py rc=0 OK
3.9.6 examples/p11-coding/test_revision.py rc=0 OK
3.9.6 seconds=101
before 20261221T124403.758608000Z-EVJGBENM26GYLIXDALQG7OLA6B run 0 succeeded compare 0 reproduced True input 528a3694e0c22467dbad8fe36901d586b82ecff40d1fc0cf52715f4b80a79e9d
after 20261221T124404.653624000Z-KTR2M6BU5FZKY3QBBAKPTXIMRT run 0 succeeded compare 0 reproduced True input 980e2d40de113215fe08e28c4f268773a173db5a9e7748967c0d344a1e142e94
REJECT after.features.csv input digest
REJECT pair.manifest.study derived value
3.12.7 check.py rc=0 PASS synthetic P11 raw t02 t03 windows rules audit sample journal leak
3.12.7 acceptance/check.py rc=0 PASS synthetic P11 52 final False 未驗證執行結果
3.12.7 examples/p11-coding/test_acceptance.py rc=0 OK
3.12.7 examples/p11-coding/test_census.py rc=0 OK
3.12.7 examples/p11-coding/test_fixture.py rc=0 OK
3.12.7 examples/p11-coding/test_publication.py rc=0 OK
3.12.7 examples/p11-coding/test_registry.py rc=0 OK
3.12.7 examples/p11-coding/test_revision.py rc=0 OK
3.12.7 seconds=64
before 20261221T124522.661286000Z-XVZWCK5FGRNIBF3TO56UD4MFV3 run 0 succeeded compare 0 reproduced True input 528a3694e0c22467dbad8fe36901d586b82ecff40d1fc0cf52715f4b80a79e9d
after 20261221T124523.288056000Z-BP4EQECJR4JR7BHFSK4K2S7MWW run 0 succeeded compare 0 reproduced True input 980e2d40de113215fe08e28c4f268773a173db5a9e7748967c0d344a1e142e94
REJECT after.features.csv input digest
REJECT pair.manifest.study derived value
```

清單的 P01 指令由 test_live 執行，無 derivation。before 與 after 均檢查 run.json 狀態與摘要、封存清單、實際輸入、metrics.json、estimate.txt、sample.csv、comparison.json 及兩次運行的綁定。

## 固定身份與逐例結果

類別「拒」表示應拒絕，「變」表示合法且結論改變，「同」表示等價或接口成功，「組」表示既有組合測試及普查。每列的檔案皆位於 examples/p11-coding。正式產品測試身份見 README 及 scope.json。

| 檔案 | 類別與方法 | 類別 | 基準 | 3.9.6 | 3.12.7 |
|---|---|---|---|---|---|
| test_acceptance.py | Acceptance.test_final_and_real | 組 | PASSED 0.963s | PASSED 1.008s | PASSED 0.295s |
| test_acceptance.py | Acceptance.test_fixed_identities | 組 | PASSED 0.262s | PASSED 0.275s | PASSED 0.099s |
| test_acceptance.py | Acceptance.test_four_reports | 組 | FAILED 2.342s | PASSED 2.485s | PASSED 0.774s |
| test_acceptance.py | Acceptance.test_go_pass_without_run | 組 | PASSED 0.691s | PASSED 0.492s | PASSED 0.148s |
| test_acceptance.py | Acceptance.test_playwright_duplicate_failure | 拒 | FAILED 0.538s | PASSED 0.577s | PASSED 0.228s |
| test_acceptance.py | Acceptance.test_playwright_failed | 拒 | FAILED 0.496s | PASSED 0.615s | PASSED 0.191s |
| test_acceptance.py | Acceptance.test_shared_assertions | 組 | PASSED 0.292s | PASSED 0.258s | PASSED 0.114s |
| test_census.py | Census.test_all_answers | 組 | — | PASSED 0.386s | PASSED 0.230s |
| test_census.py | Census.test_processes | 組 | — | PASSED 7.177s | PASSED 2.968s |
| test_census.py | Census.test_semantics | 組 | — | PASSED 4.229s | PASSED 2.681s |
| test_census.py | Census.test_without_premises | 組 | — | PASSED 4.496s | PASSED 3.051s |
| test_fixture.py | Fixture.test_audit | 組 | — | PASSED 2.364s | PASSED 1.554s |
| test_fixture.py | Fixture.test_causality | 組 | — | PASSED 0.481s | PASSED 0.528s |
| test_fixture.py | Fixture.test_context_controls | 組 | — | PASSED 0.560s | PASSED 0.571s |
| test_fixture.py | Fixture.test_generation | 組 | — | PASSED 3.140s | PASSED 2.387s |
| test_fixture.py | Fixture.test_journal_and_v193 | 組 | — | PASSED 5.594s | PASSED 1.858s |
| test_fixture.py | Fixture.test_leak | 組 | — | PASSED 4.419s | PASSED 1.337s |
| test_fixture.py | Fixture.test_live | 組 | — | PASSED 5.094s | PASSED 2.421s |
| test_fixture.py | Fixture.test_other_inputs | 組 | — | PASSED 2.980s | PASSED 0.553s |
| test_fixture.py | Fixture.test_raw | 組 | — | PASSED 6.291s | PASSED 3.316s |
| test_fixture.py | Fixture.test_sample | 組 | — | PASSED 5.011s | PASSED 2.747s |
| test_fixture.py | Fixture.test_strict | 組 | — | PASSED 1.774s | PASSED 1.283s |
| test_fixture.py | Fixture.test_t02 | 組 | — | PASSED 5.851s | PASSED 3.016s |
| test_fixture.py | Fixture.test_t03 | 組 | — | PASSED 3.388s | PASSED 2.206s |
| test_fixture.py | Fixture.test_v179_and_rules | 組 | — | PASSED 5.151s | PASSED 3.829s |
| test_fixture.py | Fixture.test_window | 組 | — | PASSED 3.881s | PASSED 2.610s |
| test_fixture.py | Fixture.test_wire_and_scripts | 組 | — | PASSED 1.281s | PASSED 1.404s |
| test_publication.py | Publication.test_arrival | 拒 | FAILED 1.781s | PASSED 1.953s | PASSED 1.356s |
| test_publication.py | Publication.test_assistant_batch | 拒 | FAILED 1.462s | PASSED 1.682s | PASSED 1.462s |
| test_publication.py | Publication.test_before_judgment | 拒 | FAILED 1.854s | PASSED 1.690s | PASSED 1.406s |
| test_publication.py | Publication.test_commit_after_withdraw | 拒 | FAILED 2.197s | PASSED 1.422s | PASSED 1.385s |
| test_publication.py | Publication.test_constraint | 拒 | FAILED 1.831s | PASSED 1.152s | PASSED 1.334s |
| test_publication.py | Publication.test_early_publication_control | 拒 | FAILED 2.338s | PASSED 1.421s | PASSED 1.605s |
| test_publication.py | Publication.test_frozen | 拒 | FAILED 2.287s | PASSED 1.373s | PASSED 1.962s |
| test_publication.py | Publication.test_identity | 拒 | FAILED 2.016s | PASSED 1.837s | PASSED 1.519s |
| test_publication.py | Publication.test_item_scope | 拒 | FAILED 1.749s | PASSED 1.419s | PASSED 1.435s |
| test_publication.py | Publication.test_join | 拒 | FAILED 1.936s | PASSED 1.100s | PASSED 1.520s |
| test_publication.py | Publication.test_lost_ack | 拒 | FAILED 1.850s | PASSED 1.052s | PASSED 1.531s |
| test_publication.py | Publication.test_position | 拒 | FAILED 2.146s | PASSED 1.225s | PASSED 1.205s |
| test_publication.py | Publication.test_private_projection | 拒 | FAILED 1.770s | PASSED 1.118s | PASSED 1.517s |
| test_publication.py | Publication.test_private_seed | 拒 | FAILED 1.715s | PASSED 1.206s | PASSED 1.324s |
| test_registry.py | Registry.test_duplicate | 拒 | ERROR 0.034s | PASSED 0.035s | PASSED 0.014s |
| test_registry.py | Registry.test_extra | 拒 | ERROR 0.007s | PASSED 0.004s | PASSED 0.008s |
| test_registry.py | Registry.test_failed | 拒 | ERROR 0.005s | PASSED 0.004s | PASSED 0.006s |
| test_registry.py | Registry.test_removed | 拒 | ERROR 0.004s | PASSED 0.005s | PASSED 0.004s |
| test_registry.py | Registry.test_renamed | 拒 | ERROR 0.011s | PASSED 0.003s | PASSED 0.004s |
| test_registry.py | Registry.test_skipped | 拒 | ERROR 0.004s | PASSED 0.007s | PASSED 0.004s |
| test_registry.py | Registry.test_unknown_fixture | 拒 | ERROR 0.004s | PASSED 0.005s | PASSED 0.004s |
| test_registry.py | Registry.test_unregistered | 拒 | ERROR 0.014s | PASSED 0.005s | PASSED 0.003s |
| test_revision.py | Audit.test_accepted_overlap | 同 | ERROR 0.006s | PASSED 0.003s | PASSED 0.005s |
| test_revision.py | Audit.test_base_quantity | 變 | ERROR 0.005s | PASSED 0.003s | PASSED 0.004s |
| test_revision.py | Audit.test_contradiction | 拒 | ERROR 0.005s | PASSED 0.004s | PASSED 0.004s |
| test_revision.py | Audit.test_duplicate_position | 拒 | FAILED 0.004s | PASSED 0.004s | PASSED 0.004s |
| test_revision.py | Audit.test_ineligible | 拒 | ERROR 0.004s | PASSED 0.001s | PASSED 0.003s |
| test_revision.py | Audit.test_invalid_outcome | 拒 | ERROR 0.000s | PASSED 0.003s | PASSED 0.001s |
| test_revision.py | Audit.test_raise_quantity | 變 | FAILED 0.004s | PASSED 0.004s | PASSED 0.004s |
| test_revision.py | Audit.test_rejected_candidate | 變 | ERROR 0.004s | PASSED 0.003s | PASSED 0.004s |
| test_revision.py | Audit.test_self_accepted_candidate | 拒 | ERROR 0.003s | PASSED 0.001s | PASSED 0.004s |
| test_revision.py | Audit.test_unreviewed_candidate | 變 | ERROR 0.005s | PASSED 0.004s | PASSED 0.004s |
| test_revision.py | Audit.test_wrong_candidate_digest | 拒 | ERROR 0.004s | PASSED 0.003s | PASSED 0.004s |
| test_revision.py | Evidence.test_identity_author | 拒 | ERROR 0.004s | PASSED 0.000s | PASSED 0.000s |
| test_revision.py | Evidence.test_identity_quote | 拒 | ERROR 0.004s | PASSED 0.003s | PASSED 0.000s |
| test_revision.py | Evidence.test_identity_version | 拒 | ERROR 0.004s | PASSED 0.000s | PASSED 0.000s |
| test_revision.py | Evidence.test_missing_event | 拒 | FAILED 0.064s | PASSED 0.004s | PASSED 0.005s |
| test_revision.py | Evidence.test_missing_quote | 拒 | FAILED 0.003s | PASSED 0.000s | PASSED 0.003s |
| test_revision.py | Evidence.test_nonresearcher | 拒 | FAILED 0.001s | PASSED 0.004s | PASSED 0.001s |
| test_revision.py | Evidence.test_old_coding | 拒 | ERROR 0.009s | PASSED 0.004s | PASSED 0.003s |
| test_revision.py | Evidence.test_old_definition | 拒 | ERROR 0.001s | PASSED 0.004s | PASSED 0.000s |
| test_revision.py | Evidence.test_only_account | 拒 | ERROR 0.004s | PASSED 0.004s | PASSED 0.001s |
| test_revision.py | Evidence.test_opposite_states | 拒 | PASSED 0.003s | PASSED 0.004s | PASSED 0.004s |
| test_revision.py | Evidence.test_other_members | 變 | ERROR 0.004s | PASSED 0.003s | PASSED 0.004s |
| test_revision.py | Evidence.test_pair_versions | 拒 | ERROR 0.010s | PASSED 0.001s | PASSED 0.004s |
| test_revision.py | Evidence.test_same_account | 拒 | PASSED 0.005s | PASSED 0.004s | PASSED 0.001s |
| test_revision.py | Evidence.test_same_event | 同 | ERROR 0.008s | PASSED 0.004s | PASSED 0.001s |
| test_revision.py | Evidence.test_same_issue | 拒 | PASSED 0.004s | PASSED 0.003s | PASSED 0.000s |
| test_revision.py | Evidence.test_same_record | 拒 | PASSED 0.004s | PASSED 0.000s | PASSED 0.004s |
| test_revision.py | Evidence.test_unresolved_text | 拒 | FAILED 0.005s | PASSED 0.001s | PASSED 0.003s |
| test_revision.py | Evidence.test_wrong_label | 拒 | FAILED 0.004s | PASSED 0.004s | PASSED 0.000s |
| test_revision.py | Evidence.test_wrong_quote | 拒 | FAILED 0.004s | PASSED 0.003s | PASSED 0.001s |
| test_revision.py | History.test_history_batch | 拒 | ERROR 0.004s | PASSED 0.008s | PASSED 0.004s |
| test_revision.py | History.test_history_content | 拒 | ERROR 0.004s | PASSED 0.003s | PASSED 0.005s |
| test_revision.py | History.test_history_cutoff | 拒 | ERROR 0.004s | PASSED 0.004s | PASSED 0.005s |
| test_revision.py | History.test_history_replay | 同 | ERROR 0.004s | PASSED 0.004s | PASSED 0.003s |
| test_revision.py | History.test_history_schema | 拒 | ERROR 0.004s | PASSED 0.008s | PASSED 0.004s |
| test_revision.py | History.test_raw_source | 拒 | FAILED 0.008s | PASSED 0.004s | PASSED 0.003s |
| test_revision.py | History.test_replay_wrong_batch | 拒 | FAILED 0.004s | PASSED 0.004s | PASSED 0.004s |
| test_revision.py | History.test_replay_wrong_schema | 拒 | FAILED 0.003s | PASSED 0.004s | PASSED 0.003s |
| test_revision.py | Isolation.test_independent_same_items | 同 | ERROR 0.004s | PASSED 0.004s | PASSED 0.004s |
| test_revision.py | Isolation.test_other_private_parameters | 同 | ERROR 0.004s | PASSED 0.004s | PASSED 0.004s |
| test_revision.py | Isolation.test_predictable_salt_only | 拒 | ERROR 0.000s | PASSED 0.004s | PASSED 0.004s |
| test_revision.py | Isolation.test_predictable_seed_only | 拒 | ERROR 0.004s | PASSED 0.004s | PASSED 0.003s |
| test_revision.py | Isolation.test_private_only_after_open | 同 | ERROR 0.004s | PASSED 0.000s | PASSED 0.005s |
| test_revision.py | Isolation.test_projection_counts | 拒 | ERROR 0.004s | PASSED 0.004s | PASSED 0.004s |
| test_revision.py | Isolation.test_projection_excluded | 拒 | ERROR 0.000s | PASSED 0.000s | PASSED 0.004s |
| test_revision.py | Isolation.test_projection_items | 拒 | ERROR 0.004s | PASSED 0.004s | PASSED 0.000s |
| test_revision.py | Isolation.test_projection_names | 拒 | ERROR 0.000s | PASSED 0.000s | PASSED 0.003s |
| test_revision.py | Isolation.test_projection_probabilities | 拒 | ERROR 0.004s | PASSED 0.004s | PASSED 0.000s |
| test_revision.py | Isolation.test_projection_salt | 拒 | ERROR 0.004s | PASSED 0.000s | PASSED 0.004s |
| test_revision.py | Isolation.test_projection_seed | 拒 | ERROR 0.005s | PASSED 0.003s | PASSED 0.005s |
| test_revision.py | Isolation.test_public_seed_field | 拒 | ERROR 0.003s | PASSED 0.004s | PASSED 0.000s |
| test_revision.py | Isolation.test_public_string_salt | 拒 | ERROR 0.004s | PASSED 0.000s | PASSED 0.000s |
| test_revision.py | Isolation.test_random_salt | 同 | ERROR 0.004s | PASSED 0.004s | PASSED 0.004s |
| test_revision.py | Journal.test_batch_author | 拒 | FAILED 0.005s | PASSED 0.004s | PASSED 0.003s |
| test_revision.py | Journal.test_fold_batch | 同 | ERROR 0.004s | PASSED 0.000s | PASSED 0.001s |
| test_revision.py | Journal.test_fold_recovery | 同 | ERROR 0.004s | PASSED 0.004s | PASSED 0.004s |
| test_revision.py | Journal.test_fold_single | 同 | ERROR 0.004s | PASSED 0.000s | PASSED 0.003s |
| test_revision.py | Journal.test_formal_seen_without_judgment | 拒 | ERROR 0.005s | PASSED 0.004s | PASSED 0.004s |
| test_revision.py | Journal.test_invalid_formal_event | 拒 | ERROR 0.005s | PASSED 0.004s | PASSED 0.003s |
| test_revision.py | Journal.test_invalid_formal_reference | 拒 | ERROR 0.004s | PASSED 0.004s | PASSED 0.001s |
| test_revision.py | Journal.test_judgment_author | 拒 | FAILED 0.004s | PASSED 0.008s | PASSED 0.004s |
| test_revision.py | Journal.test_lost_ack_retry | 同 | ERROR 0.004s | PASSED 0.005s | PASSED 0.004s |
| test_revision.py | Journal.test_missing_revised_judgment | 變 | ERROR 0.004s | PASSED 0.003s | PASSED 0.003s |
| test_revision.py | Journal.test_missing_revised_suggestion | 變 | ERROR 0.004s | PASSED 0.004s | PASSED 0.004s |
| test_revision.py | Journal.test_normal_ack | 變 | FAILED 0.004s | PASSED 0.004s | PASSED 0.007s |
| test_revision.py | Journal.test_other_caller | 同 | ERROR 0.004s | PASSED 0.004s | PASSED 0.012s |
| test_revision.py | Journal.test_retry_different_content | 拒 | ERROR 0.004s | PASSED 0.004s | PASSED 0.003s |
| test_revision.py | Journal.test_return_author | 拒 | FAILED 0.004s | PASSED 0.004s | PASSED 0.001s |
| test_revision.py | Journal.test_revision_group | 變 | FAILED 0.004s | PASSED 0.003s | PASSED 0.003s |
| test_revision.py | Journal.test_seen_after_return | 拒 | FAILED 0.004s | PASSED 0.004s | PASSED 0.001s |
| test_revision.py | Journal.test_seen_author | 拒 | FAILED 0.004s | PASSED 0.004s | PASSED 0.003s |
| test_revision.py | Journal.test_seen_survives_later_return | 變 | FAILED 0.004s | PASSED 0.004s | PASSED 0.001s |
| test_revision.py | Journal.test_seen_two_versions | 變 | ERROR 0.004s | PASSED 0.004s | PASSED 0.004s |
| test_revision.py | Journal.test_seen_wrong_version | 拒 | FAILED 0.004s | PASSED 0.004s | PASSED 0.001s |
| test_revision.py | Journal.test_stale_window_winner | 變 | FAILED 0.004s | PASSED 0.004s | PASSED 0.003s |
| test_revision.py | Journal.test_torn_batch | 同 | ERROR 0.004s | PASSED 0.004s | PASSED 0.004s |
| test_revision.py | Rules.test_commit_without_prepare | 拒 | FAILED 0.004s | PASSED 0.000s | PASSED 0.000s |
| test_revision.py | Rules.test_duplicate_recovery | 變 | FAILED 0.004s | PASSED 0.004s | PASSED 0.004s |
| test_revision.py | Rules.test_locked_agreement | 變 | ERROR 0.006s | PASSED 0.000s | PASSED 0.004s |
| test_revision.py | Rules.test_locked_opposite | 同 | ERROR 0.004s | PASSED 0.004s | PASSED 0.004s |
| test_revision.py | Rules.test_missing_adopter_approval | 拒 | FAILED 0.004s | PASSED 0.000s | PASSED 0.004s |
| test_revision.py | Rules.test_missing_mode | 拒 | FAILED 0.004s | PASSED 0.004s | PASSED 0.000s |
| test_revision.py | Rules.test_outside_commit | 拒 | ERROR 0.004s | PASSED 0.004s | PASSED 0.000s |
| test_revision.py | Rules.test_outside_prepare | 拒 | ERROR 0.000s | PASSED 0.004s | PASSED 0.004s |
| test_revision.py | Rules.test_rule_scope | 變 | ERROR 0.006s | PASSED 0.004s | PASSED 0.004s |
| test_revision.py | Rules.test_same_name_other_dataset | 同 | ERROR 0.004s | PASSED 0.004s | PASSED 0.004s |
| test_revision.py | Rules.test_source_withdrawn | 拒 | ERROR 0.000s | PASSED 0.004s | PASSED 0.000s |
| test_revision.py | Rules.test_unknown_mode | 拒 | FAILED 0.000s | PASSED 0.004s | PASSED 0.004s |
| test_revision.py | Rules.test_wrong_version_commit | 拒 | ERROR 0.000s | PASSED 0.004s | PASSED 0.004s |
| test_revision.py | Threshold.test_key_order | 同 | FAILED 0.004s | PASSED 0.000s | PASSED 0.004s |
| test_revision.py | Threshold.test_pre_filter | 變 | FAILED 0.004s | PASSED 0.000s | PASSED 0.004s |
| test_revision.py | Threshold.test_precision | 拒 | FAILED 0.004s | PASSED 0.000s | PASSED 0.000s |
| test_revision.py | Threshold.test_right_row_key | 拒 | FAILED 0.000s | PASSED 0.004s | PASSED 0.000s |
| test_revision.py | Threshold.test_rounding | 拒 | FAILED 0.004s | PASSED 0.004s | PASSED 0.008s |
| test_revision.py | Threshold.test_timezone | 拒 | FAILED 0.004s | PASSED 0.000s | PASSED 0.008s |

## 逐項登記差異

原有 49 個在輪子項都沒有 fixture，這次每項各新增一個。以下只列新增身份與實際覆蓋的合成斷言。部分子項只使用相鄰的資料條件，能力驗收仍待核心與桌面。移除新增的 fixture 後與 HEAD 的 scope.json 逐項相等。

| 子項 | 檔案 | 方法 | 合成斷言 |
|---|---|---|---|
| R04.03 | test_fixture.py | Fixture.test_raw | 五月第二頁的 extra 未見但不推定刪除 |
| R06.01 | test_fixture.py | Fixture.test_raw | 同文三採仍為一條現況 |
| R06.02 | test_fixture.py | Fixture.test_raw | 兩份匿名輸入各自保留 |
| R06.03/utf | test_fixture.py | Fixture.test_raw | 001 與 1 及歧義日期分開 |
| R06.04 | test_fixture.py | Fixture.test_raw | 六月僅第一頁的缺口 |
| R06.05 | test_revision.py | History.test_history_content | 舊版 001 缺失語義不能回寫 |
| R06.06 | test_fixture.py | Fixture.test_raw | 兩句舊文與新增句對齊 |
| R06.09 | test_fixture.py | Fixture.test_raw | 同名產品分兩段 |
| R06.10 | test_fixture.py | Fixture.test_window | 右表展開一行 |
| R06.11 | test_revision.py | Threshold.test_right_row_key | 右行鍵不得重號 |
| R06.12 | test_fixture.py | Fixture.test_window | 跨月窗口起點 |
| R06.13 | test_fixture.py | Fixture.test_raw | 兩種缺失碼與新版缺失種類 |
| R06.14 | test_revision.py | History.test_replay_wrong_batch | 舊版不得加進補錄批次 |
| R06.16 | test_fixture.py | Fixture.test_window | 不完整滾動窗口顯示假設 |
| R06.17 | test_fixture.py | Fixture.test_raw | 三次採集兩版文字 |
| R07.01 | test_fixture.py | Fixture.test_wire_and_scripts | 原句與範圍來自事件標籤 |
| R07.02 | test_revision.py | Evidence.test_unresolved_text | 兩次採集的狀態證據核實 |
| R07.04/lexical | test_fixture.py | Fixture.test_other_inputs | 正規化全形與空白對照 |
| R07.04/assistant-fixture | test_revision.py | Journal.test_fold_single | 正式判斷的標籤帶引文 |
| R07.05 | test_fixture.py | Fixture.test_sample | 三層重疊和隨機並集 |
| R07.06 | test_revision.py | Journal.test_seen_wrong_version | 同版先判後看 |
| R07.07 | test_revision.py | Journal.test_fold_recovery | 重放單筆與整批的狀態版本 |
| R07.08 | test_revision.py | Rules.test_locked_opposite | 鎖定理由與標籤衝突 |
| R07.09 | test_revision.py | Rules.test_same_name_other_dataset | 異資料集同名不繼承 |
| R07.11 | test_fixture.py | Fixture.test_v179_and_rules | 次序交換時列出首次分歧 |
| R07.12 | test_fixture.py | Fixture.test_v179_and_rules | 逐步去向及衝突 |
| R07.13 | test_fixture.py | Fixture.test_audit | 兩種 Wilson 合併量 |
| R07.14 | test_fixture.py | Fixture.test_wire_and_scripts | 腳本真實試算的命中名單 |
| R07.16 | test_revision.py | Rules.test_source_withdrawn | 來源撤回拒絕異研究提交 |
| R07.17 | test_fixture.py | Fixture.test_v179_and_rules | 過濾與合併分列 |
| R07.18 | test_revision.py | Journal.test_seen_survives_later_return | 退回不抹去既有展開 |
| R08.01 | test_fixture.py | Fixture.test_t02 | 兩版定義的正負計數 |
| R08.02 | test_fixture.py | Fixture.test_wire_and_scripts | 原句標籤與說明 |
| R08.05 | test_fixture.py | Fixture.test_t02 | 身份代表與分母去重 |
| R08.06 | test_revision.py | Isolation.test_private_only_after_open | 公開投影與揭開後的摘要 |
| R08.07 | test_revision.py | Journal.test_missing_revised_judgment | 缺建議時不計一致率 |
| R08.08 | test_fixture.py | Fixture.test_sample | 逆機率加權的分子分母 |
| R08.09 | test_revision.py | Evidence.test_identity_quote | 身份逐項引文 |
| R08.11 | test_fixture.py | Fixture.test_t03 | 四對等值與獨立界限 |
| R08.12 | test_fixture.py | Fixture.test_window | 七日窗逐日缺口 |
| R08.13 | test_revision.py | History.test_history_schema | 凍結版本不隨宣告升級 |
| R08.15 | test_fixture.py | Fixture.test_live | 屏蔽前後全部產物 |
| R08.16 | test_revision.py | Threshold.test_pre_filter | 十變九時兩種計數資格 |
| T02 | test_fixture.py | Fixture.test_t02 | 六格、未覆蓋與未定 |
| T03 | test_fixture.py | Fixture.test_t03 | 列舉合法配置與界限 |
| V179 | test_fixture.py | Fixture.test_v179_and_rules | 逐項採納後不套用後批 |
| V193 | test_revision.py | Journal.test_revision_group | 兩版分組與舊衝突 |
| Q112 | test_fixture.py | Fixture.test_wire_and_scripts | 同一輸入的手改與圖形命中 |
| Q252 | test_fixture.py | Fixture.test_sample | 先分層後全框及零層變體 |

mandatory.json SHA-256 9cd416bc2ac8208369785e28362ed34c1480c6f125ff8ba41eeeb87740383193

scope.json SHA-256 97e6c390f727fd68f605e9510517ce9a028a5e7ce804fa9ba15c7d585a816d02

## 逐檔普查

依次為總數、語義拒絕、結論改變、允許、存活與未具名例外。兩版本逐行核對，不合併同格式檔案。

```text
expected.json rejected 1081
PASS 30 independent processes
file total semantic changed allowed survived exception
after/features.csv 21 21 0 0 0 0
after/manifest.json 74 74 0 0 0 0
after/reference.txt 5 5 0 0 0 0
after/sample.csv 6 6 0 0 0 0
audit.json 756 756 0 0 0 0
before/features.csv 29 29 0 0 0 0
before/manifest.json 74 74 0 0 0 0
before/reference.txt 5 5 0 0 0 0
before/sample.csv 8 8 0 0 0 0
bounds.json 304 304 0 0 0 0
edit.csv 5 5 0 0 0 0
history/measurement-v1.json 16 16 0 0 0 0
journal.json 235 235 0 0 0 0
june.csv 9 9 0 0 0 0
labels.json 91 91 0 0 0 0
late.csv 5 5 0 0 0 0
leak.json 103 103 0 0 0 0
may.csv 9 9 0 0 0 0
page2.csv 5 5 0 0 0 0
protected/draws.json 25 25 0 0 0 0
raw.json 98 98 0 0 0 0
rules.json 247 246 0 1 0 0
sample.json 67 67 0 0 0 0
unknown1.csv 5 4 0 1 0 0
unknown2.csv 5 4 0 1 0 0
windows.json 78 77 1 0 0 0
TOTAL 2285 2281 1 3 0 0
without premises total semantic changed allowed survived exception
after/features.csv 21 21 0 0 0 0
after/manifest.json 74 74 0 0 0 0
after/reference.txt 5 5 0 0 0 0
after/sample.csv 6 6 0 0 0 0
audit.json 756 661 40 55 0 0
before/features.csv 29 29 0 0 0 0
before/manifest.json 74 74 0 0 0 0
before/reference.txt 5 5 0 0 0 0
before/sample.csv 8 8 0 0 0 0
bounds.json 304 303 0 1 0 0
edit.csv 5 2 3 0 0 0
history/measurement-v1.json 16 16 0 0 0 0
journal.json 235 171 36 28 0 0
june.csv 9 3 6 0 0 0
labels.json 91 59 14 18 0 0
late.csv 5 2 2 1 0 0
leak.json 103 98 0 5 0 0
may.csv 9 9 0 0 0 0
page2.csv 5 5 0 0 0 0
protected/draws.json 25 25 0 0 0 0
raw.json 98 65 19 14 0 0
rules.json 247 206 10 31 0 0
sample.json 67 53 2 12 0 0
unknown1.csv 5 2 2 1 0 0
unknown2.csv 5 2 2 1 0 0
windows.json 78 62 13 3 0 0
NO_PREMISES 2285 1966 149 170 0 0
```

## I2 停用前提後未影響結論的欄位

以下是逐值執行指定改動的結果。其他取值仍可能改變結論。

```text
I2 audit.json.baseline.total 基準英語數為零，比例仍為零
I2 audit.json.empty.0.seed 空批沒有抽選
I2 audit.json.large.0.candidates 刪去最後的備選者後仍足額，已選次序不變
I2 audit.json.large.0.candidates.1.item 候補項位置變動，既未入選也未與其他候選重複
I2 audit.json.large.0.candidates.2.item 候補項位置變動，既未入選也未與其他候選重複
I2 audit.json.large.0.candidates.3.item 候補項位置變動，既未入選也未與其他候選重複
I2 audit.json.large.0.candidates.4.item 候補項位置變動，既未入選也未與其他候選重複
I2 audit.json.large.0.candidates.5.item 候補項位置變動，既未入選也未與其他候選重複
I2 audit.json.large.1.candidates 刪去最後的備選者後仍足額，已選次序不變
I2 audit.json.large.1.candidates.1.item 候補項位置變動，既未入選也未與其他候選重複
I2 audit.json.large.1.candidates.2.item 候補項位置變動，既未入選也未與其他候選重複
I2 audit.json.large.1.candidates.3.item 候補項位置變動，既未入選也未與其他候選重複
I2 audit.json.large.1.candidates.4.item 候補項位置變動，既未入選也未與其他候選重複
I2 audit.json.large.1.candidates.5.item 候補項位置變動，既未入選也未與其他候選重複
I2 audit.json.large.2.candidates 刪去最後的備選者後仍足額，已選次序不變
I2 audit.json.large.2.candidates.1.item 候補項位置變動，既未入選也未與其他候選重複
I2 audit.json.large.2.candidates.2.item 候補項位置變動，既未入選也未與其他候選重複
I2 audit.json.large.2.candidates.3.item 候補項位置變動，既未入選也未與其他候選重複
I2 audit.json.large.2.candidates.4.item 候補項位置變動，既未入選也未與其他候選重複
I2 audit.json.large.2.candidates.5.item 候補項位置變動，既未入選也未與其他候選重複
I2 audit.json.large.3.candidates 刪去最後的備選者後仍足額，已選次序不變
I2 audit.json.large.3.candidates.1.item 候補項位置變動，既未入選也未與其他候選重複
I2 audit.json.large.3.candidates.2.item 候補項位置變動，既未入選也未與其他候選重複
I2 audit.json.large.3.candidates.3.item 候補項位置變動，既未入選也未與其他候選重複
I2 audit.json.large.3.candidates.4.item 候補項位置變動，既未入選也未與其他候選重複
I2 audit.json.large.3.candidates.5.item 候補項位置變動，既未入選也未與其他候選重複
I2 audit.json.large.4.candidates 刪去最後的備選者後仍足額，已選次序不變
I2 audit.json.large.4.candidates.1.item 候補項位置變動，既未入選也未與其他候選重複
I2 audit.json.large.4.candidates.3.item 候補項位置變動，既未入選也未與其他候選重複
I2 audit.json.large.4.candidates.4.item 候補項位置變動，既未入選也未與其他候選重複
I2 audit.json.large.4.candidates.5.item 候補項位置變動，既未入選也未與其他候選重複
I2 audit.json.pending.0.candidates 刪去最後的備選者後仍足額，已選次序不變
I2 audit.json.pending.0.candidates.1.item 候補項位置變動，既未入選也未與其他候選重複
I2 audit.json.pending.0.candidates.2.item 候補項位置變動，既未入選也未與其他候選重複
I2 audit.json.pending.0.candidates.3.item 候補項位置變動，既未入選也未與其他候選重複
I2 audit.json.pending.0.candidates.4.item 候補項位置變動，既未入選也未與其他候選重複
I2 audit.json.pending.0.candidates.5.item 候補項位置變動，既未入選也未與其他候選重複
I2 audit.json.policy.min_n 非空批的比例抽量都超過 2
I2 audit.json.small.0.candidates 刪去最後的備選者後仍足額，已選次序不變
I2 audit.json.small.0.candidates.1.item 候補項位置變動，既未入選也未與其他候選重複
I2 audit.json.small.0.candidates.2.item 候補項位置變動，既未入選也未與其他候選重複
I2 audit.json.small.0.candidates.3.item 候補項位置變動，既未入選也未與其他候選重複
I2 audit.json.small.0.candidates.4.item 候補項位置變動，既未入選也未與其他候選重複
I2 audit.json.small.1.candidates 刪去最後的備選者後仍足額，已選次序不變
I2 audit.json.small.1.candidates.1.item 候補項位置變動，既未入選也未與其他候選重複
I2 audit.json.small.1.candidates.2.item 候補項位置變動，既未入選也未與其他候選重複
I2 audit.json.small.1.candidates.3.item 候補項位置變動，既未入選也未與其他候選重複
I2 audit.json.small.1.candidates.4.item 候補項位置變動，既未入選也未與其他候選重複
I2 audit.json.small.1.candidates.5.item 候補項位置變動，既未入選也未與其他候選重複
I2 audit.json.small.2.candidates 刪去最後的備選者後仍足額，已選次序不變
I2 audit.json.small.2.candidates.1.item 候補項位置變動，既未入選也未與其他候選重複
I2 audit.json.small.2.candidates.2.item 候補項位置變動，既未入選也未與其他候選重複
I2 audit.json.small.2.candidates.3.item 候補項位置變動，既未入選也未與其他候選重複
I2 audit.json.small.2.candidates.4.item 候補項位置變動，既未入選也未與其他候選重複
I2 audit.json.small.2.candidates.5.item 候補項位置變動，既未入選也未與其他候選重複
I2 bounds.json.versions 刪去未被任何約束採用的備用版本
I2 journal.json.attempts.6.definition 殘行未落盤，沒有任何狀態更新
I2 journal.json.attempts.6.items 殘行未落盤，沒有任何狀態更新
I2 journal.json.callers.A.id 更換登記識別但角色不變，作者按角色寫入
I2 journal.json.callers.B.id 更換登記識別但角色不變，作者按角色寫入
I2 journal.json.callers.bot.id 更換登記識別但角色不變，作者按角色寫入
I2 journal.json.definitions.0.confusable 定義說明或適用註記變更，事件重綁同版，未改標籤與用例分組
I2 journal.json.definitions.0.exclude 定義說明或適用註記變更，事件重綁同版，未改標籤與用例分組
I2 journal.json.definitions.0.exclude.0 定義說明或適用註記變更，事件重綁同版，未改標籤與用例分組
I2 journal.json.definitions.0.include 定義說明或適用註記變更，事件重綁同版，未改標籤與用例分組
I2 journal.json.definitions.0.include.0 定義說明或適用註記變更，事件重綁同版，未改標籤與用例分組
I2 journal.json.definitions.0.language_notes 定義說明或適用註記變更，事件重綁同版，未改標籤與用例分組
I2 journal.json.definitions.0.statement 定義說明或適用註記變更，事件重綁同版，未改標籤與用例分組
I2 journal.json.definitions.0.valid.languages.0 定義說明或適用註記變更，事件重綁同版，未改標籤與用例分組
I2 journal.json.definitions.1.confusable 定義說明或適用註記變更，事件重綁同版，未改標籤與用例分組
I2 journal.json.definitions.1.examples.0.note 例子註記未改用例成員
I2 journal.json.definitions.1.exclude 定義說明或適用註記變更，事件重綁同版，未改標籤與用例分組
I2 journal.json.definitions.1.exclude.0 定義說明或適用註記變更，事件重綁同版，未改標籤與用例分組
I2 journal.json.definitions.1.include 定義說明或適用註記變更，事件重綁同版，未改標籤與用例分組
I2 journal.json.definitions.1.include.0 定義說明或適用註記變更，事件重綁同版，未改標籤與用例分組
I2 journal.json.definitions.1.language_notes 定義說明或適用註記變更，事件重綁同版，未改標籤與用例分組
I2 journal.json.definitions.1.statement 定義說明或適用註記變更，事件重綁同版，未改標籤與用例分組
I2 journal.json.definitions.1.valid.languages.0 定義說明或適用註記變更，事件重綁同版，未改標籤與用例分組
I2 journal.json.suggestions.1.id 未被展開引用，建議識別變動不影響項目與版本
I2 journal.json.suggestions.2.id 未被展開引用，建議識別變動不影響項目與版本
I2 journal.json.suggestions.3.id 未被展開引用，建議識別變動不影響項目與版本
I2 journal.json.suggestions.4.id 未被展開引用，建議識別變動不影響項目與版本
I2 journal.json.suggestions.5.id 未被展開引用，建議識別變動不影響項目與版本
I2 journal.json.text.x 尚未判斷的原句，沒有引用
I2 labels.json.captures.c1 引文以外加字，原證據範圍和已作判斷仍有效
I2 labels.json.captures.c2 引文以外加字，原證據範圍和已作判斷仍有效
I2 labels.json.group.judgments.0.id 改動識別不影響連通成員和代表
I2 labels.json.group.version 改動識別不影響連通成員和代表
I2 labels.json.record_versions.r3 不在身份判斷的兩筆記錄內
I2 labels.json.record_versions.r4 不在身份判斷的兩筆記錄內
I2 labels.json.record_versions.r5 不在身份判斷的兩筆記錄內
I2 labels.json.record_versions.r6 不在身份判斷的兩筆記錄內
I2 labels.json.record_versions.r7 不在身份判斷的兩筆記錄內
I2 labels.json.record_versions.r8 不在身份判斷的兩筆記錄內
I2 labels.json.records.r1 引文以外加字，原證據範圍和已作判斷仍有效
I2 labels.json.records.r2 引文以外加字，原證據範圍和已作判斷仍有效
I2 labels.json.records.r3 此項未作身份依據，既有判斷不由原文重新分類
I2 labels.json.records.r4 此項未作身份依據，既有判斷不由原文重新分類
I2 labels.json.records.r5 此項未作身份依據，既有判斷不由原文重新分類
I2 labels.json.records.r6 此項未作身份依據，既有判斷不由原文重新分類
I2 labels.json.records.r7 此項未作身份依據，既有判斷不由原文重新分類
I2 labels.json.records.r8 此項未作身份依據，既有判斷不由原文重新分類
I2 late.csv.0.text 新增字未命中閃退，記錄仍僅入新版分母
I2 leak.json.history.cycle.0.value 仍有不同的舊值，最後連續同值段與可見時點不變
I2 leak.json.history.cycle.1.value 仍有不同的舊值，最後連續同值段與可見時點不變
I2 leak.json.history.rank.0.value 仍有不同的舊值，最後連續同值段與可見時點不變
I2 leak.json.history.stable.0.value 仍有不同的舊值，最後連續同值段與可見時點不變
I2 leak.json.train.0 末尾加字後相似度仍達門檻
I2 raw.json.batches.1.expected_pages 仍缺一頁，不能推定刪除
I2 raw.json.batches.1.received_pages.0 仍缺一頁，不能推定刪除
I2 raw.json.batches.1.truncated 仍缺一頁，不能推定刪除
I2 raw.json.batches.3.expected_pages 截斷仍成立，覆蓋不完整
I2 raw.json.batches.3.received_pages 截斷仍成立，覆蓋不完整
I2 raw.json.batches.4.expected_pages 仍缺第二頁，覆蓋不完整
I2 raw.json.batches.4.failures 仍缺第二頁，覆蓋不完整
I2 raw.json.batches.4.truncated 仍缺第二頁，覆蓋不完整
I2 raw.json.product.0.developer 改動後產品鍵仍不同，仍分兩段
I2 raw.json.product.0.name 改動後產品鍵仍不同，仍分兩段
I2 raw.json.product.0.platform_id 改動後產品鍵仍不同，仍分兩段
I2 raw.json.product.1.developer 改動後產品鍵仍不同，仍分兩段
I2 raw.json.product.1.name 改動後產品鍵仍不同，仍分兩段
I2 raw.json.product.1.platform_id 改動後產品鍵仍不同，仍分兩段
I2 rules.json.comments.m1 加字未改變任何條件詞命中
I2 rules.json.comments.m2 加字未改變任何條件詞命中
I2 rules.json.comments.m3 加字未改變任何條件詞命中
I2 rules.json.comments.new 加字未改變任何條件詞命中
I2 rules.json.locked.reason 原理由仍非空，僅詳情顯示的原話不同，鎖定與去向不變
I2 rules.json.rows.0.group 仍在語言範圍外
I2 rules.json.rows.0.language 仍在語言範圍外
I2 rules.json.rows.0.score 仍在語言範圍外
I2 rules.json.rows.0.text 仍在語言範圍外
I2 rules.json.rows.1.group 例外先於下游規則
I2 rules.json.rows.1.score 例外先於下游規則
I2 rules.json.rows.1.text 例外先於下游規則
I2 rules.json.rows.2.group 仍命中剔除詞，未交給去重
I2 rules.json.rows.2.score 仍命中剔除詞，未交給去重
I2 rules.json.rows.2.text 仍命中剔除詞，未交給去重
I2 rules.json.rows.3.text 加字未改變任何條件詞命中
I2 rules.json.rows.4.group 改名後仍是單項組
I2 rules.json.rows.4.text 加字未改變任何條件詞命中
I2 rules.json.rows.5.group 改名後仍是單項組
I2 rules.json.rows.5.score 加一未改變代表、衝突或腳本門檻
I2 rules.json.rows.5.text 加字未改變任何條件詞命中
I2 rules.json.rows.6.score 加一未改變代表、衝突或腳本門檻
I2 rules.json.rows.6.text 加字未改變任何條件詞命中
I2 rules.json.rows.7.group 改名後仍是單項組
I2 rules.json.rows.7.score 加一未改變代表、衝突或腳本門檻
I2 rules.json.rows.7.text 加字未改變任何條件詞命中
I2 rules.json.swap.0.h A 在 h 步之前已被剔除
I2 rules.json.swap.0.rank 同分按項目鍵決定，代表仍相同
I2 rules.json.swap.1.rank 同分按項目鍵決定，代表仍相同
I2 rules.json.swap.2.g 改名後仍是單項組
I2 rules.json.swap.2.rank 同分按項目鍵決定，代表仍相同
I2 sample.json.accounts.a 帳號仍互異，翻譯連結與排除集合相同
I2 sample.json.accounts.b 帳號仍互異，翻譯連結與排除集合相同
I2 sample.json.accounts.c 帳號仍互異，翻譯連結與排除集合相同
I2 sample.json.accounts.d 帳號仍互異，翻譯連結與排除集合相同
I2 sample.json.accounts.e 帳號仍互異，翻譯連結與排除集合相同
I2 sample.json.accounts.f 帳號仍互異，翻譯連結與排除集合相同
I2 sample.json.accounts.g 帳號仍互異，翻譯連結與排除集合相同
I2 sample.json.accounts.h 帳號仍互異，翻譯連結與排除集合相同
I2 sample.json.accounts.i 帳號仍互異，翻譯連結與排除集合相同
I2 sample.json.accounts.j 帳號仍互異，翻譯連結與排除集合相同
I2 sample.json.zero.0 非零層加一不改變唯一的零抽量層
I2 sample.json.zero.2 非零層加一不改變唯一的零抽量層
I2 unknown1.csv.0.text 第一檔匿名評論加字不建立可靠標識，臨時鍵仍由批次、檔序與行號決定
I2 unknown2.csv.0.text 第二檔匿名評論加字既不與第一檔對齊，也不在五月凍結窗口內
I2 windows.json.exchange.0 同一左鍵的另一右行與 b 對調，錯鍵集合仍是 a、b
I2 windows.json.units.x.8 末筆改為未占用的行號，不在合併對中，計數相同
I2 windows.json.units.z.10 末筆改為未占用的行號，不在合併對中，計數相同
```

## 匯出與 CI 命令

在工作區根執行。空的 TMPDIR 內沒有預建 ariadne。分開測試刪除、改名、略過 Threshold.test_pre_filter，三次都退出 1 且定位 R08.16。在獨立匯出副本中恢復該方法後重跑同一檢查。

```sh
D=examples/p11-coding
d="$(mktemp -d)"; export COPYFILE_DISABLE=1; git archive HEAD | tar -x -C "$d"
{ git diff --name-only --diff-filter=ACMR -z; git ls-files -o --exclude-standard -z; } | tar --null -T - -cf - | tar -xf - -C "$d"
git diff --name-only --diff-filter=D -z | (cd "$d" && xargs -0 rm -f)
compare() {
  diff -r -x '._*' -x '__pycache__' "$D" "$d/$D" && diff -r -x '._*' -x '__pycache__' ci "$d/ci"
}
compare
echo "diff P11 and ci rc=0"
mv "$d/$D/events.py" "$TMPDIR/omit-events"
rc=0
compare || rc=$?
test "$rc" -eq 1
echo "omit events.py diff rc=$rc"
mv "$TMPDIR/omit-events" "$d/$D/events.py"
compare
echo "restored diff rc=0"

cd "$d"
export TMPDIR="$(mktemp -d)"
test ! -e "$TMPDIR/ariadne"
results="$(mktemp -d)"; python3 -I -c 'import runpy,sys; from pathlib import Path; m=runpy.run_path("ci/checks.py"); m["check_p11"](Path(sys.argv[1])); m["acceptance_p11"]()' "$results"
```
