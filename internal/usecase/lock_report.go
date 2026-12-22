package usecase

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"time"

	"github.com/TheKingDevs/tamk/internal/config"
	"github.com/TheKingDevs/tamk/internal/domain/entity"
	"github.com/TheKingDevs/tamk/internal/tools"
	"github.com/TheKingDevs/tamk/pkg/logger"
)

// LockFileName is the per-project reproducibility lockfile. It pins
// the tool archives and every resolved dependency by SHA-256, so a
// later build on another machine either uses byte-identical inputs
// or says exactly which input changed.
const LockFileName = "tamk.lock.json"

type lockedDependency struct {
	Coordinate string `json:"coordinate"`
	File       string `json:"file"`
	URL        string `json:"url,omitempty"`
	SHA256     string `json:"sha256"`
	Source     string `json:"source"` // maven or installed
}

type projectLock struct {
	SchemaVersion int                     `json:"schemaVersion"`
	TamkVersion   string                  `json:"tamkVersion"`
	Tools         []tools.ToolDownloadPin `json:"tools"`
	Dependencies  []lockedDependency      `json:"dependencies"`
}

type buildReportArtifact struct {
	Path      string `json:"path"`
	Size      int64  `json:"size"`
	SizeDelta int64  `json:"sizeDelta"`
	SHA256    string `json:"sha256"`
}

type buildReport struct {
	SchemaVersion int                   `json:"schemaVersion"`
	Project       string                `json:"project"`
	Profile       string                `json:"profile"`
	ApplicationID string                `json:"applicationId"`
	VersionName   string                `json:"versionName"`
	VersionCode   int                   `json:"versionCode"`
	CacheHit      bool                  `json:"cacheHit"`
	DurationMS    int64                 `json:"durationMs"`
	StartedAt     string                `json:"startedAt"`
	Artifacts     []buildReportArtifact `json:"artifacts"`
	LockFile      string                `json:"lockFile"`
}

// writeBuildArtifacts writes tamk.lock.json and
// .tamk/build-report.json after a successful build (cache hits
// included, with cacheHit=true and the real measured duration).
// Failures here never fail a build that already produced its
// artifact; they are named as warnings instead.
func (uc *BuildProjectUseCase) writeBuildArtifacts(project *entity.Project, input BuildInput, env *buildEnvironment, result *entity.BuildResult) {
	lock, err := buildProjectLock(uc.cfg, env)
	if err != nil {
		logger.Warn("The lockfile could not be written: " + err.Error())
	} else if err := verifyAndWriteLock(input.ProjectPath, lock); err != nil {
		logger.Warn("The lockfile was not updated: " + err.Error())
	}
	report := buildReport{
		SchemaVersion: 1,
		Project:       project.Name,
		Profile:       input.resolved.Name,
		ApplicationID: input.applicationPackage(project),
		VersionName:   input.versionName(project),
		VersionCode:   project.VersionCode,
		CacheHit:      input.cacheHit,
		DurationMS:    time.Since(input.startedAt).Milliseconds(),
		StartedAt:     input.startedAt.UTC().Format(time.RFC3339),
		LockFile:      LockFileName,
	}
	previous := readBuildReport(input.ProjectPath)
	previousSizes := map[string]int64{}
	if previous != nil {
		for _, artifact := range previous.Artifacts {
			previousSizes[filepath.Base(artifact.Path)] = artifact.Size
		}
	}
	for _, path := range []string{result.APKPath, result.AABPath} {
		if path == "" {
			continue
		}
		info, err := os.Stat(path)
		if err != nil {
			continue
		}
		sum, _ := fileSHA256(path)
		artifact := buildReportArtifact{
			Path:   filepath.Base(path),
			Size:   info.Size(),
			SHA256: sum,
		}
		if old, ok := previousSizes[artifact.Path]; ok {
			artifact.SizeDelta = artifact.Size - old
		}
		report.Artifacts = append(report.Artifacts, artifact)
	}
	result.Profile = report.Profile
	result.ApplicationID = report.ApplicationID
	result.CacheHit = report.CacheHit
	result.DurationMS = report.DurationMS
	reportPath := filepath.Join(input.ProjectPath, ".tamk", "build-report.json")
	if err := writeJSONAtomic(reportPath, report); err != nil {
		logger.Warn("The build report could not be written: " + err.Error())
		return
	}
	result.ReportPath = reportPath
}

func buildProjectLock(cfg *config.Config, env *buildEnvironment) (*projectLock, error) {
	lock := &projectLock{
		SchemaVersion: 1,
		TamkVersion:   config.DisplayVersion(),
		Tools:         tools.DownloadPins(runtime.GOOS),
	}
	seen := map[string]bool{}
	for _, artifact := range env.artifacts {
		path := artifactCachePath(cfg, artifact)
		sum, err := fileSHA256(path)
		if err != nil {
			return nil, err
		}
		if artifact.SHA256 != "" && artifact.SHA256 != sum {
			return nil, fmt.Errorf("cached %s does not match its published checksum; delete the cache or run 'tamk setup'", artifact.Coordinate.String())
		}
		lock.Dependencies = append(lock.Dependencies, lockedDependency{
			Coordinate: artifact.Coordinate.String(),
			File:       artifact.File,
			URL:        artifact.URL,
			SHA256:     sum,
			Source:     "maven",
		})
		seen[path] = true
	}
	for _, path := range env.allFiles {
		if seen[path] {
			continue
		}
		sum, err := fileSHA256(path)
		if err != nil {
			return nil, err
		}
		lock.Dependencies = append(lock.Dependencies, lockedDependency{
			Coordinate: filepath.Base(path),
			File:       filepath.Base(path),
			SHA256:     sum,
			Source:     "installed",
		})
	}
	sort.Slice(lock.Dependencies, func(i, j int) bool {
		if lock.Dependencies[i].Coordinate == lock.Dependencies[j].Coordinate {
			return lock.Dependencies[i].File < lock.Dependencies[j].File
		}
		return lock.Dependencies[i].Coordinate < lock.Dependencies[j].Coordinate
	})
	return lock, nil
}

// verifyAndWriteLock refuses to silently re-pin a dependency whose
// bytes changed under the same coordinate: that is exactly the
// supply-chain change a lockfile exists to catch. New coordinates
// and a tamk upgrade update the lock.
func verifyAndWriteLock(projectPath string, lock *projectLock) error {
	path := filepath.Join(projectPath, LockFileName)
	if data, err := os.ReadFile(path); err == nil {
		var existing projectLock
		if err := json.Unmarshal(data, &existing); err != nil {
			return fmt.Errorf("%s is not valid JSON; fix it or delete it to regenerate", LockFileName)
		}
		known := map[string]string{}
		for _, dependency := range existing.Dependencies {
			known[dependency.Source+"\x00"+dependency.Coordinate+"\x00"+dependency.File] = dependency.SHA256
		}
		for _, dependency := range lock.Dependencies {
			key := dependency.Source + "\x00" + dependency.Coordinate + "\x00" + dependency.File
			if old, ok := known[key]; ok && old != dependency.SHA256 {
				return fmt.Errorf("%s changed bytes under the same coordinate (locked sha256 %s, now %s); investigate before deleting %s to re-pin", dependency.Coordinate, old, dependency.SHA256, LockFileName)
			}
		}
	}
	return writeJSONAtomic(path, lock)
}

func readBuildReport(projectPath string) *buildReport {
	data, err := os.ReadFile(filepath.Join(projectPath, ".tamk", "build-report.json"))
	if err != nil {
		return nil
	}
	var report buildReport
	if json.Unmarshal(data, &report) != nil {
		return nil
	}
	return &report
}

func writeJSONAtomic(path string, value interface{}) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// LockProject resolves the project's dependencies and writes the
// lockfile without building, for CI jobs that want the lock checked
// in before the first build.
func (uc *BuildProjectUseCase) LockProject(ctx context.Context, projectPath string) (string, error) {
	project, err := uc.projRepo.Load(ctx, projectPath)
	if err != nil {
		return "", fmt.Errorf("failed to load project: %w", err)
	}
	env, err := uc.prepareBuildEnvironment(ctx, project, projectPath)
	if err != nil {
		return "", err
	}
	lock, err := buildProjectLock(uc.cfg, env)
	if err != nil {
		return "", err
	}
	if err := verifyAndWriteLock(projectPath, lock); err != nil {
		return "", err
	}
	return filepath.Join(projectPath, LockFileName), nil
}

// verifyExistingLock is the --locked / lock --check gate: the
// checked-in lock must exist and name exactly the dependencies the
// build resolved, byte for byte. Tool pins are platform-specific
// and are not compared across machines; dependency bytes are.
func verifyExistingLock(projectPath string, lock *projectLock) error {
	path := filepath.Join(projectPath, LockFileName)
	data, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("no %s in the project; run 'tamk lock' and commit it before building with --locked", LockFileName)
	}
	var existing projectLock
	if err := json.Unmarshal(data, &existing); err != nil {
		return fmt.Errorf("%s is not valid JSON; fix it or delete it and run 'tamk lock'", LockFileName)
	}
	if existing.SchemaVersion != lock.SchemaVersion {
		return fmt.Errorf("%s schema %d is not supported by this tamk (schema %d); run 'tamk lock' to regenerate", LockFileName, existing.SchemaVersion, lock.SchemaVersion)
	}
	key := func(d lockedDependency) string {
		return d.Source + "\x00" + d.Coordinate + "\x00" + d.File
	}
	locked := map[string]string{}
	for _, dependency := range existing.Dependencies {
		if len(dependency.SHA256) != 64 {
			return fmt.Errorf("%s entry %s has no valid sha256; run 'tamk lock' to regenerate", LockFileName, dependency.Coordinate)
		}
		locked[key(dependency)] = dependency.SHA256
	}
	resolved := map[string]string{}
	for _, dependency := range lock.Dependencies {
		resolved[key(dependency)] = dependency.SHA256
	}
	var problems []string
	for k, sum := range resolved {
		old, ok := locked[k]
		if !ok {
			problems = append(problems, "new dependency not in the lock: "+lockNameForKey(lock, k))
		} else if old != sum {
			problems = append(problems, fmt.Sprintf("%s changed bytes under the same coordinate (locked sha256 %s, now %s)", lockNameForKey(lock, k), old, sum))
		}
	}
	for k := range locked {
		if _, ok := resolved[k]; !ok {
			problems = append(problems, "locked dependency no longer resolved: "+lockNameForKey(&existing, k))
		}
	}
	if len(problems) > 0 {
		sort.Strings(problems)
		return fmt.Errorf("dependencies do not match %s:\n  - %s\nInvestigate, then run 'tamk lock' to update it deliberately", LockFileName, joinLines(problems))
	}
	return nil
}

func lockNameForKey(lock *projectLock, key string) string {
	for _, dependency := range lock.Dependencies {
		if dependency.Source+"\x00"+dependency.Coordinate+"\x00"+dependency.File == key {
			return dependency.Coordinate
		}
	}
	return key
}

func joinLines(lines []string) string {
	out := ""
	for i, line := range lines {
		if i > 0 {
			out += "\n  - "
		}
		out += line
	}
	return out
}

// CheckLock resolves the project's dependencies and verifies them
// against the checked-in lockfile without writing anything.
func (uc *BuildProjectUseCase) CheckLock(ctx context.Context, projectPath string) error {
	project, err := uc.projRepo.Load(ctx, projectPath)
	if err != nil {
		return fmt.Errorf("failed to load project: %w", err)
	}
	env, err := uc.prepareBuildEnvironment(ctx, project, projectPath)
	if err != nil {
		return err
	}
	lock, err := buildProjectLock(uc.cfg, env)
	if err != nil {
		return err
	}
	return verifyExistingLock(projectPath, lock)
}
