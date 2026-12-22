# P03 桌面合成 HTTP 回應

在 P03-E 根目錄執行。需要本機 Go、`/usr/bin/python3`、`Rscript` 與 base R。腳本只在標準輸出印出新的 fixture 目錄，不覆寫入庫資料。

```sh
set -eu
export TMPDIR="$(mktemp -d)"
export GOTOOLCHAIN=local GOPROXY=off GIT_OPTIONAL_LOCKS=0 TEST_TELEMETRY_DIR="$(mktemp -d)"
cd desktop/test/fixtures/p03
first="$(sh ./regen.sh)"
second="$(sh ./regen.sh)"
/usr/bin/python3 -I compare.py . "$first" "$second"
```

## 生成與隔離

[regen.sh](regen.sh) 不接受參數。每次用 `mktemp -d` 建暫存根與獨立的 runs、workspace、fixtures。檢查十份來源清單的 synthetic、files、真實路徑和符號連結，複製本工作區的 examples/p02-three-maps，並確認 runs 和 workspace 為空。自動確認只適用於這些新建目錄，授權、運行請求及採納的固定身份為 `synthetic-test（非研究者）`，備註為「合成 fixture，非研究者授權」。

1. `go build -o "$TMPDIR/ariadne" ./cmd/ariadne` 建置核心。在合成副本的 t01/base、t01/restore-one、v86/merge 上執行 `baseline run -manifest … -runs …` 建立三個基準。
2. `serve -runs … -workspace …` 只啟動一次。讀取握手後只向 127.0.0.1 發 HTTP 請求。腳本結束或失敗時關閉標準輸入，等待核心退出。
3. GET 杠桿與選區，POST 選區、判斷、提案、預覽。重送不同內容的同號提案應得 409，未授權運行應得 403。POST authorizations 明確傳入確認句及測試身份。運行、採納、掃描及摘要均走同一服務。
4. POST contrast 產生三行表，POST contrast/verify 分別送原表和只改一項 delta 的副本。另取得切換參考行、產品剔除和四格表。POST bounds 直接送入本工作區 examples/p03-bounds/t03.json。這三個唯讀端點嚴格檢查輸入，沒有 request_id 欄位。各項寫入使用角色名摘要前 32 位作獨立請求號，只有衝突負例刻意重用。

執行本組提案和掃描時，腳本等合成工作區內指定的預留檔出現，再以 GET proposals 擷取寫入結果前的狀態。預留檔只用於決定讀取時機，所有快照內容均取自 HTTP。若錯過該時段，腳本報錯。掃描部分完成時，第一鍵已成功、第二鍵已預留，其餘鍵未執行。這時 GET sweeps 的 summary 仍為 null，完成度取自逐鍵回執。所有 POST 都會等到回應才繼續。

## 角色

每個 JSON 檔名去掉副檔名即角色。完整回應移除尾端換行。暫存路徑以 `<RUNS>`、`<WORKSPACE>` 取代；對照表的命令及命令差異中以 `<PYTHON>` 代表 `/usr/bin/python3`。重放請求使用替換前的原表。以下索引容器只收納 HTTP 回應中的原物件。

| 角色 | 來源和內容 |
| --- | --- |
| baseline_tree、selections、locate_selection | 三份基準的科技樹、選區列表與沿單月語境返回係數的定位結果 |
| coefficient_base、coefficient_restore_one、class_base、class_restore_one | 兩份完整係數分布、同類新增四個月與扣掉已恢復月份後新增三個月的提案 |
| proposals_pending、proposals_sweep_ready、proposals_sweep_partial | 本組運行預留中、掃描授權後未執行、掃描部分完成的提案列表 |
| repeat_auth、repeat_result、proposals_multiple、repeat_adoption | 本組 v1 再次授權、第二次成功運行、兩份結果並存時的列表與第二次採納 |
| levers_base、levers_restore_one、levers_merge | GET runs/{run}/levers 的聲明及 current |
| selection、restore_selection、selection_saved | P02 兩基準的 POST 回應及 base 的 GET 單筆回應。均取 c00638 和 c00650 前兩個碼位 |
| judgment_v1、judgment_v2、judgments_empty、judgments | 六問、補證重開及前後列表 |
| group、record、global、product、keep、definition、cell 加 _proposal、_preview_v1、_result、_use | 本組、單條、全局、整款產品、V86 逐條、定義 b、後兩者組合。前三種後綴來自 POST，_use 取自 GET proposals 的授權預留 |
| group_preview_v2 | 新預覽版本，授權仍綁定 v1 |
| conflict、unauthorized、refusals、refusal | 409、403、攔截列表及其中未授權的原行 |
| local_auth、other_auth、cell_auth、sweep_auth | 四份 POST authorizations 回應 |
| group_adoption、record_adoption、adoptions | 兩份獨立採納及列表 |
| proposals_empty、proposals_authorized、proposals_manual、proposals、proposal_status_group | 建案前、局部授權後未運行、掃描前、掃描後的列表，及本組單筆狀態 |
| sweep、before、sweep_result、after | 建案、執行前 GET（summary 為 null）、運行回應、執行後 GET |
| proposals_dual_unused | 在 A、B 都已授權且均未執行時取得的 HTTP 提案列表。後續部分完成與 A 完成的快照亦逐鍵核對 B 尚未使用 |
| sweep_auth_b、proposals_dual_ready | 同一掃描的第二份授權與提案列表。A 已完成 48 鍵，B 尚未使用，GET sweeps 仍回 A 的摘要 |
| sweep_result_b、after_b、proposals_dual_done | 使用 B 執行後的 POST 摘要、GET 最新摘要與提案列表。逐鍵核對兩份獨立授權及各自的請求、運行與摘要 |
| sweep_proposals、sweep_previews、sweep_uses | 以單位鍵索引的 48 份提案、預覽單筆 GET、授權預留 |
| contrast、contrast_ref、contrast_product、contrast_grid | 基準、本組與全局加完整掃描，換參考，樣本不同，V86 缺依據格與逐節點追蹤 |
| contrast_verify_ok、contrast_verify_bad、bounds_t03 | 重放通過、差值篡改後的差異、T03 四列及 exclusive |

## 比較與負例

`compare.py` 逐套驗證選區、判斷、提案 ID 與正規化摘要、預覽版本和原始摘要、授權項、預留、運行、採納、掃描鍵、請求號、摘要及提案狀態。按角色和鍵對應各批次動態 ID 與摘要。提案列表按角色、採納按範圍對齊，時間 at、created_at 不比值。其餘欄位含輸出摘要、命令、成員、係數、差值和賦值仍逐欄比較。

在上述目錄執行下列命令。每次只改一份臨時副本，應得到四次 FAIL 且各退出 1。

```sh
/usr/bin/python3 -I - <<'PY'
from pathlib import Path
import json, shutil, tempfile, subprocess
for role in ('sweep','local_auth','contrast','levers_restore_one'):
    with tempfile.TemporaryDirectory() as temp:
        for f in Path('.').glob('[a-z]*.json'):
            shutil.copyfile(f, Path(temp)/f.name)
        file=Path(temp)/(role+'.json')
        data=json.loads(file.read_bytes())
        if role=='sweep':
            a,b=data['entries'][:2]
            a['proposal'],b['proposal']=b['proposal'],a['proposal']
        elif role=='local_auth': data['items'][0]['version']=2
        elif role=='contrast': data['rows'][1]['delta']='9.000000000000'
        else: data['current']['restore'][0]='08-2025-04'
        file.write_text(json.dumps(data))
        test=subprocess.run(['/usr/bin/python3','-I','compare.py','.',temp])
        print(role, 'exit',test.returncode, flush=True)
        if test.returncode!=1: raise RuntimeError(role)
PY
```
