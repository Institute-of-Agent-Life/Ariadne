"""Rebuild synthetic inputs and scripts without replacing historical outputs or lineage."""

from collections import Counter
import csv
from decimal import Decimal, ROUND_HALF_UP
import hashlib
import json
import os
from pathlib import Path
import subprocess

ROOT = Path(__file__).resolve().parent
PRODUCTS = ["栖木笔记", "云舟日历", "白昼相册", "星屿邮件", "微墨写作", "洄游地图",
            "清溪阅读", "青芽习惯", "知遇清单", "慢格相机", "千页文档", "橙光记账"]
POSITIVE = [
    "没问我就把内容改了，想要自己选。", "我还没点确认，AI 就替我选好了。",
    "本来想自己写，系统直接填了一段。", "它擅自替我整理了顺序，找不到原来的了。",
    "主动建议有点频繁，每次都要先关掉。", "它直接帮我安排了下一步，其实挺省事。",
]
OTHER = [
    "更新后打开快了一点。", "平时用得不多，界面挺清晰。", "没有我想要的导出格式。",
    "提示内容很容易理解。", "在另一台设备上也可以同步。", "希望可以切换主题。",
    "常用的操作比较顺手。", "第一次用，还在熟悉中。", "我自己决定了要保留的部分。",
    "处理完能看到历史版本。", "希望增加更多设置。", "在地铁里没网也能用。",
]


def fixed(value, digits):
    # Unary + after JS toFixed converts the rounded decimal back to a Number.
    exact = Decimal.from_float(value)
    return float(exact.quantize(Decimal(1).scaleb(-digits), rounding=ROUND_HALF_UP))


def comment(seq, unit, who, text, label, study):
    return dict(comment_id=f"c{seq:05d}", seq=seq, product=unit["product"], month=unit["month"],
                unit=unit["unit"], account=f'{unit["unit"]}/u{who}', text=text, label=int(label),
                label_version=f"{study}/v1", source_batch=f"synthetic-{study}-01")


def t01():
    seed = 169

    def rnd():
        nonlocal seed
        seed = seed * 16807 % 2147483647
        return seed / 2147483647

    units, comments = [], []
    for g in range(60):
        m, p = divmod(g, 12)
        month = f"2025-{m + 3:02d}"
        k = 1 + (p * 5 + m * 3 + int(rnd() * 3)) % 6
        a = fixed(5.8 - .27 * k + (rnd() - .5) * 2.35, 2)
        t = fixed(4.5 + .19 * (a - 4) + (rnd() - .5) * 2, 2)
        n = fixed(16 + 54 * rnd(), 1)
        rnd()  # Weekly usage is not exported, but consumes a draw in the prototype.
        y = fixed(57 - 2.9 * k + 3 * (a - 4.6) + 1.6 * (t - 4.5) +
                  .035 * (n - 43) * (k - 3) + (rnd() - .5) * 10 + (7 if p == 0 else 0), 1)
        unit = dict(unit=f"{p+1:02d}-{month}", product=PRODUCTS[p], month=month, y=y, a=a, n=n)
        units.append(unit)
        count = max(0, (5 - k) * 4 + int(rnd() * 3) + (5 if p == 0 else 0))
        for i in range(12 + count):
            text = POSITIVE[0] if i >= 12 else POSITIVE[i] if i < k else OTHER[i-k]
            who = i + 1 if i < 12 or i % 4 == 0 else 1
            comments.append(comment(len(comments)+1, unit, who, text, i < k or i >= 12, "t01"))
    return units, comments


def v86():
    repairs = ["自动保存覆盖了草稿，我只好重写。", "日期被改了，我得逐条改回来。",
               "导出时漏了两页，只好手动补上。"]
    neutral = ["喜欢新的配色。", "今天第一次用。", "可以按日期查找。", "希望能调字号。", "同步很快。"]
    units, comments = [], []
    for i, (y, a, n, positives) in enumerate([
        (48, 4.2, 32, 3), (56, 4.8, 41, 1), (47, 4.5, 38, 2),
        (53, 3.9, 29, 0), (43, 4.1, 35, 3), (51, 5.1, 42, 2),
    ], 1):
        unit = dict(unit=f"{i:02d}-2025-03", product=PRODUCTS[i-1], month="2025-03", y=y, a=a, n=n)
        units.append(unit)
        texts = [repairs[0], repairs[0], repairs[1]] if i == 1 else repairs[:positives]
        for who, text in enumerate(texts + neutral, 1):
            comments.append(comment(len(comments)+1, unit, who, text, who <= positives, "v86"))
    return units, comments


def write(path, rows):
    with path.open("w", encoding="utf-8", newline="") as stream:
        writer = csv.DictWriter(stream, fieldnames=rows[0].keys(), lineterminator="\n")
        writer.writeheader()
        writer.writerows(rows)


def labels_b(comments):
    labels = []
    for row in comments:
        key = row["comment_id"]
        label = row["label"]
        basis = "合成样例中其余记录沿用定义 a 的标注。"
        if key == "c00001":
            basis = "原句说明自动保存覆盖了草稿，需要重写。"
        elif key == "c00002":
            label, basis = "undetermined", "同文记录缺少独立证据，无法确认是否因覆盖而重写。"
        elif key == "c00003":
            label, basis = 0, "原句只提到改回日期，未提到因覆盖而重写。"
        labels.append(dict(comment_id=key, label_b=label, basis=basis, label_version="v86/b1"))
    return labels


def save_json(path, value):
    path.write_text(json.dumps(value, ensure_ascii=False, indent=2) + "\n", encoding="utf-8")


def levers(study):
    root = ROOT / study
    choices = ({"text": "text", "all": "all", "user": "user"} if study == "t01"
               else {"merge": "text", "keep": "all", "exclude": "exclude"})
    values = {}
    for name, rule in choices.items():
        branch = "base" if name == "text" else name
        graph = json.loads((root / f"{branch}.lineage.json").read_bytes())
        values[name] = dict(argv=rule, rule=graph["rules"][rule])
    controls = [dict(id="dedupe", label="同文处理", kind="enum", position=2, values=values)]
    outputs = ["out/membership.csv", "out/product_month.csv", "out/sample.csv"]
    spec = dict(schema="ariadne.levers/v1", study=study, step="estimate", stage=0,
                preview=dict(append=["--preview"], outputs=outputs), gap_exit=3)
    if study == "t01":
        spec["batch"] = dict(flag="--with-batch", file="data/batch-2025-07.csv",
                             units=[f"{p:02d}-2025-07" for p in range(1, 13)])
        controls.extend([
            dict(id="restore", label="逐条计数的产品月", kind="set", domain="unit",
                 flag="--restore", rule="all"),
            dict(id="restore_record", label="单独恢复的评论", kind="set", domain="record",
                 flag="--restore-record"),
            dict(id="exclude_product", label="整款产品剔除", kind="set", domain="product",
                 flag="--exclude-product"),
        ])
    else:
        controls.append(dict(id="definition", label="被迫补救的定义", kind="option",
                             flag="--definition", default="a", values={
                                 "a": {"label": "被迫补救"},
                                 "b": {"label": "只计因覆盖而重写",
                                       "membership_columns": {"label_state": "label_state"}},
                             }))
    spec["levers"] = controls
    return spec


def update_manifest(path, additions):
    config = json.loads(path.read_bytes())
    entries = {entry["path"]: entry for entry in config["files"]}
    for name, role in additions.items():
        if name not in entries:
            entry = dict(path=name, role=role)
            if role == "input":
                entry["rows"] = {"format": "csv"}
            config["files"].append(entry)
            entries[name] = entry
        digest = hashlib.sha256((path.parent / name).read_bytes()).hexdigest()
        entries[name]["sha256"] = digest
        config["reference"]["file_sha256"][name] = digest
    # The four fields covered by confirmation stay fixed. Check with the local CLI when supplied.
    if "ARIADNE_BIN" in os.environ:
        digest = subprocess.check_output([os.environ["ARIADNE_BIN"], "baseline", "digest",
                                          "-manifest", str(path)], text=True).strip()
        if digest != config["confirmation"]["digest"]:
            raise ValueError(f"Unexpected confirmation change in {path.name}")
    save_json(path, config)


def bounds():
    a = [f"a{i}" for i in range(1, 5)]
    b = [f"b{i}" for i in range(1, 5)]

    def case(name, constraints, counts):
        fields = ("legal", "a_more", "tie", "b_more", "min_pp", "max_pp")
        return dict(id=name, constraints=constraints, expected=dict(zip(fields, counts)))

    return {
        "schema": "ariadne.bounds/v1",
        "synthetic": True,
        "groups": [
            dict(id="a", label="甲", positive=4, denominator=10, unknown=a),
            dict(id="b", label="乙", positive=2, denominator=10, unknown=b),
        ],
        "cases": [
            case("independent", [], (256, 219, 28, 9, -20, 60)),
            case("fixed-a", [dict(kind="fixed", item="a1", value=1)], (128, 120, 7, 1, -10, 60)),
            case("fixed-b", [dict(kind="fixed", item=k, value=1) for k in b[:2]],
                 (64, 42, 15, 7, -20, 40)),
            case("paired", [dict(kind="equal", item=x, other=y) for x, y in zip(a, b)],
                 (16, 16, 0, 0, 20, 20)),
            case("exclusive", [dict(kind="exclusive", item="a1", other="a2")],
                 (192, 156, 27, 9, -20, 50)),
        ],
    }


if __name__ == "__main__":
    for study, build in (("t01", t01), ("v86", v86)):
        root = ROOT / study
        data = root / "data"
        data.mkdir(parents=True, exist_ok=True)
        units, comments = build()
        if study == "t01":
            batch = [r for r in comments if r["month"] == "2025-07"]
            for row in batch:
                row["source_batch"] = "synthetic-t01-2025-07"
            units = [u for u in units if u["month"] != "2025-07"]
            comments = [r for r in comments if r["month"] != "2025-07"]
            extra = "data/batch-2025-07.csv"
            write(root / extra, batch)
            focus = [r for r in comments if r["unit"] == "08-2025-05"]
            text, _ = Counter(r["text"] for r in focus).most_common(1)[0]
            omitted = [r["comment_id"] for r in focus if r["text"] == text][1]
            write(data / "comments_export.csv", [r for r in comments if r["comment_id"] != omitted])
        else:
            extra = "data/labels-b.csv"
            write(root / extra, labels_b(comments))
        write(data / "units.csv", units)
        write(data / "comments.csv", comments)
        save_json(root / "levers.json", levers(study))
        (root / "scripts").mkdir(exist_ok=True)
        updated = {extra: "input", "levers.json": "support"}
        for name in ("pipeline.py", "clean.py"):
            script = root / "scripts" / name
            script.write_bytes((ROOT / "templates" / (name + ".in")).read_bytes())
            updated["scripts/" + name] = "script"
        for path in sorted(root.glob("[a-z]*.manifest.json")):
            update_manifest(path, updated)

    folder = ROOT.parent / "p03-bounds"
    folder.mkdir(exist_ok=True)
    save_json(folder / "t03.json", bounds())
