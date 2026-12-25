"""Synthetic App analysis. No external data or packages."""
import argparse
import csv
import hashlib
import io
import json
import statistics
import subprocess
import sys
from collections import defaultdict
from pathlib import Path

OUT = Path("out")
MODEL = json.loads(Path("model.json").read_bytes())


def table(name):
    with Path(name).open(encoding="utf8") as f:
        return list(csv.DictReader(f))


def encode(rows):
    s = io.StringIO()
    w = csv.DictWriter(s, rows[0],lineterminator="\n")
    w.writeheader()
    w.writerows(rows)
    return s.getvalue()


def sha(s):
    return hashlib.sha256(s.encode()).hexdigest()


def save(name, data):
    (OUT/name).write_text(json.dumps(data,ensure_ascii=False,allow_nan=False,indent=2)+"\n",encoding="utf8")


def membership(mode):
    counts = defaultdict(lambda:[0,0,0,0])
    groups, members = {}, []
    for row in sorted(table("data/bulletins.csv"), key=lambda r:int(r["seq"])):
        key,unit = row["notice_id"],row["unit"]
        first = groups.setdefault((unit,row["text"]),key)
        keep = mode=="all" or first==key
        positive = int(row["label"])
        c = counts[unit]
        c[0] += positive*keep
        c[1] += keep
        c[2] += positive
        c[3] += 1
        members.append(dict(notice_id=key,unit=unit,kept=int(keep),weight=int(keep),
                            reason_code="kept" if keep else "duplicate_text",
                            reason="合成計入" if keep else "合成同文轉載",in_numerator=positive,
                            group=first,representative=first,rule=mode,rule_version=mode+"/v1",label_version="v1"))
    (OUT/"membership.csv").write_text(encode(members),encoding="utf8")
    return counts


def prepare(args, terms, products):
    counts = membership(args.mode)
    selected = {a for a,p in products.items() if p["in_original"]=="1"}
    if args.products=="reselect":
        selected = set(sorted(products,key=lambda a:(-int(products[a]["score"]),a))[:9])
    panel = table("data/panel.csv")
    units, alternate = {}, {}
    for r in panel:
        key = r["unit"]
        n,d,total,k = counts[key]
        units[key] = dict(unit=key,product=r["app"],month=r["month"],x=100*n/d,
                          numerator=n,denominator=d,status="computable",in_sample=0)
        alternate[key] = total/k
    path = OUT/"product_month.csv"
    path.write_text(encode(list(units.values())))
    x = {u["unit"]:float(u["x"])*MODEL["variables"]["x"]["scale"] for u in table(path)}
    inputs = {}
    for var in ("lag_x","lag_active"):
        info = MODEL["variables"][var]["lag"]
        inputs[var] = {(r["app"],r["month"]):r[info["value"]] for r in table("data/"+info["source"]+".csv")}
    frame = []
    for r in panel:
        a,m,k = r["app"],r["month"],r["unit"]
        if a not in selected:
            continue
        prior = (a, f"2025-{int(m[-2:])-1:02}")
        lag = {v:t.get(prior) for v,t in inputs.items()}
        if any(lag[v] is None for v in terms+MODEL["samples"][args.sample]["require"] if v in lag):
            continue
        row = dict(unit=k,app=a,month=m,y=float(r["y"]),x=x[k],dev3=int(r["dev3"]))
        if "x_dev3" in terms:
            row.update(x_dev3=x[k]*int(r["dev3"]))
        row.update({v:lag[v] for v in lag if v in terms})
        frame.append(row)
        units[k]["in_sample"] = 1
    path.write_text(encode(list(units.values())))
    (OUT/"sample.csv").write_text(encode([dict(unit=r["unit"]) for r in frame]))
    return frame,alternate


def estimates(args, term, terms, frames, level):
    cmd = (["Rscript","--vanilla","scripts/estimate.R"] if args.engine=="r"
           else [sys.executable,"scripts/estimate.py"])
    data = [dict(fit=k,**r) for k,rows in frames.items() for r in rows]
    result = subprocess.check_output(cmd+[term,",".join(terms),args.vcov],input=encode(data),text=True)
    version,*lines = result.splitlines()
    fits, variation = {}, defaultdict(float)
    z = statistics.NormalDist().inv_cdf((1+level)/2)
    for line in lines:
        k,b,s,df,*resid = line.split()
        rows = frames[k]
        b,s = float(b),float(s)
        keys = "\n".join(sorted(r["unit"] for r in rows))
        fits[k] = dict(estimate=b,se=s,ci=[b-z*s,b+z*s],n=len(rows),sample_sha256=sha(keys))
        if k=="base":
            base_df = int(df)
            for r,v in zip(rows,resid):
                variation[r["app"]] += float(v)**2
    return fits,variation,base_df,version.strip()


def run(args):
    OUT.mkdir(exist_ok=True)
    term = json.loads(next(Path(".").glob("[a-z]*.lineage.json")).read_bytes())["coefficient"]["term"]
    terms = MODEL["flags"]["--spec"][args.spec]["terms"]
    products = {p["app"]:p for p in table("data/products.csv")}
    frame,alt = prepare(args,terms,products)
    if args.preview:
        print("preview")
        return
    (OUT/"frame.csv").write_text(encode(frame))
    frames = {"base":frame}
    apps = sorted({r["app"] for r in frame})
    joint, skipped = [], []
    if args.groupcheck:
        definition = MODEL["groupchecks"][args.groupcheck]
        (OUT/"groupcheck").mkdir(exist_ok=True)
        for a in apps:
            if a in definition["loo"]:
                frames["drop"+a] = [r for r in frame if r["app"]!=a]
            frames["clean"+a] = [dict(r,x=alt[r["unit"]]) if r["app"]==a else r for r in frame]
        for i,g in enumerate(definition["joint"]):
            basis = g["basis"]
            members = sorted(a for a,p in products.items() if p[basis["field"]]==basis["value"]) if "field" in basis else basis["researcher"]["products"]
            if i>=definition["joint_limit"]:
                skipped.append(dict(id=g["id"],products=members,reason="joint_limit"))
                continue
            joint.append(dict(**g,members=sorted(set(members)&set(apps)),members_absent=sorted(set(members)-set(apps))))
            frames[g["id"]] = [r for r in frame if r["app"] not in members]
    level = .90 if args.vcov=="hc1" else .95
    fits,variation,df,version = estimates(args,term,terms,frames,level)
    base = fits["base"]
    inference = MODEL["flags"]["--vcov"][args.vcov]["inference"].copy()
    inference.update(df=df,groups=len(apps) if inference["cluster"] else None,level=level,
                     conditions=["合成常態近似 "+args.vcov],**{k:base[k] for k in ("estimate","se","ci")})
    engine = dict(name=args.engine,version=version,algorithm="qr" if args.engine=="r" else "modified_gram_schmidt",
                  defaults=dict(interval="normal"),precision="double",missing="listwise")
    report = dict(schema="ariadne.model-report/v1",term=term,engine=engine,
                  formula=dict(outcome="y",terms=terms,fixed_effects=["app","month"]),weights=None,
                  sample=args.sample,products=args.products,n=len(frame),inference=inference)
    if "x_dev3" in terms:
        interaction = {}
        for item in ("x","x_dev3"):
            b = base if item==term else estimates(args,item,terms,{"base":frame},level)[0]["base"]
            interaction[item] = {k:b[k] for k in ("estimate","ci","n")}
        report["coefficients"] = interaction
    save("model.json",report)
    if args.groupcheck:
        def diff(k):
            return dict(fits[k],status="estimated",diff=fits[k]["estimate"]-base["estimate"])
        loo,clean,parts = {},{},{}
        den = sum(variation.values())
        for a in apps:
            parts[a] = dict(sum=variation[a],share=variation[a]/den,n=sum(r["app"]==a for r in frame))
            loo[a] = diff("drop"+a) if "drop"+a in fits else dict(status="not_estimated",reason="not_requested")
            path = f"out/groupcheck/clean-{a}.keys"
            rows = frames["clean"+a]
            Path(path).write_text("".join(k+"\n" for k in sorted(r["unit"] for r in rows)))
            clean[a] = dict(diff("clean"+a),keys=path,units_changed=sum(abs(r["x"]-s["x"])>1e-12 for r,s in zip(rows,frame)))
        for g in joint:
            g.update(diff(g["id"]))
        save("groupcheck.json",dict(schema="ariadne.groupcheck/v1",name=args.groupcheck,
             definition_sha256=sha(json.dumps(definition,sort_keys=True,separators=(",",":"),ensure_ascii=False)),
             term=term,level=level,base=base,leave_one_out=loo,
             effective_variation=dict(method="fwl",status="estimated",denominator=den,products=parts),
             clean_swap=dict(definition["clean"],status="estimated",products=clean),joint=joint,not_run=skipped))
    print("N=",len(frame))
    print("term estimate se")
    print(term,base["estimate"],base["se"])
    print("END MODEL")


if __name__=="__main__":
    parser = argparse.ArgumentParser(allow_abbrev=False)
    parser.add_argument("mode",choices=("text","all"))
    for flag,values in MODEL["flags"].items():
        parser.add_argument(flag,choices=values,required=flag!="--groupcheck")
    parser.add_argument("--preview",action="store_true")
    run(parser.parse_args())
