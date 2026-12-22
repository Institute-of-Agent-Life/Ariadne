"""Synthetic protocol faults. Each subprocess must name the affected route."""
from pathlib import Path
import json
import sys
import unittest

sys.dont_write_bytecode=True
sys.path.insert(0,str(Path(__file__).resolve().parent))
from harness import Isolated


class Contract(Isolated,unittest.TestCase):
    def test_inventory(self):
        key="GET /v1/maps"
        for mutate in (lambda d,k:d.pop(k),
                       lambda d,k:d.update({"GET /v1/extra":d[k]}),
                       lambda d,k:d.update({"GET /v1/wrong":d.pop(k)})):
            self.mutate("contract",["operations",key],mutate,"operations")

    def test_fields(self):
        for route,field in [("views","study"),("share/grants","items/*/select/ref"),
                            ("share/propagations/{id}/replacement","ruleset"),
                            ("retro/{id}/arms/natural/needs/{nid}/receive","refs/*")]:
            key="POST /v1/"+route
            self.mutate("contract",["operations",key,"request","body:/"+field],
                        lambda d,k:d.pop(k),key,field)
        self.mutate("contract",["operations","POST /v1/views","scope"],[],"study","scope")

    def test_cross_fields(self):
        for key in ("body","basis","latest","state"):
            self.answer_fault("share.detail",["fields","ref",key])
        for i in range(3):
            denied=[False]*3
            denied[i]=True
            self.answer_fault("share.denied",denied)
        self.answer_fault("share.direct_equal",False)
        self.answer_fault("share.nested",True)
        self.answer_fault("share.hidden_count",True)

    def test_state_faults(self):
        data=json.loads((self.path/"expected.json").read_bytes())
        for i in (4,11):
            states=data["atlas"]["states"][:]
            states[i]="supported"
            self.answer_fault("atlas.states",states)
        for key,value in [("atlas.progress",1),("retro.time_equal",False),("retro.hypothetical","executed"),
                          ("share.inherited",[False,False]),("share.new_only",False),
                          ("share.effects",["void","void","blocked","published"]),
                          ("share.effects",["void","published","running","published"]),
                          ("share.effects",["void","published","blocked","pending"]),
                          ("retro.then",[["summary","comment","slow"],[]]),
                          ("retro.then",[[],["summary"]]),("explore.stopped","registered"),
                          ("explore.required",0),("explore.unknown",10),
                          ("atlas.snapshot","visible"),("atlas.mapped",2)]:
            self.answer_fault(key,value)

    def test_rights_and_recovery(self):
        from check import recover, grants_for, read
        d=read(self.path/"share.json")
        for actions,state in [(["prepare","commit","recover","recover"],"published"),
                              (["prepare","revoke","commit","recover"],"void"),
                              (["prepare","commit","revoke","dispatch"],"blocked")]:
            self.assertEqual(recover(actions),state)
        ref=d["grants"][0]["items"][0]["select"]["ref"]
        self.assertFalse(grants_for(d,"乙",ref,"export","text"))
        self.assertFalse(grants_for(d,"乙",ref,"run","text",True))
        self.assertTrue(grants_for(d,"乙",ref,"run","text"))
        from check import share
        d["forks"]=[["keep"],["split"]]
        from test_census import sync
        d["objects"]["乙fork01"]["content"]["steps"]=["keep"]
        sync("share",d,("objects","乙fork01","content"))
        self.assertEqual(share(d)["inherited"],[True,False])
        d["at"]="2028-01-01T00:00:00Z"
        title=d["grants"][11]["items"][0]["select"]["ref"]
        self.assertFalse(grants_for(d,"乙",title,"see","title"))
        self.assertTrue(grants_for(d,"乙",title,"see","title",local=True))
        self.assertFalse(grants_for(d,"乙",title,"export","title",local=True))

    def test_guarded_release(self):
        from check import release, utc, read
        from replay import context
        from test_census import sync
        self.assertFalse(release(["forecast","release"]))
        self.assertFalse(release(["judge","release"]))
        self.assertFalse(release(["judge","forecast","release","forecast","release"]))
        self.assertTrue(release(["judge","forecast","release","judge","receive"]))
        data=read(self.path/"retro.json")
        t=utc("2026-01-02T04:59:59Z")
        self.assertNotIn("summary",context(data,t,"then"))
        data["sources"]["comment"][3]="2026-01-02T06:00:00Z"
        sync("retro",data,("sources","comment"))
        self.assertNotIn("summary",context(data,utc("2026-01-02T05:00:00Z"),"then"))

    def test_invalid_borrow_and_uncredited_results(self):
        from check import local_copy, compare_results, budget
        self.assertEqual(local_copy("claim","text","stop")["edit"],"rejected")
        self.assertEqual(local_copy("judgment_event","text","stop")["edit"],"rejected")
        self.assertEqual(compare_results([(1,None)],"0.1"),"not_run")
        self.assertEqual(compare_results([(1,2),(1,None)],"0.1"),"changed")
        self.assertEqual(compare_results([(1,2)],"1"),"unchanged")
        for text in ("1_0"," 1","nan","inf"):
            with self.assertRaises(ValueError):
                compare_results([(1,2)],text)
        self.assertEqual(budget(3,[1,1,1],["xy"],["xz"]), "excess")
        self.assertEqual(budget(3,[1,1,0],["xy"],["xz"]), "saved")
        self.assertEqual(budget(3,[1,1,0],["xy"],["xy"]), "locked")

    def test_slot_recovery(self):
        from check import occupancy
        def simulate(actions):
            return occupancy([["slot",s] for s in actions.split()],1)
        self.assertEqual(simulate("begin begin done begin"),[1,"occupied","occupied"])
        self.assertEqual(simulate("begin void begin"),[1,2])
        self.assertEqual(simulate("begin failed begin"),[1,"exploration_budget"])
        self.assertEqual(simulate("reuse begin"),["occupied"])

    def test_candidate_key_and_tie(self):
        from check import combination_key,draw,allocate
        self.assertEqual(combination_key({"z":"y","a":"b"}),b'[["a","b"],["z","y"]]')
        self.assertEqual(allocate(4,[1,1,1]),[2,1,1])
        coords={"z":{"d":"A"},"a":{"d":"B"}}
        rows=draw({"a":None,"z":None},14,True,coordinates=coords)
        self.assertEqual(rows[0]["candidates"],["z","a"])
        with self.assertRaisesRegex(ValueError,"duplicate combination"):
            draw({"a":None,"z":None},14,True,coordinates=dict.fromkeys(coords,{"d":"A"}))

    def test_reordered(self):
        from check import divergence
        original=[["change",1],["a",0],["b",0]]
        variant=[["change",2],["b",0],["a",0]]
        diff=divergence(original,variant)
        self.assertEqual(len(diff["reordered"]),1)
        self.assertEqual(diff["first"],diff["reordered"][0])


if __name__=="__main__":
    sys.path.insert(0,str(Path(__file__).resolve().parent))
    import harness
    harness.main()
