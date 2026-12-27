package storage

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"testing"
	"testing/fstest"
)

// TestMigrationsInSubfolders: a migration in a subfolder runs in the order of
// its file name and is recorded as migrations/<file name>, as the first ones
// are; two files of one name are refused.
func TestMigrationsInSubfolders(t *testing.T) {
	db, err := Open(context.Background(), filepath.Join(t.TempDir(), "deepcode.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var recorded int
	db.QueryRow(`SELECT count(*) FROM schema_migrations WHERE name = 'migrations/006_wiki_language.sql'`).Scan(&recorded)
	if recorded != 1 {
		t.Fatal("migration 006, in a subfolder, is not recorded under its file name")
	}
	if _, err := db.Exec(`UPDATE snapshots SET wiki_language = 'English'`); err != nil {
		t.Fatalf("migration 006 did not run: %v", err)
	}
	var admin string
	if db.QueryRow(`SELECT description FROM roles WHERE id = 1`).Scan(&admin); admin != "所有 Repository 的所有權限" {
		t.Fatalf("after migration 012 the admin role reads %q", admin)
	}
	files, err := migrationFiles(fstest.MapFS{
		"migrations/002_b.sql": {}, "migrations/x/001_a.sql": {}, "migrations/y/003_c.sql": {}, "migrations/notes.txt": {},
	})
	if want := []string{"migrations/x/001_a.sql", "migrations/002_b.sql", "migrations/y/003_c.sql"}; err != nil || !slices.Equal(files, want) {
		t.Fatalf("migration files %v (%v), want %v", files, err, want)
	}
	if _, err := migrationFiles(fstest.MapFS{"migrations/001_a.sql": {}, "migrations/x/001_a.sql": {}}); err == nil {
		t.Fatal("two migrations of one file name were accepted")
	}
}

func TestFTSTriggersAndBackupRestore(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	path := filepath.Join(dir, "deepcode.db")
	db, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO repositories(id, url, owner, name) VALUES (1, 'https://github.com/o/r', 'o', 'r')`,
		`INSERT INTO snapshots(id, repository_id, commit_sha) VALUES (1, 1, 'abc')`,
		`INSERT INTO chunks(id, snapshot_id, path, symbol_name, start_line, end_line, content, content_hash)
		 VALUES (1, 1, 'src/auth.ts', 'login', 1, 9, 'export function login(user) {}', 'h1')`,
		`INSERT INTO chunks(id, snapshot_id, path, symbol_name, start_line, end_line, content, content_hash)
		 VALUES (2, 1, 'src/cart.ts', 'checkout', 1, 9, 'export function checkout() {}', 'h2')`,
		`UPDATE chunks SET content = 'export function signIn(user) {}' WHERE id = 1`,
		`DELETE FROM chunks WHERE id = 2`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	match := func(term string) int {
		var n int
		if err := db.QueryRow(`SELECT count(*) FROM chunk_fts WHERE chunk_fts MATCH ?`, term).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if match("signin") != 1 || match("checkout") != 0 || match("auth") != 1 {
		t.Fatalf("FTS out of sync: signin=%d checkout=%d auth=%d", match("signin"), match("checkout"), match("auth"))
	}

	backup := filepath.Join(dir, "backup.db")
	if err := Backup(ctx, path, backup); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(backup); err != nil {
		t.Fatal(err)
	} else if runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600 {
		t.Fatalf("backup file mode %v, want 0600", fi.Mode().Perm())
	}
	if err := Backup(ctx, path, backup); err == nil {
		t.Fatal("backup overwrote an existing file")
	}
	stopped, stop := context.WithCancel(ctx) // as Ctrl+C on deepcode backup
	stop()
	cut := filepath.Join(dir, "cut.db")
	if err := Backup(stopped, path, cut); err == nil {
		t.Fatal("a stopped backup succeeded")
	}
	if _, err := os.Stat(cut); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a stopped backup left its file: %v", err)
	}
	db.Close()

	restored, err := Open(ctx, backup) // reopening also proves migrations are idempotent
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Close()
	var n int
	restored.QueryRow(`SELECT count(*) FROM chunk_fts WHERE chunk_fts MATCH 'signin'`).Scan(&n)
	if n != 1 {
		t.Fatalf("restored database lost its index: %d", n)
	}
}

func TestBackupAndRestoreAfterUncleanShutdown(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	source := filepath.Join(dir, "live.db")
	db, err := Open(ctx, source)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	if _, err := db.Exec("CREATE TABLE backup_probe (value TEXT); INSERT INTO backup_probe VALUES ('before')"); err != nil {
		t.Fatal(err)
	}
	rollback := filepath.Join(dir, "rollback.db")
	if err := Backup(ctx, source, rollback); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("PRAGMA wal_checkpoint(TRUNCATE); UPDATE backup_probe SET value = 'after'"); err != nil {
		t.Fatal(err)
	}

	read := func(path string) []byte {
		t.Helper()
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	copyFile := func(src, dst string) {
		t.Helper()
		if err := os.WriteFile(dst, read(src), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// Capture a stopped database with committed changes still in its WAL.
	crashed := filepath.Join(dir, "deepcode.db")
	copyFile(source, crashed)
	copyFile(source+"-wal", crashed+"-wal")
	recovery := filepath.Join(dir, "recovery.db")
	if err := Backup(ctx, crashed, recovery); err != nil {
		t.Fatal(err)
	}
	check := func(path, want string) {
		t.Helper()
		db, err := Open(ctx, path)
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		var got string
		if err := db.QueryRow("SELECT value FROM backup_probe").Scan(&got); err != nil || got != want {
			t.Fatalf("%s: got %q, want %q: %v", path, got, want, err)
		}
	}
	check(recovery, "after")

	// Move the crashed database and its sidecars aside before restoring.
	for _, suffix := range []string{"", "-wal", "-shm", "-journal"} {
		from := crashed + suffix
		if err := os.Rename(from, filepath.Join(dir, "crashed.db")+suffix); err != nil {
			if suffix == "" || suffix == "-wal" || !errors.Is(err, os.ErrNotExist) {
				t.Fatal(err)
			}
		}
	}
	copyFile(rollback, crashed)
	check(crashed, "before")
}

// TestOpenOddPath: a path holding # or % opens that very file. Written
// unescaped into the file: URI, # would start a fragment and % an escape.
func TestOpenOddPath(t *testing.T) {
	path := filepath.Join(t.TempDir(), "C# 100%25", "deepcode.db")
	if err := os.Mkdir(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	db, err := Open(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	db.Close()
	if _, err := os.Stat(path); err != nil {
		t.Fatal(err)
	}
}

// TestPorterMigrationRebuildsIndex: migration 002 replaces the full-text
// index and rebuilds it in the same transaction, so chunks indexed before it
// stay searchable.
func TestPorterMigrationRebuildsIndex(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "deepcode.db")
	db, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO repositories(id, url, owner, name) VALUES (1, 'https://github.com/o/r', 'o', 'r')`,
		`INSERT INTO snapshots(id, repository_id, commit_sha) VALUES (1, 1, 'abc')`,
		`INSERT INTO chunks(id, snapshot_id, path, symbol_name, start_line, end_line, content, content_hash)
		 VALUES (1, 1, 'bus.go', 'Subscribe', 1, 9, 'func Subscribe(topic string) {}', 'h1')`,
		`DELETE FROM schema_migrations WHERE name LIKE '%002_fts_porter.sql'`, // so the next start runs it again
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	db.Close()
	if db, err = Open(ctx, path); err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var n int
	db.QueryRow(`SELECT count(*) FROM chunk_fts WHERE chunk_fts MATCH 'subscribers'`).Scan(&n)
	if n != 1 {
		t.Fatalf("after migration 002 the index finds %d chunks for a stemmed word, want 1", n)
	}
}

// TestTermsMigration: migration 007 rebuilds the full-text index with the
// terms column in its transaction, so a chunk stored before it stays
// searchable, its terms NULL until deepcode fills them in; the remade triggers
// keep terms in step as chunks are added, changed and deleted.
func TestTermsMigration(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "deepcode.db")
	db, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	exec := func(qs ...string) {
		for _, q := range qs {
			if _, err := db.Exec(q); err != nil {
				t.Fatalf("%s: %v", q, err)
			}
		}
	}
	// Back to the schema before 007, with a chunk stored then.
	exec(`DROP TRIGGER chunks_ai`, `DROP TRIGGER chunks_ad`, `DROP TRIGGER chunks_au`, `DROP TABLE chunk_fts`,
		`ALTER TABLE chunks DROP COLUMN terms`,
		`CREATE VIRTUAL TABLE chunk_fts USING fts5(path, symbol_name, content, content='chunks', content_rowid='id', tokenize='porter unicode61')`,
		`CREATE TRIGGER chunks_ai AFTER INSERT ON chunks BEGIN SELECT 1; END`,
		`CREATE TRIGGER chunks_ad AFTER DELETE ON chunks BEGIN SELECT 1; END`,
		`CREATE TRIGGER chunks_au AFTER UPDATE ON chunks BEGIN SELECT 1; END`,
		`INSERT INTO repositories(id, url, owner, name) VALUES (1, 'https://github.com/o/r', 'o', 'r')`,
		`INSERT INTO snapshots(id, repository_id, commit_sha) VALUES (1, 1, 'abc')`,
		`INSERT INTO chunks(id, snapshot_id, path, start_line, end_line, content, content_hash) VALUES (1, 1, 'auth.go', 1, 9, 'func getUserToken() {}', 'h1')`,
		`DELETE FROM schema_migrations WHERE name = 'migrations/007_chunk_terms.sql'`)
	db.Close()
	if db, err = Open(ctx, path); err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	match := func(q string) int {
		var n int
		if err := db.QueryRow(`SELECT count(*) FROM chunk_fts WHERE chunk_fts MATCH ?`, q).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	var terms sql.NullString
	db.QueryRow(`SELECT terms FROM chunks WHERE id = 1`).Scan(&terms)
	if match("getusertoken") != 1 || terms.Valid {
		t.Fatalf("after migration 007 the earlier chunk is found %d times, terms %v", match("getusertoken"), terms)
	}
	exec(`UPDATE chunks SET terms = 'get user token' WHERE id = 1`,
		`INSERT INTO chunks(id, snapshot_id, path, start_line, end_line, content, content_hash, terms) VALUES (2, 1, 'cart.go', 1, 9, 'func checkOut() {}', 'h2', 'check out')`)
	if match("terms:token") != 1 || match("terms:check") != 1 {
		t.Fatalf("terms written are found %d and %d times, want 1 and 1", match("terms:token"), match("terms:check"))
	}
	exec(`DELETE FROM chunks`)
	if match("terms:token") != 0 || match("terms:check") != 0 {
		t.Fatal("deleted chunks are still found by their terms")
	}
}

// TestPublicIDMigration: migration 010 gives every repository stored before
// it a CUID2 of its own, and its trigger gives one to each repository added
// after it.
func TestPublicIDMigration(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "deepcode.db")
	db, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{ // back to the schema before 010, with two repositories stored then
		`DROP TRIGGER repositories_public_id_fill`, `DROP INDEX repositories_public_id`, `ALTER TABLE repositories DROP COLUMN public_id`,
		`INSERT INTO repositories(id, url, owner, name) VALUES (1, 'https://github.com/o/a', 'o', 'a'), (2, 'https://github.com/o/b', 'o', 'b')`,
		`DELETE FROM schema_migrations WHERE name = 'migrations/010_repository_public_id.sql'`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	db.Close()
	if db, err = Open(ctx, path); err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`INSERT INTO repositories(url, owner, name) VALUES ('https://github.com/o/c', 'o', 'c')`); err != nil {
		t.Fatal(err)
	}
	shape := regexp.MustCompile(`^[a-z][0-9a-z]{23}$`)
	var ids []string
	rows, err := db.Query(`SELECT coalesce(public_id, '') FROM repositories ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		rows.Scan(&id)
		if !shape.MatchString(id) || slices.Contains(ids, id) {
			t.Fatalf("public ids %v, then %q: want distinct CUID2s", ids, id)
		}
		ids = append(ids, id)
	}
	if len(ids) != 3 {
		t.Fatalf("%d public ids, want 3", len(ids))
	}
}

func TestGraphLinkedMigration(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "deepcode.db")
	db, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`ALTER TABLE snapshots DROP COLUMN graph_linked`,
		`DELETE FROM schema_migrations WHERE name = 'migrations/028_graph_linked.sql'`,
		`INSERT INTO repositories(id, url, owner, name) VALUES (1, 'https://github.com/o/r', 'o', 'r')`,
		`INSERT INTO snapshots(id, repository_id, commit_sha, status) VALUES
			(1, 1, 'linked', 'ready'), (2, 1, 'no-import-edges', 'ready'),
			(3, 1, 'missing-calls', 'ready'), (4, 1, 'has-call-edges', 'ready'),
			(5, 1, 'markdown-calls-null', 'ready'), (6, 1, 'imports-null', 'ready'),
			(7, 1, 'not-ready', 'indexing')`,
		`INSERT INTO file_contents(hash, content, imports, calls) VALUES
			('read', '', '', ''), ('imports-only', '', '', NULL), ('unread', '', NULL, NULL)`,
		`INSERT INTO source_files(snapshot_id, path, language, content_hash, size, line_count) VALUES
			(1, 'a.py', 'python', 'read', 0, 1), (2, 'a.py', 'python', 'read', 0, 1),
			(3, 'a.py', 'python', 'imports-only', 0, 1), (4, 'a.py', 'python', 'imports-only', 0, 1),
			(5, 'a.py', 'python', 'read', 0, 1), (5, 'guide.md', 'markdown', 'imports-only', 0, 1),
			(6, 'a.py', 'python', 'unread', 0, 1), (7, 'a.py', 'python', 'read', 0, 1)`,
		`INSERT INTO file_edges(snapshot_id, src, dst) SELECT id, 'a.py', 'b.py' FROM snapshots WHERE id <> 2`,
		`INSERT INTO call_edges(snapshot_id, src, dst, name, src_line, dst_line) VALUES (4, 'a.py', 'b.py', 'f', 1, 1)`,
	} {
		if _, err := db.Exec(q); err != nil {
			db.Close()
			t.Fatalf("%s: %v", q, err)
		}
	}
	db.Close()
	if db, err = Open(ctx, path); err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for i, want := range []bool{true, false, false, true, true, true, false} {
		var sha string
		var linked bool
		if err := db.QueryRow(`SELECT commit_sha, graph_linked FROM snapshots WHERE id = ?`, i+1).Scan(&sha, &linked); err != nil {
			t.Fatal(err)
		}
		if linked != want {
			t.Errorf("snapshot %s: graph_linked = %t, want %t", sha, linked, want)
		}
	}
}

// released are v1.0.0's migrations, each by its SHA-256's first 16 hex
// digits. A database that ran one never runs it again, so a release may add
// migrations but never change or drop one of these (README's compatibility
// promise).
var released = map[string]string{
	"001_init.sql": "389d33fa82000f1b", "002_fts_porter.sql": "8e86774a61352dd5", "003_access.sql": "4d8b429580044747",
	"004_git_servers_job_logs.sql": "5d329469b4100fc5", "005_signup.sql": "966e9b76476f9031", "006_wiki_language.sql": "0e327d59ca9a8b05",
	"007_chunk_terms.sql": "c085e44581b104d4", "008_import_graph.sql": "c361d4bcf793af23", "009_generated_files.sql": "3e4a34e8a023a7b4",
	"010_repository_public_id.sql": "a66b606ba1537e82", "011_wiki_parent.sql": "5c16cfb0a3004df0", "012_role_descriptions.sql": "5fb636d5b439ccdd",
	"013_git_server_oauth.sql": "64413cec4b409dea", "014_api_tokens.sql": "327c563e7807be9c", "015_message_codemap.sql": "c5d7de6451acfc89",
	"016_oauth_client_indexes.sql": "976ccd5be6def494", "017_conversation_summary.sql": "4c0c4d21e10a1a64", "018_wiki_page_plan.sql": "c0d3096447b0d7b9",
	"019_repository_tracked_branch.sql": "ddf8168ddcfc0b26", "020_repository_webhook_secret.sql": "4a20faf1f22f5422", "021_call_graph.sql": "29566bfe1f19db86",
	"022_job_progress.sql": "7f8bab85e8135570", "023_llm_usage.sql": "1550bad25672f420", "024_public_ids.sql": "67f076a198f4020e",
	"025_wiki_replan.sql": "ab613a1a5e0fc802", "026_llm_usage_estimates.sql": "c08321ca5d1a97dd",
}

// TestReleasedMigrations: each migration released, up to v2.0.0's, is still
// embedded, as it was.
func TestReleasedMigrations(t *testing.T) {
	files, err := migrationFiles(migrations)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, f := range files {
		b, err := fs.ReadFile(migrations, f)
		if err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(b)
		got[path.Base(f)] = hex.EncodeToString(sum[:8])
	}
	for name, sum := range released {
		if got[name] != sum {
			t.Errorf("released migration %s changed or gone: %q, want %q", name, got[name], sum)
		}
	}
}
