"""Token boundaries of the synthetic literature, in Unicode code points."""
import re
from decimal import Decimal

NUMBER = re.compile(r"([-−－＋+]?)((?:[0-9]{1,3}(?:,[0-9]{3})+|[0-9]+)(?:\.[0-9]+)?)([%％]?)")
TOKEN = re.compile(r"[\w.,+＋−－%％-]+")
INTERVAL = re.compile(r"(?:\[(.+?),\s+(.+?)\]|\((.+?),\s+(.+?)\)|(.+?)\s+(?:至|to)\s+(.+?))")


def number(token):
    match = NUMBER.fullmatch(token)
    if not match:
        return None
    sign, magnitude, percent = match.groups()
    return sign, Decimal(magnitude.replace(",", "")), percent


def tokens(text):
    """Index the complete paragraph. Opaque runs also constrain quote boundaries."""
    result = {}
    for match in TOKEN.finditer(text):
        start,end = match.span()
        if text[end-1] in ".,":
            end -= 1
        if start < end:
            result[start,end] = number(text[start:end])
    return result


def whole_span(text, span, marks=None):
    if marks is None:
        marks = tokens(text)
    return (type(span) is list and len(span)==2 and all(type(i) is int for i in span)
            and 0 <= span[0] < span[1] <= len(text)
            and not any(a < i < b for a,b in marks for i in span))


def matches(text, stat, quote_span=None):
    if quote_span is None:
        quote_span = [0,len(text)]
    marks = tokens(text)
    if not whole_span(text,quote_span,marks):
        return False
    start,end = quote_span

    def offset(span):
        return start+span[0], start+span[1]

    def valid(span):
        return (type(span) is list and len(span)==2 and all(type(i) is int for i in span)
                and 0 <= span[0] < span[1] <= end-start)

    def compare(span, value):
        actual, registered = marks.get(span), number(value)
        if actual is None or registered is None:
            return False
        return (actual[:2]==registered[:2] and bool(actual[2])==(stat["unit"]=="percent")
                and (not registered[2] or registered[2]==actual[2]))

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
