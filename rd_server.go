package main

import (
	"crypto/subtle"
	"encoding/json"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

// 远程桌面：常驻 Agent 主动连接服务端注册上线，浏览器再通过服务端信令与 Agent 建立 WebRTC 直连。
// 服务端只负责 Agent 注册、会话信令与 WebSocket 中继兜底，不再通过 SSH 探测、上传或启动被控端。

const rdAgentTokenEnv = "FILEBRIDGE_RD_AGENT_TOKEN"

type rdAgentMeta struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Host     string `json:"host"`
	Display  string `json:"display"`
	Version  string `json:"version"`
	Arch     string `json:"arch"`
	FFmpeg   bool   `json:"ffmpeg"`
}

type rdHubAgent struct {
	client      *rdAgentClient
	meta        rdAgentMeta
	connectedAt time.Time
}

type rdAgentHub struct {
	mu     sync.Mutex
	token  string
	agents map[string]*rdHubAgent
}

func newRDAgentHub(token string) *rdAgentHub {
	return &rdAgentHub{token: token, agents: map[string]*rdHubAgent{}}
}

func rdSanitizeAgentID(s string) string {
	s = strings.TrimSpace(s)
	if len(s) > 96 {
		s = s[:96]
	}
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_', r == '.', r == '@', r == ':':
			b.WriteRune(r)
		}
	}
	return b.String()
}

func (h *rdAgentHub) validToken(r *http.Request) bool {
	got := strings.TrimSpace(r.URL.Query().Get("token"))
	if got == "" {
		got = strings.TrimSpace(r.Header.Get("X-Agent-Token"))
	}
	if got == "" {
		auth := strings.TrimSpace(r.Header.Get("Authorization"))
		if strings.HasPrefix(strings.ToLower(auth), "bearer ") {
			got = strings.TrimSpace(auth[7:])
		}
	}
	if got == "" || h.token == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(got), []byte(h.token)) == 1
}

type rdAgentClient struct {
	hub         *rdAgentHub
	conn        *websocket.Conn
	writeMu     sync.Mutex
	connectedAt time.Time
	closeOnce   sync.Once

	linkMu  sync.Mutex
	browser *rdBrowserLink
}

func (c *rdAgentClient) write(mt int, data []byte) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	_ = c.conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
	return c.conn.WriteMessage(mt, data)
}

func (c *rdAgentClient) writeJSON(v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return c.write(websocket.TextMessage, b)
}

func (c *rdAgentClient) close() {
	c.closeOnce.Do(func() { _ = c.conn.Close() })
}

func (c *rdAgentClient) setBrowser(l *rdBrowserLink) *rdBrowserLink {
	c.linkMu.Lock()
	old := c.browser
	c.browser = l
	c.linkMu.Unlock()
	return old
}

func (c *rdAgentClient) currentBrowser() *rdBrowserLink {
	c.linkMu.Lock()
	defer c.linkMu.Unlock()
	return c.browser
}

func (c *rdAgentClient) clearBrowser(l *rdBrowserLink) bool {
	c.linkMu.Lock()
	defer c.linkMu.Unlock()
	if c.browser != l {
		return false
	}
	c.browser = nil
	return true
}

func (c *rdAgentClient) takeBrowser() *rdBrowserLink {
	c.linkMu.Lock()
	defer c.linkMu.Unlock()
	b := c.browser
	c.browser = nil
	return b
}

type rdBrowserLink struct {
	id        string
	ws        *websocket.Conn
	writer    *rdWSWriter
	closeOnce sync.Once
}

func (l *rdBrowserLink) close() {
	l.closeOnce.Do(func() { _ = l.ws.Close() })
}

// rdDaemonMsg 是 Agent 守护进程与服务端之间的 WebSocket 文本消息。
type rdDaemonMsg struct {
	Type    string          `json:"type"` // register / worker / worker_exit / session / browser
	ID      string          `json:"id"`
	Name    string          `json:"name"`
	Host    string          `json:"host"`
	Display string          `json:"display"`
	Version string          `json:"version"`
	Arch    string          `json:"arch"`
	FFmpeg  bool            `json:"ffmpeg"`
	Payload json.RawMessage `json:"payload"`
	Error   string          `json:"error"`
}

var rdUpgrader = websocket.Upgrader{
	ReadBufferSize:  4096,
	WriteBufferSize: 128 * 1024,
	CheckOrigin:     func(r *http.Request) bool { return true },
}

type rdWSWriter struct {
	mu sync.Mutex
	ws *websocket.Conn
}

func (w *rdWSWriter) write(mt int, data []byte) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	_ = w.ws.SetWriteDeadline(time.Now().Add(10 * time.Second))
	return w.ws.WriteMessage(mt, data)
}

func (w *rdWSWriter) text(b []byte) error   { return w.write(websocket.TextMessage, b) }
func (w *rdWSWriter) binary(b []byte) error { return w.write(websocket.BinaryMessage, b) }

func (w *rdWSWriter) json(v any) {
	b, err := json.Marshal(v)
	if err != nil {
		return
	}
	_ = w.text(b)
}

func (h *rdAgentHub) putAgent(client *rdAgentClient, meta rdAgentMeta) *rdHubAgent {
	h.mu.Lock()
	defer h.mu.Unlock()
	old := h.agents[meta.ID]
	h.agents[meta.ID] = &rdHubAgent{client: client, meta: meta, connectedAt: client.connectedAt}
	return old
}

func (h *rdAgentHub) removeAgent(client *rdAgentClient, id string) {
	h.mu.Lock()
	if a, ok := h.agents[id]; ok && a.client == client {
		delete(h.agents, id)
	}
	h.mu.Unlock()
	if b := client.takeBrowser(); b != nil {
		b.writer.json(map[string]any{"type": "error", "message": "常驻 Agent 已离线或重新连接"})
		b.close()
	}
}

func (h *rdAgentHub) getAgent(id string) *rdAgentClient {
	h.mu.Lock()
	defer h.mu.Unlock()
	if a, ok := h.agents[id]; ok {
		return a.client
	}
	return nil
}

// handleAgentWS 接收常驻 Agent 的出站 WebSocket 连接。
func (h *rdAgentHub) handleAgentWS(w http.ResponseWriter, r *http.Request) {
	if !h.validToken(r) {
		writeErr(w, http.StatusUnauthorized, "Agent 连接令牌无效")
		return
	}
	ws, err := rdUpgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	ws.SetReadLimit(64 << 20)
	client := &rdAgentClient{hub: h, conn: ws, connectedAt: time.Now()}
	registered := false
	agentID := ""
	defer func() {
		client.close()
		if registered {
			h.removeAgent(client, agentID)
		}
	}()

	for {
		mt, data, err := ws.ReadMessage()
		if err != nil {
			return
		}
		switch mt {
		case websocket.TextMessage:
			var msg rdDaemonMsg
			if json.Unmarshal(data, &msg) != nil {
				continue
			}
			switch msg.Type {
			case "register":
				if registered {
					continue
				}
				id := rdSanitizeAgentID(msg.ID)
				if id == "" {
					id = "agent-" + randomID()[:8]
				}
				name := strings.TrimSpace(msg.Name)
				if name == "" {
					name = id
				}
				host := strings.TrimSpace(msg.Host)
				if host == "" {
					host = id
				}
				meta := rdAgentMeta{
					ID:      id,
					Name:    name,
					Host:    host,
					Display: strings.TrimSpace(msg.Display),
					Version: strings.TrimSpace(msg.Version),
					Arch:    strings.TrimSpace(msg.Arch),
					FFmpeg:  msg.FFmpeg,
				}
				old := h.putAgent(client, meta)
				if old != nil && old.client != client {
					if b := old.client.takeBrowser(); b != nil {
						b.writer.json(map[string]any{"type": "error", "message": "该 Agent 已重新连接，当前会话已重置"})
						b.close()
					}
					old.client.close()
				}
				registered = true
				agentID = id
				_ = client.writeJSON(map[string]any{
					"type":       "registered",
					"agentId":    id,
					"iceServers": rdBrowserICEServers(),
				})
			case "worker":
				if b := client.currentBrowser(); b != nil && len(msg.Payload) > 0 {
					_ = b.writer.text(msg.Payload)
				}
			case "worker_exit":
				if b := client.takeBrowser(); b != nil {
					text := strings.TrimSpace(msg.Error)
					if text == "" {
						text = "远端桌面已结束"
					}
					b.writer.json(map[string]any{"type": "error", "message": text})
					b.close()
				}
			}
		case websocket.BinaryMessage:
			if b := client.currentBrowser(); b != nil {
				_ = b.writer.binary(data)
			}
		}
	}
}

// handleRDWS 将浏览器连接到指定常驻 Agent；浏览器消息原样包装后转发给 Agent。
func (h *rdAgentHub) handleBrowserWS(w http.ResponseWriter, r *http.Request) {
	ws, err := rdUpgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	writer := &rdWSWriter{ws: ws}
	defer ws.Close()
	agentID := strings.TrimSpace(r.URL.Query().Get("agent"))
	agent := h.getAgent(agentID)
	if agent == nil {
		writer.json(map[string]any{"type": "error", "message": "Agent 不在线或不存在，请先在被控端启动常驻 Agent"})
		return
	}
	link := &rdBrowserLink{id: randomID(), ws: ws, writer: writer}
	if old := agent.setBrowser(link); old != nil {
		old.writer.json(map[string]any{"type": "error", "message": "该 Agent 已在其他窗口建立连接"})
		old.close()
	}
	if err := agent.writeJSON(map[string]any{
		"type":    "session",
		"action":  "start",
		"session": link.id,
		"ice":     rdAgentICEEnv(),
	}); err != nil {
		agent.clearBrowser(link)
		writer.json(map[string]any{"type": "error", "message": "常驻 Agent 连接已断开"})
		return
	}
	defer func() {
		if agent.clearBrowser(link) {
			_ = agent.writeJSON(map[string]any{"type": "session", "action": "stop", "session": link.id})
		}
		link.close()
	}()

	ws.SetReadLimit(1 << 20)
	for {
		mt, data, err := ws.ReadMessage()
		if err != nil {
			return
		}
		if mt != websocket.TextMessage {
			continue
		}
		var probe struct {
			Type string          `json:"type"`
			T    json.RawMessage `json:"t"`
		}
		if json.Unmarshal(data, &probe) != nil {
			continue
		}
		switch probe.Type {
		case "ping":
			writer.json(map[string]any{"type": "pong", "t": probe.T})
		case "input", "control", "quality", "rtc", "clipboard":
			env, _ := json.Marshal(map[string]any{
				"type":    "browser",
				"payload": json.RawMessage(data),
			})
			if err := agent.write(websocket.TextMessage, env); err != nil {
				writer.json(map[string]any{"type": "error", "message": "常驻 Agent 连接已断开"})
				return
			}
		}
	}
}

// handleRDAgents 列出当前在线的常驻 Agent 以及接入令牌，供页面对接。
func (h *rdAgentHub) handleRDAgents(w http.ResponseWriter, r *http.Request) {
	type agentItem struct {
		ID          string `json:"id"`
		Name        string `json:"name"`
		Host        string `json:"host"`
		Display     string `json:"display"`
		Version     string `json:"version"`
		Arch        string `json:"arch"`
		FFmpeg      bool   `json:"ffmpeg"`
		ConnectedAt int64  `json:"connectedAt"`
		Busy        bool   `json:"busy"`
	}
	type pair struct {
		item  agentItem
		agent *rdAgentClient
	}
	h.mu.Lock()
	pairs := make([]pair, 0, len(h.agents))
	for _, a := range h.agents {
		pairs = append(pairs, pair{
			item: agentItem{
				ID:          a.meta.ID,
				Name:        a.meta.Name,
				Host:        a.meta.Host,
				Display:     a.meta.Display,
				Version:     a.meta.Version,
				Arch:        a.meta.Arch,
				FFmpeg:      a.meta.FFmpeg,
				ConnectedAt: a.connectedAt.Unix(),
			},
			agent: a.client,
		})
	}
	h.mu.Unlock()
	items := make([]agentItem, 0, len(pairs))
	for _, p := range pairs {
		p.item.Busy = p.agent.currentBrowser() != nil
		items = append(items, p.item)
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].Name == items[j].Name {
			return items[i].ID < items[j].ID
		}
		return items[i].Name < items[j].Name
	})
	writeJSON(w, map[string]any{
		"ok":         true,
		"agents":     items,
		"token":      h.token,
		"iceServers": rdBrowserICEServers(),
	})
}
