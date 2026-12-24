package main

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"strings"
	"sync"

	"github.com/pion/turn/v5"
)

// rdICEServer 是浏览器/被控端共用的 ICE 服务器配置（STUN/TURN）。
type rdICEServer struct {
	URLs       []string `json:"urls"`
	Username   string   `json:"username,omitempty"`
	Credential string   `json:"credential,omitempty"`
}

var (
	rdIceMu      sync.RWMutex
	rdIceBrowser []rdICEServer
	rdIceAgent   []rdICEServer
	rdTurnServer *turn.Server
)

func envOr(key, def string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return def
}

func rdSplitCSV(s string) []string {
	var out []string
	for _, part := range strings.Split(s, ",") {
		part = strings.TrimSpace(part)
		if part != "" {
			out = append(out, part)
		}
	}
	return out
}

// rdOutboundIPv4 探测本机默认路由出口 IPv4，用于内置 TURN 中继公布可被远端访问的地址。
func rdOutboundIPv4() string {
	if conn, err := net.Dial("udp4", "8.8.8.8:80"); err == nil {
		defer conn.Close()
		if ua, ok := conn.LocalAddr().(*net.UDPAddr); ok && ua.IP != nil && !ua.IP.IsLoopback() {
			return ua.IP.String()
		}
	}
	addrs, _ := net.InterfaceAddrs()
	for _, a := range addrs {
		if ipn, ok := a.(*net.IPNet); ok && !ipn.IP.IsLoopback() {
			if ip4 := ipn.IP.To4(); ip4 != nil {
				return ip4.String()
			}
		}
	}
	return "127.0.0.1"
}

// rdSetupNetwork 组装 STUN/TURN 配置（可选内置 TURN 中继），供被控端与浏览器共享。
func rdSetupNetwork(stunCSV, turnCSV, turnUser, turnPass, turnListen, turnPublicIP string) {
	var browser, agent []rdICEServer
	if stuns := rdSplitCSV(stunCSV); len(stuns) > 0 {
		s := rdICEServer{URLs: stuns}
		browser = append(browser, s)
		agent = append(agent, s)
	}
	if turns := rdSplitCSV(turnCSV); len(turns) > 0 {
		s := rdICEServer{URLs: turns, Username: strings.TrimSpace(turnUser), Credential: turnPass}
		browser = append(browser, s)
		agent = append(agent, s)
	}
	if strings.TrimSpace(turnListen) != "" {
		publicIP := strings.TrimSpace(turnPublicIP)
		if publicIP == "" {
			publicIP = rdOutboundIPv4()
		}
		user, pass := strings.TrimSpace(turnUser), turnPass
		if user == "" || pass == "" {
			// 内置中继使用每个进程随机的凭据，仅通过受 SSH 保护的会话分发
			user = "fb" + randomID()[:8]
			pass = randomID()[:16]
		}
		if err := rdStartBuiltinTURN(turnListen, publicIP, user, pass); err != nil {
			fmt.Fprintf(os.Stderr, "内置 TURN 中继启动失败（%s）：%v\n", turnListen, err)
		} else {
			host, port, err := net.SplitHostPort(turnListen)
			if err != nil || port == "" {
				_ = host
				port = "3478"
			}
			publicURL := fmt.Sprintf("turn:%s:%s?transport=udp", publicIP, port)
			agent = append(agent, rdICEServer{URLs: []string{publicURL}, Username: user, Credential: pass})
			browserURLs := []string{publicURL}
			if publicIP != "127.0.0.1" {
				browserURLs = append(browserURLs, fmt.Sprintf("turn:127.0.0.1:%s?transport=udp", port))
			}
			browser = append(browser, rdICEServer{URLs: browserURLs, Username: user, Credential: pass})
			fmt.Printf("内置 TURN 中继已启动: udp %s，公布地址 %s，媒体中继端口由系统自动分配\n", turnListen, publicIP)
		}
	}
	rdIceMu.Lock()
	rdIceBrowser = browser
	rdIceAgent = agent
	rdIceMu.Unlock()
}

func rdStartBuiltinTURN(listen, publicIP, user, pass string) error {
	pc, err := net.ListenPacket("udp4", listen)
	if err != nil {
		return err
	}
	realm := "filebridge"
	key := turn.GenerateAuthKey(user, realm, pass)
	srv, err := turn.NewServer(turn.ServerConfig{
		Realm: realm,
		AuthHandler: func(ra *turn.RequestAttributes) (string, []byte, bool) {
			if ra.Username == user {
				return user, key, true
			}
			return "", nil, false
		},
		PacketConnConfigs: []turn.PacketConnConfig{{
			PacketConn: pc,
			RelayAddressGenerator: &turn.RelayAddressGeneratorStatic{
				RelayAddress: net.ParseIP(publicIP),
				Address:      "0.0.0.0",
			},
		}},
	})
	if err != nil {
		_ = pc.Close()
		return err
	}
	rdTurnServer = srv
	return nil
}

func rdBrowserICEServers() []rdICEServer {
	rdIceMu.RLock()
	defer rdIceMu.RUnlock()
	out := make([]rdICEServer, len(rdIceBrowser))
	copy(out, rdIceBrowser)
	return out
}

func rdAgentICEEnv() string {
	rdIceMu.RLock()
	servers := rdIceAgent
	rdIceMu.RUnlock()
	if len(servers) == 0 {
		return ""
	}
	b, err := json.Marshal(servers)
	if err != nil {
		return ""
	}
	return base64.StdEncoding.EncodeToString(b)
}

// rdLoadAgentICEServers 从环境变量读取服务端分发的 ICE 配置。
func rdLoadAgentICEServers() []rdICEServer {
	raw := strings.TrimSpace(os.Getenv("FILEBRIDGE_RD_ICE"))
	if raw == "" {
		return nil
	}
	data, err := base64.StdEncoding.DecodeString(raw)
	if err != nil {
		data = []byte(raw)
	}
	var out []rdICEServer
	if json.Unmarshal(data, &out) != nil {
		return nil
	}
	return out
}
