// Package store keeps the import and call graph in SQLite: the modules and
// names each file content names, read once, and each snapshot's edges.
package store

import (
	"context"
	"database/sql"
	"strings"

	"deepcode/internal/platform/storage"
)

// Store runs the import graph's SQL.
type Store struct{ DB *sql.DB }

// grammars is the SQL condition that a source file's language is one of
// langs, with its arguments.
func grammars(langs []string) (string, []any) {
	args := make([]any, len(langs))
	for i, l := range langs {
		args[i] = l
	}
	return "f.language IN (" + storage.Placeholders(len(langs)) + ")", args
}

// Snapshot identifies a stale snapshot, its repository, and whether it still
// needs its call graph populated.
type Snapshot struct {
	ID, RepoID int64
	NeedsCalls bool
}

// Stale returns the ready snapshots that have files in langs but no edges.
func (s *Store) Stale(ctx context.Context, langs []string) ([]int64, error) {
	snaps, err := s.StaleSnapshots(ctx, langs)
	if err != nil {
		return nil, err
	}
	ids := make([]int64, len(snaps))
	for i, snap := range snaps {
		ids[i] = snap.ID
	}
	return ids, nil
}

// StaleSnapshots returns the ready snapshots that need linking, with their
// repository ids, oldest first.
func (s *Store) StaleSnapshots(ctx context.Context, langs []string) ([]Snapshot, error) {
	cond, args := grammars(langs)
	cond2 := strings.Replace(cond, "f.language", "f2.language", 1)
	needsCalls := `(EXISTS (SELECT 1 FROM source_files f2 JOIN file_contents c2 ON c2.hash = f2.content_hash
			WHERE f2.snapshot_id = s.id AND ` + cond2 + ` AND c2.imports IS NOT NULL AND c2.calls IS NULL)
			AND NOT EXISTS (SELECT 1 FROM call_edges e2 WHERE e2.snapshot_id = s.id))`
	rows, err := s.DB.QueryContext(ctx, `SELECT s.id, s.repository_id, `+needsCalls+` FROM snapshots s WHERE s.status = 'ready'
		AND EXISTS (SELECT 1 FROM source_files f WHERE f.snapshot_id = s.id AND `+cond+`)
		AND (NOT EXISTS (SELECT 1 FROM file_edges e WHERE e.snapshot_id = s.id) OR `+needsCalls+`) ORDER BY s.id`,
		append(append(append([]any{}, args...), args...), args...)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var snaps []Snapshot
	for rows.Next() {
		var snap Snapshot
		if err := rows.Scan(&snap.ID, &snap.RepoID, &snap.NeedsCalls); err != nil {
			return nil, err
		}
		snaps = append(snaps, snap)
	}
	return snaps, rows.Err()
}

// IsStale reports whether a previously discovered stale snapshot is still
// ready and missing the edges it needed. NeedsCalls is kept from discovery so
// another snapshot populating shared file_contents.calls cannot hide missing
// per-snapshot call_edges.
func (s *Store) IsStale(ctx context.Context, snap Snapshot, langs []string) (bool, error) {
	cond, args := grammars(langs)
	missing := `NOT EXISTS (SELECT 1 FROM file_edges e WHERE e.snapshot_id = s.id)`
	if snap.NeedsCalls {
		missing += ` OR NOT EXISTS (SELECT 1 FROM call_edges e2 WHERE e2.snapshot_id = s.id)`
	}
	var ok bool
	err := s.DB.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM snapshots s WHERE s.id = ? AND s.status = 'ready'
		AND EXISTS (SELECT 1 FROM source_files f WHERE f.snapshot_id = s.id AND `+cond+`)
		AND (`+missing+`))`, append([]any{snap.ID}, args...)...).Scan(&ok)
	return ok, err
}

// Unread passes read the hash, a language and the content of up to limit of
// the contents of the snapshot's hand-written files in langs whose imports
// were never read, those past hash after, in hash order.
func (s *Store) Unread(ctx context.Context, snap int64, langs []string, after string, limit int, read func(hash, lang, content string)) error {
	cond, args := grammars(langs)
	rows, err := s.DB.QueryContext(ctx, `SELECT c.hash, min(f.language), c.content FROM source_files f JOIN file_contents c ON c.hash = f.content_hash
		WHERE f.snapshot_id = ? AND c.imports IS NULL AND c.hash > ? AND NOT f.generated AND `+cond+`
		GROUP BY c.hash ORDER BY c.hash LIMIT ?`, append(append([]any{snap, after}, args...), limit)...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var hash, lang, content string
		if err := rows.Scan(&hash, &lang, &content); err != nil {
			return err
		}
		read(hash, lang, content)
	}
	return rows.Err()
}

// Imports is what a content imports, as a file stores it.
type Imports struct{ Hash, Imports string }

// SetImports stores the imports of a batch of contents in one transaction.
func (s *Store) SetImports(ctx context.Context, batch []Imports) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	for _, r := range batch {
		if _, err := tx.ExecContext(ctx, `UPDATE file_contents SET imports = ? WHERE hash = ?`, r.Imports, r.Hash); err != nil {
			tx.Rollback()
			return err
		}
	}
	return tx.Commit()
}

// configs is the SQL condition that a file is one whose content resolving
// imports and entries reads, at any depth and in any case: go.mod, .NET
// project files, Cargo.toml, package.json, Maven's and Gradle's builds, and
// Python's package settings.
const configs = `(f.language = 'go.mod' OR lower(f.path) GLOB '*.csproj' OR lower(f.path) GLOB '*.vbproj' OR lower(f.path) GLOB '*.fsproj'
	OR lower(f.path) GLOB '*directory.build.props' OR lower(f.path) = 'cargo.toml' OR lower(f.path) GLOB '*/cargo.toml'
	OR lower(f.path) IN ('package.json', 'pom.xml', 'build.gradle', 'build.gradle.kts', 'pyproject.toml', 'setup.cfg', 'setup.py')
	OR lower(f.path) GLOB '*/package.json' OR lower(f.path) GLOB '*/pom.xml' OR lower(f.path) GLOB '*/build.gradle' OR lower(f.path) GLOB '*/build.gradle.kts'
	OR lower(f.path) GLOB '*/pyproject.toml' OR lower(f.path) GLOB '*/setup.cfg' OR lower(f.path) GLOB '*/setup.py')`

// Mains returns the paths of the snapshot's hand-written files declaring a
// function or method named main or Main: where a program starts.
func (s *Store) Mains(ctx context.Context, snap int64) ([]string, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT DISTINCT s.path FROM symbols s
		JOIN source_files f ON f.snapshot_id = s.snapshot_id AND f.path = s.path
		WHERE s.snapshot_id = ? AND s.name IN ('main', 'Main') AND s.kind IN ('function', 'method') AND NOT f.generated ORDER BY s.path`, snap)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanPaths(rows)
}

// Paths returns the paths of the snapshot's hand-written files, in any
// language: what a Markdown file may include.
func (s *Store) Paths(ctx context.Context, snap int64) ([]string, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT path FROM source_files WHERE snapshot_id = ? AND NOT generated ORDER BY path`, snap)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanPaths(rows)
}

// Files passes file the path, language, stored imports and calls of each of
// the snapshot's hand-written files in langs.
func (s *Store) Files(ctx context.Context, snap int64, langs []string, file func(path, lang, imports, references string)) error {
	cond, args := grammars(langs)
	rows, err := s.DB.QueryContext(ctx, `SELECT f.path, f.language, coalesce(c.imports, ''), coalesce(c.calls, '') FROM source_files f
		JOIN file_contents c ON c.hash = f.content_hash WHERE f.snapshot_id = ? AND NOT f.generated AND `+cond, append([]any{snap}, args...)...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var path, lang, imports, references string
		if err := rows.Scan(&path, &lang, &imports, &references); err != nil {
			return err
		}
		file(path, lang, imports, references)
	}
	return rows.Err()
}

// Configs returns the content of the snapshot's files that resolving imports
// reads, by path.
func (s *Store) Configs(ctx context.Context, snap int64) (map[string]string, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT f.path, c.content FROM source_files f JOIN file_contents c ON c.hash = f.content_hash
		WHERE f.snapshot_id = ? AND `+configs, snap)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	contents := map[string]string{}
	for rows.Next() {
		var p, content string
		if err := rows.Scan(&p, &content); err != nil {
			return nil, err
		}
		contents[p] = content
	}
	return contents, rows.Err()
}
