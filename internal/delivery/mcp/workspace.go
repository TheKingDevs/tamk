package mcp

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/TheKingDevs/tamk/internal/domain/entity"
	repoFS "github.com/TheKingDevs/tamk/internal/repository/filesystem"
)

// workspace is the one directory tree MCP tools may touch. The
// root is resolved through symlinks at server start; every path a
// tool receives is resolved the same way and must stay inside.
// This is the boundary that makes the server safe to hand to a
// model: a prompt-injected path cannot read or write outside the
// tree the user pointed the server at.
type workspace struct {
	root string // absolute, symlink-resolved
}

func newWorkspace(root string) (*workspace, error) {
	if strings.TrimSpace(root) == "" {
		cwd, err := os.Getwd()
		if err != nil {
			return nil, fmt.Errorf("workspace: cannot determine the current directory: %w", err)
		}
		root = cwd
	}
	abs, err := filepath.Abs(root)
	if err != nil {
		return nil, fmt.Errorf("workspace %q: %w", root, err)
	}
	resolved, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return nil, fmt.Errorf("workspace %q does not exist; create it or point --workspace at an existing directory", root)
	}
	info, err := os.Stat(resolved)
	if err != nil || !info.IsDir() {
		return nil, fmt.Errorf("workspace %q is not a directory", root)
	}
	return &workspace{root: resolved}, nil
}

// resolve maps a tool-supplied path to an absolute path inside
// the workspace. Relative paths start at the root; absolute paths
// must already be inside. The existing ancestor chain is resolved
// through symlinks, so a symlink inside the workspace pointing
// out is refused even when the final component does not exist yet
// (create/export destinations). The returned path is the resolved
// form tools should operate on.
func (w *workspace) resolve(path string) (string, error) {
	if strings.TrimSpace(path) == "" {
		return w.root, nil
	}
	candidate := path
	if !filepath.IsAbs(candidate) {
		candidate = filepath.Join(w.root, candidate)
	}
	candidate = filepath.Clean(candidate)

	// Resolve the longest existing prefix through symlinks, then
	// re-attach the not-yet-existing tail.
	existing := candidate
	var tail []string
	for {
		if _, err := os.Lstat(existing); err == nil {
			break
		}
		parent := filepath.Dir(existing)
		if parent == existing {
			break
		}
		tail = append([]string{filepath.Base(existing)}, tail...)
		existing = parent
	}
	resolved, err := filepath.EvalSymlinks(existing)
	if err != nil {
		return "", fmt.Errorf("path %q cannot be resolved inside the workspace", path)
	}
	for _, part := range tail {
		resolved = filepath.Join(resolved, part)
	}
	if !w.contains(resolved) {
		return "", fmt.Errorf("path %q escapes the workspace root; MCP tools only operate inside %s", path, w.root)
	}
	return resolved, nil
}

func (w *workspace) contains(path string) bool {
	if path == w.root {
		return true
	}
	return strings.HasPrefix(path, w.root+string(os.PathSeparator))
}

// rel renders an absolute in-workspace path the way results
// report it: relative to the root, "." for the root itself, with
// forward slashes so results read the same on Windows.
func (w *workspace) rel(path string) string {
	rel, err := filepath.Rel(w.root, path)
	if err != nil {
		return filepath.ToSlash(path)
	}
	return filepath.ToSlash(rel)
}

// resolveProject resolves a project argument (default: the
// workspace root itself, for a server started inside a project)
// and verifies it is a tamk project before any tool acts on it.
func (s *Server) resolveProject(arg string) (string, *entity.Project, error) {
	path, err := s.workspace.resolve(arg)
	if err != nil {
		return "", nil, err
	}
	repo := repoFS.NewProjectRepository()
	project, err := repo.Load(context.Background(), path)
	if err != nil {
		return "", nil, fmt.Errorf("%s is not a tamk project (no readable tamk.config); use list_apps to find projects in the workspace", s.workspace.rel(path))
	}
	return path, project, nil
}

// appInfo is one project found by list_apps.
type appInfo struct {
	Path        string `json:"path"`
	Name        string `json:"name"`
	Template    string `json:"template,omitempty"`
	Type        string `json:"type"`
	Framework   string `json:"framework,omitempty"`
	Language    string `json:"language,omitempty"`
	Version     string `json:"version"`
	PackageName string `json:"packageName,omitempty"`
}

// listApps scans the workspace for tamk projects: directories
// holding a readable tamk.config. Depth and count are capped,
// symlinks are never followed, and build/dependency trees are
// skipped so a large workspace stays a fast, bounded answer.
func (s *Server) listApps(maxDepth, limit int) ([]appInfo, bool, error) {
	if maxDepth <= 0 {
		maxDepth = 4
	}
	if maxDepth > 8 {
		maxDepth = 8
	}
	if limit <= 0 {
		limit = 100
	}
	if limit > 500 {
		limit = 500
	}
	repo := repoFS.NewProjectRepository()
	apps := []appInfo{}
	truncated := false
	rootDepth := strings.Count(s.workspace.root, string(os.PathSeparator))
	err := filepath.WalkDir(s.workspace.root, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			if entry != nil && entry.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if !entry.IsDir() {
			return nil
		}
		if entry.Type()&os.ModeSymlink != 0 && path != s.workspace.root {
			return filepath.SkipDir
		}
		depth := strings.Count(path, string(os.PathSeparator)) - rootDepth
		if depth > maxDepth {
			return filepath.SkipDir
		}
		name := entry.Name()
		if path != s.workspace.root && (strings.HasPrefix(name, ".") || name == "node_modules" || name == "build") {
			return filepath.SkipDir
		}
		if _, err := os.Stat(filepath.Join(path, "tamk.config")); err == nil {
			if project, err := repo.Load(context.Background(), path); err == nil {
				if len(apps) >= limit {
					truncated = true
					return filepath.SkipAll
				}
				apps = append(apps, appInfo{
					Path:        s.workspace.rel(path),
					Name:        project.Name,
					Template:    project.Template,
					Type:        string(project.Type),
					Framework:   string(project.UIFramework),
					Language:    string(project.Language),
					Version:     project.Version,
					PackageName: project.PackageName,
				})
				// A project tree holds sources, not nested
				// projects; do not descend into it.
				return filepath.SkipDir
			}
		}
		return nil
	})
	if err != nil {
		return nil, false, err
	}
	sort.Slice(apps, func(i, j int) bool { return apps[i].Path < apps[j].Path })
	return apps, truncated, nil
}
