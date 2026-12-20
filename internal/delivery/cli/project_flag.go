package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// The -p/--project flag selects the project folder a command
// operates on, so build/dev/install work from outside the project:
//
//	tamk build -p teste01
//	tamk build --project ../apps/teste02
//
// -p used to be the keystore password shorthand. The password now
// comes from the password prompt, or from the long --password flag
// for scripts. Every error below carries that migration note, and
// none of them echoes the given value: when the value is an old
// password typed out of habit, printing it back would put the
// secret in the terminal scrollback and any captured log.

const projectFlagMigrationNote = "note: -p now selects the project folder (--project); the keystore password is asked at the prompt, or passed with --password"

// resolveProjectDir turns a -p/--project value (folder name,
// relative path or absolute path) into the project directory,
// validated to exist and carry a tamk.config. An empty value means
// the base directory itself, which must be a project folder.
func resolveProjectDir(value, base string) (string, error) {
	if value == "" {
		if _, err := os.Stat(filepath.Join(base, "tamk.config")); err != nil {
			return "", fmt.Errorf("no project found in current directory: run inside a project folder (the one with tamk.config), or point -p/--project at one, e.g. 'tamk build -p MyApp'")
		}
		return base, nil
	}

	path := value
	if path == "~" || strings.HasPrefix(path, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			path = filepath.Join(home, strings.TrimPrefix(path, "~/"))
		}
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(base, path)
	}
	path = filepath.Clean(path)

	info, err := os.Stat(path)
	if err != nil {
		// A bare folder name (no path separators) that does not
		// exist relative to the cwd is looked up in the usual
		// project roots, so 'tamk logs --project notify' works
		// from the home directory when the project lives at
		// ~/projects/kotlin/notify. Paths with separators are
		// taken literally: silently searching for them elsewhere
		// would hide typos in an explicit path.
		if isBareProjectName(value) {
			found := findProjectByName(value)
			switch len(found) {
			case 1:
				return found[0], nil
			case 0:
				return "", fmt.Errorf("project folder given to -p/--project not found (looked relative to %s and in the usual project folders under your home directory, e.g. ~/projects/<group>/<name>; pass the full path if it lives elsewhere, e.g. -p ~/projects/kotlin/MyApp). %s", base, projectFlagMigrationNote)
			default:
				return "", fmt.Errorf("more than one project folder matches the name given to -p/--project; point -p/--project at the full path of the one you mean:\n  %s\n%s", strings.Join(found, "\n  "), projectFlagMigrationNote)
			}
		}
		return "", fmt.Errorf("project folder given to -p/--project not found (looked relative to %s; a folder name, relative path or absolute path all work). %s", base, projectFlagMigrationNote)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("the value given to -p/--project is not a folder: point it at the project folder (the one with tamk.config). %s", projectFlagMigrationNote)
	}
	if _, err := os.Stat(filepath.Join(path, "tamk.config")); err != nil {
		return "", fmt.Errorf("no tamk.config in the folder given to -p/--project: point it at a project folder, or create one with 'tamk create'. %s", projectFlagMigrationNote)
	}
	return path, nil
}

// flagErrorWithMigration adds the -p migration note to flag parse
// errors about the old password shorthand, wherever they surface
// (before the subcommand, or on a command that never took -p).
func flagErrorWithMigration(err error) error {
	if strings.Contains(err.Error(), "shorthand flag: 'p'") {
		return fmt.Errorf("%w\n%s", err, projectFlagMigrationNote)
	}
	return err
}

// isBareProjectName reports whether value is a plain folder name:
// no separators, no home shortcut, not "." or "..".
func isBareProjectName(value string) bool {
	return value != "" && value != "." && value != ".." &&
		!strings.ContainsAny(value, `/\`) && !strings.HasPrefix(value, "~")
}

// findProjectByName looks for a project folder with this exact name
// in the bounded set of roots where projects usually live: the home
// directory itself, one level under the usual grouping folders
// (~/projects/kotlin/<name>, ~/workspace/<name>, ...), and the same
// two shapes under TAMK_PROJECT_DIR when set. It never walks the
// whole home tree: each candidate is one stat, so the lookup stays
// instant even on a phone. Only folders carrying a tamk.config
// count, and duplicates reached through overlapping roots (or a
// symlinked root) collapse to one.
func findProjectByName(name string) []string {
	var roots []string
	if dir := os.Getenv("TAMK_PROJECT_DIR"); dir != "" {
		roots = append(roots, dir)
	}
	home, err := os.UserHomeDir()
	if err == nil && home != "" {
		roots = append(roots, home)
		for _, group := range []string{"projects", "workspace", "dev", "code", "repos", "src"} {
			roots = append(roots, filepath.Join(home, group))
		}
	}

	seen := map[string]bool{}
	var found []string
	consider := func(candidate string) {
		candidate = filepath.Clean(candidate)
		if info, err := os.Stat(candidate); err != nil || !info.IsDir() {
			return
		}
		if _, err := os.Stat(filepath.Join(candidate, "tamk.config")); err != nil {
			return
		}
		key := candidate
		if resolved, err := filepath.EvalSymlinks(candidate); err == nil {
			key = resolved
		}
		if seen[key] {
			return
		}
		seen[key] = true
		found = append(found, candidate)
	}
	for _, root := range roots {
		consider(filepath.Join(root, name))
		entries, err := os.ReadDir(root)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			if entry.IsDir() {
				consider(filepath.Join(root, entry.Name(), name))
			}
		}
	}
	sort.Strings(found)
	return found
}
