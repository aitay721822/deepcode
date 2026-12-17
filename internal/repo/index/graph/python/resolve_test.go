package python

import (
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

func TestResolveRelativeImportsStayInSourceRoot(t *testing.T) {
	files := map[string][]string{
		"packages/a/src/tools/src/pkg/__init__.py": nil,
		"packages/a/src/tools/src/pkg/from.py":     {"from:.x", "name:.x.value"},
		"packages/a/src/tools/src/pkg/name.py":     {"from:.", "name:.x"},
		"packages/b/src/pkg/__init__.py":           nil,
		"packages/b/src/pkg/x.py":                  nil,
	}
	want := [][2]string{{"packages/a/src/tools/src/pkg/name.py", "packages/a/src/tools/src/pkg/__init__.py"}}
	if got := Resolve(files, nil); !reflect.DeepEqual(got, want) {
		t.Fatalf("edges %v, want %v", got, want)
	}
}

func TestResolveRelativeImportsAcrossNamespaceRoots(t *testing.T) {
	files := map[string][]string{
		"packages/a/src/ns/x.py": {"from:.", "name:.y"},
		"packages/b/src/ns/y.py": nil,
	}
	want := [][2]string{{"packages/a/src/ns/x.py", "packages/b/src/ns/y.py"}}
	if got := Resolve(files, nil); !reflect.DeepEqual(got, want) {
		t.Fatalf("edges %v, want %v", got, want)
	}
}

// TestWheres: pyproject.toml and setup.cfg name a source root.
func TestWheres(t *testing.T) {
	if got := wheres("pyproject.toml", "[tool.setuptools]\npackage-dir = {\"\" = \"lib\"}\n[tool.setuptools.packages.find]\nwhere = [\"src\"]\n"); !reflect.DeepEqual(got, []string{"lib", "src"}) {
		t.Errorf("pyproject wheres %q", got)
	}
	if got := wheres("setup.cfg", "[options.packages.find]\nwhere = src, lib\n"); !reflect.DeepEqual(got, []string{"src", "lib"}) {
		t.Errorf("setup.cfg wheres %q", got)
	}
	if got := wheres("setup.py", "find_packages(where=\"src\")"); !reflect.DeepEqual(got, []string{"src"}) {
		t.Errorf("setup.py wheres %q", got)
	}
}
