package store_test

import (
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"deepcode/internal/platform/storage"
	"deepcode/internal/repo/index/graph"
	"deepcode/internal/repo/index/graphstore"
)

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

func checkLinkStale(t *testing.T, g *graph.Graph, want int) {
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
	g := &graph.Graph{Store: &store.Store{DB: db}}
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

func emptyGraph(t testing.TB, files int) *graph.Graph {
	t.Helper()
	db := open(t)
	run(t, db, `INSERT INTO repositories(id, url, owner, name) VALUES (1, 'https://example.com/o/r', 'o', 'r')`)
	run(t, db, `INSERT INTO snapshots(id, repository_id, commit_sha, status) VALUES (1, 1, 'a', 'ready')`)
	run(t, db, `WITH RECURSIVE seq(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM seq WHERE i < ?)
		INSERT INTO file_contents(hash, content) SELECT 'fixture-' || i, 'VALUE = ' || i FROM seq`, files)
	run(t, db, `INSERT INTO source_files(snapshot_id, path, language, content_hash, size, line_count)
		SELECT 1, hash || '.py', 'python', hash, length(content), 1 FROM file_contents`)
	g := &graph.Graph{Store: &store.Store{DB: db}}
	if n, err := g.Link(context.Background(), 1); err != nil || n != 0 {
		t.Fatalf("initial Link saved %d edges (%v), want 0", n, err)
	}
	return g
}
