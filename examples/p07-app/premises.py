"""Handwritten premises for the synthetic P07 CSV and engine interfaces."""
import re
from decimal import Decimal

# *.lineage.json levels.* : fixed files, keys and physical CSV column names.
LEVELS = {
    "sample": dict(file="outputs/out/sample.csv", key="unit"),
    "unit": dict(file="outputs/out/product_month.csv", key="unit",
                 columns=dict(product="product", time="month", value="x", numerator="numerator",
                              denominator="denominator", status="status", in_sample="in_sample")),
    "membership": dict(file="outputs/out/membership.csv", key="notice_id", unit="unit",
                       columns={k:k for k in ("kept","reason_code","reason","weight","in_numerator",
                                             "group","representative","rule","rule_version","label_version")}),
    "record": dict(file="evidence/files/data/bulletins.csv", key="notice_id", unit="unit",
                   columns=dict(text="text", account="account", order="seq", source="source")),
}
# model.json engines.*.version : one complete version, not the whole probe.
PROBES = {"r": ("R version 4.4.2 (2024-10-31)", "4.4.2"), "python": ("3.12.7", "3.12.7")}
# hypotheses.json wide.prediction.equivalence : fixed decimal endpoints.
BAND = dict(low=Decimal("-0.01"), high=Decimal("0.01"))


def require(ok, path, rule):
    if not ok:
        raise ValueError(path+" "+rule)


def versions(model, path):
    for name, (text, expected) in PROBES.items():
        key = path+"engines."+name+".version"
        engines = model.get("engines")
        require(isinstance(engines,dict) and isinstance(engines.get(name),dict),key,"missing engine")
        raw = engines[name].get("version")
        require(isinstance(raw,str),key,"expected pattern")
        try:
            regex = re.compile(raw)
        except (re.error,OverflowError) as err:
            raise ValueError(key+" invalid pattern") from err
        match = regex.fullmatch(text)
        require(regex.groups==1 and match and match[1]==expected and not regex.search("no version"),
                key,"one capture of "+expected+" only")


def lineage(doc, path, equal):
    path += " "
    require(isinstance(doc,dict),path,"expected declaration")
    equal(doc.get("levels"),LEVELS,path+"levels")
    ids = {}
    for graph in ("flow","theory"):
        body = doc.get(graph)
        require(isinstance(body,dict),path+graph,"expected graph")
        for part in ("nodes","edges"):
            field = path+graph+"."+part
            items = body.get(part)
            require(isinstance(items,list) and items,field,"nonempty list")
            seen = set()
            for i,row in enumerate(items):
                at = f"{field}[{i}]."
                require(isinstance(row,dict),at,"expected object")
                key = row.get("id")
                require(isinstance(key,str) and key.strip() and key not in seen,at+"id","unique nonempty id")
                seen.add(key)
                if part=="edges":
                    for end in ("from","to"):
                        require(isinstance(row.get(end),str) and row[end] in ids[graph,"nodes"],
                                at+end,"unknown "+graph+" node")
                elif graph=="flow":
                    if "level" in row:
                        require(isinstance(row["level"],str) and row["level"] in LEVELS,at+"level","unknown layer")
                    if row.get("kind")=="input":
                        require(row.get("file")=="evidence/files/data/panel.csv" and row.get("key")=="unit",
                                at+"file/key","panel input")
            ids[graph,part] = seen
    binds = doc.get("binds")
    require(isinstance(binds,list) and binds,path+"binds","nonempty list")
    for i,bind in enumerate(binds):
        at = f"{path}binds[{i}]."
        require(isinstance(bind,dict),at,"expected binding")
        for key,refs in (("theory",ids["theory","nodes"]|ids["theory","edges"]),("flow",ids["flow","nodes"])):
            require(isinstance(bind.get(key),str) and bind[key] in refs,at+key,"unknown "+key+" reference")
