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
        "evidence.json.four.0.evidence.0.ref",
        "evidence.json.four.1.evidence.0.ref",
        "evidence.json.three.0.evidence.0.ref",
        "evidence.json.three.1.evidence.0.ref",
        "evidence.json.three.2.evidence.0.ref",
    ),
    "改用同代次步驟或其提案，兩個核查身份仍須合併確認": (
        "review.json.planned_checks.0.expects",
        "review.json.planned_checks.1.expects",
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
    "直接後代已須重做，其所有下游均失效": (
        "graph.json.plan.deps.D.B.0",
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
    "規則撤回覆蓋受影響節點的舊狀態，後續決定仍按事件生效": (
        "graph.json.contents.abstract.state",
        "graph.json.contents.background.state",
        "graph.json.contents.conclusion.state",
        "graph.json.contents.condition.state",
        "graph.json.contents.discussion.state",
        "graph.json.contents.figure.state",
        "graph.json.contents.method.state",
        "graph.json.contents.result.state",
        "graph.json.contents.summary.state",
        "graph.json.contents.table.state",
        "graph.json.contents.talk.state",
        "graph.json.contents.theory.state",
    ),
    "必要意圖按集合核對，調換登記順序不改事件時序": (
        "graph.json.races.after.required",
        "graph.json.races.before.required",
        "graph.json.races.check_revoke.required",
        "graph.json.races.committed_export.required",
        "graph.json.races.lock.required",
        "graph.json.races.normal.required",
        "graph.json.races.repeat.required",
        "graph.json.races.resume.required",
        "graph.json.races.wait.required",
    ),
    "其他授權在第一代收到回執，明示同代綁定與當次觀察所得代次一致": (
        "graph.json.plan.grants.1.bound",
        "graph.json.plan.grants.2.bound",
    ),
    "交換可信運行的排列位置不改變可信集合": (
        "graph.json.plan.trusted.0",
        "graph.json.plan.trusted.1",
        "graph.json.plan.trusted.2",
        "graph.json.plan.trusted.3",
    ),
    "候選按版本與原稿座標索引，改變儲存順序不改變代入結果": (
        "paper.json.candidates",
        "paper.json.candidates.0.pieces",
        "paper.json.candidates.1.pieces",
    ),
    "同步改檢查代號及審稿引用後，目標與待合併關係不變": (
        "review.json.planned_checks.0.id",
        "review.json.planned_checks.1.id",
    ),
    "前後圖沿用相同變量集合，排列順序不改變兩圖的差異": (
        "changes.json.figure.spec.variables",
    ),
    "第二版在最後一次決定後才出現，片段內容或範圍改變仍不覆蓋原決定": (
        "paper.json.candidates.1.pieces.0.span.0",
        "paper.json.candidates.1.pieces.0.text",
        "paper.json.candidates.1.pieces.1.span.0",
        "paper.json.candidates.1.pieces.1.text",
    ),
    "新增的提示不改變這兩段的子串覆蓋及拆合配對": (
        "paper.json.plans.merge.2",
        "paper.json.plans.split.2",
    ),
    "移去草稿至比較表的連結後比較表仍是來源樹的根，底層研究集合相同": (
        "review.json.rights.sources.draft",
    ),
    "附錄僅依據未撤回的引用，來源未變時不使用其部分映射": (
        "graph.json.uses.aside.appendix.map",
    ),
    "變量需求按集合核對，顛倒次序仍缺同一欄": (
        "graph.json.comparisons.0.new_spec.variables",
        "graph.json.comparisons.1.new_spec.variables",
    ),
}

INERT = {key: reason for reason, paths in GROUPS.items() for key in paths}


# These exact fields have no other value in the typed, versioned registry.
NO_ALTERNATIVE = {}


def fixed(reason, suffix, paths):
    for path in paths.split():
        NO_ALTERNATIVE[path+suffix] = reason


COMPARED = "comparison-0.001.json comparison-0.0001.json".split()


def compared(reason, paths):
    fixed(reason, "", " ".join(table+"."+path for table in COMPARED for path in paths.split()))


compared("版本、替代格和區間狀態各只有一個列舉值", """
output.schema output.alternative output.steps.0.interval.status output.steps.1.interval.status
""")
compared("A、B、C 沒有額外路徑，離開清單固定為空", "output.steps.0.exits output.steps.1.exits")
compared("運行已封存，該身份只有一份回執摘要", """
output.cells.0.run_sha256 output.cells.1.run_sha256 output.cells.2.run_sha256
""")
compared("D 格沒有執行，不能帶回執摘要", "output.cells.3.run_sha256")
compared("請求只指向合成研究中版本為零的封存運行，其他種類或版本不構成完整引用", """
request.original_old.kind request.original_old.version request.original_old.study.synthetic
request.common_old.kind request.common_old.version request.common_old.study.synthetic
request.common_new.kind request.common_new.version request.common_new.study.synthetic
""")
fixed("上游輸出僅能替換 input", ".role", """
graph.json.pending.0
""")
fixed("事件序號依日誌位置唯一確定", ".seq", """
graph.json.effects.0 graph.json.effects.1
""")
fixed("來稿分支必須是 incoming", ".line", """
paper.json.incoming.0 paper.json.incoming.1
""")
fixed("候選全文決定摘要，單獨替換會指向不同版本", ".candidate_sha256", """
paper.json.revisions.0 paper.json.revisions.1
""")
fixed("同種類登記對象均屬同一研究，無其他可解析研究", ".id", """
evidence.json.mentions.0.document.study evidence.json.mentions.1.document.study
evidence.json.mentions.1.result.ref.study evidence.json.mentions.2.document.study
evidence.json.mentions.2.result.ref.study evidence.json.mentions.3.document.study
evidence.json.mentions.3.result.ref.study evidence.json.mentions.4.document.study
evidence.json.mentions.4.result.ref.study evidence.json.mentions.5.document.study
evidence.json.mentions.5.result.ref.study evidence.json.mentions.6.document.study
evidence.json.mentions.6.result.ref.study evidence.json.registration.0.document.study
evidence.json.registration.1.document.study evidence.json.registration.1.result.ref.study
evidence.json.registration.2.document.study evidence.json.registration.2.result.ref.study
evidence.json.registration.3.document.study evidence.json.registration.3.result.ref.study
evidence.json.registration.4.document.study evidence.json.registration.4.result.ref.study
evidence.json.registration.5.document.study evidence.json.registration.5.result.ref.study
evidence.json.registration.6.document.study evidence.json.registration.6.result.ref.study
evidence.json.result.ref.study graph.json.comparisons.0.ref.study graph.json.comparisons.1.ref.study
graph.json.contents.abstract.sources.0.study graph.json.contents.appendix.sources.0.study
graph.json.contents.background.sources.0.study graph.json.contents.coding.sources.0.study
graph.json.contents.conclusion.sources.0.study graph.json.contents.condition.sources.0.study
graph.json.contents.discussion.sources.0.study graph.json.contents.element.sources.0.study
graph.json.contents.method.sources.0.study graph.json.contents.result.sources.0.study
graph.json.contents.south-coding.sources.0.study graph.json.contents.summary.sources.0.study
graph.json.contents.theory.sources.0.study graph.json.effects.0.ref.study graph.json.effects.1.ref.study
graph.json.nodes.aside.study graph.json.nodes.element.study graph.json.nodes.figure.study
graph.json.nodes.hypothesis.study graph.json.nodes.ruleset.study graph.json.nodes.table.study
graph.json.uses.aside.appendix.ref.study graph.json.uses.element.background.ref.study
graph.json.uses.element.conclusion.ref.study graph.json.uses.element.condition.ref.study
graph.json.uses.element.method.ref.study graph.json.uses.element.summary.ref.study
graph.json.uses.figure.abstract.ref.study graph.json.uses.figure.discussion.ref.study
graph.json.uses.hypothesis.element.consumer.study graph.json.uses.hypothesis.element.ref.study
graph.json.uses.hypothesis.theory.ref.study graph.json.uses.ruleset.coding.ref.study
graph.json.uses.ruleset.south-coding.ref.study graph.json.uses.run.figure.consumer.study
graph.json.uses.run.hypothesis.consumer.study graph.json.uses.run.table.consumer.study
graph.json.uses.table.result.ref.study numbers.json.cell.ref.study numbers.json.forms.0.document.study
numbers.json.forms.1.document.study numbers.json.forms.2.document.study numbers.json.forms.3.document.study
numbers.json.rounding.0.document.study numbers.json.rounding.0.result.ref.study
numbers.json.rounding.1.document.study numbers.json.rounding.1.result.ref.study
numbers.json.rounding.2.document.study numbers.json.rounding.2.result.ref.study paper.json.base.study
paper.json.decisions.0.base.study paper.json.decisions.1.base.study paper.json.decisions.2.base.study
paper.json.decisions.3.base.study paper.json.decisions.4.base.study paper.json.decisions.5.base.study
paper.json.incoming.0.ancestor.study paper.json.incoming.1.ancestor.study review.json.binding.proposal.study
review.json.rerun.study
""")
fixed("同種類登記對象沒有其他可用的此項識別或摘要", "", """
graph.json.contents.abstract.sources.0.id graph.json.contents.abstract.sources.0.sha256
graph.json.contents.appendix.sources.0.id graph.json.contents.appendix.sources.0.sha256
graph.json.contents.background.sources.0.id graph.json.contents.background.sources.0.sha256
graph.json.contents.coding.sources.0.id graph.json.contents.coding.sources.0.sha256
graph.json.contents.conclusion.sources.0.id graph.json.contents.conclusion.sources.0.sha256
graph.json.contents.condition.sources.0.id graph.json.contents.condition.sources.0.sha256
graph.json.contents.discussion.sources.0.id graph.json.contents.discussion.sources.0.sha256
graph.json.contents.element.sources.0.id graph.json.contents.element.sources.0.sha256
graph.json.contents.method.sources.0.id graph.json.contents.method.sources.0.sha256
graph.json.contents.result.sources.0.id graph.json.contents.result.sources.0.sha256
graph.json.contents.south-coding.sources.0.id graph.json.contents.south-coding.sources.0.sha256
graph.json.contents.summary.sources.0.id graph.json.contents.summary.sources.0.sha256
graph.json.contents.theory.sources.0.id graph.json.contents.theory.sources.0.sha256
graph.json.effects.0.ref.id graph.json.effects.0.ref.sha256 graph.json.effects.1.ref.id
graph.json.effects.1.ref.sha256 graph.json.nodes.aside.id graph.json.nodes.aside.sha256
graph.json.nodes.element.id graph.json.nodes.element.sha256 graph.json.nodes.figure.id
graph.json.nodes.figure.sha256 graph.json.nodes.hypothesis.id graph.json.nodes.hypothesis.sha256
graph.json.nodes.ruleset.id graph.json.nodes.ruleset.sha256 graph.json.nodes.table.id
graph.json.nodes.table.sha256 graph.json.uses.aside.appendix.ref.id graph.json.uses.aside.appendix.ref.sha256
graph.json.uses.element.background.ref.id graph.json.uses.element.background.ref.sha256
graph.json.uses.element.conclusion.ref.id graph.json.uses.element.conclusion.ref.sha256
graph.json.uses.element.condition.ref.id graph.json.uses.element.condition.ref.sha256
graph.json.uses.element.method.ref.id graph.json.uses.element.method.ref.sha256
graph.json.uses.element.summary.ref.id graph.json.uses.element.summary.ref.sha256
graph.json.uses.figure.abstract.ref.id graph.json.uses.figure.abstract.ref.sha256
graph.json.uses.figure.discussion.ref.id graph.json.uses.figure.discussion.ref.sha256
graph.json.uses.hypothesis.element.consumer.id graph.json.uses.hypothesis.element.consumer.sha256
graph.json.uses.hypothesis.element.ref.id graph.json.uses.hypothesis.element.ref.sha256
graph.json.uses.hypothesis.theory.ref.id graph.json.uses.hypothesis.theory.ref.sha256
graph.json.uses.ruleset.coding.ref.id graph.json.uses.ruleset.coding.ref.sha256
graph.json.uses.ruleset.south-coding.ref.id graph.json.uses.ruleset.south-coding.ref.sha256
graph.json.uses.run.figure.consumer.id graph.json.uses.run.figure.consumer.sha256
graph.json.uses.run.hypothesis.consumer.id graph.json.uses.run.hypothesis.consumer.sha256
graph.json.uses.run.table.consumer.id graph.json.uses.run.table.consumer.sha256
graph.json.uses.table.result.ref.id graph.json.uses.table.result.ref.sha256 review.json.binding.proposal.id
review.json.binding.proposal.sha256 review.json.rerun.id review.json.rerun.sha256
""")
fixed("對應基準或繪圖宣告只登記這一份輸入", ".path", """
changes.json.figure.data graph.json.pending.0
""")
fixed("此位置只指向所屬種類，其他種類不構成完整引用", ".kind", """
evidence.json.assertions.0.evidence.0.ref evidence.json.assertions.1.evidence.0.ref
evidence.json.assertions.2.evidence.0.ref evidence.json.assertions.2.evidence.1.ref
evidence.json.assertions.3.evidence.0.ref evidence.json.assertions.3.evidence.1.ref
evidence.json.four.0.evidence.0.ref evidence.json.four.1.evidence.0.ref evidence.json.mentions.0.document
evidence.json.mentions.0.sentence evidence.json.mentions.1.document evidence.json.mentions.1.result.ref
evidence.json.mentions.1.sentence evidence.json.mentions.2.document evidence.json.mentions.2.result.ref
evidence.json.mentions.2.sentence evidence.json.mentions.3.document evidence.json.mentions.3.result.ref
evidence.json.mentions.3.sentence evidence.json.mentions.4.document evidence.json.mentions.4.result.ref
evidence.json.mentions.4.sentence evidence.json.mentions.5.document evidence.json.mentions.5.result.ref
evidence.json.mentions.5.sentence evidence.json.mentions.6.document evidence.json.mentions.6.result.ref
evidence.json.mentions.6.sentence evidence.json.registration.0.document evidence.json.registration.0.sentence
evidence.json.registration.1.document evidence.json.registration.1.result.ref
evidence.json.registration.1.sentence evidence.json.registration.2.document
evidence.json.registration.2.result.ref evidence.json.registration.2.sentence
evidence.json.registration.3.document evidence.json.registration.3.result.ref
evidence.json.registration.3.sentence evidence.json.registration.4.document
evidence.json.registration.4.result.ref evidence.json.registration.4.sentence
evidence.json.registration.5.document evidence.json.registration.5.result.ref
evidence.json.registration.5.sentence evidence.json.registration.6.document
evidence.json.registration.6.result.ref evidence.json.registration.6.sentence evidence.json.result.ref
evidence.json.sources.a.ref evidence.json.sources.b.ref evidence.json.sources.c.ref
evidence.json.sources.d.ref evidence.json.sources.e.ref evidence.json.sources.f.ref
evidence.json.sources.g.ref evidence.json.three.0.evidence.0.ref evidence.json.three.1.evidence.0.ref
evidence.json.three.2.evidence.0.ref graph.json.comparisons.0.ref graph.json.comparisons.1.ref
graph.json.contents.abstract.sources.0 graph.json.contents.appendix.sources.0
graph.json.contents.background.sources.0 graph.json.contents.coding.sources.0
graph.json.contents.conclusion.sources.0 graph.json.contents.condition.sources.0
graph.json.contents.discussion.sources.0 graph.json.contents.element.sources.0
graph.json.contents.figure.sources.0 graph.json.contents.hypothesis.sources.0
graph.json.contents.measure.sources.0 graph.json.contents.method.sources.0
graph.json.contents.result.sources.0 graph.json.contents.run.sources.0
graph.json.contents.south-coding.sources.0 graph.json.contents.south-measure.sources.0
graph.json.contents.south-run.sources.0 graph.json.contents.summary.sources.0
graph.json.contents.table.sources.0 graph.json.contents.talk.sources.0 graph.json.contents.theory.sources.0
graph.json.effects.0.ref graph.json.effects.1.ref graph.json.forbidden.source.measurement
graph.json.nodes.abstract graph.json.nodes.appendix graph.json.nodes.aside graph.json.nodes.background
graph.json.nodes.coding graph.json.nodes.conclusion graph.json.nodes.condition graph.json.nodes.discussion
graph.json.nodes.element graph.json.nodes.figure graph.json.nodes.hypothesis graph.json.nodes.measure
graph.json.nodes.method graph.json.nodes.result graph.json.nodes.ruleset graph.json.nodes.run
graph.json.nodes.south-coding graph.json.nodes.south-measure graph.json.nodes.south-run
graph.json.nodes.summary graph.json.nodes.table graph.json.nodes.talk graph.json.nodes.theory
graph.json.pending.0.base graph.json.plan.bases.B graph.json.replace.0.source.measurement
graph.json.replace.1.source.measurement graph.json.uses.aside.appendix.consumer
graph.json.uses.aside.appendix.ref graph.json.uses.coding.measure.consumer graph.json.uses.coding.measure.ref
graph.json.uses.element.background.consumer graph.json.uses.element.background.ref
graph.json.uses.element.conclusion.consumer graph.json.uses.element.conclusion.ref
graph.json.uses.element.condition.consumer graph.json.uses.element.condition.ref
graph.json.uses.element.method.consumer graph.json.uses.element.method.ref
graph.json.uses.element.summary.consumer graph.json.uses.element.summary.ref
graph.json.uses.figure.abstract.consumer graph.json.uses.figure.abstract.ref
graph.json.uses.figure.discussion.consumer graph.json.uses.figure.discussion.ref
graph.json.uses.hypothesis.element.consumer graph.json.uses.hypothesis.element.ref
graph.json.uses.hypothesis.theory.consumer graph.json.uses.hypothesis.theory.ref
graph.json.uses.measure.run.consumer graph.json.uses.measure.run.ref graph.json.uses.ruleset.coding.consumer
graph.json.uses.ruleset.coding.ref graph.json.uses.ruleset.south-coding.consumer
graph.json.uses.ruleset.south-coding.ref graph.json.uses.run.figure.consumer graph.json.uses.run.figure.ref
graph.json.uses.run.hypothesis.consumer graph.json.uses.run.hypothesis.ref graph.json.uses.run.table.consumer
graph.json.uses.run.table.ref graph.json.uses.south-coding.south-measure.consumer
graph.json.uses.south-coding.south-measure.ref graph.json.uses.south-measure.south-run.consumer
graph.json.uses.south-measure.south-run.ref graph.json.uses.south-run.talk.consumer
graph.json.uses.south-run.talk.ref graph.json.uses.table.result.consumer graph.json.uses.table.result.ref
numbers.json.cell.ref numbers.json.forms.0.document numbers.json.forms.0.result.ref
numbers.json.forms.0.sentence numbers.json.forms.1.document numbers.json.forms.1.result.ref
numbers.json.forms.1.sentence numbers.json.forms.2.document numbers.json.forms.2.result.ref
numbers.json.forms.2.sentence numbers.json.forms.3.document numbers.json.forms.3.result.ref
numbers.json.forms.3.sentence numbers.json.rounding.0.document numbers.json.rounding.0.result.ref
numbers.json.rounding.0.sentence numbers.json.rounding.1.document numbers.json.rounding.1.result.ref
numbers.json.rounding.1.sentence numbers.json.rounding.2.document numbers.json.rounding.2.result.ref
numbers.json.rounding.2.sentence paper.json.base paper.json.decisions.0.base paper.json.decisions.1.base
paper.json.decisions.2.base paper.json.decisions.3.base paper.json.decisions.4.base
paper.json.decisions.5.base paper.json.incoming.0.ancestor paper.json.incoming.1.ancestor
review.json.binding.proposal review.json.rerun review.json.rights.registry.0 review.json.rights.registry.1
review.json.rights.registry.2 review.json.rights.uses.0.ref review.json.rights.uses.1.ref
review.json.rights.uses.2.ref
""")
fixed("此類日誌的操作為單一列舉值", ".op", """
paper.json.decisions.0 paper.json.decisions.1 paper.json.decisions.2 paper.json.decisions.3
paper.json.decisions.4 paper.json.decisions.5 paper.json.writes.0 paper.json.writes.1 paper.json.writes.2
""")
fixed("每份授權限一次", ".limit", """
graph.json.plan.grants.0 graph.json.plan.grants.1 graph.json.plan.grants.2 graph.json.plan.grants.3
""")
fixed("登記表中同種類可選對象的版本號一致", ".version", """
evidence.json.assertions.0.evidence.0.ref evidence.json.assertions.1.evidence.0.ref
evidence.json.assertions.2.evidence.0.ref evidence.json.assertions.2.evidence.1.ref
evidence.json.assertions.3.evidence.0.ref evidence.json.assertions.3.evidence.1.ref
evidence.json.four.0.evidence.0.ref evidence.json.four.1.evidence.0.ref evidence.json.mentions.0.document
evidence.json.mentions.0.sentence evidence.json.mentions.1.document evidence.json.mentions.1.result.ref
evidence.json.mentions.1.sentence evidence.json.mentions.2.document evidence.json.mentions.2.result.ref
evidence.json.mentions.2.sentence evidence.json.mentions.3.document evidence.json.mentions.3.result.ref
evidence.json.mentions.3.sentence evidence.json.mentions.4.document evidence.json.mentions.4.result.ref
evidence.json.mentions.4.sentence evidence.json.mentions.5.document evidence.json.mentions.5.result.ref
evidence.json.mentions.5.sentence evidence.json.mentions.6.document evidence.json.mentions.6.result.ref
evidence.json.mentions.6.sentence evidence.json.registration.0.document evidence.json.registration.0.sentence
evidence.json.registration.1.document evidence.json.registration.1.result.ref
evidence.json.registration.1.sentence evidence.json.registration.2.document
evidence.json.registration.2.result.ref evidence.json.registration.2.sentence
evidence.json.registration.3.document evidence.json.registration.3.result.ref
evidence.json.registration.3.sentence evidence.json.registration.4.document
evidence.json.registration.4.result.ref evidence.json.registration.4.sentence
evidence.json.registration.5.document evidence.json.registration.5.result.ref
evidence.json.registration.5.sentence evidence.json.registration.6.document
evidence.json.registration.6.result.ref evidence.json.registration.6.sentence evidence.json.result.ref
evidence.json.sources.a.ref evidence.json.sources.b.ref evidence.json.sources.c.ref
evidence.json.sources.d.ref evidence.json.three.0.evidence.0.ref evidence.json.three.1.evidence.0.ref
evidence.json.three.2.evidence.0.ref graph.json.comparisons.0.ref graph.json.comparisons.1.ref
graph.json.contents.abstract.sources.0 graph.json.contents.appendix.sources.0
graph.json.contents.background.sources.0 graph.json.contents.coding.sources.0
graph.json.contents.conclusion.sources.0 graph.json.contents.condition.sources.0
graph.json.contents.discussion.sources.0 graph.json.contents.element.sources.0
graph.json.contents.figure.sources.0 graph.json.contents.hypothesis.sources.0
graph.json.contents.method.sources.0 graph.json.contents.result.sources.0
graph.json.contents.south-coding.sources.0 graph.json.contents.summary.sources.0
graph.json.contents.table.sources.0 graph.json.contents.talk.sources.0 graph.json.contents.theory.sources.0
graph.json.effects.0.ref graph.json.effects.1.ref graph.json.nodes.abstract graph.json.nodes.appendix
graph.json.nodes.aside graph.json.nodes.background graph.json.nodes.conclusion graph.json.nodes.condition
graph.json.nodes.discussion graph.json.nodes.element graph.json.nodes.figure graph.json.nodes.hypothesis
graph.json.nodes.method graph.json.nodes.result graph.json.nodes.ruleset graph.json.nodes.run
graph.json.nodes.south-run graph.json.nodes.summary graph.json.nodes.table graph.json.nodes.talk
graph.json.nodes.theory graph.json.pending.0.base graph.json.plan.bases.B
graph.json.uses.aside.appendix.consumer graph.json.uses.aside.appendix.ref
graph.json.uses.element.background.consumer graph.json.uses.element.background.ref
graph.json.uses.element.conclusion.consumer graph.json.uses.element.conclusion.ref
graph.json.uses.element.condition.consumer graph.json.uses.element.condition.ref
graph.json.uses.element.method.consumer graph.json.uses.element.method.ref
graph.json.uses.element.summary.consumer graph.json.uses.element.summary.ref
graph.json.uses.figure.abstract.consumer graph.json.uses.figure.abstract.ref
graph.json.uses.figure.discussion.consumer graph.json.uses.figure.discussion.ref
graph.json.uses.hypothesis.element.consumer graph.json.uses.hypothesis.element.ref
graph.json.uses.hypothesis.theory.consumer graph.json.uses.hypothesis.theory.ref
graph.json.uses.measure.run.consumer graph.json.uses.ruleset.coding.ref
graph.json.uses.ruleset.south-coding.ref graph.json.uses.run.figure.consumer graph.json.uses.run.figure.ref
graph.json.uses.run.hypothesis.consumer graph.json.uses.run.hypothesis.ref graph.json.uses.run.table.consumer
graph.json.uses.run.table.ref graph.json.uses.south-measure.south-run.consumer
graph.json.uses.south-run.talk.consumer graph.json.uses.south-run.talk.ref
graph.json.uses.table.result.consumer graph.json.uses.table.result.ref numbers.json.cell.ref
numbers.json.forms.0.document numbers.json.forms.0.sentence numbers.json.forms.1.document
numbers.json.forms.1.sentence numbers.json.forms.2.document numbers.json.forms.2.sentence
numbers.json.forms.3.document numbers.json.forms.3.sentence numbers.json.rounding.0.document
numbers.json.rounding.0.result.ref numbers.json.rounding.0.sentence numbers.json.rounding.1.document
numbers.json.rounding.1.result.ref numbers.json.rounding.1.sentence numbers.json.rounding.2.document
numbers.json.rounding.2.result.ref numbers.json.rounding.2.sentence paper.json.base paper.json.candidates.1
paper.json.decisions.0.base paper.json.decisions.1.base paper.json.decisions.2.base
paper.json.decisions.3.base paper.json.decisions.4.base paper.json.decisions.5.base
paper.json.incoming.0.ancestor paper.json.incoming.1.ancestor paper.json.revisions.0 paper.json.revisions.1
review.json.binding.proposal review.json.rerun review.json.rights.registry.0 review.json.rights.registry.1
review.json.rights.registry.2 review.json.rights.uses.0.ref review.json.rights.uses.1.ref
review.json.rights.uses.2.ref
""")
fixed("研究身分限定為合成，布林值只能為 true", ".synthetic", """
evidence.json.assertions.0.evidence.0.ref.study evidence.json.assertions.1.evidence.0.ref.study
evidence.json.assertions.2.evidence.0.ref.study evidence.json.assertions.2.evidence.1.ref.study
evidence.json.assertions.3.evidence.0.ref.study evidence.json.assertions.3.evidence.1.ref.study
evidence.json.four.0.evidence.0.ref.study evidence.json.four.1.evidence.0.ref.study
evidence.json.mentions.0.document.study evidence.json.mentions.0.sentence.study
evidence.json.mentions.1.document.study evidence.json.mentions.1.result.ref.study
evidence.json.mentions.1.sentence.study evidence.json.mentions.2.document.study
evidence.json.mentions.2.result.ref.study evidence.json.mentions.2.sentence.study
evidence.json.mentions.3.document.study evidence.json.mentions.3.result.ref.study
evidence.json.mentions.3.sentence.study evidence.json.mentions.4.document.study
evidence.json.mentions.4.result.ref.study evidence.json.mentions.4.sentence.study
evidence.json.mentions.5.document.study evidence.json.mentions.5.result.ref.study
evidence.json.mentions.5.sentence.study evidence.json.mentions.6.document.study
evidence.json.mentions.6.result.ref.study evidence.json.mentions.6.sentence.study
evidence.json.registration.0.document.study evidence.json.registration.0.sentence.study
evidence.json.registration.1.document.study evidence.json.registration.1.result.ref.study
evidence.json.registration.1.sentence.study evidence.json.registration.2.document.study
evidence.json.registration.2.result.ref.study evidence.json.registration.2.sentence.study
evidence.json.registration.3.document.study evidence.json.registration.3.result.ref.study
evidence.json.registration.3.sentence.study evidence.json.registration.4.document.study
evidence.json.registration.4.result.ref.study evidence.json.registration.4.sentence.study
evidence.json.registration.5.document.study evidence.json.registration.5.result.ref.study
evidence.json.registration.5.sentence.study evidence.json.registration.6.document.study
evidence.json.registration.6.result.ref.study evidence.json.registration.6.sentence.study
evidence.json.result.ref.study evidence.json.sources.a.ref.study evidence.json.sources.b.ref.study
evidence.json.sources.c.ref.study evidence.json.sources.d.ref.study evidence.json.sources.e.ref.study
evidence.json.sources.f.ref.study evidence.json.sources.g.ref.study evidence.json.three.0.evidence.0.ref.study
evidence.json.three.1.evidence.0.ref.study evidence.json.three.2.evidence.0.ref.study
graph.json.comparisons.0.ref.study graph.json.comparisons.1.ref.study
graph.json.contents.abstract.sources.0.study graph.json.contents.abstract.study
graph.json.contents.appendix.sources.0.study graph.json.contents.appendix.study
graph.json.contents.aside.study graph.json.contents.background.sources.0.study
graph.json.contents.background.study graph.json.contents.coding.sources.0.study
graph.json.contents.coding.study graph.json.contents.conclusion.sources.0.study
graph.json.contents.conclusion.study graph.json.contents.condition.sources.0.study
graph.json.contents.condition.study graph.json.contents.discussion.sources.0.study
graph.json.contents.discussion.study graph.json.contents.element.sources.0.study
graph.json.contents.element.study graph.json.contents.figure.sources.0.study graph.json.contents.figure.study
graph.json.contents.hypothesis.sources.0.study graph.json.contents.hypothesis.study
graph.json.contents.measure.sources.0.study graph.json.contents.measure.study
graph.json.contents.method.sources.0.study graph.json.contents.method.study
graph.json.contents.result.sources.0.study graph.json.contents.result.study graph.json.contents.ruleset.study
graph.json.contents.run.sources.0.study graph.json.contents.run.study
graph.json.contents.south-coding.sources.0.study graph.json.contents.south-coding.study
graph.json.contents.south-measure.sources.0.study graph.json.contents.south-measure.study
graph.json.contents.south-run.sources.0.study graph.json.contents.south-run.study
graph.json.contents.summary.sources.0.study graph.json.contents.summary.study
graph.json.contents.table.sources.0.study graph.json.contents.table.study
graph.json.contents.talk.sources.0.study graph.json.contents.talk.study
graph.json.contents.theory.sources.0.study graph.json.contents.theory.study graph.json.effects.0.ref.study
graph.json.effects.1.ref.study graph.json.forbidden.source.measurement.study graph.json.nodes.abstract.study
graph.json.nodes.appendix.study graph.json.nodes.aside.study graph.json.nodes.background.study
graph.json.nodes.coding.study graph.json.nodes.conclusion.study graph.json.nodes.condition.study
graph.json.nodes.discussion.study graph.json.nodes.element.study graph.json.nodes.figure.study
graph.json.nodes.hypothesis.study graph.json.nodes.measure.study graph.json.nodes.method.study
graph.json.nodes.result.study graph.json.nodes.ruleset.study graph.json.nodes.run.study
graph.json.nodes.south-coding.study graph.json.nodes.south-measure.study graph.json.nodes.south-run.study
graph.json.nodes.summary.study graph.json.nodes.table.study graph.json.nodes.talk.study
graph.json.nodes.theory.study graph.json.pending.0.base.study graph.json.plan.bases.B.study
graph.json.replace.0.source.measurement.study graph.json.replace.1.source.measurement.study
graph.json.uses.aside.appendix.consumer.study graph.json.uses.aside.appendix.ref.study
graph.json.uses.coding.measure.consumer.study graph.json.uses.coding.measure.ref.study
graph.json.uses.element.background.consumer.study graph.json.uses.element.background.ref.study
graph.json.uses.element.conclusion.consumer.study graph.json.uses.element.conclusion.ref.study
graph.json.uses.element.condition.consumer.study graph.json.uses.element.condition.ref.study
graph.json.uses.element.method.consumer.study graph.json.uses.element.method.ref.study
graph.json.uses.element.summary.consumer.study graph.json.uses.element.summary.ref.study
graph.json.uses.figure.abstract.consumer.study graph.json.uses.figure.abstract.ref.study
graph.json.uses.figure.discussion.consumer.study graph.json.uses.figure.discussion.ref.study
graph.json.uses.hypothesis.element.consumer.study graph.json.uses.hypothesis.element.ref.study
graph.json.uses.hypothesis.theory.consumer.study graph.json.uses.hypothesis.theory.ref.study
graph.json.uses.measure.run.consumer.study graph.json.uses.measure.run.ref.study
graph.json.uses.ruleset.coding.consumer.study graph.json.uses.ruleset.coding.ref.study
graph.json.uses.ruleset.south-coding.consumer.study graph.json.uses.ruleset.south-coding.ref.study
graph.json.uses.run.figure.consumer.study graph.json.uses.run.figure.ref.study
graph.json.uses.run.hypothesis.consumer.study graph.json.uses.run.hypothesis.ref.study
graph.json.uses.run.table.consumer.study graph.json.uses.run.table.ref.study
graph.json.uses.south-coding.south-measure.consumer.study graph.json.uses.south-coding.south-measure.ref.study
graph.json.uses.south-measure.south-run.consumer.study graph.json.uses.south-measure.south-run.ref.study
graph.json.uses.south-run.talk.consumer.study graph.json.uses.south-run.talk.ref.study
graph.json.uses.table.result.consumer.study graph.json.uses.table.result.ref.study numbers.json.cell.ref.study
numbers.json.forms.0.document.study numbers.json.forms.0.result.ref.study numbers.json.forms.0.sentence.study
numbers.json.forms.1.document.study numbers.json.forms.1.result.ref.study numbers.json.forms.1.sentence.study
numbers.json.forms.2.document.study numbers.json.forms.2.result.ref.study numbers.json.forms.2.sentence.study
numbers.json.forms.3.document.study numbers.json.forms.3.result.ref.study numbers.json.forms.3.sentence.study
numbers.json.rounding.0.document.study numbers.json.rounding.0.result.ref.study
numbers.json.rounding.0.sentence.study numbers.json.rounding.1.document.study
numbers.json.rounding.1.result.ref.study numbers.json.rounding.1.sentence.study
numbers.json.rounding.2.document.study numbers.json.rounding.2.result.ref.study
numbers.json.rounding.2.sentence.study paper.json.base.study paper.json.decisions.0.base.study
paper.json.decisions.1.base.study paper.json.decisions.2.base.study paper.json.decisions.3.base.study
paper.json.decisions.4.base.study paper.json.decisions.5.base.study paper.json.incoming.0.ancestor.study
paper.json.incoming.1.ancestor.study review.json.binding.proposal.study
review.json.planned_checks.0.expects.study review.json.planned_checks.1.expects.study review.json.rerun.study
review.json.rights.registry.0.study review.json.rights.registry.1.study review.json.rights.registry.2.study
review.json.rights.uses.0.ref.study review.json.rights.uses.1.ref.study review.json.rights.uses.2.ref.study
""")
fixed("翻譯前後各一句，唯一合法的配對座標為零與零", "", """
paper.json.plans.translation.2.0 paper.json.plans.translation.2.0.0 paper.json.plans.translation.2.0.1
""")
fixed("運行已封存，該身份只有一份回執摘要", ".run_sha256", """
graph.json.plan.receipts.1 graph.json.plan.receipts.2 graph.json.plan.receipts.3
""")
