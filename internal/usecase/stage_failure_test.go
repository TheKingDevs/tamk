package usecase

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/TheKingDevs/tamk/internal/domain/entity"
)

// A tool that cannot even start produces no output; the stage
// cause must then be the exec error itself, never the empty
// string that once left "build failed while compiling code: "
// with nothing after the colon. Proven with a real script naming
// an interpreter that does not exist, across more than one stage.
func TestStageCauseNeverEmpty(t *testing.T) {
	dir := t.TempDir()
	script := filepath.Join(dir, "kotlinc")
	if err := os.WriteFile(script, []byte("#!/nonexistent/env bash\necho never\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(script, "-version").CombinedOutput()
	if err == nil {
		t.Fatal("script with a nonexistent interpreter ran")
	}
	if len(out) != 0 {
		t.Fatalf("output = %q, want the empty output this failure mode produces", out)
	}
	for _, phase := range []entity.BuildPhase{
		entity.BuildPhaseKotlinCompile,
		entity.BuildPhaseZipalign,
		entity.BuildPhaseAAPT2Link,
		entity.BuildPhaseApkSign,
		entity.BuildPhaseR8,
		entity.BuildPhaseD8,
		entity.BuildPhaseAABBuild,
	} {
		result := stageFailure(phase, out, err)
		// The cause is the exec error itself on every platform;
		// only its wording differs (Windows reports the
		// extensionless script as not found in %PATH%).
		if result.Success || !strings.Contains(result.ErrorMsg, err.Error()) {
			t.Errorf("stageFailure(%s) = %q, want the exec cause named", phase, result.ErrorMsg)
		}
		if runtime.GOOS != "windows" && !strings.Contains(result.ErrorMsg, "no such file") {
			t.Errorf("stageFailure(%s) = %q, want the missing-interpreter cause named", phase, result.ErrorMsg)
		}
		if strings.HasSuffix(strings.TrimSpace(result.ErrorMsg), ":") {
			t.Errorf("stageFailure(%s) ends in an empty cause: %q", phase, result.ErrorMsg)
		}
	}

	// Output, when the tool said something, stays the cause.
	if got := stageCause([]byte("  error: bad resource\n"), errors.New("exit status 1")); got != "error: bad resource" {
		t.Errorf("stageCause with output = %q, want the trimmed output", got)
	}
	// Neither output nor error still yields an actionable cause.
	if got := stageCause(nil, nil); !strings.Contains(got, "tamk setup") {
		t.Errorf("stageCause(nil, nil) = %q, want guidance", got)
	}
}
