"""Required keys in the synthetic scenario streams. Types and relations are checked by the folds."""
from records import KEY, require

TOP = {
    "share":"studies objects grants adoptions at requests phases forks datasets revisions probe version_events edits labels fragments borrows copies purpose indexes refusal sweep batch targets",
    "atlas":"targets combinations excluded forbidden locked cells seeds platforms batches minimum mapping moderator review dispute presets saved incoming policies snapshot history selected map_entries layers setting session",
    "explore":"dimensions budget quotas first why planned discovery seed candidates override locked dropped excess required caps retry actions people attention challenge permissions setup report readable record_seq resources proposals objects baseline levers caps_actions review",
    "retro":"cut end heads sources then now natural owners expensive units threshold users revision exposure engine paths sample_keys logs versions methods models findings papers forecasts sessions sealed access objects materials natural_fixed model_step versions_data contrasts traces retained",
    "paper":"arms feelings mechanisms follow destinations decisions confirmed seats structures needs moved synthesis figures unit work common deadline change goals reopen restored lost placeholder objects pair rounds history",
}
KINDS="definition ruleset measure judgment_event script claim"
GRANT="items to purposes after_revoke expires_at from"
MAP="y group layers color size"
STAMP="at arm arm_version batch"
DEST="id kind core_question overlap missing cost due"
COMBO="base lever old new selection parent"
FIELDS={
    "share":{
        "grants*":GRANT,"adoptions":"乙 戊 己 丙","adoptions.*":"approved authorized",
        "phases**":"seq actor op study target locks","revisions":KINDS,"borrows":KINDS,
        "copies":KINDS,"edits":KINDS,"labels":"甲 乙","borrows.*":"source grant viewer history",
        "indexes.*":"record checksum","indexes.*.record":"base request_id kind",
        "refusal*":"study request_id record_id","sweep*":"study request_id record_id",
        "batch*":"items","batch*.items*":"ref","targets*":"target events",
        "targets*.events*":"seq actor op request_id",
        "revisions.definition":"name include exclude","revisions.ruleset":"conditions labels scope",
        "revisions.measure":"items score language","revisions.judgment_event":"judgment",
        "revisions.script":"content","revisions.claim":"note"},
    "atlas":{"targets*":"results attempts missing threshold","mapping":"first","saved*":MAP,
             "setting":"input script command sample","session.reopened*":MAP,
             "session":"before reopened bookmark branch resumed control main legend source runs versions"},
    "explore":{"discovery":"after priority evidence","actions*":"seq actor op","caps_actions*":"seq actor op",
               "people":"researcher Claude Codex agy","challenge":"window falsifier test comments release edit claim basis why",
               "challenge.test":"analysis expects combination proposal","challenge.test.combination":COMBO,
               "setup":"lever selection","resources":"cost minutes runs","levers":"dedupe restore_record",
               "review":"before after control actions branch back decision plan"},
    "retro":{"heads":"raw lab","paths":"origin then now natural v104-merge v104-split",
             "paths.**":"key role status op inputs output","natural_fixed*":"seq actor op key change inputs",
             "model_step":"seq actor arm op key change required_field inputs","versions_data":"x y z",
             "versions_data.**":"unit value","traces*":"sample estimate receipt sentence",
             "retained":"before after forecast main take branch origin"},
    "paper":{"decisions*":"seq actor op","destinations*":DEST,"structures":"merged split",
             "structures.merged":"p1","structures.split":"p1 p2","needs":"total","work":"joint split",
             "rounds**":"seq actor op pair","history":"before after schedule review_pair constraints reason last review draft added original latest confirmed"}
}
OBJECTS={
    "grant":GRANT,"measure":"items score language units","judgment_event":"fragment reason",
    "script":"path input","rerun":"samples","dataset":"window","target_result":"target_id rerun",
    "baseline_input":"lever value","authorization_input":"proposal","trial_result":"proposal combination",
    "judgment":STAMP,"forecast":STAMP,"need":"source date kind basis items",
    "path_change":"value","path_sample":"value members","path_data":"value","path_model":"value",
    "path_result":"value term se interval n estimand unit scale status","cleaning":"data rule",
    "sample":"clean output members n eligible","estimate_input":"sample model values",
    "receipt":"run estimate n input result","sentence":"receipt text","structure_pair":"joint split shared_work goals deadline",
    "evidence":"item","opinion":"seat structure pair paper_key item evidence","experiment":"name",
    "mechanism_option":"destinations mechanisms",
}
EVENTS={
    "share":{"result":"receipt","rerun":"run"},
    "explore":{"dispatch":"proposal grant plan_version cost minutes","start":"proposal","result":"proposal receipt",
               "discovery":"receipts evidence"},
    "retro":{"judge":"judgment","forecast":"forecast","raise":"need","approve":"need",
             "execute":"judgment forecast inputs","release":"judgment forecast inputs","receive":"judgment inputs need"},
    "paper":{"adopt":"destination option","defer":"pair reason","open":"at","seal":"seat structure at opinions",
             "absent":"seat structure at opinions","reply":"seat structure id on evidence by_opinion",
             "revise":"seat structure id reply own_opinion action scope"},
}


def field_names(value):
    """A derived node names its fields in a list. A mapping would carry unchecked values."""
    return (type(value) is list and bool(value) and all(type(f) is str for f in value)
            and len(set(value))==len(value))


def required(name,doc):
    fields=FIELDS[name]
    def keys_of(parent,keys,path):
        for key in keys:
            if key not in parent:
                raise ValueError(path+"."+key+" required referenced member")

    def walk(node,pattern,path,extra=""):
        if isinstance(node,list):
            for i,v in enumerate(node):
                walk(v,pattern+"*",path+"."+str(i))
            return
        if not isinstance(node,dict):
            return
        def require_keys(keys,rule=""):
            for k in keys.split():
                if k not in node:
                    raise ValueError((path+"."+k).lstrip(".")+" required "+rule)
        if pattern!="objects.*" and ("sha256" in node or set(KEY)<=node.keys() and "content" not in node):
            require_keys("study kind id version sha256","Ref")
            key=node["study"]+node["id"]+str(node["version"])
            if key not in doc["objects"]:
                raise ValueError("objects."+key+" required by "+path+" not_found")
            return
        if "ref" in node and "fields" in node and not field_names(node["fields"]):
            raise ValueError(path+".fields must list distinct field names")
        require_keys(extra)
        if pattern=="challenge.test.combination" and node.get("lever")=="restore_record":
            require_keys("base lever add parent")
        else:
            require_keys(fields.get(pattern,""))
        if pattern=="objects.*":
            require_keys("study kind id version content","object")
            kind=node["kind"]
            body=node["content"]
            keys=OBJECTS.get(kind,"")
            ident=node["id"]
            if kind=="proposal_input":
                keys="slot combination base" if ident.startswith("proposal-") else COMBO
                if isinstance(body,dict) and body.get("lever")=="restore_record":
                    keys="base lever add parent"
            if kind=="borrow":
                keys="source before after" if ident.startswith("copy-") else "local source"
            if kind=="ruleset":
                keys="conditions labels scope" if ident.startswith("ruleset") else "steps"
            if kind=="definition":
                keys="name" if ident=="D" else "name include exclude"
            if kind=="claim":
                keys={"A":"title nested","B":"title excerpt confirmed estimates definitions"}.get(ident,"text conditions limits")
            if kind=="rerun" and ident.startswith("rerun-"):
                keys+=" target_id"
            if kind=="paper_structure":
                keys="p1 p2" if ident=="split" else "p1"
            if kind=="borrow" and ident.startswith("copy-"):
                src=ident[5:]
                require(src in doc["revisions"],"revisions."+src+" required copy source")
                base={"definition":"name include exclude","ruleset":"conditions labels scope",
                      "claim":"text conditions limits"}.get(src,OBJECTS.get(src,""))
                if "before" in body:
                    keys_of(body["before"],base.split(),path+".content.before")
                if "after" in body:
                    after=body["after"]
                    at=path+".content.after"
                    if src in ("claim","judgment_event"):
                        keys_of(after,("body","annotation"),at)
                        keys_of(after["body"],base.split(),at+".body")
                        keys_of(after["annotation"],doc["revisions"][src],at+".annotation")
                    else:
                        keys_of(after,set(base.split())|set(doc["revisions"][src]),at)
            if kind=="estimate_input" and "sample" in body and "values" in body:
                ref=body["sample"]
                target=doc["objects"].get(str(ref.get("study"))+str(ref.get("id"))+str(ref.get("version")),{})
                if "members" in target.get("content",{}):
                    keys_of(body["values"],target["content"]["members"],path+".content.values")
            walk(body,"object."+kind,path+".content",keys)
            return
        if pattern in ("refusal*","sweep*"):
            keys_of(doc["indexes"],[node["record_id"]],"indexes")
        if pattern=="setting" and "input" in node:
            keys_of(node["input"],node["sample"],"setting.input")
        if pattern=="candidates":
            require_keys("A B C D","V95 pool")
        if pattern in ("then*","now*","natural*"):
            require_keys("seq actor op "+STAMP)
        if "seq" in node:
            require_keys(EVENTS.get(name,{}).get(node.get("op"),""),"need receipt" if node.get("op")=="receive" else str(node.get("op")))
        if pattern in ("grants*.items*","object.grant.items*"):
            require_keys("select level uses")
        if pattern.endswith(".select"):
            require_keys("ref")
        if pattern.endswith(".target"):
            require_keys("adoption local dataset scope")
        if pattern.endswith(".target.scope"):
            require_keys("window")
        if pattern=="adoptions.*" and node.get("authorized"):
            require_keys("run samples","authorized missing run")
        if pattern in ("sources","owners","access","materials"):
            require_keys("base comment summary late slow")
        if pattern=="object.mechanism_option.destinations*":
            require_keys(DEST)
        for k,v in node.items():
            if isinstance(v,(list,dict)):
                child="*" if pattern in ("objects","adoptions","borrows","indexes","paths","versions_data") else k
                walk(v,(pattern+"."+child).lstrip("."),(path+"."+k).lstrip("."))

    walk(doc,"","",TOP[name]+" synthetic")
