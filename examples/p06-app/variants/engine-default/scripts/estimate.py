"""Synthetic T04 OLS. Residualize x against controls and both sets of indicators."""
import csv
import math
import sys
from collections import defaultdict

CLUSTER_CORRECTION = False


def dot(a, b):
    return math.fsum(x*y for x, y in zip(a, b))


def fit(rows, vcov=None):
    n = len(rows)
    controls = [[1.] * n]
    for key in ("app", "month"):
        for value in sorted({r[key] for r in rows})[1:]:
            controls.append([float(r[key] == value) for r in rows])
    if "lag_active" in rows[0]:
        controls.append([float(r["lag_active"]) for r in rows])
    controls.append([float(r["x"]) for r in rows])
    residual = [float(r["y"]) for r in rows]
    basis = []
    for column in controls:
        for q in basis:
            projection = dot(column, q)
            column = [v - projection*u for v, u in zip(column, q)]
        norm = math.sqrt(dot(column, column))
        if norm < 1e-11:
            raise ValueError("aliased regressor")
        q = [v/norm for v in column]
        basis.append(q)
        slope = dot(q, residual)
        residual = [v - slope*u for v, u in zip(residual, q)]
    beta = slope/norm
    if not vcov:
        return beta
    df = n-len(basis)
    scores = [v*u/norm for v, u in zip(residual, q)]
    if vcov == "iid":
        variance = dot(residual, residual)/df/norm**2
    elif vcov == "hc1":
        variance = dot(scores, scores)*n/df
    else:
        groups = defaultdict(float)
        for r, score in zip(rows, scores):
            groups[r["app"]] += score
        g = len(groups)
        factor = (g/(g-1)) * ((n-1)/df) if CLUSTER_CORRECTION else 1
        variance = sum(v*v for v in groups.values())*factor
        df = g-1
    return beta, math.sqrt(variance), df


def critical(df):
    # t = sqrt(df) tan(theta); integrate cos(theta) ** (df-1) by recurrence.
    def integral(theta):
        s, c = math.sin(theta), math.cos(theta)
        a, b = theta, s
        for k in range(2, df):
            a, b = b, (s*c**(k-1) + (k-1)*a)/k
        return b if df > 1 else a
    lo, hi = 0, math.pi/2
    goal = .95*integral(hi)
    for _ in range(55):
        mid = (lo+hi)/2
        if integral(mid) < goal:
            lo = mid
        else:
            hi = mid
    return math.sqrt(df)*math.tan(hi)


if __name__ == "__main__":
    data = list(csv.DictReader(sys.stdin))
    beta, se, df = fit(data, sys.argv[1])
    correction = "G/(G-1)*(N-1)/(N-K)" if CLUSTER_CORRECTION else "none"
    print(beta, se, df, critical(df), sys.version.split()[0], correction)
    if sys.argv[2]:
        by_app = defaultdict(list)
        for row in data:
            by_app[row["app"]].append(row)
        for draw in sys.argv[2].split(";"):
            print(fit([row for app in draw.split(",") for row in by_app[app]]))
