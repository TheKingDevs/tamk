package usecase

import (
	"strings"
	"testing"

	"github.com/TheKingDevs/tamk/internal/domain/entity"
)

func TestValidateAuthReturnURL(t *testing.T) {
	valid := map[string]string{
		"":                                       "",
		"myapp://auth/callback":                  "myapp://auth/callback",
		"MyApp://Auth/Callback":                  "myapp://auth/Callback",
		"com.acme.myapp://oauth2redirect":        "com.acme.myapp://oauth2redirect",
		"https://example.com/app/auth-return":    "https://example.com/app/auth-return",
		" https://example.com/app/auth-return/ ": "https://example.com/app/auth-return/",
	}
	for raw, want := range valid {
		got, err := ValidateAuthReturnURL(raw)
		if err != nil || got != want {
			t.Errorf("ValidateAuthReturnURL(%q) = %q, %v; want %q", raw, got, err, want)
		}
	}
	invalid := []string{
		"example.com/auth",
		"https://example.com",
		"https://example.com/",
		"http://example.com/app/auth-return",
		"javascript://example.com/%0aalert(1)",
		"intent://auth/callback",
		"file:///android_asset/index.html",
		"myapp://auth/callback?url=https://example.com",
		"myapp://auth/callback#fragment",
		"myapp://user:pass@auth/callback",
		"my app://auth/callback",
		"1app://auth/callback",
	}
	for _, raw := range invalid {
		if got, err := ValidateAuthReturnURL(raw); err == nil {
			t.Errorf("ValidateAuthReturnURL(%q) = %q, want error", raw, got)
		}
	}
}

func TestAuthReturnMatches(t *testing.T) {
	cases := []struct {
		configured, incoming string
		want                 bool
	}{
		{"myapp://auth/callback", "myapp://auth/callback?url=%2Fdashboard", true},
		{"myapp://auth/callback", "myapp://auth/callback/extra", true},
		{"myapp://auth/callback", "myapp://auth/callbackevil", false},
		{"myapp://auth/callback", "myapp://other/callback", false},
		{"myapp://auth/callback", "otherapp://auth/callback", false},
		{"myapp://auth", "myapp://auth/anything", true},
		{"https://example.com/app/auth-return", "https://example.com/app/auth-return?code=one-time", true},
		{"https://example.com/app/auth-return", "https://evil.example.com/app/auth-return", false},
		{"", "myapp://auth/callback", false},
	}
	for _, tc := range cases {
		if got := authReturnMatches(tc.configured, tc.incoming); got != tc.want {
			t.Errorf("authReturnMatches(%q, %q) = %v, want %v", tc.configured, tc.incoming, got, tc.want)
		}
	}
}

func TestResolveAuthReturnTarget(t *testing.T) {
	web := "https://example.com/login"
	cases := []struct{ incoming, want string }{
		{"myapp://auth/callback?url=%2Fdashboard", "https://example.com/dashboard"},
		{"myapp://auth/callback?url=https%3A%2F%2Fexample.com%2Fauth%2Fapp-callback%3Fcode%3Dabc",
			"https://example.com/auth/app-callback?code=abc"},
		{"myapp://auth/callback?return_to=%2Fpanel", "https://example.com/panel"},
		// Foreign targets are never loaded: no open redirect.
		{"myapp://auth/callback?url=https%3A%2F%2Fevil.example%2Fphish", web},
		{"myapp://auth/callback?url=%2F%2Fevil.example%2Fphish", web},
		{"myapp://auth/callback?url=http%3A%2F%2Fexample.com%2Fdashboard", web},
		{"myapp://auth/callback", web},
		// An https app link loads itself so its endpoint can set
		// the WebView session cookie.
		{"https://example.com/app/auth-return?code=abc", "https://example.com/app/auth-return?code=abc"},
		{"https://example.com/app/auth-return?url=%2Fdashboard", "https://example.com/dashboard"},
	}
	for _, tc := range cases {
		if got := resolveAuthReturnTarget(web, tc.incoming); got != tc.want {
			t.Errorf("resolveAuthReturnTarget(%q) = %q, want %q", tc.incoming, got, tc.want)
		}
	}
}

func TestEnsureAuthReturnFilter(t *testing.T) {
	manifest := `<manifest xmlns:android="http://schemas.android.com/apk/res/android" package="com.acme.myapp">
    <application android:label="MyApp">
        <activity android:name=".MainActivity" android:exported="true">
            <intent-filter>
                <action android:name="android.intent.action.MAIN" />
                <category android:name="android.intent.category.LAUNCHER" />
            </intent-filter>
        </activity>
    </application>
</manifest>`
	for _, configured := range []string{"myapp://auth/callback", "https://example.com/app/auth-return"} {
		root, err := parseManifest([]byte(manifest))
		if err != nil {
			t.Fatal(err)
		}
		project := &entity.Project{
			Type: entity.ProjectTypeWebApp, Name: "MyApp",
			PackageName: "com.acme.myapp", WebMode: entity.WebContentExternal,
			WebURL: "https://example.com", AuthReturnURL: configured,
		}
		// Syncing twice must not duplicate the filter.
		for i := 0; i < 2; i++ {
			if err := syncManifestConfig(root, project); err != nil {
				t.Fatal(err)
			}
		}
		activity := launcherActivity(root.child("application"))
		if activity == nil {
			t.Fatal("launcher activity not found")
		}
		if got := activity.attr("android:launchMode"); got != "singleTop" {
			t.Errorf("%s: launchMode = %q, want singleTop", configured, got)
		}
		filters := 0
		for _, filter := range activity.Children {
			if filter.Name != "intent-filter" {
				continue
			}
			for _, el := range filter.Children {
				if el.Name == "data" && el.attr("android:host") != "" {
					filters++
					if strings.HasPrefix(configured, "https://") &&
						filter.attr("android:autoVerify") != "true" {
						t.Errorf("https app link filter must autoVerify: %+v", filter.Attrs)
					}
					if el.attr("android:pathPrefix") == "" {
						t.Errorf("return filter missing pathPrefix: %+v", el.Attrs)
					}
				}
			}
		}
		if filters != 1 {
			t.Errorf("%s: return filters = %d, want 1", configured, filters)
		}
	}
	// An invalid configured link fails the build with guidance.
	root, err := parseManifest([]byte(manifest))
	if err != nil {
		t.Fatal(err)
	}
	project := &entity.Project{
		Type: entity.ProjectTypeWebApp, PackageName: "com.acme.myapp",
		AuthReturnURL: "https://example.com",
	}
	if err := syncManifestConfig(root, project); err == nil {
		t.Fatal("whole-domain https auth_return_url must fail")
	}
}

func TestWireAuthReturnExistingTemplate(t *testing.T) {
	current := `package com.acme.myapp
import android.webkit.WebView
class MainActivity : Activity() {
    override fun onCreate(savedInstanceState: Bundle?) {
        webView = WebView(this)
        setContentView(TamkWebRuntime.wrapWithInsets(this, webView))
        val webUrl = TamkWebRuntime.WEB_URL
        if (!TamkWebRuntime.handleNavigation(this, webView, Uri.parse(webUrl))) {
            webView.loadUrl(webUrl)
        }
    }
    override fun onResume() {
        super.onResume()
    }
}
`
	patched, ok := wireMainActivity(current, "https://example.com")
	if !ok {
		t.Fatal("current template not wired")
	}
	for _, want := range []string{
		"handleReturnIntent(this, webView, intent)",
		"override fun onNewIntent",
		"TamkWebRuntime.onResume(webView)",
	} {
		if !strings.Contains(patched, want) {
			t.Errorf("patched activity missing %q:\n%s", want, patched)
		}
	}
	// Idempotent: wiring the patched copy adds nothing twice.
	again, ok := wireMainActivity(patched, "https://example.com")
	if !ok || strings.Count(again, "override fun onNewIntent") != 1 {
		t.Errorf("wireAuthReturn not idempotent:\n%s", again)
	}
}

func TestConfigFingerprintCoversAuthReturnURL(t *testing.T) {
	base := &entity.Project{
		Name: "MyApp", Type: entity.ProjectTypeWebApp, Version: "1.0.0",
		Company: "acme", PackageName: "com.acme.myapp",
		WebURL: "https://example.com", WebMode: entity.WebContentExternal,
	}
	clone := *base
	clone.AuthReturnURL = "myapp://auth/callback"
	if configFingerprint(base) == configFingerprint(&clone) {
		t.Error("changing auth_return_url did not change the config fingerprint")
	}
}
