# P03 桌面合成回應

在 P03-E 工作區根目錄執行。需本機 Go、`/usr/bin/python3`、`Rscript` 與 base R。腳本不接受參數，標準輸出只有新 fixture 目錄。重產不覆寫入庫資料。

```sh
set -eu
export TMPDIR="$(mktemp -d)"
export GOTOOLCHAIN=local GOPROXY=off GIT_OPTIONAL_LOCKS=0 TEST_TELEMETRY_DIR="$(mktemp -d)"
cd desktop/test/fixtures/p03
first="$(./regen.sh)"
second="$(./regen.sh)"
/usr/bin/python3 -I compare.py . "$first" "$second"
```

## 生成順序

完整的可執行命令、輸入 JSON 和退出碼檢查在 [regen.sh](regen.sh)。每次都用 `mktemp -d` 新建暫存根，在其中建空的 runs、workspace 和 fixtures。腳本先檢查十份清單的 synthetic、檔案路徑與連結，複製本工作區的 examples/p02-three-maps，確認 runs 和 workspace 為空，之後才發佈。只在這個流程中用偽終端確認，固定身份為 `synthetic-test（非研究者）`，授權備註為「合成 fixture，非研究者授權」。不得把偽終端確認片段套用於既有運行或研究工作區。

1. `go build -o "$TMPDIR/ariadne" ./cmd/ariadne` 建立離線核心。對副本 t01/base 與 v86/merge 執行 `baseline run -manifest … -runs …`。
2. `serve -runs … -workspace …` 在迴環位址接收 P02 的 `POST /v1/selections`。選取 c00638、c00650 各前兩個碼位，保留回應及磁碟原件，關閉標準輸入並等核心退出。
3. 以下 `branch` 子命令都傳入腳本自建的 `-runs` 與 `-workspace`。`judge -in` 做兩版判斷。`propose -in` 建五份提案，逐份 `preview -proposal`，group 額外產生 v2。兩份局部提案都固定判斷 v1。
4. `run -proposal … -request-id … -by …` 無授權應退出 2，取 refusals.jsonl。接著 `authorize -in` 綁定 group、record 的 v1，`authorize -proposal … -preview 1` 綁定 cell。各執行 `run -authorization …` 並收集預留。cell 缺依據時 CLI 退出 1，運行腳本退出 3。只對成功的 group 和 record 分別執行 `adopt -proposal … -run … -by …`。
5. `sweep create -base … -lever restore -each unit` 後執行 `sweep summary`、`authorize -sweep`、`sweep run -sweep … -authorization … -request-id …`、`sweep summary -sweep … -authorization …`。

## 角色與比較

每個 JSON 的檔名去掉副檔名即角色名。CLI 輸出移除結尾換行，保留 Go 欄位順序與跳脫。若輸出含暫存運行或工作區絕對路徑，分別改寫為 `<RUNS>`、`<WORKSPACE>`。本組綁定檔未含這些路徑。

| 角色 | 內容 |
| --- | --- |
| selection、selection_saved | P02 回應及其 selection.json |
| judgment_v1、judgment_v2 | 六問及補證重開 |
| group、record、keep、definition、cell 加 _proposal、_preview_v1 | 本組、單條、V86 逐條、定義 b、後兩者組合 |
| group_preview_v2 | 同提案後續版本，授權仍指向 v1 |
| refusal、local_auth、cell_auth、sweep_auth | 攔截原行、三份授權 |
| group、record、cell 加 _use、_result | 派發預留與 CLI 運行結果。Result 本身沒有提案和授權欄位 |
| group_adoption、record_adoption | 兩份獨立採納 |
| sweep、before、sweep_result、after | 固定掃描與第 1、2、3 版摘要 |
| sweep_proposals、sweep_previews、sweep_uses | 以單位鍵索引的原始提案、v1 預覽、預留，各 48 份。索引僅為測試檔案容器 |

`compare.py` 逐套核對提案 ID、正規化內容摘要、選區與判斷、預覽版本及原始 JSON 摘要、授權項、預留、運行、採納、掃描鍵與摘要。再依角色及掃描鍵對應不同批次的動態 ID 和摘要，時間欄位 at、created_at 不比值。固定請求編號、版本、清單、槓桿、聲明和輸出摘要、成員及數值等仍逐欄比較。掃描的提案請求編號由掃描 ID 和鍵衍生，先重算再按鍵對應。

## 負例

接續上述命令，只改兩個暫存副本。兩次比對應分別指出第一鍵的 proposal 與第一授權項的 version，退出 1。

```sh
/usr/bin/python3 -I - "$first" "$second" <<'PY'
import json, sys
from pathlib import Path
p = Path(sys.argv[1]) / 'sweep.json'
s = json.loads(p.read_bytes())
a, b = s['entries'][:2]
a['proposal'], b['proposal'] = b['proposal'], a['proposal']
p.write_text(json.dumps(s))
p = Path(sys.argv[2]) / 'local_auth.json'
a = json.loads(p.read_bytes())
a['items'][0]['version'] = 2
p.write_text(json.dumps(a))
PY
for copy in "$first" "$second"; do
  if /usr/bin/python3 -I compare.py . "$copy"; then exit 1; else test "$?" -eq 1; fi
done
```
