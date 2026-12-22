"""Regenerate the five synthetic CSV inputs. Leave historical references frozen."""

from collections import Counter
import csv
from decimal import Decimal, ROUND_HALF_UP
from pathlib import Path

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
    for g in range(48):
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


if __name__ == "__main__":
    for study, build in (("t01", t01), ("v86", v86)):
        data = ROOT / study / "data"
        data.mkdir(parents=True, exist_ok=True)
        units, comments = build()
        write(data / "units.csv", units)
        write(data / "comments.csv", comments)
        if study == "t01":
            focus = [r for r in comments if r["unit"] == "08-2025-05"]
            text, _ = Counter(r["text"] for r in focus).most_common(1)[0]
            omitted = [r["comment_id"] for r in focus if r["text"] == text][1]
            write(data / "comments_export.csv", [r for r in comments if r["comment_id"] != omitted])
