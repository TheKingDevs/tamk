package usecase

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/TheKingDevs/tamk/pkg/download"
)

// Maven resolution for Android libraries.
//
// tamk does not embed a full build system, so this resolver implements
// the subset of Maven/Gradle semantics AndroidX libraries actually use:
//
//   - Gradle module metadata (.module) is preferred: the java-runtime
//     variant for Android (libraryelements aar/jar, jvm.environment
//     android or absent, kotlin platform androidJvm or absent) is
//     selected, and "available-at" redirects (Kotlin multiplatform
//     roots such as androidx.compose.ui:ui -> ui-android) are followed.
//   - POMs are the fallback (kotlinx, annotations, jspecify, ...):
//     compile/runtime scope, non-optional dependencies, properties,
//     dependencyManagement versions and parent POM inheritance.
//   - Version conflicts resolve to the highest version, like Gradle.
//   - Exclusions declared on a dependency edge prune that subtree.
//   - Repositories are Google Maven (dl.google.com) and Maven Central
//     (repo1.maven.org), always HTTPS through the hardened download
//     path. The repository that serves a coordinate is recorded so the
//     artifact itself is fetched from the same origin.
//
// Version ranges and dependency constraints are intentionally not
// supported: tamk pins its root coordinates (see compose.go) and the
// transitive graph is resolved deterministically from them. A range in
// metadata fails loudly instead of silently picking something.

const (
	googleMavenBase  = "https://dl.google.com/dl/android/maven2/"
	centralMavenBase = "https://repo1.maven.org/maven2/"
)

type mavenCoordinate struct {
	Group    string `json:"group"`
	Artifact string `json:"artifact"`
	Version  string `json:"version"`
}

func (c mavenCoordinate) key() string { return c.Group + ":" + c.Artifact }

func (c mavenCoordinate) String() string {
	return c.Group + ":" + c.Artifact + ":" + c.Version
}

var mavenSegmentPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+-]*$`)

func validateCoordinate(c mavenCoordinate) error {
	for _, seg := range []string{c.Group, c.Artifact, c.Version} {
		if !mavenSegmentPattern.MatchString(seg) || strings.Contains(seg, "..") {
			return fmt.Errorf("invalid maven coordinate %q", c.String())
		}
	}
	return nil
}

// resolvedArtifact is one node of the resolved graph: the coordinate to
// download, the file name the repository serves it as, and the BFS depth
// from the roots (roots are depth 0; shallower libraries win resource
// conflicts at link time).
type resolvedArtifact struct {
	Coordinate mavenCoordinate `json:"coordinate"`
	File       string          `json:"file"`
	URL        string          `json:"url"`
	// SHA256 from Gradle module metadata when published; downloads are
	// verified against it.
	SHA256 string `json:"sha256,omitempty"`
	Depth  int    `json:"depth"`
}

func (a resolvedArtifact) isAAR() bool { return strings.HasSuffix(a.File, ".aar") }

type mavenFetcher func(ctx context.Context, url string) ([]byte, error)

func defaultMavenFetch(ctx context.Context, url string) ([]byte, error) {
	return download.Fetch(ctx, url, 16<<20)
}

type mavenResolver struct {
	fetch mavenFetcher
	// metaCache holds prefetched metadata (fetched in parallel batches;
	// applied in queue order so selection semantics stay deterministic).
	metaCache map[string]metaResult
	// skip drops coordinates entirely (the Kotlin standard library is
	// provided by the compiler distribution, so downloading another
	// copy would only duplicate classes in the DEX).
	skip func(mavenCoordinate) bool
}

func newMavenResolver() *mavenResolver {
	return &mavenResolver{fetch: defaultMavenFetch, metaCache: map[string]metaResult{}}
}

type metaResult struct {
	meta *artifactMetadata
	err  error
}

// prefetch fetches metadata for the next batch of queued coordinates in
// parallel. Errors are cached and only surfaced if the coordinate is
// still needed when its turn comes.
func (r *mavenResolver) prefetch(ctx context.Context, queue []resolveRequest) {
	seen := map[string]bool{}
	var batch []mavenCoordinate
	for _, req := range queue {
		if len(batch) >= 32 {
			break
		}
		key := req.coord.String()
		if seen[key] {
			continue
		}
		seen[key] = true
		if _, cached := r.metaCache[key]; !cached {
			batch = append(batch, req.coord)
		}
	}
	if len(batch) <= 1 {
		return
	}
	results := make([]metaResult, len(batch))
	var wg sync.WaitGroup
	for i, coord := range batch {
		wg.Add(1)
		go func(i int, coord mavenCoordinate) {
			defer wg.Done()
			meta, err := r.fetchMetadata(ctx, coord)
			results[i] = metaResult{meta: meta, err: err}
		}(i, coord)
	}
	wg.Wait()
	for i, coord := range batch {
		r.metaCache[coord.String()] = results[i]
	}
}

// repositoriesFor orders the repositories for a group: AndroidX and
// Google artifacts live on Google Maven, everything else on Central.
// The other repository is still tried on a 404.
func repositoriesFor(group string) []string {
	if strings.HasPrefix(group, "androidx.") || strings.HasPrefix(group, "com.google.android") ||
		strings.HasPrefix(group, "com.android.") || group == "com.google.guava" {
		return []string{googleMavenBase, centralMavenBase}
	}
	return []string{centralMavenBase, googleMavenBase}
}

func mavenPath(c mavenCoordinate, ext string) string {
	return strings.ReplaceAll(c.Group, ".", "/") + "/" + c.Artifact + "/" + c.Version +
		"/" + c.Artifact + "-" + c.Version + "." + ext
}

type resolveRequest struct {
	coord    mavenCoordinate
	depth    int
	excludes map[string]bool
}

// resolve walks the transitive graph of roots and returns the selected
// artifacts sorted by depth, then coordinate, so downstream steps
// (resource overlay order, cache fingerprints) are deterministic.
func (r *mavenResolver) resolve(ctx context.Context, roots []mavenCoordinate) ([]resolvedArtifact, error) {
	selected := map[string]*resolvedArtifact{}
	// aliases records multiplatform redirects: requested key -> the
	// version that was redirected and the target key. Without it, an
	// older transitive request for the root coordinate (ui:1.0.1 after
	// ui:1.13.1 redirected to ui-android) would re-enter the graph and
	// duplicate classes.
	type alias struct {
		version string
		target  string
	}
	aliases := map[string]alias{}
	// edges records dependency keys followed for the selected version
	// of each artifact, so artifacts only reachable through a
	// superseded version can be pruned at the end.
	edges := map[string]map[string]bool{}
	// floors are version minimums from dependency constraints.
	floors := map[string]string{}

	queue := make([]resolveRequest, 0, len(roots))
	for _, root := range roots {
		queue = append(queue, resolveRequest{coord: root, depth: 0})
	}

	// Bound the walk so hostile or broken metadata cannot loop forever.
	for steps := 0; len(queue) > 0; steps++ {
		if steps > 4000 {
			return nil, fmt.Errorf("maven resolution exceeded 4000 steps (graph too large or cyclic metadata)")
		}
		req := queue[0]
		queue = queue[1:]
		coord := req.coord
		if floor, ok := floors[coord.key()]; ok && compareVersions(floor, coord.Version) > 0 {
			coord.Version = floor
		}
		if err := validateCoordinate(coord); err != nil {
			return nil, err
		}
		if r.skip != nil && r.skip(coord) {
			continue
		}
		if prev, ok := selected[coord.key()]; ok && compareVersions(prev.Coordinate.Version, coord.Version) >= 0 {
			continue
		}
		if a, ok := aliases[coord.key()]; ok && compareVersions(a.version, coord.Version) >= 0 {
			continue
		}

		r.prefetch(ctx, queue)
		var meta *artifactMetadata
		if cached, ok := r.metaCache[coord.String()]; ok {
			if cached.err != nil {
				return nil, cached.err
			}
			meta = cached.meta
		} else {
			var err error
			meta, err = r.fetchMetadata(ctx, coord)
			if err != nil {
				return nil, err
			}
		}
		if meta.redirect != nil {
			aliases[coord.key()] = alias{version: coord.Version, target: meta.redirect.key()}
			queue = append([]resolveRequest{{coord: *meta.redirect, depth: req.depth, excludes: req.excludes}}, queue...)
			continue
		}

		selected[coord.key()] = &resolvedArtifact{
			Coordinate: coord,
			File:       meta.file,
			URL: meta.repo + strings.ReplaceAll(coord.Group, ".", "/") + "/" + coord.Artifact +
				"/" + coord.Version + "/" + meta.file,
			SHA256: meta.sha256,
			Depth:  req.depth,
		}
		edges[coord.key()] = map[string]bool{}
		for _, constraint := range meta.constraints {
			key := constraint.key()
			// Record the floor even before the coordinate enters the
			// graph (the constraining library may be processed before
			// the dependency that pulls the constrained artifact in).
			// A floor alone never adds an artifact: it only raises
			// requests that arrive through real dependencies.
			if current, ok := floors[key]; !ok || compareVersions(constraint.Version, current) > 0 {
				floors[key] = constraint.Version
				// Re-queue when the constraint raises a coordinate
				// that was already selected (or redirected) lower.
				needsBump := false
				if prev, ok := selected[key]; ok && compareVersions(prev.Coordinate.Version, constraint.Version) < 0 {
					needsBump = true
				}
				if a, ok := aliases[key]; ok && compareVersions(a.version, constraint.Version) < 0 {
					needsBump = true
				}
				if needsBump {
					queue = append(queue, resolveRequest{
						coord: constraint, depth: req.depth + 1, excludes: req.excludes,
					})
				}
			}
		}
		for _, dep := range meta.deps {
			if req.excludes[dep.coord.key()] {
				continue
			}
			edges[coord.key()][dep.coord.key()] = true
			excludes := req.excludes
			if len(dep.excludes) > 0 {
				excludes = map[string]bool{}
				for k := range req.excludes {
					excludes[k] = true
				}
				for _, ex := range dep.excludes {
					excludes[ex] = true
				}
			}
			queue = append(queue, resolveRequest{coord: dep.coord, depth: req.depth + 1, excludes: excludes})
		}
	}

	// Prune to what is reachable from the roots through the selected
	// versions, recomputing depth as the shortest path (shallower
	// libraries win resource conflicts at link time).
	depths := map[string]int{}
	type visit struct {
		key   string
		depth int
	}
	visits := []visit{}
	for _, root := range roots {
		visits = append(visits, visit{key: root.key(), depth: 0})
	}
	for len(visits) > 0 {
		v := visits[0]
		visits = visits[1:]
		key := v.key
		if a, ok := aliases[key]; ok {
			key = a.target
		}
		if prev, ok := depths[key]; ok && prev <= v.depth {
			continue
		}
		if _, ok := selected[key]; !ok {
			continue // skipped coordinate (e.g. kotlin-stdlib)
		}
		depths[key] = v.depth
		for depKey := range edges[key] {
			visits = append(visits, visit{key: depKey, depth: v.depth + 1})
		}
	}

	out := make([]resolvedArtifact, 0, len(depths))
	for key, depth := range depths {
		artifact := *selected[key]
		artifact.Depth = depth
		out = append(out, artifact)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Depth != out[j].Depth {
			return out[i].Depth < out[j].Depth
		}
		return out[i].Coordinate.String() < out[j].Coordinate.String()
	})
	return out, nil
}

type mavenDependency struct {
	coord    mavenCoordinate
	excludes []string
}

type artifactMetadata struct {
	file        string
	repo        string
	sha256      string
	deps        []mavenDependency
	constraints []mavenCoordinate
	redirect    *mavenCoordinate
}

// fetchMetadata tries .module then .pom in each repository. A 404 moves
// to the next format/repository; any other failure is fatal because it
// means the graph cannot be known.
func (r *mavenResolver) fetchMetadata(ctx context.Context, coord mavenCoordinate) (*artifactMetadata, error) {
	var lastErr error
	for _, repo := range repositoriesFor(coord.Group) {
		data, err := r.fetch(ctx, repo+mavenPath(coord, "module"))
		if err == nil {
			meta, parseErr := parseModuleMetadata(coord, data)
			if parseErr != nil {
				return nil, fmt.Errorf("%s: %w", coord, parseErr)
			}
			meta.repo = repo
			return meta, nil
		}
		if !isNotFound(err) {
			return nil, fmt.Errorf("fetch metadata for %s: %w", coord, err)
		}

		data, err = r.fetch(ctx, repo+mavenPath(coord, "pom"))
		if err == nil {
			meta, parseErr := r.parsePOM(ctx, coord, repo, data, 0)
			if parseErr != nil {
				return nil, fmt.Errorf("%s: %w", coord, parseErr)
			}
			meta.repo = repo
			return meta, nil
		}
		if !isNotFound(err) {
			return nil, fmt.Errorf("fetch metadata for %s: %w", coord, err)
		}
		lastErr = err
	}
	return nil, fmt.Errorf("artifact %s not found in Google Maven or Maven Central: %w", coord, lastErr)
}

func isNotFound(err error) bool {
	var httpErr *download.HTTPError
	return errors.As(err, &httpErr) && httpErr.StatusCode == http.StatusNotFound
}

// --- Gradle module metadata ---

type moduleMetadata struct {
	Variants []struct {
		Name        string         `json:"name"`
		Attributes  map[string]any `json:"attributes"`
		AvailableAt *struct {
			Group   string `json:"group"`
			Module  string `json:"module"`
			Version string `json:"version"`
		} `json:"available-at"`
		Files []struct {
			Name   string `json:"name"`
			URL    string `json:"url"`
			SHA256 string `json:"sha256"`
		} `json:"files"`
		Dependencies []struct {
			Group   string `json:"group"`
			Module  string `json:"module"`
			Version struct {
				Requires string `json:"requires"`
				Strictly string `json:"strictly"`
				Prefers  string `json:"prefers"`
			} `json:"version"`
			Attributes map[string]any `json:"attributes"`
			Excludes   []struct {
				Group  string `json:"group"`
				Module string `json:"module"`
			} `json:"excludes"`
		} `json:"dependencies"`
		DependencyConstraints []struct {
			Group   string `json:"group"`
			Module  string `json:"module"`
			Version struct {
				Requires string `json:"requires"`
				Strictly string `json:"strictly"`
			} `json:"version"`
		} `json:"dependencyConstraints"`
	} `json:"variants"`
}

func parseModuleMetadata(coord mavenCoordinate, data []byte) (*artifactMetadata, error) {
	var mod moduleMetadata
	if err := json.Unmarshal(data, &mod); err != nil {
		return nil, fmt.Errorf("parse module metadata: %w", err)
	}
	// Prefer the Android variant; pure JVM libraries (kotlinx,
	// collection-jvm, annotation-jvm) only publish a standard-jvm
	// variant, which is exactly what belongs in the DEX for them.
	for _, wantAndroid := range []bool{true, false} {
		for _, variant := range mod.Variants {
			attrs := variant.Attributes
			attr := func(name string) string {
				if v, ok := attrs[name].(string); ok {
					return v
				}
				return ""
			}
			if attr("org.gradle.category") != "library" || attr("org.gradle.usage") != "java-runtime" {
				continue
			}
			env := attr("org.gradle.jvm.environment")
			platform := attr("org.jetbrains.kotlin.platform.type")
			isAndroid := env == "android" || platform == "androidJvm"
			isJVM := env == "standard-jvm" || platform == "jvm" || (env == "" && platform == "")
			if wantAndroid && !isAndroid && (env != "" || platform != "") {
				continue
			}
			if !wantAndroid && !isJVM {
				continue
			}
			elements := attr("org.gradle.libraryelements")
			if elements != "" && elements != "aar" && elements != "jar" {
				continue
			}
			if variant.AvailableAt != nil {
				redirect := mavenCoordinate{
					Group:    variant.AvailableAt.Group,
					Artifact: variant.AvailableAt.Module,
					Version:  variant.AvailableAt.Version,
				}
				if err := validateCoordinate(redirect); err != nil {
					return nil, err
				}
				return &artifactMetadata{redirect: &redirect}, nil
			}
			meta := &artifactMetadata{}
			if len(variant.Files) > 0 {
				// "name" is the local file name (ui.aar); "url" is
				// what the repository actually serves
				// (ui-android-1.13.1.aar).
				meta.file = variant.Files[0].URL
				if meta.file == "" {
					meta.file = variant.Files[0].Name
				}
				meta.sha256 = variant.Files[0].SHA256
			} else {
				ext := elements
				if ext == "" {
					ext = "jar"
				}
				meta.file = coord.Artifact + "-" + coord.Version + "." + ext
			}
			if !mavenSegmentPattern.MatchString(meta.file) || strings.Contains(meta.file, "..") {
				return nil, fmt.Errorf("unsafe artifact file name %q in module metadata", meta.file)
			}
			for _, dep := range variant.Dependencies {
				// BOM/platform dependencies only constrain versions;
				// they carry no artifact to download or dex.
				if category, ok := dep.Attributes["org.gradle.category"].(string); ok && category == "platform" {
					continue
				}
				version := dep.Version.Requires
				if version == "" {
					version = dep.Version.Strictly
				}
				if version == "" {
					version = dep.Version.Prefers
				}
				if version == "" {
					continue
				}
				if strings.HasPrefix(version, "[") || strings.HasPrefix(version, "(") {
					return nil, fmt.Errorf("version range %q for %s:%s is not supported; pin the root coordinate instead",
						version, dep.Group, dep.Module)
				}
				md := mavenDependency{coord: mavenCoordinate{Group: dep.Group, Artifact: dep.Module, Version: version}}
				for _, ex := range dep.Excludes {
					md.excludes = append(md.excludes, ex.Group+":"+ex.Module)
				}
				meta.deps = append(meta.deps, md)
			}
			// Dependency constraints align atomic groups (all of
			// androidx.activity at one version, all of compose.ui at
			// one version). Ignoring them mixes e.g. activity 1.13
			// with activity-ktx 1.7, whose classes moved into
			// activity itself: duplicate classes in the DEX.
			for _, constraint := range variant.DependencyConstraints {
				version := constraint.Version.Requires
				if version == "" {
					version = constraint.Version.Strictly
				}
				if version == "" || strings.HasPrefix(version, "[") || strings.HasPrefix(version, "(") {
					continue
				}
				meta.constraints = append(meta.constraints, mavenCoordinate{
					Group: constraint.Group, Artifact: constraint.Module, Version: version,
				})
			}
			return meta, nil
		}
	}
	return nil, fmt.Errorf("no Android or JVM java-runtime variant in module metadata")
}

// --- POM fallback ---

type pomFile struct {
	XMLName xml.Name `xml:"project"`
	Parent  *struct {
		GroupID    string `xml:"groupId"`
		ArtifactID string `xml:"artifactId"`
		Version    string `xml:"version"`
	} `xml:"parent"`
	GroupID    string `xml:"groupId"`
	ArtifactID string `xml:"artifactId"`
	Version    string `xml:"version"`
	Packaging  string `xml:"packaging"`
	Properties struct {
		Entries []pomProperty `xml:",any"`
	} `xml:"properties"`
	DependencyManagement struct {
		Dependencies []pomDependency `xml:"dependencies>dependency"`
	} `xml:"dependencyManagement"`
	Dependencies []pomDependency `xml:"dependencies>dependency"`
}

type pomProperty struct {
	XMLName xml.Name
	Value   string `xml:",chardata"`
}

type pomDependency struct {
	GroupID    string `xml:"groupId"`
	ArtifactID string `xml:"artifactId"`
	Version    string `xml:"version"`
	Type       string `xml:"type"`
	Scope      string `xml:"scope"`
	Optional   string `xml:"optional"`
	Exclusions []struct {
		GroupID    string `xml:"groupId"`
		ArtifactID string `xml:"artifactId"`
	} `xml:"exclusions>exclusion"`
}

func (r *mavenResolver) parsePOM(ctx context.Context, coord mavenCoordinate, repo string, data []byte, depth int) (*artifactMetadata, error) {
	if depth > 4 {
		return nil, fmt.Errorf("POM parent chain too deep")
	}
	var pom pomFile
	if err := xml.Unmarshal(data, &pom); err != nil {
		return nil, fmt.Errorf("parse POM: %w", err)
	}

	props := map[string]string{
		"project.groupId":    coord.Group,
		"project.artifactId": coord.Artifact,
		"project.version":    coord.Version,
		"pom.groupId":        coord.Group,
		"pom.version":        coord.Version,
	}
	managed := map[string]string{}
	var inherited []pomDependency

	if pom.Parent != nil && strings.TrimSpace(pom.Parent.Version) != "" {
		parent := mavenCoordinate{
			Group:    strings.TrimSpace(pom.Parent.GroupID),
			Artifact: strings.TrimSpace(pom.Parent.ArtifactID),
			Version:  strings.TrimSpace(pom.Parent.Version),
		}
		if err := validateCoordinate(parent); err == nil {
			parentData, err := r.fetch(ctx, repo+mavenPath(parent, "pom"))
			if err != nil && !isNotFound(err) {
				return nil, fmt.Errorf("fetch parent POM %s: %w", parent, err)
			}
			if err == nil {
				parentMeta, err := r.parsePOMRaw(ctx, parent, repo, parentData, depth+1)
				if err != nil {
					return nil, err
				}
				for k, v := range parentMeta.props {
					props[k] = v
				}
				for k, v := range parentMeta.managed {
					managed[k] = v
				}
				inherited = parentMeta.deps
			}
		}
	}
	for _, entry := range pom.Properties.Entries {
		props[entry.XMLName.Local] = strings.TrimSpace(entry.Value)
	}
	expand := func(s string) string {
		return expandPOMProperties(strings.TrimSpace(s), props)
	}
	for _, dep := range pom.DependencyManagement.Dependencies {
		if v := expand(dep.Version); v != "" {
			managed[expand(dep.GroupID)+":"+expand(dep.ArtifactID)] = v
		}
	}

	packaging := strings.TrimSpace(pom.Packaging)
	if packaging == "" {
		packaging = "jar"
	}
	meta := &artifactMetadata{file: coord.Artifact + "-" + coord.Version + "." + packaging}

	seen := map[string]bool{}
	for _, dep := range append(inherited, pom.Dependencies...) {
		scope := strings.TrimSpace(dep.Scope)
		if scope == "test" || scope == "provided" || scope == "system" {
			continue
		}
		if strings.TrimSpace(dep.Optional) == "true" {
			continue
		}
		depType := strings.TrimSpace(dep.Type)
		if depType == "pom" || scope == "import" {
			continue // BOM import: tamk pins roots itself
		}
		group, artifact := expand(dep.GroupID), expand(dep.ArtifactID)
		version := expand(dep.Version)
		if version == "" {
			version = managed[group+":"+artifact]
		}
		if group == "" || artifact == "" || version == "" || strings.Contains(version, "${") {
			continue
		}
		if strings.HasPrefix(version, "[") || strings.HasPrefix(version, "(") {
			return nil, fmt.Errorf("version range %q for %s:%s is not supported; pin the root coordinate instead",
				version, group, artifact)
		}
		key := group + ":" + artifact
		if seen[key] {
			continue
		}
		seen[key] = true
		md := mavenDependency{coord: mavenCoordinate{Group: group, Artifact: artifact, Version: version}}
		for _, ex := range dep.Exclusions {
			md.excludes = append(md.excludes, expand(ex.GroupID)+":"+expand(ex.ArtifactID))
		}
		meta.deps = append(meta.deps, md)
	}
	return meta, nil
}

type pomRaw struct {
	props   map[string]string
	managed map[string]string
	deps    []pomDependency
}

// parsePOMRaw extracts inheritable state from a parent POM without
// turning the parent itself into an artifact.
func (r *mavenResolver) parsePOMRaw(ctx context.Context, coord mavenCoordinate, repo string, data []byte, depth int) (*pomRaw, error) {
	if depth > 4 {
		return nil, fmt.Errorf("POM parent chain too deep")
	}
	var pom pomFile
	if err := xml.Unmarshal(data, &pom); err != nil {
		return nil, fmt.Errorf("parse parent POM: %w", err)
	}
	raw := &pomRaw{props: map[string]string{}, managed: map[string]string{}}
	if pom.Parent != nil && strings.TrimSpace(pom.Parent.Version) != "" {
		parent := mavenCoordinate{
			Group:    strings.TrimSpace(pom.Parent.GroupID),
			Artifact: strings.TrimSpace(pom.Parent.ArtifactID),
			Version:  strings.TrimSpace(pom.Parent.Version),
		}
		if err := validateCoordinate(parent); err == nil {
			if parentData, err := r.fetch(ctx, repo+mavenPath(parent, "pom")); err == nil {
				grand, err := r.parsePOMRaw(ctx, parent, repo, parentData, depth+1)
				if err != nil {
					return nil, err
				}
				for k, v := range grand.props {
					raw.props[k] = v
				}
				for k, v := range grand.managed {
					raw.managed[k] = v
				}
				raw.deps = append(raw.deps, grand.deps...)
			}
		}
	}
	for _, entry := range pom.Properties.Entries {
		raw.props[entry.XMLName.Local] = strings.TrimSpace(entry.Value)
	}
	props := map[string]string{"project.version": coord.Version, "pom.version": coord.Version}
	for k, v := range raw.props {
		props[k] = v
	}
	for _, dep := range pom.DependencyManagement.Dependencies {
		g := expandPOMProperties(strings.TrimSpace(dep.GroupID), props)
		a := expandPOMProperties(strings.TrimSpace(dep.ArtifactID), props)
		v := expandPOMProperties(strings.TrimSpace(dep.Version), props)
		if v != "" {
			raw.managed[g+":"+a] = v
		}
	}
	raw.deps = append(raw.deps, pom.Dependencies...)
	return raw, nil
}

func expandPOMProperties(s string, props map[string]string) string {
	for i := 0; i < 8; i++ {
		start := strings.Index(s, "${")
		if start < 0 {
			return s
		}
		end := strings.Index(s[start:], "}")
		if end < 0 {
			return s
		}
		name := s[start+2 : start+end]
		value, ok := props[name]
		if !ok {
			return s
		}
		s = s[:start] + value + s[start+end+1:]
	}
	return s
}

// compareVersions orders Maven versions: numeric segments compare
// numerically, qualifiers rank alpha < beta < milestone < rc <
// snapshot < release. Missing trailing segments count as zero/release.
func compareVersions(a, b string) int {
	as, bs := versionSegments(a), versionSegments(b)
	for i := 0; i < len(as) || i < len(bs); i++ {
		var x, y versionSegment
		if i < len(as) {
			x = as[i]
		} else {
			x = versionSegment{num: 0, numeric: true}
		}
		if i < len(bs) {
			y = bs[i]
		} else {
			y = versionSegment{num: 0, numeric: true}
		}
		if x.numeric && y.numeric {
			if x.num != y.num {
				if x.num < y.num {
					return -1
				}
				return 1
			}
			continue
		}
		xr, yr := qualifierRank(x), qualifierRank(y)
		if xr != yr {
			if xr < yr {
				return -1
			}
			return 1
		}
		if c := strings.Compare(x.text, y.text); c != 0 {
			return c
		}
	}
	return 0
}

type versionSegment struct {
	num     int
	text    string
	numeric bool
}

func versionSegments(v string) []versionSegment {
	fields := strings.FieldsFunc(strings.ToLower(v), func(r rune) bool {
		return r == '.' || r == '-' || r == '_' || r == '+'
	})
	var out []versionSegment
	for _, field := range fields {
		// Split "rc1" / "alpha03" into qualifier + number.
		i := 0
		for i < len(field) && field[i] >= '0' && field[i] <= '9' {
			i++
		}
		if i == len(field) {
			n, _ := strconv.Atoi(field)
			out = append(out, versionSegment{num: n, numeric: true})
			continue
		}
		if i > 0 {
			n, _ := strconv.Atoi(field[:i])
			out = append(out, versionSegment{num: n, numeric: true})
			field = field[i:]
		}
		j := 0
		for j < len(field) && (field[j] < '0' || field[j] > '9') {
			j++
		}
		out = append(out, versionSegment{text: field[:j]})
		if j < len(field) {
			n, _ := strconv.Atoi(field[j:])
			out = append(out, versionSegment{num: n, numeric: true})
		}
	}
	return out
}

func qualifierRank(seg versionSegment) int {
	if seg.numeric {
		// A bare number where the other side has a qualifier means the
		// release line (1.0 > 1.0-rc1, 1.0.1 > 1.0-alpha).
		return 5
	}
	switch seg.text {
	case "alpha", "a":
		return 0
	case "beta", "b":
		return 1
	case "milestone", "m":
		return 2
	case "rc", "cr":
		return 3
	case "snapshot":
		return 4
	case "", "release", "final", "ga":
		return 5
	default:
		return 6
	}
}
