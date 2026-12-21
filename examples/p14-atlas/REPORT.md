# P14 合成樣例本機執行紀錄

基準 9a1ae268e5b4189b0c4dc900f6c8601185a11b8b，分支 p14/f。以下只記合成測試的本機實測，不作產品驗收證據。正式清單維持 pending 與 deferred。逐項負責人、待實作的 core 與 e2e 身份見 [MATRIX.md](MATRIX.md)。

兩個直跑入口分別為 /usr/bin/python3 -I 和 /opt/anaconda3/bin/python3 -I，後接測試檔與 -v。時間單位為秒。

|檔案|類別與測試|3.9.6|3.12.7|
|---|---|---|---|
|test_acceptance.py|Acceptance.test_results|PASS 4.351s|PASS 1.729s|
|test_acceptance.py|Acceptance.test_scope|PASS 1.599s|PASS 0.982s|
|test_acceptance.py|Acceptance.test_cases|PASS 3.057s|PASS 1.594s|
|test_acceptance.py|Acceptance.test_collector|PASS 1.752s|PASS 0.760s|
|test_cases.py|Cases.test_R04_14_visible|PASS 0.761s|PASS 0.379s|
|test_cases.py|Cases.test_R06_15_other_label|PASS 0.795s|PASS 0.286s|
|test_cases.py|Cases.test_R07_15_propagation|PASS 0.637s|PASS 0.361s|
|test_cases.py|Cases.test_R08_14_similar|PASS 0.738s|PASS 0.292s|
|test_cases.py|Cases.test_R15_01_presets|PASS 0.677s|PASS 0.399s|
|test_cases.py|Cases.test_R15_02_dynamic|PASS 0.559s|PASS 0.373s|
|test_cases.py|Cases.test_R15_03_states|PASS 0.991s|PASS 0.364s|
|test_cases.py|Cases.test_R15_04_coverage|PASS 0.997s|PASS 0.352s|
|test_cases.py|Cases.test_R15_05_locked|PASS 0.876s|PASS 0.532s|
|test_cases.py|Cases.test_R15_06_excess|PASS 0.792s|PASS 0.411s|
|test_cases.py|Cases.test_R15_07_reads|PASS 0.728s|PASS 0.333s|
|test_cases.py|Cases.test_R15_08_untestable|PASS 0.799s|PASS 0.336s|
|test_cases.py|Cases.test_R15_09_late|PASS 0.946s|PASS 0.384s|
|test_cases.py|Cases.test_R15_10_first|PASS 0.687s|PASS 0.318s|
|test_cases.py|Cases.test_R15_11_natural|PASS 0.655s|PASS 0.303s|
|test_cases.py|Cases.test_R15_12_verdicts|PASS 0.651s|PASS 0.280s|
|test_cases.py|Cases.test_R15_13_report|PASS 0.571s|PASS 0.319s|
|test_cases.py|Cases.test_R15_14_allocation|PASS 0.580s|PASS 0.310s|
|test_cases.py|Cases.test_R17_01_after|PASS 0.743s|PASS 0.326s|
|test_cases.py|Cases.test_R17_02_distinguish|PASS 0.712s|PASS 0.374s|
|test_cases.py|Cases.test_R17_03_decide_by|PASS 0.619s|PASS 0.320s|
|test_cases.py|Cases.test_R17_04_reopen|PASS 0.677s|PASS 0.446s|
|test_cases.py|Cases.test_V93_01_first|PASS 0.487s|PASS 0.340s|
|test_cases.py|Cases.test_V93_02_changed|PASS 0.505s|PASS 0.294s|
|test_cases.py|Cases.test_V93_03_adaptive|PASS 0.463s|PASS 0.408s|
|test_cases.py|Cases.test_V93_04_freedom|PASS 0.502s|PASS 0.532s|
|test_cases.py|Cases.test_V93_05_counts|PASS 0.506s|PASS 0.469s|
|test_cases.py|Cases.test_V93_06_branch|PASS 0.477s|PASS 0.346s|
|test_cases.py|Cases.test_V93_07_retained|PASS 0.583s|PASS 0.464s|
|test_cases.py|Cases.test_V95_01_percent|PASS 0.518s|PASS 0.402s|
|test_cases.py|Cases.test_V95_02_uniform|PASS 0.534s|PASS 0.398s|
|test_cases.py|Cases.test_V95_03_pool|PASS 0.562s|PASS 0.455s|
|test_cases.py|Cases.test_V95_04_draws|PASS 0.504s|PASS 0.474s|
|test_cases.py|Cases.test_V95_05_override|PASS 0.592s|PASS 0.787s|
|test_cases.py|Cases.test_V97_01_repeat|PASS 0.554s|PASS 0.894s|
|test_cases.py|Cases.test_V97_02_overlap|PASS 0.527s|PASS 0.462s|
|test_cases.py|Cases.test_V97_03_threshold_round|PASS 0.514s|PASS 0.682s|
|test_cases.py|Cases.test_V97_04_raw|PASS 0.450s|PASS 0.720s|
|test_cases.py|Cases.test_V97_05_disputed|PASS 0.501s|PASS 0.592s|
|test_cases.py|Cases.test_V97_06_previous|PASS 0.441s|PASS 0.641s|
|test_cases.py|Cases.test_V98_01_entries|PASS 0.514s|PASS 0.444s|
|test_cases.py|Cases.test_V98_02_takeover|PASS 0.472s|PASS 0.631s|
|test_cases.py|Cases.test_V98_03_saved|PASS 0.439s|PASS 0.392s|
|test_cases.py|Cases.test_V99_included|PASS 0.532s|PASS 0.300s|
|test_cases.py|Cases.test_V100_01_monthly|PASS 0.589s|PASS 0.322s|
|test_cases.py|Cases.test_V100_02_days|PASS 0.894s|PASS 0.421s|
|test_cases.py|Cases.test_V100_03_challenge|PASS 0.542s|PASS 0.480s|
|test_cases.py|Cases.test_V100_04_authorized|PASS 0.512s|PASS 0.404s|
|test_cases.py|Cases.test_V100_05_back|PASS 0.978s|PASS 0.777s|
|test_cases.py|Cases.test_V100_06_modified|PASS 1.243s|PASS 0.399s|
|test_cases.py|Cases.test_V100_07_draft|PASS 0.884s|PASS 0.361s|
|test_cases.py|Cases.test_V101_01_layers|PASS 1.082s|PASS 0.309s|
|test_cases.py|Cases.test_V101_02_isolated|PASS 1.107s|PASS 0.336s|
|test_cases.py|Cases.test_V101_03_hidden|PASS 0.900s|PASS 0.408s|
|test_cases.py|Cases.test_V102_01_changes|PASS 1.055s|PASS 0.295s|
|test_cases.py|Cases.test_V102_02_at_one|PASS 1.126s|PASS 0.370s|
|test_cases.py|Cases.test_V102_03_changes|PASS 0.806s|PASS 0.252s|
|test_cases.py|Cases.test_V102_04_resume|PASS 0.794s|PASS 0.290s|
|test_cases.py|Cases.test_V103_01_same_change|PASS 0.911s|PASS 0.379s|
|test_cases.py|Cases.test_V103_02_then|PASS 0.857s|PASS 0.341s|
|test_cases.py|Cases.test_V103_03_now|PASS 0.815s|PASS 0.305s|
|test_cases.py|Cases.test_V103_04_saved|PASS 0.802s|PASS 0.400s|
|test_cases.py|Cases.test_V104_01_counts|PASS 0.831s|PASS 0.379s|
|test_cases.py|Cases.test_V104_02_trace|PASS 1.027s|PASS 0.420s|
|test_cases.py|Cases.test_V104_03_endings|PASS 0.848s|PASS 0.339s|
|test_cases.py|Cases.test_V104_04_gaps|PASS 0.767s|PASS 0.308s|
|test_cases.py|Cases.test_V104_05_revision|PASS 0.698s|PASS 0.300s|
|test_cases.py|Cases.test_V105_01_then|PASS 0.662s|PASS 0.327s|
|test_cases.py|Cases.test_V105_02_now|PASS 0.789s|PASS 0.327s|
|test_cases.py|Cases.test_V105_03_natural|PASS 0.688s|PASS 0.328s|
|test_cases.py|Cases.test_V105_04_natural|PASS 0.722s|PASS 0.245s|
|test_cases.py|Cases.test_V105_05_expensive|PASS 0.609s|PASS 0.319s|
|test_cases.py|Cases.test_V105_06_takeover|PASS 0.704s|PASS 0.302s|
|test_cases.py|Cases.test_V106_01_evidence|PASS 0.879s|PASS 0.397s|
|test_cases.py|Cases.test_V106_02_method|PASS 0.723s|PASS 0.307s|
|test_cases.py|Cases.test_V106_03_model|PASS 0.754s|PASS 0.332s|
|test_cases.py|Cases.test_V106_04_findings|PASS 0.708s|PASS 0.377s|
|test_cases.py|Cases.test_V106_05_original|PASS 0.557s|PASS 0.357s|
|test_cases.py|Cases.test_V107_01_modes|PASS 0.473s|PASS 0.344s|
|test_cases.py|Cases.test_V107_02_initial|PASS 0.704s|PASS 0.320s|
|test_cases.py|Cases.test_V107_03_prediction_first|PASS 0.536s|PASS 0.295s|
|test_cases.py|Cases.test_V107_04_grouped|PASS 0.528s|PASS 0.413s|
|test_cases.py|Cases.test_V107_05_read_later|PASS 0.524s|PASS 0.256s|
|test_cases.py|Cases.test_V108_01_verdicts|PASS 0.443s|PASS 0.272s|
|test_cases.py|Cases.test_V108_02_verdicts|PASS 0.513s|PASS 0.390s|
|test_cases.py|Cases.test_V108_03_unknown|PASS 0.552s|PASS 0.521s|
|test_cases.py|Cases.test_V108_04_isolation|PASS 0.442s|PASS 0.499s|
|test_cases.py|Cases.test_V108_05_branch|PASS 0.469s|PASS 0.303s|
|test_cases.py|Cases.test_V108_06_remaining|PASS 0.460s|PASS 0.345s|
|test_cases.py|Cases.test_V110_01_distinguish|PASS 0.589s|PASS 0.448s|
|test_cases.py|Cases.test_V110_02_retained|PASS 0.596s|PASS 0.382s|
|test_cases.py|Cases.test_V110_03_destinations|PASS 0.537s|PASS 0.388s|
|test_cases.py|Cases.test_V110_04_waiting|PASS 0.579s|PASS 0.355s|
|test_cases.py|Cases.test_V110_05_defer|PASS 0.528s|PASS 0.367s|
|test_cases.py|Cases.test_V111_01_reviews|PASS 0.507s|PASS 0.282s|
|test_cases.py|Cases.test_V111_02_sealed|PASS 0.472s|PASS 0.311s|
|test_cases.py|Cases.test_V111_03_reply|PASS 0.489s|PASS 0.321s|
|test_cases.py|Cases.test_V111_04_absent|PASS 0.555s|PASS 0.343s|
|test_cases.py|Cases.test_V111_05_unsupported|PASS 0.470s|PASS 0.324s|
|test_cases.py|Cases.test_V111_06_changed|PASS 0.531s|PASS 0.334s|
|test_cases.py|Cases.test_V111_07_old|PASS 0.508s|PASS 0.352s|
|test_cases.py|Cases.test_V112_stale|PASS 0.687s|PASS 0.351s|
|test_cases.py|Cases.test_V219_01_other_label|PASS 0.560s|PASS 0.300s|
|test_cases.py|Cases.test_V219_02_after|PASS 0.633s|PASS 0.267s|
|test_cases.py|Cases.test_V219_03_figures|PASS 0.509s|PASS 0.276s|
|test_cases.py|Cases.test_V219_04_leak|PASS 0.559s|PASS 0.287s|
|test_cases.py|Cases.test_V219_05_reopen|PASS 0.533s|PASS 0.380s|
|test_cases.py|Cases.test_V219_06_placeholder|PASS 0.446s|PASS 0.311s|
|test_cases.py|Cases.test_V292_units|PASS 0.513s|PASS 0.406s|
|test_cases.py|Cases.test_V294_reopen|PASS 0.483s|PASS 0.501s|
|test_cases.py|Cases.test_C01_owner|PASS 0.534s|PASS 0.398s|
|test_cases.py|Cases.test_C02_detail|PASS 0.534s|PASS 0.287s|
|test_cases.py|Cases.test_C03_requests|PASS 0.535s|PASS 0.265s|
|test_cases.py|Cases.test_C04_fields|PASS 0.464s|PASS 0.344s|
|test_cases.py|Cases.test_C05_locks|PASS 0.552s|PASS 0.271s|
|test_cases.py|Cases.test_C06_old_only|PASS 0.521s|PASS 0.290s|
|test_cases.py|Cases.test_C07_summary|PASS 0.480s|PASS 0.271s|
|test_cases.py|Cases.test_C08_cell|PASS 0.660s|PASS 0.240s|
|test_cases.py|Cases.test_C09_start|PASS 0.588s|PASS 0.295s|
|test_cases.py|Cases.test_C10_cost|PASS 0.541s|PASS 0.285s|
|test_cases.py|Cases.test_C11_dropped|PASS 0.481s|PASS 0.436s|
|test_cases.py|Cases.test_C12_first|PASS 0.470s|PASS 0.267s|
|test_cases.py|Cases.test_C13_attention|PASS 0.672s|PASS 0.245s|
|test_cases.py|Cases.test_C14_saved|PASS 0.470s|PASS 0.229s|
|test_cases.py|Cases.test_C15_matched|PASS 0.522s|PASS 0.220s|
|test_cases.py|Cases.test_C16_split_opinions|PASS 0.534s|PASS 0.225s|
|test_cases.py|Cases.test_D_same_request_id_dispatch_void_recover_requests|PASS 0.648s|PASS 0.364s|
|test_cases.py|Cases.test_D_refusal_and_sweep_interrupted_owner_owner|PASS 0.669s|PASS 0.341s|
|test_cases.py|Cases.test_D_only_similar_similar|PASS 0.594s|PASS 0.254s|
|test_cases.py|Cases.test_D_ding_extra_event_private_equal|PASS 0.498s|PASS 0.227s|
|test_cases.py|Cases.test_D_share_revoked_after_approval_effects|PASS 0.617s|PASS 0.363s|
|test_cases.py|Cases.test_D_rule_on_two_datasets_and_two_forks_targets|PASS 0.594s|PASS 0.354s|
|test_cases.py|Cases.test_D_six_borrow_kinds_1_copy_definition|PASS 0.664s|PASS 0.319s|
|test_cases.py|Cases.test_D_six_borrow_kinds_2_edit_definition|PASS 0.861s|PASS 0.328s|
|test_cases.py|Cases.test_D_six_borrow_kinds_3_stop_definition|PASS 0.629s|PASS 0.270s|
|test_cases.py|Cases.test_D_six_borrow_kinds_4_copy_ruleset|PASS 0.550s|PASS 0.355s|
|test_cases.py|Cases.test_D_six_borrow_kinds_5_edit_ruleset|PASS 0.672s|PASS 0.345s|
|test_cases.py|Cases.test_D_six_borrow_kinds_6_stop_ruleset|PASS 0.676s|PASS 0.339s|
|test_cases.py|Cases.test_D_six_borrow_kinds_7_copy_measure|PASS 0.829s|PASS 0.363s|
|test_cases.py|Cases.test_D_six_borrow_kinds_8_edit_measure|PASS 0.660s|PASS 0.349s|
|test_cases.py|Cases.test_D_six_borrow_kinds_9_stop_measure|PASS 0.729s|PASS 0.315s|
|test_cases.py|Cases.test_D_six_borrow_kinds_10_copy_judgment_event|PASS 0.676s|PASS 0.361s|
|test_cases.py|Cases.test_D_six_borrow_kinds_11_edit_judgment_event|PASS 0.540s|PASS 0.303s|
|test_cases.py|Cases.test_D_six_borrow_kinds_12_stop_judgment_event|PASS 0.552s|PASS 0.353s|
|test_cases.py|Cases.test_D_six_borrow_kinds_13_copy_script|PASS 0.756s|PASS 0.387s|
|test_cases.py|Cases.test_D_six_borrow_kinds_14_edit_script|PASS 0.719s|PASS 0.239s|
|test_cases.py|Cases.test_D_six_borrow_kinds_15_stop_script|PASS 0.672s|PASS 0.338s|
|test_cases.py|Cases.test_D_six_borrow_kinds_16_copy_claim|PASS 0.592s|PASS 0.255s|
|test_cases.py|Cases.test_D_six_borrow_kinds_17_edit_claim|PASS 0.759s|PASS 0.355s|
|test_cases.py|Cases.test_D_six_borrow_kinds_18_stop_claim|PASS 0.703s|PASS 0.468s|
|test_cases.py|Cases.test_D_supported_plus_insufficient_partial|PASS 0.712s|PASS 0.317s|
|test_cases.py|Cases.test_D_late_arrived_at_at_one|PASS 0.455s|PASS 0.242s|
|test_cases.py|Cases.test_D_one_slot_two_grants_registrations|PASS 0.588s|PASS 0.286s|
|test_cases.py|Cases.test_D_restore_record_without_selection_setup|PASS 0.651s|PASS 0.312s|
|test_cases.py|Cases.test_D_original_decision_not_deletion_human|PASS 0.790s|PASS 0.239s|
|test_cases.py|Cases.test_D_missed_judgment_in_scope_scope|PASS 0.576s|PASS 0.268s|
|test_cases.py|Cases.test_D_no_opening_judgment_opening|PASS 0.555s|PASS 0.227s|
|test_cases.py|Cases.test_D_other_arm_summary_received_foreign|PASS 0.490s|PASS 0.246s|
|test_cases.py|Cases.test_D_two_destinations_in_sequence_destinations|PASS 0.551s|PASS 0.264s|
|test_cases.py|Cases.test_D_pair_after_deadline_change_reuse|PASS 0.636s|PASS 0.283s|
|test_census.py|Census.test_census|PASS 2.480s|PASS 1.195s|
|test_census.py|Census.test_isolated_30|PASS 12.808s|PASS 6.718s|
|test_contract.py|Contract.test_inventory|PASS 1.682s|PASS 0.523s|
|test_contract.py|Contract.test_fields|PASS 3.885s|PASS 0.780s|
|test_contract.py|Contract.test_cross_fields|PASS 13.130s|PASS 3.522s|
|test_contract.py|Contract.test_state_faults|PASS 20.297s|PASS 6.169s|
|test_contract.py|Contract.test_rights_and_recovery|PASS 0.039s|PASS 0.042s|
|test_contract.py|Contract.test_guarded_release|PASS 0.084s|PASS 0.020s|
|test_contract.py|Contract.test_invalid_borrow_and_uncredited_results|PASS 0.021s|PASS 0.022s|
|test_contract.py|Contract.test_slot_recovery|PASS 0.021s|PASS 0.000s|
|test_contract.py|Contract.test_candidate_key_and_tie|PASS 0.138s|PASS 0.017s|
|test_contract.py|Contract.test_reordered|PASS 0.018s|PASS 0.037s|
|test_fixture.py|Fixture.test_step_order|PASS 0.204s|PASS 0.225s|
|test_fixture.py|Fixture.test_ineligible|PASS 0.347s|PASS 0.230s|
|test_fixture.py|Fixture.test_inconsistent_share|PASS 0.248s|PASS 0.221s|
|test_fixture.py|Fixture.test_unlisted_ref|PASS 0.235s|PASS 0.160s|
|test_fixture.py|Fixture.test_no_falsifier|PASS 0.224s|PASS 0.210s|
|test_fixture.py|Fixture.test_ji_binding|PASS 0.236s|PASS 0.169s|
|test_fixture.py|Fixture.test_live|PASS 98.291s|PASS 105.235s|
|test_fixture.py|Fixture.test_twins|PASS 8.727s|PASS 5.915s|
|test_fixture.py|Fixture.test_zero_write_and_regenerate|PASS 2.576s|PASS 1.566s|
|test_fixture.py|Fixture.test_pcg|PASS 1.055s|PASS 1.560s|
|test_fixture.py|Fixture.test_other_inputs|PASS 0.015s|PASS 0.013s|

## 真實 P01 入口與合成資料

每份清單在專屬暫存目錄執行 ariadne baseline run。成功者執行 ariadne baseline compare，逐欄比對另外產生的數值、樣本與腳本產物。以下兩版使用相同命令，ID 各自產生。空樣本的 CLI 和腳本都應退出 1，stderr 為 synthetic empty sample。P03 的基準對照另以 branch propose 測試缺選區，退出 2，回報「提案范围不符」。沒有 derivation 或己的重估。表中比對欄依次列 compare 退出碼與 reproduced。

|序|研究|情境|3.9 運行 ID|3.12 運行 ID|兩版退出碼及 run.json|比對|
|---|---|---|---|---|---|---|
|1|乙|更正前|20261221T121524.645767000Z-7BVH3ZB7XIYNS5NIFWHDTC3N7X|20261221T121846.151808000Z-GSCOFEHDPUHQ3SIAG4BE2A2LIB|0 succeeded|0 true|
|2|乙|更正後|20261221T121527.043494000Z-VXX4GHD5CCDE4YUDQTJKZYXKXJ|20261221T121847.909445000Z-X3KXL6IWGVAT6IRB3DZIA3HI3V|0 succeeded|0 true|
|3|戊|更正前|20261221T121528.887574000Z-QGPUIVHBMHKEKB33HPUTH4QATM|20261221T121850.315845000Z-Z5ESKPRPKS35Z25KB5EBG2UHRG|0 succeeded|0 true|
|4|戊|更正後|20261221T121530.620658000Z-X4YKZTCWZ4BIPMF3AO7FCPNCVF|20261221T121853.250480000Z-ZKAEQVPHLSKZARG4B5NO3FQZDJ|0 succeeded|0 true|
|5|甲|V97 重複|20261221T121533.577693000Z-TZ7KPRB3AQU7JCFH2DJHPGXY4Q|20261221T121856.724052000Z-HSYYM747QCQJYAF6DFW6HI2UMH|0 succeeded|0 true|
|6|甲|V97 重複|20261221T121535.282006000Z-VRQWARTQ562BJZWJGM6ZYAQL3C|20261221T121859.208823000Z-H5QE5ICTNDYYDGNC7KUF6USI6S|0 succeeded|0 true|
|7|甲|V97 重複|20261221T121537.000623000Z-EDMQJ7PT6W2776J3OSPEGQRFFH|20261221T121901.396207000Z-CW3WMI54Z5JDR3GX5FXZAFFXBM|0 succeeded|0 true|
|8|甲|V97 重複|20261221T121538.906706000Z-JRQHMZKZEQ7AKLLOMZSQYO533L|20261221T121903.630374000Z-ELQI3EUDUKKJUVQ2TRC325RTTE|0 succeeded|0 true|
|9|甲|V97 重複|20261221T121541.207398000Z-ESYBSIY4ZU3NXQBGUTG75AAZMW|20261221T121906.051549000Z-2XOUFXE6MZIQVATWHVLTYJZFEM|0 succeeded|0 true|
|10|甲|V97 重複|20261221T121543.460942000Z-SMPIFXM3H7NDLXJM77DMIKQZ6J|20261221T121908.648865000Z-MRHAO5EV24FZRNODIPDGGXCFFF|0 succeeded|0 true|
|11|甲|V97 重複|20261221T121545.388664000Z-XU3JCRD4SGEUQSBCQYM4Q45I77|20261221T121911.843681000Z-M4ZMECDVQPXPB364JYESM6IWSG|0 succeeded|0 true|
|12|甲|V97 重複|20261221T121547.446610000Z-4NHLCXQ43D5MACI3V3PYCR7PV6|20261221T121914.315561000Z-46AUDZ2U27VNZRUJBJBTPICNV3|0 succeeded|0 true|
|13|甲|V97 重複|20261221T121549.863570000Z-TJYUCIJQ2O56FMRXO7H2CPZAL7|20261221T121916.209723000Z-LOZWDKA6SZPRTRLSTNRIB7K3TD|0 succeeded|0 true|
|14|甲|V97 重複|20261221T121552.017551000Z-DLUY4LOMQREDIFMV3OYO5KG4T7|20261221T121918.339569000Z-FDVNUMSZI4RG73XUEWT6WVVHRG|0 succeeded|0 true|
|15|甲|V97 重複|20261221T121553.898654000Z-FBUX3QGZXQY2GEZ6AFGUBRS2YK|20261221T121920.484519000Z-7YBUJ7SY5CNLN4Q7MCUFE7JSMU|0 succeeded|0 true|
|16|甲|V97 重複|20261221T121555.629780000Z-3VS6M7RRVMXUL3EPUM47O7RCZN|20261221T121922.303531000Z-Q36BIYQHMAJK3LFMTTHZMIYNQC|0 succeeded|0 true|
|17|甲|V97 重複|20261221T121557.943605000Z-2PL4HA6NYBTJFKO4ULWRV7BBFV|20261221T121923.989682000Z-3WLGDIPLYY3ONPGJ5CAUOGAF5B|0 succeeded|0 true|
|18|甲|V97 重複|20261221T121559.642732000Z-GJBCQR3A6U7MTUQNQQ53O2MXTZ|20261221T121925.974597000Z-D3YEBHD272BWPJQ75ONO537QFL|0 succeeded|0 true|
|19|甲|V97 重複|20261221T121601.480717000Z-ULG2Y46TWZIMLENAGTPVZ5LI5G|20261221T121928.589570000Z-QLBJFK4MVIOA4DVZMXWO5RX5MM|0 succeeded|0 true|
|20|甲|V97 重複|20261221T121603.617829000Z-BVH6NHZ5WPOZKLKNS25RWQ3T35|20261221T121930.553340000Z-2OFL5IZ3M7FQYASNWZHBGIIPLF|0 succeeded|0 true|
|21|甲|V97 重複|20261221T121605.849535000Z-K55O6MUBUUSJZW26WQQVRVZHQO|20261221T121932.350023000Z-EB7PLW45IEWXSXEZDMXBFY4Q6M|0 succeeded|0 true|
|22|甲|V97 重複|20261221T121607.887907000Z-PHNSU4CMHPYTNWX7TKBWKV462F|20261221T121934.327082000Z-LNJMZKH5QHYNV45MDAJY2LL5YF|0 succeeded|0 true|
|23|甲|V97 重複|20261221T121609.513646000Z-PR6KHREMTW65J2GKIOEUOUV6BZ|20261221T121936.747938000Z-ANYLYH772JU5T42JDABB6QVUIO|0 succeeded|0 true|
|24|甲|V97 重複|20261221T121611.677695000Z-O6BKHVGTJM5DPRN7ORVTW5NW6B|20261221T121938.862735000Z-4FT6CIJ7UGMMVJ2TWS5BZFTR6J|0 succeeded|0 true|
|25|乙|V97 平台|20261221T121613.459521000Z-LGECFO6UJOHZD4R24B2Y5NRIC4|20261221T121940.762246000Z-EPPQ2SWIDSA6EPB3TC7ZLM2NQO|0 succeeded|0 true|
|26|乙|V97 平台|20261221T121616.124689000Z-DFLWFN7R6CGHLHO22WUVPLSIIT|20261221T121942.585963000Z-P47CVX42DWXKGW4RUCXKHRP5BI|0 succeeded|0 true|
|27|乙|V97 平台|20261221T121617.660892000Z-KAABERMYYVN7ROS7OC5YDJLV42|20261221T121944.600549000Z-D2KTUTROZCHRVWIVRDQZ5R6WTS|0 succeeded|0 true|
|28|乙|V97 平台|20261221T121619.253721000Z-TI2LZYQM2QUF5ZUSFCZUC2CXTU|20261221T121946.677971000Z-KB7PHQDKEWM2BBVVEHQRT2L32D|0 succeeded|0 true|
|29|丙|V97 補入|20261221T121620.939964000Z-C7L3X3UISHS7FKSWXRBDNLKRSH|20261221T121948.833782000Z-OBFO254AZEIS3EA2WEUJNU22MS|0 succeeded|0 true|
|30|丙|V97 補入|20261221T121623.096155000Z-CFQEKIKVUSOSXGUJXKQGJCGNAV|20261221T121951.144494000Z-NSGMXQS7PW6A4ZCMSJM7S4QM4M|0 succeeded|0 true|
|31|丙|V97 補入|20261221T121625.251811000Z-MM6XMYGO523AR6BH3TZS2B2P6U|20261221T121954.320351000Z-4LYUI5BZTOTBCGWD5VS2VXPAXR|0 succeeded|0 true|
|32|丙|V97 補入|20261221T121627.426536000Z-W3XEOFV2CHLBCEAS7AP4RN534Y|20261221T121956.599577000Z-TIHQE62HVVYTHRR2Q2XTTP5YDX|0 succeeded|0 true|
|33|丙|V97 補入|20261221T121629.310812000Z-4X72MSDRQA542PEZGORU677PZC|20261221T121958.832738000Z-YJ7O6V6KRUMRW3YKHNEDAGFF74|0 succeeded|0 true|
|34|丙|V97 補入|20261221T121631.366516000Z-IKHCIFONSRSGUKK2DJUF2IDZQC|20261221T122001.104814000Z-RU6VTMFAFTYIKTVF2XER3EVTRF|0 succeeded|0 true|
|35|丙|V97 補入|20261221T121633.570575000Z-HSIS7OUDP3CIJH44RSEDZ5ZKOX|20261221T122002.836692000Z-LBIY2E5RSURXEAXRS5SZLJDCU7|0 succeeded|0 true|
|36|丙|V97 補入|20261221T121635.409490000Z-Q7B6AROQHB6BT23H3ENGGI2DE7|20261221T122004.817682000Z-XEFZ666K5WBGDJGMFVJK5BS3A7|0 succeeded|0 true|
|37|甲|V104 固定|20261221T121637.500859000Z-RXA4YEYW2SVXYCKS6E5QGXLBKI|20261221T122007.034637000Z-HYNJTST347XZZLAD2S4GCOOSWM|0 succeeded|0 true|
|38|甲|V104 改變|20261221T121639.548709000Z-M6QYGXRDKIHIPG7SIRDU4CO63J|20261221T122008.749336000Z-SRNLYLSNRO6KRXW74N7O47EDOS|0 succeeded|0 true|
|39|甲|V104 固定|20261221T121641.958677000Z-LCJE6EKCKRCVNY6AY7OK53SQ5M|20261221T122010.679533000Z-O2EUJVGAXE4GDMCTYNQPBMOGCA|0 succeeded|0 true|
|40|甲|V104 改變|20261221T121643.758679000Z-IK5NIGUVIRKACZ5VZCUSSYEOKW|20261221T122012.745571000Z-JBNLBAYEOB5BFMD743L443JDTC|0 succeeded|0 true|
|41|甲|空樣本|20261221T121645.304491000Z-SO6FDQNU7YPGLMGHFZEETVIE2D|20261221T122014.701385000Z-P7FE7P5LKV4V4E6RWMOKOKLXPN|1 failed|未比較|
|42|P03|缺選區對照|20261221T121649.338540000Z-B2RKL5FJ7NLAENIX4STVKGDURR|20261221T122018.105710000Z-ZERB64HLV5YVWEXTB6VP5KS7OB|0 succeeded|0 true|

## 語義普查

兩版各自執行，數字依次為總數、語義拒絕、結論改變、允許、存活、未具名例外。

    share.json 總數、語義拒絕、結論改變、允許、存活、未具名例外 341 341 0 0 0 0
    atlas.json 總數、語義拒絕、結論改變、允許、存活、未具名例外 290 271 19 0 0 0
    explore.json 總數、語義拒絕、結論改變、允許、存活、未具名例外 122 122 0 0 0 0
    retro.json 總數、語義拒絕、結論改變、允許、存活、未具名例外 254 254 0 0 0 0
    paper.json 總數、語義拒絕、結論改變、允許、存活、未具名例外 148 148 0 0 0 0
    contract.json 總數、語義拒絕、結論改變、允許、存活、未具名例外 5339 5339 0 0 0 0
    expected.json 總數、語義拒絕、結論改變、允許、存活、未具名例外 380 380 0 0 0 0
    TOTAL 總數、語義拒絕、結論改變、允許、存活、未具名例外 6874 6855 19 0 0 0

## 待整合者確認的回應封套

以下 49 個寫入與 33 個命令列映射在 0B、0A、0、1–8 未找到完整成功回應封套。response_schema.unspecified 限於這個缺口。輸入欄位、核權清單、確認要求與跨研究可見欄位仍逐操作核對。

|HTTP|命令列|
|---|---|
|POST /v1/share/enable|ariadne share enable|
|POST /v1/share/owners|ariadne share assign|
|POST /v1/share/grants|ariadne share grant|
|POST /v1/share/grants/{id}/revoke|ariadne share revoke|
|POST /v1/share/excerpts|ariadne share excerpt|
|POST /v1/share/links|ariadne share link|
|POST /v1/share/links/{id}/decide|—|
|POST /v1/share/borrows|ariadne share borrow|
|POST /v1/share/borrows/{id}/fork|—|
|POST /v1/share/borrows/{id}/check|ariadne share check|
|POST /v1/share/propagations|ariadne share propagate|
|POST /v1/share/propagations/{id}/replacement|—|
|POST /v1/share/propagations/{id}/continue|—|
|POST /v1/share/incoming/{target_id}/accept|—|
|POST /v1/share/incoming/{target_id}/keep|—|
|POST /v1/share/incoming/{target_id}/rerun|—|
|POST /v1/maps|ariadne map save|
|POST /v1/maps/universes|—|
|POST /v1/maps/{id}/snapshot|ariadne map snapshot|
|POST /v1/explorations|ariadne explore preview、ariadne explore confirm|
|POST /v1/explorations/{id}/dispatch|ariadne explore dispatch|
|POST /v1/explorations/{id}/fill|ariadne explore fill|
|POST /v1/explorations/{id}/replace|ariadne explore replace|
|POST /v1/explorations/{id}/stop|ariadne explore stop|
|POST /v1/explorations/suggestions/{sid}/accept|—|
|POST /v1/explorations/suggestions/{sid}/modify|—|
|POST /v1/explorations/suggestions/{sid}/reject|—|
|POST /v1/retro|ariadne retro new|
|POST /v1/retro/reopen|ariadne retro reopen|
|POST /v1/retro/cuts|ariadne retro cuts|
|POST /v1/retro/mechanisms|ariadne retro mechanism|
|POST /v1/retro/mechanisms/{id}/decide|—|
|POST /v1/retro/{id}/origin|ariadne retro origin|
|POST /v1/retro/{id}/arms/{arm}/start|ariadne retro start|
|POST /v1/retro/{id}/arms/{arm}/forecast|ariadne retro forecast|
|POST /v1/retro/{id}/arms/{arm}/judge|ariadne retro judge|
|POST /v1/retro/{id}/arms/{arm}/advance|ariadne retro advance|
|POST /v1/retro/{id}/arms/{arm}/revise|ariadne retro revise|
|POST /v1/retro/{id}/arms/{arm}/skip|ariadne retro skip|
|POST /v1/retro/{id}/arms/{arm}/finish|ariadne retro finish|
|POST /v1/retro/{id}/arms/{arm}/score|ariadne retro score|
|POST /v1/retro/{id}/groups|ariadne retro group|
|POST /v1/retro/{id}/arms/natural/needs|ariadne retro need|
|POST /v1/retro/{id}/arms/natural/needs/{nid}/decide|—|
|POST /v1/retro/{id}/arms/natural/needs/{nid}/receive|—|
|POST /v1/papers/{id}/structures|ariadne paper structure|
|POST /v1/papers/{id}/structures/{sid}/reviews|—|
|POST /v1/papers/{id}/structures/{sid}/responses|—|
|POST /v1/papers/{id}/structures/{sid}/choose|—|

## CI 與既有樣例

獨立執行本次新增入口，空 TMPDIR 下正常執行收集到 188 筆紀錄，其中 187 筆為必跑身份。另在兩個暫存副本情境中驗證非零退出。未執行完整 make ci。

|情境|退出碼|實際訊息|
|---|---|---|
|正常|0|PASS synthetic P14 mandatory 187|
|更改覆蓋分子|1|FAIL expected.json.atlas.coverage.0 derived value 8 differs from 9|
|延後項擅改 pass|1|FAIL R15.08/real_helper deferred|

既有樣例於原始 HEAD 的專屬暫存副本，逐檔以 /usr/bin/python3 -I 加 -v 執行。

|路徑|退出碼|PASS|秒|
|---|---|---|---|
|p01-synthetic/test_fixture.py|0|4|0.483|
|p02-three-maps/test_fixture.py|0|19|19.664|
|p03-bounds/test_bounds.py|0|1|0.004|
|p04-agents/test_agents.py|0|18|25.485|
|p05-resume/test_resume.py|0|20|115.992|
|p06-app/test_app.py|0|12|128.232|
|p07-app/test_app.py|0|5|60.310|
|p07-deliberation/test_deliberation.py|0|7|9.248|
|p10-literature/test_acceptance.py|0|14|16.412|
|p10-literature/test_census.py|0|1|10.795|
|p10-literature/test_fixture.py|0|7|40.154|
|p10-literature/test_numbers.py|0|2|0.000|
|p10-literature/test_premises.py|0|17|6.314|
|p10-literature/test_revision.py|0|16|23.447|

## 乙與戊的封存綁定

本機記錄按上表編號對應，Ref 的 kind 為 run，version 為 0。摘要來自封存 run.json，臨時工作區已隨測試釋放。己未派發，彙總 not_run，階段為待授權。

|版本|研究|狀態|序|占比|run.json SHA-256|
|---|---|---|---|---|---|
|3.9|乙|changed|1|0.5|1a20370a266e6c0e07c78619fbf27daaffc80c13ad92ceda284f6d139b657339|
|3.9|乙|changed|2|1.0|c222c155ffc0f6f1b127aea1dcecf07c8fa96078dabb1eb77000c49262e25448|
|3.9|戊|unchanged|3|0.5|5d84169820709402db2d602f155c54327e596ab78aecc0141f611898d35d4ffb|
|3.9|戊|unchanged|4|0.5|329ad5f6b254c8d4e51f8fc971d1222a9c6ea3169c04863e0161dee7001a9d7d|
|3.12|乙|changed|1|0.5|5de6b59322d0485980f98bbfaa82749e18566c17a3ec0b967cf769d29b175805|
|3.12|乙|changed|2|1.0|212716136d36670750f5c56d1b307077932ce20303f2523774ce6840806294b1|
|3.12|戊|unchanged|3|0.5|9aa5abd22eda1225a3fc73e5572702a54e72fbed643d627e442bd983a709ecd7|
|3.12|戊|unchanged|4|0.5|772d6bfcad54dfea3aef9842ea49bb8382e34d04f3583907d8b3a9e01a880a91|
