"""Mutate calculation code on a private copy, keeping the original answer untouched."""
from pathlib import Path
import shutil
from unittest.mock import patch
import sys
import tempfile
import unittest

ROOT=Path(__file__).resolve().parent
sys.dont_write_bytecode=True

# File, isolated defect, replacement, independent test that has to detect it.
CASES=[
    ("impact","        selected=run","        selected=prev['run']","round_trip"),
    ("revision",'not any(m.start()<x<m.end()','True or not any(m.start()<x<m.end()',"word_boundaries"),
    ("revision",'ord(ch)-0xfee0','ord(ch)',"lcs_threshold"),
    ("revision",'return normalized(text)[0]','return normalized(text)[0].lower()',"non_ascii_case"),
    ("revision",'anchors==[(md.anchor','True or anchors==[(md.anchor',"mark_in_docx"),
    ("claims",'type(s) is str and re.fullmatch','type(s) is str or re.fullmatch',"decimal_token"),
    ("claims",'isinstance(s,str) and re.fullmatch','isinstance(s,str) or re.fullmatch',"utc_only"),
    ("check",'step["step"]==g["plan"]["root"]','True',"changed_identity_binding"),
    ("check",'<=Decimal("1e-12")','<=Decimal("1")',"false_preview_value"),
    ("check",'run=receipt["run"]','run=coding["layers"][0]["sources"][0]["run"]',"coding_run"),
    ("check",'old_sha256=digest(root/old)','old_sha256=digest(root/new)',"sidecar_bytes"),
    ("check",'return str(exc)','return "accepted"',"render_cut_conflict"),
    ("impact",'return eligible[0]','return "outside"',"only_grant"),
    ("impact",'return "source_missing"','return "ready"',"assign_missing"),
    ("impact",'or c["sha256"]!=b','or False',"equivalent_sidecar_wrong_output"),
    ("revision",'decision="inherited" if same','decision="lost" if same',"rebase"),
    ("revision",'return Fraction(len(u&v),len(u|v))','return Fraction(1)',"lcs_threshold"),
    ("claims",'return len(groups)','return 1',"independent_sources"),
    ("claims",'return path','return []',"chain"),
    ("claims",'return {root}','return set()',"rights_expansion"),
    ("claims",'else "依據已受限"','else text',"suppressed_category"),
    ("claims",'span(text,row["span"])==row["text"]','True',"bad_locations"),
    ("impact","shared_basis=sorted(shared)","shared_basis=[focus]","no_support"),
    ("impact","selected=\"all\" if changed","selected=\"all\" if True or changed","moderator"),
    ("impact","if grants[k] and","if not grants[k] and","fork_rights"),
    ("impact","canonical(preview)!=canonical(actual)","False","formal_unit"),
    ("impact",'r["term"],r["n"]','preview["term"],r["n"]',"formal_term"),
    ("impact",'if op=="reselect" else','if False else',"reselect"),
    ("impact","generations[consumer]+=1","generations[consumer]+=0","replace_one_path"),
    ("impact",'states[k]="blocked" if failed','states[k]="blocked" if False',"retry"),
    ("impact",'waited=waited','waited=False',"revoke_waits"),
    ("impact",'if len(matches)>1','if len(matches)>2',"same_bytes"),
    ("impact",'return "needs_setup"','return "ready"',"no_declaration"),
    ("impact",'return "sample" if filters','return "value" if filters',"sample"),
    ("impact",'return "value"\n    if (diff','return "undecided"\n    if (diff',"figure_font"),
    ("check",'p["latest"]>p["base"]','p["latest"]>=p["base"]',"stale_base"),
    ("check",'entered=sorted(new.keys()-old.keys())','entered=[]',"member_added"),
    ("check",'sorted(set(groups)-set(c["plot_inputs"]["after"]))','[]',"group_filter"),
    ("check",'compare(cells[i],','compare(dict(cells[i],n=r["n"]),',"comparison_cell"),
    ("revision",'return any(a!=b and','return any(False and',"distinct_overlap"),
    ("revision",'or x==y==p==q or','or False or',"insertions"),
    ("revision",'recheck=withdrawn and bool(edits)','recheck=False',"half_kept"),
    ("revision",'meaning_changed=signs(x)!=signs(y)','meaning_changed=True',"negation"),
    ("revision",'sentence in current','True',"missing_anchor"),
    ("revision",'rejected and event in revisit','rejected',"new_caption"),
    ("revision",'if merge else result','if merge else ["changed"]',"render_identity"),
    ("claims",'x["estimand"] for x in r["reviewers"]}),shared','x["option"] for x in r["reviewers"]}),shared',"same_estimand"),
    ("claims",'status in ("pending","mixed_runs","conflict")','False',"secondary_swap"),
    ("claims",'else "supported"','else "missing"',"measurement_change"),
    ("claims",'if not primary:','if False:',"secondary_partial"),
    ("claims",'relative==(m[3]=="%")','True',"percent"),
    ("claims",'(y-x)*100/x','y-x',"relative_value"),
    ("claims",'return "no_value"\n    value=row','return 1.2\n    value=row',"not_estimable"),
    ("claims",'post_hoc=classification=="post_hoc"','post_hoc=True',"combination"),
    ("claims",'return "post_hoc","exploratory"','return "post_hoc","confirmatory"',"posthoc"),
]


class Mutation(unittest.TestCase):
    def test_kill(self):
        with tempfile.TemporaryDirectory() as tmp:
            folder=shutil.copytree(ROOT,Path(tmp)/"case",ignore=shutil.ignore_patterns("._*"))
            before=(folder/"expected.json").read_bytes()
            sys.path.insert(0,str(folder))
            names=("test_design","check","claims","impact","revision","schema","premises","records","contrasts")
            prior={k:sys.modules.pop(k) for k in names if k in sys.modules}
            try:
                import test_design
                test_design.Design.setUpClass()
                for name,old,new,test in CASES:
                    with self.subTest(defect=old,method=test):
                        path=folder/(name+".py")
                        src=path.read_text()
                        self.assertIn(old,src)
                        method="test_"+test
                        def trial():
                            return test_design.Design(method).run()
                        self.assertTrue(trial().wasSuccessful())
                        module=sys.modules[name]
                        path.write_text(src.replace(old,new,1))
                        try:
                            exec(compile(path.read_bytes(),str(path),"exec"),vars(module))
                            # check imports selected revision functions by name.
                            aliases={k:getattr(module,k) for k in vars(test_design.check)
                                     if name=="revision" and callable(getattr(module,k,None))}
                            with patch.dict(vars(test_design.check),aliases):
                                bad=trial()
                            self.assertTrue(bad.failures, bad.errors or "survived "+old)
                        finally:
                            path.write_text(src)
                            exec(compile(src,str(path),"exec"),vars(module))
                self.assertEqual(before,(folder/"expected.json").read_bytes())
                print("mutations",len(CASES))
            finally:
                sys.path.pop(0)
                for k in names:
                    sys.modules.pop(k,None)
                sys.modules.update(prior)


if __name__=="__main__":
    unittest.main()
