"""Read-only synthetic project scan and column-level comparisons."""
from collections import defaultdict
from decimal import Decimal, ROUND_HALF_UP
from fractions import Fraction
import contracts as c
import os
from pathlib import Path
import re

from contracts import canonical, digest, equal, number, require
from model_check import parse_table


def snapshot(folder):
    files,skipped = {},[]
    for base,dirs,names in os.walk(folder,followlinks=False):
        for name in sorted(dirs+names):
            path = Path(base)/name
            key = str(path.relative_to(folder))
            if name.startswith("._"):
                continue
            if name=="secrets" or name.startswith(".") or path.is_symlink():
                if name in dirs:
                    dirs.remove(name)
                skipped.append(key)
                continue
            if path.is_file():
                meta = path.stat()
                files[key]=(meta.st_size,meta.st_mtime_ns,digest(path.read_bytes()))
    return files,sorted(skipped)


def inventory(files,skipped,tables):
    require(tables["synthetic"] is True,"tables.json.synthetic","simulation only")
    hashes,basenames = defaultdict(list),defaultdict(list)
    missing = set()
    for path,raw in sorted(files.items()):
        hashes[digest(raw)].append(path)
        basenames[Path(path).name].append(path)
        if path.endswith(".R"):
            for name in re.findall(rb'read\.csv\("([^"]+)"\)',raw):
                if name.decode() not in files:
                    missing.add(name.decode())
    same = [paths for paths in basenames.values() if len({files[p] for p in paths})>1]
    scripts = {}
    for path,original in tables["scripts"].items():
        mapped = tables["mapped"].get(path,path)
        if mapped in files:
            if digest(files[mapped])!=original:
                state = "changed"
            else:
                state = "same" if mapped==path else "renamed"
        else:
            state = "moved_candidate" if Path(path).name in basenames else "missing"
        scripts[path]=state
    return dict(duplicates=sorted(v for v in hashes.values() if len(v)>1),same_name=sorted(same),
                skipped=skipped,missing=sorted(missing),scripts=scripts)


def bitmap(raw):
    lines = raw.decode().splitlines()
    where = "project/scan.pbm"
    require(len(lines)==7 and lines[0]=="P1",where,"header")
    pixels = [r.split() for r in lines[2:]]
    width = len(pixels[0])
    require(width>0 and width%4==0 and lines[1]==f"{width} 5" and
            all(len(row)==width and set(row)<={"0","1"} for row in pixels),where,"pixels")
    codes = ["75557","26227","71747","71717","55711","74717","74757","71111","75757","75717","00002","00700","00000"]
    text = ""
    for offset in range(0,width,4):
        code = "".join(str(int("".join(r[offset:offset+3]),2)) for r in pixels)
        require(code in codes and all(r[offset+3]=="0" for r in pixels),where,"glyph")
        text += "0123456789.- "[codes.index(code)]
    return text.split(" ")


def verify_scripts(scripts,archive):
    equal(scripts,{path:digest(body) for path,body in archive.items()},"tables.json.scripts","sealed script")


def section(raw,block):
    selected=[]
    count,active=0,False
    try:
        start,end=re.compile(block["start"]),re.compile(block["end"])
        required=[re.compile(pattern) for pattern in block["require"]]
    except re.error as exc:
        raise c.Invalid("manifest.json.extract.block: regex "+str(exc)) from exc
    for i,line in enumerate(raw.decode().removesuffix("\n").split("\n"),1):
        text=line.removesuffix("\r")
        if active and end.search(text):
            active=False
        if start.search(text):
            count+=1
            if count==block["start_occurrence"]:
                active=True
        if active:
            selected.append((i,text,re.findall(r"[^ \t]+",text)))
    if any(not any(pattern.search(text) for _,text,_ in selected) for pattern in required):
        return count,[]
    return count,selected


def output_table(term,fit):
    b,se,n=fit["estimate"],fit["se"],fit["n"]
    return ("term , estimate_A , se_A , estimate_B , se_B\n"
            f"{term} , {b:.12f} , {se:.12f} , {b:.12f} , {se:.12f}\n"
            f"N , {n} , - , {n} , -\nEND , - , - , - , -\n").encode()


def block_difference(observed,reference,manifest):
    rule=manifest["extract"]["block"]
    starts,left=section(observed,rule)
    others,right=section(reference,rule)
    if not left or not right or starts!=others:
        return "block selection"
    tol=Fraction(number(manifest["tolerance"]["block_abs"],"manifest.json.tolerance.block_abs"))
    numeric=re.compile(r"[+-]?(?:[0-9]+(?:\.[0-9]*)?|\.[0-9]+)(?:[eE][+-]?[0-9]+)?")
    for i in range(max(len(left),len(right))):
        a=left[i][2] if i<len(left) else []
        b=right[i][2] if i<len(right) else []
        for j in range(max(len(a),len(b))):
            if j<min(len(a),len(b)):
                if a[j]==b[j] or (numeric.fullmatch(a[j]) and numeric.fullmatch(b[j])
                                 and abs(Fraction(a[j])-Fraction(b[j]))<=tol):
                    continue
            return f"line {i+1} column {j+1}"
        if i>=min(len(left),len(right)):
            return f"line {i+1} column 1"
    return None


def locate(raw,manifest):
    rule = manifest["extract"]
    block,e,n = (rule[k] for k in ("block","estimate","n"))
    _,selected=section(raw,block)
    if not selected:
        return {},"block"
    def read(rows,occurrence,index):
        if len(rows)<occurrence:
            return None
        line,_,tokens = rows[occurrence-1]
        if index>len(tokens):
            return None
        return dict(line=line,field=index,raw=tokens[index-1])
    term = e["term_field"]
    rows = [row for row in selected if len(row[2])>=term and row[2][term-1]==manifest["target"]["term"]]
    counts = [row for row in selected if re.search(n["line"],row[1])]
    result = {k:read(rows,e["occurrence"],e[k+"_field"]) for k in ("estimate","se")}
    result["n"]=read(counts,n["occurrence"],n["field"])
    if not result["estimate"] or not result["se"]:
        return {},"target"
    return (result,None) if result["n"] else ({},"n")


def old_table(files,columns,manifest,ref,fit,period,comparison=None):
    c.shape(files,c.mapping(bytes),"project")
    c.shape(columns,c.mapping(c.COLUMN),"tables.json.columns")
    c.shape(manifest,c.MANIFEST,"manifest.json")
    c.shape(ref,bytes,"models/base/old.csv")
    c.shape(period,[str,2],"audit.json.time.range")
    c.shape(fit,dict(estimate="number",se="number",n="positive",state=c.optional(str),
            absorbed=c.optional([str]),rank=c.optional(int),ambiguous_in_sample=c.optional([str]),
            variation=c.optional(dict),delete_a7=c.optional(dict)),"fit")
    if comparison is not None and comparison!={}:
        c.shape(comparison,c.PROOF,"tables.json.comparison")
    require(columns,"tables.json.columns","nonempty")
    reads,failure = locate(ref,manifest)
    diff=block_difference(output_table(manifest["target"]["term"],fit),ref,manifest)
    gaps = {}
    proof = comparison or {}
    expected = dict(spec=manifest["steps"][0]["pipeline"][0][-1],sample_period=period,script="estimate.py",source="panel.csv")
    rule = manifest["extract"]
    field = rule["estimate"]
    anchor = (field["estimate_field"],field["se_field"],rule["n"]["field"])
    outcome = {}
    for key,row in columns.items():
        where = "tables.json.columns."+key
        path = row["file"]
        require(type(path) is str and path in files,where+".file","project file")
        raw = files[path]
        col = row["column"]
        require(col in ("A","B"),where+".column","table column")
        if "transcribed_by" in row:
            require(row["transcribed_by"]=="researcher",where+".transcribed_by","researcher")
        if path.endswith(".csv"):
            target,cells,_ = parse_table(raw,path)
            shown = cells[col]
        elif path.endswith(".tex"):
            lines = raw.decode().splitlines()
            require(len(lines)==3 and lines[0]==r"\begin{tabular}{lrrr}" and lines[2]==r"\end{tabular}"
                    and lines[1].endswith(" "+chr(92)*2),path,"LaTeX block")
            target,*shown = lines[1][:-3].split(" & ")
        else:
            target = manifest["target"]["term"]
            require("values" in row and "transcribed_by" in row,where+".values","image transcription")
            shown = row["values"]
            equal(shown,bitmap(raw),where,"transcribed image")
        require(len(shown)==3,where,"three cells")
        checks = []
        for value,actual in zip(shown,(fit["estimate"],fit["se"],fit["n"])):
            number(value,where)
            quantum = Decimal(1).scaleb(-len(value.partition(".")[2]))
            checks.append(str(Decimal(str(actual)).quantize(quantum,rounding=ROUND_HALF_UP))==value)
        if target!=manifest["target"]["term"] or any(row[k] is not None and row[k]!=v for k,v in expected.items()):
            state = "contradicted"
        elif not all(checks):
            state = "candidate"
        else:
            missing = []
            if not all(row[k] for k in expected) or not row["confirmed"] or "transcribed_by" in row:
                missing.append("metadata")
            if proof.get("manifest")!=canonical(manifest):
                missing.append("manifest")
            if proof.get("reproduced") is not True:
                missing.append("comparison")
            if digest(raw)!=digest(ref) or proof.get("reference_sha256")!=digest(ref):
                missing.append("reference")
            if failure:
                missing.append(failure)
            elif proof.get("readings")!=reads or [reads[k]["raw"] for k in ("estimate","se","n")]!=shown:
                missing.append("readings")
            if diff and not failure:
                missing.extend(["block",diff])
            if {"A":(3,5,3),"B":(7,9,7)}[col]!=anchor:
                missing.append("column")
            state = "numeric_match" if missing else "reproduced"
            if missing:
                gaps[key]=missing
        outcome[key]=state
    return dict(outcome,gaps=gaps)
