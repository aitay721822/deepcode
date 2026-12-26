package app

import (
	"bytes"
	"context"
	"database/sql"
	"io"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"deepcode/internal/platform/ai/acp"
	"deepcode/internal/platform/ai/compat"
	"deepcode/internal/platform/ai/usage"
	"deepcode/internal/platform/events"
	"deepcode/internal/platform/jobs"
	jobstore "deepcode/internal/platform/jobs/store"
	"deepcode/internal/platform/storage"
	"deepcode/internal/repo/catalog"
	catalogstore "deepcode/internal/repo/catalog/store"
	"deepcode/internal/repo/git"
	"deepcode/internal/repo/gitserver"
	serverstore "deepcode/internal/repo/gitserver/store"
)

// TestPollRound: a git server that stays unreachable is logged once, not
// every round, and again if it fails after answering in between; a round
// that panics is logged instead of stopping the server.
func TestPollRound(t *testing.T) {
	ctx := context.Background()
	db, err := storage.Open(ctx, filepath.Join(t.TempDir(), "deepcode.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`INSERT INTO repositories(id, url, owner, name) VALUES (1, 'https://github.com/acme/demo', 'acme', 'demo')`); err != nil {
		t.Fatal(err)
	}
	bus, err := events.New()
	if err != nil {
		t.Fatal(err)
	}
	box, err := gitserver.OpenBox(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	// Only file: remotes are allowed, so every ls-remote of the https remote fails the same way.
	cat := &catalog.Catalog{Store: &catalogstore.Store{DB: db}, Queue: jobs.New(&jobstore.Store{DB: db}, bus, time.Minute),
		Git: &git.Client{Dir: t.TempDir(), AllowProtocol: "file"}, Servers: &gitserver.Service{Store: &serverstore.Store{DB: db}, Box: box}}
	var logs bytes.Buffer
	log.SetOutput(&logs)
	defer log.SetOutput(os.Stderr)

	failing := map[int64]string{}
	round := func() { pipeline{catalog: cat}.pollRound(ctx, failing) }
	failures := func() int { return strings.Count(logs.String(), "poll acme/demo: git ") }
	round()
	round()
	// Once, by the poller, with git's own words: not by Sync's error mapping every round.
	if n := failures(); n != 1 || strings.Contains(logs.String(), "catalog: ") {
		t.Fatalf("an unreachable remote logged %d times in two rounds, want once:\n%s", n, &logs)
	}
	// A local repository answers for the remote twice (its return logged once), then the remote fails as before.
	localRemote(t)
	round()
	round()
	t.Setenv("GIT_CONFIG_COUNT", "0")
	round()
	if n := failures(); n != 2 || !strings.Contains(logs.String(), "poll acme/demo: indexing the new commit") ||
		strings.Count(logs.String(), "poll acme/demo: working again") != 1 {
		t.Fatalf("a failure after an answer: %d failures logged in all, want 2:\n%s", n, &logs)
	}
	pipeline{}.pollRound(ctx, failing) // no catalog: the round panics
	if !strings.Contains(logs.String(), "poll: panic:") {
		t.Fatalf("the panic was not logged:\n%s", &logs)
	}
}

// TestRunPolls: with SyncEvery set, Run checks the remotes by itself and
// queues the index job of the commit a remote moved to.
func TestRunPolls(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	dir := t.TempDir()
	db, err := storage.Open(ctx, filepath.Join(dir, "deepcode.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`INSERT INTO repositories(id, url, owner, name) VALUES (1, 'https://github.com/acme/demo', 'acme', 'demo')`); err != nil {
		t.Fatal(err)
	}
	localRemote(t)
	log.SetOutput(io.Discard) // the new administrator's one-time password
	defer log.SetOutput(os.Stderr)
	a, err := New(ctx, Config{DataDir: dir, SyncEvery: 20 * time.Millisecond, GitProtocols: "file"}, db, http.NotFoundHandler(), true)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- a.Run(ctx) }()
	defer func() { cancel(); <-done }() // no worker runs the job, and the database closes after Run
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		var queued int
		if err := db.QueryRow(`SELECT count(*) FROM jobs WHERE repository_id = 1 AND kind = 'index'`).Scan(&queued); err != nil {
			t.Fatal(err)
		}
		if queued > 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("the moved commit's index job was not queued without a sync")
		}
	}
}

// TestRunFillsTerms: Run gives the chunks an older version stored without
// terms theirs, beside the server.
func TestRunFillsTerms(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	dir := t.TempDir()
	db, err := storage.Open(ctx, filepath.Join(dir, "deepcode.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`INSERT INTO repositories(id, url, owner, name) VALUES (1, 'https://github.com/acme/demo', 'acme', 'demo');
		INSERT INTO snapshots(id, repository_id, commit_sha) VALUES (1, 1, 'a');
		INSERT INTO chunks(snapshot_id, path, start_line, end_line, content, content_hash) VALUES (1, 'a.go', 1, 1, 'getUserToken()', 'h')`); err != nil {
		t.Fatal(err)
	}
	log.SetOutput(io.Discard) // the new administrator's one-time password
	defer log.SetOutput(os.Stderr)
	a, err := New(ctx, Config{DataDir: dir}, db, http.NotFoundHandler(), true)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- a.Run(ctx) }()
	defer func() { cancel(); <-done }()
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		var terms sql.NullString
		if err := db.QueryRow(`SELECT terms FROM chunks`).Scan(&terms); err != nil {
			t.Fatal(err)
		}
		if terms.String == "get user token" {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("the chunk's terms were not filled in: %v", terms)
		}
	}
}

// localRemote makes a git repository with one commit, and has git read it in
// place of https://github.com/acme/demo for the rest of the test.
func localRemote(t *testing.T) {
	remote := t.TempDir()
	for _, args := range [][]string{{"init", "-q", "-b", "main"}, {"-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false", "commit", "-q", "--allow-empty", "-m", "c"}} {
		if out, err := exec.Command("git", append([]string{"-C", remote}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	url := filepath.ToSlash(remote)
	if !strings.HasPrefix(url, "/") {
		url = "/" + url
	}
	t.Setenv("GIT_CONFIG_COUNT", "1")
	t.Setenv("GIT_CONFIG_KEY_0", "url.file://"+url+".insteadOf")
	t.Setenv("GIT_CONFIG_VALUE_0", "https://github.com/acme/demo.git")
}

// TestProviders: the chat model is the one the settings name, with its
// context, the share of it a request may fill and where a request for JSON
// gives its schema; it and the embedding model tell the meter their requests,
// the chat model's estimated by the tokenizer given; none without a model.
func TestProviders(t *testing.T) {
	meter, counted := &usage.Manager{}, 0
	count := func(string) int { counted++; return 0 }
	chatP, embedP := Providers(Config{ChatModel: "m", ChatContext: 524288, CompactRatio: 0.5, ChatSchema: "prompt", EmbedModel: "e"}, meter, count)
	c, ok := chatP.(*compat.Client)
	if !ok || c.Context != 524288 || c.CompactRatio != 0.5 || c.Schema != "prompt" || embedP == nil || embedP.ModelName != "e" || c.Meter != meter || embedP.Meter != meter {
		t.Fatalf("%+v %+v", chatP, embedP)
	}
	if c.Count(""); counted != 1 || embedP.Count != nil {
		t.Errorf("the tokenizer counted %d times, want once, and the embedding model's is %p", counted, embedP.Count)
	}
	if chatP, embedP := Providers(Config{ChatContext: 524288}, meter, count); chatP != nil || embedP != nil {
		t.Errorf("no model: %+v %+v", chatP, embedP)
	}
	cfg := Config{ChatProvider: ProviderACP, ACPCommand: "gemini --acp", ACPSessions: 3, ACPCodexHome: "/codex", ACPConnectors: true, ACPUserConfig: true,
		ChatModel: "pro", ReasoningEffort: "high", DataDir: "data", ChatContext: 1000, CompactRatio: 0.5, LLMTimeout: time.Minute, LLMRPM: 9}
	chatP, embedP = Providers(cfg, meter, count)
	a, ok := chatP.(*acp.Agent)
	if !ok || embedP != nil || a.Command != "gemini --acp" || a.Sessions != 3 || a.CodexHome != "/codex" || !a.Connectors || !a.UserConfig ||
		a.Model != "pro" || a.Effort != "high" || a.Dir != filepath.Join("data", "acp") || a.Context != 1000 || a.CompactRatio != 0.5 ||
		a.Timeout != time.Minute || a.RPM != 9 || a.Meter != meter || a.Count == nil || chatP.Name() != "gemini/pro" {
		t.Errorf("an agent: %+v", chatP)
	}
}

// TestBadSettingCreatesNoAdmin: a setting that stops the start, a proxy that
// is no address or a chat tokenizer that cannot be read, is caught before the
// first administrator is created, so no one-time password is printed for a
// server that never ran.
func TestBadSettingCreatesNoAdmin(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	db, err := storage.Open(ctx, filepath.Join(dir, "deepcode.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, cfg := range []Config{{DataDir: dir, TrustedProxies: []string{"proxy.local"}}, {DataDir: dir, ChatModel: "m", ChatTokenizer: filepath.Join(dir, "none.json")},
		{DataDir: dir, ChatProvider: ProviderACP, ChatTokenizer: filepath.Join(dir, "none.json")}} {
		if _, err := New(ctx, cfg, db, http.NotFoundHandler(), true); err == nil || cfg.HasChat() && !strings.Contains(err.Error(), "DEEPCODE_CHAT_TOKENIZER") {
			t.Fatalf("started with %+v: %v", cfg, err)
		}
	}
	var users int
	if err := db.QueryRow(`SELECT count(*) FROM users`).Scan(&users); err != nil || users != 0 {
		t.Fatalf("%d users after the failed start (%v)", users, err)
	}
}

// commitFiles creates a local git repository with one commit containing files,
// rewrites https://github.com/acme/demo.git to it, and returns the commit SHA.
func commitFiles(t *testing.T, files map[string]string) string {
	t.Helper()
	remote := t.TempDir()
	runGit := func(args ...string) string {
		out, err := exec.Command("git", append([]string{"-C", remote}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	runGit("init", "-q", "-b", "main")
	for name, body := range files {
		full := filepath.Join(remote, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	runGit("add", ".")
	runGit("-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false", "commit", "-q", "-m", "c")
	sha := runGit("rev-parse", "HEAD")
	url := filepath.ToSlash(remote)
	if !strings.HasPrefix(url, "/") {
		url = "/" + url
	}
	t.Setenv("GIT_CONFIG_COUNT", "1")
	t.Setenv("GIT_CONFIG_KEY_0", "url.file://"+url+".insteadOf")
	t.Setenv("GIT_CONFIG_VALUE_0", "https://github.com/acme/demo.git")
	return sha
}

func seedSnapshotFile(t *testing.T, db *sql.DB, snap int64, path, lang, content string) {
	t.Helper()
	hash := path + ":" + content
	if _, err := db.Exec(`INSERT OR IGNORE INTO file_contents(hash, content) VALUES (?, ?)`, hash, content); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO source_files(snapshot_id, path, language, content_hash, size, line_count) VALUES (?, ?, ?, ?, ?, 1)`,
		snap, path, lang, hash, len(content)); err != nil {
		t.Fatal(err)
	}
}

func snapEdges(t *testing.T, db *sql.DB, snap int64) string {
	t.Helper()
	var s sql.NullString
	if err := db.QueryRow(`SELECT group_concat(src || '>' || dst, ' ') FROM (SELECT src, dst FROM file_edges WHERE snapshot_id = ? ORDER BY src, dst)`, snap).Scan(&s); err != nil {
		t.Fatal(err)
	}
	return s.String
}

// TestRunLinkStaleDoesNotRaceReindex: startup graph linking and a concurrent
// re-index of the same repository are serialized so startup backfill cannot
// read pre-reindex files and write stale edges over the rebuilt graph.
func TestRunLinkStaleDoesNotRaceReindex(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	dir := t.TempDir()
	db, err := storage.Open(ctx, filepath.Join(dir, "deepcode.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	sha := commitFiles(t, map[string]string{
		"go.mod":   "module example.com/m\n\ngo 1.22\n",
		"main.go":  "package main\n\nimport \"example.com/m/pkg\"\n\nfunc main() { pkg.A() }\n",
		"pkg/a.go": "package pkg\n\nfunc A() {}\n",
	})
	if _, err := db.Exec(`INSERT INTO repositories(id, url, owner, name, default_branch) VALUES (1, 'https://github.com/acme/demo', 'acme', 'demo', 'main');
		INSERT INTO snapshots(id, repository_id, commit_sha, status) VALUES (1, 1, ?, 'ready')`, sha); err != nil {
		t.Fatal(err)
	}
	// Pre-reindex snapshot rows still hold a removed file that Rebuild drops.
	seedSnapshotFile(t, db, 1, "go.mod", "go.mod", "module example.com/m\n\ngo 1.22\n")
	seedSnapshotFile(t, db, 1, "main.go", "go", "package main\n\nimport \"example.com/m/legacy\"\n\nfunc main() { legacy.Old() }\n")
	seedSnapshotFile(t, db, 1, "legacy/old.go", "go", "package legacy\n\nfunc Old() {}\n")

	log.SetOutput(io.Discard)
	defer log.SetOutput(os.Stderr)
	a, err := New(ctx, Config{
		DataDir: dir, Workers: 2, JobTimeout: time.Minute,
		MaxRepoMB: 1, MaxFiles: 100, MaxFileKB: 1024, MaxIndexMB: 10, GitProtocols: "file",
	}, db, http.NotFoundHandler(), true)
	if err != nil {
		t.Fatal(err)
	}

	linkStarted, releaseLink := make(chan struct{}), make(chan struct{})
	a.pipeline.onLink = func(ctx context.Context, snap int64, link func() (bool, error)) (bool, error) {
		close(linkStarted)
		<-releaseLink
		return link()
	}

	done := make(chan error, 1)
	go func() { done <- a.Run(ctx) }()
	defer func() { cancel(); <-done }()

	select {
	case <-linkStarted:
	case <-time.After(10 * time.Second):
		t.Fatal("startup linkStale did not start")
	}

	// Queue a reindex while linkStale is in-flight for repo 1; it must wait
	// until linkStale finishes rather than mutating the snapshot concurrently.
	job, err := a.queue.EnqueueReindex(ctx, 1, sha, "")
	if err != nil {
		close(releaseLink)
		t.Fatal(err)
	}
	for deadline := time.Now().Add(300 * time.Millisecond); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if j, err := a.queue.Get(ctx, job.ID); err != nil {
			close(releaseLink)
			t.Fatal(err)
		} else if j.Status == jobs.StatusSucceeded {
			close(releaseLink)
			t.Fatal("reindex completed concurrently while startup linkStale was still in-flight")
		}
	}
	close(releaseLink)

	for wait := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		j, err := a.queue.Get(ctx, job.ID)
		if err != nil {
			t.Fatal(err)
		}
		if j.Status == jobs.StatusSucceeded {
			break
		}
		if j.Status == jobs.StatusFailed {
			t.Fatalf("reindex job failed: %s", j.Error)
		}
		if time.Now().After(wait) {
			t.Fatalf("reindex job did not finish (status=%s)", j.Status)
		}
	}
	if got := snapEdges(t, db, 1); got != "go.mod>main.go main.go>pkg/a.go" {
		t.Fatalf("file_edges after reindex = %q, want %q", got, "go.mod>main.go main.go>pkg/a.go")
	}
	var legacy int
	if err := db.QueryRow(`SELECT count(*) FROM source_files WHERE snapshot_id = 1 AND path = 'legacy/old.go'`).Scan(&legacy); err != nil || legacy != 0 {
		t.Fatalf("removed file still in source_files: %d (%v)", legacy, err)
	}
}

// TestRunLinkStaleDefersBusyRepoAndSkipsRebuilt: a busy repository does not
// stall startup linking of other repositories, and once its job finishes and
// rebuilds the graph, linkStale skips re-linking it.
func TestRunLinkStaleDefersBusyRepoAndSkipsRebuilt(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	db, err := storage.Open(ctx, filepath.Join(dir, "deepcode.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`INSERT INTO repositories(id, url, owner, name) VALUES
		(1, 'https://github.com/acme/one', 'acme', 'one'), (2, 'https://github.com/acme/two', 'acme', 'two');
		INSERT INTO snapshots(id, repository_id, commit_sha, status) VALUES (1, 1, 'a', 'ready'), (2, 2, 'b', 'ready')`); err != nil {
		t.Fatal(err)
	}
	seedSnapshotFile(t, db, 1, "go.mod", "go.mod", "module example.com/one\n\ngo 1.22\n")
	seedSnapshotFile(t, db, 1, "main.go", "go", "package main\n\nimport \"example.com/one/old\"\n\nfunc main() { old.F() }\n")
	seedSnapshotFile(t, db, 1, "old/old.go", "go", "package old\n\nfunc F() {}\n")
	seedSnapshotFile(t, db, 2, "go.mod", "go.mod", "module example.com/two\n\ngo 1.22\n")
	seedSnapshotFile(t, db, 2, "main.go", "go", "package main\n\nimport \"example.com/two/pkg\"\n\nfunc main() { pkg.A() }\n")
	seedSnapshotFile(t, db, 2, "pkg/a.go", "go", "package pkg\n\nfunc A() {}\n")

	log.SetOutput(io.Discard)
	defer log.SetOutput(os.Stderr)
	a, err := New(ctx, Config{DataDir: dir}, db, http.NotFoundHandler(), true)
	if err != nil {
		t.Fatal(err)
	}
	unlockRepo1, err := a.pipeline.locks.lock(ctx, 1)
	if err != nil {
		t.Fatal(err)
	}
	repo2Linked := make(chan struct{})
	a.pipeline.onLink = func(ctx context.Context, snap int64, link func() (bool, error)) (bool, error) {
		did, err := link()
		if snap == 2 {
			close(repo2Linked)
		}
		return did, err
	}
	type result struct {
		n   int
		err error
	}
	done := make(chan result, 1)
	go func() { n, err := a.pipeline.linkStaleSnapshots(ctx); done <- result{n, err} }()

	select {
	case <-repo2Linked:
	case <-time.After(5 * time.Second):
		unlockRepo1()
		t.Fatal("repo 2 was blocked behind busy repo 1")
	}
	if _, err := db.Exec(`INSERT INTO file_edges(snapshot_id, src, dst) VALUES (1, 'main.go', 'pkg/new.go')`); err != nil {
		unlockRepo1()
		t.Fatal(err)
	}
	unlockRepo1()

	if res := <-done; res.err != nil || res.n != 1 {
		t.Fatalf("linkStaleSnapshots = (%d, %v), want (1, nil)", res.n, res.err)
	}
	if got := snapEdges(t, db, 1); got != "main.go>pkg/new.go" {
		t.Fatalf("repo 1 edges clobbered: got %q, want %q", got, "main.go>pkg/new.go")
	}
	if got := snapEdges(t, db, 2); got != "main.go>pkg/a.go" {
		t.Fatalf("repo 2 edges = %q, want %q", got, "main.go>pkg/a.go")
	}
}

// TestRepoLocksCancel: waiting on a busy repository returns ctx.Err() as soon
// as ctx is cancelled.
func TestRepoLocksCancel(t *testing.T) {
	locks := newRepoLocks()
	unlock, ok := locks.tryLock(1)
	if !ok {
		t.Fatal("tryLock failed on free repo")
	}
	defer unlock()
	if _, ok := locks.tryLock(1); ok {
		t.Fatal("tryLock succeeded on busy repo")
	}
	ctx, cancel := context.WithCancel(context.Background())
	errCh := make(chan error, 1)
	go func() { _, err := locks.lock(ctx, 1); errCh <- err }()
	cancel()
	select {
	case err := <-errCh:
		if err != context.Canceled {
			t.Fatalf("lock error = %v, want context.Canceled", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("lock did not return after context cancellation")
	}
}
