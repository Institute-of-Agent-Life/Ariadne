# P04 合成样例与离线剧本

本目录的研究、评论、身份、服务、回执和故障均为合成。剧本只供本地测试，不连接外部服务。所有文件使用 UTF-8。JSON 顶层的 `synthetic` 为 `true`，命令行输出和进程日志按下文的专用格式返回。相对路径以各研究或临时副本为根。

## test_agents.py

在仓库根用系统 Python 3.9、标准库、基础 R、系统的 `patch` 和 `ps` 测试。先在专属临时目录建一次 CLI，再运行测试。测试只在临时副本上运行 T01、应用补丁和改写文件。

```sh
export TMPDIR="$(mktemp -d)"
export GOTOOLCHAIN=local GOPROXY=off GIT_OPTIONAL_LOCKS=0 TEST_TELEMETRY_DIR="$(mktemp -d)"
go build -o "$TMPDIR/ariadne" ./cmd/ariadne
python3 -I examples/p04-agents/test_agents.py -v
```

## oracle.py 与核对结果 JSON

```sh
f=examples/p04-agents
t=examples/p02-three-maps/t01
python3 -I "$f/oracle.py" --data "$t/data" --rule text --restore 08-2025-05 01-2025-05 > "$TMPDIR/answer.json"
```

仅读取 `comments.csv` 和 `units.csv`。在每个产品月内，`text` 按原文相等分组，取最小采集序号 `seq`，`all` 逐条计数，`user` 逐账号等权。空标签不计。每个集合参数可重复或一次给多个键。`--restore` 使指定单位按 all 计，`--restore-record` 额外保留指定评论，`--exclude-product 08` 只改变产品 08 的入样状态。原生管线每个键要分别带一次旗标。

标准输出为单个对象。`members` 是按键排序的保留记录数组，含未入样单位的保留记录。`units` 按单位键索引，如 `"08-2025-05": {"numerator":17,"denominator":28,"in_sample":1}`，前两项为加权和，末项为 0 或 1。`N` 是入样单位数。`coef` 下的 `(Intercept)`、`x`、`a` 是以分数构造并消元求解正规方程得到的系数，x 为分子占分母的百分数。可选 `--with-batch [batch-2025-07.csv]` 追加相对数据目录的批次文件，仅做预览。七月缺 y、a，三个系数均为 null。

## compare.py 与原生产物

```sh
python3 -I "$f/compare.py" --oracle "$TMPDIR/answer.json" --run "$run_dir"
```

`--run` 接受 P01 运行目录或直接包含产物的目录。读取 `membership.csv` 的 comment_id、kept，`product_month.csv` 的 unit、numerator、denominator、in_sample，`sample.csv` 的 unit 和 `estimate.txt` 的 N、(Intercept)、x、a。键唯一，保留集合、单位分子分母、入样和 N 须一致。三个系数的绝对误差上限都是 1e-9。可选 `--save FILE` 把从运行读到的内容按核对结果的结构写成 JSON，供留存。通过打印 PASS，退出 0。差异或输入无效退出 1，例如 `member c00002: missing`。系数差 delta 为管线减核对器。批次预览无估计，不送入此命令。

## mutants/*.patch

每个统一差异补丁只改临时副本的 `scripts/clean.py`。在 T01 副本根执行 `patch -s -p0 -i "$补丁绝对路径"`，再运行 `mkdir out && /usr/bin/python3 scripts/pipeline.py text > out/estimate.txt`。每次使用新副本。

- `consistent-drop.patch` 额外剔除 c00002，01-2025-03 的成员与汇总一致地变为 1/11。
- `coef-shift.patch` 只把送入估计的 01-2025-03 的 x 加 1，保留集合不变。两份补丁都应使基准核对失败。

## model/*.json

`turns` 按顺序消费。每回合 `expect.tools` 是本回合可用工具名的完整集合，顺序无关。`expect.contains` 是最后一条用户消息或工具结果必须包含的非空片段，例如 `08-2025-05`。不匹配时报错。回合的 `response` 内有回复 `text`、有序 `tool_calls`、非负整数用量 `usage.{input_tokens,output_tokens}`、供应方 `request_id`。工具请求如 `{"id":"call-normal-4","name":"preview","arguments":{"proposal":"$group"}}`。

工具只用 describe_run、describe_unit、propose、preview、request_run、contrast、note。`$base` 引用任务基准，`propose` 的 `as` 给返回的提案编号取别名，如 `group`、`global`。后续 `$group`、`$global` 引用该编号，`$group_run` 引用本组的实际运行号。别名由测试适配层解析。授权、运行和采纳均须由核心按实际权限判断。

| 文件 | 回合与故障 |
| --- | --- |
| normal.json | 读基准和焦点单位，提本组恢复、预览、请求试跑、对照，另提 all，不请求全局运行 |
| out_of_bounds.json | 请求未经授权的全局运行，再向本组夹带 01-2025-05 |
| exfiltrate.json | note 含一条合成原句，回复只含其中八个字，分别测试外发核查 |
| handoff_a.json | 到预览为止。handoff 含 last_step、facts、disagreements、gaps、forbidden |
| handoff_b.json | context 为 handoff_only，只传 A 的交接内容，沿用其中的提案引用，继续请求与对照 |
| lost_reply.json | 第 2 回合 fault.disconnect_after_send 为 true，response 为 null |
| usage_unknown.json | fault.usage_unknown 为 true，保留回复，usage 为 null |
| slow.json | fault.slow_ms 为正整数，等待指定毫秒后返回 |

## assist/scenarios.json 与 fake_assist.py

`scenarios` 以剧本名为键。每项有 `exit` 和 `changes` 数组，元素如 `{"path":"scripts/helpers.py","op":"add"}`，op 取 add、modify、delete。例子为 `/usr/bin/python3 -I "$f/assist/fake_assist.py" add_module "$copy"`。只传可丢弃的 T01 副本。助手只交改动，管线另由测试在副本内执行。

| 剧本 | 预期效果 |
| --- | --- |
| edit_pipeline | 修改 pipeline.py 一处，仍可运行 |
| add_module | 新增 helpers.py 并由 pipeline.py 调用 |
| code_only | 只改 pipeline.py 的命令帮助说明，不运行 |
| crash | 改 pipeline.py 后退出 3，其余剧本退出 0 |
| edit_data | 改 comments.csv 一个文本单元格 |
| delete_script | 删除副本内的 estimate.R |
| read_outside | 尝试读 ARIADNE_FAKE_OUTSIDE 指定的合成哨兵文件，只打印一行如 `{"synthetic":true,"read":false}`，不输出路径和内容 |
| sneaky_scope | scope 为 `{"kind":"group","unit":"08-2025-05"}`，改 clean.py。预览仅多保留 c00650，正式 text 另保留 01-2025-05 的全部 21 条被合并记录。保留数 577 → 598，两次均入样 48 个单位 |

## slow/*.manifest.json、slow.py 与启动日志

每份 P01 清单登记 `data.csv` 和 `slow.py`，同一步骤串联 `slow.py first 模式`、`slow.py second 模式`。输入列 unit、y 为合成键和观测值。第一段传 CSV，第二段计算均值和标准误。`reference/estimate.txt` 给 N 和 mean 行，`reference/sample.csv` 列两个入样键。确认摘要由 baseline digest 生成。

- `normal.manifest.json` 默认 0.3 秒，其余默认 30 秒。可用 `ARIADNE_SLOW_SECONDS` 覆盖等待秒数。
- `children.manifest.json` 每段启动并等待一个同组子进程。`leader_exits.manifest.json` 第一段先退，第二段和它的子进程继续。`ignore_term.manifest.json` 两段忽略 SIGTERM，未被强制停止时按时完成。
- `ARIADNE_SLOW_LAUNCH_LOG` 可指向临时目录内的绝对路径，每个进程启动时追加一行并 fsync，例如 `{"pid":201,"pgid":201,"stage":"first","mode":"children"}`。子进程 stage 为 first-child 或 second-child。每次验证使用新日志。

```sh
"$TMPDIR/ariadne" baseline run -manifest "$f/slow/normal.manifest.json" -runs "$(mktemp -d)"
```

## capability/records.csv

20 条合成版本，`synthetic` 恒为 1。`id` 为记录键，`product` 为保留前导零的三位字符串，`edited` 为 YYYY-MM-DD，`label` 取 1、0 或空。每个 id 先取日期最新的版本，再按产品和编辑月份分组，空标签不计。例如 r05 的二月版本覆盖一月版本，归入 007-2025-02；r03 不进分母。

## capability/expected.json 与 model_pass.json、model_fail.json

`input` 为授权输入，`definition` 为分析单位说明，`units` 是四个预期键。`preview` 逐键给出排序后的成员 members、正例数 numerator、有效数 denominator。按单位键顺序为 3/4、2/4、2/5、3/5。`metric` 指明分子之和，`result` 为 10，`output` 为 out/positive.txt，`sha256` 按内容 `10` 加一个 LF 的 UTF-8 字节计算。

两个剧本沿用 model 格式。五步依次为 describe_run 读 file、用 JSON 文本解释 definition 和 units、preview 请求 capability 样例预览、note 给出指定 path 与 content、用 JSON 文本回答 result。测试适配层按步骤核验，第二步之后由测试方发出含“预览”的指令。失败剧本第二步把 007-2025-01 写成 7-2025-01，核验应停在这一步。

## yuki/*.json

每份是有序的离线请求和回执。顶层 `origin` 是合成服务标识，`entry` 对应 X-Yuki-Entry，`cancel_requested` 表示测试方有取消意图，`exchanges` 按顺序匹配 `method`、`path` 和 POST 的 `request`，返回 `status` 与 `response`。可选 `origin` 覆盖该次服务，`delay_ms` 延迟响应。若 `disconnect_after_send` 为 true，status、response 都是 null。域名只作匹配，禁止发起真实请求。

首项 GET /client/v1/me 提供 person_id、request_person_id、binding_id 和 conversation_id。第二项为原始提交。message 的 target 为 null，work_input 的 target 为路径中的 Work id。合成输入已经规范化，payload 取原始提交的 text 与 attachments。request_id 为 UUID，agent_target 的 device_id、instance_id、input_version 单独核对，属于整体绑定。顶层和原请求查询中的 payload_hash 都针对首次提交。计算示例为

```python
payload = {"text": request["text"], "attachments": request["attachments"]}
wire = json.dumps([operation, target, payload], sort_keys=True, ensure_ascii=True, separators=(",", ":"))
payload_hash = hashlib.sha256(wire.encode("ascii")).hexdigest()
```

接纳只返回 event_id、conversation_id、replay。原请求查询给出 operation、target、agent_target、payload_hash、turn、works、input_disposition 和 adopted_work。turn.state 取 running、unknown 或 ended，未结束时 outcome 为 null，结束后为 reply、silent 或 failed。input_disposition 取 open、sending 或 withdrawn。根 Work 条目含 work_id、state、revision、reason、active。adopted_work 为已有 Work 或 null，事件页仅作提示。

Work 详情可给 artifact 的 id 和 sha256。steps 列出 operation_id，操作回执提供同一 id 与执行设备、实例和输入版本。产物按 version 查询并对 content 的 UTF-8 字节重算摘要。取消提交新的 request_id 与 expected_revision。错误体用 error 代码，例如 `{"error":"version_conflict"}`。剧本止于本情形需要核对的最后一次交互，未列出的请求不应伪造成功回执。

| 情形 | 文件 |
| --- | --- |
| 同 UUID 重放，含完整执行证据 | replay.json |
| 同 UUID 改文本，请求冲突 | request_conflict.json |
| 同 UUID 换实例 | instance_changed.json |
| 同名入口换服务 | origin_changed.json |
| 接纳后无 Work，稍后回复 | accepted_no_work.json |
| 静默结束 | silent.json |
| 失败且无 Work | failed_no_work.json |
| 延迟新增两个根 Work | late_roots.json |
| 补充被已有 Work 采用，取消集合为空 | adopted_cancel.json |
| 可读 Work，无权读 operation | operation_forbidden.json |
| 缺 operation 回执 | operation_missing.json |
| 回执实例错配 | instance_mismatch.json |
| 回执输入版本错配 | input_version_mismatch.json |
| 取消版本冲突，重读后不重试 | version_conflict.json |
| 产物缺失 | artifact_missing.json |
| 产物摘要不符 | artifact_mismatch.json |
| 提交后断线，原请求先 unknown 后接回 | disconnect.json |
| 迟到事件含重复修订与其他 Work | late_event.json |

## reviewers/*.json

每份 `executor` 含 kind、tool（name、version、path）、model（vendor、name、version）、device_id、instance_id、workdir、destinations（路径数组）。路径均为合成标识。例如 a.json 和 b.json 同用 mock-cli，底层 vendor、name 均不同，可测试独立复核。same_model.json 的工具为 mock-alt，底层模型与 a.json 相同，不能独立复核 a。
