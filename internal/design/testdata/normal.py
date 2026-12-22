"""Read pairs of probabilities and print the distance between their normal
quantiles, from the series of the distribution at 420 digits."""
import json
import sys
from decimal import Decimal, getcontext
from statistics import NormalDist

getcontext().prec = 420


def arctan(n):
    term = total = Decimal(1) / n
    k = 1
    while abs(term) > Decimal(10) ** -418:
        term /= -n * n
        k += 2
        total += term / k
    return total


ROOT = (8 * (4 * arctan(5) - arctan(239))).sqrt()
cache = {}


def lower(p):
    """The quantile of p <= 1/2, by Newton's method."""
    if p not in cache:
        z = Decimal(NormalDist().inv_cdf(float(p)))
        for _ in range(8):
            term = total = z
            n = 1
            while abs(term) > Decimal(10) ** -418:
                n += 2
                term = term * z * z / n
                total += term
            density = (-z * z / 2).exp() / ROOT
            z -= (Decimal(1) / 2 + density * total - p) / density
        cache[p] = z
    return cache[p]


def quantile(p):
    return lower(p) if p <= Decimal(1) / 2 else -lower(1 - p)


print(json.dumps([str(+(quantile(Decimal(b)) - quantile(Decimal(a)))) for a, b in json.load(sys.stdin)]))
