package indexer_test

import (
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"deepcode/internal/knowledge/retrieval"
	retrievalstore "deepcode/internal/knowledge/retrieval/store"
	"deepcode/internal/platform/events"
	"deepcode/internal/platform/jobs"
	"deepcode/internal/platform/storage"
	"deepcode/internal/repo/git"
	"deepcode/internal/repo/gitserver"
	serverstore "deepcode/internal/repo/gitserver/store"
	"deepcode/internal/repo/index/graph"
	graphstore "deepcode/internal/repo/index/graphstore"
	"deepcode/internal/repo/index/indexer"
	"deepcode/internal/repo/index/indexer/store"
)

func TestClassSymbolSearch(t *testing.T) {
	ctx := t.Context()
	remote, data := t.TempDir(), t.TempDir()
	for path, src := range map[string]string{
		"resolver.js": `export class Declared {
  resolve() {}
}
export const Assigned = class {
  resolve() {
    return 1;
  }
};
export const Renamed = class Internal {
  resolve() {}
};
`,
		"resolver.ts": `export const Typed = (class {
  resolve(): number {
    return 1;
  }
}) satisfies Resolver;
`,
		"resolver.tsx": `export const Widget = class {
  render() { return <div />; }
};
`,
		"models.py": `class Order:
    class Config:
        def validate(self):
            pass

        class Rule:
            def check(self):
                pass

class Invoice:
    class Config:
        def validate(self):
            pass
`,
	} {
		if err := os.WriteFile(filepath.Join(remote, path), []byte(src), 0644); err != nil {
			t.Fatal(err)
		}
	}
	gitRun := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", remote, "-c", "user.name=Test", "-c", "user.email=test@example.com", "-c", "commit.gpgsign=false"}, args...)...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	gitRun("init", "-q", "-b", "main")
	gitRun("add", "resolver.js", "resolver.ts", "resolver.tsx", "models.py")
	gitRun("commit", "-qm", "class symbol fixture")
	sha := gitRun("rev-parse", "HEAD")
	p := filepath.ToSlash(remote)
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	t.Setenv("GIT_CONFIG_COUNT", "1")
	t.Setenv("GIT_CONFIG_KEY_0", "url."+(&url.URL{Scheme: "file", Path: p}).String()+".insteadOf")
	t.Setenv("GIT_CONFIG_VALUE_0", "https://github.com/example/classes.git")
	db, err := storage.Open(ctx, filepath.Join(data, "index.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.ExecContext(ctx, `INSERT INTO repositories(id, url, owner, name, git_server_id)
		VALUES (1, 'https://github.com/example/classes', 'example', 'classes', 1)`); err != nil {
		t.Fatal(err)
	}
	bus, err := events.New()
	if err != nil {
		t.Fatal(err)
	}
	ix := &indexer.Indexer{
		Store: &store.Store{DB: db}, Graph: &graph.Graph{Store: &graphstore.Store{DB: db}}, Events: bus,
		Git: &git.Client{Dir: data, AllowProtocol: "file"}, Servers: &gitserver.Service{Store: &serverstore.Store{DB: db}},
		Limits: indexer.Limits{MaxFiles: 10, MaxFileBytes: 1024, MaxTotalBytes: 4096},
	}
	if err := ix.Run(ctx, 1, sha, jobs.Progress{}); err != nil {
		t.Fatal(err)
	}
	snap, err := ix.Store.Published(ctx, 1)
	if err != nil {
		t.Fatal(err)
	}

	r := &retrieval.Retriever{Store: &retrievalstore.Store{DB: db}}
	type match struct {
		name, kind, path string
		start, end       int
	}
	for _, tc := range []struct {
		query string
		want  []match
	}{
		{"Declared.resolve", []match{{"Declared.resolve", "method", "resolver.js", 2, 2}}},
		{"Assigned", []match{{"Assigned", "class", "resolver.js", 4, 8}, {"Assigned.resolve", "method", "resolver.js", 5, 7}}},
		{"Assigned.resolve", []match{{"Assigned.resolve", "method", "resolver.js", 5, 7}}},
		{"Renamed.resolve", []match{{"Renamed.resolve", "method", "resolver.js", 10, 10}}},
		{"Internal", nil},
		{"Typed.resolve", []match{{"Typed.resolve", "method", "resolver.ts", 2, 4}}},
		{"Widget.render", []match{{"Widget.render", "method", "resolver.tsx", 2, 2}}},
		{"Order.Config.validate", []match{{"Order.Config.validate", "method", "models.py", 3, 4}}},
		{"Order.Config.Rule", []match{{"Order.Config.Rule", "class", "models.py", 6, 8}, {"Order.Config.Rule.check", "method", "models.py", 7, 8}}},
		{"Invoice.Config.validate", []match{{"Invoice.Config.validate", "method", "models.py", 12, 13}}},
	} {
		t.Run(tc.query, func(t *testing.T) {
			hits, err := r.Symbols(ctx, snap, tc.query, 50)
			if err != nil {
				t.Fatal(err)
			}
			var got []match
			for _, h := range hits {
				got = append(got, match{h.QualifiedName, h.Kind, h.Path, h.StartLine, h.EndLine})
			}
			if !slices.Equal(got, tc.want) {
				t.Fatalf("Symbols(%q) = %+v, want %+v", tc.query, got, tc.want)
			}
			t.Logf("Symbols(%q) = %+v", tc.query, got)
		})
	}
}
