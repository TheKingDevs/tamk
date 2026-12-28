package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/TheKingDevs/tamk/internal/config"
)

// testServer builds a server over a temp workspace with an
// isolated TAMK_HOME so registry/tool state never touches the
// developer's real one.
func testServer(t *testing.T) (*Server, string) {
	t.Helper()
	workspace := t.TempDir()
	t.Setenv("TAMK_HOME", filepath.Join(t.TempDir(), ".tamk"))
	server, err := New(NewDependencies(config.New()), workspace)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return server, workspace
}

const modernMeta = `"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientCapabilities":{}}`

// rpc drives the real stdio transport: lines in, decoded
// responses out, keyed by id. It fails the test if stdout carries
// anything that is not one JSON-RPC message per line.
func rpc(t *testing.T, server *Server, lines ...string) map[string]map[string]interface{} {
	t.Helper()
	in := strings.NewReader(strings.Join(lines, "\n") + "\n")
	var out strings.Builder
	done := make(chan error, 1)
	go func() { done <- server.Serve(context.Background(), in, &out) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Serve: %v", err)
		}
	case <-time.After(60 * time.Second):
		t.Fatal("Serve did not finish")
	}
	responses := map[string]map[string]interface{}{}
	scanner := bufio.NewScanner(strings.NewReader(out.String()))
	scanner.Buffer(make([]byte, 0, 64*1024), 4<<20)
	for scanner.Scan() {
		line := scanner.Text()
		var message map[string]interface{}
		if err := json.Unmarshal([]byte(line), &message); err != nil {
			t.Fatalf("stdout line is not JSON-RPC: %q", line)
		}
		if message["jsonrpc"] != "2.0" {
			t.Fatalf("stdout line lacks jsonrpc 2.0: %q", line)
		}
		id, _ := json.Marshal(message["id"])
		responses[string(id)] = message
	}
	return responses
}

func resultOf(t *testing.T, responses map[string]map[string]interface{}, id string) map[string]interface{} {
	t.Helper()
	message, ok := responses[id]
	if !ok {
		t.Fatalf("no response for id %s (got %v)", id, responses)
	}
	if errObj, present := message["error"]; present {
		t.Fatalf("id %s returned error: %v", id, errObj)
	}
	result, _ := message["result"].(map[string]interface{})
	if result == nil {
		t.Fatalf("id %s has no result object: %v", id, message)
	}
	return result
}

func errorOf(t *testing.T, responses map[string]map[string]interface{}, id string) map[string]interface{} {
	t.Helper()
	message, ok := responses[id]
	if !ok {
		t.Fatalf("no response for id %s (got %v)", id, responses)
	}
	errObj, _ := message["error"].(map[string]interface{})
	if errObj == nil {
		t.Fatalf("id %s has no error object: %v", id, message)
	}
	return errObj
}

func TestModernDiscoverAndToolsList(t *testing.T) {
	server, _ := testServer(t)
	responses := rpc(t, server,
		`{"jsonrpc":"2.0","id":1,"method":"server/discover","params":{`+modernMeta+`}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{`+modernMeta+`}}`,
	)
	discover := resultOf(t, responses, "1")
	if discover["resultType"] != "complete" {
		t.Errorf("discover resultType = %v", discover["resultType"])
	}
	versions, _ := discover["supportedVersions"].([]interface{})
	if len(versions) == 0 || versions[0] != ProtocolModern {
		t.Errorf("supportedVersions = %v", versions)
	}
	if discover["ttlMs"] == nil || discover["cacheScope"] == nil {
		t.Errorf("discover lacks cache hints: %v", discover)
	}
	meta, _ := discover["_meta"].(map[string]interface{})
	if meta["io.modelcontextprotocol/serverInfo"] == nil {
		t.Errorf("discover lacks serverInfo _meta: %v", discover)
	}

	list := resultOf(t, responses, "2")
	if list["ttlMs"] == nil || list["cacheScope"] == nil {
		t.Errorf("tools/list lacks cache hints: %v", list)
	}
	tools, _ := list["tools"].([]interface{})
	if len(tools) != 21 {
		t.Fatalf("tools/list returned %d tools, want 21", len(tools))
	}
	names := []string{}
	for _, raw := range tools {
		tool, _ := raw.(map[string]interface{})
		name, _ := tool["name"].(string)
		names = append(names, name)
		schema, _ := tool["inputSchema"].(map[string]interface{})
		if schema["type"] != "object" || schema["additionalProperties"] != false {
			t.Errorf("tool %s inputSchema is not a strict object: %v", name, schema)
		}
		if tool["annotations"] == nil || tool["description"] == "" {
			t.Errorf("tool %s lacks annotations or description", name)
		}
	}
	for i := 1; i < len(names); i++ {
		if names[i-1] >= names[i] {
			t.Fatalf("tools not in deterministic name order: %v", names)
		}
	}
	for _, want := range []string{"create_app", "build_app", "analyze_app", "list_apps", "list_templates", "install_app", "adb_connect", "list_devices", "preview_app", "list_previews", "scan_app"} {
		found := false
		for _, name := range names {
			if name == want {
				found = true
			}
		}
		if !found {
			t.Errorf("catalog is missing %s", want)
		}
	}
	// No tool may accept a password or a pairing code.
	for _, raw := range tools {
		tool, _ := raw.(map[string]interface{})
		schema, _ := tool["inputSchema"].(map[string]interface{})
		properties, _ := schema["properties"].(map[string]interface{})
		for prop := range properties {
			if strings.Contains(prop, "password") || strings.Contains(prop, "pair") || strings.Contains(prop, "code") {
				t.Errorf("tool %s exposes secret argument %q", tool["name"], prop)
			}
		}
	}
}

func TestModernValidation(t *testing.T) {
	server, _ := testServer(t)
	responses := rpc(t, server,
		// Missing _meta entirely, no handshake: invalid params.
		`{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`,
		// Unsupported modern version: -32022 with supported list.
		`{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{"_meta":{"io.modelcontextprotocol/protocolVersion":"2099-01-01","io.modelcontextprotocol/clientCapabilities":{}}}}`,
		// Version without capabilities: invalid params.
		`{"jsonrpc":"2.0","id":3,"method":"tools/list","params":{"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28"}}}`,
		// Unknown method.
		`{"jsonrpc":"2.0","id":4,"method":"resources/list","params":{`+modernMeta+`}}`,
		// initialize is gone in the modern revision.
		`{"jsonrpc":"2.0","id":5,"method":"initialize","params":{`+modernMeta+`}}`,
		// Batch.
		`[{"jsonrpc":"2.0","id":6,"method":"tools/list","params":{`+modernMeta+`}}]`,
		// Not JSON.
		`hello`,
		// Null id.
		`{"jsonrpc":"2.0","id":null,"method":"tools/list","params":{`+modernMeta+`}}`,
		// Fractional id.
		`{"jsonrpc":"2.0","id":1.5,"method":"tools/list","params":{`+modernMeta+`}}`,
	)
	if code := errorOf(t, responses, "1")["code"]; code != float64(codeInvalidParams) {
		t.Errorf("missing _meta code = %v", code)
	}
	unsupported := errorOf(t, responses, "2")
	if unsupported["code"] != float64(codeUnsupportedVersion) {
		t.Errorf("unsupported version code = %v", unsupported["code"])
	}
	data, _ := unsupported["data"].(map[string]interface{})
	if data["requested"] != "2099-01-01" || data["supported"] == nil {
		t.Errorf("unsupported version data = %v", data)
	}
	if code := errorOf(t, responses, "3")["code"]; code != float64(codeInvalidParams) {
		t.Errorf("missing capabilities code = %v", code)
	}
	if code := errorOf(t, responses, "4")["code"]; code != float64(codeMethodNotFound) {
		t.Errorf("unknown method code = %v", code)
	}
	if code := errorOf(t, responses, "5")["code"]; code != float64(codeMethodNotFound) {
		t.Errorf("modern initialize code = %v", code)
	}
	if code := errorOf(t, responses, "null")["code"]; code == nil {
		t.Errorf("batch/parse/null-id errors missing: %v", responses)
	}
}

func TestLegacyHandshake(t *testing.T) {
	server, _ := testServer(t)
	// Sequential transport: the handshake is stateful by design.
	in, inWriter := io.Pipe()
	out, outWriter := io.Pipe()
	go func() { _ = server.Serve(context.Background(), in, outWriter) }()
	reader := bufio.NewReader(out)
	send := func(line string) map[string]interface{} {
		t.Helper()
		if _, err := io.WriteString(inWriter, line+"\n"); err != nil {
			t.Fatalf("write: %v", err)
		}
		response, err := reader.ReadString('\n')
		if err != nil {
			t.Fatalf("read: %v", err)
		}
		var message map[string]interface{}
		if err := json.Unmarshal([]byte(response), &message); err != nil {
			t.Fatalf("response is not JSON: %q", response)
		}
		return message
	}

	// Before initialize, a plain request is refused.
	refused := send(`{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`)
	if refused["error"] == nil {
		t.Fatalf("tools/list before initialize was accepted: %v", refused)
	}
	init := send(`{"jsonrpc":"2.0","id":2,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"test","version":"1"}}}`)
	result, _ := init["result"].(map[string]interface{})
	if result["protocolVersion"] != "2025-06-18" {
		t.Fatalf("negotiated version = %v", result["protocolVersion"])
	}
	if result["resultType"] != nil {
		t.Errorf("legacy result carries modern resultType: %v", result)
	}
	if _, err := io.WriteString(inWriter, `{"jsonrpc":"2.0","method":"notifications/initialized"}`+"\n"); err != nil {
		t.Fatalf("write notification: %v", err)
	}
	// Give the notification a moment to land before the next
	// request; the transport handles messages concurrently.
	deadline := time.Now().Add(5 * time.Second)
	for {
		server.mu.Lock()
		ready := server.legacyState == legacyReady
		server.mu.Unlock()
		if ready || time.Now().After(deadline) {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	list := send(`{"jsonrpc":"2.0","id":3,"method":"tools/list","params":{}}`)
	listResult, _ := list["result"].(map[string]interface{})
	if listResult["tools"] == nil {
		t.Fatalf("legacy tools/list failed: %v", list)
	}
	if listResult["ttlMs"] != nil {
		t.Errorf("legacy tools/list carries modern cache hints: %v", listResult)
	}
	ping := send(`{"jsonrpc":"2.0","id":4,"method":"ping","params":{}}`)
	if ping["result"] == nil {
		t.Fatalf("legacy ping failed: %v", ping)
	}
	_ = inWriter.Close()
}

func TestToolCallValidationAndErrors(t *testing.T) {
	server, _ := testServer(t)
	call := func(id, name, arguments string) string {
		return `{"jsonrpc":"2.0","id":` + id + `,"method":"tools/call","params":{"name":"` + name + `","arguments":` + arguments + `,` + modernMeta + `}}`
	}
	responses := rpc(t, server,
		call("1", "nope", `{}`),
		call("2", "list_apps", `{"bogus":1}`),
		call("3", "list_apps", `{"limit":"many"}`),
		call("4", "analyze_app", `{}`),
		call("5", "create_app", `{"template":"simple","password":"secret123"}`),
		call("6", "list_templates", `{}`),
	)
	if code := errorOf(t, responses, "1")["code"]; code != float64(codeInvalidParams) {
		t.Errorf("unknown tool code = %v", code)
	}
	for _, id := range []string{"2", "3", "4", "5"} {
		result := resultOf(t, responses, id)
		if result["isError"] != true {
			t.Errorf("id %s should be an isError tool result: %v", id, result)
		}
	}
	// The rejected password argument must not be echoed back.
	content, _ := resultOf(t, responses, "5")["content"].([]interface{})
	text, _ := content[0].(map[string]interface{})["text"].(string)
	if strings.Contains(text, "secret123") {
		t.Errorf("error echoed the secret argument: %q", text)
	}
	ok := resultOf(t, responses, "6")
	if ok["isError"] != false || ok["structuredContent"] == nil {
		t.Errorf("list_templates result = %v", ok)
	}
}

func TestOversizedMessageResynchronizes(t *testing.T) {
	server, _ := testServer(t)
	big := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"list_apps","arguments":{"pad":"` +
		strings.Repeat("x", maxMessageBytes) + `"}}}` + "\n"
	in := strings.NewReader(big +
		`{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{` + modernMeta + `}}` + "\n")
	var out strings.Builder
	if err := server.Serve(context.Background(), in, &out); err != nil {
		t.Fatalf("Serve: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 2 {
		t.Fatalf("got %d response lines, want 2: %q", len(lines), out.String())
	}
	var first, second map[string]interface{}
	_ = json.Unmarshal([]byte(lines[0]), &first)
	_ = json.Unmarshal([]byte(lines[1]), &second)
	if first["error"] == nil {
		t.Errorf("oversized message was not refused: %v", first)
	}
	if second["result"] == nil {
		t.Errorf("stream did not resynchronize: %v", second)
	}
}

func TestWorkspaceConfinement(t *testing.T) {
	server, workspace := testServer(t)
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(workspace, "escape")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	for _, path := range []string{
		"../outside", "a/../../outside", outside,
		"escape", "escape/new-project", filepath.Join(outside, "passwd"),
	} {
		if _, err := server.workspace.resolve(path); err == nil {
			t.Errorf("resolve(%q) escaped the workspace", path)
		}
	}
	for _, path := range []string{".", "app", "nested/app", filepath.Join(workspace, "app")} {
		resolved, err := server.workspace.resolve(path)
		if err != nil {
			t.Errorf("resolve(%q): %v", path, err)
		}
		if !server.workspace.contains(resolved) {
			t.Errorf("resolve(%q) = %q outside root", path, resolved)
		}
	}
	if _, err := New(NewDependencies(config.New()), filepath.Join(workspace, "missing")); err == nil {
		t.Error("New accepted a missing workspace")
	}
}
