package python

import (
	"path"
	"strings"
)

// relative looks next to the importer first, then in other namespace portions.
func relative(src, mod string, files map[string][]string, roots []string, importedName bool) []string {
	suffix := strings.TrimLeft(mod, ".")
	dir := path.Dir(src)
	for range len(mod) - len(suffix) - 1 {
		if dir == "." {
			return nil
		}
		dir = path.Dir(dir)
	}
	if file := relativeModule(files, dir, suffix, importedName); file != "" {
		return []string{file}
	}
	if suffix == "" {
		return nil
	}
	var best string
	for _, root := range roots {
		pkg := namespacePackage(files, dir, root)
		if pkg == "" {
			continue
		}
		for _, other := range roots {
			if other == root {
				continue
			}
			portion := path.Join(other, pkg)
			if namespacePackage(files, portion, other) == "" {
				continue
			}
			if file := relativeModule(files, portion, suffix, importedName); file != "" && (best == "" || file < best) {
				best = file
			}
		}
	}
	if best != "" {
		return []string{best}
	}
	return nil
}

// namespacePackage returns the package's path relative to root if neither it
// nor any enclosing directory up to root has an __init__.py.
func namespacePackage(files map[string][]string, dir, root string) string {
	if dir == "." {
		return ""
	}
	rel := dir
	if root != "" {
		var ok bool
		rel, ok = strings.CutPrefix(dir, root+"/")
		if !ok {
			return ""
		}
	}
	for pkg := dir; ; pkg = path.Dir(pkg) {
		if _, ok := files[path.Join(pkg, "__init__.py")]; ok {
			return ""
		}
		if pkg == root || pkg == "." {
			return rel
		}
	}
}

func relativeModule(files map[string][]string, dir, mod string, importedName bool) string {
	if file := modulePath(files, dir, mod); file != "" || !importedName {
		return file
	}
	return modulePath(files, dir, parent(mod))
}

func modulePath(files map[string][]string, dir, mod string) string {
	base := path.Join(dir, strings.ReplaceAll(mod, ".", "/"))
	file := path.Join(base, "__init__.py")
	if _, ok := files[file]; ok {
		return file
	}
	file = base + ".py"
	if _, ok := files[file]; mod != "" && ok {
		return file
	}
	return ""
}
