package usecase

import (
	"os"
	"testing"
)

// TestMain points TAMK_HOME at an empty temporary directory for the
// whole package. It used to point at the repository root, which made
// every test pass only because templates and the library catalog were
// read from the checkout; that masked the installed binary failing
// when it was copied somewhere on its own. Templates and the catalog
// are embedded now, and the suite must keep proving it from an empty
// state directory.
func TestMain(m *testing.M) {
	home, err := os.MkdirTemp("", "tamk-usecase-home-*")
	if err != nil {
		panic(err)
	}
	if err := os.Setenv("TAMK_HOME", home); err != nil {
		panic(err)
	}
	code := m.Run()
	_ = os.RemoveAll(home)
	os.Exit(code)
}
