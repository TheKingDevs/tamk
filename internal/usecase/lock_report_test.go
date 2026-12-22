package usecase

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/TheKingDevs/tamk/internal/config"
	"github.com/TheKingDevs/tamk/internal/domain/entity"
)

func extLock(deps ...lockedDependency) *projectLock {
	return &projectLock{SchemaVersion: 1, TamkVersion: "test", Dependencies: deps}
}

func extDep(coordinate, file, sha, source string) lockedDependency {
	return lockedDependency{Coordinate: coordinate, File: file, SHA256: sha, Source: source}
}

func readExtLock(t *testing.T, dir string) projectLock {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, LockFileName))
	if err != nil {
		t.Fatal(err)
	}
	var lock projectLock
	if err := json.Unmarshal(data, &lock); err != nil {
		t.Fatal(err)
	}
	return lock
}

func TestLockFirstWriteAndIdempotentRewrite(t *testing.T) {
	dir := t.TempDir()
	lock := extLock(
		extDep("androidx.core:core-ktx:1.13.1", "core-ktx-1.13.1.aar", strings.Repeat("a", 64), "maven"),
		extDep("local.jar", "local.jar", strings.Repeat("b", 64), "installed"),
	)
	if err := verifyAndWriteLock(dir, lock); err != nil {
		t.Fatal(err)
	}
	got := readExtLock(t, dir)
	if got.SchemaVersion != 1 || len(got.Dependencies) != 2 {
		t.Fatalf("lock on disk = %+v", got)
	}
	if got.Dependencies[0].Coordinate != "androidx.core:core-ktx:1.13.1" ||
		got.Dependencies[0].SHA256 != strings.Repeat("a", 64) {
		t.Errorf("first dependency = %+v", got.Dependencies[0])
	}
	// Rewriting the identical lock is fine.
	if err := verifyAndWriteLock(dir, lock); err != nil {
		t.Errorf("identical rewrite refused: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, LockFileName+".tmp")); !os.IsNotExist(err) {
		t.Errorf("temporary lock file left behind")
	}
}

func TestLockRefusesSilentRepin(t *testing.T) {
	dir := t.TempDir()
	original := extLock(extDep("com.google.code.gson:gson:2.11.0", "gson-2.11.0.jar", strings.Repeat("a", 64), "maven"))
	if err := verifyAndWriteLock(dir, original); err != nil {
		t.Fatal(err)
	}
	before := readExtFile(t, filepath.Join(dir, LockFileName))

	changed := extLock(extDep("com.google.code.gson:gson:2.11.0", "gson-2.11.0.jar", strings.Repeat("c", 64), "maven"))
	err := verifyAndWriteLock(dir, changed)
	if err == nil {
		t.Fatalf("changed bytes under the same coordinate were silently re-pinned")
	}
	for _, want := range []string{"com.google.code.gson:gson:2.11.0", "changed bytes under the same coordinate", strings.Repeat("a", 64), strings.Repeat("c", 64), "investigate"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("re-pin error missing %q: %v", want, err)
		}
	}
	if after := readExtFile(t, filepath.Join(dir, LockFileName)); after != before {
		t.Errorf("lockfile changed after a refused re-pin:\n%s", after)
	}
}

func TestLockAllowsNewAndUpgradedCoordinates(t *testing.T) {
	dir := t.TempDir()
	if err := verifyAndWriteLock(dir, extLock(
		extDep("com.google.code.gson:gson:2.11.0", "gson-2.11.0.jar", strings.Repeat("a", 64), "maven"),
	)); err != nil {
		t.Fatal(err)
	}
	// A version upgrade is a new coordinate, and a brand-new
	// dependency joins the lock: both update it.
	upgraded := extLock(
		extDep("com.google.code.gson:gson:2.12.0", "gson-2.12.0.jar", strings.Repeat("c", 64), "maven"),
		extDep("androidx.core:core-ktx:1.13.1", "core-ktx-1.13.1.aar", strings.Repeat("d", 64), "maven"),
	)
	if err := verifyAndWriteLock(dir, upgraded); err != nil {
		t.Fatalf("upgrade refused: %v", err)
	}
	got := readExtLock(t, dir)
	if len(got.Dependencies) != 2 {
		t.Errorf("lock after upgrade = %+v", got.Dependencies)
	}
}

func TestLockInvalidExistingJSON(t *testing.T) {
	dir := t.TempDir()
	writeExtFile(t, dir, LockFileName, "{not json")
	err := verifyAndWriteLock(dir, extLock())
	if err == nil || !strings.Contains(err.Error(), "not valid JSON") {
		t.Errorf("invalid existing lock error = %v", err)
	}
	if got := readExtFile(t, filepath.Join(dir, LockFileName)); got != "{not json" {
		t.Errorf("invalid lock was overwritten: %q", got)
	}
}

func TestLockBuildFromEnvironment(t *testing.T) {
	cfg := &config.Config{TAMKHome: t.TempDir()}
	artifact := resolvedArtifact{
		Coordinate: mavenCoordinate{Group: "androidx.core", Artifact: "core-ktx", Version: "1.13.1"},
		File:       "core-ktx-1.13.1.aar",
		URL:        "https://dl.google.com/android/repository/core-ktx-1.13.1.aar",
	}
	cachedPath := artifactCachePath(cfg, artifact)
	writeExtFile(t, filepath.Dir(cachedPath), filepath.Base(cachedPath), "aar-bytes")
	installedPath := writeExtFile(t, t.TempDir(), "local.jar", "jar-bytes")

	env := &buildEnvironment{
		artifacts: []resolvedArtifact{artifact},
		// The cached artifact also appears in allFiles; it must be
		// locked once, as maven, not again as installed.
		allFiles: []string{cachedPath, installedPath},
	}
	lock, err := buildProjectLock(cfg, env)
	if err != nil {
		t.Fatal(err)
	}
	if lock.SchemaVersion != 1 || lock.TamkVersion == "" {
		t.Errorf("lock identity = %+v", lock)
	}
	if len(lock.Tools) == 0 {
		t.Errorf("lock pins no tool downloads")
	}
	if len(lock.Dependencies) != 2 {
		t.Fatalf("dependencies = %+v, want maven + installed without duplicates", lock.Dependencies)
	}
	byCoordinate := map[string]lockedDependency{}
	for _, dependency := range lock.Dependencies {
		byCoordinate[dependency.Coordinate] = dependency
	}
	mavenDep, ok := byCoordinate["androidx.core:core-ktx:1.13.1"]
	if !ok || mavenDep.Source != "maven" || mavenDep.URL != artifact.URL {
		t.Errorf("maven dependency = %+v", mavenDep)
	}
	aarSum := sha256.Sum256([]byte("aar-bytes"))
	if mavenDep.SHA256 != hex.EncodeToString(aarSum[:]) {
		t.Errorf("maven sha = %s, want %s", mavenDep.SHA256, hex.EncodeToString(aarSum[:]))
	}
	installedDep, ok := byCoordinate["local.jar"]
	if !ok || installedDep.Source != "installed" {
		t.Errorf("installed dependency = %+v", installedDep)
	}
	// Dependencies are sorted by coordinate for a stable lockfile.
	if lock.Dependencies[0].Coordinate > lock.Dependencies[1].Coordinate {
		t.Errorf("dependencies not sorted: %+v", lock.Dependencies)
	}
}

func TestLockBuildRefusesChecksumMismatch(t *testing.T) {
	cfg := &config.Config{TAMKHome: t.TempDir()}
	artifact := resolvedArtifact{
		Coordinate: mavenCoordinate{Group: "com.google.code.gson", Artifact: "gson", Version: "2.11.0"},
		File:       "gson-2.11.0.jar",
		SHA256:     strings.Repeat("0", 64),
	}
	cachedPath := artifactCachePath(cfg, artifact)
	writeExtFile(t, filepath.Dir(cachedPath), filepath.Base(cachedPath), "tampered-bytes")
	env := &buildEnvironment{artifacts: []resolvedArtifact{artifact}}
	if _, err := buildProjectLock(cfg, env); err == nil || !strings.Contains(err.Error(), "does not match its published checksum") {
		t.Errorf("checksum mismatch error = %v", err)
	}

	missing := &buildEnvironment{allFiles: []string{filepath.Join(t.TempDir(), "missing.jar")}}
	if _, err := buildProjectLock(cfg, missing); err == nil {
		t.Errorf("lock built over a missing dependency file")
	}
}

func TestLockBuildReportDelta(t *testing.T) {
	dir := t.TempDir()
	project := &entity.Project{Name: "MyApp", Version: "1.2.3", VersionCode: 7, PackageName: "com.acme.myapp"}
	uc := &BuildProjectUseCase{cfg: &config.Config{TAMKHome: t.TempDir()}}
	env := &buildEnvironment{}
	input := BuildInput{
		ProjectPath: dir,
		resolved: entity.ResolvedBuildProfile{
			Name: "staging", PackageSuffix: ".staging", VersionNameSuffix: "-staging",
		},
		startedAt: time.Now().Add(-1500 * time.Millisecond),
	}

	apkPath := writeExtFile(t, dir, "MyApp-staging.apk", strings.Repeat("x", 1000))
	result := &entity.BuildResult{APKPath: apkPath}
	uc.writeBuildArtifacts(project, input, env, result)

	if result.Profile != "staging" || result.ApplicationID != "com.acme.myapp.staging" {
		t.Errorf("result identity = %+v", result)
	}
	if result.ReportPath != filepath.Join(dir, ".tamk", "build-report.json") {
		t.Errorf("report path = %q", result.ReportPath)
	}
	if _, err := os.Stat(filepath.Join(dir, LockFileName)); err != nil {
		t.Errorf("lockfile not written beside the report: %v", err)
	}
	first := readBuildReport(dir)
	if first == nil {
		t.Fatal("build report not readable after write")
	}
	if first.Project != "MyApp" || first.Profile != "staging" ||
		first.ApplicationID != "com.acme.myapp.staging" || first.VersionName != "1.2.3-staging" ||
		first.VersionCode != 7 || first.LockFile != LockFileName {
		t.Errorf("first report = %+v", first)
	}
	if len(first.Artifacts) != 1 || first.Artifacts[0].Size != 1000 || first.Artifacts[0].SizeDelta != 0 {
		t.Errorf("first artifacts = %+v, want size 1000 delta 0", first.Artifacts)
	}
	apkSum := sha256.Sum256([]byte(strings.Repeat("x", 1000)))
	if first.Artifacts[0].SHA256 != hex.EncodeToString(apkSum[:]) {
		t.Errorf("artifact sha = %s", first.Artifacts[0].SHA256)
	}
	if first.DurationMS < 1000 {
		t.Errorf("duration = %dms, want the real measured duration", first.DurationMS)
	}

	// A second build 250 bytes larger reports the delta.
	if err := os.WriteFile(apkPath, []byte(strings.Repeat("y", 1250)), 0o644); err != nil {
		t.Fatal(err)
	}
	secondResult := &entity.BuildResult{APKPath: apkPath}
	uc.writeBuildArtifacts(project, input, env, secondResult)
	second := readBuildReport(dir)
	if second == nil || len(second.Artifacts) != 1 {
		t.Fatalf("second report = %+v", second)
	}
	if second.Artifacts[0].Size != 1250 || second.Artifacts[0].SizeDelta != 250 {
		t.Errorf("second artifact = %+v, want size 1250 delta +250", second.Artifacts[0])
	}
}

func TestLockReportSurvivesLockRefusal(t *testing.T) {
	dir := t.TempDir()
	// Pre-pin an installed dependency; the build then presents the
	// same file name with different bytes. The lock must refuse the
	// re-pin, but the build report is still written.
	if err := verifyAndWriteLock(dir, extLock(
		extDep("local.jar", "local.jar", strings.Repeat("a", 64), "installed"),
	)); err != nil {
		t.Fatal(err)
	}
	lockBefore := readExtFile(t, filepath.Join(dir, LockFileName))
	installedPath := writeExtFile(t, t.TempDir(), "local.jar", "different-bytes")

	project := &entity.Project{Name: "MyApp", Version: "1.0.0", VersionCode: 1, PackageName: "com.acme.myapp"}
	uc := &BuildProjectUseCase{cfg: &config.Config{TAMKHome: t.TempDir()}}
	input := BuildInput{
		ProjectPath: dir,
		resolved:    entity.ResolvedBuildProfile{Name: "production"},
		startedAt:   time.Now(),
	}
	apkPath := writeExtFile(t, dir, "MyApp.apk", "apk")
	result := &entity.BuildResult{APKPath: apkPath}
	uc.writeBuildArtifacts(project, input, &buildEnvironment{allFiles: []string{installedPath}}, result)

	if after := readExtFile(t, filepath.Join(dir, LockFileName)); after != lockBefore {
		t.Errorf("lock re-pinned despite changed bytes:\n%s", after)
	}
	if result.ReportPath == "" || readBuildReport(dir) == nil {
		t.Errorf("build report missing after lock refusal")
	}
}

func TestLockReadBuildReportMissingOrCorrupt(t *testing.T) {
	dir := t.TempDir()
	if report := readBuildReport(dir); report != nil {
		t.Errorf("missing report read as %+v", report)
	}
	writeExtFile(t, dir, ".tamk/build-report.json", "{broken")
	if report := readBuildReport(dir); report != nil {
		t.Errorf("corrupt report read as %+v", report)
	}
}
