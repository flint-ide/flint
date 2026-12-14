package syntax

import (
	"fmt"
	"strings"
)

var kindAbbrev = [NumKinds]string{"plain", "kw", "str", "num", "com", "fn", "type", "prop", "def", "punct"}

// render tokenizes src line by line with the language's tokenizer and writes
// every span as text:kind, spans joined by " ", lines by " / " (a line with
// no spans is "-"), so a test reads as the highlighting a person would see.
func render(lang, src string) string {
	t := TokenizerFor(lang)
	st := State(0)
	var lines []string
	for _, ln := range strings.Split(src, "\n") {
		var sp []Span
		sp, st = t.TokenizeLine(ln, st, nil)
		var parts []string
		for _, s := range sp {
			parts = append(parts, fmt.Sprintf("%s:%s", strings.ReplaceAll(ln[s.Start:s.End], " ", "·"), kindAbbrev[s.Kind]))
		}
		if len(parts) == 0 {
			parts = []string{"-"}
		}
		lines = append(lines, strings.Join(parts, " "))
	}
	return strings.Join(lines, " / ")
}

// allLangs lists every language id with a tokenizer.
var allLangs = []string{LangGo, LangPython, LangJavaScript, LangModule, LangTypeScript, LangTSX, LangJSON, LangYAML,
	LangMarkdown, LangHTML, LangCSS, LangSQL, LangShell, LangGoMod, LangTOML, LangProto, LangProperties, LangXML,
	LangRust, LangHTTP, LangDockerfile}

// samples is a short, representative source per language: the seeds of the
// fuzz test and the repeated unit of the benchmarks.
var samples = map[string]string{
	LangGo:         "package main\n\n// Add adds.\nfunc Add(a, b int) int {\n\ts := `raw\nstring`\n\t/* block\n\tcomment */\n\treturn a + b // sum\n}\n",
	LangPython:     "import os\n\n@dec\nclass A(B):\n    \"\"\"Doc\n    string.\"\"\"\n    def m(self, x=None):\n        s = f'{x}' + r'\\d' + \"a\\n\"\n        return self.y.z(1_000, 0x1f, 2.5e3j) # c\n",
	LangJavaScript: "const a = `x ${b + `y ${c}`} z`;\nfunction f(x) { return /re[/]+/g.test(x) ? x / 2 : null }\nclass A extends B { #p = 1; m() { return this.#p?.q(1n) } }\n/* block\ncomment */ const el = <div className=\"a\" {...p}>hi</div>;\n",
	LangModule:     "export default async function* g(a) { for await (const x of a) yield `${x}` }\n// c\nlet o = {a: 1, 'b': [2, 3]}\n",
	LangTypeScript: "interface Foo<T> extends Bar { n: number; m?(x: T): Map<string, Foo<T>> }\nenum E { A = 1 }\ntype U = string | Foo<number>\nconst f = (a: number, b?: Foo): Baz => ({k: a} as Qux)\n",
	LangTSX:        "const C: React.FC<Props> = ({a}) => <div className=\"x\" onClick={() => go(`/${a}`)}>{a}</div>\n",
	LangJSON:       "{\n  \"a\": [1, -2.5e3, true, null],\n  \"b\": {\"c\": \"d\\\"e\"}\n}\n",
	LangYAML:       "# c\nname: x\nlist:\n  - a: 1\n  - &anc !!str 'q'\nscript: |\n  echo hi: there\n\n  # not a comment\nflow: [1, {a: b}]\ntext: \"multi\n  line\"\n---\nk: *anc\n",
	LangMarkdown:   "# Title\n\nSome *text* with `code`, a [link](http://x.y \"t\") and ![img](a.png).\n\n```go\nfunc() {}\n```\n\n- item [ref][r]\n[r]: http://x\n<!-- c\nd -->\n",
	LangHTML:       "<!DOCTYPE html>\n<html lang=\"en\">\n<!-- c -->\n<style>\n a { color: red }\n</style>\n<script>\n const a = `x`; // c\n</script>\n<p class=\"a\" id=b>t &amp; u</p>\n</html>\n",
	LangCSS:        "@media (min-width: 10px) {\n  .a:hover > #b, a::before { color: red; margin: -1.5em 10px !important; background: url(x.png) #fff; width: calc(100% - var(--w)) }\n}\n/* c\n*/ a[href^=\"x\"] { transition: all .3s }\n",
	LangSQL:        "-- c\nSELECT a, count(*) FROM t WHERE x >= 1.5e3 AND y = 'it''s' /* b\nc */ ORDER BY 1;\nCREATE TABLE \"T\" (id serial PRIMARY KEY, n varchar(10) NOT NULL);\nDO $$ BEGIN\n null; END $$;\n",
	LangShell:      "#!/bin/sh\nFOO=bar echo \"hi $FOO ${X} $(ls)\" --flag -x 12 # c\ncat <<EOF\nline $x\nEOF\nif true; then exit; fi\necho 'multi\nline'\n",
	LangGoMod:      "module github.com/x/y // c\n\ngo 1.22\n\nrequire (\n\tgithub.com/a/b v1.2.3\n\tc.d/e v0.0.0-20240101010101-abcdef012345 // indirect\n)\nreplace a => ../b\n",
	LangTOML:       "# c\n[server]\nname = \"x\"\nports = [1, 2]\nd = 2020-01-01T00:00:00Z\ns = \"\"\"a\nb\"\"\"\narr = [\n 1,\n 2\n]\n",
	LangProto:      "syntax = \"proto3\";\nmessage A { optional int32 x = 1; // c\n  repeated string s = 2; }\n",
	LangProperties: "# c\n[sec]\nA=b\\\n c\nK : v\nX\n",
	LangXML:        "<?xml version=\"1.0\"?>\n<a b=\"c\">&amp;<!-- x --><d/></a>\n",
	LangRust:       "fn main() { let mut x: u8 = 0x1F; let c = 'a'; println!(\"a\\\"b\"); r#\"raw\nstill\"#; /* c\nd */ x += 1 }\nstruct S<'a>(&'a str);\n",
	LangHTTP:       "### r\n@host = http://x\n# @name a\nPOST {{host}}/a HTTP/1.1\nContent-Type: application/json\n\n{\"a\": 1, \"b\": {{v}}, \"c\": true}\n",
	LangDockerfile: "FROM golang:1.22 AS build\n# c\nRUN go build \\\n  -o \"x\"\nEXPOSE 8080\n",
}
