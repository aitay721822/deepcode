package catalog

import (
	"context"
	"errors"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"deepcode/internal/platform/events"
	"deepcode/internal/platform/jobs"
	jobstore "deepcode/internal/platform/jobs/store"
	"deepcode/internal/platform/storage"
	"deepcode/internal/repo/catalog/store"
	"deepcode/internal/repo/git"
	"deepcode/internal/repo/gitserver"
	serverstore "deepcode/internal/repo/gitserver/store"
	"deepcode/internal/repo/index/analyzer"
)

// TestPoll: the poller queues an index job for a remote HEAD that is not the
// published commit, once: not while it is queued or running, and not again
// once it failed, even when the branch goes back to its commit later; Sync
// retries it. A HEAD whose job succeeded but is not the published commit (the
// branch went back and forth) is queued again. The job is the one of the
// configured embedding model.
func TestPoll(t *testing.T) {
	ctx := context.Background()
	remote := t.TempDir()
	run := func(args ...string) string {
		t.Helper()
		out, err := exec.Command("git", append([]string{"-C", remote, "-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false"}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	commit := func() string {
		run("commit", "-q", "--allow-empty", "-m", "change")
		return run("rev-parse", "HEAD")
	}
	run("init", "-q", "-b", "main")
	first := commit()
	url := filepath.ToSlash(remote)
	if !strings.HasPrefix(url, "/") {
		url = "/" + url
	}
	t.Setenv("GIT_CONFIG_COUNT", "1")
	t.Setenv("GIT_CONFIG_KEY_0", "url.file://"+url+".insteadOf")
	t.Setenv("GIT_CONFIG_VALUE_0", "https://github.com/acme/demo.git")

	db, err := storage.Open(ctx, filepath.Join(t.TempDir(), "deepcode.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.Exec(q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	exec(`INSERT INTO repositories(id, url, owner, name, default_branch) VALUES (1, 'https://github.com/acme/demo', 'acme', 'demo', 'main')`)
	bus, err := events.New()
	if err != nil {
		t.Fatal(err)
	}
	box, err := gitserver.OpenBox(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	c := &Catalog{Store: &store.Store{DB: db}, Queue: jobs.New(&jobstore.Store{DB: db}, bus, time.Minute), Git: &git.Client{Dir: t.TempDir(), AllowProtocol: "file"},
		Servers: &gitserver.Service{Store: &serverstore.Store{DB: db}, Box: box}, EmbedModel: "fake-embed"}
	poll := func() *jobs.Job {
		t.Helper()
		j, err := c.Poll(ctx, 1)
		if err != nil {
			t.Fatal(err)
		}
		return j
	}
	// publish finishes job j as an index does: its commit becomes snapshot snap, published.
	publish := func(j *jobs.Job, snap int) {
		t.Helper()
		exec(`UPDATE jobs SET status = 'succeeded' WHERE id = ?`, j.ID)
		exec(`INSERT INTO snapshots(id, repository_id, commit_sha, status, analyzer) VALUES (?, 1, ?, 'ready', ?)`, snap, j.CommitSHA, analyzer.Version)
		exec(`UPDATE repositories SET ready_snapshot_id = ?`, snap)
	}

	j1 := poll()
	if j1 == nil || j1.Kind != jobs.KindIndex || j1.CommitSHA != first {
		t.Fatalf("a repository not indexed yet polled: %+v", j1)
	}
	if again := poll(); again != nil {
		t.Fatalf("a queued commit polled again: %+v", again)
	}
	exec(`UPDATE jobs SET status = 'running' WHERE id = ?`, j1.ID)
	if again := poll(); again != nil {
		t.Fatalf("a running commit polled again: %+v", again)
	}
	publish(j1, 1)
	if again := poll(); again != nil {
		t.Fatalf("the published commit polled: %+v", again)
	}
	run("branch", "-m", "main", "trunk")
	if again := poll(); again != nil {
		t.Fatalf("a rename at the published commit queued a job: %+v", again)
	}
	if repo, err := c.Get(ctx, 1); err != nil || repo.DefaultBranch != "trunk" {
		t.Errorf("default branch after poll = %q, %v; want trunk", repo.DefaultBranch, err)
	}
	run("branch", "-m", "trunk", "main")
	exec(`UPDATE snapshots SET analyzer = 0 WHERE id = 1`) // as before this version, which reads more of it
	if again := poll(); again == nil || again.ID != j1.ID || again.Status != jobs.StatusQueued {
		t.Fatalf("the published commit an older analyzer read polled: %+v", again)
	}
	exec(`UPDATE jobs SET status = 'succeeded' WHERE id = ?`, j1.ID)
	exec(`UPDATE snapshots SET analyzer = ? WHERE id = 1`, analyzer.Version)
	second := commit()
	j2 := poll()
	if j2 == nil || j2.CommitSHA != second {
		t.Fatalf("a new commit polled: %+v", j2)
	}
	exec(`UPDATE jobs SET status = 'failed' WHERE id = ?`, j2.ID)
	if again := poll(); again != nil {
		t.Fatalf("a failed commit polled again: %+v", again)
	}
	if retry, err := c.Sync(ctx, 1); err != nil || retry == nil || retry.ID != j2.ID || retry.Status != jobs.StatusQueued {
		t.Fatalf("Sync after the failure: %+v %v", retry, err)
	}
	exec(`UPDATE jobs SET status = 'succeeded' WHERE id = ?`, j2.ID)
	if again := poll(); again == nil || again.ID != j2.ID || again.Status != jobs.StatusQueued {
		t.Fatalf("a commit indexed before, but not the published one, polled: %+v", again)
	}
	exec(`UPDATE jobs SET status = 'failed' WHERE id = ?`, j2.ID)
	third := commit()
	j3 := poll()
	if j3 == nil || j3.CommitSHA != third {
		t.Fatalf("a commit after the failed one polled: %+v", j3)
	}
	publish(j3, 2)
	run("update-ref", "refs/heads/main", second) // force-pushed back to the commit whose job failed
	if again := poll(); again != nil {
		t.Fatalf("a failed commit the branch went back to polled again: %+v", again)
	}

	// A wiki left generating by a job that ended after a restart is written again; one queued is returned as it is.
	run("update-ref", "refs/heads/main", third)
	run("branch", "-m", "main", "stable")
	exec(`UPDATE snapshots SET embedding_model = 'fake-embed', wiki_status = 'generating' WHERE id = 2`)
	c.ChatModel = "chat"
	wiki, err := c.Sync(ctx, 1)
	if again, _ := c.Sync(ctx, 1); err != nil || wiki == nil || wiki.Kind != jobs.KindWiki || again == nil || again.ID != wiki.ID {
		t.Fatalf("Sync of a wiki left generating: %+v, then %+v, %v", wiki, again, err)
	}
	if repo, err := c.Get(ctx, 1); err != nil || repo.DefaultBranch != "stable" {
		t.Errorf("default branch after sync = %q, %v; want stable", repo.DefaultBranch, err)
	}
}

// TestSnapshotID: a snapshot's public id names it only under its own
// repository: another repository's, a row id or an unknown one is not found.
func TestSnapshotID(t *testing.T) {
	ctx := context.Background()
	db, err := storage.Open(ctx, filepath.Join(t.TempDir(), "deepcode.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, q := range []string{
		`INSERT INTO repositories(id, url, owner, name) VALUES (1, 'https://github.com/a/b', 'a', 'b'), (2, 'https://github.com/a/c', 'a', 'c')`,
		`INSERT INTO snapshots(id, repository_id, commit_sha, status) VALUES (7, 1, 'abc', 'ready')`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	var pub string
	if err := db.QueryRow(`SELECT public_id FROM snapshots WHERE id = 7`).Scan(&pub); err != nil {
		t.Fatal(err)
	}
	c := &Catalog{Store: &store.Store{DB: db}}
	if id, err := c.SnapshotID(ctx, 1, pub); err != nil || id != 7 {
		t.Fatalf("its own repository's: %d %v", id, err)
	}
	for _, at := range []struct {
		repo int64
		id   string
	}{{2, pub}, {1, "7"}, {1, "zzzzzzzzzzzzzzzzzzzzzzzz"}} {
		if _, err := c.SnapshotID(ctx, at.repo, at.id); !errors.Is(err, ErrNotFound) {
			t.Errorf("snapshot %q of repository %d: %v", at.id, at.repo, err)
		}
	}
}
