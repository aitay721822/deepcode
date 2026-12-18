// Package python resolves a Python file's imports to the files they name:
// absolute modules from the repository root or a src/ tree, and relative
// imports against the importing file's package.
package python

import (
	"path"
	"regexp"
	"sort"
	"strings"

	"github.com/pelletier/go-toml/v2"
)

// Resolve returns the edges {src, dst} that files' Python import facts name:
// "module:a.b" for `import a.b`, "from:a.b" for `from a.b import ...`, and
// "name:a.b.C" for the name itself, a submodule when one exists. A module
// resolves under the repository root and under each src/ tree (or a tree a
// pyproject.toml, setup.cfg or setup.py names), a package's __init__.py
// included.
func Resolve(files map[string][]string, configs map[string]string) [][2]string {
	sourceRoots := roots(files, configs)
	mods, fileRoots := modules(files, sourceRoots)
	var plainRoots []string
	for _, root := range sourceRoots {
		if root.prefix == "" {
			plainRoots = append(plainRoots, root.dir)
		}
	}
	seen := map[[2]string]bool{}
	var out [][2]string
	for src, facts := range files {
		if !strings.HasSuffix(src, ".py") {
			continue
		}
		for _, f := range facts {
			for _, dst := range targets(src, f, fileRoots[src], mods, files, plainRoots) {
				if dst == src || seen[[2]string{src, dst}] {
					continue
				}
				seen[[2]string{src, dst}] = true
				out = append(out, [2]string{src, dst})
			}
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i][0] != out[j][0] {
			return out[i][0] < out[j][0]
		}
		return out[i][1] < out[j][1]
	})
	return out
}

type sourceRoot struct {
	dir, prefix string
}

// roots are the directories a module path may start at: the repository root,
// each src/ tree, and those a Python package setting names.
func roots(files map[string][]string, configs map[string]string) []sourceRoot {
	set := map[sourceRoot]bool{}
	named := map[string]bool{}
	for p, text := range configs {
		dir := path.Dir(p)
		for _, where := range wheres(path.Base(p), text) {
			if path.IsAbs(where.dir) {
				continue
			}
			root := path.Join(dir, where.dir)
			if root == ".." || strings.HasPrefix(root, "../") {
				continue
			}
			if root == "." {
				root = ""
			}
			where.dir = root
			set[where] = true
			if where.prefix != "" {
				named[where.dir] = true
			}
		}
	}
	if !named[""] {
		set[sourceRoot{}] = true
	}
	for p := range files {
		parts := strings.Split(p, "/")
		for i, part := range parts {
			if part == "src" {
				dir := strings.Join(parts[:i+1], "/")
				if !named[dir] {
					set[sourceRoot{dir: dir}] = true
				}
			}
		}
	}
	out := make([]sourceRoot, 0, len(set))
	for r := range set {
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool { return len(out[i].dir) > len(out[j].dir) }) // the deepest first
	return out
}

var whereRe = regexp.MustCompile(`(?m)^\s*where\s*=\s*["']?([^"'\n]+)`)

// whereInlineRe finds a where= inside a call, as setup.py's find_packages.
var whereInlineRe = regexp.MustCompile(`where\s*=\s*["']([^"']+)["']`)

// wheres are the source roots a Python package setting names, relative to its
// file's directory.
func wheres(base, text string) []sourceRoot {
	switch base {
	case "pyproject.toml":
		var m struct {
			Tool struct {
				Setuptools struct {
					PackageDir map[string]string `toml:"package-dir"`
					Packages   struct {
						Find struct {
							Where []string
						} `toml:"find"`
					} `toml:"packages"`
				} `toml:"setuptools"`
				Poetry struct {
					Packages []struct{ From string }
				} `toml:"poetry"`
			}
		}
		if toml.Unmarshal([]byte(text), &m) != nil {
			return nil
		}
		var out []sourceRoot
		for prefix, dir := range m.Tool.Setuptools.PackageDir {
			out = append(out, sourceRoot{dir: dir, prefix: prefix})
		}
		for _, dir := range m.Tool.Setuptools.Packages.Find.Where {
			out = append(out, sourceRoot{dir: dir})
		}
		for _, p := range m.Tool.Poetry.Packages {
			out = append(out, sourceRoot{dir: p.From})
		}
		return out
	case "setup.cfg":
		var out []sourceRoot
		for _, m := range whereRe.FindAllStringSubmatch(text, -1) {
			for _, s := range strings.Split(m[1], ",") {
				out = append(out, sourceRoot{dir: strings.TrimSpace(s)})
			}
		}
		return out
	case "setup.py":
		var out []sourceRoot
		for _, m := range whereInlineRe.FindAllStringSubmatch(text, -1) {
			out = append(out, sourceRoot{dir: m[1]})
		}
		return out
	}
	return nil
}

type moduleCandidate struct {
	path, root string
}

// modules maps module names to their files, and each file to its deepest source root.
func modules(files map[string][]string, roots []sourceRoot) (map[string][]moduleCandidate, map[string]string) {
	mods, fileRoots := map[string][]moduleCandidate{}, map[string]string{}
	paths := make([]string, 0, len(files))
	for p := range files {
		if strings.HasSuffix(p, ".py") {
			paths = append(paths, p)
		}
	}
	sort.Strings(paths)
	for _, p := range paths {
		for _, root := range roots {
			rel := p
			if root.dir != "" {
				if !strings.HasPrefix(p, root.dir+"/") {
					continue
				}
				rel = strings.TrimPrefix(p, root.dir+"/")
			}
			if _, ok := fileRoots[p]; !ok {
				fileRoots[p] = root.dir
			}
			name := join(root.prefix, moduleName(rel))
			if name == "" {
				continue
			}
			mods[name] = append(mods[name], moduleCandidate{path: p, root: root.dir})
		}
	}
	return mods, fileRoots
}

// moduleName is the module a path relative to a root names.
func moduleName(rel string) string {
	rel = strings.TrimSuffix(rel, ".py")
	if rel == "__init__" {
		return ""
	}
	rel = strings.TrimSuffix(rel, "/__init__")
	return strings.ReplaceAll(rel, "/", ".")
}

// targets are the files a fact in file src names.
func targets(src, fact, root string, mods map[string][]moduleCandidate, files map[string][]string, roots []string) []string {
	switch {
	case strings.HasPrefix(fact, "module:"):
		return at(mods[strings.TrimPrefix(fact, "module:")], root)
	case strings.HasPrefix(fact, "from:"):
		mod := strings.TrimPrefix(fact, "from:")
		if strings.HasPrefix(mod, ".") {
			return relative(src, mod, files, roots, false)
		}
		return at(mods[mod], root)
	case strings.HasPrefix(fact, "name:"):
		mod := strings.TrimPrefix(fact, "name:")
		if strings.HasPrefix(mod, ".") {
			return relative(src, mod, files, roots, true)
		}
		if got := at(mods[mod], root); len(got) > 0 { // a submodule
			return got
		}
		return at(mods[parent(mod)], root) // else the module holding the name
	}
	return nil
}

// at prefers the importer's root, then a package over a module, then path order.
func at(candidates []moduleCandidate, root string) []string {
	if len(candidates) == 0 {
		return nil
	}
	best := candidates[0]
	for _, cand := range candidates[1:] {
		if (cand.root == root) != (best.root == root) {
			if cand.root == root {
				best = cand
			}
		} else if strings.HasSuffix(cand.path, "/__init__.py") && !strings.HasSuffix(best.path, "/__init__.py") {
			best = cand
		}
	}
	return []string{best.path}
}

// parent is module without its last part.
func parent(mod string) string {
	if i := strings.LastIndex(mod, "."); i >= 0 {
		return mod[:i]
	}
	return ""
}

// join puts rel under dir with one dot.
func join(dir, rel string) string {
	if dir == "" {
		return rel
	}
	if rel == "" {
		return dir
	}
	return dir + "." + rel
}
