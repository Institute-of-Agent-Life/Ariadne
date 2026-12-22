# 固定登記樣本

在兩個獨立的系統暫存目錄，分別以 git archive 3e4509f 解出的原碼和未修改的 751d1cb 工作樹執行 go build -o "$dir/ariadne" ./cmd/ariadne。將 examples/p02-three-maps 複製到各自的 src，建立空 work。以下在各暫存目錄執行。授權只用合成樣例，合成研究者在終端輸入確認句。

    ./ariadne baseline run -manifest src/t01/base.manifest.json -runs runs
    # 將輸出的運行號代入 BASE
    echo '{"request_id":"synthetic-proposal","base":{"run":"BASE"},"scope":"batch","changes":[{"lever":"dedupe","old":"text","new":"all"}],"reason":"test","label":"test","purpose":"test","created_by":"synthetic"}' >input.json
    ./ariadne branch propose -runs runs -workspace work -in input.json
    ./ariadne branch preview -runs runs -workspace work -proposal "$proposal"
    ./ariadne branch authorize -runs runs -workspace work -proposal "$proposal" -preview 1 -by synthetic
    ./ariadne branch run -runs runs -workspace work -proposal "$proposal" -authorization "$auth" -request-id synthetic-run -by synthetic

檢查 work 下 requests、ledger、authorizations 無本機路徑、名稱或設備資料，直接複製到 p03 和 p04。不要重新生成或改寫已保存的位元組。完整運行封存含本機環境，只在產生樣本的機器以 ARIADNE_ORIGINALS 指向含 p03、p04 暫存目錄的父目錄測試完整重送。
