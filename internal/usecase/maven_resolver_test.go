package usecase

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/TheKingDevs/tamk/pkg/download"
)

// fakeMaven serves module/POM fixtures keyed by URL suffix.
type fakeMaven struct {
	files map[string]string
}

func (f fakeMaven) fetch(_ context.Context, url string) ([]byte, error) {
	for suffix, content := range f.files {
		if strings.HasSuffix(url, suffix) {
			return []byte(content), nil
		}
	}
	return nil, &download.HTTPError{StatusCode: 404, URL: url}
}

func moduleJSON(variants string) string {
	return fmt.Sprintf(`{"formatVersion":"1.1","component":{"group":"g","module":"m","version":"1"},"variants":[%s]}`, variants)
}

func runtimeVariant(file string, deps string) string {
	return fmt.Sprintf(`{"name":"releaseRuntime","attributes":{"org.gradle.category":"library","org.gradle.usage":"java-runtime","org.gradle.libraryelements":"aar"},"files":[{"name":%q,"url":%q}],"dependencies":[%s]}`,
		file, file, deps)
}

func depJSON(group, module, version string) string {
	return fmt.Sprintf(`{"group":%q,"module":%q,"version":{"requires":%q}}`, group, module, version)
}

func TestCompareVersions(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"1.13.1", "1.7.0", 1},
		{"1.7.0", "1.13.1", -1},
		{"2.11.1", "2.11.1", 0},
		{"2.10.0", "2.9.4", 1},
		{"1.0.0-alpha01", "1.0.0", -1},
		{"1.0.0-beta02", "1.0.0-rc01", -1},
		{"1.0.0-rc01", "1.0.0", -1},
		{"1.0", "1.0.0", 0},
		{"2026.12.00", "2025.12.01", 1},
		{"1.9.0", "1.11.0", -1},
	}
	for _, tc := range cases {
		if got := compareVersions(tc.a, tc.b); got != tc.want {
			t.Errorf("compareVersions(%q,%q) = %d, want %d", tc.a, tc.b, got, tc.want)
		}
	}
}

// Highest version wins, multiplatform roots redirect to their -android
// artifact, and an older transitive request for the root coordinate
// must not re-enter the graph (duplicate classes).
func TestResolveHighestWinsAndRedirect(t *testing.T) {
	fake := fakeMaven{files: map[string]string{
		"androidx/compose/ui/ui/1.13.1/ui-1.13.1.module": moduleJSON(
			`{"name":"androidRuntimeElements-published","attributes":{"org.gradle.category":"library","org.gradle.usage":"java-runtime","org.gradle.jvm.environment":"android","org.gradle.libraryelements":"aar","org.jetbrains.kotlin.platform.type":"androidJvm"},"available-at":{"url":"../../ui-android/1.13.1/ui-android-1.13.1.module","group":"androidx.compose.ui","module":"ui-android","version":"1.13.1"}}`),
		"androidx/compose/ui/ui-android/1.13.1/ui-android-1.13.1.module": moduleJSON(
			runtimeVariant("ui-android-1.13.1.aar", depJSON("androidx.annotation", "annotation", "1.8.1"))),
		"androidx/activity/activity-compose/1.13.0/activity-compose-1.13.0.module": moduleJSON(
			runtimeVariant("activity-compose-1.13.0.aar",
				depJSON("androidx.compose.ui", "ui", "1.0.1")+","+depJSON("androidx.annotation", "annotation", "1.9.1"))),
		"androidx/annotation/annotation/1.8.1/annotation-1.8.1.module": moduleJSON(
			runtimeVariant("annotation-1.8.1.jar", "")),
		"androidx/annotation/annotation/1.9.1/annotation-1.9.1.module": moduleJSON(
			`{"name":"jvmRuntimeElements-published","attributes":{"org.gradle.category":"library","org.gradle.usage":"java-runtime","org.gradle.jvm.environment":"standard-jvm","org.gradle.libraryelements":"jar","org.jetbrains.kotlin.platform.type":"jvm"},"available-at":{"url":"../../annotation-jvm/1.9.1/annotation-jvm-1.9.1.module","group":"androidx.annotation","module":"annotation-jvm","version":"1.9.1"}}`),
		"androidx/annotation/annotation-jvm/1.9.1/annotation-jvm-1.9.1.module": moduleJSON(
			`{"name":"jvmRuntime","attributes":{"org.gradle.category":"library","org.gradle.usage":"java-runtime","org.gradle.jvm.environment":"standard-jvm","org.gradle.libraryelements":"jar","org.jetbrains.kotlin.platform.type":"jvm"},"files":[{"name":"annotation-jvm-1.9.1.jar","url":"annotation-jvm-1.9.1.jar"}],"dependencies":[]}`),
	}}
	resolver := &mavenResolver{fetch: fake.fetch, metaCache: map[string]metaResult{}}
	artifacts, err := resolver.resolve(context.Background(), []mavenCoordinate{
		{Group: "androidx.compose.ui", Artifact: "ui", Version: "1.13.1"},
		{Group: "androidx.activity", Artifact: "activity-compose", Version: "1.13.0"},
	})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, a := range artifacts {
		got[a.Coordinate.key()] = a.Coordinate.Version
	}
	want := map[string]string{
		"androidx.compose.ui:ui-android":     "1.13.1",
		"androidx.activity:activity-compose": "1.13.0",
		"androidx.annotation:annotation-jvm": "1.9.1",
	}
	if len(got) != len(want) {
		t.Fatalf("resolved %v, want %v", got, want)
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %s, want %s (all: %v)", k, got[k], v, got)
		}
	}
}

// Dependency constraints align atomic groups: activity 1.13 constrains
// activity-ktx to 1.13 even though ui asked for 1.7.
func TestResolveDependencyConstraints(t *testing.T) {
	activity := `{"name":"releaseRuntime","attributes":{"org.gradle.category":"library","org.gradle.usage":"java-runtime","org.gradle.libraryelements":"aar"},"files":[{"name":"activity-1.13.0.aar","url":"activity-1.13.0.aar"}],"dependencies":[],"dependencyConstraints":[{"group":"androidx.activity","module":"activity-ktx","version":{"requires":"1.13.0"}},{"group":"androidx.activity","module":"activity-lint","version":{"requires":"1.13.0"}}]}`
	fake := fakeMaven{files: map[string]string{
		"androidx/activity/activity/1.13.0/activity-1.13.0.module": moduleJSON(activity),
		"androidx/activity/activity-ktx/1.7.0/activity-ktx-1.7.0.module": moduleJSON(
			runtimeVariant("activity-ktx-1.7.0.aar", depJSON("androidx.activity", "activity", "1.7.0"))),
		"androidx/activity/activity/1.7.0/activity-1.7.0.module": moduleJSON(
			runtimeVariant("activity-1.7.0.aar", "")),
		"androidx/activity/activity-ktx/1.13.0/activity-ktx-1.13.0.module": moduleJSON(
			runtimeVariant("activity-ktx-1.13.0.aar", depJSON("androidx.activity", "activity", "1.13.0"))),
		"androidx/compose/ui/ui-android/1.13.1/ui-android-1.13.1.module": moduleJSON(
			runtimeVariant("ui-android-1.13.1.aar", depJSON("androidx.activity", "activity-ktx", "1.7.0"))),
	}}
	resolver := &mavenResolver{fetch: fake.fetch, metaCache: map[string]metaResult{}}
	artifacts, err := resolver.resolve(context.Background(), []mavenCoordinate{
		{Group: "androidx.activity", Artifact: "activity", Version: "1.13.0"},
		{Group: "androidx.compose.ui", Artifact: "ui-android", Version: "1.13.1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range artifacts {
		if a.Coordinate.Artifact == "activity-ktx" && a.Coordinate.Version != "1.13.0" {
			t.Errorf("activity-ktx = %s, want 1.13.0 (constraint)", a.Coordinate.Version)
		}
		if a.Coordinate.Artifact == "activity-lint" {
			t.Error("constraint pulled in activity-lint, which nothing depends on")
		}
	}
}

// POM fallback: scopes, optional, properties and BOM imports.
func TestResolvePOMFallback(t *testing.T) {
	pom := `<?xml version="1.0"?>
<project xmlns="http://maven.apache.org/POM/4.0.0">
  <modelVersion>4.0.0</modelVersion>
  <groupId>org.example</groupId><artifactId>lib</artifactId><version>1.0</version>
  <packaging>jar</packaging>
  <properties><dep.version>2.0</dep.version></properties>
  <dependencies>
    <dependency><groupId>org.example</groupId><artifactId>runtime-dep</artifactId><version>${dep.version}</version></dependency>
    <dependency><groupId>org.example</groupId><artifactId>test-dep</artifactId><version>1.0</version><scope>test</scope></dependency>
    <dependency><groupId>org.example</groupId><artifactId>optional-dep</artifactId><version>1.0</version><optional>true</optional></dependency>
    <dependency><groupId>org.example</groupId><artifactId>bom</artifactId><version>1.0</version><type>pom</type><scope>import</scope></dependency>
  </dependencies>
</project>`
	depPom := strings.Replace(pom, "<artifactId>lib</artifactId>", "<artifactId>runtime-dep</artifactId>", 1)
	depPom = strings.Replace(depPom, "<version>1.0</version>", "<version>2.0</version>", 1)
	// Strip dependencies from the leaf POM.
	if i := strings.Index(depPom, "<dependencies>"); i >= 0 {
		depPom = depPom[:i] + "</project>"
	}
	fake := fakeMaven{files: map[string]string{
		"org/example/lib/1.0/lib-1.0.pom":                 pom,
		"org/example/runtime-dep/2.0/runtime-dep-2.0.pom": depPom,
	}}
	resolver := &mavenResolver{fetch: fake.fetch, metaCache: map[string]metaResult{}}
	artifacts, err := resolver.resolve(context.Background(), []mavenCoordinate{
		{Group: "org.example", Artifact: "lib", Version: "1.0"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(artifacts) != 2 {
		t.Fatalf("resolved %v, want lib + runtime-dep only", artifacts)
	}
}

// Platform (BOM) dependencies in module metadata carry no artifact.
func TestResolveSkipsPlatformDependencies(t *testing.T) {
	variant := `{"name":"runtime","attributes":{"org.gradle.category":"library","org.gradle.usage":"java-runtime","org.gradle.libraryelements":"jar"},"files":[{"name":"core-1.9.0.jar","url":"core-1.9.0.jar"}],"dependencies":[{"group":"org.example","module":"bom","version":{"requires":"1.9.0"},"attributes":{"org.gradle.category":"platform"}}]}`
	fake := fakeMaven{files: map[string]string{
		"org/example/core/1.9.0/core-1.9.0.module": moduleJSON(variant),
	}}
	resolver := &mavenResolver{fetch: fake.fetch, metaCache: map[string]metaResult{}}
	artifacts, err := resolver.resolve(context.Background(), []mavenCoordinate{
		{Group: "org.example", Artifact: "core", Version: "1.9.0"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(artifacts) != 1 || artifacts[0].File != "core-1.9.0.jar" {
		t.Fatalf("resolved %v, want only core jar", artifacts)
	}
}

func TestResolveRejectsUnsafeCoordinate(t *testing.T) {
	resolver := &mavenResolver{fetch: fakeMaven{}.fetch, metaCache: map[string]metaResult{}}
	_, err := resolver.resolve(context.Background(), []mavenCoordinate{
		{Group: "../evil", Artifact: "x", Version: "1.0"},
	})
	if err == nil {
		t.Fatal("unsafe coordinate accepted")
	}
}

func TestComposeRootsPinned(t *testing.T) {
	roots := composeRoots()
	if len(roots) == 0 {
		t.Fatal("no compose roots")
	}
	for _, root := range roots {
		if err := validateCoordinate(root); err != nil {
			t.Errorf("root %s invalid: %v", root, err)
		}
	}
	// The BOM-managed roots must agree with the documented BOM.
	for _, root := range roots {
		if strings.HasPrefix(root.Group, "androidx.compose.") &&
			root.Artifact != "material3" && root.Version != composeVersion {
			t.Errorf("root %s not at BOM %s compose version %s", root, composeBOMVersion, composeVersion)
		}
	}
}
