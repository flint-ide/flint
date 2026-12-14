package syntax

import "testing"

type tokCase struct {
	name, src, want string
}

func runCases(t *testing.T, lang string, cases []tokCase) {
	t.Helper()
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := render(lang, c.src); got != c.want {
				t.Errorf("%q\n got  %s\n want %s", c.src, got, c.want)
			}
		})
	}
}

func TestTokens_LangGo(t *testing.T) {
	runCases(t, LangGo, []tokCase{
		{"func and raw string", "func f(x int) string { return `a\nb` }",
			"func:kw f:fn (:punct x:plain int:type ):punct string:type {:punct return:kw `a:str / b`:str }:punct"},
		{"block comment spans lines", "x := 1 /* a\nb */ + 2",
			"x:plain :=:punct 1:num /*·a:com / b·*/:com +:punct 2:num"},
		{"escapes in strings", "s := \"a\\\"b\" + 'c'",
			"s:plain :=:punct \"a\\\"b\":str +:punct 'c':str"},
	})
}

func TestTokens_LangJavaScript(t *testing.T) {
	runCases(t, LangJavaScript, []tokCase{
		{"keywords and constants", "const a = true && null || this;",
			"const:kw a:def =:punct true:num &&:punct null:num ||:punct this:kw ;:punct"},
		{"definitions and calls", "function foo(a) { let b = bar(a); return b.baz.qux(1) }",
			"function:kw foo:fn (:punct ):punct {:punct let:kw b:def =:punct bar:fn (:punct );:punct return:kw .:punct baz:prop .:punct qux:fn (:punct 1:num ):punct }:punct"},
		{"class and new", "class A extends B { m() { return new Map() } }",
			"class:kw A:type extends:kw {:punct m:fn ():punct {:punct return:kw new:kw Map:type ():punct }:punct }:punct"},
		{"numbers", "x = [0x1F, 1_000, 2.5e-3, .5, 10n, 0b101]",
			"=:punct [:punct 0x1F:num ,:punct 1_000:num ,:punct 2.5e-3:num ,:punct .5:num ,:punct 10n:num ,:punct 0b101:num ]:punct"},
		{"strings with escapes", "s = 'it\\'s' + \"a\\nb\" + 'x'",
			"=:punct 'it:str s':str +:punct \"a:str b\":str +:punct 'x':str"},
		{"line and block comments", "a(); // c\n/* b1\nb2 */ b()",
			"a:fn ();:punct //·c:com / /*·b1:com / b2·*/:com b:fn ():punct"},
		{"template literal", "t = `a ${x + 1} b`",
			"=:punct `a·:str ${:punct +:punct 1:num }:punct ·b`:str"},
		{"nested template literal", "t = `a ${f(`b ${c} d`)} e`",
			"=:punct `a·:str ${:punct f:fn (:punct `b·:str ${:punct }:punct ·d`:str )}:punct ·e`:str"},
		{"template literal across lines", "t = `line1\nline2 ${\nx\n} end`; y",
			"=:punct `line1:str / line2·:str ${:punct / - / }:punct ·end`:str ;:punct"},
		{"object braces inside interpolation", "t = `a ${ {k: 1}.k } b`",
			"=:punct `a·:str ${:punct {:punct k:prop ::punct 1:num }.:punct k:prop }:punct ·b`:str"},
		{"regex literal", "x = /ab+c[/]\\//gi.test(s)",
			"=:punct /ab+c[/]\\//gi:str .:punct test:fn (:punct ):punct"},
		{"division is not a regex", "x = a / b / c; y = (a) / 2; z = arr[0] / 3",
			"=:punct /:punct /:punct ;:punct =:punct (:punct ):punct /:punct 2:num ;:punct =:punct [:punct 0:num ]:punct /:punct 3:num"},
		{"regex after keyword and a statement paren", "if (x) /a/.test(y); return /b/; f(1) / 2",
			"if:kw (:punct ):punct /a/:str .:punct test:fn (:punct );:punct return:kw /b/:str ;:punct f:fn (:punct 1:num ):punct /:punct 2:num"},
		{"label and ternary", "outer: for (;;) { x = a ? b : c }",
			"outer:def ::punct for:kw (;;):punct {:punct =:punct ?:punct ::punct }:punct"},
		{"object keys and spread", "o = {a: 1, 'b': 2, ...c}",
			"=:punct {:punct a:prop ::punct 1:num ,:punct 'b':str ::punct 2:num ,:punct ...:punct }:punct"},
		{"optional chaining and private names", "a?.b?.(1); this.#p",
			"?.:punct b:prop ?.(:punct 1:num );:punct this:kw .:punct #p:prop"},
		{"hashbang", "#!/usr/bin/env node\nlet x",
			"#!/usr/bin/env·node:com / let:kw x:def"},
		{"jsx element", "const e = <Foo bar=\"x\" baz={y}>hi</Foo>;",
			"const:kw e:def =:punct <:punct bar:prop =:punct \"x\":str baz:prop ={:punct }>:punct </:punct >;:punct"},
		{"jsx self closing", "r = <img src=\"a.png\" />",
			"=:punct <:punct src:prop =:punct \"a.png\":str />:punct"},
		{"unterminated string ends at the line", "a = 'oops\nb = 1",
			"=:punct 'oops:str / =:punct 1:num"},
	})
}

func TestTokens_LangTypeScript(t *testing.T) {
	runCases(t, LangTypeScript, []tokCase{
		{"typed parameters and object keys", "function f(a: number, b?: Foo) { return {k: a} }",
			"function:kw f:fn (:punct a:def ::punct number:type ,:punct b:def ?::punct Foo:type ):punct {:punct return:kw {:punct k:prop ::punct }:punct }:punct"},
		{"types", "const a: string = 'x'; interface Foo extends Bar { n: number }",
			"const:kw a:def ::punct string:type =:punct 'x':str ;:punct interface:kw Foo:type extends:kw Bar:type {:punct n:prop ::punct number:type }:punct"},
		{"type names after colon and extends", "function f(x: Foo, y: Map<string, Bar>): Baz { return x as Qux }",
			"function:kw f:fn (:punct x:def ::punct Foo:type ,:punct y:def ::punct Map:type <:punct string:type ,:punct >)::punct Baz:type {:punct return:kw as:kw Qux:type }:punct"},
		{"enum and type alias", "enum Color { Red }\ntype T = string | number",
			"enum:kw Color:type {:punct }:punct / type:kw T:type =:punct string:type |:punct number:type"},
		{"identifiers named like keywords", "type(x); const type = 1; module.exports = 2",
			"type:fn (:punct );:punct const:kw type:def =:punct 1:num ;:punct .:punct exports:prop =:punct 2:num"},
	})
}

func TestTokens_LangModule(t *testing.T) {
	runCases(t, LangModule, []tokCase{
		{"less than is an operator without JSX", "if (a < b && c > d) {}",
			"if:kw (:punct <:punct &&:punct >:punct ):punct {}:punct"},
	})
}

func TestTokens_LangTSX(t *testing.T) {
	runCases(t, LangTSX, []tokCase{
		{"tsx element and generics", "const x: Array<number> = []; const el = <div className=\"a\">t</div>",
			"const:kw x:def ::punct Array:type <:punct number:type >:punct =:punct [];:punct const:kw el:def =:punct <:punct className:prop =:punct \"a\":str >:punct </:punct >:punct"},
	})
}

func TestTokens_LangPython(t *testing.T) {
	runCases(t, LangPython, []tokCase{
		{"keywords and defs", "def f(a, b=None):\n    return a if b else True",
			"def:kw f:fn (:punct ,:punct =:punct None:num )::punct / return:kw if:kw else:kw True:num"},
		{"class and decorator", "@dec\nclass A(B):\n    pass",
			"- / class:kw A:type (:punct )::punct / pass:kw"},
		{"calls and attributes", "x = self.a.b(1) + len(y)",
			"=:punct .:punct a:prop .:punct b:fn (:punct 1:num ):punct +:punct len:fn (:punct ):punct"},
		{"numbers", "n = [0x1f, 1_000, 3.14, 1e10, 2j, .5]",
			"=:punct [:punct 0x1f:num ,:punct 1_000:num ,:punct 3.14:num ,:punct 1e10:num ,:punct 2j:num ,:punct .5:num ]:punct"},
		{"string prefixes", "s = (b'a', r'\\d', f\"x{y}\", rb\"\\n\", u'z')",
			"=:punct (:punct b'a':str ,:punct r'\\d':str ,:punct f\"x{y}\":str ,:punct rb\"\\n\":str ,:punct u'z':str ):punct"},
		{"escapes", "s = \"a\\n\\\"b\"",
			"=:punct \"a:str b\":str"},
		{"triple quoted string across lines", "x = \"\"\"doc\nmore \\n here\n\"\"\" + 1",
			"=:punct \"\"\"doc:str / more·:str ·here:str / \"\"\":str +:punct 1:num"},
		{"triple single quotes and code after", "a = '''x'''; b = 1",
			"=:punct '''x''':str ;:punct =:punct 1:num"},
		{"raw triple quoted keeps backslashes", "x = r'''a\\\nb''' + 1",
			"=:punct r'''a\\:str / b''':str +:punct 1:num"},
		{"comment", "x = 1  # note\n# whole line",
			"=:punct 1:num #·note:com / #·whole·line:com"},
		{"soft keywords", "match x:\n    case 1:\n        pass\nmatch = 2",
			"match:kw ::punct / 1:num ::punct / pass:kw / =:punct 2:num"},
	})
}

func TestTokens_LangJSON(t *testing.T) {
	runCases(t, LangJSON, []tokCase{
		{"object", "{\"a\": 1, \"b\": [true, false, null], \"c\": \"x\\\"y\", \"d\": -2.5e+3}",
			"{:punct \"a\":prop ::punct 1:num ,:punct \"b\":prop ::punct [:punct true:num ,:punct false:num ,:punct null:num ],:punct \"c\":prop ::punct \"x\\\"y\":str ,:punct \"d\":prop ::punct -2.5e+3:num }:punct"},
		{"nested", "{\n  \"k\": {\"n\": []}\n}",
			"{:punct / \"k\":prop ::punct {:punct \"n\":prop ::punct []}:punct / }:punct"},
	})
}

func TestTokens_LangYAML(t *testing.T) {
	runCases(t, LangYAML, []tokCase{
		{"mapping", "name: x\nvalue: 'q'\n\"k\": 1",
			"name:prop ::punct / value:prop ::punct 'q':str / \"k\":prop ::punct"},
		{"comments and sequences", "# top\nlist:\n  - a # tail\n  - b: 1",
			"#·top:com / list:prop ::punct / -:punct #·tail:com / -:punct b:prop ::punct"},
		{"anchors, aliases, tags", "a: &x !!str v\nb: *x",
			"a:prop ::punct &x:def !!str:type / b:prop ::punct *x:def"},
		{"block scalar", "run: |\n  echo a: b\n  # not a comment\n\n  more\nnext: 1",
			"run:prop ::punct |:str / - / - / - / - / next:prop ::punct"},
		{"folded scalar with modifiers", "t: >-\n    text\n  \nu: 2",
			"t:prop ::punct >-:str / - / - / u:prop ::punct"},
		{"block scalar in a sequence", "- |\n  body: x\n- k: y",
			"-:punct |:str / - / -:punct k:prop ::punct"},
		{"flow collections", "a: [1, 'b', {c: d}]",
			"a:prop ::punct [:punct ,:punct 'b':str ,:punct {:punct c:prop ::punct }]:punct"},
		{"document marks and directives", "%YAML 1.2\n---\na: 1\n...",
			"%YAML:kw / - / a:prop ::punct / -"},
		{"multi-line double quoted", "a: \"one\n  two\" # end\nb: 1",
			"a:prop ::punct \"one:str / ··two\":str #·end:com / b:prop ::punct"},
		{"key with colon in value", "url: http://x:80/a",
			"url:prop ::punct"},
	})
}

func TestTokens_LangMarkdown(t *testing.T) {
	runCases(t, LangMarkdown, []tokCase{
		{"headings", "# One\n## Two ##\n####### seven",
			"One:kw / Two:kw / -"},
		{"links and images", "see [text](http://x.y/z \"t\") and ![alt](a.png)",
			"text:str http://x.y/z:str \"t\":str alt:str a.png:str"},
		{"inline code is plain", "a `[x](y)` b",
			"-"},
		{"fenced code block", "```go\nfunc() { // c\n```\nafter [l](u)",
			"go:def / - / - / l:str u:str"},
		{"tilde fence needs a long enough close", "~~~~\n~~~\n~~~~\nout # no",
			"- / - / - / -"},
		{"reference links", "[a][b]\n[b]: http://x \"T\"",
			"a:str b:def / [b]:def http://x:str \"T\":str"},
		{"html comment across lines", "a <!-- c\nd --> e [l](u)",
			"<!--·c:com / d·-->:com l:str u:str"},
		{"inline html and autolink", "<b class=\"c\">x</b> <http://a.b> https://c.d/e.",
			"<:punct class:prop =:punct \"c\":str >:punct </:punct >:punct <http://a.b>:str https://c.d/e:str"},
		{"entities and escapes", "&amp; \\[x](y)",
			"&amp;:str"},
	})
}

func TestTokens_LangHTML(t *testing.T) {
	runCases(t, LangHTML, []tokCase{
		{"tags and attributes", "<div class=\"a\" id=b data-x='1' hidden>x &amp; y</div>",
			"<:punct class:prop =:punct \"a\":str id:prop =:punct b:prop data-x:prop =:punct '1':str hidden:prop >:punct &amp;:str </:punct >:punct"},
		{"comment across lines", "<!-- a\nb --><p>",
			"<!--·a:com / b·-->:com <:punct >:punct"},
		{"doctype", "<!DOCTYPE html>\n<html lang=\"en\">",
			"- / <:punct lang:prop =:punct \"en\":str >:punct"},
		{"script is javascript", "<script>\n  const a = \"s\"; // c\n</script>\n<p>",
			"<:punct >:punct / const:kw a:def =:punct \"s\":str ;:punct //·c:com / </:punct >:punct / <:punct >:punct"},
		{"style is css", "<style>\n a { color: red }\n</style>",
			"<:punct >:punct / {:punct color:prop ::punct red:num }:punct / </:punct >:punct"},
		{"script and style on one line", "<script>let a=1</script><style>b{c:d}</style>",
			"<:punct >:punct let:kw a:def =:punct 1:num </:punct ><:punct >:punct {:punct c:prop ::punct d:num }</:punct >:punct"},
		{"module script type", "<script type=\"module\" src=\"a.js\">var x</script>",
			"<:punct type:prop =:punct \"module\":str src:prop =:punct \"a.js\":str >:punct var:kw x:def </:punct >:punct"},
		{"other script types are plain", "<script type=\"text/template\">\n <b>x</b>\n</script>\n<i>",
			"<:punct type:prop =:punct \"text/template\":str >:punct / - / </:punct >:punct / <:punct >:punct"},
		{"attribute value across lines", "<a title=\"x\n y\" href=z>",
			"<:punct title:prop =:punct \"x:str / ·y\":str href:prop =:punct z:prop >:punct"},
		{"tag split over lines", "<input\n  disabled\n  value=\"1\"\n/>",
			"<:punct / disabled:prop / value:prop =:punct \"1\":str / />:punct"},
	})
}

func TestTokens_LangCSS(t *testing.T) {
	runCases(t, LangCSS, []tokCase{
		{"rule", "a.b:hover > #c, d::after { color: red; margin: 0 -1.5em; }",
			".b:hover:type >:punct #c:def ,:punct ::after:type {:punct color:prop ::punct red:num ;:punct margin:prop ::punct 0:num -1.5:num ;:punct }:punct"},
		{"at-rules", "@import url(x.css);\n@media (min-width: 10px) and screen {\n  a { top: 0 }\n}",
			"@import:kw url:kw (:punct x.css:str );:punct / @media:kw (:punct min-width:prop ::punct 10:num ):punct and:kw screen:kw {:punct / {:punct top:prop ::punct 0:num }:punct / }:punct"},
		{"important and functions", "a { width: calc(100% - var(--w)) !important; background: url(\"a.png\") #fff }",
			"{:punct width:prop ::punct calc:kw (:punct 100:num -:punct var:kw (:punct )):punct !important:kw ;:punct background:prop ::punct url:kw (:punct \"a.png\":str ):punct }:punct"},
		{"comments across lines", "/* a\nb */ a { } /* c */",
			"/*·a:com / b·*/:com {:punct }:punct /*·c·*/:com"},
		{"attribute selectors and strings", "a[href^=\"x\"], input[type=text] { content: \"q\" }",
			"[:punct href:prop ^=:punct \"x\":str ],:punct [:punct type:prop =:punct text:prop ]:punct {:punct content:prop ::punct \"q\":str }:punct"},
		{"nested rules", "a {\n  &:hover { top: 0 }\n  b { c: d }\n}",
			"{:punct / &:punct :hover:type {:punct top:prop ::punct 0:num }:punct / {:punct c:prop ::punct d:num }:punct / }:punct"},
		{"keyframes", "@keyframes x {\n  from { top: 0 }\n  50% { top: 1px }\n}",
			"@keyframes:kw {:punct / from:kw {:punct top:prop ::punct 0:num }:punct / 50:num {:punct top:prop ::punct 1:num }:punct / }:punct"},
		{"declaration across lines", "a {\n  margin:\n    0 auto;\n  color: red\n}",
			"{:punct / margin:prop ::punct / 0:num auto:num ;:punct / color:prop ::punct red:num / }:punct"},
	})
}

func TestTokens_LangSQL(t *testing.T) {
	runCases(t, LangSQL, []tokCase{
		{"select", "SELECT a, count(*) FROM t WHERE x >= 1.5e3 AND y = 'it''s' ORDER BY 1;",
			"SELECT:kw ,:punct count:kw (*):punct FROM:kw WHERE:kw >=:punct 1.5e3:num AND:kw =:punct 'it''s':str ORDER:kw BY:kw 1:num ;:punct"},
		{"comments", "-- line\nSELECT 1 /* a\nb */ + 2",
			"--·line:com / SELECT:kw 1:num /*·a:com / b·*/:com +:punct 2:num"},
		{"types and quoted identifiers", "CREATE TABLE \"T\" (id serial PRIMARY KEY, n varchar(10) NOT NULL, ok boolean DEFAULT true)",
			"CREATE:kw TABLE:kw \"T\":str (:punct id:kw serial:type PRIMARY:kw KEY:kw ,:punct varchar:type (:punct 10:num ):punct NOT:kw NULL:num ,:punct boolean:type DEFAULT:kw true:num ):punct"},
		{"string across lines", "SELECT 'a\nb' || 'c'",
			"SELECT:kw 'a:str / b':str ||:punct 'c':str"},
		{"dollar quoting", "DO $$ BEGIN\n  PERFORM 1;\nEND $$; SELECT 2",
			"DO:kw $$·BEGIN:str / ··PERFORM·1;:str / END·$$:str ;:punct SELECT:kw 2:num"},
		{"case insensitive", "select Null, FALSE from T",
			"select:kw Null:num ,:punct FALSE:num from:kw"},
		{"casts and operators", "SELECT a::int, b->>'k' FROM t",
			"SELECT:kw :::punct int:type ,:punct ->>:punct 'k':str FROM:kw"},
	})
}

func TestTokens_LangShell(t *testing.T) {
	runCases(t, LangShell, []tokCase{
		{"assignment and variables", "FOO=bar echo \"hi $FOO ${X}\" $Y",
			"FOO:def =:punct \"hi·:str $FOO:def ·:str ${X}:def \":str $Y:def"},
		{"options and numbers", "ls -la --color 12 # tail",
			"-la:prop --color:prop 12:num #·tail:com"},
		{"keywords", "if true; then exit; fi",
			"if:kw true:num then:kw exit:kw fi:kw"},
		{"single quotes across lines", "echo 'a\nb $c' d",
			"'a:str / b·$c':str"},
		{"here-document", "cat <<EOF\nx $y # z\nEOF\necho done",
			"<<EOF:str / x·$y·#·z:str / EOF:str / done:kw"},
		{"quoted here-document delimiter", "cat <<-'END'\nbody\nEND",
			"<<-'END':str / body:str / END:str"},
		{"shebang and comment", "#!/bin/sh\n# c",
			"- / #·c:com"},
		{"escapes", "echo \\\" \"a\\\"b\" c",
			"\"a\\\"b\":str"},
	})
}

func TestTokens_LangRust(t *testing.T) {
	runCases(t, LangRust, []tokCase{
		{"fn and let", "fn main() { let mut x: u8 = 0x1F + 1_0; }",
			"fn:kw main:def let:kw mut:kw x:def u8:num =:punct 0x1F:num +:punct 1_0:num"},
		{"strings, chars and lifetimes", "let a = \"s\\\"t\"; let c = 'x'; let n = '\\n'; fn f<'a>(x: &'a str) {}",
			"let:kw a:def =:punct \"s\\\"t\":str let:kw c:def =:punct 'x':str let:kw n:def =:punct '\\n':str fn:kw f:def <:punct >:punct str:num"},
		{"raw strings across lines", "let r = r#\"a\nb\"#;\nx",
			"let:kw r:def =:punct r#\"a:str / b\"#:str / -"},
		{"block comment across lines", "/* a\nb */ let y",
			"/*·a:com / b·*/:com let:kw y:def"},
		{"macros, atoms and builtins", "println!(\"a\"); let o: Option<i32> = Some(1); true",
			"\"a\":str let:kw o:def Option:num <:punct i32:num >:punct =:punct 1:num"},
		{"struct and impl", "pub struct S; impl S { pub fn new() -> Self { S } }",
			"pub:kw struct:kw S:def impl:kw pub:kw fn:kw new:def ->:punct Self:num"},
	})
}

func TestTokens_LangProto(t *testing.T) {
	runCases(t, LangProto, []tokCase{
		{"message", "syntax = \"proto3\";\nmessage A { optional int32 x = 1; // c\n}",
			"syntax:kw \"proto3\":str / message:kw optional:kw int32:kw 1:num //·c:com / -"},
		{"case-insensitive keywords and numbers", "MESSAGE B { repeated string s = -2; double d = 1.5e3; }",
			"MESSAGE:kw repeated:kw string:kw -2:num double:kw 1.5e3:num"},
	})
}

func TestTokens_LangGoMod(t *testing.T) {
	runCases(t, LangGoMod, []tokCase{
		{"directives and versions", "module github.com/x/y // c\n\ngo 1.22\nrequire github.com/a/b v1.2.3",
			"module:kw //·c:com / - / go:kw 1.22:num / require:kw v1.2.3:num"},
		{"require block", "require (\n\tgithub.com/a/b v1.2.3 // indirect\n\tc.d/e v0.0.0-20240101010101-abcdef012345\n)\nreplace a => ../b",
			"require:kw (:punct / v1.2.3:num //·indirect:com / v0.0.0-20240101010101-abcdef012345:num / ):punct / replace:kw =>:punct"},
		{"go.sum hash", "github.com/a/b v1.2.3 h1:AbC+/d=\ngithub.com/a/b v1.2.3/go.mod h1:xyz=",
			"v1.2.3:num h1:AbC+/d=:str / v1.2.3:num h1:xyz=:str"},
	})
}

func TestTokens_LangTOML(t *testing.T) {
	runCases(t, LangTOML, []tokCase{
		{"tables and keys", "# c\n[server]\nname = \"x\"\nport = 80\nok = true",
			"#·c:com / [server]:num / name:prop \"x\":str / port:prop 80:num / ok:prop true:num"},
		{"arrays across lines", "ports = [1, 2]\nlist = [\n  1,\n  \"a\",\n]\nafter = 2",
			"ports:prop [:punct 1:num 2:num ]:punct / list:prop [:punct / 1:num / \"a\":str / ]:punct / after:prop 2:num"},
		{"multi-line strings", "s = \"\"\"a\nb\"\"\"\nt = 'x'\n[[array]]",
			"s:prop \"\"\"a:str / b\"\"\":str / t:prop 'x':str / [[array]]:num"},
		{"dates and negative numbers", "d = 2020-01-01T00:00:00Z\nn = -1.5",
			"d:prop 2020-01-01T00:00:00Z:num / n:prop -1.5:num"},
	})
}

func TestTokens_LangProperties(t *testing.T) {
	runCases(t, LangProperties, []tokCase{
		{"keys, comments, sections", "# c\n; d\n[sec]\nA=b\nK : v",
			"#·c:com / ;·d:com / [sec]:kw / A:def / K·:def"},
		{"continued value", "A=b\\\n c=d\nB=1",
			"A:def / - / B:def"},
	})
}

func TestTokens_LangDockerfile(t *testing.T) {
	runCases(t, LangDockerfile, []tokCase{
		{"instructions", "FROM golang:1.22 AS build\nRUN go build -o /x .\nEXPOSE 8080",
			"FROM:kw AS:kw / RUN:kw / EXPOSE:kw 8080:num"},
		{"comments, continuation and strings", "# c\nrun echo \"a\" \\\n  && echo 'b'\nCOPY . .",
			"#·c:com / run:kw \"a\":str / 'b':str / COPY:kw"},
	})
}

func TestTokens_LangXML(t *testing.T) {
	runCases(t, LangXML, []tokCase{
		{"elements", "<?xml version=\"1.0\"?>\n<a b=\"c\">&amp;<!-- x --><d/></a>",
			"- / <:punct b:prop =:punct \"c\":str >:punct &amp;:num <!--·x·-->:com <:punct /></:punct >:punct"},
	})
}

func TestTokens_LangHTTP(t *testing.T) {
	runCases(t, LangHTTP, []tokCase{
		{"request with headers and json body", "### r\n@host = http://x\nPOST {{host}}/a?b=1 HTTP/1.1\nContent-Type: application/json\n\n{\"a\": 1, \"b\": {{v}}, \"c\": true}",
			"###·r:kw / @host:def =:punct ·http://x:str / POST:kw {{host}}:num /a?b=1:str HTTP/1.1:type / Content-Type:prop ::punct / - / \"a\":str 1:num \"b\":str {{v}}:num \"c\":str true:num"},
		{"comments and directives", "# plain\n# @name get\nGET http://x\n# header comment\nAccept: */*",
			"#·plain:com / #·:com @name:kw ·get:com / GET:kw http://x:str / #·header·comment:com / Accept:prop ::punct"},
		{"body file reference", "POST http://x\n\n< ./body.json",
			"POST:kw http://x:str / - / <:punct ·./body.json:str"},
	})
}
