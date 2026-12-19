package cli

import (
	"fmt"
	"os"
	"path/filepath"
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
