# T03 合成样例：未定标签的界限

甲乙各有 10 条记录，其中各有 6 条已判、4 条未定。这里把负面记为 1，非负面记为 0。甲有 4 条已判负面，乙有 2 条。两组的分母始终为 10。运行 `python3 -I examples/p03-bounds/test_bounds.py` 可独立穷举核对五种情境。

`t03.json` 使用 `ariadne.bounds/v1`，`synthetic` 为真。`groups` 按甲、乙排列，各组用 `id` 和 `label` 标识，`positive` 是已判负面数，`denominator` 是固定分母，`unknown` 列出全表唯一的未定键。每个 `cases` 项从同一组原始数据出发，按 `id` 区分，独立应用自己的 `constraints`，多条约束同时生效。

| kind | 约束 |
|---|---|
| `fixed` | `item` 的标签固定为 `value`，取 0 或 1 |
| `equal` | `item` 与 `other` 同标 |
| `exclusive` | `item` 与 `other` 不能同时为 1，允许同时为 0 |

`expected` 保存合法赋值总数 `legal`、甲多 `a_more`、平局 `tie`、乙多 `b_more`，以及甲减乙的最小和最大百分点差 `min_pp`、`max_pp`。互斥示例假设另有证据表明甲组的 a1 和 a2 至多一条为负面，因此有 192 种合法赋值，差值范围为 −20 至 +50 个百分点。

赋值数不是各情况的概率。共享账号本身不能作为同标依据。
