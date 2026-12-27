package access

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// Which source answers for each kind of the journal.
var kindsOf = map[string]string{
	"library":    "source status passage claim alignment search screening review start idea direction",
	"rawdata":    "import batch schema row_meaning dataset product join window issue template",
	"coding":     "definition coding_set coding_log coding_suggestion identity identity_judgment",
	"ruleset":    "rule ruleset rule_list rule_effect rule_log_end rule_run rule_adoption rule_correction rule_suggestion similar audit_policy audit recheck",
	"measure":    "coding denominator undetermined_policy measurement measure_log measure_log_end measure_export measure_use upgrade upgrade_step leakcheck",
	"causal":     "construct measure model layout link fork experiment spec_grid",
	"design":     "design material analysis pilot unit_domain launch received alignment_map",
	"verify":     "snapshot protocol protocol_lock protocol_event criterion authorization reveal revision exposure order ref_token",
	"manuscript": "paper document annotation paper_claim mention paper_file comparison figure_card",
	"reasoning": "reasoning_rejection reasoning_evidence reasoning_reopening reasoning_confirmed reasoning_link reasoning_reopened reasoning_hypothesis " +
		"reasoning_event reasoning_explanation reasoning_finding reasoning_order reasoning_end product_group",
	"inventory": "inventory oldtable script_map",
	"suggest":   "suggestion",
	"explain":   "coverage",
	"decision":  "research_decision",
}

// Which source answers for each file or folder of the workspace that has no kind.
var foldersOf = map[string]string{
	"journal":         "intents",
	"runs":            "runs",
	"rawdata":         "captures records",
	"verify":          "sealed sealed-index",
	"simulate":        "simulations",
	"branch":          "proposals judgments authorizations adoptions sweeps void ledger refusals.jsonl quarantine code_changes",
	"jobs":            "jobs active pending events.jsonl drafts takeovers",
	"requests":        "requests http-requests preview-claims",
	"contrast":        "comparisons",
	"trial":           "trials comparisons",
	"decision":        "mainline decisions",
	"selection":       "selections",
	"session":         "sessions",
	"notes":           "notes",
	"agent":           "tasks channels",
	"assist":          "assist",
	"egress":          "egress",
	"ideas":           "ideas",
	"discussions":     "discussions discussion-releases",
	"policy":          "policy",
	"bundle":          "bundles",
	"layout":          "layouts",
	"night":           "night",
	"search-egress":   "search-egress",
	"library-uploads": "library-uploads",
	"core-requests":   "core-requests",
}

// Whatever nobody has to be asked about, because it does not make a file one that is
// needed. The permissions, the leases and what was erased do hold references. They are
// the records of all this themselves, and stay on purpose.
var aside = map[string]string{
	"access":           "the permissions, with what they are about",
	"access-ends":      "how the permissions end",
	"erasures":         "what was erased, with what the runs were made from",
	"leases":           "who is reading what",
	"budget":           "amounts",
	"tree-state":       "what was folded or seen, by the ids of nodes",
	"channel-settings": "where a model is, without any key",
	"library-scripts":  "answers of a made-up database. It stands for one outside of the workspace, and only for synthetic studies",
	"dispatch.lock":    "a lock",
	"core.lock":        "a lock",
	"core.json":        "where the core listens",
	"core.token":       "a key",
	"core.log":         "what the core printed",
}

// The other names of each package, which lie inside one of these folders, in a run or
// outside of the workspace.
var elsewhere = map[string]string{
	"access":     ".quarantine end.json file",
	"agent":      "out p04-c records.csv",
	"assist":     "a b credential evidence",
	"audit":      "audit.json evidence outputs support",
	"baseline":   "RECEIPTS.jsonl acceptance.json comparison.json evidence logs outputs",
	"branch":     ".files a b evidence manifest.json measurement.json outputs stderr stdout work",
	"budget":     "confirmed queue reservations",
	"bundle":     ".tmp-workspace RECEIPTS.jsonl bundle.json decision evidence gaps.json m p preview relocation.json scripts workspace",
	"causal":     "evidence output outputs support",
	"contrast":   "evidence",
	"decision":   "bundle.json",
	"design":     "assignment.csv attrition.csv files manifest.json received.csv units.csv",
	"egress":     "evidence",
	"estmodel":   "evidence levers.json model.json output outputs support",
	"explain":    "evidence input levers.json measurement.json out output outputs record_to_unit run.json support unit_to_sample",
	"groupcheck": "audit.json evidence input levers.json manifest.json out output support timing.json",
	"hostprobe":  "plist",
	"inventory":  "audit.json evidence output outputs support",
	"jobs":       "application ariadne bundle.json pending.json text",
	"layout":     ".lock conflicts copy envs feedback.jsonl pending.json presets presets.jsonl settings",
	"library":    "arrivals.jsonl arrivals.lock arrivals.seal.json files start text",
	"lineage":    "evidence outputs",
	"manuscript": "incoming output word x",
	"measure":    "RECEIPTS.jsonl run.json sets target",
	"model":      "application",
	"origins":    "batches evidence logs",
	"rawdata":    "DD MM N YYYY batches files",
	"reasoning":  "files model.json order.jsonl output support",
	"refs":       ".lock bindings evidence incoming open start",
	"ruleset":    "rule-proposals rule-scripts rule_adoption",
	"serve":      "RECEIPTS.jsonl acceptance anchors application code-changes code-grants grant-objects selection.json session",
	"session":    "activity.jsonl breakpoints pending.json repair.json session.lock",
	"simulate":   ".run.lock manifest.json output reps results study team terms.json usage.jsonl work",
	"specdiff":   "evidence",
	"tree":       "claim direction passage",
	"trial":      "adoption correct decision end evidence revision revisions start",
	"trust":      "RECEIPTS.jsonl audit.json output outputs support",
	"verify":     "files ledger.json rows.json",
	"versionfs":  "conflicts",
	"yuki":       "application client",
	"yukitest":   "application",
}

// pathNames finds the names with which the code of the product can begin a path, by
// package. The functions for files are called with one, whatever it looks like. They may
// also be called with a constant, or a variable that the same function sets to a text,
// and no further than that is anything followed. Any other text with a slash in it counts
// unless it looks like the name of a schema or like no name at all. So there are names of
// other things among them.
//
// A new folder of the workspace with the name of one that lies inside another folder of
// the same package goes unnoticed.
func pathNames(t *testing.T, dirs ...string) map[string]map[string]bool {
	name := regexp.MustCompile(`^\.?[A-Za-z0-9][A-Za-z0-9._-]*$`)
	likely := regexp.MustCompile(`^\.?[A-Za-z][A-Za-z0-9_-]*(\.[A-Za-z0-9_-]+)*$`)
	reads := regexp.MustCompile(`^(Join|Mkdir|MkdirAll|RemoveAll|Link|WalkDir|OpenRoot|WriteFile|ReadFile|OpenFile|Create|Open|Rename|Lstat|Stat|ReadDir|Names|Name|File|Read|Publish|Studies|Dir|dir|folder|Sync|Lock|Share|Tree|CleanTree|Clean|History|Keep|Kept)$`)
	says := regexp.MustCompile(`(?i)(dir|folder|file|name|log|lock)$`)
	out, consts, asked := map[string]map[string]bool{}, map[string]string{}, map[string]bool{}
	add := func(pkg, text string, used bool) {
		first, _, deep := strings.Cut(strings.TrimPrefix(text, "workspace/"), "/")
		if used && !name.MatchString(first) || !used && (!deep || !likely.MatchString(first) || strings.HasPrefix(first, "ariadne.")) {
			return
		}
		if out[pkg] == nil {
			out[pkg] = map[string]bool{}
		}
		out[pkg][first] = true
	}
	text := func(x ast.Expr) (string, bool) {
		l, ok := ast.Unparen(x).(*ast.BasicLit)
		if !ok || l.Kind != token.STRING {
			return "", false
		}
		s, _ := strconv.Unquote(l.Value)
		return s, true
	}
	for _, dir := range dirs {
		must(t, filepath.WalkDir(dir, func(file string, d fs.DirEntry, err error) error {
			if err == nil && d.IsDir() && d.Name() == "testdata" {
				return filepath.SkipDir
			}
			if err != nil || d.IsDir() || filepath.Ext(file) != ".go" || strings.HasSuffix(file, "_test.go") || strings.HasPrefix(d.Name(), "._") {
				return err
			}
			tree, err := parser.ParseFile(token.NewFileSet(), file, nil, 0)
			if err != nil {
				return err
			}
			pkg := tree.Name.Name
			set, used := map[*ast.Object][]string{}, map[*ast.Object]bool{}
			assign := func(names, values []ast.Expr) {
				for i, x := range values {
					id, ok := names[min(i, len(names)-1)].(*ast.Ident)
					if s, is := text(x); is && ok && id.Obj != nil && len(names) == len(values) {
						set[id.Obj] = append(set[id.Obj], s)
					}
				}
			}
			for _, d := range tree.Decls { // only these can be seen from another file
				d, ok := d.(*ast.GenDecl)
				for i := 0; ok && i < len(d.Specs); i++ {
					v, ok := d.Specs[i].(*ast.ValueSpec)
					for j := 0; ok && len(v.Names) == len(v.Values) && j < len(v.Names); j++ {
						if s, ok := text(v.Values[j]); ok {
							consts[pkg+" "+v.Names[j].Name] = s
						}
					}
				}
			}
			ast.Inspect(tree, func(n ast.Node) bool {
				switch n := n.(type) {
				case *ast.ImportSpec:
					return false
				case *ast.BasicLit:
					if s, ok := text(n); ok {
						add(pkg, s, false)
					}
				case *ast.AssignStmt:
					assign(n.Lhs, n.Rhs)
				case *ast.ValueSpec:
					names := []ast.Expr{}
					for i, id := range n.Names {
						names = append(names, id)
						if len(n.Names) != len(n.Values) {
							continue
						}
						if s, ok := text(n.Values[i]); ok && says.MatchString(id.Name) {
							add(pkg, s, true)
						}
					}
					assign(names, n.Values)
				case *ast.CallExpr:
					called, of := "", ast.Unparen(n.Fun)
					switch f := of.(type) { // the types that it is called for
					case *ast.IndexExpr:
						of = ast.Unparen(f.X)
					case *ast.IndexListExpr:
						of = ast.Unparen(f.X)
					}
					switch f := of.(type) {
					case *ast.SelectorExpr:
						called = f.Sel.Name
					case *ast.Ident:
						called = f.Name
					}
					if !reads.MatchString(called) {
						return true
					}
					for _, x := range n.Args {
						if s, ok := text(x); ok {
							add(pkg, s, true)
						}
						x = ast.Unparen(x)
						sum, joined := x.(*ast.BinaryExpr)
						for ; joined; sum, joined = x.(*ast.BinaryExpr) {
							x = ast.Unparen(sum.X)
						}
						if s, ok := text(x); ok && strings.Contains(s, "/") {
							add(pkg, s, true)
						}
						if id, ok := x.(*ast.Ident); ok && id.Obj != nil {
							used[id.Obj] = true
						} else if ok {
							asked[pkg+" "+id.Name] = true
						}
					}
				}
				return true
			})
			for id := range used {
				for _, s := range set[id] {
					add(pkg, s, true)
				}
			}
			return nil
		}))
	}
	for id := range asked { // by its name, where another file of the package says what that is
		if s, ok := consts[id]; ok {
			pkg, _, _ := strings.Cut(id, " ")
			add(pkg, s, true)
		}
	}
	return out
}

// A name counts however it is spelled.
func TestS01_R18_08_PathNames(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	text := `package jobs

const schema, kept = "ariadne.jobs/v1", "ariadne.kept"

func f() {
	r.MkdirAll("reports.v2", 0700)
	r.MkdirAll("Evidence", 0700)
	r.ReadFile("Notes.V3/x")
	r.MkdirAll("2026.Q4", 0700)
	r.Create("1reports/" + id)
	r.MkdirAll("ariadne.Reports2", 0700)
	place := "3rd.place"
	r.Mkdir(place, 0700)
	var where = "4th"
	r.Mkdir(where, 0700)
	r.Mkdir(kept, 0700)
	r.Mkdir(far, 0700)
	fs.WalkDir(r.FS(), "7.walked", visit)
	r.Link("8linked", ("9.brackets"))
	r.RemoveAll("10gone")
	versionfs.History[T](r, "11.history")
	versionfs.History[K, V](r, "13.both")
	unit := "5 of them"
	r.Mkdir(unit, 0700)
	print("ariadne.jobs/v2", "7/8", "plain")
}

func g() { place := "elsewhere"; print(place) }
`
	must(t, os.WriteFile(filepath.Join(dir, "a.go"), []byte(text), 0600))
	must(t, os.WriteFile(filepath.Join(dir, "b.go"), []byte("package jobs\n\nconst far = \"6far\"\n\nfunc h() { const far = \"12hidden\"; print(far) }\n"), 0600))
	want := []string{"10gone", "11.history", "13.both", "1reports", "2026.Q4", "3rd.place", "4th", "6far", "7.walked", "8linked", "9.brackets", "Evidence", "Notes.V3", "ariadne.Reports2", "ariadne.kept", "reports.v2"}
	if got := slices.Sorted(maps.Keys(pathNames(t, dir)["jobs"])); !slices.Equal(got, want) {
		t.Error(got)
	}
}

// A kind or a folder that no source answers for would count as one that nobody needs.
// So each new one has to be given to a source, or named as one that holds nothing.
func TestS01_R18_08_NeededIsAll(t *testing.T) {
	t.Parallel()
	places, tops := refs.Places(), map[string]bool{}
	given, answers := []string{}, map[string]bool{}
	for source, list := range kindsOf {
		answers[source] = true
		given = append(given, strings.Fields(list)...)
	}
	slices.Sort(given)
	if want := slices.Sorted(maps.Keys(places)); !slices.Equal(given, want) {
		t.Errorf("kinds with a source:\n%q\nall kinds:\n%q", given, want)
	}
	for _, top := range places {
		tops[top] = true
	}
	for source, list := range foldersOf {
		answers[source] = true
		for _, name := range strings.Fields(list) {
			tops[name] = true
		}
	}
	for name := range aside {
		tops[name] = true
	}
	for source := range answers {
		if !slices.Contains(Needed, source) {
			t.Errorf("%s has files, and nobody has to ask it", source)
		}
	}
	for _, source := range Needed {
		if !answers[source] {
			t.Errorf("%s answers for nothing", source)
		}
	}
	found := pathNames(t, "..", "../../cmd")
	for _, in := range slices.Sorted(maps.Keys(found)) {
		rest := []string{}
		for _, name := range slices.Sorted(maps.Keys(found[in])) {
			if !tops[name] {
				rest = append(rest, name)
			}
		}
		if got := strings.Join(rest, " "); got != elsewhere[in] {
			t.Errorf("%q: %q, want %q", in, got, elsewhere[in])
		}
	}
}
