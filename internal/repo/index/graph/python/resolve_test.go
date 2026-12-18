package python

import (
	"path"
	"reflect"
	"testing"
)

// TestResolve: absolute modules under the root and a src/ tree, package
// __init__.py files, a name that is a submodule, and relative imports against
// the importing file's package.
func TestResolve(t *testing.T) {
	files := map[string][]string{
		"app/main.py":       {"from:pkg.mod", "name:pkg.mod.Thing", "name:pkg.util"},
		"pkg/__init__.py":   nil,
		"pkg/mod.py":        {"from:.", "name:.util", "from:..pkg", "name:..pkg.mod", "from:os", "name:os.path"},
		"pkg/util.py":       {"module:os", "from:pkg", "name:pkg.mod"},
		"pkg/__main__.py":   {"from:.", "name:.util"},
		"src/lib/core.py":   {"from:.", "name:.helper", "from:lib", "name:lib.helper"},
		"src/lib/helper.py": nil,
	}
	got := Resolve(files, nil)
	want := [][2]string{
		{"app/main.py", "pkg/mod.py"},
		{"app/main.py", "pkg/util.py"},
		{"pkg/__main__.py", "pkg/__init__.py"},
		{"pkg/__main__.py", "pkg/util.py"},
		{"pkg/mod.py", "pkg/__init__.py"},
		{"pkg/mod.py", "pkg/util.py"},
		{"pkg/util.py", "pkg/__init__.py"},
		{"pkg/util.py", "pkg/mod.py"},
		{"src/lib/core.py", "src/lib/helper.py"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("edges %v\nwant %v", got, want)
	}
}

func TestResolvePrefersNearestSourceRoot(t *testing.T) {
	files := map[string][]string{
		"main.py":                              {"module:app.util", "module:app.model"},
		"packages/a/src/app/util.py":           nil,
		"packages/a/src/app/model.py":          nil,
		"packages/b/src/app/main.py":           {"from:app.util", "name:app.model.Model"},
		"packages/b/src/app/util.py":           nil,
		"packages/b/src/app/model/__init__.py": nil,
		"packages/b/src/tools/src/app/main.py": {"from:.", "name:.util"},
		"packages/b/src/tools/src/app/util.py": nil,
	}
	want := [][2]string{
		{"main.py", "packages/a/src/app/util.py"},
		{"main.py", "packages/b/src/app/model/__init__.py"},
		{"packages/b/src/app/main.py", "packages/b/src/app/model/__init__.py"},
		{"packages/b/src/app/main.py", "packages/b/src/app/util.py"},
		{"packages/b/src/tools/src/app/main.py", "packages/b/src/tools/src/app/util.py"},
	}
	if got := Resolve(files, nil); !reflect.DeepEqual(got, want) {
		t.Fatalf("edges %v\nwant %v", got, want)
	}
}

func TestResolvePrefersNearestNamedPackageDir(t *testing.T) {
	files := map[string][]string{
		"packages/a/lib/util.py": nil,
		"packages/b/lib/main.py": {"module:backend.util"},
		"packages/b/lib/util.py": nil,
	}
	const config = "[tool.setuptools]\npackage-dir = {backend = \"./lib\"}\n"
	configs := map[string]string{
		"packages/a/pyproject.toml": config,
		"packages/b/pyproject.toml": config,
	}
	want := [][2]string{{"packages/b/lib/main.py", "packages/b/lib/util.py"}}
	if got := Resolve(files, configs); !reflect.DeepEqual(got, want) {
		t.Fatalf("edges %v\nwant %v", got, want)
	}
}

func TestResolvePackageDirMappings(t *testing.T) {
	files := map[string][]string{
		"main.py":         {"module:backend", "from:backend.logging", "module:plain"},
		"unqualified.py":  {"module:logging"},
		"lib/__init__.py": nil,
		"lib/logging.py":  nil,
		"source/plain.py": nil,
	}
	configs := map[string]string{
		"pyproject.toml": "[tool.setuptools]\npackage-dir = {backend = \"lib\", \"\" = \"source\"}\n",
	}
	want := [][2]string{
		{"main.py", "lib/__init__.py"},
		{"main.py", "lib/logging.py"},
		{"main.py", "source/plain.py"},
	}
	if got := Resolve(files, configs); !reflect.DeepEqual(got, want) {
		t.Fatalf("edges %v\nwant %v", got, want)
	}
}

func TestResolveNamedPackageDirOverridesInferredSrc(t *testing.T) {
	files := map[string][]string{
		"qualified.py":   {"module:backend.logging"},
		"unqualified.py": {"module:logging"},
		"src/logging.py": nil,
	}
	configs := map[string]string{
		"pyproject.toml": "[tool.setuptools]\npackage-dir = {backend = \"src\"}\n",
	}
	want := [][2]string{{"qualified.py", "src/logging.py"}}
	if got := Resolve(files, configs); !reflect.DeepEqual(got, want) {
		t.Fatalf("edges %v\nwant %v", got, want)
	}
}

func TestResolveNormalizesNamedPackageDir(t *testing.T) {
	for _, tt := range []struct {
		name, config, text, root string
	}{
		{"subpackage", "packages/api/pyproject.toml", "[tool.setuptools]\npackage-dir = {backend = \"./src\"}\n", "packages/api/src"},
		{"repository root", "pyproject.toml", "[tool.setuptools]\npackage-dir = {backend = \".\"}\n", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			module := path.Join(tt.root, "logging.py")
			files := map[string][]string{
				"qualified.py":   {"module:backend.logging"},
				"unqualified.py": {"module:logging"},
				module:           nil,
			}
			want := [][2]string{{"qualified.py", module}}
			if got := Resolve(files, map[string]string{tt.config: tt.text}); !reflect.DeepEqual(got, want) {
				t.Errorf("edges %v, want %v", got, want)
			}
		})
	}
}

func TestResolveRelativeImportsWithNamedPackageDir(t *testing.T) {
	files := map[string][]string{
		"lib/ns/local.py":    {"name:.remote"},
		"lib/ns/remote.py":   nil,
		"src/ns/importer.py": {"name:.remote", "module:backend.ns.remote"},
		"src/ns/relative.py": {"name:.remote"},
	}
	configs := map[string]string{
		"pyproject.toml": "[tool.setuptools]\npackage-dir = {backend = \"lib\"}\n",
	}
	want := [][2]string{{"lib/ns/local.py", "lib/ns/remote.py"}, {"src/ns/importer.py", "lib/ns/remote.py"}}
	if got := Resolve(files, configs); !reflect.DeepEqual(got, want) {
		t.Fatalf("edges %v\nwant %v", got, want)
	}
}

func TestResolveRelativeImports(t *testing.T) {
	for _, tt := range []struct {
		name  string
		files map[string][]string
		want  [][2]string
	}{
		{
			name: "missing sibling of regular package",
			files: map[string][]string{
				"packages/a/src/pkg/__init__.py": nil,
				"packages/a/src/pkg/main.py":     {"from:.x", "name:.x.value"},
				"packages/b/src/pkg/__init__.py": nil,
				"packages/b/src/pkg/x.py":        nil,
			},
		},
		{
			name: "namespace portions span roots",
			files: map[string][]string{
				"packages/a/src/ns/x.py": {"from:.", "name:.y"},
				"packages/b/src/ns/y.py": nil,
			},
			want: [][2]string{{"packages/a/src/ns/x.py", "packages/b/src/ns/y.py"}},
		},
		{
			name: "namespace subpackage of regular package",
			files: map[string][]string{
				"packages/a/src/pkg/__init__.py": nil,
				"packages/a/src/pkg/ns/main.py":  {"from:.", "name:.local", "name:.x"},
				"packages/a/src/pkg/ns/local.py": nil,
				"packages/b/src/pkg/ns/x.py":     nil,
			},
			want: [][2]string{{"packages/a/src/pkg/ns/main.py", "packages/a/src/pkg/ns/local.py"}},
		},
		{
			name: "regular package is not a namespace portion",
			files: map[string][]string{
				"packages/a/src/ns/main.py":     {"from:.", "name:.x"},
				"packages/b/src/ns/__init__.py": nil,
				"packages/b/src/ns/x.py":        nil,
			},
		},
		{
			name: "too many relative levels",
			files: map[string][]string{
				"packages/a/src/pkg/main.py": {"from:.....x", "name:.....x.value"},
				"packages/b/src/x.py":        nil,
			},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := Resolve(tt.files, nil); !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("edges %v, want %v", got, tt.want)
			}
		})
	}
}

func TestResolveConfiguredRoots(t *testing.T) {
	for _, tt := range []struct {
		name, config, text, root string
	}{
		{"subpackage", "packages/api/pyproject.toml", "[tool.setuptools.packages.find]\nwhere = [\"lib\"]\n", "packages/api/lib"},
		{"relative", "pyproject.toml", "[tool.setuptools.packages.find]\nwhere = [\"./lib\"]\n", "lib"},
		{"config directory", "packages/api/pyproject.toml", "[tool.setuptools.packages.find]\nwhere = [\".\"]\n", "packages/api"},
		{"setup.cfg", "packages/api/setup.cfg", "[options.packages.find]\nwhere = lib\n", "packages/api/lib"},
		{"setup.py", "packages/api/setup.py", "find_packages(where=\"lib\")", "packages/api/lib"},
		{"parent within repo", "packages/api/setup.cfg", "[options.packages.find]\nwhere = ../shared\n", "packages/shared"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			main := path.Join(tt.root, "app/main.py")
			util := path.Join(tt.root, "app/util.py")
			files := map[string][]string{
				main: {"from:app.util", "name:app.util.helper"},
				util: nil,
			}
			configs := map[string]string{tt.config: tt.text}
			want := [][2]string{{main, util}}
			if got := Resolve(files, configs); !reflect.DeepEqual(got, want) {
				t.Errorf("edges %v, want %v", got, want)
			}
		})
	}
}

func TestRootsIgnorePathsOutsideRepo(t *testing.T) {
	configs := map[string]string{
		"pkg/pyproject.toml": "[tool.setuptools.packages.find]\nwhere = [\"../..\", \"../../lib\", \"/lib\", \"..\"]\n",
	}
	if got, want := roots(nil, configs), []sourceRoot{{}}; !reflect.DeepEqual(got, want) {
		t.Errorf("roots %q, want %q", got, want)
	}
}

// TestWheres: pyproject.toml and setup.cfg name a source root.
func TestWheres(t *testing.T) {
	if got := wheres("pyproject.toml", "[tool.setuptools]\npackage-dir = {\"\" = \"lib\"}\n[tool.setuptools.packages.find]\nwhere = [\"src\"]\n"); !reflect.DeepEqual(got, []sourceRoot{{dir: "lib"}, {dir: "src"}}) {
		t.Errorf("pyproject wheres %q", got)
	}
	if got := wheres("setup.cfg", "[options.packages.find]\nwhere = src, lib\n"); !reflect.DeepEqual(got, []sourceRoot{{dir: "src"}, {dir: "lib"}}) {
		t.Errorf("setup.cfg wheres %q", got)
	}
	if got := wheres("setup.py", "find_packages(where=\"src\")"); !reflect.DeepEqual(got, []sourceRoot{{dir: "src"}}) {
		t.Errorf("setup.py wheres %q", got)
	}
}
