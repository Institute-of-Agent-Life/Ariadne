"""Synthetic OLS via QR (modified Gram-Schmidt). One fit per frame."""
import csv
import itertools
import math
import sys
from collections import defaultdict


def dot(a, b):
    return math.fsum(x*y for x,y in zip(a,b))


def fit(rows, term, terms, vcov):
    n = len(rows)
    design = [[1.]*n]
    for key in ("app","month"):
        for label in sorted({r[key] for r in rows})[1:]:
            design.append([float(r[key]==label) for r in rows])
    for key in [k for k in terms if k!=term]+[term]:
        design.append([float(r[key]) for r in rows])
    basis = []
    errors = [float(r["y"]) for r in rows]
    for col in design:
        for q in basis:
            p = dot(q,col)
            col = [v-p*u for v,u in zip(col,q)]
        length = math.sqrt(dot(col,col))
        if length<1e-11:
            raise ValueError("singular")
        q = [v/length for v in col]
        basis.append(q)
        slope = dot(q,errors)
        errors = [v-slope*u for v,u in zip(errors,q)]
    df = n-len(design)
    scores = [u*v/length for u,v in zip(q,errors)]
    if vcov=="iid":
        v = dot(errors,errors)/df/length**2
    elif vcov=="hc1":
        v = dot(scores,scores)*n/df
    else:
        sums = defaultdict(float)
        for row,s in zip(rows,scores):
            sums[row["app"]] += s
        g = len(sums)
        v = math.fsum(x*x for x in sums.values())*g/(g-1)*(n-1)/df
        df = g-1
    return slope/length,math.sqrt(v),df,col


term, names, vcov = sys.argv[1:]
print(sys.version.split()[0])
for key, block in itertools.groupby(csv.DictReader(sys.stdin),lambda r:r["fit"]):
    rows = list(block)
    beta,se,df,resid = fit(rows,term,names.split(","),vcov)
    print(key,beta,se,df,*resid)
