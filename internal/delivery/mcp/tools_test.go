package mcp

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func callTool(t *testing.T, server *Server, name, arguments string) map[string]interface{} {
	t.Helper()
	responses := rpc(t, server,
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"`+name+`","arguments":`+arguments+`,`+modernMeta+`}}`)
	return resultOf(t, responses, "1")
}

func structured(t *testing.T, result map[string]interface{}) map[string]interface{} {
	t.Helper()
	if result["isError"] == true {
		content, _ := result["content"].([]interface{})
		t.Fatalf("tool returned isError: %v", content)
	}
	value, _ := result["structuredContent"].(map[string]interface{})
	if value == nil {
		t.Fatalf("no structuredContent in %v", result)
	}
	return value
}

func toolErrorText(t *testing.T, result map[string]interface{}) string {
	t.Helper()
	if result["isError"] != true {
		t.Fatalf("expected isError result, got %v", result)
	}
	content, _ := result["content"].([]interface{})
	text, _ := content[0].(map[string]interface{})["text"].(string)
	return text
}

func TestCreateListLintJourney(t *testing.T) {
	t.Setenv("TAMK_KEYSTORE_PASSWORD", "mcp-test-password")
	server, workspace := testServer(t)

	created := structured(t, callTool(t, server, "create_app", `{"template":"simple","name":"McpApp","company":"Acme"}`))
	if created["path"] != "McpApp" || created["packageName"] != "com.acme.mcpapp" {
		t.Fatalf("create_app result = %v", created)
	}
	if _, err := os.Stat(filepath.Join(workspace, "McpApp", "tamk.config")); err != nil {
		t.Fatalf("project not created: %v", err)
	}
	if _, err := os.Stat(filepath.Join(workspace, "McpApp", "secret", "project.keystore")); err != nil {
		t.Fatalf("keystore not created: %v", err)
	}

	// Refuses to overwrite.
	again := callTool(t, server, "create_app", `{"template":"simple","name":"McpApp"}`)
	if text := toolErrorText(t, again); !strings.Contains(text, "already exists") {
		t.Errorf("second create error = %q", text)
	}

	listed := structured(t, callTool(t, server, "list_apps", `{}`))
	apps, _ := listed["apps"].([]interface{})
	if len(apps) != 1 {
		t.Fatalf("list_apps = %v", listed)
	}
	app, _ := apps[0].(map[string]interface{})
	if app["path"] != "McpApp" || app["template"] != "simple" {
		t.Errorf("listed app = %v", app)
	}

	lint := structured(t, callTool(t, server, "lint_app", `{"project":"McpApp"}`))
	if lint["project"] == nil {
		t.Errorf("lint result = %v", lint)
	}

	doctor := structured(t, callTool(t, server, "doctor", `{"project":"McpApp","no_probe":true}`))
	if doctor["schemaVersion"] == nil || doctor["checks"] == nil {
		t.Errorf("doctor result = %v", doctor)
	}

	libraries := structured(t, callTool(t, server, "list_libraries", `{}`))
	if libs, _ := libraries["libraries"].([]interface{}); len(libs) == 0 {
		t.Errorf("list_libraries is empty: %v", libraries)
	}
}

func TestCreateRefusesMissingDirectoryAndEscape(t *testing.T) {
	server, _ := testServer(t)
	missing := callTool(t, server, "create_app", `{"type":"console","name":"CliTool","directory":"nested"}`)
	if text := toolErrorText(t, missing); !strings.Contains(text, "does not exist") {
		t.Errorf("missing directory error = %q", text)
	}
	escape := callTool(t, server, "create_app", `{"type":"console","name":"CliTool","directory":"../outside"}`)
	if text := toolErrorText(t, escape); !strings.Contains(text, "escapes the workspace") {
		t.Errorf("escape error = %q", text)
	}
	analyze := callTool(t, server, "analyze_app", `{"path":"../../etc/passwd"}`)
	if text := toolErrorText(t, analyze); !strings.Contains(text, "escapes the workspace") {
		t.Errorf("analyze escape error = %q", text)
	}
}

func TestBuildRequiresEnvPassword(t *testing.T) {
	t.Setenv("TAMK_KEYSTORE_PASSWORD", "")
	server, _ := testServer(t)
	structured(t, callTool(t, server, "create_app", `{"template":"simple","name":"NoPass"}`))
	// Creation without the env var warns about the default.
	created := structured(t, callTool(t, server, "create_app", `{"template":"counter","name":"NoPass2"}`))
	if created["warning"] == nil {
		t.Errorf("create without env password did not warn: %v", created)
	}
	build := callTool(t, server, "build_app", `{"project":"NoPass"}`)
	text := toolErrorText(t, build)
	if !strings.Contains(text, "TAMK_KEYSTORE_PASSWORD") {
		t.Errorf("build without env password error = %q", text)
	}
}

func TestDeviceToolsFailHonestly(t *testing.T) {
	server, _ := testServer(t)
	// An invalid endpoint is refused before adb runs.
	connect := callTool(t, server, "adb_connect", `{"target":"not a host!!"}`)
	_ = toolErrorText(t, connect)
	// list_devices either lists (adb present) or errors with
	// guidance (adb absent); both are honest, a crash is not.
	devices := callTool(t, server, "list_devices", `{}`)
	if devices["isError"] != true {
		structured(t, devices)
	}
	// Install with no APK and no device names the real problem.
	structured(t, callTool(t, server, "create_app", `{"type":"console","name":"OnlyCli"}`))
	install := callTool(t, server, "install_app", `{"project":"OnlyCli"}`)
	if text := toolErrorText(t, install); !strings.Contains(text, "console") {
		t.Errorf("install console error = %q", text)
	}
}

func TestExportImportReport(t *testing.T) {
	t.Setenv("TAMK_KEYSTORE_PASSWORD", "mcp-test-password")
	server, workspace := testServer(t)
	structured(t, callTool(t, server, "create_app", `{"template":"simple","name":"Bridge"}`))
	exported := structured(t, callTool(t, server, "export_gradle", `{"project":"Bridge"}`))
	if exported["out"] != "Bridge-gradle" {
		t.Fatalf("export result = %v", exported)
	}
	if _, err := os.Stat(filepath.Join(workspace, "Bridge-gradle", "settings.gradle.kts")); err != nil {
		t.Fatalf("gradle export missing: %v", err)
	}
	report := structured(t, callTool(t, server, "import_gradle",
		`{"source":"Bridge-gradle","report_only":true}`))
	if report["importable"] != true {
		t.Errorf("import report = %v", report)
	}
	imported := structured(t, callTool(t, server, "import_gradle",
		`{"source":"Bridge-gradle","out":"BridgeBack","name":"BridgeBack"}`))
	if imported["path"] != "BridgeBack" {
		t.Errorf("import result = %v", imported)
	}
}

func TestScrubErrorRedactsEnvPassword(t *testing.T) {
	t.Setenv("TAMK_KEYSTORE_PASSWORD", "super-secret-value")
	message := scrubError(fmt.Errorf("signing failed with super-secret-value inside"))
	if strings.Contains(message, "super-secret-value") {
		t.Errorf("scrubError leaked the password: %q", message)
	}
}
