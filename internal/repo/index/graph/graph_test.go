package graph

import (
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"deepcode/internal/platform/storage"
	"deepcode/internal/repo/index/graphstore"
)

// TestResolve: Go imports name every non-test file of a package through the
// longest matching go.mod; relative JavaScript and TypeScript specifiers name
// a file as Node and TypeScript look one up; a Markdown include names an
// indexed file of any language relative to the guide; the rest name nothing.
func TestResolve(t *testing.T) {
	files := []file{
		{path: "main.go", lang: "go", imports: []string{"fmt", "example.com/m/pkg", "example.com/other/y", "example.com/m", "example.com/m/tools/v2/x"}},
		{path: "util.go", lang: "go"},
		{path: "pkg/a.go", lang: "go"},
		{path: "pkg/b.go", lang: "go"},
		{path: "pkg/a_test.go", lang: "go", imports: []string{"example.com/m/pkg"}},
		{path: "lib/y/y.go", lang: "go"},
		{path: "tools/x/x.go", lang: "go"},
		{path: "web/src/app.ts", lang: "typescript", imports: []string{
			"./util", "./util.ts", "../lib", "./esm.js", "./plain.js", "./style.css?raw", "react", "../../../outside", "./missing", "./app"}},
		{path: "web/src/react.ts", lang: "typescript"}, // a package's name is no path
		{path: "web/src/util.ts", lang: "typescript"},
		{path: "web/src/esm.ts", lang: "typescript"},
		{path: "web/src/plain.js", lang: "javascript"},
		{path: "web/lib/index.tsx", lang: "tsx", imports: []string{"."}},
		{path: "index.js", lang: "javascript", imports: []string{"./web/src/util?url"}},
		{path: "src/ch01.md", lang: "markdown", imports: []string{
			"../listings/a/src/main.rs", "../listings/a/output.txt", "../missing.rs", "../../outside.rs", "ch01.md", "../web/src/util"}},
		{path: "web/src/doc.ts", lang: "typescript", imports: []string{"../../src/ch01.md", "../../src/ch01"}}, // a guide is no module
	}
	indexed := map[string]bool{"src/ch01.md": true, "listings/a/src/main.rs": true, "listings/a/output.txt": true, "web/src/util.ts": true}
	// tools holds a module of its own, which wins over the root's for its paths.
	configs := map[string]string{"go.mod": "module example.com/m\n", "lib/go.mod": "module example.com/other\n",
		"tools/go.mod": "// tools\nmodule \"example.com/m/tools/v2\"\n\ngo 1.22\n"}
	var got []string
	// Each main is its nearest go.mod's entry; a test's main is none.
	for _, e := range resolve(files, configs, []string{"main.go", "tools/x/x.go", "pkg/a_test.go"}, indexed) {
		got = append(got, e.Src+" > "+e.Dst)
	}
	want := []string{
		"go.mod > main.go",
		"index.js > web/src/util.ts",
		"main.go > lib/y/y.go", "main.go > pkg/a.go", "main.go > pkg/b.go", "main.go > tools/x/x.go", "main.go > util.go",
		"pkg/a_test.go > pkg/a.go", "pkg/a_test.go > pkg/b.go",
		"src/ch01.md > listings/a/output.txt", "src/ch01.md > listings/a/src/main.rs", // no extension guessed, nor itself
		"tools/go.mod > tools/x/x.go",
		"web/src/app.ts > web/lib/index.tsx", "web/src/app.ts > web/src/esm.ts", "web/src/app.ts > web/src/plain.js", "web/src/app.ts > web/src/util.ts",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("edges:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if m := moduleOf("// c\nmodule \"example.com/q\" // d\n\ngo 1.22\n"); m != "example.com/q" {
		t.Errorf("module %q", m)
	}
	if d, ok := goPackage("example.com/m/x", map[string]string{"b": "example.com/m", "a": "example.com/m"}); !ok || d != "a/x" {
		t.Errorf("two go.mod naming one module: %q", d)
	}
}

func TestJSTargetTypeScriptSubstitutions(t *testing.T) {
	for _, tc := range []struct {
		name, spec, want string
		files            []string
	}{
		{"esm declaration", "./types.mjs", "src/types.d.mts", []string{"src/types.d.mts", "src/types.tsx"}},
		{"commonjs declaration", "./types.cjs", "src/types.d.cts", []string{"src/types.d.cts", "src/types.d.ts"}},
		{"esm source first", "./types.mjs", "src/types.mts", []string{"src/types.mts", "src/types.d.mts"}},
		{"commonjs source first", "./types.cjs", "src/types.cts", []string{"src/types.cts", "src/types.d.cts"}},
		{"esm ignores mismatched files", "./types.mjs", "", []string{"src/types.tsx", "src/types.d.ts"}},
		{"commonjs ignores mismatched files", "./types.cjs", "", []string{"src/types.tsx", "src/types.d.ts"}},
		{"js declaration", "./types.js", "src/types.d.ts", []string{"src/types.d.ts"}},
		{"jsx declaration", "./types.jsx", "src/types.d.ts", []string{"src/types.d.ts"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code := map[string]bool{}
			for _, p := range tc.files {
				code[p] = true
			}
			if got := jsTarget("src/app.mts", tc.spec, code); got != tc.want {
				t.Errorf("jsTarget(%q) = %q, want %q", tc.spec, got, tc.want)
			}
		})
	}
}

func open(t testing.TB) *sql.DB {
	t.Helper()
	db, err := storage.Open(context.Background(), filepath.Join(t.TempDir(), "deepcode.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func run(t testing.TB, db *sql.DB, q string, args ...any) {
	t.Helper()
	if _, err := db.Exec(q, args...); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
}

// addFile stores a file of snapshot snap, its content's imports NULL as an
// older version left them.
func addFile(t *testing.T, db *sql.DB, snap int64, path, lang, content string) {
	t.Helper()
	hash := fmt.Sprintf("%x", content)
	run(t, db, `INSERT OR IGNORE INTO file_contents(hash, content) VALUES (?, ?)`, hash, content)
	run(t, db, `INSERT INTO source_files(snapshot_id, path, language, content_hash, size, line_count) VALUES (?, ?, ?, ?, 1, 1)`, snap, path, lang, hash)
}

// TestLinkStale: the published snapshots an older version indexed have their
// files' imports read and their edges stored, once; a pruned one gets none.
func TestLinkStale(t *testing.T) {
	ctx := context.Background()
	db := open(t)
	g := &Graph{Store: &store.Store{DB: db}}
	run(t, db, `INSERT INTO repositories(id, url, owner, name) VALUES (1, 'https://example.com/o/r', 'o', 'r')`)
	run(t, db, `INSERT INTO snapshots(id, repository_id, commit_sha, status) VALUES (1, 1, 'a', 'ready'), (2, 1, 'b', 'pruned')`)
	for _, snap := range []int64{1, 2} {
		addFile(t, db, snap, "go.mod", "go.mod", "module example.com/m\n\ngo 1.22\n")
		addFile(t, db, snap, "main.go", "go", "package main\n\nimport \"example.com/m/pkg\"\n\nfunc main() { pkg.A() }\n")
		addFile(t, db, snap, "pkg/a.go", "go", "package pkg\n\nfunc A() {}\n")
		addFile(t, db, snap, "web/app.ts", "typescript", "import { u } from './util'\n")
		addFile(t, db, snap, "web/util.ts", "typescript", "export const u = 1\n")
		addFile(t, db, snap, "README.md", "markdown", "import x from './x'\n")
		addFile(t, db, snap, "docs/guide.md", "markdown", "{{#include ../web/util.ts}}\n{{#include ../data/out.txt:2}}\n{{#include ../gone.rs}}\n{{#include ../gen/x.md}}\n")
		addFile(t, db, snap, "data/out.txt", "text", "out\n")
		addFile(t, db, snap, "gen/x.md", "markdown", "<!-- generated, do not edit -->\n")
	}
	run(t, db, `UPDATE source_files SET generated = 1 WHERE path = 'gen/x.md'`) // a generated file is no include's
	checkLinkStale(t, g, 1)
	edges := func(snap int64) string {
		var s sql.NullString
		db.QueryRow(`SELECT group_concat(src || '>' || dst, ' ') FROM (SELECT src, dst FROM file_edges WHERE snapshot_id = ? ORDER BY src, dst)`, snap).Scan(&s)
		return s.String
	}
	if got := edges(1); got != "docs/guide.md>data/out.txt docs/guide.md>web/util.ts main.go>pkg/a.go web/app.ts>web/util.ts" {
		t.Fatalf("edges %q", got)
	}
	var unread int
	db.QueryRow(`SELECT count(*) FROM file_contents WHERE imports IS NULL`).Scan(&unread)
	if unread != 3 { // go.mod, out.txt and the generated gen/x.md: nothing reads their imports
		t.Fatalf("%d contents unread, want 3", unread)
	}
	checkLinkStale(t, g, 0)
	if n, err := g.Link(ctx, 2); err != nil || n != 0 || edges(2) != "" {
		t.Fatalf("a pruned snapshot got %d edges (%v)", n, err)
	}
	// More edges than one transaction writes all land, and are all replaced.
	run(t, db, `INSERT INTO snapshots(id, repository_id, commit_sha, status) VALUES (3, 1, 'c', 'ready')`)
	many := make([]edge, storeBatch+1)
	for i := range many {
		many[i] = edge{Src: fmt.Sprintf("s%05d.go", i), Dst: "d.go"}
	}
	count := func() (n int) {
		db.QueryRow(`SELECT count(*) FROM file_edges WHERE snapshot_id = 3`).Scan(&n)
		return n
	}
	if n, err := g.save(ctx, 3, many); err != nil || n != len(many) || count() != len(many) {
		t.Fatalf("stored %d, %d in the table (%v)", n, count(), err)
	}
	if n, err := g.save(ctx, 3, many[:2]); err != nil || n != 2 || count() != 2 {
		t.Fatalf("stored again %d, %d in the table (%v)", n, count(), err)
	}
	if n, err := g.save(ctx, 99, many[:2]); err != nil || n != 0 {
		t.Fatalf("a snapshot deleted meanwhile: %d (%v)", n, err)
	}

	// What retrieval and the wiki read.
	if got, err := g.Dependencies(ctx, 1, []string{"main.go", "web/util.ts"}, 10); err != nil || !reflect.DeepEqual(got, []string{"pkg/a.go"}) {
		t.Errorf("what main.go and web/util.ts import: %v %v", got, err)
	}
	if got, _ := g.Dependencies(ctx, 1, []string{"pkg/a.go"}, 10); len(got) != 0 {
		t.Errorf("pkg/a.go imports nothing, its importers aside: %v", got)
	}
	if got, _ := g.Dependencies(ctx, 1, []string{"main.go", "pkg/a.go"}, 10); len(got) != 0 {
		t.Errorf("the files asked about are not their own dependencies: %v", got)
	}
	if got, err := g.DirEdges(ctx, 1, 1); err != nil || !reflect.DeepEqual(got, []DirEdge{{".", "pkg", 1}}) {
		t.Errorf("directory edges: %+v %v", got, err)
	}
	if got, err := g.Diagram(ctx, 1); err != nil || got != "flowchart TD\n  n0[\"(root)\"]\n  n1[\"pkg\"]\n  n0 --> n1\n" {
		t.Errorf("diagram %q %v", got, err)
	}
	run(t, db, `INSERT INTO file_edges(snapshot_id, src, dst) VALUES (1, 'x.go', 'b.go'), (1, 'y.go', 'b.go'), (1, 'x.go', 'a.go')`)
	if got, _ := g.Dependencies(ctx, 1, []string{"x.go", "y.go"}, 10); !reflect.DeepEqual(got, []string{"b.go", "a.go"}) {
		t.Errorf("what both import comes first: %v", got)
	}
}

func checkLinkStale(t *testing.T, g *Graph, want int) {
	t.Helper()
	if n, err := g.LinkStale(context.Background()); err != nil || n != want {
		t.Fatalf("startup relinked %d snapshots (%v), want %d", n, err, want)
	}
}

func TestLinkStaleSkipsLinkedEmptyGraph(t *testing.T) {
	g := emptyGraph(t, 1)
	checkLinkStale(t, g, 0)
	if err := g.Unlink(context.Background(), 1); err != nil {
		t.Fatal(err)
	}
	checkLinkStale(t, g, 1)
	checkLinkStale(t, g, 0)
}

func TestLinkStaleRetriesIncompleteGraphWithEdges(t *testing.T) {
	ctx := context.Background()
	db := open(t)
	g := &Graph{Store: &store.Store{DB: db}}
	run(t, db, `INSERT INTO repositories(id, url, owner, name) VALUES (1, 'https://example.com/o/r', 'o', 'r')`)
	run(t, db, `INSERT INTO snapshots(id, repository_id, commit_sha, status) VALUES (1, 1, 'a', 'ready')`)
	addFile(t, db, 1, "a.py", "python", "import b\n")
	addFile(t, db, 1, "b.py", "python", "VALUE = 1\n")
	if n, err := g.Link(ctx, 1); err != nil || n != 1 {
		t.Fatalf("initial Link saved %d edges (%v), want 1", n, err)
	}

	run(t, db, `INSERT INTO call_edges(snapshot_id, src, dst, name, src_line, dst_line) VALUES (1, 'a.py', 'b.py', 'f', 1, 1)`)
	run(t, db, `CREATE TRIGGER fail_calls BEFORE DELETE ON call_edges BEGIN SELECT RAISE(ABORT, 'call edge write failed'); END`)
	if _, err := g.Link(ctx, 1); err == nil || !strings.Contains(err.Error(), "call edge write failed") {
		t.Fatalf("rebuild error = %v, want call edge write failure", err)
	}
	run(t, db, `DROP TRIGGER fail_calls`)
	checkLinkStale(t, g, 1)
	checkLinkStale(t, g, 0)
}

func BenchmarkLinkStaleLinkedEmptyGraph(b *testing.B) {
	g := emptyGraph(b, 10000)
	ctx := context.Background()
	for b.Loop() {
		if _, err := g.LinkStale(ctx); err != nil {
			b.Fatal(err)
		}
	}
}

func emptyGraph(t testing.TB, files int) *Graph {
	t.Helper()
	db := open(t)
	run(t, db, `INSERT INTO repositories(id, url, owner, name) VALUES (1, 'https://example.com/o/r', 'o', 'r')`)
	run(t, db, `INSERT INTO snapshots(id, repository_id, commit_sha, status) VALUES (1, 1, 'a', 'ready')`)
	run(t, db, `WITH RECURSIVE seq(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM seq WHERE i < ?)
		INSERT INTO file_contents(hash, content) SELECT 'fixture-' || i, 'VALUE = ' || i FROM seq`, files)
	run(t, db, `INSERT INTO source_files(snapshot_id, path, language, content_hash, size, line_count)
		SELECT 1, hash || '.py', 'python', hash, length(content), 1 FROM file_contents`)
	g := &Graph{Store: &store.Store{DB: db}}
	if n, err := g.Link(context.Background(), 1); err != nil || n != 0 {
		t.Fatalf("initial Link saved %d edges (%v), want 0", n, err)
	}
	return g
}

// TestImpact: the importers of a changed file, changed ones too (gen.go),
// reach the impact when its declarations changed, not when only its bodies did
// or it only gained one, and still when the change removed it; a directory the
// change adds counts as new once a file outside it imports it.
func TestImpact(t *testing.T) {
	ctx := context.Background()
	db := open(t)
	g := &Graph{Store: &store.Store{DB: db}}
	run(t, db, `INSERT INTO repositories(id, url, owner, name) VALUES (1, 'https://example.com/o/r', 'o', 'r')`)
	run(t, db, `INSERT INTO snapshots(id, repository_id, commit_sha, status) VALUES (1, 1, 'a', 'ready'), (2, 1, 'b', 'ready'), (3, 1, 'c', 'ready')`)
	for _, snap := range []int64{1, 2, 3} {
		addFile(t, db, snap, "go.mod", "go.mod", "module m\n")
		addFile(t, db, snap, "main.go", "go", "package main\n\nimport (\n\t\"m/internal/pkg\"\n\t\"m/internal/tools/gen\"\n)\n")
	}
	for _, snap := range []int64{1, 2} {
		addFile(t, db, snap, "internal/pkg/a.go", "go", fmt.Sprintf("package pkg\n\nfunc A() {} // %d\n", snap))
	}
	addFile(t, db, 2, "internal/tools/gen/gen.go", "go", "package gen\n\nimport \"m/internal/pkg\"\n")
	// Snapshot 3 removes internal/pkg and adds internal/extra, which only its own code imports.
	addFile(t, db, 3, "internal/extra/x/x.go", "go", "package x\n\nimport \"m/internal/extra/y\"\n")
	addFile(t, db, 3, "internal/extra/y/y.go", "go", "package y\n")
	addFile(t, db, 3, "test/e2e.go", "go", "package e2e\n\nimport \"m/internal/extra/y\"\n") // a test's import wires nothing in
	for _, snap := range []int64{1, 2, 3} {
		if _, err := g.Link(ctx, snap); err != nil {
			t.Fatal(err)
		}
	}
	changed := map[string]bool{"internal/pkg/a.go": true, "internal/tools/gen/gen.go": true}
	declare := func(snap int64, sig string) { // B, declared before A in the comparison's order, never changes
		run(t, db, `DELETE FROM symbols WHERE snapshot_id = ?`, snap)
		run(t, db, `INSERT INTO symbols(snapshot_id, path, name, qualified_name, kind, start_line, end_line, signature)
			VALUES (?, 'internal/pkg/a.go', 'A', 'A', 'function', 3, 3, ?), (?, 'internal/pkg/a.go', 'B', 'B', 'const', 4, 4, 'const B = 1')`, snap, sig, snap)
	}
	declare(1, "func A() {")
	declare(2, "func A() {")
	if got, err := g.Impact(ctx, 1, 2, map[string]bool{"internal/pkg/a.go": true}); err != nil || len(got) != 0 {
		t.Errorf("a body's change reached %v (%v)", got, err)
	}
	run(t, db, `INSERT INTO symbols(snapshot_id, path, name, qualified_name, kind, start_line, end_line, signature)
		VALUES (2, 'internal/pkg/a.go', 'C', 'C', 'function', 5, 5, 'func C() {')`)
	if got, err := g.Impact(ctx, 1, 2, map[string]bool{"internal/pkg/a.go": true}); err != nil || len(got) != 0 {
		t.Errorf("a new declaration reached %v (%v)", got, err)
	}
	declare(2, "func A(n int) {")
	if got, err := g.Impact(ctx, 1, 2, changed); err != nil || !reflect.DeepEqual(got, map[string]bool{"main.go": true, "internal/tools/gen/gen.go": true}) {
		t.Errorf("a changed signature reached %v (%v), want main.go and gen.go", got, err)
	}
	if got, err := g.Impact(ctx, 1, 3, map[string]bool{"internal/pkg/a.go": true}); err != nil || !reflect.DeepEqual(got, map[string]bool{"main.go": true}) {
		t.Errorf("a removed file reached %v (%v), want main.go", got, err)
	}
	// The diagram cuts directories as deep as fit.
	if d, err := g.Diagram(ctx, 2); err != nil || !strings.Contains(d, `["internal/tools/gen"]`) {
		t.Errorf("diagram %q %v", d, err)
	}
}

// TestImpactTypeBody (item 4): a type's whole declaration is compared, so a
// field, a method or a variant that changes reaches its importers, while the
// same declaration moved down its file or a function body changed reaches
// none: a function keeps its signature.
func TestImpactTypeBody(t *testing.T) {
	ctx := context.Background()
	db := open(t)
	g := &Graph{Store: &store.Store{DB: db}}
	run(t, db, `INSERT INTO repositories(id, url, owner, name) VALUES (1, 'https://example.com/o/r', 'o', 'r')`)
	run(t, db, `INSERT INTO snapshots(id, repository_id, commit_sha, status) VALUES
		(1, 1, 'a', 'ready'), (2, 1, 'b', 'ready'), (3, 1, 'c', 'ready'), (4, 1, 'd', 'ready'),
		(5, 1, 'e', 'ready'), (6, 1, 'f', 'ready'), (7, 1, 'g', 'ready'), (8, 1, 'h', 'ready')`)
	cases := []struct {
		base, next    int64
		before, after string
		name, kind    string
		start, end    [2]int
		want          bool
	}{
		{1, 2, "type T struct {\n\tA int\n}\n", "type T struct {\n\tB string\n}\n", "T", "struct", [2]int{1, 3}, [2]int{1, 3}, true},
		{3, 4, "type I interface {\n\tA()\n}\n", "type I interface {\n\tB()\n}\n", "I", "interface", [2]int{1, 3}, [2]int{1, 3}, true},
		{5, 6, "type T struct {\n\tA int\n}\n", "\n\ntype T struct {\n\tA int\n}\n", "T", "struct", [2]int{1, 3}, [2]int{3, 5}, false},
		{7, 8, "func F() {\n\tprintln(1)\n}\n", "func F() {\n\tprintln(2)\n}\n", "F", "function", [2]int{1, 3}, [2]int{1, 3}, false},
	}
	for _, c := range cases {
		for _, s := range []struct {
			snap  int64
			text  string
			lines [2]int
		}{{c.base, c.before, c.start}, {c.next, c.after, c.end}} {
			addFile(t, db, s.snap, "pkg/t.go", "go", s.text)
			addFile(t, db, s.snap, "main.go", "go", "package main\n\nimport \"m/pkg\"\n")
			run(t, db, `INSERT INTO file_edges(snapshot_id, src, dst) VALUES (?, 'main.go', 'pkg/t.go')`, s.snap)
			run(t, db, `INSERT INTO symbols(snapshot_id, path, name, qualified_name, kind, start_line, end_line, signature)
				VALUES (?, 'pkg/t.go', ?, ?, ?, ?, ?, ?)`, s.snap, c.name, c.name, c.kind, s.lines[0], s.lines[1],
				strings.Split(strings.TrimLeft(s.text, "\n"), "\n")[0])
		}
	}
	for _, c := range cases {
		got, err := g.Impact(ctx, c.base, c.next, map[string]bool{"pkg/t.go": true})
		want := map[string]bool{}
		if c.want {
			want["main.go"] = true
		}
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("%s: %v (%v), want %v", c.name, got, err, want)
		}
	}
}

// TestImpactTypeMethodBody (item 4, revised): a class's methods are masked out
// of its text, so a method body that changes reaches no importer, while a
// field that changes does.
func TestImpactTypeMethodBody(t *testing.T) {
	ctx := context.Background()
	db := open(t)
	g := &Graph{Store: &store.Store{DB: db}}
	run(t, db, `INSERT INTO repositories(id, url, owner, name) VALUES (1, 'https://example.com/o/r', 'o', 'r')`)
	run(t, db, `INSERT INTO snapshots(id, repository_id, commit_sha, status) VALUES (1, 1, 'a', 'ready'), (2, 1, 'b', 'ready')`)
	for _, snap := range []int64{1, 2} {
		body := "1"
		if snap == 2 {
			body = "2"
		}
		addFile(t, db, snap, "pkg/c.cs", "csharp", "class C {\n  void M() { return "+body+"; }\n}\n")
		addFile(t, db, snap, "main.cs", "csharp", "class Main { void F() { new C(); } }\n")
		run(t, db, `INSERT INTO file_edges(snapshot_id, src, dst) VALUES (?, 'main.cs', 'pkg/c.cs')`, snap)
		run(t, db, `INSERT INTO symbols(snapshot_id, path, name, qualified_name, kind, start_line, end_line, signature)
			VALUES (?, 'pkg/c.cs', 'C', 'C', 'class', 1, 3, 'class C {'), (?, 'pkg/c.cs', 'M', 'C.M', 'method', 2, 2, 'void M()')`, snap, snap)
	}
	got, err := g.Impact(ctx, 1, 2, map[string]bool{"pkg/c.cs": true})
	if err != nil || len(got) != 0 {
		t.Errorf("a method body's change reached %v (%v)", got, err)
	}
}

// TestDiagram: the directories are cut as deep as keeps them at most
// maxNodes; past that the busiest arrows that fit are drawn, at most
// maxEdges, and a label cannot end its quotes.
func TestDiagram(t *testing.T) {
	var edges []edge
	for i := range 20 {
		edges = append(edges, edge{Src: fmt.Sprintf("a/b%02d/c/x.go", i), Dst: "z/y.go"})
	}
	if got := draw(group(edges, 1)); got != "flowchart TD\n  n0[\"a\"]\n  n1[\"z\"]\n  n0 --> n1\n" {
		t.Errorf("one segment: %q", got)
	}
	d := draw(group(edges, 2)) // a/b00 only leads on to c: one level
	if strings.Count(d, "-->") != maxNodes-1 || !strings.Contains(d, `n0["a/b00/c"]`) {
		t.Errorf("trimmed to %d nodes:\n%s", maxNodes, d)
	}
	// Java's folders above its packages are the trunk, no level, and the
	// labels skip what all share.
	const pkg = "src/main/java/org/acme/shop/"
	java := []edge{{Src: pkg + "owner/Owners.java", Dst: pkg + "model/Person.java"}, {Src: pkg + "vet/Vets.java", Dst: pkg + "model/Entity.java"},
		{Src: "src/test/java/org/acme/shop/owner/OwnersTests.java", Dst: pkg + "owner/Owners.java"}, {Src: pkg + "App.java", Dst: pkg + "vet/Vets.java"}}
	if got := draw(group(java, 1)); got != "flowchart TD\n  n0[\"shop\"]\n  n1[\"shop/vet\"]\n  n2[\"shop/owner\"]\n  n3[\"shop/model\"]\n  n0 --> n1\n  n2 --> n3\n  n1 --> n3\n" {
		t.Errorf("packages: %q", got)
	}
	// So is src/ when all is in it.
	if got := group([]edge{{Src: "src/a/y.go", Dst: "src/b/z.go"}}, 1); !reflect.DeepEqual(got, []DirEdge{{"src/a", "src/b", 1}}) {
		t.Errorf("under src: %+v", got)
	}
	// A label shows a long run of folded folders by its first and last.
	const g, x = "gson/src/main/java/com/google/gson", "extras/src/main/java/com/google/gson/typeadapters"
	modules := levels([]edge{{Src: g + "/internal/A.java", Dst: g + "/B.java"}, {Src: x + "/C.java", Dst: g + "/B.java"}})
	if a, b := modules.short(g+"/internal"), modules.short(x); a != "gson/…/gson/internal" || b != "extras/…/typeadapters" {
		t.Errorf("short: %q %q", a, b)
	}
	if got := draw([]DirEdge{{From: `x"]`, To: "<y#>`", Count: 1}}); !strings.Contains(got, `n0["x#quot;]"]`) || !strings.Contains(got, `n1["#lt;y#35;#gt;#96;"]`) {
		t.Errorf("escaped: %q", got)
	}
	// Tests, examples and docs show how the code is used, not how its parts depend on each other.
	used := []edge{{Src: "_examples/rest/main.go", Dst: "mux.go"}, {Src: "middleware/logger_test.go", Dst: "mux.go"}, {Src: "web/src/a.test.ts", Dst: "web/lib/x.ts"},
		{Src: "tests/test_x.go", Dst: "pkg/y.go"}, {Src: "docs/demo/a.ts", Dst: "web/lib/x.ts"}, {Src: "middleware/logger.go", Dst: "mux.go"}}
	if got := group(used, 1); !reflect.DeepEqual(got, []DirEdge{{"middleware", ".", 1}}) {
		t.Errorf("grouped with tests and examples aside: %+v", got)
	}
	if got := group([]edge{{Src: "a/x.go", Dst: "b/y.go"}, {Src: "c/x.go", Dst: "b/y.go"}, {Src: "c/z.go", Dst: "b/w.go"}}, 1); !reflect.DeepEqual(got, []DirEdge{{"c", "b", 2}, {"a", "b", 1}}) {
		t.Errorf("busiest first: %+v", got)
	}
	// A package and its middleware: the package, which the most links lead
	// into, is drawn as its files; on a tie, the first directory.
	mw := []edge{{Src: "middleware/a.go", Dst: "mux.go"}, {Src: "middleware/b.go", Dst: "mux.go"}, {Src: "middleware/a.go", Dst: "tree.go"},
		{Src: "mux.go", Dst: "tree.go"}, {Src: "middleware/a.go", Dst: "middleware/b.go"}}
	if got := levels(mw).expand(maxDepth); !reflect.DeepEqual(got, []DirEdge{{"middleware", "mux.go", 2}, {"middleware", "tree.go", 1}, {"mux.go", "tree.go", 1}}) {
		t.Errorf("expanded: %+v", got)
	}
	if got := levels([]edge{{Src: "b/x.go", Dst: "b/y.go"}, {Src: "a/x.go", Dst: "a/y.go"}}).expand(1); !reflect.DeepEqual(got, []DirEdge{{"a/x.go", "a/y.go", 1}}) {
		t.Errorf("expanded on a tie: %+v", got)
	}
	var full []edge // six directories all importing each other: 30 arrows
	for i := range 6 {
		for j := range 6 {
			if i != j {
				full = append(full, edge{Src: fmt.Sprintf("d%d/x.go", i), Dst: fmt.Sprintf("d%d/y.go", j)})
			}
		}
	}
	if n := strings.Count(draw(group(full, 1)), "-->"); n != maxEdges {
		t.Errorf("%d arrows, want %d", n, maxEdges)
	}
	if draw(nil) != "" {
		t.Error("no edges, no diagram")
	}
}

// TestDiagramFiles: a diagram of fewer than three directories draws the one
// most links lead into as its files, linked by imports and calls, a call pair
// once and a file's own calls aside (TestLinkStale: one that would draw no
// more stays).
func TestDiagramFiles(t *testing.T) {
	db := open(t)
	g := &Graph{Store: &store.Store{DB: db}}
	run(t, db, `INSERT INTO repositories(id, url, owner, name) VALUES (1, 'https://example.com/o/r', 'o', 'r')`)
	run(t, db, `INSERT INTO snapshots(id, repository_id, commit_sha, status) VALUES (1, 1, 'a', 'ready')`)
	run(t, db, `INSERT INTO file_edges(snapshot_id, src, dst) VALUES (1, 'index.js', 'lib/express.js'), (1, 'lib/express.js', 'lib/app.js')`)
	run(t, db, `INSERT INTO call_edges(snapshot_id, src, dst, name, src_line, dst_line) VALUES (1, 'lib/app.js', 'lib/view.js', 'render', 3, 1),
		(1, 'lib/app.js', 'lib/view.js', 'lookup', 4, 9), (1, 'lib/app.js', 'lib/app.js', 'init', 5, 1), (1, 'lib/express.js', 'lib/app.js', 'app', 2, 1)`)
	want := "flowchart TD\n  n0[\"(root)\"]\n  n1[\"lib/express.js\"]\n  n2[\"lib/app.js\"]\n  n3[\"lib/view.js\"]\n  n0 --> n1\n  n2 --> n3\n  n1 --> n2\n"
	if got, err := g.Diagram(context.Background(), 1); err != nil || got != want {
		t.Errorf("diagram %q %v", got, err)
	}
	if got, err := g.Store.CallPairs(context.Background(), 1); err != nil || !reflect.DeepEqual(got, []edge{{Src: "lib/app.js", Dst: "lib/view.js"}, {Src: "lib/express.js", Dst: "lib/app.js"}}) {
		t.Errorf("call pairs %+v %v", got, err)
	}
	// Twenty folders at two levels and more, one at the first: the files are
	// drawn at the level the directories are.
	run(t, db, `INSERT INTO snapshots(id, repository_id, commit_sha, status) VALUES (2, 1, 'b', 'ready')`)
	run(t, db, `INSERT INTO file_edges(snapshot_id, src, dst) VALUES (2, 'z/y.go', 'z/w.go')`)
	for i := range 20 {
		run(t, db, `INSERT INTO file_edges(snapshot_id, src, dst) VALUES (2, ?, 'z/y.go')`, fmt.Sprintf("a/b%02d/c/x.go", i))
	}
	want = "flowchart TD\n  n0[\"a\"]\n  n1[\"z/y.go\"]\n  n2[\"z/w.go\"]\n  n0 --> n1\n  n1 --> n2\n"
	if got, err := g.Diagram(context.Background(), 2); err != nil || got != want {
		t.Errorf("diagram at one level %q %v", got, err)
	}
}

// TestLinkIfStaleSharedCallRefs verifies that populating shared
// file_contents.calls while linking one snapshot does not cause LinkIfStale to
// skip a second snapshot that still lacks its own call_edges.
func TestLinkIfStaleSharedCallRefs(t *testing.T) {
	db := open(t)
	ctx := context.Background()
	g := &Graph{Store: &store.Store{DB: db}}
	run(t, db, `INSERT INTO repositories(id, url, owner, name) VALUES (1, 'https://example.com/o/r', 'o', 'r')`)
	run(t, db, `INSERT INTO snapshots(id, repository_id, commit_sha, status) VALUES (1, 1, 'a', 'ready'), (2, 1, 'b', 'ready')`)
	for _, snap := range []int64{1, 2} {
		addFile(t, db, snap, "go.mod", "go.mod", "module demo\n")
		addFile(t, db, snap, "main.go", "go", "package main\nimport \"demo/pkg\"\nfunc main() { pkg.Callee() }\n")
		addFile(t, db, snap, "pkg/callee.go", "go", "package pkg\nfunc Callee() {}\n")
		run(t, db, `INSERT INTO symbols(snapshot_id, path, name, qualified_name, kind, start_line, end_line) VALUES
			(?, 'pkg/callee.go', 'Callee', 'Callee', 'function', 2, 2)`, snap)
		if _, err := g.Link(ctx, snap); err != nil {
			t.Fatal(err)
		}
	}
	// Simulate snapshots published before call-graph support: imports & file_edges exist, calls & call_edges do not.
	run(t, db, `UPDATE file_contents SET calls = NULL`)
	run(t, db, `DELETE FROM call_edges`)
	run(t, db, `UPDATE snapshots SET graph_linked = 0`)

	snaps, err := g.Stale(ctx)
	if err != nil || len(snaps) != 2 {
		t.Fatalf("Stale = %+v, %v", snaps, err)
	}
	for _, s := range snaps {
		did, err := g.LinkIfStale(ctx, s)
		if err != nil || !did {
			t.Fatalf("LinkIfStale(%+v) = %v, %v", s, did, err)
		}
		pairs, err := g.Store.CallPairs(ctx, s.ID)
		if err != nil || !reflect.DeepEqual(pairs, []edge{{Src: "main.go", Dst: "pkg/callee.go"}}) {
			t.Fatalf("snap %d call pairs = %+v, %v", s.ID, pairs, err)
		}
	}
	if did, err := g.LinkIfStale(ctx, snaps[1]); err != nil || did {
		t.Fatalf("re-linking linked snap = %v, %v", did, err)
	}
}
