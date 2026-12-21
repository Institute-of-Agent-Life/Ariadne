"""Token boundaries of the synthetic literature, in Unicode code points."""
import re
from decimal import Decimal

NUMBER = r"([-−＋+]?)((?:[0-9]{1,3}(?:,[0-9]{3})+|[0-9]+)(?:\.[0-9]+)?)(%?)"
TOKEN = re.compile(r"(?<![\w.+＋−-])"+NUMBER+r"(?![\w.%]|,[0-9])")
INTERVAL = re.compile(r"(?:\[(.+?),\s+(.+?)\]|\((.+?),\s+(.+?)\)|(.+?)\s+(?:至|to)\s+(.+?))")


def number(token):
    sign, magnitude, percent = re.fullmatch(NUMBER, token).groups()
    return sign, Decimal(magnitude.replace(",", "")), bool(percent)


def matches(text, stat):
    def compare(token, value):
        a, b, percent = number(token)
        sign, amount, suffix = number(value)
        return ((a, b) == (sign, amount) and percent == (stat["unit"] == "percent")
                and (not suffix or percent))

    try:
        if stat["unit"] not in ("raw","percent"):
            return False
        match = next(m for m in TOKEN.finditer(text) if list(m.span()) == stat["value_span"])
        if not compare(match.group(), stat["value"]):
            return False
        if stat["interval"] is None:
            return stat.get("interval_span") is None
        start, end = stat["interval_span"]
        if not 0 <= start < end <= len(text):
            return False
        pair = INTERVAL.fullmatch(text[start:end])
        values = [v for v in pair.groups() if v is not None]
        return len(stat["interval"]) == 2 and all(map(compare, values, stat["interval"]))
    except (StopIteration, AttributeError, ValueError):
        return False
