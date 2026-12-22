"""Handwritten premises for synthetic discussion and reopening controls."""

# answers.json discussion.*.changes : relation to b, with one isolated fault.
FAULT = {"empty": "missing changes", "forged": "unknown digest", "wrong-to": "wrong destination"}
# answers.json discussion.c.changes[0] : fixed exposure, no additional evidence.
HISTORY = ["researcher_history"]


def require(ok, field, rule):
    if not ok:
        raise ValueError("answers.json revision results "+field+" "+rule)


def discussion(current,materials):
    for name in ("b","c",*FAULT):
        row = current.get(name)
        require(isinstance(row,dict) and isinstance(row.get("changes"),list),name+".changes","list required")
        changes = row["changes"]
        if name=="empty":
            require(not changes,"empty.changes","must be empty")
        else:
            require(len(changes)==1 and isinstance(changes[0],dict),name+".changes","one change required")
            change = changes[0]
            require(isinstance(change.get("reason"),str) and change["reason"].strip(),
                    name+".changes.reason","nonempty reason")
            require(isinstance(change.get("new_evidence"),list) and isinstance(change.get("after_seeing"),list),
                    name+".changes.new_evidence/after_seeing","lists required")
    b = current["b"]
    good = b["changes"][0]
    require(good["after_seeing"]==["new"] and good["new_evidence"]==[
        dict(path="additional/new.txt",content_sha256=materials["new"]["sha256"])],"b new_evidence","seen material")
    c = current["c"]["changes"][0]
    require(c["after_seeing"]==HISTORY,"c history after_seeing","history only")
    require(not c["new_evidence"],"c.new_evidence","no new citation")
    for name,fault in FAULT.items():
        row = current[name]
        require(dict(row,changes=[])==dict(b,changes=[]),name+".answer","same answer as b")
        if fault=="missing changes":
            continue
        change = row["changes"][0]
        require(change.keys()==good.keys(),name+".changes","same fields as b")
        for key,value in good.items():
            actual = change[key]
            if fault=="unknown digest" and key=="new_evidence":
                require(len(actual)==1 and isinstance(actual[0],dict) and actual[0].keys()==value[0].keys() and
                        actual[0]["path"]==value[0]["path"] and isinstance(actual[0]["content_sha256"],str) and
                        actual[0]["content_sha256"] not in {m["sha256"] for m in materials.values()},
                        name+".new_evidence","only digest unavailable")
            elif fault=="wrong destination" and key=="to":
                require(actual!=value,name+".to","must differ from answer")
            else:
                require(actual==value,name+"."+key,"must match b")


def work(item):
    # reasoning.json evidence[data].work.id : absent, exercise file identity fallback.
    if not isinstance(item.get("work"),dict) or (item["id"]=="data" and "id" in item["work"]):
        raise ValueError("reasoning.json data.work.id work identity must use fallback")
