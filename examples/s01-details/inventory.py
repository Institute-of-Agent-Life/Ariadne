"""Read-only synthetic project scan and column-level comparisons."""
from collections import defaultdict
from decimal import Decimal, ROUND_HALF_UP
import os
from pathlib import Path
import re

from contracts import digest, equal, number, require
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
            if files[mapped]!=files[original]:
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


def old_table(files,columns,manifest,ref,fit,period):
    expected = dict(spec=manifest["steps"][0]["pipeline"][0][-1],sample_period=period,script="estimate.py",source="panel.csv")
    rule = manifest["extract"]
    field = rule["estimate"]
    anchor = (field["estimate_field"],field["se_field"],rule["n"]["field"])
    outcome = {}
    for key,row in columns.items():
        where = "tables.json.columns."+key
        path = row["file"]
        raw = files[path]
        col = row["column"]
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
        elif (all(row[k] for k in expected) and row["confirmed"] and "transcribed_by" not in row
              and digest(raw)==digest(ref) and {"A":(3,5,3),"B":(7,9,7)}[col]==anchor):
            state = "reproduced"
        else:
            state = "numeric_match"
        outcome[key]=state
    return outcome
