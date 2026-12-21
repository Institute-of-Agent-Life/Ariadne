"""Token boundaries of the synthetic literature, in Unicode code points."""
import re
from decimal import Decimal

NUMBER = r"([-−＋+]?)((?:[0-9]{1,3}(?:,[0-9]{3})+|[0-9]+)(?:\.[0-9]+)?)(%?)"
MARK = re.compile(NUMBER)
TOKEN = re.compile(r"(?<![\w.+＋−-])"+NUMBER+r"(?![\w.%+＋−-]|,[0-9])")
INTERVAL = re.compile(r"(?:\[(.+?),\s+(.+?)\]|\((.+?),\s+(.+?)\)|(.+?)\s+(?:至|to)\s+(.+?))")


def number(token):
    sign, magnitude, percent = re.fullmatch(NUMBER, token).groups()
    return sign, Decimal(magnitude.replace(",", "")), bool(percent)


def whole_span(text, span):
    """A quotation must not cut through any numeric token, even an unused one."""
    return (type(span) is list and len(span)==2 and all(type(i) is int for i in span)
            and 0 <= span[0] < span[1] <= len(text)
            and not any(m.start() < i < m.end() for m in MARK.finditer(text) for i in span))


def matches(text, stat, quote_span=None):
    if quote_span is None:
        quote_span = [0,len(text)]
    if not whole_span(text,quote_span):
        return False
    start,end = quote_span

    def offset(span):
        return start+span[0], start+span[1]

    def valid(span):
        return (type(span) is list and len(span)==2 and all(type(i) is int for i in span)
                and 0 <= span[0] < span[1] <= end-start)

    # Match both endpoints against the original line, never just a cropped span.
    tokens = {m.span():m.group() for m in TOKEN.finditer(text)}

    def compare(span, value):
        if span not in tokens:
            return False
        a, b, percent = number(tokens[span])
        sign, amount, suffix = number(value)
        return ((a, b) == (sign, amount) and percent == (stat["unit"] == "percent")
                and (not suffix or percent))

    try:
        if stat["unit"] not in ("raw","percent") or not valid(stat["value_span"]):
            return False
        if not compare(offset(stat["value_span"]), stat["value"]):
            return False
        if stat["interval"] is None:
            return stat.get("interval_span") is None
        if not valid(stat["interval_span"]) or type(stat["interval"]) is not list:
            return False
        pair = INTERVAL.fullmatch(text,*offset(stat["interval_span"]))
        if not pair or len(stat["interval"]) != 2:
            return False
        spans = [pair.span(i) for i in range(1,7) if pair[i] is not None]
        return all(map(compare,spans,stat["interval"]))
    except (KeyError, TypeError, AttributeError, ValueError):
        return False
