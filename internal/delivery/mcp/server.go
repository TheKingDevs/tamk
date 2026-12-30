// Package mcp is the Model Context Protocol delivery adapter: a
// stdio JSON-RPC server that exposes tamk's use cases as MCP tools
// for AI clients. It is a transport, not a second implementation:
// every tool calls the same use cases the CLI calls, confined to
// one workspace root chosen when the server starts.
//
// Protocol: revision 2026-07-28 (stateless; every request carries
// its protocol version and client capabilities in params._meta,
// server/discover replaces the handshake) plus the legacy
// initialize handshake of revisions 2025-11-25 and earlier, so
// older hosts keep working against the same tool catalog. The
// adapter is hand-rolled on the standard library on purpose: the
// binary stays self-contained, no dependency enters go.mod, and
// the Gecko line mirrors the same wire behavior without waiting
// for an SDK port.
package mcp

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/TheKingDevs/tamk/internal/config"
	"github.com/TheKingDevs/tamk/pkg/logger"
)

// Protocol revisions this server speaks. The modern revision is
// stateless; the legacy ones negotiate through initialize.
const (
	ProtocolModern = "2026-07-28"
)

// legacyProtocols are the handshake revisions accepted by
// initialize, newest first. An unknown requested revision is
// answered with the newest legacy revision, per the legacy
// negotiation rule: the client then decides whether to continue.
var legacyProtocols = []string{"2025-11-25", "2025-06-18", "2025-03-26", "2024-11-05"}

// supportedProtocols lists every revision, modern first, for
// server/discover and version errors.
func supportedProtocols() []string {
	out := []string{ProtocolModern}
	return append(out, legacyProtocols...)
}

// maxMessageBytes caps one JSON-RPC line. Tool arguments are small
// (paths, names, options); a megabyte is generous headroom and
// keeps a broken or hostile host from exhausting memory on a
// phone.
const maxMessageBytes = 1 << 20

// JSON-RPC and MCP error codes used by this server.
const (
	codeParseError         = -32700
	codeInvalidRequest     = -32600
	codeMethodNotFound     = -32601
	codeInvalidParams      = -32602
	codeInternalError      = -32603
	codeUnsupportedVersion = -32022
)

// Server is one MCP stdio session. Configuration (workspace,
// dependencies, tool catalog) is fixed at start; the only mutable
// state is the legacy handshake progress and the in-flight request
// registry used for cancellation, both guarded by mu.
type Server struct {
	deps      Dependencies
	workspace *workspace
	tools     []toolDef
	byName    map[string]*toolDef

	mu          sync.Mutex
	serialMu    sync.Mutex // serializes build/install/launch tool calls
	legacyState int        // 0 = no handshake, 1 = initialize answered, 2 = initialized
	inflight    map[string]context.CancelFunc
	writeMu     sync.Mutex
	out         io.Writer
}

const (
	legacyNone = iota
	legacyInitialized
	legacyReady
)

// New builds a server over deps, confined to workspaceRoot (which
// must exist and be a directory). The root is resolved through
// symlinks once here; every tool path is checked against the
// resolved root.
func New(deps Dependencies, workspaceRoot string) (*Server, error) {
	ws, err := newWorkspace(workspaceRoot)
	if err != nil {
		return nil, err
	}
	s := &Server{
		deps:      deps,
		workspace: ws,
		inflight:  map[string]context.CancelFunc{},
	}
	s.tools = s.catalog()
	sort.Slice(s.tools, func(i, j int) bool { return s.tools[i].Name < s.tools[j].Name })
	s.byName = make(map[string]*toolDef, len(s.tools))
	for i := range s.tools {
		s.byName[s.tools[i].Name] = &s.tools[i]
	}
	return s, nil
}

// Workspace returns the resolved workspace root.
func (s *Server) Workspace() string { return s.workspace.root }

// Serve runs the stdio transport until EOF or ctx cancellation:
// one JSON-RPC message per line in, one per line out, nothing
// else on stdout ever. Requests are handled concurrently so a
// long build does not block list_devices; writes are serialized.
// A line above the size cap is answered with a parse error and
// the stream resynchronizes at the next newline.
func (s *Server) Serve(ctx context.Context, in io.Reader, out io.Writer) error {
	s.out = out
	reader := bufio.NewReaderSize(in, 64*1024)
	var wg sync.WaitGroup
	for {
		line, tooLong, err := readLine(reader, maxMessageBytes)
		if len(line) > 0 || tooLong {
			if tooLong {
				s.writeError(nil, codeParseError, "message exceeds the 1 MiB limit", nil)
			} else if trimmed := strings.TrimSpace(string(line)); trimmed != "" {
				if isHandshakeMessage(trimmed) {
					// Notifications and initialize are handled in
					// order, in the read loop: a legacy client that
					// pipelines initialize + notifications/initialized
					// + a request must not race its own handshake.
					s.handle(ctx, []byte(trimmed))
				} else {
					wg.Add(1)
					go func() {
						defer wg.Done()
						s.handle(ctx, []byte(trimmed))
					}()
				}
			}
		}
		if err != nil {
			break
		}
		if ctx.Err() != nil {
			break
		}
	}
	wg.Wait()
	return nil
}

// isHandshakeMessage peeks at the envelope: notifications (no
// id) and initialize are cheap and order-sensitive, everything
// else may run concurrently.
func isHandshakeMessage(line string) bool {
	var peek struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
	}
	if err := json.Unmarshal([]byte(line), &peek); err != nil {
		return false
	}
	return len(peek.ID) == 0 || peek.Method == "initialize"
}

// readLine reads one newline-terminated line with a hard cap. It
// returns the line without the terminator; when the line exceeds
// the cap it drains to the next newline and reports tooLong with
// no content, so one oversized message cannot wedge the stream.
func readLine(reader *bufio.Reader, limit int) ([]byte, bool, error) {
	var buf []byte
	tooLong := false
	for {
		chunk, err := reader.ReadSlice('\n')
		if !tooLong {
			if len(buf)+len(chunk) > limit {
				tooLong = true
				buf = nil
			} else {
				buf = append(buf, chunk...)
			}
		}
		switch err {
		case nil:
			return trimLineEnding(buf), tooLong, nil
		case bufio.ErrBufferFull:
			continue
		default: // io.EOF or a real read error: deliver what we have
			return trimLineEnding(buf), tooLong, err
		}
	}
}

func trimLineEnding(line []byte) []byte {
	line = []byte(strings.TrimSuffix(string(line), "\n"))
	return []byte(strings.TrimSuffix(string(line), "\r"))
}

// rpcRequest is the JSON-RPC envelope. ID stays raw so string and
// integer ids round-trip exactly; a missing ID marks a
// notification, which is never answered.
type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
}

func (r *rpcRequest) isNotification() bool { return len(r.ID) == 0 }

// validID accepts a non-null string or integer id, per JSON-RPC
// and the MCP profile of it (fractional numbers are refused).
func validID(raw json.RawMessage) bool {
	if len(raw) == 0 || string(raw) == "null" {
		return false
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return true
	}
	var n json.Number
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.UseNumber()
	if dec.Decode(&n) != nil {
		return false
	}
	_, err := n.Int64()
	return err == nil
}

// handle processes one message. Every failure mode answers in
// JSON-RPC terms; a panic in a tool handler becomes an internal
// error for that request, never a dead server.
func (s *Server) handle(ctx context.Context, line []byte) {
	defer func() {
		if recovered := recover(); recovered != nil {
			logger.Error(fmt.Sprintf("mcp: recovered from a handler panic: %v", recovered))
		}
	}()
	if len(line) > 0 && line[0] == '[' {
		// Batches were removed from MCP in revision 2025-06-18 and
		// never existed in the modern revision.
		s.writeError(nil, codeInvalidRequest, "JSON-RPC batches are not part of MCP; send one message per line", nil)
		return
	}
	var req rpcRequest
	if err := json.Unmarshal(line, &req); err != nil {
		s.writeError(nil, codeParseError, "parse error: "+err.Error(), nil)
		return
	}
	if req.JSONRPC != "2.0" || req.Method == "" {
		if !req.isNotification() {
			s.writeError(req.ID, codeInvalidRequest, "invalid request: jsonrpc must be \"2.0\" and method is required", nil)
		}
		return
	}
	if req.isNotification() {
		s.handleNotification(req)
		return
	}
	if !validID(req.ID) {
		s.writeError(nil, codeInvalidRequest, "invalid request: id must be a string or an integer", nil)
		return
	}

	params := map[string]json.RawMessage{}
	if len(req.Params) > 0 && string(req.Params) != "null" {
		if err := json.Unmarshal(req.Params, &params); err != nil {
			s.writeError(req.ID, codeInvalidParams, "invalid params: params must be an object", nil)
			return
		}
	}

	modern, rpcErr := s.classify(req.Method, params)
	if rpcErr != nil {
		s.writeError(req.ID, rpcErr.code, rpcErr.message, rpcErr.data)
		return
	}

	reqCtx, cancel := context.WithCancel(ctx)
	key := string(req.ID)
	s.mu.Lock()
	s.inflight[key] = cancel
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.inflight, key)
		s.mu.Unlock()
		cancel()
	}()

	result, rpcErr := s.dispatch(reqCtx, req.Method, params, modern)
	if rpcErr != nil {
		s.writeError(req.ID, rpcErr.code, rpcErr.message, rpcErr.data)
		return
	}
	if modern {
		result["resultType"] = "complete"
		meta, _ := result["_meta"].(map[string]interface{})
		if meta == nil {
			meta = map[string]interface{}{}
		}
		meta["io.modelcontextprotocol/serverInfo"] = serverInfo()
		result["_meta"] = meta
	}
	s.writeResult(req.ID, result)
}

// classify decides whether a request speaks the modern stateless
// revision or the legacy handshake, validating the modern _meta
// contract. A request carrying modern metadata is modern; an
// initialize request is legacy; anything else before a legacy
// handshake, without modern metadata, is malformed in both eras
// and refused with invalid params naming what is missing.
func (s *Server) classify(method string, params map[string]json.RawMessage) (bool, *rpcError) {
	meta := map[string]json.RawMessage{}
	if raw, ok := params["_meta"]; ok {
		_ = json.Unmarshal(raw, &meta)
	}
	versionRaw, hasVersion := meta["io.modelcontextprotocol/protocolVersion"]
	if hasVersion {
		var version string
		if json.Unmarshal(versionRaw, &version) != nil || version == "" {
			return false, &rpcError{codeInvalidParams, "invalid params: io.modelcontextprotocol/protocolVersion must be a string", nil}
		}
		if version != ProtocolModern {
			return false, &rpcError{codeUnsupportedVersion,
				fmt.Sprintf("unsupported protocol version %q", version),
				map[string]interface{}{"requested": version, "supported": supportedProtocols()}}
		}
		capsRaw, hasCaps := meta["io.modelcontextprotocol/clientCapabilities"]
		var caps map[string]json.RawMessage
		if !hasCaps || json.Unmarshal(capsRaw, &caps) != nil || caps == nil {
			return false, &rpcError{codeInvalidParams, "invalid params: io.modelcontextprotocol/clientCapabilities (an object, possibly empty) is required on every modern request", nil}
		}
		return true, nil
	}
	if method == "initialize" {
		return false, nil
	}
	s.mu.Lock()
	state := s.legacyState
	s.mu.Unlock()
	if state == legacyReady {
		return false, nil
	}
	if method == "server/discover" {
		return false, &rpcError{codeInvalidParams, "invalid params: server/discover is a modern request and must carry params._meta with io.modelcontextprotocol/protocolVersion and io.modelcontextprotocol/clientCapabilities", nil}
	}
	return false, &rpcError{codeInvalidParams, "invalid params: request carries no modern _meta and no legacy initialize handshake completed; send params._meta with io.modelcontextprotocol/protocolVersion \"" + ProtocolModern + "\" and io.modelcontextprotocol/clientCapabilities, or open with initialize", nil}
}

func (s *Server) handleNotification(req rpcRequest) {
	switch req.Method {
	case "notifications/initialized":
		s.mu.Lock()
		if s.legacyState == legacyInitialized {
			s.legacyState = legacyReady
		}
		s.mu.Unlock()
	case "notifications/cancelled": //nolint:misspell // protocol method name, spelled by the MCP spec
		var params struct {
			RequestID json.RawMessage `json:"requestId"`
		}
		if json.Unmarshal(req.Params, &params) == nil && len(params.RequestID) > 0 {
			s.mu.Lock()
			cancel := s.inflight[string(params.RequestID)]
			s.mu.Unlock()
			if cancel != nil {
				cancel()
			}
		}
	default:
		// Unknown notifications are ignored by definition.
	}
}

type rpcError struct {
	code    int
	message string
	data    interface{}
}

func (s *Server) dispatch(ctx context.Context, method string, params map[string]json.RawMessage, modern bool) (map[string]interface{}, *rpcError) {
	switch method {
	case "server/discover":
		if !modern {
			return nil, &rpcError{codeMethodNotFound, "server/discover exists only in the modern revision; legacy clients use initialize", nil}
		}
		return map[string]interface{}{
			"supportedVersions": supportedProtocols(),
			"capabilities":      serverCapabilities(),
			"instructions":      serverInstructions,
			"ttlMs":             3600000,
			"cacheScope":        "private",
		}, nil
	case "initialize":
		if modern {
			return nil, &rpcError{codeMethodNotFound, "initialize was removed in revision " + ProtocolModern + "; use server/discover", nil}
		}
		return s.initialize(params)
	case "ping":
		// Legacy liveness probe; removed in the modern revision,
		// where server/discover serves the purpose.
		if modern {
			return nil, &rpcError{codeMethodNotFound, "ping was removed in revision " + ProtocolModern + "; use server/discover", nil}
		}
		return map[string]interface{}{}, nil
	case "tools/list":
		return s.listTools(params, modern)
	case "tools/call":
		return s.callTool(ctx, params)
	default:
		return nil, &rpcError{codeMethodNotFound, fmt.Sprintf("method not found: %s (this server offers tools only)", method), nil}
	}
}

func (s *Server) initialize(params map[string]json.RawMessage) (map[string]interface{}, *rpcError) {
	var requested string
	if raw, ok := params["protocolVersion"]; ok {
		_ = json.Unmarshal(raw, &requested)
	}
	negotiated := legacyProtocols[0]
	for _, version := range legacyProtocols {
		if version == requested {
			negotiated = version
			break
		}
	}
	s.mu.Lock()
	s.legacyState = legacyInitialized
	s.mu.Unlock()
	return map[string]interface{}{
		"protocolVersion": negotiated,
		"capabilities":    serverCapabilities(),
		"serverInfo":      serverInfo(),
		"instructions":    serverInstructions,
	}, nil
}

func serverInfo() map[string]interface{} {
	return map[string]interface{}{
		keyName:   "tamk",
		"title":   "T.A.M.K — Toolkit for Android Management and Compilation",
		"version": config.DisplayVersion(),
	}
}

func serverCapabilities() map[string]interface{} {
	return map[string]interface{}{
		"tools": map[string]interface{}{"listChanged": false},
	}
}

const serverInstructions = "tamk builds Android apps (XML, Compose, WebApp, console) without Gradle. " +
	"All paths are relative to the workspace root the server was started with and cannot escape it. " +
	"Start with list_templates and list_apps; create_app makes a project, build_app compiles a signed APK/AAB, " +
	"analyze_app inspects a package, doctor reports machine health. The keystore password is never a tool " +
	"argument: it comes from the TAMK_KEYSTORE_PASSWORD environment variable of the server process, and " +
	"without it create_app falls back to the well-known default password with a warning in the result."

// listTools returns the catalog in deterministic (name) order.
// Pagination cursors are accepted and validated; the catalog fits
// one page, so nextCursor is never emitted.
func (s *Server) listTools(params map[string]json.RawMessage, modern bool) (map[string]interface{}, *rpcError) {
	if raw, ok := params["cursor"]; ok && string(raw) != "null" {
		var cursor string
		if json.Unmarshal(raw, &cursor) != nil {
			return nil, &rpcError{codeInvalidParams, "invalid params: cursor must be a string", nil}
		}
		if cursor != "" {
			return nil, &rpcError{codeInvalidParams, "invalid params: unknown cursor (the tool catalog fits one page)", nil}
		}
	}
	tools := make([]interface{}, 0, len(s.tools))
	for i := range s.tools {
		tools = append(tools, s.tools[i].descriptor())
	}
	result := map[string]interface{}{"tools": tools}
	if modern {
		result["ttlMs"] = 300000
		result["cacheScope"] = "private"
	}
	return result, nil
}

// callTool runs one tool. An unknown tool or malformed params are
// JSON-RPC errors; a tool that ran and failed (bad path, build
// error, no device) is a normal result with isError true, so the
// model can read the reason and correct itself.
func (s *Server) callTool(ctx context.Context, params map[string]json.RawMessage) (map[string]interface{}, *rpcError) {
	var name string
	if raw, ok := params[keyName]; !ok || json.Unmarshal(raw, &name) != nil || name == "" {
		return nil, &rpcError{codeInvalidParams, "invalid params: tools/call requires a tool name", nil}
	}
	tool := s.byName[name]
	if tool == nil {
		return nil, &rpcError{codeInvalidParams, fmt.Sprintf("unknown tool %q; call tools/list for the catalog", name), nil}
	}
	args := map[string]interface{}{}
	if raw, ok := params["arguments"]; ok && string(raw) != "null" {
		dec := json.NewDecoder(strings.NewReader(string(raw)))
		dec.UseNumber()
		if err := dec.Decode(&args); err != nil || args == nil {
			return nil, &rpcError{codeInvalidParams, "invalid params: arguments must be an object", nil}
		}
	}
	if err := validateArgs(tool, args); err != nil {
		return toolErrorResult(err.Error()), nil
	}

	toolCtx := ctx
	if tool.timeout > 0 {
		var cancel context.CancelFunc
		toolCtx, cancel = context.WithTimeout(ctx, tool.timeout)
		defer cancel()
	}
	if tool.serial {
		// Builds, installs and launches share device/build state;
		// one at a time keeps the phone responsive and results
		// attributable. The build governor inside the use case
		// still applies across processes.
		s.serialMu.Lock()
		defer s.serialMu.Unlock()
	}

	structured, text, err := tool.run(s, toolCtx, args)
	if err != nil {
		return toolErrorResult(scrubError(err)), nil
	}
	var imagePNG []byte
	if image, ok := structured.(imageToolResult); ok {
		structured = image.Structured
		imagePNG = image.PNG
	}
	if text == "" {
		data, _ := json.Marshal(structured)
		text = string(data)
	}
	content := []interface{}{
		map[string]interface{}{keyType: "text", "text": text},
	}
	if len(imagePNG) > 0 {
		content = append(content, map[string]interface{}{
			keyType:    "image",
			"data":     base64.StdEncoding.EncodeToString(imagePNG),
			"mimeType": "image/png",
		})
	}
	result := map[string]interface{}{
		"content": content,
		"isError": false,
	}
	if structured != nil {
		result["structuredContent"] = structured
	}
	return result, nil
}

func toolErrorResult(message string) map[string]interface{} {
	return map[string]interface{}{
		"content": []interface{}{
			map[string]interface{}{keyType: "text", "text": message},
		},
		"isError": true,
	}
}

// scrubError keeps the server environment's keystore password out
// of tool results even if a lower layer echoes it in an error.
func scrubError(err error) string {
	message := err.Error()
	if secret := keystorePasswordFromEnv(); secret != "" {
		message = strings.ReplaceAll(message, secret, "[redacted]")
	}
	return message
}

func (s *Server) writeResult(id json.RawMessage, result map[string]interface{}) {
	s.write(map[string]interface{}{
		"jsonrpc": "2.0",
		"id":      id,
		"result":  result,
	})
}

func (s *Server) writeError(id json.RawMessage, code int, message string, data interface{}) {
	if len(id) == 0 {
		id = json.RawMessage("null")
	}
	errorObject := map[string]interface{}{"code": code, "message": message}
	if data != nil {
		errorObject["data"] = data
	}
	s.write(map[string]interface{}{
		"jsonrpc": "2.0",
		"id":      id,
		"error":   errorObject,
	})
}

// write emits one message as one line. stdout carries JSON-RPC
// and nothing else; a failed write means the host went away and
// is only worth a stderr note.
func (s *Server) write(message map[string]interface{}) {
	data, err := json.Marshal(message)
	if err != nil {
		logger.Error(fmt.Sprintf("mcp: could not encode a response: %v", err))
		return
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if _, err := s.out.Write(append(data, '\n')); err != nil {
		logger.Debug(fmt.Sprintf("mcp: host closed the stream: %v", err))
	}
}

// toolTimeout bounds one tool call. Builds get the same ceiling
// the build use case enforces internally; device operations are
// short; reads are shortest.
func toolTimeout(kind string) time.Duration {
	switch kind {
	case "build":
		return 31 * time.Minute
	case "device":
		return 5 * time.Minute
	default:
		return 2 * time.Minute
	}
}
