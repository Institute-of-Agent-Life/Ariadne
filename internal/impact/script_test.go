package impact

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

type pair struct {
	name, old, new, want string
}

// want is what a researcher reads: the only class, or that it is open.
func answer(v Verdict) string {
	if v.State == Undecided {
		return "undecided"
	}
	out := []string{}
	for _, c := range v.Classes {
		out = append(out, string(c))
	}
	return strings.Join(out, "+")
}

func between(name, old, new string) Verdict {
	return CompareScripts(Script{name, []byte(old)}, Script{name, []byte(new)})
}

func check(t *testing.T, file string, list []pair) {
	t.Helper()
	for _, x := range list {
		t.Run(x.name, func(t *testing.T) {
			for _, side := range [][2]string{{x.old, x.new}, {x.new, x.old}} {
				v := between(file, side[0], side[1])
				if got := answer(v); got != x.want {
					t.Errorf("%q → %q: %s, want %s: %+v", side[0], side[1], got, x.want, v.Basis)
				}
				if len(v.Basis) == 0 || v.Classes == nil {
					t.Errorf("no reason: %+v", v)
				}
				for _, b := range v.Basis {
					if b.Part == "" || b.Rule == "" || b.Reason == "" {
						t.Errorf("empty reason: %+v", b)
					}
				}
			}
		})
	}
}

// far is a first line that puts the second one far from the start of the file.
var far = strings.Repeat("#", 4096)

var pythonPairs = []pair{
	{"comment", "x = 1 # a\n", "x = 1 # b\n", "cosmetic"},
	{"comment added", "x = 1\n", "x = 1  # b\n", "cosmetic"},
	{"comment line and empty lines", "x = 1\ny = 2\n", "# a\n\nx = 1\n   # b\n\n\ny = 2\n", "cosmetic"},
	{"value", "x = 1 # a\n", "x = 2 # a\n", "value"},
	{"mark in a string", "s = '#' # a\n", "s = '#' # b\n", "cosmetic"},
	{"text after a mark in a string", "s = '# a'\n", "s = '# b'\n", "value"},
	{"triple quotes", "s = '''\n# a\n''' # c\n", "s = '''\n# a\n''' # d\n", "cosmetic"},
	{"mark in triple quotes", "s = '''\n# a\n'''\n", "s = '''\n# b\n'''\n", "value"},
	{"empty line in triple quotes", "s = '''a\nb'''\n", "s = '''a\n\nb'''\n", "value"},
	{"quote in triple quotes", "s = \"\"\"a\"b\"\"\" # c\n", "s = \"\"\"a\"b\"\"\" # d\n", "cosmetic"},
	{"escaped quote", "s = 'a\\'# b'\n", "s = 'a\\'# c'\n", "value"},
	{"raw string keeps the quote", "s = r'a\\'# b'\n", "s = r'a\\'# c'\n", "value"},
	{"raw string", "s = r'a\\n' # b\n", "s = r'a\\n' # c\n", "cosmetic"},
	{"prefix", "s = Rb'a' # b\n", "s = Rb'a' # c\n", "cosmetic"},
	{"prefix changes", "s = r'a'\n", "s = 'a'\n", "value"},
	{"unknown prefix", "s = ur'a' # b\n", "s = ur'a' # c\n", "undecided"},
	{"formatted string", "s = f'{x:#x} # {y!r:>{w}}' # a\n", "s = f'{x:#x} # {y!r:>{w}}' # b\n", "cosmetic"},
	{"expression in a formatted string", "s = f'{x + 1}'\n", "s = f'{x + 2}'\n", "value"},
	{"space in a formatted string", "s = f'{x} '\n", "s = f'{x}  '\n", "value"},
	{"quote within an expression", "s = f'{d[\"#\"]}' # a\n", "s = f'{d[\"#\"]}' # b\n", "cosmetic"},
	{"same quote within an expression", "s = f'{d['# a']}'\n", "s = f'{d['# b']}'\n", "value"},
	{"doubled braces", "s = f'{{#{{' # a\n", "s = f'{{#{{' # b\n", "cosmetic"},
	{"comment in a formatted string", "s = f'''{x # a\n}'''\n", "s = f'''{x # b\n}'''\n", "undecided"},
	{"line end in a formatted string", "s = f'{x\n}' # a\n", "s = f'{x\n}' # b\n", "undecided"},
	{"line end in the expression of a long one", "s = f'''{x\n}''' # a\n", "s = f'''{x\n}''' # b\n", "cosmetic"},
	{"brace left open", "s = f'{x' # a\n", "s = f'{x' # b\n", "undecided"},
	{"space between tokens", "x=f(1,2)\n", "x = f( 1, 2 )\n", "cosmetic"},
	{"space within an operator", "x = a ** b\n", "x = a * * b\n", "value"},
	{"number touches a word", "x = 1if y else 2 # a\n", "x = 1if y else 2 # b\n", "undecided"},
	{"numbers", "x = [0xFF, 1_000, 1e-5, .5j, 0] # a\n", "x = [0xFF, 1_000, 1e-5, .5j, 0] # b\n", "cosmetic"},
	{"not a number", "x = 0X # a\n", "x = 0X # b\n", "undecided"},
	{"lines within brackets", "x = f(1,\n  2)\n", "x = f(1, # a\n\n      2\n )\n", "cosmetic"},
	{"line without brackets", "x = 1\n+ 2\n", "x = (1\n+ 2)\n", "value"},
	{"continued line", "x = 1 + \\\n 2 # a\n", "x = 1 + 2\n", "cosmetic"},
	{"lines joined", "x = 1\n-y\n", "x = 1 \\\n-y\n", "value"},
	{"continued line within a comment", "x = 1 # a\ny = 2\n", "x = 1 # a \\\ny = 2\n", "cosmetic"},
	{"continued at the start of a line", "if a:\n  \\\n  x = 1 # a\n", "if a:\n  \\\n  x = 1 # b\n", "undecided"},
	{"space after a continuation", "x = 1 + \\ \n 2 # a\n", "x = 1 + \\ \n 2 # b\n", "undecided"},
	{"statement leaves a block", "if a:\n x=1\n y=2\n", "if a:\n x=1\ny=2\n", "value"},
	{"comment in a block", "if a:\n x=1\n y=2\n", "if a:\n x=1\n# a\n y=2\n", "cosmetic"},
	{"width of a block", "if a:\n x=1\n", "if a:\n    x=1\n", "undecided"},
	{"tab and spaces", "if a:\n        x=1\n\ty=2 # a\n", "if a:\n        x=1\n\ty=2 # b\n", "undecided"},
	{"wrong indentation", "if a:\n    x=1\n  y=2 # a\n", "if a:\n    x=1\n  y=2 # b\n", "undecided"},
	{"deeper by one measure only", "if a:\n        if b:\n\t\tx=1 # a\n", "if a:\n        if b:\n\t\tx=1 # b\n", "undecided"},
	{"encoding", "# coding: utf-8\nx=1\n", "# coding: latin-1\nx=1\n", "undecided"},
	{"encoding stays", "# coding: latin-1\nx='\xe9' # a\n", "# coding: latin-1\nx='\xe9' # b\n", "cosmetic"},
	{"encoding moves out of reach", "#\n# coding: latin-1\nx=1\n", "#\n#\n# coding: latin-1\nx=1\n", "undecided"},
	{"encoding below the second line", "x=1\n\n# coding: latin-1\n", "x=1\n\n# coding: utf-8\n", "cosmetic"},
	{"encoding below code", "x=1\n# coding: latin-1\n", "x=1\n# coding: utf-8\n", "cosmetic"},
	{"encoding declared in other words", "# coding: utf-8\nx=1\n", "# -*- coding: utf-8 -*-\nx=1\n", "undecided"},
	{"encoding no longer declared", "# coding: utf-8\nx=1\n", "x=1\n", "undecided"},
	{"unknown encoding", "# coding: x-none\nx=1 # a\n", "# coding: x-none\nx=1 # b\n", "undecided"},
	{"ascii with other bytes", "# coding: ascii\nx='é' # a\n", "# coding: ascii\nx='é' # b\n", "undecided"},
	{"invalid text", "x='\xff' # a\n", "x='\xff' # b\n", "undecided"},
	{"BOM", "x=1\n", "\ufeffx=1\n", "undecided"},
	{"BOM on both sides", "\ufeffx=1 # a\n", "\ufeffx=1 # b\n", "cosmetic"},
	{"BOM against the encoding", "\ufeff# coding: latin-1\nx=1 # a\n", "\ufeff# coding: latin-1\nx=1 # b\n", "undecided"},
	{"line ends", "x=1\ny=2\n", "x=1\r\ny=2\r\n", "undecided"},
	{"windows lines", "x=1 # a\r\ny=2\r\n", "x=1 # b\r\ny=2\r\n", "cosmetic"},
	{"mixed line ends", "x=1 # a\r\ny=2\n", "x=1 # b\r\ny=2\n", "undecided"},
	{"lone carriage return", "x=1 # a\ry=2\n", "x=1 # b\ry=2\n", "undecided"},
	{"form feed", "if a:\n x=1\n\f y=2 # a\n", "if a:\n x=1\n\f y=2 # b\n", "undecided"},
	{"zero width space", "x\u200b=1 # a\n", "x\u200b=1 # b\n", "undecided"},
	{"zero width space in a comment", "x=1 # a\n", "x=1 # a\u200b\n", "undecided"},
	{"reversed text in a comment", "x=1 # a\n", "x=1 # \u202ea\n", "undecided"},
	{"zero width space in a string", "s='\u200b' # a\n", "s='\u200b' # b\n", "cosmetic"},
	{"names in Chinese", "样本 = 1 # a\n", "样本 = 1 # b\n", "cosmetic"},
	{"another spelling of a function", "ｅｖａｌ(s) # a\n", "ｅｖａｌ(s) # b\n", "undecided"},
	{"shebang", "#!/usr/bin/python\nx=1\n", "#!/usr/bin/python3\nx=1\n", "undecided"},
	{"shebang stays", "#!/usr/bin/python\nx=1\n", "#!/usr/bin/python\nx=1 # a\n", "cosmetic"},
	{"cell", "# %% a\nx=1\n", "# %% b\nx=1\n", "undecided"},
	{"cell moves", "# %%\nx=1\ny=2\n", "x=1\n# %%\ny=2\n", "undecided"},
	{"share in a comment", "x=1 # % a\n", "x=1 # % b\n", "cosmetic"},
	{"report option", "#| echo: true\nx=1\n", "#| echo: false\nx=1\n", "undecided"},
	{"magic", "# %matplotlib inline\nx=1\n", "# %matplotlib agg\nx=1\n", "undecided"},
	{"compiler option", "# cython: cdivision=True\nx=1\n", "# cython: cdivision=False\nx=1\n", "undecided"},
	{"dependencies", "# /// script\n# dependencies = ['a<2']\n# ///\nx=1\n", "# /// script\n# dependencies = ['a<3']\n# ///\nx=1\n", "undecided"},
	{"dependencies stay", "# /// script\n# dependencies = ['a<2']\n# ///\n# a\nx=1\n", "# /// script\n# dependencies = ['a<2']\n# ///\n# b\nx=1\n", "cosmetic"},
	{"docstring", "def f():\n  'a'\n  return 1\n", "def f():\n  'b'\n  return 1\n", "undecided"},
	{"docstring added", "x=1\n", "'''a'''\nx=1\n", "undecided"},
	{"docstring stays", "'''a'''\nx=1 # a\n", "'''a'''\nx=1 # b\n", "cosmetic"},
	{"docstring and code", "'''a'''\nx=1\n", "'''b'''\nx=2\n", "value"},
	{"eval", "eval(s)\n", "eval(s) # a\n", "undecided"},
	{"eval in brackets", "(eval)(s)\n", "(eval)(s) # a\n", "undecided"},
	{"eval and code", "x=eval(s)\n", "x=eval(t)\n", "undecided"},
	{"eval in a formatted string", "x=f'{eval(s)}'\n", "x=f'{eval(s)}' # a\n", "undecided"},
	{"eval in a nested string", "x=f'{f\"{eval(s)}\"}'\n", "x=f'{f\"{eval(s)}\"}' # a\n", "undecided"},
	{"eval by name", "g=getattr(b,'eval')\n", "g=getattr(b,'eval') # a\n", "undecided"},
	{"eval in a comment", "x=1 # eval(s)\n", "x=1 # eval(t)\n", "cosmetic"},
	{"eval as text", "x='eval(s)'\n", "x='eval(s)' # a\n", "cosmetic"},
	{"exec", "exec(s)\n", "exec(s) # a\n", "undecided"},
	{"compile", "compile(s,'a','exec')\n", "compile(s,'a','exec') # a\n", "undecided"},
	{"compiled pattern", "p=re.compile('#')\n", "p=re.compile('#') # a\n", "cosmetic"},
	{"another compile", "p=ast.compile('#')\n", "p=ast.compile('#') # a\n", "undecided"},
	{"source by reflection", "s=inspect.getsource(f)\n", "s=inspect.getsource(f) # a\n", "undecided"},
	{"line number", "n=e.__traceback__.tb_lineno\n", "# a\nn=e.__traceback__.tb_lineno\n", "undecided"},
	{"line number in a format", "f='%(lineno)d'\n", "# a\nf='%(lineno)d'\n", "undecided"},
	{"own file", "s=open(__file__).read()\n", "s=open(__file__).read() # a\n", "undecided"},
	{"own directory", "d=Path(__file__).resolve().parent\n", "d=Path(__file__).resolve().parent # a\n", "cosmetic"},
	{"own directory by function", "d=os.path.dirname(os.path.abspath(__file__))\n", "d=os.path.dirname(os.path.abspath(__file__)) # a\n", "cosmetic"},
	{"own path", "d=os.path.abspath(__file__)\n", "d=os.path.abspath(__file__) # a\n", "undecided"},
	{"own path resolved", "d=Path(__file__).resolve()\n", "d=Path(__file__).resolve() # a\n", "undecided"},
	{"own name", "s=open('case.py')\n", "s=open('case.py') # a\n", "undecided"},
	{"another name", "s=open('other.py')\n", "s=open('other.py') # a\n", "cosmetic"},
	{"all scripts", "s=glob('*.py')\n", "s=glob('*.py') # a\n", "undecided"},
	{"own name as argument", "s=open(sys.argv[0])\n", "s=open(sys.argv[0]) # a\n", "undecided"},
	{"argument", "s=open(sys.argv[1])\n", "s=open(sys.argv[1]) # a\n", "cosmetic"},
	{"choice of observations", "keep = x > 0\n", "keep = x > 1\n", "sample"},
	{"choice and value", "keep = x > 0\ny = 1\n", "keep = x > 1\ny = 2\n", "sample+value"},
	{"word for a choice in a comment", "x = 0 # keep\n", "x = 1 # keep\n", "value"},
	{"word for a choice in a string", "s='keep';x=y>0\n", "s='keep';x=y>1\n", "value"},
	{"brackets", "x = (1 # a\n", "x = (1 # b\n", "undecided"},
	{"brackets crossed", "x = (1] # a\n", "x = (1] # b\n", "undecided"},
	{"string left open", "x = 'a # a\n", "x = 'a # b\n", "undecided"},
	{"string over a line end", "x = 'a\n# b'\n", "x = 'a\n# c'\n", "undecided"},
	{"old python", "print `x` # a\n", "print `x` # b\n", "undecided"},
	{"BOM against one spelling", "\ufeff# coding: utf-8\nx=1\n", "\ufeff# coding: utf8\nx=1\n", "undecided"},
	{"BOM with a spelling that Python takes", "\ufeff# coding: UTF_8\nx=1 # a\n", "\ufeff# coding: UTF_8\nx=1 # b\n", "cosmetic"},
	{"spelling without a BOM", "# coding: utf8\nx=1 # a\n", "# coding: utf8\nx=1 # b\n", "cosmetic"},
	{"BOM against a declaration far out", "\ufeff" + far + "\n# coding: utf-8\nx=1\n", "\ufeff" + far + "\n# coding: utf8\nx=1\n", "undecided"},
	{"declaration far out in other words", far + "\n# coding: utf-8\nx=1\n", far + "\n# coding: utf8\nx=1\n", "undecided"},
	{"declaration far out comes", far + "\nx=1\n", far + "\n# coding: utf-8\nx=1\n", "undecided"},
	{"declaration far out stays", far + "\n# coding: utf-8\nx=1 # a\n", far + "\n# coding: utf-8\nx=1 # b\n", "cosmetic"},
	{"shebang below an empty line", "#!/usr/bin/python\nx=1\n", "\n#!/usr/bin/python\nx=1\n", "undecided"},
	{"shebang behind a space", "#!/usr/bin/python\nx=1\n", " #!/usr/bin/python\nx=1\n", "undecided"},
	{"type", "x=1 # type: int\n", "x=1 # type: str\n", "undecided"},
	{"type without spaces", "x=1 #type:int\n", "x=1\n", "undecided"},
	{"type stays", "x=1 # type: int\ny=2 # a\n", "x=1 # type: int\n\ny=2 # b\n", "cosmetic"},
	{"type on the next line", "x=1 # type: int\n", "x=1\n# type: int\n", "undecided"},
	{"error ignored", "x=1 # type: ignore\n", "x=1\n", "undecided"},
	{"error ignored in another line", "x=f(1, # type: ignore\n 2)\n", "x=f(1,\n # type: ignore\n 2)\n", "undecided"},
	{"error ignored in a longer line", "x=f(1,\n 2) # type: ignore\n", "x=f(1, 2) # type: ignore\n", "undecided"},
	{"word that is no type", "x=1 # a type: int\n", "x=1 # a type: str\n", "cosmetic"},
	{"empty line in the dependencies", "# /// script\n# dependencies = []\n# ///\nx=1\n", "# /// script\n\n# dependencies = []\n# ///\nx=1\n", "undecided"},
	{"dependencies behind a space", "# /// script\n# ///\nx=1\n", " # /// script\n# ///\nx=1\n", "undecided"},
	{"report option apart from its cell", "# %%\n#| echo: false\nx=1\n", "# %%\n# a\n#| echo: false\nx=1\n", "undecided"},
	{"comment before a cell", "# %%\nx=1\n", "# a\n# %%\nx=1\n", "undecided"},
	{"own name as argument in a formatted string", "print(f'{open(sys.argv[0]).read()}')\n", "print(f'{open(sys.argv[0]).read()}') # a\n", "undecided"},
	{"own name in a nested string", "print(f'{f\"{open(sys.argv[0]).read()}\"}')\n", "print(f'{f\"{open(sys.argv[0]).read()}\"}') # a\n", "undecided"},
	{"argument in a formatted string", "print(f'{sys.argv[1]!r:>{n}}')\n", "print(f'{sys.argv[1]!r:>{n}}') # a\n", "cosmetic"},
	{"own file in a formatted string", "print(f'{open(__file__).read()}')\n", "print(f'{open(__file__).read()}') # a\n", "undecided"},
	{"own directory in a formatted string", "p=f'{os.path.dirname(__file__)}/a'\n", "p=f'{os.path.dirname(__file__)}/a' # a\n", "cosmetic"},
	{"eval by name in a formatted string", "x=f\"{getattr(b, 'eval')(s)}\"\n", "x=f\"{getattr(b, 'eval')(s)}\" # a\n", "undecided"},
	{"compiled pattern in a formatted string", "x=f'{re.compile(s)}'\n", "x=f'{re.compile(s)}' # a\n", "cosmetic"},
	{"all arguments", "s=open(next(iter(sys.argv)))\n", "s=open(next(iter(sys.argv))) # a\n", "undecided"},
	{"arguments from the first", "a=sys.argv[:1]\n", "a=sys.argv[:1] # a\n", "undecided"},
	{"number of arguments", "n=len(sys.argv)\n", "n=len(sys.argv) # a\n", "cosmetic"},
	{"arguments after the first", "main(sys.argv[1:])\n", "main(sys.argv[1:]) # a\n", "cosmetic"},
	{"word for a choice in a formatted string", "x=f'{keep(1)}'\n", "x=f'{keep(2)}'\n", "value"},
	{"arguments from the last", "s=open(sys.argv[-1])\n", "s=open(sys.argv[-1]) # a\n", "undecided"},
	{"arguments of a function", "p.parse_args(argv)\n", "p.parse_args(argv) # a\n", "undecided"},
	{"arguments as they came", "s=open(sys.orig_argv[1])\n", "s=open(sys.orig_argv[1]) # a\n", "undecided"},
	{"arguments by their name", "from sys import argv\nprint(f'{open(next(iter(argv))).read()[-2]}') # 1\n", "from sys import argv\nprint(f'{open(next(iter(argv))).read()[-2]}') # 2\n", "undecided"},
	{"arguments of another name for the module", "import sys as s\nf(s.argv) # 1\n", "import sys as s\nf(s.argv) # 2\n", "undecided"},
	{"argument of another name for the module", "f(s.argv[1])\n", "f(s.argv[1]) # a\n", "undecided"},
	{"argument without the module", "f(argv[1:])\n", "f(argv[1:]) # a\n", "undecided"},
	{"number in another writing", "f(sys.argv[1_0])\n", "f(sys.argv[1_0]) # a\n", "undecided"},
	{"number in brackets", "f(sys.argv[(0)])\n", "f(sys.argv[(0)]) # a\n", "undecided"},
	{"number not in digits", "f(sys.argv[0x0])\n", "f(sys.argv[0x0]) # a\n", "undecided"},
	{"number by calculation", "f(sys.argv[1-1])\n", "f(sys.argv[1-1]) # a\n", "undecided"},
	{"arguments backwards", "f(sys.argv[1::-1][-1])\n", "f(sys.argv[1::-1][-1]) # a\n", "undecided"},
	{"arguments up to one", "f(sys.argv[1:3])\n", "f(sys.argv[1:3]) # a\n", "undecided"},
	{"arguments with a step in a formatted string", "x=f'{sys.argv[1::-1]}'\n", "x=f'{sys.argv[1::-1]}' # a\n", "undecided"},
	{"arguments after the first in a formatted string", "x=f'{sys.argv[1:]}{len(sys.argv)}'\n", "x=f'{sys.argv[1:]}{len(sys.argv)}' # a\n", "cosmetic"},
	{"arguments looked up", "f(getattr(sys,'argv'))\n", "f(getattr(sys,'argv')) # a\n", "undecided"},
	{"length of more", "f(len(sys.argv + x))\n", "f(len(sys.argv + x)) # a\n", "undecided"},
	{"length by another", "f(m.len(sys.argv))\n", "f(m.len(sys.argv)) # a\n", "undecided"},
	{"cell of text", "# %% [markdown]\n# a\nx=1\n", "# %% [markdown]\n# b\nx=1\n", "undecided"},
	{"empty line in a cell", "# %%\nx=1\ny=2\n", "# %%\nx=1\n\ny=2\n", "undecided"},
	{"cell and code", "# %%\nx=1\n", "# %%\nx=2\n", "value"},
	{"cell of a notebook", "# In[1]:\nx=1 # a\n", "# In[1]:\nx=1 # b\n", "undecided"},
	{"cell of a notebook comes", "x=1\n", "# In[ ]:\nx=1\n", "undecided"},
	{"report option below a comment", "#| eval: false\nprint(42)\n", "# a\n#| eval: false\nprint(42)\n", "undecided"},
	{"encoding behind a tab", " # coding: latin-1\nx=1\n", "\t# coding: latin-1\nx=1\n", "cosmetic"},
	{"word In in a comment", "x=1 # In a\n", "x=1 # In b\n", "cosmetic"},
	{"argument of a longer name", "f(os.sys.argv[1])\n", "f(os.sys.argv[1]) # a\n", "undecided"},
	{"arguments of a longer name", "f(pkg.sys.argv[1:])\n", "f(pkg.sys.argv[1:]) # a\n", "undecided"},
	{"argument of a longer name in a formatted string", "x=f'{os.sys.argv[1]}'\n", "x=f'{os.sys.argv[1]}' # a\n", "undecided"},
	{"arguments of a longer name in a formatted string", "x=f'{pkg.sys.argv[1:]}'\n", "x=f'{pkg.sys.argv[1:]}' # a\n", "undecided"},
	{"mark <codecell>", "x=1\n# <codecell>\nx=2\n", "x=1\nx=2\n", "undecided"},
	{"comment beside <codecell>", "# <codecell>\n# a\nx=1\n", "# <codecell>\n# b\nx=1\n", "undecided"},
	{"mark <markdowncell>", "x=1\n# <markdowncell>\nx=2\n", "x=1\nx=2\n", "undecided"},
	{"comment beside <markdowncell>", "# <markdowncell>\n# a\nx=1\n", "# <markdowncell>\n# b\nx=1\n", "undecided"},
	{"mark <rawcell>", "x=1\n# <rawcell>\nx=2\n", "x=1\nx=2\n", "undecided"},
	{"comment beside <rawcell>", "# <rawcell>\n# a\nx=1\n", "# <rawcell>\n# b\nx=1\n", "undecided"},
	{"mark <plaintextcell>", "x=1\n# <plaintextcell>\nx=2\n", "x=1\nx=2\n", "undecided"},
	{"comment beside <plaintextcell>", "# <plaintextcell>\n# a\nx=1\n", "# <plaintextcell>\n# b\nx=1\n", "undecided"},
	{"mark <htmlcell>", "x=1\n# <htmlcell>\nx=2\n", "x=1\nx=2\n", "undecided"},
	{"comment beside <htmlcell>", "# <htmlcell>\n# a\nx=1\n", "# <htmlcell>\n# b\nx=1\n", "undecided"},
	{"mark <headingcell level=1>", "x=1\n# <headingcell level=1>\nx=2\n", "x=1\nx=2\n", "undecided"},
	{"comment beside <headingcell level=1>", "# <headingcell level=1>\n# a\nx=1\n", "# <headingcell level=1>\n# b\nx=1\n", "undecided"},
	{"one mark for another", "x=1\n# <codecell>\nx=2\n# <codecell>\nprint(x)\n", "x=1\n# <markdowncell>\nx=2\n# <codecell>\nprint(x)\n", "undecided"},
	{"word in marks in a comment", "x=1 # <cell> a\n", "x=1 # <cell> b\n", "cosmetic"},
	{"comment read as help", "import pydoc\n# a\ndef f(): return 3\nprint(pydoc.getdoc(f))\n", "import pydoc\n# b\ndef f(): return 3\nprint(pydoc.getdoc(f))\n", "undecided"},
	{"comment read as help by another call", "import pydoc\n# a\ndef f(): return 3\nprint(pydoc.render_doc(f))\n", "import pydoc\n# b\ndef f(): return 3\nprint(pydoc.render_doc(f))\n", "undecided"},
	{"comment read as help by its name", "from pydoc import getdoc as g, render_doc\n# a\ndef f(): return 3\n", "from pydoc import getdoc as g, render_doc\n# b\ndef f(): return 3\n", "undecided"},
	{"help on something", "# b\ndef f(): return 3\nhelp(f)\n", "# b\ndef f(): return 3\nhelp(f) # a\n", "undecided"},
	{"text for the comment of a function", "s=m.getdoc(f)\n", "s=m.getdoc(f) # a\n", "undecided"},
	{"help of an option", "p.add_argument('--n', help='a number')\n", "p.add_argument('--n', help='a number') # a\n", "cosmetic"},
	{"help of an option in brackets", "p.add_argument('--n', help=(a or b))\n", "p.add_argument('--n', help=(a or b)) # a\n", "cosmetic"},
}

var rPairs = []pair{
	{"comment", "x <- 1 # a\n", "x <- 1 # b\n", "cosmetic"},
	{"comment line and empty lines", "x <- 1\ny <- 2\n", "# a\n\nx <- 1\n  # b\n\ny <- 2\n", "cosmetic"},
	{"value", "x <- 1 # a\n", "x <- 2 # a\n", "value"},
	{"mark in a string", "s <- \"#\" # a\n", "s <- \"#\" # b\n", "cosmetic"},
	{"text after a mark in a string", "s <- \"# a\"\n", "s <- \"# b\"\n", "value"},
	{"string over lines", "s <- 'a\n# b'\n", "s <- 'a\n# c'\n", "value"},
	{"escaped quote", "s <- 'a\\'# b'\n", "s <- 'a\\'# c'\n", "value"},
	{"raw string", "s <- r\"(a\"# b)\" # a\n", "s <- r\"(a\"# b)\" # c\n", "cosmetic"},
	{"mark in a raw string", "s <- r\"(a\"# b)\"\n", "s <- r\"(a\"# c)\"\n", "value"},
	{"raw string with dashes", "s <- R'--[a]-'# b]--' # a\n", "s <- R'--[a]-'# b]--' # c\n", "cosmetic"},
	{"mark in a raw string with dashes", "s <- R'--[a]-'# b]--'\n", "s <- R'--[a]-'# c]--'\n", "value"},
	{"wrong raw string", "s <- r'a' # a\n", "s <- r'a' # b\n", "undecided"},
	{"unknown prefix", "s <- b'(a)' # a\n", "s <- b'(a)' # b\n", "undecided"},
	{"mark in a name", "`a#b` <- 1 # a\n", "`a#b` <- 1 # b\n", "cosmetic"},
	{"text after a mark in a name", "`a#b` <- 1\n", "`a#c` <- 1\n", "value"},
	{"operator with a mark", "a %#% b # a\n", "a %#% b # b\n", "cosmetic"},
	{"text after an operator with a mark", "a %#% b\n", "a %#% c\n", "value"},
	{"operator left open", "a %# b\n", "a %# c\n", "undecided"},
	{"space", "x<-f(1,2)\n", "x <- f( 1, 2 )\n", "cosmetic"},
	{"space within an assignment", "x <-1\n", "x < -1\n", "value"},
	{"space between brackets", "x[[1]]\n", "x[ [1]]\n", "value"},
	{"comment in a call", "f(1,\n  2)\n", "f(1, # a\n  # b\n\n  2)\n", "cosmetic"},
	{"line within brackets", "f(1, 2)\n", "f(1,\n2)\n", "undecided"},
	{"line without brackets", "x <- 1 +\n 2\n", "x <- 1\n + 2\n", "undecided"},
	{"else on the next line", "{\nif (a) b\nelse c\n}\n", "{\nif (a) b\n# a\n\nelse c\n}\n", "cosmetic"},
	{"shebang", "#!/usr/bin/Rscript\nx\n", "#!/usr/bin/Rscript --vanilla\nx\n", "undecided"},
	{"option comment", "# options(digits=3)\nx\n", "# options(digits=4)\nx\n", "undecided"},
	{"report option", "#| echo: true\nx\n", "#| echo: false\nx\n", "undecided"},
	{"report text", "#' a\nx\n", "#' b\nx\n", "undecided"},
	{"chunk option", "#+ eval=TRUE\nx\n", "#+ eval=FALSE\nx\n", "undecided"},
	{"chunk label", "## ---- a ----\nx\n", "## ---- b ----\nx\n", "undecided"},
	{"rule in a comment", "# ------\nx\n", "# ----------\nx\n", "undecided"},
	{"line directive", "#line 1 'a'\nx\n", "#line 2 'a'\nx\n", "undecided"},
	{"cell", "# %% a\nx\n", "# %% b\nx\n", "undecided"},
	{"eval", "x <- eval(s)\n", "x <- eval(s) # a\n", "undecided"},
	{"eval in a string", "x <- \"eval(s)\"\n", "x <- \"eval(s)\" # eval(x)\n", "cosmetic"},
	{"eval by name", "do.call(\"eval\", l)\n", "do.call(\"eval\", l) # a\n", "undecided"},
	{"eval in back quotes", "`eval`(s)\n", "`eval`(s) # a\n", "undecided"},
	{"parsed text", "x <- parse(text = s)\n", "x <- parse(text = s) # a\n", "undecided"},
	{"another parse", "x <- parse_number(s)\n", "x <- parse_number(s) # a\n", "cosmetic"},
	{"function as text", "s <- deparse(f)\n", "s <- deparse(f) # a\n", "undecided"},
	{"name as text", "s <- deparse(substitute(x))\n", "s <- deparse(substitute(x)) # a\n", "cosmetic"},
	{"kept source", "s <- attr(f, \"srcref\")\n", "s <- attr(f, \"srcref\") # a\n", "undecided"},
	{"all arguments", "a <- commandArgs()\n", "a <- commandArgs() # a\n", "undecided"},
	{"own arguments", "a <- commandArgs(trailingOnly = TRUE)\n", "a <- commandArgs(trailingOnly = TRUE) # a\n", "cosmetic"},
	{"own name", "s <- readLines('case.R')\n", "s <- readLines('case.R') # a\n", "undecided"},
	{"another name", "source('other.R')\n", "source('other.R') # a\n", "cosmetic"},
	{"all scripts", "s <- list.files(pattern='\\\\.R$')\n", "s <- list.files(pattern='\\\\.R$') # a\n", "undecided"},
	{"choice of observations", "d <- subset(d, x > 0)\n", "d <- subset(d, x > 1)\n", "sample"},
	{"numbers", "x <- c(0x1F, 1e-5, 1L, 2i, .5) # a\n", "x <- c(0x1F, 1e-5, 1L, 2i, .5) # b\n", "cosmetic"},
	{"not a number", "x <- 1_0 # a\n", "x <- 1_0 # b\n", "undecided"},
	{"space that is not one", "x\u00a0<- 1 # a\n", "x\u00a0<- 1 # b\n", "undecided"},
	{"lambda", "f <- \\(x) x # a\n", "f <- \\(x) x # b\n", "cosmetic"},
	{"names in Chinese", "样本 <- 1 # a\n", "样本 <- 1 # b\n", "cosmetic"},
	{"windows lines", "x # a\r\ny\r\n", "x # b\r\ny\r\n", "cosmetic"},
	{"lone carriage return", "x # a\ry\n", "x # b\ry\n", "undecided"},
	{"invalid text", "x <- '\xff' # a\n", "x <- '\xff' # b\n", "undecided"},
	{"string left open", "x <- 'a # a\n", "x <- 'a # b\n", "undecided"},
	{"brackets", "f(1 # a\n", "f(1 # b\n", "undecided"},
	{"shebang below an empty line", "#!/usr/bin/Rscript\nx\n", "\n#!/usr/bin/Rscript\nx\n", "undecided"},
	{"line directive behind a space", "#line 1 'a'\nx\n", " #line 1 'a'\nx\n", "undecided"},
	{"report option below an empty line", "#| a: 1\n#| b: 2\nx\n", "#| a: 1\n\n#| b: 2\nx\n", "undecided"},
	{"own source by the frame", "cat(readLines(sys.frame(1)$ofile))\n", "cat(readLines(sys.frame(1)$ofile)) # a\n", "undecided"},
	{"own lines by the frame", "cat(sys.frame(1)$lines)\n", "cat(sys.frame(1)$lines) # a\n", "undecided"},
	{"own source by name", "f <- get('ofile', parent.frame(3))\n", "f <- get('ofile', parent.frame(3)) # a\n", "undecided"},
	{"another frame", "assign('x', 1, parent.frame())\n", "assign('x', 1, parent.frame()) # a\n", "cosmetic"},
	{"eval in a raw string", "do.call(r\"(eval)\", l)\n", "do.call(r\"(eval)\", l) # a\n", "undecided"},
	{"eval in a raw string with dashes", "do.call(R'--[eval]--', l)\n", "do.call(R'--[eval]--', l) # a\n", "undecided"},
	{"brackets in a raw string", "s <- r\"((eval))\"\n", "s <- r\"((eval))\" # a\n", "cosmetic"},
	{"empty raw string", "s <- r\"()\"\n", "s <- r\"()\" # a\n", "cosmetic"},
	{"block taken out", "x <- 1\n# /*\nx <- 2\n# */\nprint(x)\n", "x <- 1\nx <- 2\nprint(x)\n", "undecided"},
	{"comment in a block that is taken out", "# /*\n# a\nx <- 2\n# */\n", "# /*\n# b\nx <- 2\n# */\n", "undecided"},
	{"end of a block behind words", "# /*\nx <- 2\n# a */\n", "# /*\nx <- 2\n# a\n", "undecided"},
	{"chunk option with more marks", "##+ eval=TRUE\nx\n", "##+ eval=FALSE\nx\n", "undecided"},
	{"chunk option with more marks comes", "x\n", "##+ eval=FALSE\nx\n", "undecided"},
	{"report text with more marks", "##' a\nx\n", "##' b\nx\n", "undecided"},
	{"cell with more marks", "## %% a\nx\n", "## %% b\nx\n", "undecided"},
	{"label without a space", "#---- a\nx\n", "#---- b\nx\n", "undecided"},
	{"start of a block without its end", "x\n", "# /*\nx\n", "undecided"},
	{"end of a block without its start", "x\n", "x\n# a */\n", "undecided"},
	{"label of a chunk", "## @knitr a\nx\n", "## @knitr b\nx\n", "undecided"},
	{"rule that splits a chunk", "plot(x)\nlines(y)\n", "plot(x)\n# -----\nlines(y)\n", "undecided"},
	{"rule without a space", "plot(x)\nlines(y)\n", "plot(x)\n#-----\nlines(y)\n", "cosmetic"},
	{"comment in a report", "#' a\nx # a\n", "#' a\nx # b\n", "undecided"},
	{"report and code", "#' a\nx <- 1\n", "#' a\nx <- 2\n", "value"},
	{"arguments by another name", "f <- commandArgs\n", "f <- commandArgs # a\n", "undecided"},
	{"arguments with a variable", "a <- commandArgs(trailingOnly = T)\n", "a <- commandArgs(trailingOnly = T) # a\n", "undecided"},
	{"only the arguments, in short", "a <- commandArgs(TRUE)[1]\n", "a <- commandArgs(TRUE)[1] # a\n", "cosmetic"},
	{"label of a chunk without a space", "# @knitrfit, eval=TRUE\nx\n", "# @knitrfit, eval=FALSE\nx\n", "undecided"},
	{"label of a chunk behind dashes", "#-- @knitr a\nx\n", "#-- @knitr b\nx\n", "undecided"},
	{"comment beside a label without a space", "# @knitrfit\nx # a\n", "# @knitrfit\nx # b\n", "undecided"},
	{"word before the label of a chunk", "x # a @knitr a\n", "x # a @knitr b\n", "cosmetic"},
	{"lines of the script as data", "x <- readLines(stdin(), n=1)\n#1\n", "x <- readLines(stdin(), n=1)\n#2\n", "undecided"},
	{"lines from somewhere by name", "x <- readLines(file(\"stdin\"))\n", "x <- readLines(file(\"stdin\")) # a\n", "undecided"},
	{"lines from the console", "x <- readLines()\n", "x <- readLines() # a\n", "undecided"},
	{"lines from the console, a few", "x <- readLines(n = 1, warn = FALSE)\n", "x <- readLines(n = 1, warn = FALSE) # a\n", "undecided"},
	{"lines by another name", "f <- readLines\n", "f <- readLines # a\n", "undecided"},
	{"lines by a text", "do.call(\"readLines\", l)\n", "do.call(\"readLines\", l) # a\n", "undecided"},
	{"lines of a file", "x <- readLines(f, n = 1)\n", "x <- readLines(f, n = 1) # a\n", "cosmetic"},
	{"lines of a file by its name", "x <- readLines(n = 1, con = \"a.txt\")\n", "x <- readLines(n = 1, con = \"a.txt\") # a\n", "cosmetic"},
	{"lines of a file last", "x <- readLines(n = 1, paste0(d, \"/a.txt\"))\n", "x <- readLines(n = 1, paste0(d, \"/a.txt\")) # a\n", "cosmetic"},
	{"numbers from the console", "x <- scan()\n", "x <- scan() # a\n", "undecided"},
	{"numbers from the console, a few", "x <- scan(n = 1, quiet = TRUE)\n", "x <- scan(n = 1, quiet = TRUE) # a\n", "undecided"},
	{"numbers from no file", "x <- scan(\"\")\n", "x <- scan(\"\") # a\n", "undecided"},
	{"numbers from no file in a raw string", "x <- scan(r\"()\")\n", "x <- scan(r\"()\") # a\n", "undecided"},
	{"numbers from no file by its name", "x <- scan(\"a.txt\", file = \"\")\n", "x <- scan(\"a.txt\", file = \"\") # a\n", "undecided"},
	{"numbers from a variable", "x <- scan(p)\n", "x <- scan(p) # a\n", "undecided"},
	{"numbers from a variable by its name", "x <- scan(file = f)\n", "x <- scan(file = f) # a\n", "undecided"},
	{"numbers from a part of a text", "x <- scan(\"a.txt\"[i])\n", "x <- scan(\"a.txt\"[i]) # a\n", "undecided"},
	{"numbers from a calculation", "x <- scan(\"a\" + b)\n", "x <- scan(\"a\" + b) # a\n", "undecided"},
	{"numbers from a text", "x <- scan(text = \"1 2\")\n", "x <- scan(text = \"1 2\") # a\n", "undecided"},
	{"numbers by another name", "f <- scan\n", "f <- scan # a\n", "undecided"},
	{"numbers from a file", "x <- scan(\"a.txt\", quiet = TRUE)\n", "x <- scan(\"a.txt\", quiet = TRUE) # a\n", "cosmetic"},
	{"numbers from a file over lines", "x <- scan(\n  \"a.txt\",\n  what = list(\"\", 0))\n", "x <- scan(\n  \"a.txt\",\n  what = list(\"\", 0)) # a\n", "cosmetic"},
	{"numbers from a file by its name", "x <- scan(what = \"\", file = \"a.txt\")\n", "x <- scan(what = \"\", file = \"a.txt\") # a\n", "cosmetic"},
	{"numbers within another call", "x <- f(scan(\"a.txt\"), g(1, 2))\n", "x <- f(scan(\"a.txt\"), g(1, 2)) # a\n", "cosmetic"},
}

var stataPairs = []pair{
	{"trailing comment", "gen x=1 // a\n", "gen x=1 // b\n", "cosmetic"},
	{"comment added", "gen x=1\n", "gen x=1 // b\n", "cosmetic"},
	{"address", "use http://a.b/c\n", "use http://a.b/d\n", "value"},
	{"mark in a string", "local s \"//\" // a\n", "local s \"//\" // b\n", "cosmetic"},
	{"text after a mark in a string", "di \"// a\"\n", "di \"// b\"\n", "value"},
	{"block mark in a string", "di \"/* * // keep if x>0 */\"\n", "di \"/* * // keep if x>1 */\"\n", "value"},
	{"trailing comment that opens another", "gen x=1 // a/*.b\ngen y=1\n", "gen x=1 // a/*.c\ngen y=1\n", "undecided"},
	{"trailing comment that joins a line", "gen x=1 // a ///\n+1\n", "gen x=1 // b ///\n+1\n", "undecided"},
	{"address in a trailing comment", "gen x=1 // http://a\n", "gen x=1 // http://b\n", "cosmetic"},
	{"star comment", "* a\ngen x=1\n", "  * b\n\ngen x=1\n", "cosmetic"},
	{"product", "gen x=1 ///\n * 2\n", "gen x=1 ///\n * 3\n", "value"},
	{"star comment that opens another", "* a/*.b\ngen x=1\n", "* a/*.c\ngen x=1\n", "undecided"},
	{"star comment that joins a line", "* a ///\ngen x=1\n", "* b ///\ngen x=1\n", "undecided"},
	{"macro in a star comment", "* `++i'\ngen x=1\n", "* `--i'\ngen x=1\n", "undecided"},
	{"macro in a star comment stays", "* `++i'\ngen x=1 // a\n", "* `++i'\ngen x=1 // b\n", "cosmetic"},
	{"block comment", "/* a\nkeep if x>0 */\ngen x=1\n", "/* b */\ngen x=1\n", "cosmetic"},
	{"block comment within a command", "gen x=1 /* a */ + 2\n", "gen x=1 /* b */ + 2\n", "cosmetic"},
	{"nested block comment", "/* a /* b */ c */\ngen x=1\n", "/* a /* b */ d */\ngen x=1\n", "undecided"},
	{"nested block comment left open", "/* a /* b */\ngen x=1\n", "/* a /* c */\ngen x=1\n", "undecided"},
	{"block comment with a slash at its end", "/* a /*/\ngen x=1\n", "/* b /*/\ngen x=1\n", "undecided"},
	{"block comment touches a word", "gen x=a/* a */b\n", "gen x=a/* b */b\n", "undecided"},
	{"block comment before a star", "/* a */ * b\ngen x=1\n", "/* a */ * c\ngen x=1\n", "undecided"},
	{"block comment left open", "gen x=1\n/* a\n", "gen x=1\n/* b\n", "undecided"},
	{"stray end of a comment", "gen x=1 */ // a\n", "gen x=1 */ // b\n", "undecided"},
	{"joined line", "keep if /// a\n x>1\n", "keep if /// b\n x>1\n", "cosmetic"},
	{"line joined", "gen x=1\n+ 2\n", "gen x=1 ///\n+ 2\n", "undecided"},
	{"joins nothing", "gen x=1 ///", "gen x=1 /// a", "undecided"},
	{"space between words", "reg y x -1\n", "reg y x - 1\n", "undecided"},
	{"space in a macro", "local s a b\n", "local s a  b\n", "undecided"},
	{"space at the end of a macro", "local s a\n", "local s a // b\n", "undecided"},
	{"indentation", "if a {\ngen x=1\n}\n", "if a {\n\tgen x=1\n}\n", "cosmetic"},
	{"last line without an end", "gen x=1\ngen y=2", "gen x=1\ngen y=2\n", "undecided"},
	{"compound quotes", "local s `\"a \"// b\" c\"' // a\n", "local s `\"a \"// b\" c\"' // c\n", "cosmetic"},
	{"mark in compound quotes", "local s `\"a \"// b\" c\"'\n", "local s `\"a \"// c\" c\"'\n", "value"},
	{"compound quotes left open", "local s `\"a // a\n", "local s `\"a // b\n", "undecided"},
	{"macro", "gen x=`a`b'' // a\n", "gen x=`a`b'' // b\n", "cosmetic"},
	{"another macro", "gen x=`a`b''\n", "gen x=`a`c''\n", "value"},
	{"macro with quotes", "local n : word 1 of `\"a\"' // a\n", "local n : word 1 of `\"a\"' // b\n", "cosmetic"},
	{"apostrophe in a macro", "di `: di \"it's\"' // a\n", "di `: di \"it's\"' // b\n", "undecided"},
	{"mark in a macro", "di `=a //b' // a\n", "di `=a //b' // b\n", "undecided"},
	{"macro with quotes in a string", "di \"`=cond(1,\"a\",\"b\")'\" // a\n", "di \"`=cond(1,\"a\",\"b\")'\" // b\n", "undecided"},
	{"macro in a string", "di \"`a' b\" // a\n", "di \"`a' b\" // b\n", "cosmetic"},
	{"apostrophe in quotes in a macro", "gen x=`=length(\"'\")' // \"a\n", "gen x=`=length(\"'\")' // \"b\n", "undecided"},
	{"macro left open", "gen x=`a // a\n", "gen x=`a // b\n", "undecided"},
	{"quote left open", "di \"a // a\n", "di \"a // b\n", "undecided"},
	{"version", "version 16\ngen x=1\n", "version 17\ngen x=1\n", "undecided"},
	{"version of a command", "qui vers 16: reg y x\n", "qui vers 17: reg y x\n", "undecided"},
	{"version stays", "version 16\ngen x=1 // a\n", "version 16\ngen x=1 // b\n", "cosmetic"},
	{"version in a comment", "/*\nversion 16\n*/\ngen x=1\n", "/*\nversion 17\n*/\ngen x=1\n", "cosmetic"},
	{"delimiter", "#delimit ;\ngen x=1;\n", "#delimit cr\ngen x=1;\n", "undecided"},
	{"delimiter and a block comment", "#d ;\n/* a */ gen x\n =1;\n", "#d ;\n/* b */ gen x\n =1;\n", "cosmetic"},
	{"delimiter and a star", "#delimit ;\n* a\ngen y=1;\ngen x=1;\n", "#delimit ;\n* a;\ngen y=1;\ngen x=1;\n", "undecided"},
	{"delimiter and a trailing comment", "#delimit ;\ngen x=1 // a\n+1;\n", "#delimit ;\ngen x=1 // b\n+1;\n", "undecided"},
	{"delimiter back", "#delimit ;\ngen x=1;\n#delimit cr\n* a\n", "#delimit ;\ngen x=1;\n#delimit cr\n* b\n", "cosmetic"},
	{"unknown mark", "#review 3\ngen x=1 // a\n", "#review 3\ngen x=1 // b\n", "undecided"},
	{"script by macro", "do `f'\n", "do `f' // a\n", "undecided"},
	{"script by global", "qui do \"$f/a.do\"\n", "qui do \"$f/a.do\" // a\n", "undecided"},
	{"script by name", "do other\n", "do other // a\n", "cosmetic"},
	{"own name", "do case\n", "do case // a\n", "undecided"},
	{"own file", "copy case.do b.txt\n", "copy case.do b.txt // a\n", "undecided"},
	{"other language", "mata:\n*p = 1\nend\n", "mata:\n*p = 2\nend\n", "undecided"},
	{"data lines", "input x\n* 1\nend\n", "input x\n* 2\nend\n", "undecided"},
	{"choice of observations", "keep if x>0\n", "keep if x>1\n", "sample"},
	{"choice after a prefix", "by id: drop if x>0\n", "by id: drop if x>1\n", "sample"},
	{"word for a choice in a string", "local x \"keep\"\n", "local x \"keep\" // keep if x\n", "cosmetic"},
	{"windows lines", "gen x=1 // a\r\n", "gen x=1 // b\r\n", "cosmetic"},
	{"space that is not one", "gen\u00a0x=1 // a\n", "gen\u00a0x=1 // b\n", "undecided"},
	{"hidden character in a comment", "gen x=1 // a\n", "gen x=1 // a\u200b\n", "undecided"},
	{"hidden character in a star comment", "* a\ngen x=1\n", "* a\u200b\ngen x=1\n", "undecided"},
	{"hidden character in a block comment", "/* a */\ngen x=1\n", "/* a\u200b */\ngen x=1\n", "undecided"},
	{"invalid text", "di \"\xff\" // a\n", "di \"\xff\" // b\n", "undecided"},
	{"version line of a program", "*! version 1\ngen x=1\n", "*! version 2\ngen x=1\n", "undecided"},
	{"data lines below a comment", "/* sample */ input str1 g int y\n* 1\nend\n", "/* sample */ input str1 g int y\n* 2\nend\n", "undecided"},
	{"data lines of a version", "version 16: input x\n* 1\nend\n", "version 16: input x\n* 2\nend\n", "undecided"},
	{"data lines behind prefixes", "cap noi qui: inp x\n* 1\nend\n", "cap noi qui: inp x\n* 2\nend\n", "undecided"},
	{"data lines of a joined command", "qui ///\n input x ///\n y\n* 1\nend\n", "qui ///\n input x ///\n y\n* 2\nend\n", "undecided"},
	{"data lines behind a condition", "if `a' input x\n* 1\nend\n", "if `a' input x\n* 2\nend\n", "undecided"},
	{"data lines behind a macro", "`q' input x\n* 1\nend\n", "`q' input x\n* 2\nend\n", "undecided"},
	{"data lines with a semicolon", "#d ;\ninput x;\n* 1;\nend;\n", "#d ;\ninput x;\n* 2;\nend;\n", "undecided"},
	{"comment among data", "input str9 x\na // b\nend\n", "input str9 x\na // c\nend\n", "undecided"},
	{"block comment among data", "input str9 x\na /* b */\nend\n", "input str9 x\na /* c */\nend\n", "undecided"},
	{"comment above data", "* a\ninput x\n1\nend\n", "* b\ninput x\n1\nend\n", "cosmetic"},
	{"comment below data", "input x\n1\nend\n* a\n", "input x\n1\nend\n* b\n", "cosmetic"},
	{"data lines stay", "input x\n* 1\nend\ngen y=1 // a\n", "input x\n* 1\nend\ngen y=1 // b\n", "cosmetic"},
	{"variable with the name of a command", "reg y input\n* a\n", "reg y input\n* b\n", "cosmetic"},
	{"matrix that is typed in", "matrix input A = (1,2)\n* a\n", "matrix input A = (1,2)\n* b\n", "cosmetic"},
	{"script by macro in a version", "args f\nversion 16: do `f' // a\n", "args f\nversion 16: do `f' // b\n", "undecided"},
	{"script by macro in a version, run", "qui vers 16: run \"$f\"\n", "qui vers 16: run \"$f\" // b\n", "undecided"},
	{"script by macro in a version, included", "version 16: include `f'\n", "version 16: include `f' // b\n", "undecided"},
	{"own name in a version", "version 16: do case\n", "version 16: do case // a\n", "undecided"},
	{"script by name in a version", "version 16: do other // a\n", "version 16: do other // b\n", "cosmetic"},
	{"block comment among data with a semicolon", "#d ;\ninput x;\na /* b */ ;\nend;\n", "#d ;\ninput x;\na /* c */ ;\nend;\n", "undecided"},
	{"second data line", "input x\n1\n* 1\nend\n", "input x\n1\n* 2\nend\n", "undecided"},
	{"data lines behind a macro after a prefix", "local p noisily\ncapture `p' input str1 g int y\n* 1\nend\nsum y\n", "local p noisily\ncapture `p' input str1 g int y\n* 2\nend\nsum y\n", "undecided"},
	{"data lines behind a macro in a version", "version 16: `p' input x\n* 1\nend\n", "version 16: `p' input x\n* 2\nend\n", "undecided"},
	{"data lines behind a global macro", "qui $p input x\n* 1\nend\n", "qui $p input x\n* 2\nend\n", "undecided"},
	{"data lines of a macro in a group", "by g: `p'\n* 1\nend\n", "by g: `p'\n* 2\nend\n", "undecided"},
	{"data lines of a macro in a block", "qui {\n`p'\n* 1\nend\n}\n", "qui {\n`p'\n* 2\nend\n}\n", "undecided"},
	{"data lines of a macro behind a brace", "qui { `p'\n* 1\nend\n}\n", "qui { `p'\n* 2\nend\n}\n", "undecided"},
	{"data lines of a macro behind the end of a block", "} `p'\n* 1\nend\n", "} `p'\n* 2\nend\n", "undecided"},
	{"data lines of a joined macro", "cap ///\n `p'\n* 1\nend\n", "cap ///\n `p'\n* 2\nend\n", "undecided"},
	{"data lines of a command in pieces", "in`p' x\n* 1\nend\n", "in`p' x\n* 2\nend\n", "undecided"},
	{"data lines of a prefix in pieces", "cap`p' x\n* 1\nend\n", "cap`p' x\n* 2\nend\n", "undecided"},
	{"block comment among data of a macro", "cap `p' input str9 x\na /* b */\nend\n", "cap `p' input str9 x\na /* c */\nend\n", "undecided"},
	{"other language of a macro", "`p'\n*x = 1\nend\n", "`p'\n*x = 2\nend\n", "undecided"},
	{"indentation in the language of a macro", "`p'\nif x:\n  y\n  z\nend\n", "`p'\nif x:\n  y\nz\nend\n", "undecided"},
	{"data lines of an else", "else input x\n* 1\nend\n", "else input x\n* 2\nend\n", "undecided"},
	{"macro behind a condition", "if 1 `p' x\n* 1\nend\n", "if 1 `p' x\n* 2\nend\n", "undecided"},
	{"global macro behind a condition", "if 1 $p x\n* 1\nend\n", "if 1 $p x\n* 2\nend\n", "undecided"},
	{"data lines of a command with a global macro", "in$p x\n* 1\nend\n", "in$p x\n* 2\nend\n", "undecided"},
	{"version behind a condition", "if 1 version 15\ngen x=1\n", "if 1 version 16\ngen x=1\n", "undecided"},
	{"version behind an else", "else version 15\ngen x=1\n", "else version 16\ngen x=1\n", "undecided"},
	{"other language behind a condition", "if 1 mata\n*p = 1\nend\n", "if 1 mata\n*p = 2\nend\n", "undecided"},
	{"unknown start of a command", "= input x\n* 1\nend\n", "= input x\n* 2\nend\n", "undecided"},
	{"macro as a command, and code", "`p' y x\ngen z=1\n", "`p' y x\ngen z=2\n", "value"},
	{"macro in a block condition", "if `n' > 5 {\n\tgen x`n' = `n' // a\n}\n", "if `n' > 5 {\n\tgen x`n' = `n' // b\n}\n", "cosmetic"},
	{"macro in an else condition", "else if `n' > 5 {\n}\nelse {\n* a\n}\n", "else if `n' > 5 {\n}\nelse {\n* b\n}\n", "cosmetic"},
	{"global macros among the words", "reg y ${x} `z' $w // a\n", "reg y ${x} `z' $w // b\n", "cosmetic"},
	{"macro in a global macro", "reg y ${`x'} // a\n", "reg y ${`x'} // b\n", "cosmetic"},
	{"data lines behind a version by macro", "local v \"16:\"\nversion `v' input str1 g int y\n* 1\nend\nsum y\n", "local v \"16:\"\nversion `v' input str1 g int y\n* 2\nend\nsum y\n", "undecided"},
	{"data lines behind a version by global macro", "qui version $v input str1 g int y\n* 1\nend\nsum y\n", "qui version $v input str1 g int y\n* 2\nend\nsum y\n", "undecided"},
	{"data lines behind groups by macro", "by `g' input x\n* 1\nend\nsum y\n", "by `g' input x\n* 2\nend\nsum y\n", "undecided"},
	{"data lines behind sorted groups by macro", "bysort id `g' input x\n* 1\nend\nsum y\n", "bysort id `g' input x\n* 2\nend\nsum y\n", "undecided"},
	{"data lines behind groups with a macro before the colon", "bys `g': input x\n* 1\nend\nsum y\n", "bys `g': input x\n* 2\nend\nsum y\n", "undecided"},
	{"data lines behind a frame by macro", "frame `f' input x\n* 1\nend\nsum y\n", "frame `f' input x\n* 2\nend\nsum y\n", "undecided"},
	{"data lines behind a prefix by macro", "cap statsby `s' input x\n* 1\nend\nsum y\n", "cap statsby `s' input x\n* 2\nend\nsum y\n", "undecided"},
	{"command of a macro at the end of the file", "local cmd summarize\n`cmd' y // a", "local cmd summarize\n`cmd' y // b", "undecided"},
	{"version by macro at the end of the file", "version `v' y // a", "version `v' y // b", "undecided"},
	{"command at the end of the file", "summarize `y' // a", "summarize `y' // b", "cosmetic"},
	{"command of a macro at the end of the file, with semicolons", "#delimit ;\n`cmd' y /* a */", "#delimit ;\n`cmd' y /* b */", "undecided"},
	{"groups and macros behind the colon", "by id: reg y `x' // a\n", "by id: reg y `x' // b\n", "cosmetic"},
	{"versions and macros behind the colon", "version 16: reg y `x' $z // a\n", "version 16: reg y `x' $z // b\n", "cosmetic"},
	{"macro in an option before the colon, in quotes", "statsby, saving(\"`f'\"): reg y x // a\n", "statsby, saving(\"`f'\"): reg y x // b\n", "cosmetic"},
	{"condition on one line", "if _rc exit\n* a\n", "if _rc exit\n* b\n", "cosmetic"},
}

func TestPython(t *testing.T) { check(t, "case.py", pythonPairs) }
func TestR(t *testing.T)      { check(t, "case.R", rPairs) }
func TestStata(t *testing.T)  { check(t, "case.do", stataPairs) }

// Scripts as they are commonly written, with other comments and empty lines.
var ordinary = map[string]pair{
	"case.py": {old: `#!/usr/bin/env python3
"""Compare the scores of two groups."""
import argparse
import sys
from pathlib import Path

import pandas as pd

HERE = Path(__file__).resolve().parent
LABELS = {"a": "# first", "b": 'second'}


def load(path, limit=1_000):
    # Read the rows.
    rows = pd.read_csv(path)
    rows = rows[rows["score"] > 0.5]  # only the higher ones
    return rows.head(limit)


def main():
    if len(sys.argv) < 2:
        sys.exit(f"usage: {LABELS['a']!r} FILE")
    rows = load(HERE / sys.argv[1])
    table = (
        rows.groupby("group")  # one row for each group
        .agg(mean=("score", "mean"))
    )
    for name, value in table["mean"].items():
        print(f"{name}: {value:.3f}")


if __name__ == "__main__":
    main()
`, new: `#!/usr/bin/env python3
"""Compare the scores of two groups."""
import argparse
import sys
from pathlib import Path
# Tables
import pandas as pd

HERE = Path(__file__).resolve().parent
LABELS = {"a": "# first", "b": 'second'}

################################################
# 读取资料
################################################
def load(path, limit=1_000):
    rows = pd.read_csv(path)   # all of them
    rows = rows[rows["score"] > 0.5]

    return rows.head(limit)

def main():
    if len(sys.argv) < 2:
        # Say how it is used.
        sys.exit(f"usage: {LABELS['a']!r} FILE")
    rows = load(HERE / sys.argv[1])
    table = (
        rows.groupby("group")
        # - the mean of each
        .agg(mean=("score", "mean"))
    )
    for name, value in table["mean"].items():
        print(f"{name}: {value:.3f}")


if __name__ == "__main__":
    main()  # run
`},
	"case.R": {old: `# Compare the scores of two groups
library(dplyr)
args <- commandArgs(trailingOnly = TRUE)
rows <- read.csv(args[1], stringsAsFactors = FALSE)

# Only the higher ones
high <- rows %>%
  filter(score > 0.5) %>%   # half
  mutate(label = ifelse(group == "a", "# first", 'second'))

fit <- lm(score ~ group + I(age^2), data = high)
if (nrow(high) > 10) {
  print(summary(fit)$coefficients[, 1])
} else {
  message("few rows")
}
for (g in unique(high$group)) {
  cat(sprintf("%s: %.3f\n", g, mean(high$score[high$group == g])))
}
`, new: `#########################################
# 比较两组的分数
#########################################
library(dplyr)   # for the pipe
args <- commandArgs(trailingOnly = TRUE)
rows <- read.csv(args[1], stringsAsFactors = FALSE)
high <- rows %>%
  # more than half
  filter(score > 0.5) %>%
  mutate(label = ifelse(group == "a", "# first", 'second'))

# 1. The model
fit <- lm(score ~ group + I(age^2), data = high)

if (nrow(high) > 10) {
  print(summary(fit)$coefficients[, 1])  # estimates
} else {
  message("few rows")
}
for (g in unique(high$group)) {
  cat(sprintf("%s: %.3f\n", g, mean(high$score[high$group == g])))
}
`},
	"case.do": {old: "* Compare the scores of two groups\nversion 16\nclear all\nset more off\nargs data\nuse \"`data'\", clear\n" +
		"/* Only the\n   higher ones */\nkeep if score > 0.5   // half\nlocal controls age i.year\nglobal out \"results\"\n" +
		"bysort group (year): gen n = _n\nqui merge 1:1 id using other, keep(match) nogen\n" +
		"foreach v of varlist score age {\n\tqui sum `v', detail\n\tlocal m_`v' = r(mean)\n\tif `m_`v'' > 1 {\n\t\tgen `v'_c = `v' - `m_`v''\n\t}\n\telse {\n\t\tgen `v'_c = `v'\n\t}\n}\n" +
		"capture confirm variable label\nif _rc != 0 exit 111\nreg score i.group `controls', ///\n\tvce(cluster id)\n" +
		"label define g 1 \"a\" 2 \"b\"\nlocal t : variable label score\ngraph export \"$out/a.png\", replace\n",
		new: "*************************\n* 比较两组的分数\n*************************\nversion 16\n\nclear all\nset more off // no stops\nargs data\nuse \"`data'\", clear\n" +
			"keep if score > 0.5\n// The model\nlocal controls age i.year\nglobal out \"results\"\n" +
			"bysort group (year): gen n = _n   // rows\nqui merge 1:1 id using other, keep(match) nogen\n" +
			"* Each of the two\nforeach v of varlist score age {\n\tqui sum `v', detail\n\tlocal m_`v' = r(mean)\n\tif `m_`v'' > 1 { // centre\n\t\tgen `v'_c = `v' - `m_`v''\n\t}\n\telse {\n\t\t* as it is\n\t\tgen `v'_c = `v'\n\t}\n}\n\n" +
			"capture confirm variable label\nif _rc != 0 exit 111\nreg score i.group `controls', /// errors\n\tvce(cluster id)\n" +
			"label define g 1 \"a\" 2 \"b\"\nlocal t : variable label score\n/* figure */\ngraph export \"$out/a.png\", replace\n"},
}

func TestOrdinary(t *testing.T) {
	for file, p := range ordinary {
		for _, side := range [][2]string{{p.old, p.new}, {p.new, p.old}} {
			if v := between(file, side[0], side[1]); !v.Cosmetic() {
				t.Errorf("%s: %+v", file, v)
			}
		}
	}
}

func TestNames(t *testing.T) {
	for _, name := range []string{"case.ipynb", "case.Rmd", "case.qmd", "case.sas", "case", "case.py.txt"} {
		if v := between(name, "x=1 # a\n", "x=1 # b\n"); answer(v) != "undecided" || v.Basis[0].Rule != "language" {
			t.Error(name, v)
		}
	}
	if v := CompareScripts(Script{"a.py", []byte("x")}, Script{"b.py", []byte("x")}); answer(v) != "undecided" {
		t.Error("renamed", v)
	}
	if v := between("a.sas", "x", "x"); !v.Cosmetic() {
		t.Error("same bytes", v)
	}
	// What is missing on both sides is not the same.
	for _, x := range []struct {
		old, new Script
		sides    string
	}{
		{Script{}, Script{}, "old old new new"}, {Script{" ", []byte("x")}, Script{" ", []byte("x")}, "old new"}, {Script{"\u034f\ufe00", []byte("x")}, Script{"\u115f", []byte("x")}, "old new"},
		{Script{Name: "a.py"}, Script{Name: "a.py"}, "old new"}, {Script{"a.py", []byte{}}, Script{Name: "a.py"}, "old new"},
		{Script{"a.py", []byte("x")}, Script{Name: "a.py"}, "new"}, {Script{Name: "a.py"}, Script{"a.py", []byte("x")}, "old"},
	} {
		v, sides := CompareScripts(x.old, x.new), []string{}
		for _, b := range v.Basis {
			sides = append(sides, b.Side)
			if b.Rule != "missing" {
				t.Errorf("%+v", b)
			}
		}
		if answer(v) != "undecided" || strings.Join(sides, " ") != x.sides {
			t.Errorf("%+v: %+v", x, v)
		}
	}
}

// A verdict says where to look.
func TestPlace(t *testing.T) {
	v := between("case.py", "# 注释\n甲 = 1; y = 2\n", "# 注释\n甲 = 1; y = 3\n")
	want := []Basis{
		{Part: "case.py", Side: Old, Line: 2, Column: 12, Token: "2", Rule: "tokens", Reason: "代码内容不同"},
		{Part: "case.py", Side: New, Line: 2, Column: 12, Token: "3", Rule: "tokens", Reason: "代码内容不同"},
	}
	if !reflect.DeepEqual(v.Basis, want) {
		t.Fatalf("%+v", v.Basis)
	}
	v = between("case.py", "x = 1\n", "x = 1\n\ny = eval(s)\n")
	if len(v.Basis) != 1 || v.Basis[0].Side != New || v.Basis[0].Line != 3 || v.Basis[0].Column != 5 || v.Basis[0].Token != "eval" {
		t.Fatalf("%+v", v.Basis)
	}
	type spot struct {
		line, column int
		token        string
	}
	for name, x := range map[string]struct {
		file, old, new string
		at             [2]spot // zero for a side that is not named
	}{
		"hidden in a block comment":  {"a.do", "/* a */\nx\n", "/* 甲ab\u200b */\nx\n", [2]spot{{}, {1, 7, ""}}},
		"hidden further down":        {"a.do", "/* a */\nx\n", "/* a\n甲ab\u200b */\nx\n", [2]spot{{}, {2, 4, ""}}},
		"hidden in a comment":        {"a.py", "x\n", "x # 甲\u200b\n", [2]spot{{}, {1, 6, ""}}},
		"no end of the last line":    {"a.R", "x <- 3", "x <- 3 + 2", [2]spot{{1, 7, "\n"}, {1, 8, "+"}}},
		"end of the last line":       {"a.R", "x <- 3\n", "x <- 3 + 2\n", [2]spot{{1, 7, "\n"}, {1, 8, "+"}}},
		"no end of the last, python": {"a.py", "x = '甲'", "x = '甲' + 2", [2]spot{{1, 8, "\n"}, {1, 9, "+"}}},
		"no end of the last, stata":  {"a.do", "gen x=3", "gen x=3 + 2", [2]spot{{1, 8, ""}, {1, 9, "+"}}},
		"encoding":                   {"a.py", "# 甲\nx\n", "# 甲\n# 乙 coding: x-none\nx\n", [2]spot{{}, {2, 13, "x-none"}}},
		"encoding of windows lines":  {"a.py", "#\r\nx\r\n", "#\r\n# coding: x-none\r\nx\r\n", [2]spot{{}, {2, 11, "x-none"}}},
		"BOM against the encoding":   {"a.py", "\ufeffx\n", "\ufeff#\n# coding: utf8\nx\n", [2]spot{{}, {2, 11, "utf8"}}},
		"not in the encoding":        {"a.py", "x\n", "#\n# coding: ascii\n'é'\n", [2]spot{{}, {2, 11, "ascii"}}},
		"no encoding and no text":    {"a.R", "x\n", "x\n'é\xff'\n", [2]spot{{}, {2, 3, ""}}},
		"another line end":           {"a.R", "x\n", "x\r\ny\r\nab\n", [2]spot{{}, {3, 3, ""}}},
		"another line end first":     {"a.R", "x\n", "x\nab\r\n", [2]spot{{}, {2, 3, ""}}},
	} {
		for _, back := range []bool{false, true} {
			old, new, want := x.old, x.new, []Basis{}
			for i, s := range x.at {
				if s != (spot{}) {
					want = append(want, Basis{Side: []string{Old, New}[i], Line: s.line, Column: s.column, Token: s.token})
				}
			}
			if back {
				old, new = new, old
				slices.Reverse(want)
				for i := range want {
					want[i].Side = map[string]string{Old: New, New: Old}[want[i].Side]
				}
			}
			got := between(x.file, old, new).Basis
			for i := range got {
				got[i] = Basis{Side: got[i].Side, Line: got[i].Line, Column: got[i].Column, Token: got[i].Token}
			}
			if !slices.Equal(got, want) {
				t.Errorf("%s, back %v: %+v, want %+v", name, back, got, want)
			}
		}
	}
}

// No input may hold up the core, however it is made.
func TestLimits(t *testing.T) {
	n := longestScript - 64
	fill := func(s string) string { return strings.Repeat(s, n/len(s)) }
	for name, x := range map[string][2]string{
		"long":               {"a.py", strings.Repeat("x", longestScript)},
		"brackets":           {"a.py", fill("(")},
		"blocks":             {"a.py", blocks(300)},
		"formatted strings":  {"a.py", fill("f'{")},
		"formatted fields":   {"a.py", "f'" + fill("{x:")},
		"quotes":             {"a.py", fill("'")},
		"triple quotes":      {"a.py", fill("'''a''' ")},
		"directives":         {"a.R", fill("#|\n")},
		"python directives":  {"a.py", fill("#|\n")},
		"cells after code":   {"a.py", "x=1" + fill(" #|\n")},
		"raw strings":        {"a.R", fill("r'-(")},
		"own directory":      {"a.py", fill("abspath(") + "__file__"},
		"watched":            {"a.py", fill("eval ")},
		"spaces":             {"a.do", "a" + fill(" ") + "b"},
		"block comments":     {"a.do", fill("/* */ ")},
		"block marks":        {"a.do", fill("/*")},
		"macros":             {"a.do", fill("`")},
		"many macros":        {"a.do", fill("`a' ")},
		"compound quotes":    {"a.do", fill("`\"")},
		"joined lines":       {"a.do", "a " + fill("///\n")},
		"one long command":   {"a.do", "local a " + fill("b ")},
		"semicolons":         {"a.do", "#delimit ;\n" + fill("a;")},
		"lines in semicolon": {"a.do", "#delimit ;\n" + fill("a\n")},
		"versions":           {"a.do", fill("vers 15: ") + "di 1"},
		"R operators":        {"a.R", "x<-1" + fill("%%1")},
	} {
		t.Run(name, func(t *testing.T) {
			from := time.Now()
			between(x[0], x[1], x[1]+"\n# a")
			if d := time.Since(from); d > 5*time.Second {
				t.Error(d)
			}
		})
	}
	if v := between("a.py", strings.Repeat("#", longestScript)+"a", "x"); answer(v) != "undecided" || v.Basis[0].Rule != "limit" {
		t.Error(v)
	}
	for _, x := range [][2]string{{"a.py", strings.Repeat("(", deepest+1) + strings.Repeat(")", deepest+1)}, {"a.R", strings.Repeat("(", deepest+1) + strings.Repeat(")", deepest+1)}, {"a.py", blocks(deepest + 1)}, {"a.do", "gen x=" + strings.Repeat("`", deepest+1) + strings.Repeat("'", deepest+1)}, {"a.do", "di " + strings.Repeat("`\"", deepest+1) + strings.Repeat("\"'", deepest+1)}} {
		if v := between(x[0], x[1]+"\n", x[1]+"\n\n"); answer(v) != "undecided" || v.Basis[0].Rule != "limit" {
			t.Error(x[0], v)
		}
	}
}

// Twice as much to read takes about twice as long, whatever is repeated.
func TestGrowth(t *testing.T) {
	marks := map[string][]string{
		"a.py": {"x ", "1 ", "+", "'' ", "'''a''' ", "f'{x}' ", "f'{sys.argv[1]}' ", "# a\n", "#|\n", "x #|\n", "x # type: a\n", "#\\\n", "\\\n", "x;", "x\n", "'a'\n", "(1)", "eval ", "sys.argv ", "Path(__file__) ", "if x:\n y\n", "# /// a\n", "\n", "\t"},
		"a.R":  {"x ", "1 ", "+", "'' ", "r'(a)' ", "`a` ", "%%1", "%a% ", "# a\n", "#|\n", "x #|\n", "x;", "x\n", "(1)", "[[1]]", "eval ", "deparse(substitute(x)) ", "\n", " "},
		"a.do": {"x ", "1 ", "+", "\"\" ", "`\"a\"' ", "`a' ", "\"`a'\" ", "* a\n", "*! a\n", "x // a\n", "x ///\n", "/* a */ ", "/* a */\n", "vers 15: ", "qui ", "qui: ", "x: ", "{ ", "if x ", "if x\n", "else ", "`a' x\n", "x\n", "do x\n", "do ", "input x\n", "#d ;\nx;\n#d cr\n", "local a b \n", "\n", " "},
	}
	took := func(file, s string, n int) time.Duration {
		text := strings.Repeat(s, n/len(s))
		best := time.Hour
		for range 3 {
			from := worked(t)
			between(file, text+"\nx # a", text+"\nx # b")
			best = min(best, worked(t)-from)
		}
		return best
	}
	for file, list := range marks {
		for _, s := range list {
			// Even its own time grows on a machine that does other things, but not each time.
			for try := 0; ; try++ {
				short, long := took(file, s, longestScript/8), took(file, s, longestScript-64)
				if long < 200*time.Millisecond || long < 24*short {
					break
				}
				if try == 2 {
					t.Errorf("%s %q: %v, then %v for eight times as much", file, s, short, long)
					break
				}
			}
		}
	}
}

// worked is the time that this process has had a processor. Waiting for one is no
// part of it. Tests that run in parallel wait until this one is done.
func worked(t *testing.T) time.Duration {
	t.Helper()
	var u syscall.Rusage
	if err := syscall.Getrusage(syscall.RUSAGE_SELF, &u); err != nil {
		t.Fatal(err)
	}
	return time.Duration(u.Utime.Nano() + u.Stime.Nano())
}

func blocks(n int) string {
	var b strings.Builder
	for i := range n {
		fmt.Fprintf(&b, "%sif x:\n", strings.Repeat(" ", i))
	}
	return b.String() + strings.Repeat(" ", n) + "y"
}

// The cases of the example, which another reader has judged.
func TestExample(t *testing.T) {
	var x struct {
		Scripts  map[string][3]string
		Citation [2][3]any
	}
	var want struct{ Scripts map[string]string }
	example(t, "changes.json", &x)
	example(t, "expected.json", &want)
	if len(x.Scripts) == 0 || len(x.Scripts) != len(want.Scripts) {
		t.Fatal("fixture mismatch")
	}
	for name, s := range x.Scripts {
		if got := answer(between("case."+s[0], s[1], s[2])); got != want.Scripts[name] {
			t.Errorf("%s: %s, want %s", name, got, want.Scripts[name])
		}
	}
}

func example(t *testing.T, name string, out any) {
	t.Helper()
	b, err := os.ReadFile("../../examples/p13-paper/" + name)
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(b, out); err != nil {
		t.Fatal(err)
	}
}

const pythonOracle = `
import ast, base64, json, sys, warnings
warnings.simplefilter("ignore")
def tree(b):
    b = base64.b64decode(b)
    try:
        plain = ast.dump(ast.parse(b))
    except (SyntaxError, ValueError, MemoryError, RecursionError):
        return None
    try:
        typed = ast.parse(b, type_comments=True)
    except SyntaxError:
        return plain, None
    ignored = [x.tag for x in typed.type_ignores]
    typed.type_ignores = []
    return plain, ast.dump(typed), ignored
out = []
for a, b in json.load(sys.stdin):
    a, b = tree(a), tree(b)
    out.append("error" if a is None and b is None else "same" if a == b else "differ")
json.dump(out, sys.stdout)
`
const rOracle = `
dir <- commandArgs(trailingOnly = TRUE)
options(keep.source = FALSE)
tree <- function(f) tryCatch(parse(f, keep.source = FALSE, encoding = "UTF-8"), error = function(e) NULL)
for (i in seq_len(length(list.files(dir)) / 2)) {
  a <- tree(file.path(dir, paste0(i, "a"))); b <- tree(file.path(dir, paste0(i, "b")))
  cat(if (is.null(a) && is.null(b)) "error" else if (identical(a, b)) "same" else "differ", "\n")
}
`

// trees asks the parser of the language whether both versions of each pair mean
// the same.
func trees(t *testing.T, lang language, list [][2]string) []string {
	t.Helper()
	var c *exec.Cmd
	if lang == python {
		var in [][2]string
		for _, x := range list {
			in = append(in, [2]string{base64.StdEncoding.EncodeToString([]byte(x[0])), base64.StdEncoding.EncodeToString([]byte(x[1]))})
		}
		b, _ := json.Marshal(in)
		c = exec.Command("python3", "-c", pythonOracle)
		c.Stdin = strings.NewReader(string(b))
	} else {
		dir := t.TempDir()
		for i, x := range list {
			for j, s := range x {
				if err := os.WriteFile(filepath.Join(dir, fmt.Sprint(i+1)+"ab"[j:j+1]), []byte(s), 0600); err != nil {
					t.Fatal(err)
				}
			}
		}
		c = exec.Command("Rscript", "--vanilla", "-e", rOracle, dir)
	}
	if _, err := exec.LookPath(c.Args[0]); err != nil {
		t.Skip("no parser here: ", c.Args[0])
	}
	c.Env = append(os.Environ(), "LC_ALL=en_US.UTF-8")
	b, err := c.Output()
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	if lang == rlang {
		out = strings.Fields(string(b))
	} else if err = json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	if len(out) != len(list) {
		t.Fatal(len(out), len(list))
	}
	return out
}

// What is called cosmetic is the same program to the parser of the language.
// There is none for Stata.
func TestParsers(t *testing.T) {
	for name, x := range map[string]struct {
		lang  language
		pairs []pair
	}{"case.py": {python, pythonPairs}, "case.R": {rlang, rPairs}} {
		t.Run(name, func(t *testing.T) {
			var list [][2]string
			for _, p := range x.pairs {
				if p.want == "cosmetic" {
					list = append(list, [2]string{p.old, p.new})
				}
			}
			for i, got := range trees(t, x.lang, list) {
				if got != "same" {
					t.Errorf("%s: %q", got, list[i])
				}
			}
		})
	}
}

// corpus is what the random edits start from.
func corpus(t *testing.T, lang language) (out []string) {
	pairs := pythonPairs
	if lang == rlang {
		pairs = rPairs
	} else if lang == stata {
		pairs = stataPairs
	} else {
		files, _ := filepath.Glob("../../examples/p13-paper/*.py")
		for _, f := range files {
			b, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			if len(b) < 12000 {
				out = append(out, string(b))
			}
		}
	}
	joined := ""
	for _, p := range pairs {
		out = append(out, p.old)
		if p.want == "cosmetic" && !strings.ContainsAny(p.old, "\r\ufeff") && !strings.Contains(p.old, "coding") && strings.HasSuffix(p.old, "\n") {
			joined += p.old
		}
	}
	return append(out, joined, joined, joined)
}

var scraps = []string{" ", "  ", "\t", "\n", "\n\n", "# a", " # a\n", "\n# a\n", "\\\n", "\\", "'", `"`, `"""`, "'''", "(", ")", "[", "]", "{", "}", "#", "%", "`", "*", "//", " // a\n",
	"/*", "*/", " /* a */ ", " ///\n", ";", "0", "x", ".", "_", "-", "<", "=", "f'", "r\"(", "eval", "\r", "\u200b", "é", "|"}

func edit(r *rand.Rand, s string) string {
	at := r.IntN(len(s) + 1)
	switch r.IntN(5) {
	case 0: // take something out
		return s[:at] + s[min(len(s), at+1+r.IntN(3)):]
	case 1: // at the end of a line, where comments are
		if i := strings.IndexByte(s[at:], '\n'); i >= 0 {
			at += i
		}
	}
	return s[:at] + scraps[r.IntN(len(scraps))] + s[at:]
}

// Random edits anywhere in a script: what is called cosmetic must be the same
// program, and must not be so when a token is another.
func TestRandomEdits(t *testing.T) {
	for name, lang := range map[string]language{"case.py": python, "case.R": rlang} {
		t.Run(name, func(t *testing.T) {
			r := rand.New(rand.NewPCG(7, uint64(lang)))
			from := corpus(t, lang)
			var list [][2]string
			for range 60000 {
				old := from[r.IntN(len(from))]
				new := edit(r, old)
				if old != new && between(name, old, new).Cosmetic() {
					list = append(list, [2]string{old, new})
				}
				if len(list) == 3000 {
					break
				}
			}
			if len(list) < 1000 {
				t.Fatal("too few", len(list))
			}
			failed, same := 0, 0
			for i, got := range trees(t, lang, list) {
				if got == "same" {
					same++
				} else if got == "differ" {
					if failed++; failed < 6 {
						t.Errorf("not the same program:\n%s\n---\n%s", list[i][0], list[i][1])
					}
				}
			}
			if same < len(list)/2 {
				t.Error("the parser read only", same, "of", len(list))
			}
		})
	}
}

func FuzzScripts(f *testing.F) {
	for i, list := range [][]pair{pythonPairs, rPairs, stataPairs} {
		for _, p := range list {
			f.Add(uint8(i), p.old, p.new)
		}
	}
	f.Fuzz(func(t *testing.T, lang uint8, old, new string) {
		name := []string{"case.py", "case.R", "case.do"}[lang%3]
		v := between(name, old, new)
		if !reflect.DeepEqual(v, between(name, old, new)) {
			t.Fatal("two answers")
		}
		if answer(v) != answer(between(name, new, old)) {
			t.Fatal("another answer the other way round")
		}
		if v.State == Decided == (len(v.Classes) == 0) || v.State == Undecided && slices.Contains(v.Classes, Cosmetic) {
			t.Fatal(v)
		}
		if marks := map[string]string{"case.do": "/*\"`"}[name] + "#'\\\"`"; v.Cosmetic() && !strings.ContainsAny(old+new, marks) && letters(old) != letters(new) {
			t.Fatalf("not only space: %q %q", old, new)
		}
	})
}

// letters is what is left without white space.
func letters(s string) string {
	return strings.Join(strings.Fields(strings.TrimPrefix(s, "\ufeff")), "")
}

func sha(s string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(s))) }
