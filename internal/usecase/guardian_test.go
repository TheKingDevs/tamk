package usecase

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/TheKingDevs/tamk/internal/domain/entity"
)

// Guardian must never rewrite the user's asset sources: the old
// in-place encryption destroyed src/main/assets/** with ciphertext
// no shipped runtime could decrypt. Applying Guardian now only
// turns on the security configuration.
func TestApplyGuardianLeavesAssetSourcesUntouched(t *testing.T) {
	dir := t.TempDir()
	assets := filepath.Join(dir, "src", "main", "assets", "data")
	if err := os.MkdirAll(assets, 0o755); err != nil {
		t.Fatal(err)
	}
	secret := filepath.Join(assets, "config.json")
	original := []byte(`{"api":"https://example.com"}`)
	if err := os.WriteFile(secret, original, 0o644); err != nil {
		t.Fatal(err)
	}
	for _, typ := range []entity.ProjectType{entity.ProjectTypeUIAPK, entity.ProjectTypeWebApp} {
		project := &entity.Project{Type: typ}
		applyGuardian(project, dir)
		got, err := os.ReadFile(secret)
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != string(original) {
			t.Errorf("%s: asset source rewritten by Guardian: %q", typ, got)
		}
	}
}

// guardianWired decides whether the --guardian build warns that the
// compiled security modules are never started. Only a call from the
// project's own Kotlin/Java sources counts: the injected templates
// reference each other, so they must not make every build look wired.
func TestGuardianWired(t *testing.T) {
	cases := []struct {
		name  string
		files map[string]string
		want  bool
	}{
		{
			name:  "no sources",
			files: nil,
			want:  false,
		},
		{
			name: "kotlin activity without the call",
			files: map[string]string{
				"src/main/kotlin/com/example/app/MainActivity.kt": "class MainActivity {\n    fun onCreate() {}\n}\n",
			},
			want: false,
		},
		{
			name: "kotlin activity starts RASP",
			files: map[string]string{
				"src/main/kotlin/com/example/app/MainActivity.kt": "class MainActivity {\n    fun onCreate() { RASPSecurityModule.start(this) }\n}\n",
			},
			want: true,
		},
		{
			name: "java activity initializes the bridge",
			files: map[string]string{
				"src/main/java/com/example/app/MainActivity.java": "class MainActivity {\n    void onCreate() { GuardianBridge.initialize(this); }\n}\n",
			},
			want: true,
		},
		{
			name: "injected templates alone do not count",
			files: map[string]string{
				"src/main/kotlin/com/example/app/MainActivity.kt":                "class MainActivity {\n    fun onCreate() {}\n}\n",
				"src/main/kotlin/com/example/app/security/RASPSecurityModule.kt": "object RASPSecurityModule {\n    // Usage: RASPSecurityModule.start(context)\n    fun start(context: Any) { GuardianBridge.initialize(context) }\n}\n",
				"src/main/kotlin/com/example/app/security/GuardianBridge.kt":     "object GuardianBridge {\n    fun initialize(context: Any) {}\n}\n",
			},
			want: false,
		},
		{
			name: "injected templates plus a wired activity",
			files: map[string]string{
				"src/main/kotlin/com/example/app/MainActivity.kt":                "class MainActivity {\n    fun onCreate() { GuardianBridge.initialize(this) }\n}\n",
				"src/main/kotlin/com/example/app/security/RASPSecurityModule.kt": "object RASPSecurityModule {\n    fun start(context: Any) { GuardianBridge.initialize(context) }\n}\n",
			},
			want: true,
		},
		{
			name: "call outside kotlin and java sources does not count",
			files: map[string]string{
				"src/main/assets/app.js":                          "RASPSecurityModule.start(this);\n",
				"src/main/kotlin/com/example/app/notes.txt":       "GuardianBridge.initialize(this)\n",
				"src/main/kotlin/com/example/app/MainActivity.kt": "class MainActivity {\n    fun onCreate() {}\n}\n",
			},
			want: false,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			for rel, content := range tc.files {
				path := filepath.Join(dir, filepath.FromSlash(rel))
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			if got := guardianWired(dir); got != tc.want {
				t.Errorf("guardianWired = %v, want %v", got, tc.want)
			}
		})
	}
}
