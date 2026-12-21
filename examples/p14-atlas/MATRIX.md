# 合成 P14 測試身份與斷言

fixture 為本輪執行的合成反例。core 與 e2e 為擬定身份，全部 pending。

|子項|負責|類型|套件或檔案|測試名|輸入與斷言|
|---|---|---|---|---|---|
|R04.14|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_R04_14_visible|share.json → share.visible 可見研究限乙|
|R04.14|S|core|github.com/Institute-of-Agent-Life/Ariadne/internal/share|TestP14_R04_14_visible|share.json → share.visible 可見研究限乙|
|R04.14|D|e2e|desktop/e2e/p14-share.spec.ts|P14 R04.14 可見研究限乙|share.json → share.visible 可見研究限乙|
|R06.15|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_R06_15_other_label|share.json → share.other_label 共用資料時乙的標籤不變|
|R06.15|S|core|github.com/Institute-of-Agent-Life/Ariadne/internal/share|TestP14_R06_15_other_label|share.json → share.other_label 共用資料時乙的標籤不變|
|R06.15|D|e2e|desktop/e2e/p14-share.spec.ts|P14 R06.15 共用資料時乙的標籤不變|share.json → share.other_label 共用資料時乙的標籤不變|
|R07.15|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_R07_15_propagation|share.json → share.propagation 乙變戊不變己待授權丙受限|
|R07.15|S|core|github.com/Institute-of-Agent-Life/Ariadne/internal/share|TestP14_R07_15_propagation|share.json → share.propagation 乙變戊不變己待授權丙受限|
|R07.15|D|e2e|desktop/e2e/p14-share.spec.ts|P14 R07.15 乙變戊不變己待授權丙受限|share.json → share.propagation 乙變戊不變己待授權丙受限|
|R08.14|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_R08_14_similar|share.json → share.similar 只有相似用途不可讀全文|
|R08.14|S|core|github.com/Institute-of-Agent-Life/Ariadne/internal/share|TestP14_R08_14_similar|share.json → share.similar 只有相似用途不可讀全文|
|R08.14|D|e2e|desktop/e2e/p14-share.spec.ts|P14 R08.14 只有相似用途不可讀全文|share.json → share.similar 只有相似用途不可讀全文|
|R15.01|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_R15_01_presets|atlas.json → atlas.presets 三個預設圖|
|R15.01|A|core|github.com/Institute-of-Agent-Life/Ariadne/internal/atlas|TestP14_R15_01_presets|atlas.json → atlas.presets 三個預設圖|
|R15.01|D|e2e|desktop/e2e/p14-atlas.spec.ts|P14 R15.01 三個預設圖|atlas.json → atlas.presets 三個預設圖|
|R15.02|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_R15_02_dynamic|atlas.json → atlas.dynamic 新值納入與待確認分列|
|R15.02|A|core|github.com/Institute-of-Agent-Life/Ariadne/internal/atlas|TestP14_R15_02_dynamic|atlas.json → atlas.dynamic 新值納入與待確認分列|
|R15.02|D|e2e|desktop/e2e/p14-atlas.spec.ts|P14 R15.02 新值納入與待確認分列|atlas.json → atlas.dynamic 新值納入與待確認分列|
|R15.03|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_R15_03_states|atlas.json → atlas.states 十一個目標狀態含門檻未達|
|R15.03|A|core|github.com/Institute-of-Agent-Life/Ariadne/internal/atlas|TestP14_R15_03_states|atlas.json → atlas.states 十一個目標狀態含門檻未達|
|R15.03|D|e2e|desktop/e2e/p14-atlas.spec.ts|P14 R15.03 十一個目標狀態含門檻未達|atlas.json → atlas.states 十一個目標狀態含門檻未達|
|R15.04|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_R15_04_coverage|atlas.json → atlas.coverage 完整目標組合才進分子|
|R15.04|A|core|github.com/Institute-of-Agent-Life/Ariadne/internal/atlas|TestP14_R15_04_coverage|atlas.json → atlas.coverage 完整目標組合才進分子|
|R15.04|D|e2e|desktop/e2e/p14-atlas.spec.ts|P14 R15.04 完整目標組合才進分子|atlas.json → atlas.coverage 完整目標組合才進分子|
|R15.05|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_R15_05_locked|explore.json → explore.locked 必做不被改派|
|R15.05|X|core|github.com/Institute-of-Agent-Life/Ariadne/internal/explore|TestP14_R15_05_locked|explore.json → explore.locked 必做不被改派|
|R15.05|D|e2e|desktop/e2e/p14-explore.spec.ts|P14 R15.05 必做不被改派|explore.json → explore.locked 必做不被改派|
|R15.06|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_R15_06_excess|explore.json → explore.excess 超額拒絕保存|
|R15.06|X|core|github.com/Institute-of-Agent-Life/Ariadne/internal/explore|TestP14_R15_06_excess|explore.json → explore.excess 超額拒絕保存|
|R15.06|D|e2e|desktop/e2e/p14-explore.spec.ts|P14 R15.06 超額拒絕保存|explore.json → explore.excess 超額拒絕保存|
|R15.07|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_R15_07_reads|explore.json → explore.reads 等權不讀計數|
|R15.07|X|core|github.com/Institute-of-Agent-Life/Ariadne/internal/explore|TestP14_R15_07_reads|explore.json → explore.reads 等權不讀計數|
|R15.07|D|e2e|desktop/e2e/p14-explore.spec.ts|P14 R15.07 等權不讀計數|explore.json → explore.reads 等權不讀計數|
|R15.08|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_R15_08_untestable|explore.json → explore.untestable 無檢驗不入候選|
|R15.08|X|core|github.com/Institute-of-Agent-Life/Ariadne/internal/explore|TestP14_R15_08_untestable|explore.json → explore.untestable 無檢驗不入候選|
|R15.08|D|e2e|desktop/e2e/p14-explore.spec.ts|P14 R15.08 無檢驗不入候選|explore.json → explore.untestable 無檢驗不入候選|
|R15.09|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_R15_09_late|retro.json → retro.late 08時補錄不倒填|
|R15.09|R|core|github.com/Institute-of-Agent-Life/Ariadne/internal/retro|TestP14_R15_09_late|retro.json → retro.late 08時補錄不倒填|
|R15.09|G|e2e|desktop/e2e/p14-retro.spec.ts|P14 R15.09 08時補錄不倒填|retro.json → retro.late 08時補錄不倒填|
|R15.10|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_R15_10_first|retro.json → retro.first 三支各自首個差異|
|R15.10|R|core|github.com/Institute-of-Agent-Life/Ariadne/internal/retro|TestP14_R15_10_first|retro.json → retro.first 三支各自首個差異|
|R15.10|G|e2e|desktop/e2e/p14-retro.spec.ts|P14 R15.10 三支各自首個差異|retro.json → retro.first 三支各自首個差異|
|R15.11|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_R15_11_natural|retro.json → retro.natural 需求與放行綁定|
|R15.11|R|core|github.com/Institute-of-Agent-Life/Ariadne/internal/retro|TestP14_R15_11_natural|retro.json → retro.natural 需求與放行綁定|
|R15.11|G|e2e|desktop/e2e/p14-retro.spec.ts|P14 R15.11 需求與放行綁定|retro.json → retro.natural 需求與放行綁定|
|R15.12|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_R15_12_verdicts|retro.json → retro.verdicts 結果與機制分開評分|
|R15.12|R|core|github.com/Institute-of-Agent-Life/Ariadne/internal/retro|TestP14_R15_12_verdicts|retro.json → retro.verdicts 結果與機制分開評分|
|R15.12|G|e2e|desktop/e2e/p14-retro.spec.ts|P14 R15.12 結果與機制分開評分|retro.json → retro.verdicts 結果與機制分開評分|
|R15.13|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_R15_13_report|explore.json → explore.report 停止後仍有重啟條件|
|R15.13|X|core|github.com/Institute-of-Agent-Life/Ariadne/internal/explore|TestP14_R15_13_report|explore.json → explore.report 停止後仍有重啟條件|
|R15.13|D|e2e|desktop/e2e/p14-explore.spec.ts|P14 R15.13 停止後仍有重啟條件|explore.json → explore.report 停止後仍有重啟條件|
|R15.14|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_R15_14_allocation|explore.json → explore.allocation 名額按三二一分配|
|R15.14|X|core|github.com/Institute-of-Agent-Life/Ariadne/internal/explore|TestP14_R15_14_allocation|explore.json → explore.allocation 名額按三二一分配|
|R15.14|D|e2e|desktop/e2e/p14-explore.spec.ts|P14 R15.14 名額按三二一分配|explore.json → explore.allocation 名額按三二一分配|
|R17.01|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_R17_01_after|share.json → share.after 撤權保留片段分開計|
|R17.01|S|core|github.com/Institute-of-Agent-Life/Ariadne/internal/share|TestP14_R17_01_after|share.json → share.after 撤權保留片段分開計|
|R17.01|D|e2e|desktop/e2e/p14-share.spec.ts|P14 R17.01 撤權保留片段分開計|share.json → share.after 撤權保留片段分開計|
|R17.02|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_R17_02_distinguish|paper.json → paper.distinguish 感受同變無法區分|
|R17.02|R|core|github.com/Institute-of-Agent-Life/Ariadne/internal/retro|TestP14_R17_02_distinguish|paper.json → paper.distinguish 感受同變無法區分|
|R17.02|G|e2e|desktop/e2e/p14-retro.spec.ts|P14 R17.02 感受同變無法區分|paper.json → paper.distinguish 感受同變無法區分|
|R17.03|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_R17_03_decide_by|paper.json → paper.decide_by 工期變更重算最遲日期|
|R17.03|R|core|github.com/Institute-of-Agent-Life/Ariadne/internal/retro|TestP14_R17_03_decide_by|paper.json → paper.decide_by 工期變更重算最遲日期|
|R17.03|G|e2e|desktop/e2e/p14-retro.spec.ts|P14 R17.03 工期變更重算最遲日期|paper.json → paper.decide_by 工期變更重算最遲日期|
|R17.04|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_R17_04_reopen|paper.json → paper.reopen 接回同摘要版本|
|R17.04|R|core|github.com/Institute-of-Agent-Life/Ariadne/internal/retro|TestP14_R17_04_reopen|paper.json → paper.reopen 接回同摘要版本|
|R17.04|G|e2e|desktop/e2e/p14-retro.spec.ts|P14 R17.04 接回同摘要版本|paper.json → paper.reopen 接回同摘要版本|
|V93/01|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_V93_01_first|explore.json → explore.first 完成三個首批組合|
|V93/01|X|core|github.com/Institute-of-Agent-Life/Ariadne/internal/explore|TestP14_V93_01_first|explore.json → explore.first 完成三個首批組合|
|V93/01|D|e2e|desktop/e2e/p14-explore.spec.ts|P14 V93/01 完成三個首批組合|explore.json → explore.first 完成三個首批組合|
|V93/02|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_V93_02_changed|explore.json → explore.changed 新證據觸發改排|
|V93/02|X|core|github.com/Institute-of-Agent-Life/Ariadne/internal/explore|TestP14_V93_02_changed|explore.json → explore.changed 新證據觸發改排|
|V93/02|D|e2e|desktop/e2e/p14-explore.spec.ts|P14 V93/02 新證據觸發改排|explore.json → explore.changed 新證據觸發改排|
|V93/03|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_V93_03_adaptive|explore.json → explore.adaptive 依臨界樣本證據調整兩項|
|V93/03|X|core|github.com/Institute-of-Agent-Life/Ariadne/internal/explore|TestP14_V93_03_adaptive|explore.json → explore.adaptive 依臨界樣本證據調整兩項|
|V93/03|D|e2e|desktop/e2e/p14-explore.spec.ts|P14 V93/03 依臨界樣本證據調整兩項|explore.json → explore.adaptive 依臨界樣本證據調整兩項|
|V93/04|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_V93_04_freedom|explore.json → explore.freedom 自由抽中一組|
|V93/04|X|core|github.com/Institute-of-Agent-Life/Ariadne/internal/explore|TestP14_V93_04_freedom|explore.json → explore.freedom 自由抽中一組|
|V93/04|D|e2e|desktop/e2e/p14-explore.spec.ts|P14 V93/04 自由抽中一組|explore.json → explore.freedom 自由抽中一組|
|V93/05|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_V93_05_counts|explore.json → explore.counts 完成六組剩九組|
|V93/05|X|core|github.com/Institute-of-Agent-Life/Ariadne/internal/explore|TestP14_V93_05_counts|explore.json → explore.counts 完成六組剩九組|
|V93/05|D|e2e|desktop/e2e/p14-explore.spec.ts|P14 V93/05 完成六組剩九組|explore.json → explore.counts 完成六組剩九組|
|V93/06|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_V93_06_branch|explore.json → explore.branch 意外可開支|
|V93/06|X|core|github.com/Institute-of-Agent-Life/Ariadne/internal/explore|TestP14_V93_06_branch|explore.json → explore.branch 意外可開支|
|V93/06|D|e2e|desktop/e2e/p14-explore.spec.ts|P14 V93/06 意外可開支|explore.json → explore.branch 意外可開支|
|V93/07|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_V93_07_retained|explore.json → explore.retained 原排序仍可核對|
|V93/07|X|core|github.com/Institute-of-Agent-Life/Ariadne/internal/explore|TestP14_V93_07_retained|explore.json → explore.retained 原排序仍可核對|
|V93/07|D|e2e|desktop/e2e/p14-explore.spec.ts|P14 V93/07 原排序仍可核對|explore.json → explore.retained 原排序仍可核對|
|V95/01|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_V95_01_percent|explore.json → explore.percent 四個正機率合計百分百|
|V95/01|X|core|github.com/Institute-of-Agent-Life/Ariadne/internal/explore|TestP14_V95_01_percent|explore.json → explore.percent 四個正機率合計百分百|
|V95/01|D|e2e|desktop/e2e/p14-explore.spec.ts|P14 V95/01 四個正機率合計百分百|explore.json → explore.percent 四個正機率合計百分百|
|V95/02|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_V95_02_uniform|explore.json → explore.uniform 同一輪各百分之二十五|
|V95/02|X|core|github.com/Institute-of-Agent-Life/Ariadne/internal/explore|TestP14_V95_02_uniform|explore.json → explore.uniform 同一輪各百分之二十五|
|V95/02|D|e2e|desktop/e2e/p14-explore.spec.ts|P14 V95/02 同一輪各百分之二十五|explore.json → explore.uniform 同一輪各百分之二十五|
|V95/03|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_V95_03_pool|explore.json → explore.pool 切換後名單一致|
|V95/03|X|core|github.com/Institute-of-Agent-Life/Ariadne/internal/explore|TestP14_V95_03_pool|explore.json → explore.pool 切換後名單一致|
|V95/03|D|e2e|desktop/e2e/p14-explore.spec.ts|P14 V95/03 切換後名單一致|explore.json → explore.pool 切換後名單一致|
|V95/04|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_V95_04_draws|explore.json → explore.draws 固定種子重現四抽|
|V95/04|X|core|github.com/Institute-of-Agent-Life/Ariadne/internal/explore|TestP14_V95_04_draws|explore.json → explore.draws 固定種子重現四抽|
|V95/04|D|e2e|desktop/e2e/p14-explore.spec.ts|P14 V95/04 固定種子重現四抽|explore.json → explore.draws 固定種子重現四抽|
|V95/05|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_V95_05_override|explore.json → explore.override 保留原抽中改選與執行|
|V95/05|X|core|github.com/Institute-of-Agent-Life/Ariadne/internal/explore|TestP14_V95_05_override|explore.json → explore.override 保留原抽中改選與執行|
|V95/05|D|e2e|desktop/e2e/p14-explore.spec.ts|P14 V95/05 保留原抽中改選與執行|explore.json → explore.override 保留原抽中改選與執行|
|V97/01|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_V97_01_repeat|atlas.json → atlas.repeat 二十次合併為一次|
|V97/01|A、X|core|github.com/Institute-of-Agent-Life/Ariadne/internal/atlas|TestP14_V97_01_repeat|atlas.json → atlas.repeat 二十次合併為一次|
|V97/01|D|e2e|desktop/e2e/p14-atlas.spec.ts|P14 V97/01 二十次合併為一次|atlas.json → atlas.repeat 二十次合併為一次|
|V97/02|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_V97_02_overlap|atlas.json → atlas.overlap 平台重疊一半|
|V97/02|A、X|core|github.com/Institute-of-Agent-Life/Ariadne/internal/atlas|TestP14_V97_02_overlap|atlas.json → atlas.overlap 平台重疊一半|
|V97/02|D|e2e|desktop/e2e/p14-atlas.spec.ts|P14 V97/02 平台重疊一半|atlas.json → atlas.overlap 平台重疊一半|
|V97/03|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_V97_03_threshold_round|atlas.json → atlas.threshold_round 第八批達門檻|
|V97/03|A、X|core|github.com/Institute-of-Agent-Life/Ariadne/internal/atlas|TestP14_V97_03_threshold_round|atlas.json → atlas.threshold_round 第八批達門檻|
|V97/03|D|e2e|desktop/e2e/p14-atlas.spec.ts|P14 V97/03 第八批達門檻|atlas.json → atlas.threshold_round 第八批達門檻|
|V97/04|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_V97_04_raw|atlas.json → atlas.raw 追到第十條|
|V97/04|A、X|core|github.com/Institute-of-Agent-Life/Ariadne/internal/atlas|TestP14_V97_04_raw|atlas.json → atlas.raw 追到第十條|
|V97/04|D|e2e|desktop/e2e/p14-atlas.spec.ts|P14 V97/04 追到第十條|atlas.json → atlas.raw 追到第十條|
|V97/05|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_V97_05_disputed|atlas.json → atlas.disputed 保留平台分歧|
|V97/05|A、X|core|github.com/Institute-of-Agent-Life/Ariadne/internal/atlas|TestP14_V97_05_disputed|atlas.json → atlas.disputed 保留平台分歧|
|V97/05|D|e2e|desktop/e2e/p14-atlas.spec.ts|P14 V97/05 保留平台分歧|atlas.json → atlas.disputed 保留平台分歧|
|V97/06|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_V97_06_previous|atlas.json → atlas.previous 修訂後保留原判斷|
|V97/06|A、X|core|github.com/Institute-of-Agent-Life/Ariadne/internal/atlas|TestP14_V97_06_previous|atlas.json → atlas.previous 修訂後保留原判斷|
|V97/06|D|e2e|desktop/e2e/p14-atlas.spec.ts|P14 V97/06 修訂後保留原判斷|atlas.json → atlas.previous 修訂後保留原判斷|
|V98/01|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_V98_01_entries|atlas.json → atlas.entries 兩入口同一對格子|
|V98/01|A、X|core|github.com/Institute-of-Agent-Life/Ariadne/internal/atlas|TestP14_V98_01_entries|atlas.json → atlas.entries 兩入口同一對格子|
|V98/01|D|e2e|desktop/e2e/p14-atlas.spec.ts|P14 V98/01 兩入口同一對格子|atlas.json → atlas.entries 兩入口同一對格子|
|V98/02|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_V98_02_takeover|atlas.json → atlas.takeover 研究者可接管同一工作|
|V98/02|A、X|core|github.com/Institute-of-Agent-Life/Ariadne/internal/atlas|TestP14_V98_02_takeover|atlas.json → atlas.takeover 研究者可接管同一工作|
|V98/02|D|e2e|desktop/e2e/p14-atlas.spec.ts|P14 V98/02 研究者可接管同一工作|atlas.json → atlas.takeover 研究者可接管同一工作|
|V98/03|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_V98_03_saved|atlas.json → atlas.saved 重開收藏後座標與篩選|
|V98/03|A、X|core|github.com/Institute-of-Agent-Life/Ariadne/internal/atlas|TestP14_V98_03_saved|atlas.json → atlas.saved 重開收藏後座標與篩選|
|V98/03|D|e2e|desktop/e2e/p14-atlas.spec.ts|P14 V98/03 重開收藏後座標與篩選|atlas.json → atlas.saved 重開收藏後座標與篩選|
|V99|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_V99_included|atlas.json → atlas.included 新增兩項只有一項符合|
|V99|A、X|core|github.com/Institute-of-Agent-Life/Ariadne/internal/atlas|TestP14_V99_included|atlas.json → atlas.included 新增兩項只有一項符合|
|V99|D|e2e|desktop/e2e/p14-atlas.spec.ts|P14 V99 新增兩項只有一項符合|atlas.json → atlas.included 新增兩項只有一項符合|
|V100/01|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_V100_01_monthly|explore.json → explore.monthly 既有紀錄按月|
|V100/01|X|core|github.com/Institute-of-Agent-Life/Ariadne/internal/explore|TestP14_V100_01_monthly|explore.json → explore.monthly 既有紀錄按月|
|V100/01|D|e2e|desktop/e2e/p14-explore.spec.ts|P14 V100/01 既有紀錄按月|explore.json → explore.monthly 既有紀錄按月|
|V100/02|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_V100_02_days|explore.json → explore.days 發版日起兩日|
|V100/02|X|core|github.com/Institute-of-Agent-Life/Ariadne/internal/explore|TestP14_V100_02_days|explore.json → explore.days 發版日起兩日|
|V100/02|D|e2e|desktop/e2e/p14-explore.spec.ts|P14 V100/02 發版日起兩日|explore.json → explore.days 發版日起兩日|
|V100/03|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_V100_03_challenge|explore.json → explore.challenge 日窗附反證|
|V100/03|X|core|github.com/Institute-of-Agent-Life/Ariadne/internal/explore|TestP14_V100_03_challenge|explore.json → explore.challenge 日窗附反證|
|V100/03|D|e2e|desktop/e2e/p14-explore.spec.ts|P14 V100/03 日窗附反證|explore.json → explore.challenge 日窗附反證|
|V100/04|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_V100_04_authorized|explore.json → explore.authorized 只有獲准才開支|
|V100/04|X|core|github.com/Institute-of-Agent-Life/Ariadne/internal/explore|TestP14_V100_04_authorized|explore.json → explore.authorized 只有獲准才開支|
|V100/04|D|e2e|desktop/e2e/p14-explore.spec.ts|P14 V100/04 只有獲准才開支|explore.json → explore.authorized 只有獲准才開支|
|V100/05|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_V100_05_back|explore.json → explore.back 連回評論及版本日期|
|V100/05|X|core|github.com/Institute-of-Agent-Life/Ariadne/internal/explore|TestP14_V100_05_back|explore.json → explore.back 連回評論及版本日期|
|V100/05|D|e2e|desktop/e2e/p14-explore.spec.ts|P14 V100/05 連回評論及版本日期|explore.json → explore.back 連回評論及版本日期|
|V100/06|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_V100_06_modified|explore.json → explore.modified 改窗並保留候選|
|V100/06|X|core|github.com/Institute-of-Agent-Life/Ariadne/internal/explore|TestP14_V100_06_modified|explore.json → explore.modified 改窗並保留候選|
|V100/06|D|e2e|desktop/e2e/p14-explore.spec.ts|P14 V100/06 改窗並保留候選|explore.json → explore.modified 改窗並保留候選|
|V100/07|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_V100_07_draft|explore.json → explore.draft 採納只建草稿|
|V100/07|X|core|github.com/Institute-of-Agent-Life/Ariadne/internal/explore|TestP14_V100_07_draft|explore.json → explore.draft 採納只建草稿|
|V100/07|D|e2e|desktop/e2e/p14-explore.spec.ts|P14 V100/07 採納只建草稿|explore.json → explore.draft 採納只建草稿|
|V101/01|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_V101_01_layers|atlas.json → atlas.layers 五層各自狀態|
|V101/01|A|core|github.com/Institute-of-Agent-Life/Ariadne/internal/atlas|TestP14_V101_01_layers|atlas.json → atlas.layers 五層各自狀態|
|V101/01|D|e2e|desktop/e2e/p14-atlas.spec.ts|P14 V101/01 五層各自狀態|atlas.json → atlas.layers 五層各自狀態|
|V101/02|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_V101_02_isolated|atlas.json → atlas.isolated 收藏設定相互獨立|
|V101/02|A|core|github.com/Institute-of-Agent-Life/Ariadne/internal/atlas|TestP14_V101_02_isolated|atlas.json → atlas.isolated 收藏設定相互獨立|
|V101/02|D|e2e|desktop/e2e/p14-atlas.spec.ts|P14 V101/02 收藏設定相互獨立|atlas.json → atlas.isolated 收藏設定相互獨立|
|V101/03|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_V101_03_hidden|atlas.json → atlas.hidden 受保護組合不洩露|
|V101/03|A|core|github.com/Institute-of-Agent-Life/Ariadne/internal/atlas|TestP14_V101_03_hidden|atlas.json → atlas.hidden 受保護組合不洩露|
|V101/03|D|e2e|desktop/e2e/p14-atlas.spec.ts|P14 V101/03 受保護組合不洩露|atlas.json → atlas.hidden 受保護組合不洩露|
|V102/01|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_V102_01_changes|atlas.json → atlas.changes 跨午夜三類進展|
|V102/01|A|core|github.com/Institute-of-Agent-Life/Ariadne/internal/atlas|TestP14_V102_01_changes|atlas.json → atlas.changes 跨午夜三類進展|
|V102/01|D|e2e|desktop/e2e/p14-atlas.spec.ts|P14 V102/01 跨午夜三類進展|atlas.json → atlas.changes 跨午夜三類進展|
|V102/02|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_V102_02_at_one|atlas.json → atlas.at_one 一時未見四時新增資料|
|V102/02|A|core|github.com/Institute-of-Agent-Life/Ariadne/internal/atlas|TestP14_V102_02_at_one|atlas.json → atlas.at_one 一時未見四時新增資料|
|V102/02|D|e2e|desktop/e2e/p14-atlas.spec.ts|P14 V102/02 一時未見四時新增資料|atlas.json → atlas.at_one 一時未見四時新增資料|
|V102/03|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_V102_03_changes|atlas.json → atlas.changes 解決及重開均保留|
|V102/03|A|core|github.com/Institute-of-Agent-Life/Ariadne/internal/atlas|TestP14_V102_03_changes|atlas.json → atlas.changes 解決及重開均保留|
|V102/03|D|e2e|desktop/e2e/p14-atlas.spec.ts|P14 V102/03 解決及重開均保留|atlas.json → atlas.changes 解決及重開均保留|
|V102/04|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_V102_04_resume|atlas.json → atlas.resume 恢復格子時間與圖層|
|V102/04|A|core|github.com/Institute-of-Agent-Life/Ariadne/internal/atlas|TestP14_V102_04_resume|atlas.json → atlas.resume 恢復格子時間與圖層|
|V102/04|D|e2e|desktop/e2e/p14-atlas.spec.ts|P14 V102/04 恢復格子時間與圖層|atlas.json → atlas.resume 恢復格子時間與圖層|
|V103/01|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_V103_01_same_change|retro.json → retro.same_change 改選一致|
|V103/01|R|core|github.com/Institute-of-Agent-Life/Ariadne/internal/retro|TestP14_V103_01_same_change|retro.json → retro.same_change 改選一致|
|V103/01|G|e2e|desktop/e2e/p14-retro.spec.ts|P14 V103/01 改選一致|retro.json → retro.same_change 改選一致|
|V103/02|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_V103_02_then|retro.json → retro.then 分四時及五時放行|
|V103/02|R|core|github.com/Institute-of-Agent-Life/Ariadne/internal/retro|TestP14_V103_02_then|retro.json → retro.then 分四時及五時放行|
|V103/02|G|e2e|desktop/e2e/p14-retro.spec.ts|P14 V103/02 分四時及五時放行|retro.json → retro.then 分四時及五時放行|
|V103/03|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_V103_03_now|retro.json → retro.now 八時可見全部當期來源|
|V103/03|R|core|github.com/Institute-of-Agent-Life/Ariadne/internal/retro|TestP14_V103_03_now|retro.json → retro.now 八時可見全部當期來源|
|V103/03|G|e2e|desktop/e2e/p14-retro.spec.ts|P14 V103/03 八時可見全部當期來源|retro.json → retro.now 八時可見全部當期來源|
|V103/04|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_V103_04_saved|retro.json → retro.saved 每批前封存判斷|
|V103/04|R|core|github.com/Institute-of-Agent-Life/Ariadne/internal/retro|TestP14_V103_04_saved|retro.json → retro.saved 每批前封存判斷|
|V103/04|G|e2e|desktop/e2e/p14-retro.spec.ts|P14 V103/04 每批前封存判斷|retro.json → retro.saved 每批前封存判斷|
|V104/01|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_V104_01_counts|retro.json → retro.counts 九與十|
|V104/01|R|core|github.com/Institute-of-Agent-Life/Ariadne/internal/retro|TestP14_V104_01_counts|retro.json → retro.counts 九與十|
|V104/01|G|e2e|desktop/e2e/p14-retro.spec.ts|P14 V104/01 九與十|retro.json → retro.counts 九與十|
|V104/02|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_V104_02_trace|retro.json → retro.trace 入樣追到方法與結果|
|V104/02|R|core|github.com/Institute-of-Agent-Life/Ariadne/internal/retro|TestP14_V104_02_trace|retro.json → retro.trace 入樣追到方法與結果|
|V104/02|G|e2e|desktop/e2e/p14-retro.spec.ts|P14 V104/02 入樣追到方法與結果|retro.json → retro.trace 入樣追到方法與結果|
|V104/03|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_V104_03_endings|retro.json → retro.endings 同結論與改稿分開|
|V104/03|R|core|github.com/Institute-of-Agent-Life/Ariadne/internal/retro|TestP14_V104_03_endings|retro.json → retro.endings 同結論與改稿分開|
|V104/03|G|e2e|desktop/e2e/p14-retro.spec.ts|P14 V104/03 同結論與改稿分開|retro.json → retro.endings 同結論與改稿分開|
|V104/04|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_V104_04_gaps|retro.json → retro.gaps 原線缺段可辨|
|V104/04|R|core|github.com/Institute-of-Agent-Life/Ariadne/internal/retro|TestP14_V104_04_gaps|retro.json → retro.gaps 原線缺段可辨|
|V104/04|G|e2e|desktop/e2e/p14-retro.spec.ts|P14 V104/04 原線缺段可辨|retro.json → retro.gaps 原線缺段可辨|
|V104/05|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_V104_05_revision|retro.json → retro.revision 介入保留舊支|
|V104/05|R|core|github.com/Institute-of-Agent-Life/Ariadne/internal/retro|TestP14_V104_05_revision|retro.json → retro.revision 介入保留舊支|
|V104/05|G|e2e|desktop/e2e/p14-retro.spec.ts|P14 V104/05 介入保留舊支|retro.json → retro.revision 介入保留舊支|
|V105/01|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_V105_01_then|retro.json → retro.then 原補採按時放行|
|V105/01|R|core|github.com/Institute-of-Agent-Life/Ariadne/internal/retro|TestP14_V105_01_then|retro.json → retro.then 原補採按時放行|
|V105/01|G|e2e|desktop/e2e/p14-retro.spec.ts|P14 V105/01 原補採按時放行|retro.json → retro.then 原補採按時放行|
|V105/02|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_V105_02_now|retro.json → retro.now 當期支線可閱|
|V105/02|R|core|github.com/Institute-of-Agent-Life/Ariadne/internal/retro|TestP14_V105_02_now|retro.json → retro.now 當期支線可閱|
|V105/02|G|e2e|desktop/e2e/p14-retro.spec.ts|P14 V105/02 當期支線可閱|retro.json → retro.now 當期支線可閱|
|V105/03|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_V105_03_natural|retro.json → retro.natural 無需求無資料|
|V105/03|R|core|github.com/Institute-of-Agent-Life/Ariadne/internal/retro|TestP14_V105_03_natural|retro.json → retro.natural 無需求無資料|
|V105/03|G|e2e|desktop/e2e/p14-retro.spec.ts|P14 V105/03 無需求無資料|retro.json → retro.natural 無需求無資料|
|V105/04|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_V105_04_natural|retro.json → retro.natural 獨立提需求才接收|
|V105/04|R|core|github.com/Institute-of-Agent-Life/Ariadne/internal/retro|TestP14_V105_04_natural|retro.json → retro.natural 獨立提需求才接收|
|V105/04|G|e2e|desktop/e2e/p14-retro.spec.ts|P14 V105/04 獨立提需求才接收|retro.json → retro.natural 獨立提需求才接收|
|V105/05|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_V105_05_expensive|retro.json → retro.expensive 預算夠仍等確認|
|V105/05|R|core|github.com/Institute-of-Agent-Life/Ariadne/internal/retro|TestP14_V105_05_expensive|retro.json → retro.expensive 預算夠仍等確認|
|V105/05|G|e2e|desktop/e2e/p14-retro.spec.ts|P14 V105/05 預算夠仍等確認|retro.json → retro.expensive 預算夠仍等確認|
|V105/06|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_V105_06_takeover|retro.json → retro.takeover 接管後標暴露|
|V105/06|R|core|github.com/Institute-of-Agent-Life/Ariadne/internal/retro|TestP14_V105_06_takeover|retro.json → retro.takeover 接管後標暴露|
|V105/06|G|e2e|desktop/e2e/p14-retro.spec.ts|P14 V105/06 接管後標暴露|retro.json → retro.takeover 接管後標暴露|
|V106/01|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_V106_01_evidence|retro.json → retro.evidence 同十條不同證據|
|V106/01|R|core|github.com/Institute-of-Agent-Life/Ariadne/internal/retro|TestP14_V106_01_evidence|retro.json → retro.evidence 同十條不同證據|
|V106/01|G|e2e|desktop/e2e/p14-retro.spec.ts|P14 V106/01 同十條不同證據|retro.json → retro.evidence 同十條不同證據|
|V106/02|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_V106_02_method|retro.json → retro.method 方法段依據有別|
|V106/02|R|core|github.com/Institute-of-Agent-Life/Ariadne/internal/retro|TestP14_V106_02_method|retro.json → retro.method 方法段依據有別|
|V106/02|G|e2e|desktop/e2e/p14-retro.spec.ts|P14 V106/02 方法段依據有別|retro.json → retro.method 方法段依據有別|
|V106/03|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_V106_03_model|retro.json → retro.model 固定資料拆出模型差|
|V106/03|R|core|github.com/Institute-of-Agent-Life/Ariadne/internal/retro|TestP14_V106_03_model|retro.json → retro.model 固定資料拆出模型差|
|V106/03|G|e2e|desktop/e2e/p14-retro.spec.ts|P14 V106/03 固定資料拆出模型差|retro.json → retro.model 固定資料拆出模型差|
|V106/04|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_V106_04_findings|retro.json → retro.findings 三類發現分列|
|V106/04|R|core|github.com/Institute-of-Agent-Life/Ariadne/internal/retro|TestP14_V106_04_findings|retro.json → retro.findings 三類發現分列|
|V106/04|G|e2e|desktop/e2e/p14-retro.spec.ts|P14 V106/04 三類發現分列|retro.json → retro.findings 三類發現分列|
|V106/05|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_V106_05_original|retro.json → retro.original 原決定保留|
|V106/05|R|core|github.com/Institute-of-Agent-Life/Ariadne/internal/retro|TestP14_V106_05_original|retro.json → retro.original 原決定保留|
|V106/05|G|e2e|desktop/e2e/p14-retro.spec.ts|P14 V106/05 原決定保留|retro.json → retro.original 原決定保留|
|V107/01|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_V107_01_modes|retro.json → retro.modes 兩支單跑及並跑|
|V107/01|R|core|github.com/Institute-of-Agent-Life/Ariadne/internal/retro|TestP14_V107_01_modes|retro.json → retro.modes 兩支單跑及並跑|
|V107/01|G|e2e|desktop/e2e/p14-retro.spec.ts|P14 V107/01 兩支單跑及並跑|retro.json → retro.modes 兩支單跑及並跑|
|V107/02|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_V107_02_initial|retro.json → retro.initial 起點甲與丙預印本|
|V107/02|R|core|github.com/Institute-of-Agent-Life/Ariadne/internal/retro|TestP14_V107_02_initial|retro.json → retro.initial 起點甲與丙預印本|
|V107/02|G|e2e|desktop/e2e/p14-retro.spec.ts|P14 V107/02 起點甲與丙預印本|retro.json → retro.initial 起點甲與丙預印本|
|V107/03|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_V107_03_prediction_first|retro.json → retro.prediction_first 先封存再讀文獻|
|V107/03|R|core|github.com/Institute-of-Agent-Life/Ariadne/internal/retro|TestP14_V107_03_prediction_first|retro.json → retro.prediction_first 先封存再讀文獻|
|V107/03|G|e2e|desktop/e2e/p14-retro.spec.ts|P14 V107/03 先封存再讀文獻|retro.json → retro.prediction_first 先封存再讀文獻|
|V107/04|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_V107_04_grouped|retro.json → retro.grouped 丙兩版同研究|
|V107/04|R|core|github.com/Institute-of-Agent-Life/Ariadne/internal/retro|TestP14_V107_04_grouped|retro.json → retro.grouped 丙兩版同研究|
|V107/04|G|e2e|desktop/e2e/p14-retro.spec.ts|P14 V107/04 丙兩版同研究|retro.json → retro.grouped 丙兩版同研究|
|V107/05|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_V107_05_read_later|retro.json → retro.read_later 歷史支線禁止提前讀|
|V107/05|R|core|github.com/Institute-of-Agent-Life/Ariadne/internal/retro|TestP14_V107_05_read_later|retro.json → retro.read_later 歷史支線禁止提前讀|
|V107/05|G|e2e|desktop/e2e/p14-retro.spec.ts|P14 V107/05 歷史支線禁止提前讀|retro.json → retro.read_later 歷史支線禁止提前讀|
|V108/01|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_V108_01_verdicts|retro.json → retro.verdicts 支持不延伸到機制|
|V108/01|R|core|github.com/Institute-of-Agent-Life/Ariadne/internal/retro|TestP14_V108_01_verdicts|retro.json → retro.verdicts 支持不延伸到機制|
|V108/01|G|e2e|desktop/e2e/p14-retro.spec.ts|P14 V108/01 支持不延伸到機制|retro.json → retro.verdicts 支持不延伸到機制|
|V108/02|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_V108_02_verdicts|retro.json → retro.verdicts 另一預測被反駁|
|V108/02|R|core|github.com/Institute-of-Agent-Life/Ariadne/internal/retro|TestP14_V108_02_verdicts|retro.json → retro.verdicts 另一預測被反駁|
|V108/02|G|e2e|desktop/e2e/p14-retro.spec.ts|P14 V108/02 另一預測被反駁|retro.json → retro.verdicts 另一預測被反駁|
|V108/03|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_V108_03_unknown|retro.json → retro.unknown 日期不明待核|
|V108/03|R|core|github.com/Institute-of-Agent-Life/Ariadne/internal/retro|TestP14_V108_03_unknown|retro.json → retro.unknown 日期不明待核|
|V108/03|G|e2e|desktop/e2e/p14-retro.spec.ts|P14 V108/03 日期不明待核|retro.json → retro.unknown 日期不明待核|
|V108/04|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_V108_04_isolation|retro.json → retro.isolation 助手重建揭示限制|
|V108/04|R|core|github.com/Institute-of-Agent-Life/Ariadne/internal/retro|TestP14_V108_04_isolation|retro.json → retro.isolation 助手重建揭示限制|
|V108/04|G|e2e|desktop/e2e/p14-retro.spec.ts|P14 V108/04 助手重建揭示限制|retro.json → retro.isolation 助手重建揭示限制|
|V108/05|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_V108_05_branch|retro.json → retro.branch 沿未解項開支|
|V108/05|R|core|github.com/Institute-of-Agent-Life/Ariadne/internal/retro|TestP14_V108_05_branch|retro.json → retro.branch 沿未解項開支|
|V108/05|G|e2e|desktop/e2e/p14-retro.spec.ts|P14 V108/05 沿未解項開支|retro.json → retro.branch 沿未解項開支|
|V108/06|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_V108_06_remaining|retro.json → retro.remaining 保留被反駁預測|
|V108/06|R|core|github.com/Institute-of-Agent-Life/Ariadne/internal/retro|TestP14_V108_06_remaining|retro.json → retro.remaining 保留被反駁預測|
|V108/06|G|e2e|desktop/e2e/p14-retro.spec.ts|P14 V108/06 保留被反駁預測|retro.json → retro.remaining 保留被反駁預測|
|V110/01|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_V110_01_distinguish|paper.json → paper.distinguish 同變不能分辨|
|V110/01|R|core|github.com/Institute-of-Agent-Life/Ariadne/internal/retro|TestP14_V110_01_distinguish|paper.json → paper.distinguish 同變不能分辨|
|V110/01|G|e2e|desktop/e2e/p14-retro.spec.ts|P14 V110/01 同變不能分辨|paper.json → paper.distinguish 同變不能分辨|
|V110/02|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_V110_02_retained|paper.json → paper.retained 三種機制保留|
|V110/02|R|core|github.com/Institute-of-Agent-Life/Ariadne/internal/retro|TestP14_V110_02_retained|paper.json → paper.retained 三種機制保留|
|V110/02|G|e2e|desktop/e2e/p14-retro.spec.ts|P14 V110/02 三種機制保留|paper.json → paper.retained 三種機制保留|
|V110/03|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_V110_03_destinations|paper.json → paper.destinations 延伸與獨立列兩種|
|V110/03|R|core|github.com/Institute-of-Agent-Life/Ariadne/internal/retro|TestP14_V110_03_destinations|paper.json → paper.destinations 延伸與獨立列兩種|
|V110/03|G|e2e|desktop/e2e/p14-retro.spec.ts|P14 V110/03 延伸與獨立列兩種|paper.json → paper.destinations 延伸與獨立列兩種|
|V110/04|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_V110_04_waiting|paper.json → paper.waiting 高成本等授權|
|V110/04|R|core|github.com/Institute-of-Agent-Life/Ariadne/internal/retro|TestP14_V110_04_waiting|paper.json → paper.waiting 高成本等授權|
|V110/04|G|e2e|desktop/e2e/p14-retro.spec.ts|P14 V110/04 高成本等授權|paper.json → paper.waiting 高成本等授權|
|V110/05|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_V110_05_defer|paper.json → paper.defer 可暫緩保留下次檢驗|
|V110/05|R|core|github.com/Institute-of-Agent-Life/Ariadne/internal/retro|TestP14_V110_05_defer|paper.json → paper.defer 可暫緩保留下次檢驗|
|V110/05|G|e2e|desktop/e2e/p14-retro.spec.ts|P14 V110/05 可暫緩保留下次檢驗|paper.json → paper.defer 可暫緩保留下次檢驗|
|V111/01|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_V111_01_reviews|paper.json → paper.reviews 六份初評|
|V111/01|R|core|github.com/Institute-of-Agent-Life/Ariadne/internal/retro|TestP14_V111_01_reviews|paper.json → paper.reviews 六份初評|
|V111/01|G|e2e|desktop/e2e/p14-retro.spec.ts|P14 V111/01 六份初評|paper.json → paper.reviews 六份初評|
|V111/02|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_V111_02_sealed|paper.json → paper.sealed 初評隔離|
|V111/02|R|core|github.com/Institute-of-Agent-Life/Ariadne/internal/retro|TestP14_V111_02_sealed|paper.json → paper.sealed 初評隔離|
|V111/02|G|e2e|desktop/e2e/p14-retro.spec.ts|P14 V111/02 初評隔離|paper.json → paper.sealed 初評隔離|
|V111/03|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_V111_03_reply|paper.json → paper.reply 回應追到原證據|
|V111/03|R|core|github.com/Institute-of-Agent-Life/Ariadne/internal/retro|TestP14_V111_03_reply|paper.json → paper.reply 回應追到原證據|
|V111/03|G|e2e|desktop/e2e/p14-retro.spec.ts|P14 V111/03 回應追到原證據|paper.json → paper.reply 回應追到原證據|
|V111/04|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_V111_04_absent|paper.json → paper.absent 缺席一份|
|V111/04|R|core|github.com/Institute-of-Agent-Life/Ariadne/internal/retro|TestP14_V111_04_absent|paper.json → paper.absent 缺席一份|
|V111/04|G|e2e|desktop/e2e/p14-retro.spec.ts|P14 V111/04 缺席一份|paper.json → paper.absent 缺席一份|
|V111/05|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_V111_05_unsupported|paper.json → paper.unsupported 移走核查後總時間失據|
|V111/05|R|core|github.com/Institute-of-Agent-Life/Ariadne/internal/retro|TestP14_V111_05_unsupported|paper.json → paper.unsupported 移走核查後總時間失據|
|V111/05|G|e2e|desktop/e2e/p14-retro.spec.ts|P14 V111/05 移走核查後總時間失據|paper.json → paper.unsupported 移走核查後總時間失據|
|V111/06|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_V111_06_changed|paper.json → paper.changed 新目標改變建議|
|V111/06|R|core|github.com/Institute-of-Agent-Life/Ariadne/internal/retro|TestP14_V111_06_changed|paper.json → paper.changed 新目標改變建議|
|V111/06|G|e2e|desktop/e2e/p14-retro.spec.ts|P14 V111/06 新目標改變建議|paper.json → paper.changed 新目標改變建議|
|V111/07|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_V111_07_old|paper.json → paper.old 原架構仍可查|
|V111/07|R|core|github.com/Institute-of-Agent-Life/Ariadne/internal/retro|TestP14_V111_07_old|paper.json → paper.old 原架構仍可查|
|V111/07|G|e2e|desktop/e2e/p14-retro.spec.ts|P14 V111/07 原架構仍可查|paper.json → paper.old 原架構仍可查|
|V112|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_V112_stale|paper.json → paper.stale 移動核查後評語失效|
|V112|R|core|github.com/Institute-of-Agent-Life/Ariadne/internal/retro|TestP14_V112_stale|paper.json → paper.stale 移動核查後評語失效|
|V112|G|e2e|desktop/e2e/p14-retro.spec.ts|P14 V112 移動核查後評語失效|paper.json → paper.stale 移動核查後評語失效|
|V219/01|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_V219_01_other_label|share.json → share.other_label 改標只影響本研究|
|V219/01|S、R|core|github.com/Institute-of-Agent-Life/Ariadne/internal/share|TestP14_V219_01_other_label|share.json → share.other_label 改標只影響本研究|
|V219/01|D、G|e2e|desktop/e2e/p14-share.spec.ts|P14 V219/01 改標只影響本研究|share.json → share.other_label 改標只影響本研究|
|V219/02|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_V219_02_after|share.json → share.after 撤權後只保留標題|
|V219/02|S、R|core|github.com/Institute-of-Agent-Life/Ariadne/internal/share|TestP14_V219_02_after|share.json → share.after 撤權後只保留標題|
|V219/02|D、G|e2e|desktop/e2e/p14-share.spec.ts|P14 V219/02 撤權後只保留標題|share.json → share.after 撤權後只保留標題|
|V219/03|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_V219_03_figures|paper.json → paper.figures 同一圖兩處號碼|
|V219/03|S、R|core|github.com/Institute-of-Agent-Life/Ariadne/internal/retro|TestP14_V219_03_figures|paper.json → paper.figures 同一圖兩處號碼|
|V219/03|D、G|e2e|desktop/e2e/p14-retro.spec.ts|P14 V219/03 同一圖兩處號碼|paper.json → paper.figures 同一圖兩處號碼|
|V219/04|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_V219_04_leak|paper.json → paper.leak 合稿綜合解釋不進單篇|
|V219/04|S、R|core|github.com/Institute-of-Agent-Life/Ariadne/internal/retro|TestP14_V219_04_leak|paper.json → paper.leak 合稿綜合解釋不進單篇|
|V219/04|D、G|e2e|desktop/e2e/p14-retro.spec.ts|P14 V219/04 合稿綜合解釋不進單篇|paper.json → paper.leak 合稿綜合解釋不進單篇|
|V219/05|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_V219_05_reopen|paper.json → paper.reopen 按舊定義續接並對照|
|V219/05|S、R|core|github.com/Institute-of-Agent-Life/Ariadne/internal/retro|TestP14_V219_05_reopen|paper.json → paper.reopen 按舊定義續接並對照|
|V219/05|D、G|e2e|desktop/e2e/p14-retro.spec.ts|P14 V219/05 按舊定義續接並對照|paper.json → paper.reopen 按舊定義續接並對照|
|V219/06|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_V219_06_placeholder|paper.json → paper.placeholder 待補標記仍可見|
|V219/06|S、R|core|github.com/Institute-of-Agent-Life/Ariadne/internal/retro|TestP14_V219_06_placeholder|paper.json → paper.placeholder 待補標記仍可見|
|V219/06|D、G|e2e|desktop/e2e/p14-retro.spec.ts|P14 V219/06 待補標記仍可見|paper.json → paper.placeholder 待補標記仍可見|
|V292|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_V292_units|paper.json → paper.units 單位更正追到兩處|
|V292|S、R|core|github.com/Institute-of-Agent-Life/Ariadne/internal/retro|TestP14_V292_units|paper.json → paper.units 單位更正追到兩處|
|V292|D、G|e2e|desktop/e2e/p14-retro.spec.ts|P14 V292 單位更正追到兩處|paper.json → paper.units 單位更正追到兩處|
|V294|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_V294_reopen|paper.json → paper.reopen 半年後核對補回版本|
|V294|S、R|core|github.com/Institute-of-Agent-Life/Ariadne/internal/retro|TestP14_V294_reopen|paper.json → paper.reopen 半年後核對補回版本|
|V294|D、G|e2e|desktop/e2e/p14-retro.spec.ts|P14 V294 半年後核對補回版本|paper.json → paper.reopen 半年後核對補回版本|
|C01|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_C01_owner|share.json → share.owner 所屬研究分開|
|C01|S|core|github.com/Institute-of-Agent-Life/Ariadne/internal/share|TestP14_C01_owner|share.json → share.owner 所屬研究分開|
|C01|D|e2e|desktop/e2e/p14-share.spec.ts|P14 C01 所屬研究分開|share.json → share.owner 所屬研究分開|
|C02|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_C02_detail|share.json → share.detail 跨研究詳情只含授權欄|
|C02|S|core|github.com/Institute-of-Agent-Life/Ariadne/internal/share|TestP14_C02_detail|share.json → share.detail 跨研究詳情只含授權欄|
|C03|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_C03_requests|share.json → share.requests 兩個研究同號分開|
|C03|S|core|github.com/Institute-of-Agent-Life/Ariadne/internal/share|TestP14_C03_requests|share.json → share.requests 兩個研究同號分開|
|C04|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_C04_fields|share.json → share.fields 每欄全部有效授權|
|C04|S|core|github.com/Institute-of-Agent-Life/Ariadne/internal/share|TestP14_C04_fields|share.json → share.fields 每欄全部有效授權|
|C04|D|e2e|desktop/e2e/p14-share.spec.ts|P14 C04 每欄全部有效授權|share.json → share.fields 每欄全部有效授權|
|C05|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_C05_locks|share.json → share.locks 權限鎖最內層|
|C05|S|core|github.com/Institute-of-Agent-Life/Ariadne/internal/share|TestP14_C05_locks|share.json → share.locks 權限鎖最內層|
|C06|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_C06_old_only|share.json → share.old_only 丙不得取得替代版|
|C06|S|core|github.com/Institute-of-Agent-Life/Ariadne/internal/share|TestP14_C06_old_only|share.json → share.old_only 丙不得取得替代版|
|C06|D|e2e|desktop/e2e/p14-share.spec.ts|P14 C06 丙不得取得替代版|share.json → share.old_only 丙不得取得替代版|
|C07|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_C07_summary|share.json → share.summary 己缺回執不能報未變|
|C07|S|core|github.com/Institute-of-Agent-Life/Ariadne/internal/share|TestP14_C07_summary|share.json → share.summary 己缺回執不能報未變|
|C07|D|e2e|desktop/e2e/p14-share.spec.ts|P14 C07 己缺回執不能報未變|share.json → share.summary 己缺回執不能報未變|
|C08|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_C08_cell|atlas.json → atlas.cell 不採多數|
|C08|A|core|github.com/Institute-of-Agent-Life/Ariadne/internal/atlas|TestP14_C08_cell|atlas.json → atlas.cell 不採多數|
|C08|D|e2e|desktop/e2e/p14-atlas.spec.ts|P14 C08 不採多數|atlas.json → atlas.cell 不採多數|
|C09|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_C09_start|retro.json → retro.start 逐來源截止|
|C09|R|core|github.com/Institute-of-Agent-Life/Ariadne/internal/retro|TestP14_C09_start|retro.json → retro.start 逐來源截止|
|C09|G|e2e|desktop/e2e/p14-retro.spec.ts|P14 C09 逐來源截止|retro.json → retro.start 逐來源截止|
|C10|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_C10_cost|explore.json → explore.cost 上限十拒絕第二個六|
|C10|X|core|github.com/Institute-of-Agent-Life/Ariadne/internal/explore|TestP14_C10_cost|explore.json → explore.cost 上限十拒絕第二個六|
|C10|D|e2e|desktop/e2e/p14-explore.spec.ts|P14 C10 上限十拒絕第二個六|explore.json → explore.cost 上限十拒絕第二個六|
|C11|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_C11_dropped|explore.json → explore.dropped 排除放棄項|
|C11|X|core|github.com/Institute-of-Agent-Life/Ariadne/internal/explore|TestP14_C11_dropped|explore.json → explore.dropped 排除放棄項|
|C11|D|e2e|desktop/e2e/p14-explore.spec.ts|P14 C11 排除放棄項|explore.json → explore.dropped 排除放棄項|
|C12|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_C12_first|retro.json → retro.first 技術資料差異也計|
|C12|R|core|github.com/Institute-of-Agent-Life/Ariadne/internal/retro|TestP14_C12_first|retro.json → retro.first 技術資料差異也計|
|C12|G|e2e|desktop/e2e/p14-retro.spec.ts|P14 C12 技術資料差異也計|retro.json → retro.first 技術資料差異也計|
|C13|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_C13_attention|explore.json → explore.attention 席位缺席無法核實|
|C13|X|core|github.com/Institute-of-Agent-Life/Ariadne/internal/explore|TestP14_C13_attention|explore.json → explore.attention 席位缺席無法核實|
|C13|D|e2e|desktop/e2e/p14-explore.spec.ts|P14 C13 席位缺席無法核實|explore.json → explore.attention 席位缺席無法核實|
|C14|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_C14_saved|retro.json → retro.saved 每批封存綁定|
|C14|R|core|github.com/Institute-of-Agent-Life/Ariadne/internal/retro|TestP14_C14_saved|retro.json → retro.saved 每批封存綁定|
|C14|G|e2e|desktop/e2e/p14-retro.spec.ts|P14 C14 每批封存綁定|retro.json → retro.saved 每批封存綁定|
|C15|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_C15_matched|retro.json → retro.matched 插入不錯配第二步|
|C15|R|core|github.com/Institute-of-Agent-Life/Ariadne/internal/retro|TestP14_C15_matched|retro.json → retro.matched 插入不錯配第二步|
|C15|G|e2e|desktop/e2e/p14-retro.spec.ts|P14 C15 插入不錯配第二步|retro.json → retro.matched 插入不錯配第二步|
|C16|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_C16_split_opinions|paper.json → paper.split_opinions 三席逐篇初評|
|C16|R|core|github.com/Institute-of-Agent-Life/Ariadne/internal/retro|TestP14_C16_split_opinions|paper.json → paper.split_opinions 三席逐篇初評|
|C16|G|e2e|desktop/e2e/p14-retro.spec.ts|P14 C16 三席逐篇初評|paper.json → paper.split_opinions 三席逐篇初評|
|D/same-request-id-dispatch-void-recover|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_D_same_request_id_dispatch_void_recover_requests|share.json → share.requests 同請求號隔離及恢復|
|D/same-request-id-dispatch-void-recover|S|core|github.com/Institute-of-Agent-Life/Ariadne/internal/share|TestP14_D_same_request_id_dispatch_void_recover_requests|share.json → share.requests 同請求號隔離及恢復|
|D/refusal-and-sweep-interrupted-owner|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_D_refusal_and_sweep_interrupted_owner_owner|share.json → share.owner 中斷歸屬可重建|
|D/refusal-and-sweep-interrupted-owner|S|core|github.com/Institute-of-Agent-Life/Ariadne/internal/share|TestP14_D_refusal_and_sweep_interrupted_owner_owner|share.json → share.owner 中斷歸屬可重建|
|D/only-similar|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_D_only_similar_similar|share.json → share.similar 相似可見全文不可見|
|D/only-similar|S|core|github.com/Institute-of-Agent-Life/Ariadne/internal/share|TestP14_D_only_similar_similar|share.json → share.similar 相似可見全文不可見|
|D/only-similar|D|e2e|desktop/e2e/p14-share.spec.ts|P14 D/only-similar 相似可見全文不可見|share.json → share.similar 相似可見全文不可見|
|D/ding-extra-event|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_D_ding_extra_event_private_equal|share.json → share.private_equal 增添丁的事件不改研究視圖|
|D/ding-extra-event|C|core|github.com/Institute-of-Agent-Life/Ariadne/internal/share|TestP14_D_ding_extra_event_private_equal|share.json → share.private_equal 增添丁的事件不改研究視圖|
|D/ding-extra-event|D|e2e|desktop/e2e/p14-share.spec.ts|P14 D/ding-extra-event 增添丁的事件不改研究視圖|share.json → share.private_equal 增添丁的事件不改研究視圖|
|D/share-revoked-after-approval|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_D_share_revoked_after_approval_effects|share.json → share.effects 提交與撤回順序|
|D/share-revoked-after-approval|S|core|github.com/Institute-of-Agent-Life/Ariadne/internal/share|TestP14_D_share_revoked_after_approval_effects|share.json → share.effects 提交與撤回順序|
|D/share-revoked-after-approval|D|e2e|desktop/e2e/p14-share.spec.ts|P14 D/share-revoked-after-approval 提交與撤回順序|share.json → share.effects 提交與撤回順序|
|D/rule-on-two-datasets-and-two-forks|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_D_rule_on_two_datasets_and_two_forks_targets|share.json → share.targets 四個不同處置對象|
|D/rule-on-two-datasets-and-two-forks|S|core|github.com/Institute-of-Agent-Life/Ariadne/internal/share|TestP14_D_rule_on_two_datasets_and_two_forks_targets|share.json → share.targets 四個不同處置對象|
|D/rule-on-two-datasets-and-two-forks|D|e2e|desktop/e2e/p14-share.spec.ts|P14 D/rule-on-two-datasets-and-two-forks 四個不同處置對象|share.json → share.targets 四個不同處置對象|
|D/six-borrow-kinds#1|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_D_six_borrow_kinds_1_copy_definition|share.json → share.borrow.definition.copy definition 來源不變與本地種類|
|D/six-borrow-kinds#1|S|core|github.com/Institute-of-Agent-Life/Ariadne/internal/share|TestP14_D_six_borrow_kinds_1_copy_definition|share.json → share.borrow.definition.copy definition 來源不變與本地種類|
|D/six-borrow-kinds#1|D|e2e|desktop/e2e/p14-share.spec.ts|P14 D/six-borrow-kinds|share.json → share.borrow.definition.copy definition 來源不變與本地種類|
|D/six-borrow-kinds#2|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_D_six_borrow_kinds_2_edit_definition|share.json → share.borrow.definition.edit definition 允許操作與核對|
|D/six-borrow-kinds#2|S|core|github.com/Institute-of-Agent-Life/Ariadne/internal/share|TestP14_D_six_borrow_kinds_2_edit_definition|share.json → share.borrow.definition.edit definition 允許操作與核對|
|D/six-borrow-kinds#2|D|e2e|desktop/e2e/p14-share.spec.ts|P14 D/six-borrow-kinds|share.json → share.borrow.definition.edit definition 允許操作與核對|
|D/six-borrow-kinds#3|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_D_six_borrow_kinds_3_stop_definition|share.json → share.borrow.definition.stop definition 撤權停用與歷史|
|D/six-borrow-kinds#3|S|core|github.com/Institute-of-Agent-Life/Ariadne/internal/share|TestP14_D_six_borrow_kinds_3_stop_definition|share.json → share.borrow.definition.stop definition 撤權停用與歷史|
|D/six-borrow-kinds#3|D|e2e|desktop/e2e/p14-share.spec.ts|P14 D/six-borrow-kinds|share.json → share.borrow.definition.stop definition 撤權停用與歷史|
|D/six-borrow-kinds#4|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_D_six_borrow_kinds_4_copy_ruleset|share.json → share.borrow.ruleset.copy ruleset 來源不變與本地種類|
|D/six-borrow-kinds#4|S|core|github.com/Institute-of-Agent-Life/Ariadne/internal/share|TestP14_D_six_borrow_kinds_4_copy_ruleset|share.json → share.borrow.ruleset.copy ruleset 來源不變與本地種類|
|D/six-borrow-kinds#4|D|e2e|desktop/e2e/p14-share.spec.ts|P14 D/six-borrow-kinds|share.json → share.borrow.ruleset.copy ruleset 來源不變與本地種類|
|D/six-borrow-kinds#5|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_D_six_borrow_kinds_5_edit_ruleset|share.json → share.borrow.ruleset.edit ruleset 允許操作與核對|
|D/six-borrow-kinds#5|S|core|github.com/Institute-of-Agent-Life/Ariadne/internal/share|TestP14_D_six_borrow_kinds_5_edit_ruleset|share.json → share.borrow.ruleset.edit ruleset 允許操作與核對|
|D/six-borrow-kinds#5|D|e2e|desktop/e2e/p14-share.spec.ts|P14 D/six-borrow-kinds|share.json → share.borrow.ruleset.edit ruleset 允許操作與核對|
|D/six-borrow-kinds#6|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_D_six_borrow_kinds_6_stop_ruleset|share.json → share.borrow.ruleset.stop ruleset 撤權停用與歷史|
|D/six-borrow-kinds#6|S|core|github.com/Institute-of-Agent-Life/Ariadne/internal/share|TestP14_D_six_borrow_kinds_6_stop_ruleset|share.json → share.borrow.ruleset.stop ruleset 撤權停用與歷史|
|D/six-borrow-kinds#6|D|e2e|desktop/e2e/p14-share.spec.ts|P14 D/six-borrow-kinds|share.json → share.borrow.ruleset.stop ruleset 撤權停用與歷史|
|D/six-borrow-kinds#7|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_D_six_borrow_kinds_7_copy_measure|share.json → share.borrow.measure.copy measure 來源不變與本地種類|
|D/six-borrow-kinds#7|S|core|github.com/Institute-of-Agent-Life/Ariadne/internal/share|TestP14_D_six_borrow_kinds_7_copy_measure|share.json → share.borrow.measure.copy measure 來源不變與本地種類|
|D/six-borrow-kinds#7|D|e2e|desktop/e2e/p14-share.spec.ts|P14 D/six-borrow-kinds|share.json → share.borrow.measure.copy measure 來源不變與本地種類|
|D/six-borrow-kinds#8|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_D_six_borrow_kinds_8_edit_measure|share.json → share.borrow.measure.edit measure 允許操作與核對|
|D/six-borrow-kinds#8|S|core|github.com/Institute-of-Agent-Life/Ariadne/internal/share|TestP14_D_six_borrow_kinds_8_edit_measure|share.json → share.borrow.measure.edit measure 允許操作與核對|
|D/six-borrow-kinds#8|D|e2e|desktop/e2e/p14-share.spec.ts|P14 D/six-borrow-kinds|share.json → share.borrow.measure.edit measure 允許操作與核對|
|D/six-borrow-kinds#9|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_D_six_borrow_kinds_9_stop_measure|share.json → share.borrow.measure.stop measure 撤權停用與歷史|
|D/six-borrow-kinds#9|S|core|github.com/Institute-of-Agent-Life/Ariadne/internal/share|TestP14_D_six_borrow_kinds_9_stop_measure|share.json → share.borrow.measure.stop measure 撤權停用與歷史|
|D/six-borrow-kinds#9|D|e2e|desktop/e2e/p14-share.spec.ts|P14 D/six-borrow-kinds|share.json → share.borrow.measure.stop measure 撤權停用與歷史|
|D/six-borrow-kinds#10|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_D_six_borrow_kinds_10_copy_judgment_event|share.json → share.borrow.judgment_event.copy judgment_event 來源不變與本地種類|
|D/six-borrow-kinds#10|S|core|github.com/Institute-of-Agent-Life/Ariadne/internal/share|TestP14_D_six_borrow_kinds_10_copy_judgment_event|share.json → share.borrow.judgment_event.copy judgment_event 來源不變與本地種類|
|D/six-borrow-kinds#10|D|e2e|desktop/e2e/p14-share.spec.ts|P14 D/six-borrow-kinds|share.json → share.borrow.judgment_event.copy judgment_event 來源不變與本地種類|
|D/six-borrow-kinds#11|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_D_six_borrow_kinds_11_edit_judgment_event|share.json → share.borrow.judgment_event.edit judgment_event 允許操作與核對|
|D/six-borrow-kinds#11|S|core|github.com/Institute-of-Agent-Life/Ariadne/internal/share|TestP14_D_six_borrow_kinds_11_edit_judgment_event|share.json → share.borrow.judgment_event.edit judgment_event 允許操作與核對|
|D/six-borrow-kinds#11|D|e2e|desktop/e2e/p14-share.spec.ts|P14 D/six-borrow-kinds|share.json → share.borrow.judgment_event.edit judgment_event 允許操作與核對|
|D/six-borrow-kinds#12|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_D_six_borrow_kinds_12_stop_judgment_event|share.json → share.borrow.judgment_event.stop judgment_event 撤權停用與歷史|
|D/six-borrow-kinds#12|S|core|github.com/Institute-of-Agent-Life/Ariadne/internal/share|TestP14_D_six_borrow_kinds_12_stop_judgment_event|share.json → share.borrow.judgment_event.stop judgment_event 撤權停用與歷史|
|D/six-borrow-kinds#12|D|e2e|desktop/e2e/p14-share.spec.ts|P14 D/six-borrow-kinds|share.json → share.borrow.judgment_event.stop judgment_event 撤權停用與歷史|
|D/six-borrow-kinds#13|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_D_six_borrow_kinds_13_copy_script|share.json → share.borrow.script.copy script 來源不變與本地種類|
|D/six-borrow-kinds#13|S|core|github.com/Institute-of-Agent-Life/Ariadne/internal/share|TestP14_D_six_borrow_kinds_13_copy_script|share.json → share.borrow.script.copy script 來源不變與本地種類|
|D/six-borrow-kinds#13|D|e2e|desktop/e2e/p14-share.spec.ts|P14 D/six-borrow-kinds|share.json → share.borrow.script.copy script 來源不變與本地種類|
|D/six-borrow-kinds#14|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_D_six_borrow_kinds_14_edit_script|share.json → share.borrow.script.edit script 允許操作與核對|
|D/six-borrow-kinds#14|S|core|github.com/Institute-of-Agent-Life/Ariadne/internal/share|TestP14_D_six_borrow_kinds_14_edit_script|share.json → share.borrow.script.edit script 允許操作與核對|
|D/six-borrow-kinds#14|D|e2e|desktop/e2e/p14-share.spec.ts|P14 D/six-borrow-kinds|share.json → share.borrow.script.edit script 允許操作與核對|
|D/six-borrow-kinds#15|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_D_six_borrow_kinds_15_stop_script|share.json → share.borrow.script.stop script 撤權停用與歷史|
|D/six-borrow-kinds#15|S|core|github.com/Institute-of-Agent-Life/Ariadne/internal/share|TestP14_D_six_borrow_kinds_15_stop_script|share.json → share.borrow.script.stop script 撤權停用與歷史|
|D/six-borrow-kinds#15|D|e2e|desktop/e2e/p14-share.spec.ts|P14 D/six-borrow-kinds|share.json → share.borrow.script.stop script 撤權停用與歷史|
|D/six-borrow-kinds#16|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_D_six_borrow_kinds_16_copy_claim|share.json → share.borrow.claim.copy claim 來源不變與本地種類|
|D/six-borrow-kinds#16|S|core|github.com/Institute-of-Agent-Life/Ariadne/internal/share|TestP14_D_six_borrow_kinds_16_copy_claim|share.json → share.borrow.claim.copy claim 來源不變與本地種類|
|D/six-borrow-kinds#16|D|e2e|desktop/e2e/p14-share.spec.ts|P14 D/six-borrow-kinds|share.json → share.borrow.claim.copy claim 來源不變與本地種類|
|D/six-borrow-kinds#17|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_D_six_borrow_kinds_17_edit_claim|share.json → share.borrow.claim.edit claim 允許操作與核對|
|D/six-borrow-kinds#17|S|core|github.com/Institute-of-Agent-Life/Ariadne/internal/share|TestP14_D_six_borrow_kinds_17_edit_claim|share.json → share.borrow.claim.edit claim 允許操作與核對|
|D/six-borrow-kinds#17|D|e2e|desktop/e2e/p14-share.spec.ts|P14 D/six-borrow-kinds|share.json → share.borrow.claim.edit claim 允許操作與核對|
|D/six-borrow-kinds#18|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_D_six_borrow_kinds_18_stop_claim|share.json → share.borrow.claim.stop claim 撤權停用與歷史|
|D/six-borrow-kinds#18|S|core|github.com/Institute-of-Agent-Life/Ariadne/internal/share|TestP14_D_six_borrow_kinds_18_stop_claim|share.json → share.borrow.claim.stop claim 撤權停用與歷史|
|D/six-borrow-kinds#18|D|e2e|desktop/e2e/p14-share.spec.ts|P14 D/six-borrow-kinds|share.json → share.borrow.claim.stop claim 撤權停用與歷史|
|D/supported-plus-insufficient|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_D_supported_plus_insufficient_partial|atlas.json → atlas.partial 部分完成不進覆蓋分子|
|D/supported-plus-insufficient|A|core|github.com/Institute-of-Agent-Life/Ariadne/internal/atlas|TestP14_D_supported_plus_insufficient_partial|atlas.json → atlas.partial 部分完成不進覆蓋分子|
|D/supported-plus-insufficient|D|e2e|desktop/e2e/p14-atlas.spec.ts|P14 D/supported-plus-insufficient 部分完成不進覆蓋分子|atlas.json → atlas.partial 部分完成不進覆蓋分子|
|D/late-arrived-at|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_D_late_arrived_at_at_one|retro.json → retro.at_one 到達晚於截點不可閱|
|D/late-arrived-at|R|core|github.com/Institute-of-Agent-Life/Ariadne/internal/retro|TestP14_D_late_arrived_at_at_one|retro.json → retro.at_one 到達晚於截點不可閱|
|D/late-arrived-at|G|e2e|desktop/e2e/p14-retro.spec.ts|P14 D/late-arrived-at 到達晚於截點不可閱|retro.json → retro.at_one 到達晚於截點不可閱|
|D/one-slot-two-grants|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_D_one_slot_two_grants_registrations|explore.json → explore.registrations 兩授權只登記一次|
|D/one-slot-two-grants|X|core|github.com/Institute-of-Agent-Life/Ariadne/internal/explore|TestP14_D_one_slot_two_grants_registrations|explore.json → explore.registrations 兩授權只登記一次|
|D/one-slot-two-grants|D|e2e|desktop/e2e/p14-explore.spec.ts|P14 D/one-slot-two-grants 兩授權只登記一次|explore.json → explore.registrations 兩授權只登記一次|
|D/restore-record-without-selection|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_D_restore_record_without_selection_setup|explore.json → explore.setup 無選區待準備|
|D/restore-record-without-selection|X|core|github.com/Institute-of-Agent-Life/Ariadne/internal/explore|TestP14_D_restore_record_without_selection_setup|explore.json → explore.setup 無選區待準備|
|D/restore-record-without-selection|D|e2e|desktop/e2e/p14-explore.spec.ts|P14 D/restore-record-without-selection 無選區待準備|explore.json → explore.setup 無選區待準備|
|D/original-decision-not-deletion|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_D_original_decision_not_deletion_human|retro.json → retro.human 原決定為人為改動|
|D/original-decision-not-deletion|R|core|github.com/Institute-of-Agent-Life/Ariadne/internal/retro|TestP14_D_original_decision_not_deletion_human|retro.json → retro.human 原決定為人為改動|
|D/original-decision-not-deletion|G|e2e|desktop/e2e/p14-retro.spec.ts|P14 D/original-decision-not-deletion 原決定為人為改動|retro.json → retro.human 原決定為人為改動|
|D/missed-judgment-in-scope|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_D_missed_judgment_in_scope_scope|explore.json → explore.scope 漏一判斷無法核實|
|D/missed-judgment-in-scope|X|core|github.com/Institute-of-Agent-Life/Ariadne/internal/explore|TestP14_D_missed_judgment_in_scope_scope|explore.json → explore.scope 漏一判斷無法核實|
|D/missed-judgment-in-scope|D|e2e|desktop/e2e/p14-explore.spec.ts|P14 D/missed-judgment-in-scope 漏一判斷無法核實|explore.json → explore.scope 漏一判斷無法核實|
|D/no-opening-judgment|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_D_no_opening_judgment_opening|retro.json → retro.opening 無起點判斷拒執行|
|D/no-opening-judgment|R|core|github.com/Institute-of-Agent-Life/Ariadne/internal/retro|TestP14_D_no_opening_judgment_opening|retro.json → retro.opening 無起點判斷拒執行|
|D/no-opening-judgment|G|e2e|desktop/e2e/p14-retro.spec.ts|P14 D/no-opening-judgment 無起點判斷拒執行|retro.json → retro.opening 無起點判斷拒執行|
|D/other-arm-summary-received|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_D_other_arm_summary_received_foreign|retro.json → retro.foreign 其他支摘要拒收|
|D/other-arm-summary-received|R|core|github.com/Institute-of-Agent-Life/Ariadne/internal/retro|TestP14_D_other_arm_summary_received_foreign|retro.json → retro.foreign 其他支摘要拒收|
|D/other-arm-summary-received|G|e2e|desktop/e2e/p14-retro.spec.ts|P14 D/other-arm-summary-received 其他支摘要拒收|retro.json → retro.foreign 其他支摘要拒收|
|D/two-destinations-in-sequence|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_D_two_destinations_in_sequence_destinations|paper.json → paper.destinations 兩次決定依序保存|
|D/two-destinations-in-sequence|R|core|github.com/Institute-of-Agent-Life/Ariadne/internal/retro|TestP14_D_two_destinations_in_sequence_destinations|paper.json → paper.destinations 兩次決定依序保存|
|D/two-destinations-in-sequence|G|e2e|desktop/e2e/p14-retro.spec.ts|P14 D/two-destinations-in-sequence 兩次決定依序保存|paper.json → paper.destinations 兩次決定依序保存|
|D/pair-after-deadline-change|F|fixture|examples/p14-atlas/test_cases.py|Cases.test_D_pair_after_deadline_change_reuse|paper.json → paper.reuse 改工期後評語不沿用|
|D/pair-after-deadline-change|R|core|github.com/Institute-of-Agent-Life/Ariadne/internal/retro|TestP14_D_pair_after_deadline_change_reuse|paper.json → paper.reuse 改工期後評語不沿用|
|D/pair-after-deadline-change|G|e2e|desktop/e2e/p14-retro.spec.ts|P14 D/pair-after-deadline-change 改工期後評語不沿用|paper.json → paper.reuse 改工期後評語不沿用|
