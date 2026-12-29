package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"regexp"
	"strings"
	"time"
)

// Never persist a provider body, request URL, API key or raw error text. Only
// application-defined reason codes and narrowly formatted trace IDs cross the boundary.
type drawDiagnostic struct {
	Reason    string `json:"reason"`
	Message   string `json:"message"`
	Advice    string `json:"advice"`
	Unknown   bool   `json:"unknown,omitempty"`
	Upstream  int    `json:"upstream,omitempty"`
	RequestID string `json:"requestId,omitempty"`
}
type drawProblem struct {
	code       int
	msg        string
	diagnostic drawDiagnostic
}

func problem(code int, reason, msg, advice string, unknown bool) *drawProblem {
	return &drawProblem{code, msg, drawDiagnostic{Reason: reason, Message: msg, Advice: advice, Unknown: unknown}}
}
func (p *drawProblem) encoded() string { b, _ := json.Marshal(p.diagnostic); return string(b) }
func decodeProblem(msg string) *drawDiagnostic {
	var d drawDiagnostic
	if strings.HasPrefix(msg, "{") && json.Unmarshal([]byte(msg), &d) == nil && d.Reason != "" {
		return &d
	}
	if strings.HasPrefix(msg, "服务重启，结果未知") {
		return &drawDiagnostic{Reason: "restart", Message: msg, Unknown: true, Advice: "请勿直接重复提交。"}
	}
	return nil
}
func networkProblem(err error) *drawProblem {
	var ne net.Error
	if errors.Is(err, context.DeadlineExceeded) || errors.As(err, &ne) && ne.Timeout() {
		return problem(502, "timeout", "等待服务商响应超时", "先核对服务商任务和账单；可在 AI 接口中调整绘图超时。", true)
	}
	return problem(502, "network", "绘图连接中断，未取得完整响应", "检查公网连接与服务商任务记录，确认未完成后再操作。", true)
}

var traceID = regexp.MustCompile(`^(?:(?:req|request|trace)[_-][a-zA-Z0-9_-]{8,64}|[a-fA-F0-9]{16,64}|[a-fA-F0-9]{8}-(?:[a-fA-F0-9]{4}-){3}[a-fA-F0-9]{12})$`)

func traceResponse(p *drawProblem, res *http.Response, c aiSettings, prompt string) *drawProblem {
	p.diagnostic.Upstream = res.StatusCode
	id := res.Header.Get("X-Request-Id")
	if traceID.MatchString(id) && !strings.Contains(strings.ToLower(id), "sk-") && !strings.Contains(id, c.Secret) && !strings.Contains(id, prompt) && !strings.Contains(prompt, id) {
		p.diagnostic.RequestID = id
	}
	return p
}

// Match known diagnostic hints locally. A provider's own words can echo sensitive inputs.
func providerProblem(status int, body []byte) *drawProblem {
	var e struct {
		Error               json.RawMessage
		Code, Message, Type string
	}
	var info struct{ Code, Type, Message, Param string }
	if len(body) <= 65536 {
		_ = json.Unmarshal(body, &e)
		if json.Unmarshal(e.Error, &info) != nil {
			_ = json.Unmarshal(e.Error, &info.Message)
		}
	}
	hints := strings.ToLower(strings.Join([]string{e.Code, e.Type, e.Message, info.Code, info.Type, info.Message, info.Param}, " "))
	has := func(words ...string) bool {
		for _, w := range words {
			if strings.Contains(hints, w) {
				return true
			}
		}
		return false
	}
	reject := func(r, m, a string) *drawProblem { return problem(502, r, m, a, false) }
	switch {
	case has("image_generation_disabled", "image generation is disabled for this credential"):
		return reject("gateway_images_disabled", "网关未启用生图能力", "请在 CLIProxyAPI 检查生图开关及该凭据的模型权限。")
	case has("model_cooldown", "model is cooling down", "all credentials are cooling down"):
		return reject("gateway_cooldown", "模型或网关渠道正在冷却", "暂缓提交，检查网关中的可用渠道、额度及冷却时间。")
	case has("auth_unavailable", "no auth available", "no available auth", "no available credential", "auth_not_found"):
		return problem(502, "gateway_auth", "网关没有可用的上游凭据", "检查 CLIProxyAPI 的授权状态、模型分组与路由。", status >= 500)
	case has("unknown provider for model", "unsupported direct openai image model"):
		return reject("gateway_model", "网关未匹配到该模型的服务商", "核对模型名、前缀和别名，以及网关版本。")
	case status == 401 || has("invalid_api_key", "invalid token", "invalid api key", "无效的令牌", "密钥无效"):
		return reject("authentication", "服务商身份验证未通过", "请在管理后台核对 API 密钥、服务地址和密钥有效期。")
	case status == 402 || has("insufficient_quota", "insufficient_balance", "billing_hard_limit", "insufficient funds", "quota exceeded", "余额不足", "额度不足"):
		return reject("provider_quota", "服务商余额或可用额度不足", "检查服务商账户余额、令牌额度和计费限制。")
	case has("content_policy", "safety_violat", "content_filter", "moderation_blocked", "safety system", "内容审核", "安全策略"):
		return reject("content_policy", "服务商未通过内容审核", "请按服务商规则调整描述或参考图。")
	case has("model_not_found", "model_not_available", "model does not exist", "no available channel", "无可用渠道", "模型不存在"):
		return reject("model", "模型不可用或未授权", "核对模型 ID、渠道和密钥的模型权限。")
	case status == 403:
		return reject("permission", "服务商拒绝访问", "核对模型权限、访问策略及区域限制。")
	case status == 404 || status == 405:
		return reject("endpoint", "未找到可用的生图接口或模型", "检查服务地址是否包含正确版本路径，并确认支持对应的 Images 接口。")
	case status == 429:
		return reject("rate_limit", "服务商限制了当前请求", "请稍后再试，并检查服务商并发、频率和额度限制。")
	case status == 413:
		return reject("request_size", "服务商拒绝过大的请求", "请减少或压缩参考图。")
	case status == 408 || status == 504 || status == 524 || has("deadline exceeded", "timed out", "超时"):
		return networkProblem(context.DeadlineExceeded)
	case status >= 500:
		return problem(502, "provider_unavailable", "服务商或上游网关异常", "请先核对服务商任务记录，服务恢复后再决定是否重试。", true)
	case has("complexity", "output_compression", "background", "quality"):
		return reject("advanced_options", "网关或模型未接受高级参数", "请查看发送参数，先改用默认质量、规划、压缩和背景设置。")
	case has("response_format", "b64_json", "output_format"):
		return reject("format", "服务商不接受当前返回格式", "改用默认格式，或按服务商要求调整 b64_json 开关。")
	case has("invalid_size", "resolution", "size", "画幅", "分辨率"):
		return reject("size", "服务商不接受当前分辨率", "请选择该模型支持的尺寸。")
	case has("invalid_image", "mask", "image[]", "reference image", "参考图"):
		return reject("reference", "参考图或蒙版未被接受", "请检查图生图能力、图片数量和蒙版尺寸。")
	case status == 400 || status == 422 || has("invalid_request", "unsupported_parameter"):
		return reject("parameters", "服务商未接受生成参数", "核对模型、尺寸、参考图和格式，尝试关闭高级参数。")
	case status >= 300 && status < 400:
		return reject("redirect", "接口返回了重定向", "请直接配置最终 HTTPS 接口地址，系统不会转发密钥。")
	default:
		return problem(502, "unrecognized", "未能确认服务商是否已生成图片", "请核对服务商任务记录与接口兼容性。", true)
	}
}
func drawClient(seconds, fallback int) *http.Client {
	if seconds < 15 || seconds > 600 {
		seconds = fallback
	}
	client := *aiClient
	client.Timeout = time.Duration(seconds) * time.Second
	return &client
}

// Checks only an existing, administrator-configured target. Never probes by submitting images.
func checkDrawing(w http.ResponseWriter, r *http.Request, u user) {
	var input struct{ Slot, Rev int }
	if !u.Admin {
		fail(w, 403, "仅限管理员")
		return
	}
	if !parse(w, r, &input, 1024) {
		return
	}
	root, e := readAI()
	list := profiles(root)
	if e != nil || input.Rev != root.Rev || input.Slot < 0 || input.Slot >= len(list) {
		fail(w, 409, "请先保存配置并刷新")
		return
	}
	c := list[input.Slot]
	if c.Endpoint == "" || aiEndpoint(c.Endpoint) != c.Endpoint || c.Secret == "" || c.Drawing == "" {
		fail(w, 400, "请检查已保存的绘图配置")
		return
	}
	if !aiAllowed(u.ID) {
		fail(w, 429, "检测过于频繁，请稍后再试")
		return
	}
	req, err := http.NewRequestWithContext(r.Context(), "GET", strings.TrimSuffix(c.Endpoint, "/chat/completions")+"/models", nil)
	if err != nil {
		fail(w, 400, "地址无效")
		return
	}
	req.Header.Set("Authorization", "Bearer "+c.Secret)
	req.Header.Set("Accept", "application/json")
	res, err := drawClient(15, 15).Do(req)
	if err != nil {
		fail(w, 502, "模型列表连接失败，请检查公网 HTTPS 地址")
		return
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		b, _ := io.ReadAll(io.LimitReader(res.Body, 65537))
		p := providerProblem(res.StatusCode, b)
		reply(w, map[string]any{"status": res.StatusCode, "message": p.msg + "。" + p.diagnostic.Advice})
		return
	}
	var out struct{ Data []struct{ ID string } }
	b, err := io.ReadAll(io.LimitReader(res.Body, 1<<20+1))
	if err != nil || len(b) > 1<<20 || json.NewDecoder(bytes.NewReader(b)).Decode(&out) != nil || out.Data == nil {
		fail(w, 502, "服务商模型列表不兼容，无法确认模型")
		return
	}
	found := false
	for _, m := range out.Data {
		if m.ID == c.Drawing {
			found = true
		}
	}
	reply(w, map[string]any{"status": 200, "count": len(out.Data), "found": found})
}
