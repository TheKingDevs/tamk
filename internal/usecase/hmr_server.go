package usecase

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"

	"github.com/TheKingDevs/tamk/pkg/logger"
)

type HMRMessage struct {
	Type string `json:"type"`
}

// hmrClient is one connected page. Writes (broadcasts and the
// keepalive ping) serialize through mu: gorilla/websocket allows
// only one concurrent writer per connection.
type hmrClient struct {
	conn *websocket.Conn
	mu   sync.Mutex
}

func (c *hmrClient) writeMessage(data []byte) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	_ = c.conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
	return c.conn.WriteMessage(websocket.TextMessage, data)
}

func (c *hmrClient) ping() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.conn.WriteControl(websocket.PingMessage, nil, time.Now().Add(5*time.Second))
}

type HMRServer struct {
	clients   map[*websocket.Conn]*hmrClient
	mu        sync.RWMutex
	upgrader  websocket.Upgrader
	assetsDir string
	// Keepalive timing for this server's connections. Fields, not
	// package variables: a test shortening them must not race the
	// handler goroutines still reading the old values.
	pingInterval time.Duration
	readTimeout  time.Duration
}

// Keepalive timing. The read deadline alone killed every idle
// client after 90s: nothing ever sent a ping, so no pong ever
// extended it, and HMR silently died during any pause in editing.
// The server now pings each client well inside the deadline; a
// client that stops answering pongs still times out and is dropped.
const (
	hmrPingInterval = 30 * time.Second
	hmrReadTimeout  = 90 * time.Second
)

func NewHMRServer(assetsDir string) *HMRServer {
	return &HMRServer{
		clients:      make(map[*websocket.Conn]*hmrClient),
		assetsDir:    assetsDir,
		pingInterval: hmrPingInterval,
		readTimeout:  hmrReadTimeout,
		upgrader: websocket.Upgrader{
			CheckOrigin: checkLocalOrigin,
		},
	}
}

// checkLocalOrigin only accepts connections from the local machine: no
// Origin header (native clients), a file:// page, or an http(s) origin whose
// host is loopback. The HMR bridge connects from the app WebView or a local
// browser; a random website must not be able to open this socket.
func checkLocalOrigin(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if origin == "" || origin == "null" || strings.HasPrefix(origin, "file://") {
		return true
	}
	u, err := url.Parse(origin)
	if err != nil {
		return false
	}
	host := u.Hostname()
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

const maxHMRClients = 32

func (s *HMRServer) HandleWebSocket(w http.ResponseWriter, r *http.Request) {
	s.mu.RLock()
	full := len(s.clients) >= maxHMRClients
	s.mu.RUnlock()
	if full {
		http.Error(w, "too many HMR clients", http.StatusServiceUnavailable)
		return
	}

	conn, err := s.upgrader.Upgrade(w, r, nil)
	if err != nil {
		logger.Error(fmt.Sprintf("WebSocket upgrade failed: %v", err))
		return
	}
	conn.SetReadLimit(4096)
	_ = conn.SetReadDeadline(time.Now().Add(s.readTimeout))
	conn.SetPongHandler(func(string) error {
		return conn.SetReadDeadline(time.Now().Add(s.readTimeout))
	})

	client := &hmrClient{conn: conn}
	s.mu.Lock()
	s.clients[conn] = client
	count := len(s.clients)
	s.mu.Unlock()

	// Per-client ping ticker for the life of this connection.
	done := make(chan struct{})
	defer close(done)
	go func() {
		ticker := time.NewTicker(s.pingInterval)
		defer ticker.Stop()
		for {
			select {
			case <-done:
				return
			case <-ticker.C:
				if err := client.ping(); err != nil {
					_ = conn.Close() // unblock the read loop
					return
				}
			}
		}
	}()

	logger.Debug(fmt.Sprintf("HMR client connected, total: %d", count))

	defer func() {
		s.mu.Lock()
		delete(s.clients, conn)
		count := len(s.clients)
		s.mu.Unlock()
		conn.Close()
		logger.Debug(fmt.Sprintf("HMR client disconnected, total: %d", count))
	}()

	for {
		_, msg, err := conn.ReadMessage()
		if err != nil {
			break
		}
		var m HMRMessage
		if err := json.Unmarshal(msg, &m); err == nil {
			logger.Debug(fmt.Sprintf("HMR client message type: %s", m.Type))
		}
	}
}

func (s *HMRServer) SendReload() {
	s.broadcast(HMRMessage{Type: "reload"})
}

func (s *HMRServer) SendCSSUpdate(path string) {
	rel, err := filepath.Rel(s.assetsDir, path)
	if err != nil {
		rel = filepath.Base(path)
	}
	s.broadcast(map[string]any{
		"type":     "css-update",
		"filepath": rel,
	})
}

func (s *HMRServer) SendJSUpdate(path string) {
	rel, err := filepath.Rel(s.assetsDir, path)
	if err != nil {
		rel = filepath.Base(path)
	}
	s.broadcast(map[string]any{
		"type":     "js-update",
		"filepath": rel,
	})
}

func (s *HMRServer) SendHTMLUpdate(path string) {
	s.broadcast(HMRMessage{Type: "reload"})
}

func (s *HMRServer) broadcast(msg any) {
	data, err := json.Marshal(msg)
	if err != nil {
		return
	}

	// Snapshot under the lock, write outside it: one slow or dead client
	// must not block registration, ClientCount, or the file watcher.
	s.mu.RLock()
	clients := make([]*hmrClient, 0, len(s.clients))
	for _, client := range s.clients {
		clients = append(clients, client)
	}
	s.mu.RUnlock()

	for _, client := range clients {
		if err := client.writeMessage(data); err != nil {
			logger.Debug(fmt.Sprintf("HMR send failed: %v", err))
			client.conn.Close()
			s.mu.Lock()
			delete(s.clients, client.conn)
			s.mu.Unlock()
		}
	}
}

func (s *HMRServer) ClientCount() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.clients)
}

func (s *HMRServer) OnFileChanged(path string) {
	ext := strings.ToLower(filepath.Ext(path))
	switch ext {
	case ".css":
		s.SendCSSUpdate(path)
	case ".js":
		s.SendJSUpdate(path)
	case ".html", ".htm":
		s.SendHTMLUpdate(path)
	default:
		s.SendReload()
	}
}

// Close disconnects every client.
func (s *HMRServer) Close() {
	s.mu.Lock()
	clients := make([]*websocket.Conn, 0, len(s.clients))
	for conn := range s.clients {
		clients = append(clients, conn)
		delete(s.clients, conn)
	}
	s.mu.Unlock()
	for _, conn := range clients {
		_ = conn.Close()
	}
}
