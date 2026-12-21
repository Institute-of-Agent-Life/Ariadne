# S01-F r8 合成樣例回報

基準為 s01/f 的 8392d3be41fd76f5e5b9f068d2cf601850697fc6。表內的通過指樣例測試通過。正式清單維持 15 項 pending、2 項延後 n/a，final 為 false。

## 變更與判據

|項目|檔案|修正前|修正後及依據|
|---|---|---|---|
|F1|access.json、scenarios.py、generate.py|base 同時在途及被刪|base 已成功。受限批次的 pending-run 與 share-lease 先擋下請求，refused 無事件。停止、access_revoked 終態及隔離、另一份租約解除齊全才重算並續刪。after_terminal 記錄事件和已刪運行。|
|F2|sources/authorization-use.json、live.py、scenarios.py、access.json|手填 consumed|用真實請求、授權項、使用、派生和回執交叉核對後改用固定別名。首次 Item 0 消耗一次，同號重送仍為一次。proposal_retained 以刪除紀錄及固定綁定查用量，缺基準不重用授權。|
|F3|estimate.py、models/*/{estimate.py,manifest.json,model.json}、model_check.py|無條件估全部項，歧義依目標因素單向判定|命令決定入模項，核對目標、公式與逐列設計。只支援無截距及 cluster_g。另列 xw、xz 候選，依樣本框重新相乘。清單同步腳本和模型摘要。|
|F4|tables.json、inventory.py、live.py|只比 CSV 格值與欄號|新增 comparison。P01 成功對照、清單及參考檔摘要、區塊、目標行、三欄原文及位置均相符才復現。證據不足降為 numeric_match 並列 gaps。|
|F5|legacy/、tables.json、inventory.py、live.py|以現存檔互比|scripts 固定五個封存相對路徑與摘要，另存改名映射。獨立歷史基準不參與模型覆蓋。|
|F6|coverage.json、scenarios.py、premises.py、generate.py|讀 direction，固定條件不全|九組逐筆核對基準引用、目標、固定輸入、腳本、依賴、命令、模型、樣本、設定、變更及項目。從基準估計求方向，零只列正負零與上下界。|
|F7|story.json、sources/pending.json、scenarios.py、premises.py、live.py|前提建立義務，只留種類|提案以案例和槓桿改動定位。解析來源及預覽，四欄完全相符才合併。details 保留 also_from 和缺少的五欄 null。|
|F8|generate.py、test_revision.py|只巡覽預定輸出|發布前核對來源集合與內容。副本多檔或少檔且答案待更新時，位元組與時間戳均不變。|
|F9|contracts.py、premises.py、acceptance/check.py|不可雜湊路徑失去定位，evidence 物件可冒充列表|先檢查字串鍵與路徑，證據限不重複字串列表。|
|I1|acceptance/python.json、scope.json、check.py、ci/checks.py|只查收到的結果|核對固定集合、必備定位和每個方法恰好一次通過。CI 只調整 check_s01。|
|I2|acceptance/check.py、test_acceptance.py|stats 遮住身份|先收逐筆結果，同報子項、檔案、方法與 stats.unexpected。合成統計由結果計算。|
|I3|scenarios.py、test_census.py|keep_citation、collected_at 未參與|前者決定 citations，後者必須先於或同時於相應政策。逐欄停用前提重算，精確核對不影響結果的路徑。|

### expected.json 的逐項差異

以下依基準和工作區的 JSON 結構比對。既有數值以原始值比較。

|欄位|之前|現在|
|---|---|---|
|access.after_terminal|未列|新增 status、running、events、runs、alternative_runs|
|access.before.quarantine|['base']|['pending-run', 'share-lease']|
|access.citations|未列|['may', 'paper']|
|access.proposal_retained|未列|[{'run': 'child', 'erased': False, 'rerun_allowed': False}]|
|access.refused|未列|新增 status、running、events|
|access.running|['base']|['pending-run', 'share-lease']|
|models.base.ambiguous_in_sample|未列|['xw', 'xz']|
|models.broken_map.ambiguous_in_sample|未列|['xw', 'xz']|
|models.inflated.ambiguous_in_sample|未列|['xw', 'xz']|
|models.inflated_legacy.ambiguous_in_sample|未列|['xw', 'xz']|
|models.legacy.ambiguous_in_sample|未列|['xw', 'xz']|
|models.mismatch.ambiguous_in_sample|未列|['xw', 'xz']|
|models.paths.ambiguous_in_sample|未列|['xw', 'xz']|
|models.script_failed.ambiguous_in_sample|未列|['xw', 'xz']|
|models.square.ambiguous_in_sample|未列|['xw', 'xz']|
|models.swapped.ambiguous_in_sample|未列|['xw', 'xz']|
|models.weighted.ambiguous_in_sample|未列|['xw', 'xz']|
|old.gaps|未列|新增 no_script、image、other_column、latex、namesake|
|tree.details|未列|新增 budget_confirm、conflict、deadline、dispute、researcher_input、run_authorization、tool_grant|

## 驗收測試定位

- acceptance/scope.json SHA-256 為 `b9abeebc881ee19112d381d05cb621d745e49827e0de46cd2eea3e11beadd948`。
- acceptance/python.json SHA-256 為 `52106bfb3234ae65cf6af6ea08775b16d281f716b714ba54ecf3deccd0612859`。
固定表共 117 個方法。原 scope 摘要為 `856342a3cc69e69edd27e73aa60e7de5824a889ea3d133132b8c1dde04a14029`。下表只列新增的 fixture，原先均無定位。去除新增定位後逐欄等於基準。R01.12 無合成檢索推導，保留 core 和 e2e。

|子項|類型|檔案|類別及方法|斷言|
|---|---|---|---|---|
|R01.09|fixture|examples/s01-details/test_revision.py|Tree.test_pending_details|四欄身份和通知合併，缺少的待決內容為空|
|R01.10|fixture|examples/s01-details/test_revision.py|Tree.test_heartbeat|純心跳無進度|
|R01.11|fixture|examples/s01-details/test_revision.py|Tree.test_groups|四個研究問題各十個成員|
|R01.19|fixture|examples/s01-details/test_revision.py|Tree.test_away|依來源進度與離開時間列出新增 n4|
|R04.05|fixture|examples/s01-details/test_revision.py|Project.test_inventory|同名、重複、缺件和略過分列|
|R09.01/csv-tex|fixture|examples/s01-details/test_revision.py|Project.test_columns|欄位復現、數值相同、矛盾及候選|
|R09.03|fixture|examples/s01-details/test_revision.py|Models.test_overlap|退出鍵與三項重疊|
|R09.04|fixture|examples/s01-details/test_revision.py|Models.test_absorbed|固定效果吸收 w|
|R09.05|fixture|examples/s01-details/test_revision.py|Models.test_variation|w 組內為零而交互仍有變化|
|R09.07|fixture|examples/s01-details/test_revision.py|Models.test_deletion|逐一與聯合刪除後的估計、標準誤與降秩|
|R09.13|fixture|examples/s01-details/test_revision.py|Models.test_support|共同支持、範圍外推與條件預測值|
|R10.08|fixture|examples/s01-details/test_revision.py|Coverage.test_coverage|四組覆蓋、最壞值與時期不符|
|R18.06|fixture|examples/s01-details/test_revision.py|Project.test_script_changed|只改目前腳本不影響其他歷史映射|
|R18.06|fixture|examples/s01-details/test_details.py|Details.test_live|五個腳本逐一比對可信封存|
|R18.08/local|fixture|examples/s01-details/test_revision.py|Access.test_resume|撤權擋刪、續刪與遺失缺口|
|R18.08/local|fixture|examples/s01-details/test_revision.py|Access.test_retained|已用授權不可重用|

## 測試命令與結果

先以兩個解譯器各跑下列測試。前兩批在基準工作區只加入測試，第三批在基準匯出副本加入方法。ERROR 表示基準缺少欄位、接口或拋出非預期例外。通過的對照保留。後加的刪除紀錄摘要反例在本輪修正中的實作上先測，兩版都得到 AssertionError 及退出碼 1。最後加強 simple 真實腳本、聯合刪除與範圍外推的成功斷言。基準缺少 authorization-use.json，相關基準 ERROR 不計為語義拒絕。追加反例在修正中的用量函式才重現摘要漏判。

```sh
p=examples/s01-details
for py in /usr/bin/python3 /opt/anaconda3/bin/python3; do
  "$py" -I "$p/test_revision.py" -v
  "$py" -I "$p/test_acceptance.py" -v
  "$py" -I "$p/test_revision.py" Coverage.test_combined_fault Tree.test_pending_version Tree.test_binding_separates Access.test_wrong_item Access.test_wrong_preview Project.test_other_manifest Project.test_reading -v
  "$py" -I "$p/test_revision.py" Access.test_wrong_deletion -v
  "$py" -I "$p/test_revision.py" Access.test_wrong_deletion Models.test_deletion Models.test_simple_fit -v
done
```

3.9.6 基準第一、二批，以下各次退出碼均為 1。

```text
Ran 80 tests in 49.716s
FAILED (failures=54, errors=9)
Ran 17 tests in 41.748s
FAILED (failures=13)
```

3.9.6 基準第三批，以下各次退出碼均為 1。

```text
Ran 7 tests in 0.047s
FAILED (failures=1, errors=6)
```

3.9.6 本輪追加反例，以下各次退出碼均為 1。

```text
Ran 1 test in 0.009s
FAILED (failures=1)
```

3.9.6 再次在基準副本核對聯合刪除、單項估計及刪除摘要，以下各次退出碼均為 1。

```text
Ran 3 tests in 0.038s
FAILED (failures=1, errors=1)
```

3.12.7 基準第一、二批，以下各次退出碼均為 1。

```text
Ran 80 tests in 34.475s
FAILED (failures=54, errors=9)
Ran 17 tests in 5.715s
FAILED (failures=13)
```

3.12.7 基準第三批，以下各次退出碼均為 1。

```text
Ran 7 tests in 0.046s
FAILED (failures=1, errors=6)
```

3.12.7 本輪追加反例，以下各次退出碼均為 1。

```text
Ran 1 test in 0.007s
FAILED (failures=1)
```

3.12.7 再次在基準副本核對聯合刪除、單項估計及刪除摘要，以下各次退出碼均為 1。

```text
Ran 3 tests in 0.049s
FAILED (failures=1, errors=1)
```

### 正常、失敗與恢復

以兩個解譯器分開執行。曾與 CI 副本同時跑，工作區 3.9 一次總耗時 339 秒，3.12 的普查一次 61.53 秒，另一個改名副本的普查 69.21 秒，後兩者觸發 60 秒門檻。略過測試的副本另有兩次普查在 60.62 與 144.91 秒逾時，分開進程後有一次 104.11 秒。這些未跑到目標斷言的結果均未作通過證據。最終將 30 例分到三個獨立副本，每例仍開新進程，縮小變異在記憶體中的 JSON 序列化成本，保留原時限。下列兩版分開計時。

```sh
export GIT_OPTIONAL_LOCKS=0 GOPROXY=off GOTOOLCHAIN=local
export TMPDIR="$(mktemp -d)"
export TEST_TELEMETRY_DIR="$(mktemp -d)"
d="$(mktemp -d)"; export COPYFILE_DISABLE=1; git archive HEAD | tar -x -C "$d"
{ git diff --name-only --diff-filter=ACMR -z; git ls-files -o --exclude-standard -z; } | tar --null -T - -cf - | tar -xf - -C "$d"
git diff --name-only --diff-filter=D -z | (cd "$d" && xargs -0 rm -f)
echo "$d" > "$TMPDIR/copy"
for path in examples/s01-details ci; do
 diff -r -x '._*' -x '__pycache__' "$path" "$d/$path"
done
echo "diff=0 $d"
p=examples/s01-details/acceptance/python.json
rm "$d/$p"
diff -r -x '._*' -x '__pycache__' examples/s01-details "$d/examples/s01-details" && exit 5 || test $? -eq 1
cp "$p" "$d/$p"
diff -r -x '._*' -x '__pycache__' examples/s01-details "$d/examples/s01-details"
echo "restore=0"
cd "$d"
p=examples/s01-details
for py in /usr/bin/python3 /opt/anaconda3/bin/python3; do
  export TMPDIR="$(mktemp -d)"
  "$py" -I "$p/check.py"
  "$py" -I "$p/acceptance/check.py"
  "$py" -I -B -m unittest discover -s "$p" -v
done
```

兩個目錄的 diff 均為 0。在副本漏掉固定表後 diff 為 1，輸出 `Only in examples/s01-details/acceptance: python.json`，恢復後為 0。

Python 3.9.6

```text
PASS synthetic S01 14 models, tree, inventory, old tables, flow, support, coverage, access
check.py exit=0
PASS synthetic S01 17 final False 未驗證執行結果
acceptance/check.py exit=0
PASS synthetic S01 17 final False 未驗證執行結果
合計 7497 7495 2 0 0 0 integrity 426 subprocess 30
無前提合計 2014 777 1102 135 0 0
baseline run base exit 0 succeeded reproduced=true
baseline run legacy exit 0 succeeded reproduced=true
baseline run inflated exit 0 succeeded reproduced=true
baseline run inflated_legacy exit 0 succeeded reproduced=true
baseline run mismatch exit 0 succeeded reproduced=true
baseline run absorbed exit 0 succeeded -
baseline run square exit 0 succeeded reproduced=true
baseline run rank_drop exit 0 succeeded reproduced=true
baseline run paths exit 0 succeeded reproduced=true
baseline run ambiguous exit 0 succeeded reproduced=true
baseline run broken_map exit 0 succeeded reproduced=true
baseline run swapped exit 0 succeeded reproduced=true
baseline run weighted exit 0 succeeded reproduced=true
baseline run script_failed exit 1 failed synthetic failure after fit
branch run replay 0 equal, new request 2 没有匹配授权或额度已用尽
branch run exit 0 succeeded {"proposal": "prop-0661eef8fe4a49f55e0b6c7b430d4875", "content_sha256": "75fd31011a4b5cd0d309411fcd878c54a137ca4bfdb182b22076a6f6f419b6ac", "base_run": "20261221T131620.759672000Z-OTRHMOEHV5Y3RWYMMQ4MRG2HQM", "base_run_sha256": "761622da123c8b1ef481b13caaf1e58e80a866806af46335a2a3586a97130532", "changes": [{"lever": "dedupe", "old": "exclude", "new": "text"}, {"lever": "definition", "old": "standard", "new": "review"}], "preview": {"version": 1, "sha256": "c64c931da837abeec373f156a7dda9780b62a54293fe01a0831e6efc70a3b0f2"}, "mode": "run", "request_id": "s01-run", "authorization": "auth-1faf813acd6d01ed38472540057a9cc0", "item": 0, "sweep_key": ""}
baseline derived exit 2 no run.json
aliases {'prop-397710d78ec3e2363718c42cf3b2bb68': 'n1', 'prop-0661eef8fe4a49f55e0b6c7b430d4875': 'n3', 'prop-015d3266b7220d315525cb2e5ed9d01a': 'n2'} uses 1 item 0 replay identical
baseline run legacy/ exit 0 succeeded reproduced=true archive 5
baseline run separator exit 0 succeeded compare 0 reproduced=false target 目標行不存在
baseline run target exit 0 succeeded compare 0 reproduced=false target 目標行不存在
baseline run block exit 0 succeeded compare 0 reproduced=false block 區塊無法確認，找不到指定的起始行
Ran 117 tests in 56.575s
OK
tamper 2 清冊雜湊不符 outputs/out/frame.csv
PASS synthetic artifacts, P03, P04, P01 recovery
unittest exit=0 seconds=57
```

Python 3.12.7

```text
PASS synthetic S01 14 models, tree, inventory, old tables, flow, support, coverage, access
check.py exit=0
PASS synthetic S01 17 final False 未驗證執行結果
acceptance/check.py exit=0
PASS synthetic S01 17 final False 未驗證執行結果
合計 7497 7495 2 0 0 0 integrity 426 subprocess 30
無前提合計 2014 777 1102 135 0 0
baseline run base exit 0 succeeded reproduced=true
baseline run legacy exit 0 succeeded reproduced=true
baseline run inflated exit 0 succeeded reproduced=true
baseline run inflated_legacy exit 0 succeeded reproduced=true
baseline run mismatch exit 0 succeeded reproduced=true
baseline run absorbed exit 0 succeeded -
baseline run square exit 0 succeeded reproduced=true
baseline run rank_drop exit 0 succeeded reproduced=true
baseline run paths exit 0 succeeded reproduced=true
baseline run ambiguous exit 0 succeeded reproduced=true
baseline run broken_map exit 0 succeeded reproduced=true
baseline run swapped exit 0 succeeded reproduced=true
baseline run weighted exit 0 succeeded reproduced=true
baseline run script_failed exit 1 failed synthetic failure after fit
branch run replay 0 equal, new request 2 没有匹配授权或额度已用尽
branch run exit 0 succeeded {"proposal": "prop-86182e5af812c375a0e1446ee1a64180", "content_sha256": "6bdd8aa9b084d9c6eeba8f65c5d79a2ff10cb90f85faba2853303fa5f95a26dc", "base_run": "20261221T131654.830831000Z-PZYNFDM2PKENLBBHQ6U4VUMH24", "base_run_sha256": "6398115783a830a04bd0b6355f61b5e4704af0833d5976f8674e8d0c3074e89f", "changes": [{"lever": "dedupe", "old": "exclude", "new": "text"}, {"lever": "definition", "old": "standard", "new": "review"}], "preview": {"version": 1, "sha256": "a76704d76e38240e3060e61c1c4cee3a5146e6b3f489b26651930fb857d811a6"}, "mode": "run", "request_id": "s01-run", "authorization": "auth-d062a7f14662ff1906f099e2ed78916c", "item": 0, "sweep_key": ""}
baseline derived exit 2 no run.json
aliases {'prop-86182e5af812c375a0e1446ee1a64180': 'n3', 'prop-8fb557ca00e2f3e573f2db3283fe247d': 'n1', 'prop-a02006321fefe0b6b4b8f8f7acd278eb': 'n2'} uses 1 item 0 replay identical
baseline run legacy/ exit 0 succeeded reproduced=true archive 5
baseline run separator exit 0 succeeded compare 0 reproduced=false target 目標行不存在
baseline run target exit 0 succeeded compare 0 reproduced=false target 目標行不存在
baseline run block exit 0 succeeded compare 0 reproduced=false block 區塊無法確認，找不到指定的起始行
Ran 117 tests in 29.613s
OK
tamper 2 清冊雜湊不符 outputs/out/frame.csv
PASS synthetic artifacts, P03, P04, P01 recovery
unittest exit=0 seconds=30
```

真實測試由 Details.test_live 建置 `go build -o "$tmp/ariadne" ./cmd/ariadne`，每次在專屬目錄執行。模型清單逐一使用 baseline run，成功狀態獨立讀 run.json。absorbed 不做數字對照，script_failed 須同時符合退出碼 1、failed 及腳本原因。三次定位反例的 compare 返回 0 但都未復現。重放同一派生請求得到同一回執，新請求無剩餘授權。竄改一位元組後拒絕，還原後重新對照成功。

### S01 專用 CI

刪除與改名在同一乾淨副本依序執行。普查調整後重新匯出副本測略過及恢復，四次都從完整 test_revision.py 開始。順序為移除 Tree.test_pending_details、改名為 test_changed、加 unittest.skip、恢復原狀。每次另建空工作目錄和空結果目錄。命令僅收集本階段。

```sh
results="$(mktemp -d)"
temp="$(mktemp -d)"
TMPDIR="$temp" /opt/anaconda3/bin/python3 -I -c 'import runpy,sys;from pathlib import Path;runpy.run_path("ci/checks.py")["check_s01"](Path(sys.argv[1]))' "$results"
```

```text
delete /var/folders/xd/1qtnjp4s4kv_9z6x7bq465kw0000gn/T/tmp.N75cTIwido /var/folders/xd/1qtnjp4s4kv_9z6x7bq465kw0000gn/T/tmp.iANMZIxevI rc=1
python.json 116 {'passed': 116}
Ran 17 tests in 1.843s
Ran 3 tests in 10.785s
Ran 9 tests in 28.049s
Ran 87 tests in 0.924s
FAIL python.json ['R01.09 python examples/s01-details/test_revision.py Tree test_pending_details: missing']
rename /var/folders/xd/1qtnjp4s4kv_9z6x7bq465kw0000gn/T/tmp.TXyJAWhbAb /var/folders/xd/1qtnjp4s4kv_9z6x7bq465kw0000gn/T/tmp.oFcdxdoiJ7 rc=1
python.json 117 {'passed': 117}
Ran 17 tests in 1.835s
Ran 3 tests in 11.032s
Ran 9 tests in 92.029s
Ran 88 tests in 4.709s
FAIL python.json ["python examples/s01-details/test_revision.py Tree test_changed: ['passed']", 'R01.09 python examples/s01-details/test_revision.py Tree test_pending_details: missing']
skip /var/folders/xd/1qtnjp4s4kv_9z6x7bq465kw0000gn/T/tmp.qDgTpTj3Z2 /var/folders/xd/1qtnjp4s4kv_9z6x7bq465kw0000gn/T/tmp.zGvp5dHwLT rc=1
python.json 117 {'passed': 116, 'skipped': 1}
Ran 17 tests in 2.747s
Ran 3 tests in 25.260s
Ran 9 tests in 41.137s
Ran 88 tests in 0.954s
FAIL python.json ["R01.09 python examples/s01-details/test_revision.py Tree test_pending_details: ['skipped']"]
normal /var/folders/xd/1qtnjp4s4kv_9z6x7bq465kw0000gn/T/tmp.YfriVsM4kJ /var/folders/xd/1qtnjp4s4kv_9z6x7bq465kw0000gn/T/tmp.LZvjUjXn8o rc=0
python.json 117 {'passed': 117}
Ran 17 tests in 3.274s
Ran 3 tests in 17.768s
Ran 9 tests in 25.700s
Ran 88 tests in 0.506s
PASS synthetic S01 Python 117 fixtures 14
```

合成四類報告另由 test_acceptance.py 在暫存目錄驗證。移除單項及全部 fixture、更新摘要仍須失敗，定位不存在、重複、漏跑、略過、意外新增及失敗亦分開驗證。真實的四類整合結果未執行。

### 其他檢查

```sh
p=examples/s01-details
/usr/bin/python3 -I "$p/generate.py"
/opt/anaconda3/bin/python3 -I "$p/generate.py"
git diff --check
git ls-files -o --exclude-standard -z | while IFS= read -r -d '' f; do
  git diff --no-index --check -- /dev/null "$f"
done
find "$p" -name '*.json' ! -name '._*' | while read -r f; do
  /usr/bin/python3 -I -m json.tool "$f" >/dev/null
done
```

另以 CI 實收的 python.json 核對定位。保留全部測試結果，在副本移除一項或全數定位並更新 scope 摘要，再恢復。

```text
one 1 FAIL R01.09 fixture required
all 1 FAIL R01.09 fixture required
restored 0 PASS synthetic S01 Python 117 fixtures 14
```

兩版重建都輸出 `PASS synthetic S01 202 files 14 models`，退出碼均為 0。按相對路徑排序逐檔比對 SHA-256，另比連結目標，共 224 行。兩次 cmp 和前後 git status 比對均為 0。這份回報的文字於重建檢查之後補入。

git diff --check 無輸出，返回 0。下列 15 個新增檔逐一使用 --no-index --check，返回 1 代表檔案有別於 /dev/null，逐項檢查輸出均空。96 個 JSON 均通過 json.tool，失敗清單為空。

```text
no-index rc=1 empty examples/s01-details/REVISION.md
no-index rc=1 empty examples/s01-details/acceptance/python.json
no-index rc=1 empty examples/s01-details/legacy/a/analyse.R
no-index rc=1 empty examples/s01-details/legacy/b/analyse.R
no-index rc=1 empty examples/s01-details/legacy/c/analyse.R
no-index rc=1 empty examples/s01-details/legacy/estimate.py
no-index rc=1 empty examples/s01-details/legacy/gone.R
no-index rc=1 empty examples/s01-details/legacy/input.csv
no-index rc=1 empty examples/s01-details/legacy/keys.csv
no-index rc=1 empty examples/s01-details/legacy/manifest.json
no-index rc=1 empty examples/s01-details/legacy/old.R
no-index rc=1 empty examples/s01-details/legacy/old.csv
no-index rc=1 empty examples/s01-details/sources/authorization-use.json
no-index rc=1 empty examples/s01-details/sources/pending.json
no-index rc=1 empty examples/s01-details/test_revision.py
```


### 方法明細

「拒絕」要求具名錯誤。「合法」包含合法輸入導出的降級、阻擋或其他結論變更。「等價」核對同一結果。「對照」為既有劇本的正常結論。混合測試另標普查、失敗與恢復。基準未單獨重跑的方法以空格表示。

|項目|檔案|方法|類別|前 3.9|前 3.12|後 3.9|後 3.12|
|---|---|---|---|---|---|---|---|
|F9|test_acceptance.py|Acceptance.test_object_evidence|拒絕|FAIL|FAIL|PASS|PASS|
|F9|test_acceptance.py|Acceptance.test_nonstring_evidence|拒絕|FAIL|FAIL|PASS|PASS|
|F9|test_acceptance.py|Acceptance.test_duplicate_evidence|拒絕|ok|ok|PASS|PASS|
|I2|test_acceptance.py|Acceptance.test_playwright_failure|拒絕|FAIL|FAIL|PASS|PASS|
|I1|test_acceptance.py|Acceptance.test_deleted|拒絕|FAIL|FAIL|PASS|PASS|
|I1|test_acceptance.py|Acceptance.test_renamed|拒絕|FAIL|FAIL|PASS|PASS|
|I1|test_acceptance.py|Acceptance.test_skipped|拒絕|FAIL|FAIL|PASS|PASS|
|I1|test_acceptance.py|Acceptance.test_duplicate|拒絕|FAIL|FAIL|PASS|PASS|
|I1|test_acceptance.py|Acceptance.test_extra|拒絕|FAIL|FAIL|PASS|PASS|
|I1|test_acceptance.py|Acceptance.test_failed|拒絕|FAIL|FAIL|PASS|PASS|
|I1|test_acceptance.py|Acceptance.test_no_fixture|拒絕|FAIL|FAIL|PASS|PASS|
|I1|test_acceptance.py|Acceptance.test_empty_fixtures|拒絕|FAIL|FAIL|PASS|PASS|
|I1|test_acceptance.py|Acceptance.test_unknown_fixture|拒絕|FAIL|FAIL|PASS|PASS|
|I1|test_acceptance.py|Acceptance.test_complete|對照|FAIL|FAIL|PASS|PASS|
|I1|test_acceptance.py|Acceptance.test_results|通過與拒絕|ok|ok|PASS|PASS|
|I1|test_acceptance.py|Acceptance.test_scope|通過與拒絕|ok|ok|PASS|PASS|
|I1|test_acceptance.py|Acceptance.test_final_and_evidence|通過與拒絕|ok|ok|PASS|PASS|
|I3|test_census.py|Census.test_semantic_census|普查| | |PASS|PASS|
|I3|test_census.py|Census.test_ledgers|普查| | |PASS|PASS|
|I3|test_census.py|Census.test_without_premises|普查| | |PASS|PASS|
|綜合|test_details.py|Details.test_regeneration|等價| | |PASS|PASS|
|綜合|test_details.py|Details.test_zero_writes|拒絕| | |PASS|PASS|
|綜合|test_details.py|Details.test_live|實跑與恢復| | |PASS|PASS|
|綜合|test_details.py|Details.test_counterexamples|拒絕| | |PASS|PASS|
|綜合|test_details.py|Details.test_false_conclusions|拒絕| | |PASS|PASS|
|綜合|test_details.py|Details.test_secrets|拒絕| | |PASS|PASS|
|綜合|test_details.py|Details.test_malformed|拒絕| | |PASS|PASS|
|綜合|test_details.py|Details.test_square_support|對照| | |PASS|PASS|
|綜合|test_details.py|Details.test_other_inputs|對照| | |PASS|PASS|
|F3|test_revision.py|Models.test_simple_target|拒絕|FAIL|FAIL|PASS|PASS|
|F3|test_revision.py|Models.test_simple_fit|合法|FAIL|FAIL|PASS|PASS|
|F3|test_revision.py|Models.test_simple_script|拒絕|FAIL|FAIL|PASS|PASS|
|F3|test_revision.py|Models.test_intercept|拒絕|FAIL|FAIL|PASS|PASS|
|F3|test_revision.py|Models.test_correction|拒絕|FAIL|FAIL|PASS|PASS|
|F3|test_revision.py|Models.test_formula|拒絕|FAIL|FAIL|PASS|PASS|
|F3|test_revision.py|Models.test_symmetric|等價|FAIL|FAIL|PASS|PASS|
|F3|test_revision.py|Models.test_reverse_candidates|等價|ERROR|ERROR|PASS|PASS|
|F3|test_revision.py|Models.test_one_row|合法|ok|ok|PASS|PASS|
|F3|test_revision.py|Models.test_absorbed|對照|ok|ok|PASS|PASS|
|F3|test_revision.py|Models.test_variation|對照|ok|ok|PASS|PASS|
|F3|test_revision.py|Models.test_overlap|對照|ok|ok|PASS|PASS|
|F3|test_revision.py|Models.test_deletion|對照|ok|ok|PASS|PASS|
|F3|test_revision.py|Models.test_support|對照|ok|ok|PASS|PASS|
|F4|test_revision.py|Project.test_separator|合法|FAIL|FAIL|PASS|PASS|
|F4|test_revision.py|Project.test_target_line|合法|FAIL|FAIL|PASS|PASS|
|F4|test_revision.py|Project.test_block|合法|FAIL|FAIL|PASS|PASS|
|F4|test_revision.py|Project.test_reference|合法|FAIL|FAIL|PASS|PASS|
|F4|test_revision.py|Project.test_no_comparison|合法|FAIL|FAIL|PASS|PASS|
|F4|test_revision.py|Project.test_failed_compare|合法|FAIL|FAIL|PASS|PASS|
|F4|test_revision.py|Project.test_columns|對照|ok|ok|PASS|PASS|
|F5|test_revision.py|Project.test_inventory|對照|ok|ok|PASS|PASS|
|F5|test_revision.py|Project.test_script_changed|合法|FAIL|FAIL|PASS|PASS|
|F5|test_revision.py|Project.test_same_name|對照|ok|ok|PASS|PASS|
|F5|test_revision.py|Project.test_confirmed_rename|對照|ok|ok|PASS|PASS|
|F5|test_revision.py|Project.test_rename_then_edit|合法|ok|ok|PASS|PASS|
|F5|test_revision.py|Project.test_missing_script|對照|ok|ok|PASS|PASS|
|F5|test_revision.py|Project.test_archive_path|拒絕|ERROR|ERROR|PASS|PASS|
|F5|test_revision.py|Project.test_archive_hash|拒絕|ERROR|ERROR|PASS|PASS|
|F6|test_revision.py|Coverage.test_coverage|對照|ok|ok|PASS|PASS|
|F6|test_revision.py|Coverage.test_zero_base|合法|FAIL|FAIL|PASS|PASS|
|F6|test_revision.py|Coverage.test_changes|合法|FAIL|FAIL|PASS|PASS|
|F6|test_revision.py|Coverage.test_sample_rule|合法|FAIL|FAIL|PASS|PASS|
|F6|test_revision.py|Coverage.test_script|合法|FAIL|FAIL|PASS|PASS|
|F6|test_revision.py|Coverage.test_input|合法|FAIL|FAIL|PASS|PASS|
|F6|test_revision.py|Coverage.test_dependency|合法|FAIL|FAIL|PASS|PASS|
|F6|test_revision.py|Coverage.test_model|合法|FAIL|FAIL|PASS|PASS|
|F6|test_revision.py|Coverage.test_settings|合法|FAIL|FAIL|PASS|PASS|
|F6|test_revision.py|Coverage.test_term|合法|FAIL|FAIL|PASS|PASS|
|F6|test_revision.py|Coverage.test_command|合法|FAIL|FAIL|PASS|PASS|
|F6|test_revision.py|Coverage.test_base_binding|合法|FAIL|FAIL|PASS|PASS|
|F6|test_revision.py|Coverage.test_terms|合法|ok|ok|PASS|PASS|
|F1|test_revision.py|Access.test_no_terminal|合法|FAIL|FAIL|PASS|PASS|
|F1|test_revision.py|Access.test_only_lease|合法|FAIL|FAIL|PASS|PASS|
|F1|test_revision.py|Access.test_no_release|合法|FAIL|FAIL|PASS|PASS|
|F1|test_revision.py|Access.test_late_terminal|合法|FAIL|FAIL|PASS|PASS|
|F1|test_revision.py|Access.test_other_job|合法|FAIL|FAIL|PASS|PASS|
|F1|test_revision.py|Access.test_other_lease|合法|FAIL|FAIL|PASS|PASS|
|F1|test_revision.py|Access.test_no_stop|合法|FAIL|FAIL|PASS|PASS|
|F1|test_revision.py|Access.test_resume|阻擋與恢復|ERROR|ERROR|PASS|PASS|
|F2|test_revision.py|Access.test_wrong_run|拒絕|FAIL|FAIL|PASS|PASS|
|F2|test_revision.py|Access.test_wrong_request|拒絕|FAIL|FAIL|PASS|PASS|
|F2|test_revision.py|Access.test_wrong_digest|拒絕|FAIL|FAIL|PASS|PASS|
|F2|test_revision.py|Access.test_wrong_base|拒絕|FAIL|FAIL|PASS|PASS|
|F2|test_revision.py|Access.test_wrong_authorization|拒絕|FAIL|FAIL|PASS|PASS|
|F2|test_revision.py|Access.test_wrong_deletion|拒絕|ERROR，本輪 FAIL|ERROR，本輪 FAIL|PASS|PASS|
|F2|test_revision.py|Access.test_retained|等價|ERROR|ERROR|PASS|PASS|
|I3|test_revision.py|Access.test_citation|合法|FAIL|FAIL|PASS|PASS|
|I3|test_revision.py|Access.test_collection|拒絕|FAIL|FAIL|PASS|PASS|
|F7|test_revision.py|Tree.test_run_instead_of_proposal|拒絕|FAIL|FAIL|PASS|PASS|
|F7|test_revision.py|Tree.test_wrong_proposal|拒絕|FAIL|FAIL|PASS|PASS|
|F7|test_revision.py|Tree.test_wrong_pending|拒絕|FAIL|FAIL|PASS|PASS|
|F7|test_revision.py|Tree.test_duplicate_alias|拒絕|FAIL|FAIL|PASS|PASS|
|F7|test_revision.py|Tree.test_dispute_object|合法|FAIL|FAIL|PASS|PASS|
|F7|test_revision.py|Tree.test_input_object|合法|FAIL|FAIL|PASS|PASS|
|F7|test_revision.py|Tree.test_deadline_object|合法|FAIL|FAIL|PASS|PASS|
|F7|test_revision.py|Tree.test_conflict_object|合法|FAIL|FAIL|PASS|PASS|
|F7|test_revision.py|Tree.test_object_version|合法|FAIL|FAIL|PASS|PASS|
|F7|test_revision.py|Tree.test_origin|合法|FAIL|FAIL|PASS|PASS|
|F7|test_revision.py|Tree.test_binding|合法|FAIL|FAIL|PASS|PASS|
|F7|test_revision.py|Tree.test_notice|合法|ERROR|ERROR|PASS|PASS|
|F7|test_revision.py|Tree.test_pending_details|對照|ERROR|ERROR|PASS|PASS|
|F7|test_revision.py|Tree.test_invented_reason|拒絕|FAIL|FAIL|PASS|PASS|
|F7|test_revision.py|Tree.test_invented_deadline|拒絕|FAIL|FAIL|PASS|PASS|
|F7|test_revision.py|Tree.test_heartbeat|對照|ok|ok|PASS|PASS|
|F7|test_revision.py|Tree.test_groups|對照|ok|ok|PASS|PASS|
|F7|test_revision.py|Tree.test_away|對照|ok|ok|PASS|PASS|
|F9|test_revision.py|Validation.test_manifest_path|拒絕|ERROR|ERROR|PASS|PASS|
|F9|test_revision.py|Validation.test_access_path|拒絕|ERROR|ERROR|PASS|PASS|
|F8|test_revision.py|Validation.test_extra_source|拒絕|FAIL|FAIL|PASS|PASS|
|F8|test_revision.py|Validation.test_missing_source|拒絕|FAIL|FAIL|PASS|PASS|
|F7|test_revision.py|Tree.test_pending_version|拒絕|ERROR|ERROR|PASS|PASS|
|F7|test_revision.py|Tree.test_binding_separates|合法|ERROR|ERROR|PASS|PASS|
|F2|test_revision.py|Access.test_wrong_item|拒絕|ERROR|ERROR|PASS|PASS|
|F2|test_revision.py|Access.test_wrong_preview|拒絕|ERROR|ERROR|PASS|PASS|
|F6|test_revision.py|Coverage.test_combined_fault|合法|FAIL|FAIL|PASS|PASS|
|F4|test_revision.py|Project.test_other_manifest|合法|ERROR|ERROR|PASS|PASS|
|F4|test_revision.py|Project.test_reading|合法|ERROR|ERROR|PASS|PASS|

## 普查


### 完整來源

|檔案|總數|語義拒絕|結論改變|允許|存活|未具名例外|
|---|---:|---:|---:|---:|---:|---:|
|access.json|165|165|0|0|0|0|
|coverage.json|1219|1219|0|0|0|0|
|dispatch.json|22|22|0|0|0|0|
|legacy/a/analyse.R|2|2|0|0|0|0|
|legacy/b/analyse.R|2|2|0|0|0|0|
|legacy/c/analyse.R|2|2|0|0|0|0|
|legacy/gone.R|4|4|0|0|0|0|
|legacy/input.csv|2|2|0|0|0|0|
|legacy/keys.csv|1|1|0|0|0|0|
|legacy/manifest.json|78|78|0|0|0|0|
|legacy/old.R|2|2|0|0|0|0|
|legacy/old.csv|9|9|0|0|0|0|
|models/absorbed/audit.json|18|18|0|0|0|0|
|models/absorbed/keys.csv|1|1|0|0|0|0|
|models/absorbed/levers.json|37|37|0|0|0|0|
|models/absorbed/manifest.json|108|108|0|0|0|0|
|models/absorbed/model.json|85|85|0|0|0|0|
|models/absorbed/old.csv|15|15|0|0|0|0|
|models/absorbed/panel.csv|13|13|0|0|0|0|
|models/absorbed/products.csv|3|3|0|0|0|0|
|models/absorbed/records.csv|6|6|0|0|0|0|
|models/absorbed/study.lineage.json|80|80|0|0|0|0|
|models/ambiguous/audit.json|18|18|0|0|0|0|
|models/ambiguous/keys.csv|1|1|0|0|0|0|
|models/ambiguous/levers.json|37|37|0|0|0|0|
|models/ambiguous/manifest.json|108|108|0|0|0|0|
|models/ambiguous/model.json|85|85|0|0|0|0|
|models/ambiguous/old.csv|20|20|0|0|0|0|
|models/ambiguous/panel.csv|13|13|0|0|0|0|
|models/ambiguous/products.csv|3|3|0|0|0|0|
|models/ambiguous/records.csv|6|6|0|0|0|0|
|models/ambiguous/study.lineage.json|80|80|0|0|0|0|
|models/base/audit.json|18|18|0|0|0|0|
|models/base/keys.csv|1|1|0|0|0|0|
|models/base/levers.json|37|37|0|0|0|0|
|models/base/manifest.json|108|108|0|0|0|0|
|models/base/model.json|85|85|0|0|0|0|
|models/base/old.csv|20|20|0|0|0|0|
|models/base/panel.csv|13|13|0|0|0|0|
|models/base/products.csv|3|3|0|0|0|0|
|models/base/records.csv|6|6|0|0|0|0|
|models/base/study.lineage.json|80|80|0|0|0|0|
|models/broken_map/audit.json|18|18|0|0|0|0|
|models/broken_map/keys.csv|1|1|0|0|0|0|
|models/broken_map/levers.json|37|37|0|0|0|0|
|models/broken_map/manifest.json|108|108|0|0|0|0|
|models/broken_map/model.json|85|85|0|0|0|0|
|models/broken_map/old.csv|20|20|0|0|0|0|
|models/broken_map/panel.csv|13|13|0|0|0|0|
|models/broken_map/products.csv|3|3|0|0|0|0|
|models/broken_map/records.csv|6|6|0|0|0|0|
|models/broken_map/study.lineage.json|80|80|0|0|0|0|
|models/inflated/audit.json|18|18|0|0|0|0|
|models/inflated/keys.csv|1|1|0|0|0|0|
|models/inflated/levers.json|37|37|0|0|0|0|
|models/inflated/manifest.json|108|108|0|0|0|0|
|models/inflated/model.json|85|85|0|0|0|0|
|models/inflated/old.csv|20|20|0|0|0|0|
|models/inflated/panel.csv|13|13|0|0|0|0|
|models/inflated/products.csv|3|3|0|0|0|0|
|models/inflated/records.csv|6|6|0|0|0|0|
|models/inflated/study.lineage.json|80|80|0|0|0|0|
|models/inflated_legacy/audit.json|18|18|0|0|0|0|
|models/inflated_legacy/keys.csv|1|1|0|0|0|0|
|models/inflated_legacy/levers.json|37|37|0|0|0|0|
|models/inflated_legacy/manifest.json|94|94|0|0|0|0|
|models/inflated_legacy/model.json|85|85|0|0|0|0|
|models/inflated_legacy/old.csv|20|20|0|0|0|0|
|models/inflated_legacy/panel.csv|13|13|0|0|0|0|
|models/inflated_legacy/products.csv|3|3|0|0|0|0|
|models/inflated_legacy/records.csv|6|6|0|0|0|0|
|models/inflated_legacy/study.lineage.json|80|80|0|0|0|0|
|models/legacy/audit.json|18|18|0|0|0|0|
|models/legacy/keys.csv|1|1|0|0|0|0|
|models/legacy/levers.json|37|37|0|0|0|0|
|models/legacy/manifest.json|94|94|0|0|0|0|
|models/legacy/model.json|85|85|0|0|0|0|
|models/legacy/old.csv|20|20|0|0|0|0|
|models/legacy/panel.csv|13|13|0|0|0|0|
|models/legacy/products.csv|3|3|0|0|0|0|
|models/legacy/records.csv|6|6|0|0|0|0|
|models/legacy/study.lineage.json|80|80|0|0|0|0|
|models/mismatch/audit.json|18|18|0|0|0|0|
|models/mismatch/keys.csv|1|1|0|0|0|0|
|models/mismatch/levers.json|37|37|0|0|0|0|
|models/mismatch/manifest.json|108|108|0|0|0|0|
|models/mismatch/model.json|85|85|0|0|0|0|
|models/mismatch/old.csv|20|20|0|0|0|0|
|models/mismatch/panel.csv|13|13|0|0|0|0|
|models/mismatch/products.csv|3|3|0|0|0|0|
|models/mismatch/records.csv|6|6|0|0|0|0|
|models/mismatch/study.lineage.json|80|80|0|0|0|0|
|models/paths/audit.json|18|18|0|0|0|0|
|models/paths/keys.csv|1|1|0|0|0|0|
|models/paths/levers.json|37|37|0|0|0|0|
|models/paths/manifest.json|111|111|0|0|0|0|
|models/paths/model.json|85|85|0|0|0|0|
|models/paths/old.csv|20|20|0|0|0|0|
|models/paths/panel.csv|13|13|0|0|0|0|
|models/paths/products.csv|3|3|0|0|0|0|
|models/paths/records.csv|6|6|0|0|0|0|
|models/paths/study.lineage.json|80|80|0|0|0|0|
|models/rank_drop/audit.json|18|18|0|0|0|0|
|models/rank_drop/keys.csv|1|1|0|0|0|0|
|models/rank_drop/levers.json|37|37|0|0|0|0|
|models/rank_drop/manifest.json|108|108|0|0|0|0|
|models/rank_drop/model.json|91|91|0|0|0|0|
|models/rank_drop/old.csv|20|20|0|0|0|0|
|models/rank_drop/panel.csv|13|13|0|0|0|0|
|models/rank_drop/products.csv|3|3|0|0|0|0|
|models/rank_drop/records.csv|6|6|0|0|0|0|
|models/rank_drop/study.lineage.json|81|81|0|0|0|0|
|models/script_failed/audit.json|18|18|0|0|0|0|
|models/script_failed/keys.csv|1|1|0|0|0|0|
|models/script_failed/levers.json|37|37|0|0|0|0|
|models/script_failed/manifest.json|108|108|0|0|0|0|
|models/script_failed/model.json|85|85|0|0|0|0|
|models/script_failed/old.csv|20|20|0|0|0|0|
|models/script_failed/panel.csv|13|13|0|0|0|0|
|models/script_failed/products.csv|3|3|0|0|0|0|
|models/script_failed/records.csv|6|6|0|0|0|0|
|models/script_failed/study.lineage.json|80|80|0|0|0|0|
|models/square/audit.json|18|18|0|0|0|0|
|models/square/keys.csv|1|1|0|0|0|0|
|models/square/levers.json|37|37|0|0|0|0|
|models/square/manifest.json|108|108|0|0|0|0|
|models/square/model.json|91|91|0|0|0|0|
|models/square/old.csv|20|20|0|0|0|0|
|models/square/panel.csv|13|13|0|0|0|0|
|models/square/products.csv|3|3|0|0|0|0|
|models/square/records.csv|6|6|0|0|0|0|
|models/square/study.lineage.json|81|81|0|0|0|0|
|models/swapped/audit.json|18|18|0|0|0|0|
|models/swapped/keys.csv|1|1|0|0|0|0|
|models/swapped/levers.json|37|37|0|0|0|0|
|models/swapped/manifest.json|108|108|0|0|0|0|
|models/swapped/model.json|85|85|0|0|0|0|
|models/swapped/old.csv|20|20|0|0|0|0|
|models/swapped/panel.csv|13|13|0|0|0|0|
|models/swapped/products.csv|3|3|0|0|0|0|
|models/swapped/records.csv|6|6|0|0|0|0|
|models/swapped/study.lineage.json|80|80|0|0|0|0|
|models/weighted/audit.json|18|18|0|0|0|0|
|models/weighted/keys.csv|1|1|0|0|0|0|
|models/weighted/levers.json|37|37|0|0|0|0|
|models/weighted/manifest.json|108|108|0|0|0|0|
|models/weighted/model.json|85|85|0|0|0|0|
|models/weighted/old.csv|20|20|0|0|0|0|
|models/weighted/panel.csv|13|13|0|0|0|0|
|models/weighted/products.csv|3|3|0|0|0|0|
|models/weighted/records.csv|6|6|0|0|0|0|
|models/weighted/study.lineage.json|80|80|0|0|0|0|
|operations.json|107|107|0|0|0|0|
|project/a/analyse.R|2|2|0|0|0|0|
|project/a/old.csv|20|20|0|0|0|0|
|project/b/analyse.R|4|4|0|0|0|0|
|project/b/old.csv|20|20|0|0|0|0|
|project/new.R|2|2|0|0|0|0|
|project/raw.dta|2|2|0|0|0|0|
|project/scan.pbm|7|7|0|0|0|0|
|project/secrets/marker.txt|1|1|0|0|0|0|
|project/table.tex|10|8|2|0|0|0|
|sources/argument.round.json|10|10|0|0|0|0|
|sources/argument.round_events.jsonl|3|3|0|0|0|0|
|sources/authorization-use.json|21|21|0|0|0|0|
|sources/conflict.notification.json|16|16|0|0|0|0|
|sources/deadline.notification.json|16|16|0|0|0|0|
|sources/decided.round.json|10|10|0|0|0|0|
|sources/decided.round_events.jsonl|3|3|0|0|0|0|
|sources/decided.ruling.json|6|6|0|0|0|0|
|sources/feed.csv|2|2|0|0|0|0|
|sources/june.batch.json|22|22|0|0|0|0|
|sources/june.captures.jsonl|10|10|0|0|0|0|
|sources/june.coverage.json|6|6|0|0|0|0|
|sources/log.jsonl|64|64|0|0|0|0|
|sources/may.batch.json|18|18|0|0|0|0|
|sources/may.captures.jsonl|10|10|0|0|0|0|
|sources/may.coverage.json|6|6|0|0|0|0|
|sources/pending.json|35|35|0|0|0|0|
|sources/plan.json|4|4|0|0|0|0|
|sources/question.json|4|4|0|0|0|0|
|sources/sealed.round.json|10|10|0|0|0|0|
|sources/source.json|4|4|0|0|0|0|
|story.json|261|261|0|0|0|0|
|tables.json|95|95|0|0|0|0|
|合計|7497|7495|2|0|0|0|

### 停用前提後的劇本

|檔案|總數|語義拒絕|結論改變|允許|存活|未具名例外|
|---|---:|---:|---:|---:|---:|---:|
|operations.json|107|61|31|15|0|0|
|dispatch.json|22|16|4|2|0|0|
|story.json|261|158|79|24|0|0|
|tables.json|96|27|59|10|0|0|
|access.json|165|100|36|29|0|0|
|coverage.json|1363|415|893|55|0|0|
|無前提合計|2014|777|1102|135|0|0|

另核對 426 個摘要變異、30 個獨立進程及 706 個答案變異。摘要變異不列入語義拒絕。

### I3 未影響結論的全部變異

下列為具體變異不影響本次結果的理由。任何一項不再符合或出現新項目，test_without_premises 均會失敗。

|檔案及欄位|理由|
|---|---|
|access.json.files.1.content|未刪路徑改字後仍無新增的同內容檔案。|
|access.json.files.10.content|未刪路徑改字後仍無新增的同內容檔案。|
|access.json.files.10.mixed|只有單一來源，無混合來源的分類。|
|access.json.files.11.mixed|只有單一來源，無混合來源的分類。|
|access.json.files.2.mixed|只有單一來源，無混合來源的分類。|
|access.json.files.3.mixed|只有單一來源，無混合來源的分類。|
|access.json.files.4.mixed|只有單一來源，無混合來源的分類。|
|access.json.files.5.mixed|只有單一來源，無混合來源的分類。|
|access.json.files.6.mixed|只有單一來源，無混合來源的分類。|
|access.json.files.7.content|未刪路徑改字後仍無新增的同內容檔案。|
|access.json.files.7.mixed|只有單一來源，無混合來源的分類。|
|access.json.files.8.content|未刪路徑改字後仍無新增的同內容檔案。|
|access.json.files.8.mixed|只有單一來源，無混合來源的分類。|
|access.json.files.9.content|未刪路徑改字後仍無新增的同內容檔案。|
|access.json.log.0.basis|說明文字不改變授權主體或效力。|
|access.json.log.0.keep_derived|到期時只列受影響路徑，續期後該來源不在刪除集合。|
|access.json.log.0.keep_original|到期時只列受影響路徑，續期後該來源不在刪除集合。|
|access.json.log.1.keep_citation|這一筆已由 restore 結清。|
|access.json.log.1.keep_derived|這一筆已由 restore 結清。|
|access.json.log.1.keep_original|這一筆已由 restore 結清。|
|access.json.log.1.reason|說明文字不改變授權主體或效力。|
|access.json.log.2.reason|說明文字不改變授權主體或效力。|
|access.json.log.3.settles|改為結清另一筆同批次同政策的撤權，仍餘一筆。|
|access.json.log.4.basis|說明文字不改變授權主體或效力。|
|access.json.log.4.expires_at|續期權限在觀測截止時仍有效。|
|access.json.log.4.keep_citation|續期權限在觀測截止時仍有效。|
|access.json.log.4.keep_derived|續期權限在觀測截止時仍有效。|
|access.json.log.4.keep_original|續期權限在觀測截止時仍有效。|
|access.json.replacements.visible|替換內容仍異於原件。|
|coverage.json.cases.all.observations.0.estimate|正值加一不跨零，且未提高所有並列最小值。|
|coverage.json.cases.all.observations.1.estimate|正值加一不跨零，且未提高所有並列最小值。|
|coverage.json.cases.all.observations.1.run|非基準觀測改名後仍唯一，配對依據是槓桿值。|
|coverage.json.cases.all.observations.2.estimate|正值加一不跨零，且未提高所有並列最小值。|
|coverage.json.cases.all.observations.2.run|非基準觀測改名後仍唯一，配對依據是槓桿值。|
|coverage.json.cases.all.observations.3.estimate|正值加一不跨零，且未提高所有並列最小值。|
|coverage.json.cases.all.observations.3.run|非基準觀測改名後仍唯一，配對依據是槓桿值。|
|coverage.json.cases.conflict.observations.0.estimate|正值加一不跨零，且未提高所有並列最小值。|
|coverage.json.cases.conflict.observations.1.estimate|改值後同一設定仍有兩個不同結果。|
|coverage.json.cases.conflict.observations.1.run|非基準觀測改名後仍唯一，配對依據是槓桿值。|
|coverage.json.cases.conflict.observations.2.estimate|改值後同一設定仍有兩個不同結果。|
|coverage.json.cases.conflict.observations.2.run|非基準觀測改名後仍唯一，配對依據是槓桿值。|
|coverage.json.cases.conflict.observations.3.estimate|正值加一不跨零，且未提高所有並列最小值。|
|coverage.json.cases.conflict.observations.3.run|非基準觀測改名後仍唯一，配對依據是槓桿值。|
|coverage.json.cases.conflict.observations.4.estimate|正值加一不跨零，且未提高所有並列最小值。|
|coverage.json.cases.conflict.observations.4.run|非基準觀測改名後仍唯一，配對依據是槓桿值。|
|coverage.json.cases.constrained.observations.0.estimate|正值加一不跨零，且未提高所有並列最小值。|
|coverage.json.cases.constrained.observations.1.estimate|正值加一不跨零，且未提高所有並列最小值。|
|coverage.json.cases.constrained.observations.1.run|非基準觀測改名後仍唯一，配對依據是槓桿值。|
|coverage.json.cases.constrained.observations.2.estimate|正值加一不跨零，且未提高所有並列最小值。|
|coverage.json.cases.constrained.observations.2.run|非基準觀測改名後仍唯一，配對依據是槓桿值。|
|coverage.json.cases.ends.observations.0.estimate|正值加一不跨零，且未提高所有並列最小值。|
|coverage.json.cases.ends.observations.1.estimate|正值加一不跨零，且未提高所有並列最小值。|
|coverage.json.cases.ends.observations.1.run|非基準觀測改名後仍唯一，配對依據是槓桿值。|
|coverage.json.cases.middle.observations.0.estimate|正值加一不跨零，且未提高所有並列最小值。|
|coverage.json.cases.middle.observations.1.run|非基準觀測改名後仍唯一，配對依據是槓桿值。|
|coverage.json.cases.middle.observations.2.estimate|正值加一不跨零，且未提高所有並列最小值。|
|coverage.json.cases.middle.observations.2.run|非基準觀測改名後仍唯一，配對依據是槓桿值。|
|coverage.json.cases.middle.observations.3.estimate|正值加一不跨零，且未提高所有並列最小值。|
|coverage.json.cases.middle.observations.3.run|非基準觀測改名後仍唯一，配對依據是槓桿值。|
|coverage.json.cases.missing.observations.0.estimate|正值加一不跨零，且未提高所有並列最小值。|
|coverage.json.cases.missing.observations.1.estimate|正值加一不跨零，且未提高所有並列最小值。|
|coverage.json.cases.missing.observations.1.run|非基準觀測改名後仍唯一，配對依據是槓桿值。|
|coverage.json.cases.missing.observations.2.estimate|正值加一不跨零，且未提高所有並列最小值。|
|coverage.json.cases.missing.observations.2.run|非基準觀測改名後仍唯一，配對依據是槓桿值。|
|coverage.json.cases.neutral.observations.1.run|非基準觀測改名後仍唯一，配對依據是槓桿值。|
|coverage.json.cases.neutral.observations.2.run|非基準觀測改名後仍唯一，配對依據是槓桿值。|
|coverage.json.cases.neutral.observations.3.run|非基準觀測改名後仍唯一，配對依據是槓桿值。|
|coverage.json.cases.period.observations.0.estimate|正值加一不跨零，且未提高所有並列最小值。|
|coverage.json.cases.period.observations.1.estimate|該觀測的時期仍然不符，未納入統計。|
|coverage.json.cases.period.observations.1.period|該觀測的時期仍然不符，未納入統計。|
|coverage.json.cases.period.observations.1.period.0|該觀測的時期仍然不符，未納入統計。|
|coverage.json.cases.period.observations.1.period.1|該觀測的時期仍然不符，未納入統計。|
|coverage.json.cases.period.observations.1.run|非基準觀測改名後仍唯一，配對依據是槓桿值。|
|coverage.json.cases.period.observations.1.se|該觀測的時期仍然不符，未納入統計。|
|coverage.json.cases.period.observations.2.estimate|正值加一不跨零，且未提高所有並列最小值。|
|coverage.json.cases.period.observations.2.run|非基準觀測改名後仍唯一，配對依據是槓桿值。|
|coverage.json.cases.period.observations.3.estimate|正值加一不跨零，且未提高所有並列最小值。|
|coverage.json.cases.period.observations.3.run|非基準觀測改名後仍唯一，配對依據是槓桿值。|
|coverage.json.cases.zero.observations.0.estimate|正值加一不跨零，且未提高所有並列最小值。|
|coverage.json.cases.zero.observations.1.run|非基準觀測改名後仍唯一，配對依據是槓桿值。|
|coverage.json.cases.zero.observations.2.estimate|正值加一不跨零，且未提高所有並列最小值。|
|coverage.json.cases.zero.observations.2.run|非基準觀測改名後仍唯一，配對依據是槓桿值。|
|coverage.json.cases.zero.observations.3.estimate|正值加一不跨零，且未提高所有並列最小值。|
|coverage.json.cases.zero.observations.3.run|非基準觀測改名後仍唯一，配對依據是槓桿值。|
|dispatch.json.notices.2.same_step|改成異步驟後仍引用舊預覽。|
|dispatch.json.request.amount|增加用量後仍超額。|
|operations.json.absorbed.scale|被吸收項沒有標準誤可放大。|
|operations.json.absorbed.variation|先以錯誤、不可重現或吸收終止，未執行變化分解。|
|operations.json.broken_map.record.0.1|替換目的仍屬另一單位，錯鍵仍為 r1。|
|operations.json.broken_map.sample|映射、權重或腳本狀態優先於樣本比較。|
|operations.json.broken_map.variation|先以錯誤、不可重現或吸收終止，未執行變化分解。|
|operations.json.inflated.variation|先以錯誤、不可重現或吸收終止，未執行變化分解。|
|operations.json.inflated_legacy.variation|先以錯誤、不可重現或吸收終止，未執行變化分解。|
|operations.json.mismatch.sample|樣本名改後仍與宣告不同。|
|operations.json.mismatch.variation|先以錯誤、不可重現或吸收終止，未執行變化分解。|
|operations.json.script_failed.sample|映射、權重或腳本狀態優先於樣本比較。|
|operations.json.script_failed.variation|先以錯誤、不可重現或吸收終止，未執行變化分解。|
|operations.json.swapped.sample|映射、權重或腳本狀態優先於樣本比較。|
|operations.json.swapped.variation|先以錯誤、不可重現或吸收終止，未執行變化分解。|
|operations.json.weighted.sample|映射、權重或腳本狀態優先於樣本比較。|
|operations.json.weighted.variation|先以錯誤、不可重現或吸收終止，未執行變化分解。|
|story.json.nodes.10.id|這些識別沒有下游引用，改名不改群組、循環或合併路徑。|
|story.json.nodes.10.parent|新增跨組單親邊不在合併節點的祖先路徑上，也未形成環。|
|story.json.nodes.19.id|這些識別沒有下游引用，改名不改群組、循環或合併路徑。|
|story.json.nodes.20.parent|新增跨組單親邊不在合併節點的祖先路徑上，也未形成環。|
|story.json.nodes.29.id|這些識別沒有下游引用，改名不改群組、循環或合併路徑。|
|story.json.nodes.3.parent|合併節點由雙親邊取代單親邊。|
|story.json.nodes.30.parent|新增跨組單親邊不在合併節點的祖先路徑上，也未形成環。|
|story.json.nodes.39.id|這些識別沒有下游引用，改名不改群組、循環或合併路徑。|
|story.json.nodes.9.id|這些識別沒有下游引用，改名不改群組、循環或合併路徑。|
|story.json.notifications.1|未能合併的通知只計入來源不明總數。|
|story.json.notifications.2|未能合併的通知只計入來源不明總數。|
|story.json.notifications.3|未能合併的通知只計入來源不明總數。|
|story.json.progress.0.datasets/d2/events.jsonl|較小的游標加一後仍未超過同來源最大值。|
|story.json.progress.1.datasets/d1/events.jsonl|較小的游標加一後仍未超過同來源最大值。|
|story.json.rejections.n2|否決理由改字後仍非空。|
|story.json.rounds|已有裁決的輪次不產生待決。|
|story.json.rounds.0.id|輪次識別由來源檔解析，摘要只核對義務種類。|
|story.json.rounds.0.ruling|未展開時裁決欄不生效。|
|story.json.rounds.1.id|輪次識別由來源檔解析，摘要只核對義務種類。|
|story.json.rounds.1.protected|已展開的輪次由裁決狀態決定待決。|
|story.json.rounds.2.id|輪次識別由來源檔解析，摘要只核對義務種類。|
|story.json.rounds.2.protected|已展開的輪次由裁決狀態決定待決。|
|story.json.rounds.2.ruling|已有裁決的輪次不產生待決。|
|story.json.signals|少一次心跳後仍無實質進展。|
|tables.json.columns.different_period.confirmed|時期仍矛盾，其他條件無法提升狀態。|
|tables.json.columns.different_period.sample_period|時期仍矛盾，其他條件無法提升狀態。|
|tables.json.columns.different_period.sample_period.0|時期仍矛盾，其他條件無法提升狀態。|
|tables.json.columns.different_period.sample_period.1|時期仍矛盾，其他條件無法提升狀態。|
|tables.json.columns.different_period.script|時期仍矛盾，其他條件無法提升狀態。|
|tables.json.columns.different_period.source|時期仍矛盾，其他條件無法提升狀態。|
|tables.json.columns.different_period.spec|時期仍矛盾，其他條件無法提升狀態。|
|tables.json.columns.image.confirmed|仍有腳本缺口、樣本數不符或人工轉錄，僅確認無法復現。|
|tables.json.columns.no_script.confirmed|仍有腳本缺口、樣本數不符或人工轉錄，僅確認無法復現。|
|tables.json.columns.wrong_n.confirmed|仍有腳本缺口、樣本數不符或人工轉錄，僅確認無法復現。|

## 仍待驗證

- 按派工分工，未執行帶正式四類結果的 acceptance_s01、前序探針或 make ci。合成報告只測核對器，不能作為產品驗收證據。
- P04 缺 researcher_input 寫入者，這項用合成 P07 受保護輪次。P07、P08、P11 與刪除流程依合成來源核對。沒有真實研究資料、實際刪除或介面驗收。
- --spec 尚無 P03 派生入口。九組覆蓋用合成觀測，真實派生使用 dedupe 和 definition。

## git status --short

```text
 M ci/checks.py
 M examples/s01-details/README.md
 M examples/s01-details/acceptance/check.py
 M examples/s01-details/acceptance/scope.json
 M examples/s01-details/access.json
 M examples/s01-details/check.py
 M examples/s01-details/contracts.py
 M examples/s01-details/coverage.json
 M examples/s01-details/estimate.py
 M examples/s01-details/expected.json
 M examples/s01-details/generate.py
 M examples/s01-details/inventory.py
 M examples/s01-details/live.py
 M examples/s01-details/model_check.py
 M examples/s01-details/models/absorbed/estimate.py
 M examples/s01-details/models/absorbed/manifest.json
 M examples/s01-details/models/absorbed/model.json
 M examples/s01-details/models/ambiguous/estimate.py
 M examples/s01-details/models/ambiguous/manifest.json
 M examples/s01-details/models/ambiguous/model.json
 M examples/s01-details/models/base/estimate.py
 M examples/s01-details/models/base/manifest.json
 M examples/s01-details/models/base/model.json
 M examples/s01-details/models/broken_map/estimate.py
 M examples/s01-details/models/broken_map/manifest.json
 M examples/s01-details/models/broken_map/model.json
 M examples/s01-details/models/inflated/estimate.py
 M examples/s01-details/models/inflated/manifest.json
 M examples/s01-details/models/inflated/model.json
 M examples/s01-details/models/inflated_legacy/estimate.py
 M examples/s01-details/models/inflated_legacy/manifest.json
 M examples/s01-details/models/inflated_legacy/model.json
 M examples/s01-details/models/legacy/estimate.py
 M examples/s01-details/models/legacy/manifest.json
 M examples/s01-details/models/legacy/model.json
 M examples/s01-details/models/mismatch/estimate.py
 M examples/s01-details/models/mismatch/manifest.json
 M examples/s01-details/models/mismatch/model.json
 M examples/s01-details/models/paths/estimate.py
 M examples/s01-details/models/paths/manifest.json
 M examples/s01-details/models/paths/model.json
 M examples/s01-details/models/rank_drop/estimate.py
 M examples/s01-details/models/rank_drop/manifest.json
 M examples/s01-details/models/rank_drop/model.json
 M examples/s01-details/models/script_failed/estimate.py
 M examples/s01-details/models/script_failed/manifest.json
 M examples/s01-details/models/script_failed/model.json
 M examples/s01-details/models/square/estimate.py
 M examples/s01-details/models/square/manifest.json
 M examples/s01-details/models/square/model.json
 M examples/s01-details/models/swapped/estimate.py
 M examples/s01-details/models/swapped/manifest.json
 M examples/s01-details/models/swapped/model.json
 M examples/s01-details/models/weighted/estimate.py
 M examples/s01-details/models/weighted/manifest.json
 M examples/s01-details/models/weighted/model.json
 M examples/s01-details/premises.py
 M examples/s01-details/scenarios.py
 M examples/s01-details/story.json
 M examples/s01-details/tables.json
 M examples/s01-details/test_acceptance.py
 M examples/s01-details/test_census.py
 M examples/s01-details/test_details.py
?? examples/s01-details/REVISION.md
?? examples/s01-details/acceptance/python.json
?? examples/s01-details/legacy/
?? examples/s01-details/sources/authorization-use.json
?? examples/s01-details/sources/pending.json
?? examples/s01-details/test_revision.py
```
