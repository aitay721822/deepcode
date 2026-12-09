package hooks

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"deepcode/internal/platform/events"
	"deepcode/internal/platform/jobs"
	jobstore "deepcode/internal/platform/jobs/store"
	"deepcode/internal/platform/storage"
	"deepcode/internal/repo/catalog"
	"deepcode/internal/repo/catalog/store"
	"deepcode/internal/repo/git"
	"deepcode/internal/repo/gitserver"
	serverstore "deepcode/internal/repo/gitserver/store"
)

func TestRenamedDefaultBranchPush(t *testing.T) {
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
	run("init", "-q", "-b", "master")
	run("commit", "-q", "--allow-empty", "-m", "one")
	run("branch", "-m", "master", "main") // the owner renames the default branch upstream
	run("commit", "-q", "--allow-empty", "-m", "two")
	head := run("rev-parse", "HEAD")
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
	// Imported while the default branch was master.
	if _, err := db.Exec(`INSERT INTO repositories(id, url, owner, name, default_branch) VALUES (1, 'https://github.com/acme/demo', 'acme', 'demo', 'master')`); err != nil {
		t.Fatal(err)
	}
	var public string
	if err := db.QueryRow(`SELECT public_id FROM repositories WHERE id = 1`).Scan(&public); err != nil {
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
	c := &catalog.Catalog{Store: &store.Store{DB: db}, Queue: jobs.New(&jobstore.Store{DB: db}, bus, time.Minute), Git: &git.Client{Dir: t.TempDir(), AllowProtocol: "file"},
		Servers: &gitserver.Service{Store: &serverstore.Store{DB: db}, Box: box}, EmbedModel: "fake-embed"}
	secret := strings.Repeat("s", 40)
	if err := c.Store.SetWebhookSecret(ctx, 1, box.Seal(secret)); err != nil {
		t.Fatal(err)
	}
	gin.SetMode(gin.TestMode)
	r := gin.New()
	(&API{Catalog: c, Box: box}).MountPublic(r)
	push := func(branch string) *httptest.ResponseRecorder {
		body := `{"ref":"refs/heads/` + branch + `","after":"` + head + `"}`
		req := httptest.NewRequest(http.MethodPost, "/hooks/"+public, strings.NewReader(body))
		req.Header.Set("X-Hub-Signature-256", GitHub(secret, []byte(body)))
		req.Header.Set("X-GitHub-Event", "push")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		return w
	}
	w := push("main")
	t.Logf("push to the remote's real default branch main: %d %s", w.Code, w.Body.String())
	if w.Code != http.StatusAccepted {
		t.Fatalf("want 202 accepted (index job for %s), got %d %s", head[:7], w.Code, w.Body.String())
	}
	repo, err := c.Get(ctx, 1)
	if err != nil || repo.Job == nil || repo.Job.CommitSHA != head || repo.DefaultBranch != "main" {
		t.Fatalf("after push: default branch %q, job %+v, error %v", repo.DefaultBranch, repo.Job, err)
	}
	if w := push("master"); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"ignored":true`) {
		t.Errorf("push to the old default: %d %s; want ignored", w.Code, w.Body.String())
	}
	run("branch", "release", "HEAD~1")
	if err := c.SetBranch(ctx, 1, "release"); err != nil {
		t.Fatal(err)
	}
	if w := push("main"); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"ignored":true`) {
		t.Errorf("push to the default while tracking release: %d %s; want ignored", w.Code, w.Body.String())
	}
}
