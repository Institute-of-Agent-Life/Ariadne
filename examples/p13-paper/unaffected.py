"""Exact no-change paths for typed alternatives. No glob matching."""

GROUPS = {
    "頁次或兩版次序改變不會改變文獻及段落內容": (
        "changes.json.citation",
        "changes.json.citation.0.2",
        "changes.json.citation.1.2",
    ),
    "座標範圍仍有差異": (
        "changes.json.edits.coordinates.range",
        "changes.json.edits.coordinates.range.0",
        "changes.json.figure.spec.range",
        "changes.json.figure.spec.range.0",
    ),
    "字體屬版式欄位": (
        "changes.json.edits.font.font",
        "changes.json.figure.style.font",
    ),
    "變更共同的繪圖基底不改變各次單項差異": (
        "changes.json.figure.spec.direction",
        "changes.json.figure.spec.note",
        "changes.json.figure.spec.scale",
        "changes.json.figure.spec.variables.0",
    ),
    "切換語言後這對詞元仍落在同一變化類別": (
        "changes.json.scripts.R_literal.0",
        "changes.json.scripts.R_note.0",
        "changes.json.scripts.dynamic.0",
        "changes.json.scripts.py_literal.0",
        "changes.json.scripts.py_note.0",
        "changes.json.scripts.sample.0",
    ),
    "兩版只差註釋或完全相同": (
        "changes.json.scripts.R_note.1",
        "changes.json.scripts.R_note.2",
        "changes.json.scripts.do_note.1",
        "changes.json.scripts.do_note.2",
        "changes.json.scripts.py_note.1",
        "changes.json.scripts.py_note.2",
    ),
    "兩版相同時仍含動態呼叫": (
        "changes.json.scripts.dynamic.1",
        "changes.json.scripts.dynamic.2",
    ),
    "未限制結果類型或該證據僅部分支持，不改變首個適用狀態": (
        "evidence.json.assertions.0.evidence.0.outcome_type",
        "evidence.json.assertions.1.evidence.0.outcome_type",
        "evidence.json.assertions.1.wording.outcome_type",
        "evidence.json.assertions.2.evidence.0.outcome_type",
        "evidence.json.assertions.2.evidence.1.level",
        "evidence.json.assertions.2.evidence.1.outcome_type",
        "evidence.json.assertions.2.wording.outcome_type",
        "evidence.json.assertions.3.evidence.0.outcome_type",
        "evidence.json.assertions.3.evidence.1.outcome_type",
        "evidence.json.four.0.evidence.0.outcome_type",
        "evidence.json.three.0.evidence.0.outcome_type",
    ),
    "替換為另一個已登記的主張，該斷言的一手性、核對狀態、已測對象和支持關係未變": (
        "evidence.json.three.2.evidence.0.ref",
        "evidence.json.three.0.evidence.0.ref",
        "evidence.json.three.1.evidence.0.ref",
        "evidence.json.four.1.evidence.0.ref",
        "evidence.json.four.0.evidence.0.ref",
    ),
    "改用同代次步驟或其提案，兩個核查身份仍須合併確認": (
        "review.json.planned_checks.1.expects",
        "review.json.planned_checks.0.expects",
    ),
    "共用核查未完成，任一合法取向都不能定案": (
        "review.json.events.0.option",
    ),
    "圖說所用版本仍然相異": (
        "evidence.json.captions",
        "evidence.json.captions.0",
        "evidence.json.captions.0.0",
        "evidence.json.captions.1",
        "evidence.json.captions.1.0",
    ),
    "證據的集合或優先判定不變": (
        "evidence.json.cases.supplement.0",
    ),
    "仍有相同的最短支持鏈": (
        "evidence.json.chain.interaction",
        "evidence.json.chain.interaction.0",
        "evidence.json.chain.new",
    ),
    "連通分量與節點排列無關": (
        "evidence.json.citations",
    ),
    "意願與行為的越界仍成立": (
        "evidence.json.four.1.evidence.0.level",
        "evidence.json.four.1.evidence.0.scope",
        "evidence.json.four.1.wording.level",
        "evidence.json.four.1.wording.scope",
        "evidence.json.three.1.evidence.0.level",
        "evidence.json.three.1.evidence.0.scope",
        "evidence.json.three.1.wording.level",
        "evidence.json.three.1.wording.scope",
    ),
    "該斷言沒有證據，措辭改變仍缺證": (
        "evidence.json.four.2.wording.level",
        "evidence.json.four.2.wording.outcome_type",
        "evidence.json.four.2.wording.scope",
        "evidence.json.four.3.wording.level",
        "evidence.json.four.3.wording.outcome_type",
        "evidence.json.four.3.wording.scope",
    ),
    "改字未改變手寫保護": (
        "evidence.json.handwritten",
    ),
    "兩次估計仍相同且標準誤不同": (
        "evidence.json.history",
    ),
    "每份失效分別計算，順序無關": (
        "evidence.json.invalid",
    ),
    "兩個層級仍不同": (
        "evidence.json.levels",
    ),
    "補字及更新引用後方向詞和數字命中未變": (
        "evidence.json.mentions.0.text",
        "evidence.json.mentions.1.text",
        "evidence.json.mentions.2.text",
        "evidence.json.mentions.3.text",
        "evidence.json.mentions.4.text",
        "evidence.json.mentions.5.text",
        "evidence.json.mentions.6.text",
    ),
    "預印本引用位置數未變": (
        "evidence.json.reuse",
        "evidence.json.reuse.0",
        "evidence.json.reuse.1",
    ),
    "改動未改變是否寫成意願": (
        "evidence.json.revision.0",
        "evidence.json.revision.0.0",
        "evidence.json.revision.1.0",
    ),
    "狀態投票不使用該描述，反證優先且逐句有獨立的測量條件": (
        "evidence.json.sources.a.level",
        "evidence.json.sources.a.outcome_type",
        "evidence.json.sources.a.scope",
        "evidence.json.sources.c.level",
        "evidence.json.sources.c.outcome_type",
        "evidence.json.sources.d.level",
        "evidence.json.sources.d.outcome_type",
        "evidence.json.sources.d.primary",
        "evidence.json.sources.d.scope",
        "evidence.json.sources.f.level",
        "evidence.json.sources.f.outcome_type",
        "evidence.json.sources.f.scope",
    ),
    "此項是斷言的來源登記，逐處判斷取用各自綁定的證據": (
        "evidence.json.sources.b.level",
        "evidence.json.sources.b.outcome_type",
        "evidence.json.sources.b.primary",
        "evidence.json.sources.b.relation",
        "evidence.json.sources.b.reviewed",
        "evidence.json.sources.b.scope",
    ),
    "無關證據不參與投票": (
        "evidence.json.sources.e.level",
        "evidence.json.sources.e.outcome_type",
        "evidence.json.sources.e.primary",
        "evidence.json.sources.e.reviewed",
        "evidence.json.sources.e.scope",
    ),
    "核對狀態及一二手屬性不依該來源版本編號判定": (
        "evidence.json.sources.e.ref.study.id",
        "evidence.json.sources.e.ref.version",
        "evidence.json.sources.f.ref.study.id",
        "evidence.json.sources.f.ref.version",
        "evidence.json.sources.g.ref.study.id",
        "evidence.json.sources.g.ref.version",
    ),
    "未核證據仍列為待核": (
        "evidence.json.sources.g.level",
        "evidence.json.sources.g.outcome_type",
        "evidence.json.sources.g.primary",
        "evidence.json.sources.g.relation",
        "evidence.json.sources.g.scope",
    ),
    "反證優先，不依支持者的層級和範圍": (
        "evidence.json.three.2.evidence.0.level",
        "evidence.json.three.2.evidence.0.outcome_type",
        "evidence.json.three.2.evidence.0.primary",
        "evidence.json.three.2.evidence.0.scope",
        "evidence.json.three.2.wording.level",
        "evidence.json.three.2.wording.outcome_type",
        "evidence.json.three.2.wording.scope",
    ),
    "版本集合未變": (
        "evidence.json.versions",
    ),
    "無向資料關係不受端點方向和邊排列影響": (
        "evidence.json.works",
        "evidence.json.works.1",
    ),
    "登記集合依身份取用，排列不影響歸屬或替換": (
        "graph.json.comparisons",
        "graph.json.grants",
        "graph.json.locations",
        "graph.json.plan.grants",
        "graph.json.plan.trusted",
        "graph.json.replacements.0",
        "graph.json.studies",
    ),
    "控制檔名本身已禁止替換": (
        "graph.json.forbidden.old_sha256",
        "graph.json.forbidden.role",
        "graph.json.forbidden.sha256",
    ),
    "等待上游的解析只使用指定輸出，新檔選擇不受舊摘要影響": (
        "graph.json.pending.0.old_sha256",
    ),
    "直接後代已須重做，其所有下游均失效": (
        "graph.json.plan.deps.D.B.0",
    ),
    "重試估計不由預覽承諾，沒有用作比較格": (
        "graph.json.plan.receipts.3.estimate",
    ),
    "整體撤回走全部部分，不經局部映射篩選": (
        "graph.json.uses.coding.measure.map",
        "graph.json.uses.figure.abstract.map",
        "graph.json.uses.figure.discussion.map",
        "graph.json.uses.measure.run.map",
        "graph.json.uses.ruleset.coding.map",
        "graph.json.uses.ruleset.south-coding.map",
        "graph.json.uses.run.figure.map",
        "graph.json.uses.run.hypothesis.map",
        "graph.json.uses.run.table.map",
        "graph.json.uses.south-coding.south-measure.map",
        "graph.json.uses.south-measure.south-run.map",
        "graph.json.uses.south-run.talk.map",
        "graph.json.uses.table.result.map",
    ),
    "本次只改調節，主體關係映射未命中": (
        "graph.json.uses.element.background.map.body",
        "graph.json.uses.element.method.map.body",
        "graph.json.uses.element.summary.map.body",
        "graph.json.uses.hypothesis.element.map.relation",
    ),
    "缺值格的欄位由估計換成 N 仍無數值": (
        "numbers.json.cell.locator.comparison.field",
    ),
    "改引 N 後原捨入文字仍不符": (
        "numbers.json.rounding.0.result.locator.comparison.field",
        "numbers.json.rounding.1.result.locator.comparison.field",
        "numbers.json.rounding.2.result.locator.comparison.field",
    ),
    "僅有一個開啟修訂時沒有跨項衝突": (
        "paper.json.branches",
        "paper.json.branches.0",
    ),
    "圖卡只證明可見描述和補件狀態，沒有運行": (
        "paper.json.card.claim",
        "paper.json.card.supply",
        "paper.json.card.visible",
    ),
    "接受與手改保存相同文字及結清鍵，撤回仍涵蓋原範圍": (
        "paper.json.decisions.0.spans.0.action",
        "paper.json.decisions.1.spans.0.action",
        "paper.json.decisions.3.spans.0.action",
        "paper.json.decisions.4.spans.0.action",
        "paper.json.decisions.5.spans.0.action",
    ),
    "擴大撤回範圍仍涵蓋原決定": (
        "paper.json.decisions.2.spans.0.span.1",
    ),
    "按章節順序定位，不依輸入排列": (
        "paper.json.destinations",
    ),
    "兩個基底範圍仍相交，換詞後仍衝突": (
        "paper.json.edits",
        "paper.json.edits.0.0",
        "paper.json.edits.0.1",
        "paper.json.edits.0.2",
        "paper.json.edits.1.1",
        "paper.json.edits.1.2",
    ),
    "兩個入口共用論文歸屬": (
        "paper.json.entries",
    ),
    "圖錨仍獨立於句子": (
        "paper.json.figure_anchor",
    ),
    "兩個頁碼仍然不同": (
        "paper.json.figure_pages",
    ),
    "仍屬同祖先來稿，該變更不影響首句衝突、主線或缺來源清單": (
        "paper.json.incoming",
        "paper.json.incoming.0.version",
        "paper.json.incoming.1.id",
        "paper.json.incoming.1.version",
    ),
    "待核鍵排序輸出": (
        "paper.json.keys",
    ),
    "段落內成員以集合計算拆分": (
        "paper.json.paragraphs.0",
    ),
    "合併後仍滿足覆蓋率，原片段映射相同": (
        "paper.json.plans.merge.1.0",
    ),
    "該事件仍未命中再提示條件": (
        "paper.json.rejected.1",
    ),
    "再提示條件以集合判定": (
        "paper.json.revisit_on",
    ),
    "未執行決定者的身份不改變執行者權限": (
        "paper.json.roles.helper",
    ),
    "兩份首句依舊都不同於共同起點": (
        "paper.json.source.first",
    ),
    "論文鎖按歸屬取得，入口不改變基底版本": (
        "paper.json.writes.0.entry",
        "paper.json.writes.1.entry",
        "paper.json.writes.2.entry",
    ),
    "時刻移後一小時仍在原有判定區間": (
        "review.json.dates.0",
        "review.json.dates.1",
        "review.json.dates.2",
        "review.json.dates.3",
    ),
    "脫敏項目按集合比對": (
        "review.json.fields",
        "review.json.redact",
    ),
    "歷史以本組完整語義及時間比較，改同一編號的顯示名不改時序": (
        "review.json.hypothesis",
    ),
    "以核查身份關聯，排列不影響目標": (
        "review.json.planned_checks",
    ),
    "方案依估計目標區分，語句及排列不改變目標數": (
        "review.json.reviewers",
        "review.json.reviewers.0.option",
        "review.json.reviewers.1.option",
    ),
    "受限內容整段遮蔽": (
        "review.json.rights.content",
    ),
    "變更排列不改變來源研究及本例的限制集合": (
        "review.json.rights.home",
        "review.json.rights.registry",
        "review.json.rights.sources.comparison",
        "review.json.rights.uses",
    ),
    "來源仍有未揭曉或撤權限制，變更用途不解除限制": (
        "review.json.rights.uses.0.use",
        "review.json.rights.uses.1.use",
        "review.json.rights.uses.2.use",
    ),
    "更改的組合仍在同一時間首次出現，末版仍為恢復": (
        "review.json.versions.1",
        "review.json.versions.1.0",
        "review.json.versions.1.1",
        "review.json.versions.1.2",
        "review.json.versions.1.3",
        "review.json.versions.2",
        "review.json.versions.2.0",
        "review.json.versions.2.1",
        "review.json.versions.2.2",
        "review.json.versions.2.3",
    ),
}

INERT = {key: reason for reason, paths in GROUPS.items() for key in paths}
