"""Synthetic P14 only. Handwritten route inventory and mandatory request fields.
@ = id, & = Ref. Paths use JSON pointers, including array elements.
"""
import re
from check import compare, need

# method path view use shape confirmation command(s) mandatory request fields
TABLE = """
POST views admin see token - - study:@study
POST share/enable admin see write + share.enable
POST share/owners admin see write - share.assign
GET share/grants admin search list - -
GET share/grants/{id} admin see detail - -
POST share/grants admin see write + share.grant from:@study to:@study items:array items/*/select:selector items/*/select/ref:&object items/*/select/kind:kind items/*/select/id:@object items/*/select/versions:all items/*/select/all:bool items/*/uses:uses items/*/level:level purposes:text expires_at:utc after_revoke:keep|stop
POST share/grants/{id}/revoke admin see write + share.revoke
POST share/excerpts admin see write + share.excerpt object:&object kind:summary|excerpt text:text spans:array
GET share/links study search list - -
POST share/links study see write - share.link a:&object b:&object basis:construct|evidence|data|measure shared/*:&object differences/*/dimension:@dimension differences/*/a:value differences/*/b:value scope:scope
POST share/links/{id}/decide study see write - -
GET share/borrows study search list - -
GET share/borrows/{id} study see detail - -
POST share/borrows study borrow write + share.borrow source:&object grant:&grant mode:reference|fork transfer/conditions:text transfer/limits:text transfer/language:text transfer/units:text
POST share/borrows/{id}/fork study borrow write + -
POST share/borrows/{id}/check study see write + share.check set:&coding_set
GET share/propagations admin search list - -
GET share/propagations/{id} admin see detail - -
GET share/propagations/{id}/compare source compare comparison - share.compare
POST share/propagations source see write + share.propagate ruleset:&ruleset reason:text replacement:&ruleset?
POST share/propagations/{id}/replacement source see write - - ruleset:&ruleset
POST share/propagations/{id}/continue source see write - -
GET share/incoming target search list - -
GET share/incoming/{target_id} target see detail - -
POST share/incoming/{target_id}/preview target borrow preview - -
POST share/incoming/{target_id}/accept target borrow write + - label_map:map? check:&check
POST share/incoming/{target_id}/keep target see write + - reason:text
POST share/incoming/{target_id}/rerun target run write - -
GET maps study search list - map.list
GET maps/{id} study see detail - map.show
GET maps/{id}/versions study search list - -
GET maps/snapshots study search list - -
GET maps/{id}/cells study search list - -
GET maps/{id}/cell study see detail - -
GET maps/{id}/at study see replay - map.at at:utc
GET maps/{id}/changes study search list - - from:utc to:utc
POST maps study see write - map.save x:@dimension y:@dimension filters/*/dimension:@dimension filters/*/in/*:@value color:state|direction|evidence size:runs|information|none layers:array mode:dynamic|snapshot universe/follow:@universe universe/pinned:&universe
POST maps/universes study see write - - dimensions/*/id:@dimension dimensions/*/kind:kind dimensions/*/values/*/id:@value dimensions/*/values/*/label:text dimensions/*/values/*/source:&object dimensions/*/new_values:include|ask constraints/*/when:expression constraints/*/allow:expression excluded/*/combination:combination excluded/*/reason:text
POST maps/{id}/snapshot study see write - map.snapshot
GET explorations study search list - explore.list
GET explorations/{id} study see detail - -
GET explorations/{id}/report study see report - explore.report
GET explorations/suggestions study search list - explore.suggestions
POST explorations study see write + explore.preview,explore.confirm map:&map universe:&universe selection:combinations required:combinations dropped:combinations budget/runs:int budget/cost_micros:int budget/minutes:int per_run/cost_cap_micros:int per_run/minutes_cap:int shares/required:int shares/literature:ratio shares/adaptive:ratio shares/exploratory:ratio sampler/mode:least_explored|uniform sampler/seed:uint64 stop/conditions:array stop/min_new_information:int parent:&exploration?
POST explorations/{id}/dispatch study run write + explore.dispatch
POST explorations/{id}/fill study see write + explore.fill
POST explorations/{id}/replace study see write + explore.replace
POST explorations/{id}/stop study see write + explore.stop
POST explorations/suggestions/{sid}/accept study see write - -
POST explorations/suggestions/{sid}/modify study see write - -
POST explorations/suggestions/{sid}/reject study see write - - reason:text
GET retro study search list - -
GET retro/{id} study see detail - -
GET retro/{id}/compare study compare comparison - retro.compare a:@retro_arm b:@retro_arm
GET retro/reopen study see reopen - - study:@study
GET retro/cuts study search list - - decision:@decision
GET retro/mechanisms study search list - -
POST retro study see write + retro.new decision:&decision alternative:change arms:arms
POST retro/reopen study see write + retro.reopen study:@study from:&decision basis:then|latest
POST retro/cuts study see write + retro.cuts decision:&decision items/*/ref:&object items/*/before:bool items/*/basis:text
POST retro/mechanisms study see write - retro.mechanism model:&model evidence/*:&object coexist/with/*:&model coexist/how:both|exclusive|unknown coexist/basis:text distinguish/*:&experiment contribution:text cost:int reason:text destinations/*/id:@destination destinations/*/kind:extension|separate_study destinations/*/core_question:text destinations/*/overlap/*:&object destinations/*/missing:text destinations/*/cost:int destinations/*/due:utc
POST retro/mechanisms/{id}/decide study see write - - option:&mechanism_option action:adopt|defer|reject destination:@destination? reopen_when:text reason:text
POST retro/{id}/origin study see write - retro.origin branch:&branch head:int
POST retro/{id}/arms/{arm}/start study see write - retro.start
POST retro/{id}/arms/{arm}/forecast study see write - retro.forecast batch:int step:@step hypotheses:array predictions/*/id:@prediction predictions/*/claim:text predictions/*/metric:text predictions/*/condition/op:operator predictions/*/condition/value:number inputs/*:&object
POST retro/{id}/arms/{arm}/judge study see write - retro.judge
POST retro/{id}/arms/{arm}/advance study see write - retro.advance
POST retro/{id}/arms/{arm}/revise study see write - retro.revise at_step:@step change:change reason:text
POST retro/{id}/arms/{arm}/skip study see write - retro.skip key:@step reason:text
POST retro/{id}/arms/{arm}/finish study see write - retro.finish reason:text
POST retro/{id}/arms/{arm}/score study see write - retro.score forecast:&forecast claim:@claim verdict:verdict reason:text
POST retro/{id}/groups study see write - retro.group steps/*/arm:@retro_arm steps/*/step:@step reason:text
GET retro/{id}/arms/natural/needs study search list - -
POST retro/{id}/arms/natural/needs study see write - retro.need need:text basis/*:&object source:source date:date kind:literature|collection|experiment
POST retro/{id}/arms/natural/needs/{nid}/decide study see write + - action:approve|decline reason:text
POST retro/{id}/arms/natural/needs/{nid}/receive study see write - - refs/*:&object
GET papers/{id}/structures study search list - -
GET papers/{id}/structures/{sid} study see detail - -
POST papers/{id}/structures study see write - paper.structure kind:merged|split papers/*/paper_key:@paper_key papers/*/core_question:text papers/*/claims/*/key:@claim papers/*/claims/*/text:text papers/*/claims/*/scope:single|synthesis papers/*/claims/*/evidence/*:&object papers/*/claims/*/needs/*:@experiment papers/*/figures/*/key:@figure papers/*/figures/*/figure:&figure experiments/*/key:@experiment experiments/*/ref:&experiment experiments/*/paper:@paper_key experiments/*/state:state experiments/*/remaining_minutes:int experiments/*/cost:int shared_work/*:@experiment goals:map deadline:utc parent:&paper_structure?
POST papers/{id}/structures/{sid}/reviews study see write - - structure:&paper_structure pair:&structure_pair angle:text opinions/*/id:@opinion opinions/*/paper_key:@paper_key opinions/*/item:@item? opinions/*/text:text opinions/*/evidence/*:&object status:returned|not_returned
POST papers/{id}/structures/{sid}/responses study see write - - on:@opinion stance:text evidence/*:&object changed:change
POST papers/{id}/structures/{sid}/choose study see write + - pair:&structure_pair structure:&paper_structure? action:choose|defer revisit_by:utc reason:text
"""

POLICY = {
    "search":["summary",["title","construct","conclusion_status"]],
    "similar":["summary",["title","construct","conclusion_status","confirmed_excerpt"]],
    "see":["per_field",["ref","fields"]],
    "compare":["full",["estimates","definitions"]],
    "borrow":["full",["authorized_version"]],
    "run":["full",[]],
    "cite":["summary",["location","conclusion_status"]],
    "export":["per_content",["authorized_fields"]]
}
RESPONSES = {
    "list":["items","next"],"detail":["ref","version","latest","body","state","basis"],
    "replay":["at","cut_id","view_cursor"],"preview":["preview_sha256"],
    "report":["excluded","basis","untested","reopen_when"],
    "comparison":["human_change","first_data_divergence","first_choice_divergence","first_result_divergence","first_divergence","category"],
    "reopen":["reason","decision","data","needs_review"],"token":["token"],"write":[]
}
KINDS = dict(grants="grant",links="link",borrows="borrow",propagations="propagation",maps="map",
             explorations="exploration",retro="retro",mechanisms="mechanism_option",papers="paper")


TYPES = dict(items="array",next="cursor?",ref="Ref",version="int",latest="int",body="object",
             state="state",basis="Ref[]",at="utc",cut_id="id",view_cursor="cursor",preview_sha256="sha256",
             excluded="array",untested="array",reopen_when="text",human_change="step",
             first_data_divergence="step?",first_choice_divergence="step?",first_result_divergence="step?",
             first_divergence="step?",category="data|choice|result|null",reason="text",decision="Ref",
             data="Ref[]",needs_review="Ref[]",token="text",original_decision="Ref",
             original_result="Ref",corrected_result="Ref")
ELEMENTS = {
    "maps/{id}/changes":dict(at="utc",seq="int",cell="cell",**{"from":"state","to":"state"},cause="Ref"),
    "maps/{id}/cells":dict(state="state",combinations="array"),
    "retro/{id}/arms/natural/needs":dict(arm="id",need="text",basis="Ref[]",source="source",date="date",
                                         kind="literature|collection|experiment",state="state"),
}
CROSS_TYPES = dict(ref="Ref",fields="object",title="text",construct="text",conclusion_status="state",
                   estimates="array",definitions="array",authorized_version="object")


def required():
    operations = {}
    for line in TABLE.strip().splitlines():
        method,path,view,use,shape,confirmation,commands,*body = line.split()
        key = method+" /v1/"+path
        fields = {}
        scope = []
        def add(at,token):
            name,kind = token.split(":")
            pointer = "/"+name
            need(at+":"+pointer not in fields,key+" "+pointer+" duplicate")
            field = dict(at=at,pointer=pointer,type=kind)
            if kind.startswith(("@","&")):
                field["type"]="id" if kind.startswith("@") else "Ref"
                field["nullable"]=kind.endswith("?")
                scope.append(dict(at=at,pointer=pointer,kind=kind[1:].rstrip("?"),use=use))
            fields[at+":"+pointer]=field
        for var in re.findall(r"{(\w+)}",path):
            if var=="id":
                kind = KINDS[path.split("/{")[0].split("/")[-1]]
            else:
                kind = {"sid":"paper_structure" if path.startswith("papers") else "explore_suggestion",
                        "arm":"retro_arm","nid":"need","target_id":"target"}[var]
            add("path",var+":@"+kind)
        if method=="POST":
            body+=["request_id:request_key","base_version:int"]
            if confirmation=="+":
                body+=["dry_run:bool","preview_sha256:sha256"]
        if shape=="list":
            body+=["after:cursor","limit:int"]
        for token in body:
            add("body" if method=="POST" else "query",token)
        level,allowed = POLICY[use]
        response = RESPONSES[shape]
        if path.startswith("share/propagations") and shape=="comparison":
            response = ["original_decision","original_result","corrected_result"]
        row = dict(view=view,use=use,level=level,cross=allowed if view!="admin" else [],
                   request=fields,scope=scope,confirm=confirmation=="+",response=response,shape=shape)
        local = {k:TYPES[k] for k in response}
        if method=="GET" and shape=="list":
            if path in ELEMENTS:
                element = ELEMENTS[path]
                row["element_basis"] = "plan"
            else:
                element = dict(ref="Ref",state="state?")
                element.update({"share/grants":{"from":"id","to":"id"},
                                "share/links":dict(a="Ref",b="Ref"),
                                "maps/{id}/versions":dict(version="int")}.get(path,{}))
                if path=="share/incoming":
                    element=dict(target_id="id",state="state?")
                row["element_basis"] = "minimum"
            local.update({"items/*/"+k:v for k,v in element.items()})
        row["responses"]=dict(study=local if view!="admin" else {},
                              admin=local if view=="admin" else {},
                              cross={k:CROSS_TYPES[k] for k in row["cross"]})
        if not scope:
            row["reason"]="no object selector"
        if not response:
            row["response_schema"]=dict(unspecified=True,checked=["0B","0A","0","1–8"])
        need(key not in operations,key+" duplicate")
        operations[key]=row
        for command in commands.split(","):
            if command!="-":
                cli="ariadne "+command.replace("."," ")
                need(cli not in operations,cli+" duplicate")
                operations[cli]=dict(row,operation=key)
    return dict(synthetic=True,operations=operations,policy=POLICY,paging=dict(default=50,maximum=200,
                order=["created_at","id"]),errors="not_found stale_version request_conflict preview_changed not_wired exploration_budget needs_setup not_released".split())


RULES = required()


def operation(key,actual):
    path = "contract.json "+key
    need(type(actual) is dict and type(actual.get("request")) is dict and
         type(actual.get("scope")) is list,path+" request scope")
    for pointer,field in RULES["operations"][key]["request"].items():
        need(pointer in actual["request"],path+" "+pointer+" required")
        if field["type"] in ("id","Ref"):
            refs = [r for r in actual["scope"] if type(r) is dict and r.get("pointer")==field["pointer"]
                    and r.get("at")==field["at"]]
            need(len(refs)==1,path+" "+pointer+" scope")
    for view,fields in RULES["operations"][key]["responses"].items():
        for name,kind in fields.items():
            need(actual.get("responses",{}).get(view,{}).get(name)==kind,path+" "+view+" "+name+" required "+kind)
    compare(RULES["operations"][key],actual,path)


def verify(doc):
    need(type(doc) is dict and doc.keys()==RULES.keys(),"contract.json fields")
    ops=doc["operations"]
    need(type(ops) is dict and ops,"contract.json operations")
    need(ops.keys()==RULES["operations"].keys(),"contract.json operations "+str(ops.keys()^RULES["operations"].keys()))
    for k,row in ops.items():
        operation(k,row)
    for k in RULES.keys()-{"operations"}:
        compare(RULES[k],doc[k],"contract.json "+k)
