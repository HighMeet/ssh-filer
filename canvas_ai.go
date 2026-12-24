package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
)

type canvasAICard struct {
	ID        string   `json:"id"`
	Name      string   `json:"name"`
	Group     string   `json:"group"`
	Host      string   `json:"host"`
	User      string   `json:"user"`
	Port      int      `json:"port"`
	Dir       string   `json:"dir"`
	DstDir    string   `json:"dstDir"`
	Connected bool     `json:"connected"`
	Paths     []string `json:"paths"`
}

type canvasAIEdge struct {
	From string `json:"from"`
	To   string `json:"to"`
}

// handleCanvasAIPlan 根据自然语言与当前机器卡片列表生成多机传输拓扑计划；只返回计划，不执行传输。
func handleCanvasAIPlan(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Instruction string         `json:"instruction"`
		Cards       []canvasAICard `json:"cards"`
	}
	if err := decodeBody(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	req.Instruction = strings.TrimSpace(req.Instruction)
	if req.Instruction == "" || len(req.Instruction) > 2000 {
		writeErr(w, http.StatusBadRequest, "请用一句话描述传输目标（不超过 2000 字）")
		return
	}
	if len(req.Cards) == 0 || len(req.Cards) > 30 {
		writeErr(w, http.StatusBadRequest, "画布上需要有 1~30 台机器卡片")
		return
	}
	valid := map[string]canvasAICard{}
	summary := make([]map[string]any, 0, len(req.Cards))
	for _, c := range req.Cards {
		if c.ID == "" {
			continue
		}
		valid[c.ID] = c
		summary = append(summary, map[string]any{
			"id": c.ID, "name": c.Name, "group": c.Group, "host": c.Host,
			"user": c.User, "port": c.Port, "dir": c.Dir, "dstDir": c.DstDir,
			"connected": c.Connected, "paths": c.Paths,
		})
	}
	if len(valid) == 0 {
		writeErr(w, http.StatusBadRequest, "没有有效的机器卡片")
		return
	}
	cardJSON, _ := json.Marshal(summary)
	sys := `你是 SSH 文件侠客的多机传输路线编排助手。根据用户指令和给定的机器卡片列表，组织机器之间的有向连线并选择接收策略。只输出唯一 JSON（不要 Markdown、不要解释）：
{"name":"方案简称","reason":"一句话说明","sourceId":"机器id","targets":["机器id"],"receivers":["机器id"],"mode":"endpoint|all|selected","edges":[{"from":"机器id","to":"机器id"}]}
字段规则：
- sourceId 必须来自卡片 id，且必须已连接或用户明确指定。
- targets 必须是 1~5 个不同的 id，不能包含 sourceId，且优先选择已连接机器。
- edges 必须有向连接 sourceId 到每个 target（中间可经过其他卡片）；只使用给定 id；不能自连、重复或形成循环；最多 12 条边。
- mode："endpoint" 表示仅终点接收；"all" 表示沿途每台机器都接收；"selected" 表示终点接收且仅 receivers 中的中间节点额外接收。
- receivers 只能包含路径中间节点的 id，不能包含 sourceId 或 targets。
- 只能使用卡片里的 dir/dstDir/paths 信息；不要编造机器、目录或文件路径。
- 如果指令无法用现有卡片满足，返回 {"error":"中文原因"}。`
	userMsg := "机器卡片（JSON）：" + string(cardJSON) + "\n用户指令：" + req.Instruction
	content, err := callAIChat(loadAIConfig(), []chatMessage{
		{Role: "system", Content: sys},
		{Role: "user", Content: userMsg},
	}, 1000, 0.1)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	var raw struct {
		Error     string         `json:"error"`
		Name      string         `json:"name"`
		Reason    string         `json:"reason"`
		SourceID  string         `json:"sourceId"`
		Targets   []string       `json:"targets"`
		Receivers []string       `json:"receivers"`
		Mode      string         `json:"mode"`
		Edges     []canvasAIEdge `json:"edges"`
	}
	if err := json.Unmarshal([]byte(extractJSONObject(content)), &raw); err != nil {
		writeErr(w, http.StatusBadRequest, "AI 返回的路线不是有效 JSON，请简化描述后重试")
		return
	}
	if strings.TrimSpace(raw.Error) != "" {
		writeErr(w, http.StatusBadRequest, "AI 无法生成方案："+strings.TrimSpace(raw.Error))
		return
	}
	if _, ok := valid[raw.SourceID]; !ok {
		writeErr(w, http.StatusBadRequest, "AI 返回的起点不在当前机器卡片中")
		return
	}
	if raw.Mode != "endpoint" && raw.Mode != "all" && raw.Mode != "selected" {
		raw.Mode = "endpoint"
	}
	if len(raw.Targets) == 0 || len(raw.Targets) > 5 {
		writeErr(w, http.StatusBadRequest, "AI 返回的终点数量不合法")
		return
	}
	targetSeen := map[string]bool{}
	cleanTargets := make([]string, 0, len(raw.Targets))
	for _, id := range raw.Targets {
		if _, ok := valid[id]; !ok || id == raw.SourceID || targetSeen[id] {
			writeErr(w, http.StatusBadRequest, "AI 返回的终点不合法或重复")
			return
		}
		targetSeen[id] = true
		cleanTargets = append(cleanTargets, id)
	}
	if len(raw.Edges) == 0 || len(raw.Edges) > 12 {
		writeErr(w, http.StatusBadRequest, "AI 返回的连线数量不合法")
		return
	}
	edgeSeen := map[string]bool{}
	adj := map[string][]string{}
	cleanEdges := make([]canvasAIEdge, 0, len(raw.Edges))
	for _, e := range raw.Edges {
		if _, ok := valid[e.From]; !ok {
			writeErr(w, http.StatusBadRequest, "AI 返回的连线包含未知机器")
			return
		}
		if _, ok := valid[e.To]; !ok {
			writeErr(w, http.StatusBadRequest, "AI 返回的连线包含未知机器")
			return
		}
		if e.From == e.To {
			writeErr(w, http.StatusBadRequest, "AI 返回了自连接")
			return
		}
		key := e.From + ">" + e.To
		if edgeSeen[key] {
			continue
		}
		edgeSeen[key] = true
		adj[e.From] = append(adj[e.From], e.To)
		cleanEdges = append(cleanEdges, e)
	}
	// 校验无环
	color := map[string]int{}
	var hasCycle func(string) bool
	hasCycle = func(u string) bool {
		color[u] = 1
		for _, v := range adj[u] {
			if color[v] == 1 {
				return true
			}
			if color[v] == 0 && hasCycle(v) {
				return true
			}
		}
		color[u] = 2
		return false
	}
	for id := range valid {
		if color[id] == 0 && hasCycle(id) {
			writeErr(w, http.StatusBadRequest, "AI 返回的连线存在循环，请重试")
			return
		}
	}
	reachable := func(from, to string) bool {
		seen := map[string]bool{}
		stack := []string{from}
		for len(stack) > 0 {
			u := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			if u == to {
				return true
			}
			if seen[u] {
				continue
			}
			seen[u] = true
			stack = append(stack, adj[u]...)
		}
		return false
	}
	for _, t := range cleanTargets {
		if !reachable(raw.SourceID, t) {
			writeErr(w, http.StatusBadRequest, fmt.Sprintf("AI 返回的连线没有把起点连到终点 %s", valid[t].Name))
			return
		}
	}
	recvSeen := map[string]bool{}
	cleanReceivers := make([]string, 0, len(raw.Receivers))
	for _, id := range raw.Receivers {
		if _, ok := valid[id]; !ok || id == raw.SourceID || targetSeen[id] || recvSeen[id] {
			continue
		}
		recvSeen[id] = true
		cleanReceivers = append(cleanReceivers, id)
	}
	name := strings.TrimSpace(raw.Name)
	if name == "" {
		name = "AI 传输方案"
	}
	writeJSON(w, map[string]any{
		"name":      name,
		"reason":    strings.TrimSpace(raw.Reason),
		"sourceId":  raw.SourceID,
		"targetIds": cleanTargets,
		"receivers": cleanReceivers,
		"mode":      raw.Mode,
		"edges":     cleanEdges,
	})
}
