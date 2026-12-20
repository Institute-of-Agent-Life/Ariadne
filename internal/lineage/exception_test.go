package lineage

import (
	"strings"
	"testing"
)

func TestExceptionRules(t *testing.T) {
	for _, mode := range []string{"restore", "undeclared", "wrong_code", "wrong_rule", "unrestored", "wrong_weight", "pending", "pending_kept", "pending_positive"} {
		t.Run(mode, func(t *testing.T) {
			e := standard()
			if strings.HasPrefix(mode, "pending") {
				e.decl = strings.Replace(e.decl, `"label_version":"label_version"`, `"label_version":"label_version","label_state":"label_state"`, 1)
				e.members = strings.Replace(e.members, "label_version\n", "label_version,label_state\n", 1)
				e.members = strings.ReplaceAll(e.members, "v1,L\n", "v1,L,determined\n")
				key := second
				if mode == "pending_kept" {
					key = first
				}
				modified := strings.Replace(key, "L\n", "L,undetermined\n", 1)
				if mode != "pending_positive" {
					modified = strings.Replace(modified, ",1,A/g", ",0,A/g", 1)
				}
				e.members = strings.Replace(e.members, strings.TrimSuffix(key, "\n")+",determined\n", modified, 1)
			} else {
				if mode != "undeclared" {
					e.decl = strings.Replace(e.decl, `"schema":`, `"exceptions":[{"key":"r2","rule":"text","decision":"kept","reason_code":"exception_restore","note":"恢复"}],"schema":`, 1)
				}
				if mode != "unrestored" {
					e.members = strings.Replace(e.members, second, "r2,A,1,exception_restore,恢复,1,1,A/g01,r1,text,v1,L\n", 1)
					e.units = strings.Replace(e.units, ",50,1,2,", ",66.6666666667,2,3,", 1)
				}
				switch mode {
				case "wrong_code":
					e.members = strings.Replace(e.members, "exception_restore", "kept", 1)
				case "wrong_rule":
					e.members = strings.Replace(e.members, "r1,text", "r1,all", 1)
					e.decl = strings.Replace(e.decl, `"rules":{`, `"rules":{"all":{"label":"l","dedupe":"d","weights":"w","missing":"m","threshold":"t","restore":"r"},`, 1)
				case "wrong_weight":
					e.members = strings.Replace(e.members, "恢复,1,1", "恢复,2,1", 1)
				}
			}
			r := Open(e.run(t))
			u, err := r.Unit("A")
			check(t, err)
			want := "conflict"
			if mode == "restore" || mode == "pending" {
				want = "verified"
			}
			if u.Status != want {
				t.Fatalf("unit=%s want %s", u.Status, want)
			}
			v, err := r.Record("r2")
			check(t, err)
			if mode == "restore" && (v.Participates == nil || !*v.Participates || v.Stop != nil) {
				t.Fatal(v)
			}
			if mode == "pending" && !strings.Contains(v.PathUp[1].Label, "标签未定") {
				t.Fatal(v.PathUp)
			}
		})
	}
}
