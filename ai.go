package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/pkg/sftp"
)

type AIConfig struct {
	Provider        string `json:"provider"` // openai（OpenAI 兼容接口）| ollama（本地/内网，OpenAI 兼容端点）
	BaseURL         string `json:"baseUrl"`
	Model           string `json:"model"`
	APIKey          string `json:"apiKey"`
	DisableThinking bool   `json:"disableThinking"` // 关闭混合推理模型的深度思考，避免推理耗尽输出 token 导致空内容
	UpdatedAt       int64  `json:"updatedAt"`
}

func aiConfigPath() string {
	return filepath.Join(appConfigDir(), "ai_config.json")
}

func defaultBaseURL(provider string) string {
	if provider == "ollama" {
		return "http://127.0.0.1:11434/v1"
	}
	return "https://api.openai.com/v1"
}

func loadAIConfig() AIConfig {
	cfg := AIConfig{Provider: "openai", BaseURL: defaultBaseURL("openai"), DisableThinking: true}
	b, err := os.ReadFile(aiConfigPath())
	if err == nil {
		_ = json.Unmarshal(b, &cfg)
	}
	if cfg.Provider != "ollama" {
		cfg.Provider = "openai"
	}
	if strings.TrimSpace(cfg.BaseURL) == "" {
		cfg.BaseURL = defaultBaseURL(cfg.Provider)
	}
	return cfg
}

func saveAIConfig(cfg AIConfig) error {
	p := aiConfigPath()
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	cfg.UpdatedAt = nowUnix()
	b, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}

func maskAPIKey(k string) string {
	if k == "" {
		return ""
	}
	if len(k) <= 8 {
		return "已保存"
	}
	return k[:3] + "***" + k[len(k)-4:]
}

func aiConfigView(cfg AIConfig) map[string]any {
	return map[string]any{
		"provider":        cfg.Provider,
		"baseUrl":         cfg.BaseURL,
		"model":           cfg.Model,
		"disableThinking": cfg.DisableThinking,
		"hasKey":          cfg.APIKey != "",
		"keyHint":         maskAPIKey(cfg.APIKey),
		"updatedAt":       cfg.UpdatedAt,
	}
}

func validateAIConfig(cfg AIConfig) error {
	if strings.TrimSpace(cfg.Model) == "" {
		return fmt.Errorf("请填写模型名称")
	}
	base := strings.TrimSpace(cfg.BaseURL)
	if !strings.HasPrefix(base, "http://") && !strings.HasPrefix(base, "https://") {
		return fmt.Errorf("Base URL 必须以 http:// 或 https:// 开头")
	}
	if cfg.Provider != "openai" && cfg.Provider != "ollama" {
		return fmt.Errorf("不支持的模型服务类型")
	}
	return nil
}

func handleAIConfig(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		writeJSON(w, aiConfigView(loadAIConfig()))
		return
	}
	var req struct {
		Provider        string `json:"provider"`
		BaseURL         string `json:"baseUrl"`
		Model           string `json:"model"`
		APIKey          string `json:"apiKey"`
		ClearKey        bool   `json:"clearKey"`
		DisableThinking *bool  `json:"disableThinking"`
	}
	if err := decodeBody(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	cfg := loadAIConfig()
	if req.Provider == "openai" || req.Provider == "ollama" {
		if req.Provider != cfg.Provider {
			oldDefault := defaultBaseURL(cfg.Provider)
			if strings.TrimSpace(req.BaseURL) == "" || strings.TrimRight(cfg.BaseURL, "/") == strings.TrimRight(oldDefault, "/") {
				cfg.BaseURL = defaultBaseURL(req.Provider)
			}
		}
		cfg.Provider = req.Provider
	}
	if strings.TrimSpace(req.BaseURL) != "" {
		cfg.BaseURL = strings.TrimSpace(req.BaseURL)
	}
	cfg.Model = strings.TrimSpace(req.Model)
	if req.DisableThinking != nil {
		cfg.DisableThinking = *req.DisableThinking
	}
	if req.ClearKey {
		cfg.APIKey = ""
	}
	if strings.TrimSpace(req.APIKey) != "" {
		cfg.APIKey = strings.TrimSpace(req.APIKey)
	}
	if err := validateAIConfig(cfg); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := saveAIConfig(cfg); err != nil {
		writeErr(w, http.StatusInternalServerError, "保存 AI 设置失败："+err.Error())
		return
	}
	writeJSON(w, aiConfigView(loadAIConfig()))
}

func normalizeChatURL(base string) string {
	b := strings.TrimRight(strings.TrimSpace(base), "/")
	if strings.HasSuffix(b, "/chat/completions") {
		return b
	}
	if strings.HasSuffix(b, "/v1") || strings.Contains(b, "/v1/") {
		return b + "/chat/completions"
	}
	return b + "/v1/chat/completions"
}

type chatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type chatCompletionResponse struct {
	Choices []struct {
		Message struct {
			Content          string `json:"content"`
			ReasoningContent string `json:"reasoning_content"`
		} `json:"message"`
		FinishReason string `json:"finish_reason"`
	} `json:"choices"`
	Response string `json:"response"`
	Error    *struct {
		Message string `json:"message"`
	} `json:"error"`
}

// modelSupportsThinkingSwitch 判断模型是否为支持 thinking 开关的混合推理模型（如 deepseek-flash）。
func modelSupportsThinkingSwitch(cfg AIConfig) bool {
	base := strings.ToLower(cfg.BaseURL)
	model := strings.ToLower(cfg.Model)
	keys := []string{"deepseek", "reasoner", "thinking", "qwq", "r1"}
	for _, k := range keys {
		if strings.Contains(base, k) || strings.Contains(model, k) {
			return true
		}
	}
	return false
}

func interpretCompletion(status int, raw []byte, parsed chatCompletionResponse) (string, string, string, error) {
	if status < 200 || status >= 300 {
		msg := strings.TrimSpace(string(raw))
		if parsed.Error != nil && parsed.Error.Message != "" {
			msg = parsed.Error.Message
		}
		if len(msg) > 400 {
			msg = msg[:400] + "…"
		}
		return "", "", "", fmt.Errorf("模型服务返回 %d：%s", status, msg)
	}
	if parsed.Error != nil && parsed.Error.Message != "" {
		return "", "", "", fmt.Errorf("模型返回错误：%s", parsed.Error.Message)
	}
	content := ""
	finish := ""
	reasoning := ""
	if len(parsed.Choices) > 0 {
		content = parsed.Choices[0].Message.Content
		reasoning = parsed.Choices[0].Message.ReasoningContent
		finish = parsed.Choices[0].FinishReason
	}
	if strings.TrimSpace(content) == "" && parsed.Response != "" {
		content = parsed.Response
	}
	return strings.TrimSpace(content), finish, strings.TrimSpace(reasoning), nil
}

// callAIChat 调用 OpenAI 兼容的 /chat/completions（云端或 Ollama 均可）。
func callAIChat(cfg AIConfig, messages []chatMessage, maxTokens int, temperature float64) (string, error) {
	if err := validateAIConfig(cfg); err != nil {
		return "", err
	}
	if cfg.Provider == "openai" && strings.TrimSpace(cfg.APIKey) == "" {
		return "", fmt.Errorf("请先在 AI 设置中填写 API Key（本地 Ollama 可切换为 Ollama 类型后不填 Key）")
	}
	if maxTokens <= 0 {
		maxTokens = 1200
	}
	if maxTokens > 8192 {
		maxTokens = 8192
	}
	client := &http.Client{Timeout: 120 * time.Second}

	send := func(tokens int, disableThinking bool) (int, []byte, chatCompletionResponse, error) {
		payload := map[string]any{
			"model":       cfg.Model,
			"messages":    messages,
			"stream":      false,
			"max_tokens":  tokens,
			"temperature": temperature,
		}
		if disableThinking {
			payload["thinking"] = map[string]string{"type": "disabled"}
		}
		body, err := json.Marshal(payload)
		if err != nil {
			return 0, nil, chatCompletionResponse{}, err
		}
		req, err := http.NewRequest(http.MethodPost, normalizeChatURL(cfg.BaseURL), bytes.NewReader(body))
		if err != nil {
			return 0, nil, chatCompletionResponse{}, fmt.Errorf("模型接口地址不合法：%w", err)
		}
		req.Header.Set("Content-Type", "application/json")
		if cfg.APIKey != "" {
			req.Header.Set("Authorization", "Bearer "+cfg.APIKey)
		}
		resp, err := client.Do(req)
		if err != nil {
			return 0, nil, chatCompletionResponse{}, fmt.Errorf("调用模型失败：%w", err)
		}
		defer resp.Body.Close()
		raw, err := io.ReadAll(io.LimitReader(resp.Body, 2*1024*1024))
		if err != nil {
			return resp.StatusCode, raw, chatCompletionResponse{}, fmt.Errorf("读取模型响应失败：%w", err)
		}
		var parsed chatCompletionResponse
		_ = json.Unmarshal(raw, &parsed)
		return resp.StatusCode, raw, parsed, nil
	}

	// 混合推理模型（如 deepseek-flash）默认关闭深度思考，避免推理 token 耗尽预算导致 content 为空
	wantDisable := cfg.DisableThinking && cfg.Provider == "openai" && modelSupportsThinkingSwitch(cfg)
	status, raw, parsed, err := send(maxTokens, wantDisable)
	if err != nil {
		return "", err
	}
	// 部分兼容端点不认识 thinking 字段时自动去掉后重试一次
	if status == http.StatusBadRequest && wantDisable {
		low := strings.ToLower(string(raw))
		if strings.Contains(low, "thinking") || strings.Contains(low, "unknown") || strings.Contains(low, "unrecognized") || strings.Contains(low, "extra") {
			status, raw, parsed, err = send(maxTokens, false)
			if err != nil {
				return "", err
			}
		}
	}
	content, finish, reasoning, err := interpretCompletion(status, raw, parsed)
	if err != nil {
		return "", err
	}
	// 推理把输出预算全部用完时，扩大预算再试一次
	if content == "" && finish == "length" && maxTokens < 8192 {
		nextTokens := maxTokens * 4
		if nextTokens < 2048 {
			nextTokens = 2048
		}
		if nextTokens > 8192 {
			nextTokens = 8192
		}
		if st2, raw2, parsed2, err2 := send(nextTokens, wantDisable); err2 == nil {
			if c2, f2, r2, err3 := interpretCompletion(st2, raw2, parsed2); err3 == nil {
				if c2 != "" {
					return c2, nil
				}
				content, finish, reasoning = c2, f2, r2
			}
		}
	}
	if content == "" {
		if reasoning != "" {
			return "", fmt.Errorf("模型返回了空内容（思考过程消耗了全部输出预算，finish_reason=%s；请在 AI 设置中开启“关闭深度思考/推理”或更换非推理模型）", finish)
		}
		if finish == "length" {
			return "", fmt.Errorf("模型返回了空内容（finish_reason=length，输出 token 上限过小）")
		}
		return "", fmt.Errorf("模型返回了空内容")
	}
	return content, nil
}

func handleAIChat(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Messages    []chatMessage `json:"messages"`
		MaxTokens   int           `json:"maxTokens"`
		Temperature *float64      `json:"temperature"`
	}
	if err := decodeBody(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	if len(req.Messages) == 0 || len(req.Messages) > 30 {
		writeErr(w, http.StatusBadRequest, "消息数量不合法")
		return
	}
	total := 0
	for _, m := range req.Messages {
		if m.Role != "system" && m.Role != "user" && m.Role != "assistant" {
			writeErr(w, http.StatusBadRequest, "消息角色不合法")
			return
		}
		total += len(m.Content)
	}
	if total > 200*1024 {
		writeErr(w, http.StatusBadRequest, "内容过长（上限约 200KB）")
		return
	}
	temp := 0.2
	if req.Temperature != nil {
		temp = *req.Temperature
		if temp < 0 {
			temp = 0
		}
		if temp > 2 {
			temp = 2
		}
	}
	content, err := callAIChat(loadAIConfig(), req.Messages, req.MaxTokens, temp)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, map[string]any{"content": content})
}

func handleAITest(w http.ResponseWriter, r *http.Request) {
	content, err := callAIChat(loadAIConfig(), []chatMessage{{Role: "user", Content: "只回复 OK"}}, 16, 0)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, map[string]any{"ok": true, "reply": content})
}

func extractJSONObject(s string) string {
	s = strings.TrimSpace(s)
	start := strings.Index(s, "{")
	end := strings.LastIndex(s, "}")
	if start >= 0 && end > start {
		return s[start : end+1]
	}
	return s
}

// ---------- AI 文件助手：自然语言生成传输计划 ----------

func handleAIPlanTransfer(w http.ResponseWriter, r *http.Request) {
	var req struct {
		SidSrc      string `json:"sidSrc"`
		SidDst      string `json:"sidDst"`
		SrcDir      string `json:"srcDir"`
		DstDir      string `json:"dstDir"`
		Instruction string `json:"instruction"`
	}
	if err := decodeBody(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	req.Instruction = strings.TrimSpace(req.Instruction)
	if req.Instruction == "" || len(req.Instruction) > 2000 {
		writeErr(w, http.StatusBadRequest, "请描述传输需求（不超过 2000 字）")
		return
	}
	srcSess, err := getSession(req.SidSrc)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "左侧会话无效："+err.Error())
		return
	}
	dstSess, err := getSession(req.SidDst)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "右侧会话无效："+err.Error())
		return
	}
	srcDir := srcSess.resolve(req.SrcDir)
	dstDir := dstSess.resolve(req.DstDir)
	if fi, err := srcSess.sftpClient.Stat(srcDir); err != nil || !fi.IsDir() {
		writeErr(w, http.StatusBadRequest, "源目录不存在或不是目录："+srcDir)
		return
	}
	if fi, err := dstSess.sftpClient.Stat(dstDir); err != nil || !fi.IsDir() {
		writeErr(w, http.StatusBadRequest, "目标目录不存在或不是目录："+dstDir)
		return
	}
	entries, err := srcSess.sftpClient.ReadDir(srcDir)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "读取源目录失败："+err.Error())
		return
	}
	type entryInfo struct {
		Name  string `json:"name"`
		IsDir bool   `json:"isDir"`
		Size  int64  `json:"size"`
	}
	names := []entryInfo{}
	for _, e := range entries {
		if len(names) >= 200 {
			break
		}
		names = append(names, entryInfo{Name: e.Name(), IsDir: e.IsDir(), Size: e.Size()})
	}
	nameJSON, _ := json.Marshal(names)
	systemPrompt := `你是 SSH 文件传输助手。根据用户的中文指令，从给定的源目录条目中选出要传输的项目，并输出唯一的 JSON 对象（不要 Markdown 代码块、不要解释文字）。
JSON 字段：
{"paths":["源目录中的名称、相对路径或通配符，也可为绝对路径"],"conflict":"overwrite|skip|rename","concurrency":4,"resume":true,"incremental":false,"verify":false,"compress":false,"excludes":["*.tmp"],"limitKBps":0,"move":false,"mirror":false,"reason":"简短中文说明"}
规则：paths 必须来自给出的条目或能匹配它们的通配符；未提及的选项使用温和默认值（overwrite/resume=true、其他 false、limitKBps=0）；只有用户明确要求“镜像/与源一致/清理目标多余文件”才设置 mirror=true；只有明确要求“传输后删除源/移动”才设置 move=true；verify 仅在用户要求校验时开启；compress 仅在大批小文件或用户要求压缩时开启。`
	userMsg := "源目录：" + srcDir + "\n目标目录：" + dstDir + "\n源目录条目(JSON)：" + string(nameJSON) + "\n用户指令：" + req.Instruction
	content, err := callAIChat(loadAIConfig(), []chatMessage{
		{Role: "system", Content: systemPrompt},
		{Role: "user", Content: userMsg},
	}, 800, 0.1)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	var raw struct {
		Paths       []string `json:"paths"`
		Conflict    string   `json:"conflict"`
		Concurrency int      `json:"concurrency"`
		Resume      *bool    `json:"resume"`
		Incremental bool     `json:"incremental"`
		Verify      bool     `json:"verify"`
		Compress    bool     `json:"compress"`
		Excludes    []string `json:"excludes"`
		LimitKBps   int      `json:"limitKBps"`
		Move        bool     `json:"move"`
		Mirror      bool     `json:"mirror"`
		Reason      string   `json:"reason"`
	}
	if err := json.Unmarshal([]byte(extractJSONObject(content)), &raw); err != nil {
		writeErr(w, http.StatusBadRequest, "AI 返回的计划不是有效 JSON，请简化描述后重试")
		return
	}
	conflict := strings.ToLower(strings.TrimSpace(raw.Conflict))
	if conflict != "overwrite" && conflict != "skip" && conflict != "rename" {
		conflict = "overwrite"
	}
	if raw.Mirror {
		conflict = "overwrite"
	}
	concurrency := raw.Concurrency
	if concurrency < 1 {
		concurrency = 4
	}
	if concurrency > 8 {
		concurrency = 8
	}
	resume := true
	if raw.Resume != nil {
		resume = *raw.Resume
	}
	limit := raw.LimitKBps
	if limit < 0 {
		limit = 0
	}
	if limit > 1024*1024 {
		limit = 1024 * 1024
	}
	excludes := []string{}
	for _, ex := range raw.Excludes {
		ex = strings.TrimSpace(ex)
		if ex != "" && len(ex) <= 200 {
			excludes = append(excludes, ex)
		}
		if len(excludes) >= 100 {
			break
		}
	}
	// 解析并校验路径：通配符在当前源目录展开，相对路径限定在源目录下
	seen := map[string]bool{}
	resolved := []string{}
	addResolved := func(p string) {
		if p == "" || seen[p] || len(resolved) >= 100 {
			return
		}
		seen[p] = true
		resolved = append(resolved, p)
	}
	for _, rawPath := range raw.Paths {
		rawPath = strings.TrimSpace(rawPath)
		if rawPath == "" || len(rawPath) > 500 {
			continue
		}
		if strings.ContainsAny(rawPath, "*?[") && !path.IsAbs(rawPath) {
			for _, e := range entries {
				if ok, _ := path.Match(rawPath, e.Name()); ok {
					addResolved(path.Join(srcDir, e.Name()))
				}
			}
			continue
		}
		var abs string
		if path.IsAbs(rawPath) {
			abs = path.Clean(rawPath)
		} else {
			abs = path.Clean(path.Join(srcDir, rawPath))
			if abs != srcDir && !strings.HasPrefix(abs, strings.TrimRight(srcDir, "/")+"/") {
				writeErr(w, http.StatusBadRequest, "AI 计划的路径超出源目录范围："+rawPath)
				return
			}
		}
		if abs == "/" || abs == srcDir {
			writeErr(w, http.StatusBadRequest, "AI 计划不能直接传输根目录或源目录本身："+rawPath)
			return
		}
		if _, err := srcSess.sftpClient.Stat(abs); err != nil {
			writeErr(w, http.StatusBadRequest, "AI 计划的源路径不存在："+rawPath)
			return
		}
		addResolved(abs)
	}
	if len(resolved) == 0 {
		writeErr(w, http.StatusBadRequest, "AI 没有选出有效的源文件，请换一种更具体的描述")
		return
	}
	reason := strings.TrimSpace(raw.Reason)
	if len(reason) > 500 {
		reason = reason[:500]
	}
	writeJSON(w, map[string]any{
		"plan": map[string]any{
			"srcDir":      srcDir,
			"dstDir":      dstDir,
			"paths":       resolved,
			"conflict":    conflict,
			"concurrency": concurrency,
			"resume":      resume,
			"incremental": raw.Incremental,
			"verify":      raw.Verify,
			"compress":    raw.Compress,
			"excludes":    excludes,
			"limitKBps":   limit,
			"move":        raw.Move,
			"mirror":      raw.Mirror,
			"reason":      reason,
		},
	})
}

// ---------- 两端目录对比 ----------

type diffNode struct {
	IsDir   bool  `json:"isDir"`
	Size    int64 `json:"size"`
	ModTime int64 `json:"modTime"`
}

type diffItem struct {
	Rel     string `json:"rel"`
	IsDir   bool   `json:"isDir"`
	Size    int64  `json:"size"`
	ModTime int64  `json:"modTime"`
}

func walkDiffTree(c *sftp.Client, root string, max int) (map[string]diffNode, bool) {
	out := map[string]diffNode{}
	truncated := false
	type frame struct {
		abs string
		rel string
	}
	stack := []frame{{abs: root, rel: ""}}
	for len(stack) > 0 {
		f := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		entries, err := c.ReadDir(f.abs)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if len(out) >= max {
				truncated = true
				return out, truncated
			}
			rel := e.Name()
			if f.rel != "" {
				rel = f.rel + "/" + e.Name()
			}
			isDir := e.IsDir()
			out[rel] = diffNode{IsDir: isDir, Size: e.Size(), ModTime: e.ModTime().Unix()}
			if isDir {
				stack = append(stack, frame{abs: path.Join(f.abs, e.Name()), rel: rel})
			}
		}
	}
	return out, truncated
}

func handleDiff(w http.ResponseWriter, r *http.Request) {
	var req struct {
		SidSrc string `json:"sidSrc"`
		SrcDir string `json:"srcDir"`
		SidDst string `json:"sidDst"`
		DstDir string `json:"dstDir"`
	}
	if err := decodeBody(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	srcSess, err := getSession(req.SidSrc)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "源会话无效："+err.Error())
		return
	}
	dstSess, err := getSession(req.SidDst)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "目标会话无效："+err.Error())
		return
	}
	srcDir := srcSess.resolve(req.SrcDir)
	dstDir := dstSess.resolve(req.DstDir)
	if fi, err := srcSess.sftpClient.Stat(srcDir); err != nil || !fi.IsDir() {
		writeErr(w, http.StatusBadRequest, "源目录不存在："+srcDir)
		return
	}
	if fi, err := dstSess.sftpClient.Stat(dstDir); err != nil || !fi.IsDir() {
		writeErr(w, http.StatusBadRequest, "目标目录不存在："+dstDir)
		return
	}
	const maxNodes = 5000
	srcMap, truncSrc := walkDiffTree(srcSess.sftpClient, srcDir, maxNodes)
	dstMap, truncDst := walkDiffTree(dstSess.sftpClient, dstDir, maxNodes)
	onlySrc, onlyDst, changed, typeChanged := []diffItem{}, []diffItem{}, []diffItem{}, []diffItem{}
	same := 0
	for rel, sn := range srcMap {
		dn, ok := dstMap[rel]
		if !ok {
			onlySrc = append(onlySrc, diffItem{Rel: rel, IsDir: sn.IsDir, Size: sn.Size, ModTime: sn.ModTime})
			continue
		}
		if sn.IsDir != dn.IsDir {
			typeChanged = append(typeChanged, diffItem{Rel: rel, IsDir: sn.IsDir, Size: sn.Size, ModTime: sn.ModTime})
			continue
		}
		if sn.IsDir {
			same++
			continue
		}
		diff := sn.Size != dn.Size
		dm := sn.ModTime - dn.ModTime
		if dm < 0 {
			dm = -dm
		}
		if dm > 2 {
			diff = true
		}
		if diff {
			changed = append(changed, diffItem{Rel: rel, IsDir: false, Size: sn.Size, ModTime: sn.ModTime})
		} else {
			same++
		}
	}
	for rel, dn := range dstMap {
		if _, ok := srcMap[rel]; !ok {
			onlyDst = append(onlyDst, diffItem{Rel: rel, IsDir: dn.IsDir, Size: dn.Size, ModTime: dn.ModTime})
		}
	}
	sortItems := func(items []diffItem) {
		sort.Slice(items, func(a, b int) bool { return items[a].Rel < items[b].Rel })
	}
	sortItems(onlySrc)
	sortItems(onlyDst)
	sortItems(changed)
	sortItems(typeChanged)
	const sampleLimit = 200
	trim := func(items []diffItem) []diffItem {
		if len(items) > sampleLimit {
			return items[:sampleLimit]
		}
		return items
	}
	counts := map[string]int{
		"onlySrc":     len(onlySrc),
		"onlyDst":     len(onlyDst),
		"changed":     len(changed),
		"typeChanged": len(typeChanged),
		"same":        same,
		"srcTotal":    len(srcMap),
		"dstTotal":    len(dstMap),
	}
	var srcBytes, dstBytes int64
	for _, n := range srcMap {
		if !n.IsDir {
			srcBytes += n.Size
		}
	}
	for _, n := range dstMap {
		if !n.IsDir {
			dstBytes += n.Size
		}
	}
	writeJSON(w, map[string]any{
		"srcDir":      srcDir,
		"dstDir":      dstDir,
		"counts":      counts,
		"srcBytes":    srcBytes,
		"dstBytes":    dstBytes,
		"onlySrc":     trim(onlySrc),
		"onlyDst":     trim(onlyDst),
		"changed":     trim(changed),
		"typeChanged": trim(typeChanged),
		"truncated":   truncSrc || truncDst,
	})
}

// ---------- AI 对话式工作流（mkdir + transfer + notify 多步计划） ----------

func resolveWorkflowPaths(srcSess *Session, srcDir string, entries []os.FileInfo, rawPaths []string) ([]string, error) {
	seen := map[string]bool{}
	resolved := []string{}
	add := func(p string) {
		if p == "" || seen[p] || len(resolved) >= 100 {
			return
		}
		seen[p] = true
		resolved = append(resolved, p)
	}
	for _, rawPath := range rawPaths {
		rawPath = strings.TrimSpace(rawPath)
		if rawPath == "" || len(rawPath) > 500 {
			continue
		}
		if strings.ContainsAny(rawPath, "*?[") && !path.IsAbs(rawPath) {
			for _, e := range entries {
				if ok, _ := path.Match(rawPath, e.Name()); ok {
					add(path.Join(srcDir, e.Name()))
				}
			}
			continue
		}
		var abs string
		if path.IsAbs(rawPath) {
			abs = path.Clean(rawPath)
		} else {
			abs = path.Clean(path.Join(srcDir, rawPath))
			if abs != srcDir && !strings.HasPrefix(abs, strings.TrimRight(srcDir, "/")+"/") {
				return nil, fmt.Errorf("工作流中的路径超出源目录范围：%s", rawPath)
			}
		}
		if abs == "/" || abs == srcDir {
			return nil, fmt.Errorf("工作流不能直接操作根目录或源目录本身：%s", rawPath)
		}
		if _, err := srcSess.sftpClient.Stat(abs); err != nil {
			return nil, fmt.Errorf("工作流中的源路径不存在：%s", rawPath)
		}
		add(abs)
	}
	if len(resolved) == 0 {
		return nil, fmt.Errorf("AI 没有选出有效的源文件，请换一种更具体的描述")
	}
	return resolved, nil
}

func handleAIWorkflowPlan(w http.ResponseWriter, r *http.Request) {
	var req struct {
		SidSrc      string `json:"sidSrc"`
		SidDst      string `json:"sidDst"`
		SrcDir      string `json:"srcDir"`
		DstDir      string `json:"dstDir"`
		Instruction string `json:"instruction"`
	}
	if err := decodeBody(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	req.Instruction = strings.TrimSpace(req.Instruction)
	if req.Instruction == "" || len(req.Instruction) > 2000 {
		writeErr(w, http.StatusBadRequest, "请描述工作流需求（不超过 2000 字）")
		return
	}
	srcSess, err := getSession(req.SidSrc)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "源会话无效："+err.Error())
		return
	}
	dstSess, err := getSession(req.SidDst)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "目标会话无效："+err.Error())
		return
	}
	srcDir := srcSess.resolve(req.SrcDir)
	dstDir := dstSess.resolve(req.DstDir)
	if fi, err := srcSess.sftpClient.Stat(srcDir); err != nil || !fi.IsDir() {
		writeErr(w, http.StatusBadRequest, "源目录不存在或不是目录："+srcDir)
		return
	}
	if fi, err := dstSess.sftpClient.Stat(dstDir); err != nil || !fi.IsDir() {
		writeErr(w, http.StatusBadRequest, "目标目录不存在或不是目录："+dstDir)
		return
	}
	entries, err := srcSess.sftpClient.ReadDir(srcDir)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "读取源目录失败："+err.Error())
		return
	}
	type entryInfo struct {
		Name  string `json:"name"`
		IsDir bool   `json:"isDir"`
		Size  int64  `json:"size"`
	}
	names := []entryInfo{}
	for _, e := range entries {
		if len(names) >= 200 {
			break
		}
		names = append(names, entryInfo{Name: e.Name(), IsDir: e.IsDir(), Size: e.Size()})
	}
	nameJSON, _ := json.Marshal(names)
	sys := `你是 SSH 文件侠客的多步工作流助手。根据用户的中文指令，从给定源目录条目中选出要传输的项目，并可选择先在目标目录创建一个子目录，最后附一句完成通知。输出唯一 JSON（不要 Markdown、不要解释）：
{"name":"工作流简短名称","steps":[{"type":"mkdir","name":"目标目录下的单级子目录名（可选，不含 /）"},{"type":"transfer","paths":["源目录中的名称、相对路径、通配符或绝对路径"],"conflict":"overwrite|skip|rename","concurrency":4,"resume":true,"incremental":false,"verify":false,"compress":false,"excludes":["*.tmp"],"limitKBps":0,"move":false,"mirror":false,"reason":"简短说明"},{"type":"notify","message":"完成后通知说明"}],"reason":"整体说明"}
规则：最多 5 步；mkdir 最多一个（可选，若用户要求传到某个子目录/备份目录就创建该目录）；必须恰好有一个 transfer 步骤；notify 可选放最后；transfer 未提及的选项使用温和默认值（overwrite/resume=true、其他 false、limitKBps=0）；只有明确要求校验/压缩/增量/镜像/移动才开启对应选项；paths 必须来自给出的条目或能匹配它们的通配符。`
	userMsg := "源目录：" + srcDir + "\n目标目录：" + dstDir + "\n源目录条目(JSON)：" + string(nameJSON) + "\n用户指令：" + req.Instruction
	content, err := callAIChat(loadAIConfig(), []chatMessage{
		{Role: "system", Content: sys},
		{Role: "user", Content: userMsg},
	}, 1100, 0.1)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	var raw struct {
		Name  string `json:"name"`
		Steps []struct {
			Type        string   `json:"type"`
			Name        string   `json:"name"`
			Message     string   `json:"message"`
			Paths       []string `json:"paths"`
			Conflict    string   `json:"conflict"`
			Concurrency int      `json:"concurrency"`
			Resume      *bool    `json:"resume"`
			Incremental bool     `json:"incremental"`
			Verify      bool     `json:"verify"`
			Compress    bool     `json:"compress"`
			Excludes    []string `json:"excludes"`
			LimitKBps   int      `json:"limitKBps"`
			Move        bool     `json:"move"`
			Mirror      bool     `json:"mirror"`
			Reason      string   `json:"reason"`
		} `json:"steps"`
		Reason string `json:"reason"`
	}
	if err := json.Unmarshal([]byte(extractJSONObject(content)), &raw); err != nil {
		writeErr(w, http.StatusBadRequest, "AI 返回的工作流不是有效 JSON，请简化描述后重试")
		return
	}
	if len(raw.Steps) == 0 || len(raw.Steps) > 6 {
		writeErr(w, http.StatusBadRequest, "AI 返回的工作流步骤数量不合法")
		return
	}
	mkdirName := ""
	transferIdx := -1
	notifyMsg := ""
	for i, st := range raw.Steps {
		switch strings.ToLower(strings.TrimSpace(st.Type)) {
		case "mkdir":
			if mkdirName != "" {
				writeErr(w, http.StatusBadRequest, "工作流包含多个 mkdir 步骤，暂只支持一个目标子目录")
				return
			}
			nm := strings.TrimSpace(st.Name)
			if nm == "" || nm == "." || nm == ".." || strings.ContainsAny(nm, "/\x00") || len(nm) > 200 {
				writeErr(w, http.StatusBadRequest, "工作流中的目标子目录名不合法："+nm)
				return
			}
			mkdirName = nm
		case "transfer":
			if transferIdx >= 0 {
				writeErr(w, http.StatusBadRequest, "工作流包含多个 transfer 步骤，暂只支持一个传输步骤")
				return
			}
			transferIdx = i
		case "notify":
			notifyMsg = strings.TrimSpace(st.Message)
			if len(notifyMsg) > 300 {
				notifyMsg = notifyMsg[:300]
			}
		}
	}
	if transferIdx < 0 {
		writeErr(w, http.StatusBadRequest, "AI 工作流缺少 transfer 步骤")
		return
	}
	ts := raw.Steps[transferIdx]
	paths, err := resolveWorkflowPaths(srcSess, srcDir, entries, ts.Paths)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	conflict := strings.ToLower(strings.TrimSpace(ts.Conflict))
	if conflict != "overwrite" && conflict != "skip" && conflict != "rename" {
		conflict = "overwrite"
	}
	if ts.Mirror {
		conflict = "overwrite"
	}
	concurrency := ts.Concurrency
	if concurrency < 1 {
		concurrency = 4
	}
	if concurrency > 8 {
		concurrency = 8
	}
	resume := true
	if ts.Resume != nil {
		resume = *ts.Resume
	}
	limit := ts.LimitKBps
	if limit < 0 {
		limit = 0
	}
	if limit > 1024*1024 {
		limit = 1024 * 1024
	}
	excludes := []string{}
	for _, ex := range ts.Excludes {
		ex = strings.TrimSpace(ex)
		if ex != "" && len(ex) <= 200 {
			excludes = append(excludes, ex)
		}
		if len(excludes) >= 100 {
			break
		}
	}
	effectiveDstDir := dstDir
	if mkdirName != "" {
		effectiveDstDir = path.Join(dstDir, mkdirName)
	}
	name := strings.TrimSpace(raw.Name)
	if name == "" {
		name = "AI 工作流"
	}
	if len(name) > 80 {
		name = name[:80]
	}
	reason := strings.TrimSpace(raw.Reason)
	if len(reason) > 500 {
		reason = reason[:500]
	}
	steps := []map[string]any{}
	if mkdirName != "" {
		steps = append(steps, map[string]any{"type": "mkdir", "name": mkdirName, "dstPath": effectiveDstDir})
	}
	steps = append(steps, map[string]any{
		"type":  "transfer",
		"paths": paths, "conflict": conflict, "concurrency": concurrency, "resume": resume,
		"incremental": ts.Incremental, "verify": ts.Verify, "compress": ts.Compress,
		"excludes": excludes, "limitKBps": limit, "move": ts.Move, "mirror": ts.Mirror,
		"reason": strings.TrimSpace(ts.Reason),
	})
	if notifyMsg != "" {
		steps = append(steps, map[string]any{"type": "notify", "message": notifyMsg})
	}
	writeJSON(w, map[string]any{
		"workflow": map[string]any{
			"name":      name,
			"srcDir":    srcDir,
			"dstDir":    dstDir,
			"mkdirName": mkdirName,
			"targetDir": effectiveDstDir,
			"transfer": map[string]any{
				"paths": paths, "conflict": conflict, "concurrency": concurrency, "resume": resume,
				"incremental": ts.Incremental, "verify": ts.Verify, "compress": ts.Compress,
				"excludes": excludes, "limitKBps": limit, "move": ts.Move, "mirror": ts.Mirror,
				"reason": strings.TrimSpace(ts.Reason),
			},
			"notify": notifyMsg,
			"reason": reason,
			"steps":  steps,
		},
	})
}

// ---------- AI 搜索：模型扩展关键词，扫描名称与文本内容 ----------

var textSearchExts = map[string]bool{
	".txt": true, ".log": true, ".conf": true, ".cfg": true, ".ini": true, ".json": true,
	".yaml": true, ".yml": true, ".md": true, ".sh": true, ".go": true, ".py": true,
	".js": true, ".ts": true, ".css": true, ".html": true, ".xml": true, ".csv": true, ".env": true,
}

func handleAISearch(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Sid   string `json:"sid"`
		Dir   string `json:"dir"`
		Query string `json:"query"`
	}
	if err := decodeBody(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	req.Query = strings.TrimSpace(req.Query)
	if req.Query == "" || len(req.Query) > 500 {
		writeErr(w, http.StatusBadRequest, "请输入搜索需求（不超过 500 字）")
		return
	}
	sess, err := getSession(req.Sid)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	root := sess.resolve(req.Dir)
	if fi, err := sess.sftpClient.Stat(root); err != nil || !fi.IsDir() {
		writeErr(w, http.StatusBadRequest, "搜索目录不存在："+root)
		return
	}
	sys := `你是文件搜索助手。把用户的自然语言搜索需求转换成用于文件名/文本内容搜索的关键词和扩展名，输出唯一 JSON（不要 Markdown）：{"keywords":["error","报错"],"extensions":[".log"]}
要求：keywords 1-6 个简短关键词（中英文均给出常见写法更好）；extensions 为带点小写扩展名，可为空数组；不要输出解释。`
	content, err := callAIChat(loadAIConfig(), []chatMessage{
		{Role: "system", Content: sys},
		{Role: "user", Content: req.Query},
	}, 300, 0)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	var spec struct {
		Keywords   []string `json:"keywords"`
		Extensions []string `json:"extensions"`
	}
	if err := json.Unmarshal([]byte(extractJSONObject(content)), &spec); err != nil {
		writeErr(w, http.StatusBadRequest, "AI 返回的搜索关键词格式无法解析")
		return
	}
	keywords := []string{}
	for _, k := range spec.Keywords {
		k = strings.ToLower(strings.TrimSpace(k))
		if k != "" && len(k) <= 60 {
			keywords = append(keywords, k)
		}
		if len(keywords) >= 8 {
			break
		}
	}
	exts := []string{}
	for _, e := range spec.Extensions {
		e = strings.ToLower(strings.TrimSpace(e))
		if e != "" && !strings.HasPrefix(e, ".") {
			e = "." + e
		}
		if e != "" && len(e) <= 16 {
			exts = append(exts, e)
		}
		if len(exts) >= 8 {
			break
		}
	}
	if len(keywords) == 0 {
		keywords = []string{strings.ToLower(req.Query)}
	}

	type searchResult struct {
		Name  string `json:"name"`
		Path  string `json:"path"`
		IsDir bool   `json:"isDir"`
		Size  int64  `json:"size"`
		Match string `json:"match"`
	}
	results := []searchResult{}
	scannedEntries := 0
	scannedFiles := 0
	maxEntries := 1500
	maxContentFiles := 300
	const maxResults = 100
	truncated := false
	type frame struct {
		abs   string
		depth int
	}
	stack := []frame{{abs: root, depth: 0}}
	for len(stack) > 0 && len(results) < maxResults {
		f := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		entries, err := sess.sftpClient.ReadDir(f.abs)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if scannedEntries >= maxEntries || len(results) >= maxResults {
				truncated = true
				break
			}
			scannedEntries++
			abs := path.Join(f.abs, e.Name())
			lowerName := strings.ToLower(e.Name())
			isDir := e.IsDir()
			matched := ""
			for _, k := range keywords {
				if strings.Contains(lowerName, k) {
					matched = "名称"
					break
				}
			}
			if matched == "" && !isDir && len(exts) > 0 {
				for _, ex := range exts {
					if strings.HasSuffix(lowerName, ex) {
						matched = "扩展名"
						break
					}
				}
			}
			if matched == "" && !isDir && e.Size() <= 512*1024 && scannedFiles < maxContentFiles {
				ext := strings.ToLower(path.Ext(e.Name()))
				if textSearchExts[ext] {
					scannedFiles++
					fh, err := sess.sftpClient.Open(abs)
					if err == nil {
						data, _ := io.ReadAll(io.LimitReader(fh, 128*1024))
						fh.Close()
						lowerText := strings.ToLower(string(data))
						for _, k := range keywords {
							if len(k) >= 2 && strings.Contains(lowerText, k) {
								matched = "内容"
								break
							}
						}
					}
				}
			}
			if matched != "" {
				results = append(results, searchResult{Name: e.Name(), Path: abs, IsDir: isDir, Size: e.Size(), Match: matched})
			}
			if isDir && f.depth < 8 {
				stack = append(stack, frame{abs: abs, depth: f.depth + 1})
			}
		}
	}
	writeJSON(w, map[string]any{
		"keywords":   keywords,
		"extensions": exts,
		"results":    results,
		"scanned":    scannedEntries,
		"truncated":  truncated,
	})
}
