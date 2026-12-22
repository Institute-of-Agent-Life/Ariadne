# 研究者預覽所有權

在 b544475 的 internal/branch 測試中以 agentSetup(t) 產生 T01 base 與 batch 提案（dedupe 從 text 改為 all），發布合成策略後執行 f.PreviewRequest("synthetic-owner", p.ID)。直接複製 preview-claims/synthetic-owner.json 為 claim.json，proposals/<p.ID>/http-previews/1/owner.json 為 owner.json，使用 shasum -a 256 產生 SHA256SUMS。

兩檔無時間或進程號。基準封存每次產生新運行號及摘要，因而影響 proposal 與 content_sha256。固定這兩個來源值重播分配並比較全部位元組。
