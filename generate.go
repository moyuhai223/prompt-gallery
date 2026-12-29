package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"image"
	"io"
	"net/http"
	"strings"
	"time"
)

type drawOutput struct {
	data          []byte
	kind          string
	width, height int
}

func extendAIWrite(w http.ResponseWriter, timeout time.Duration) {
	// Only legacy synchronous requests need to keep the response open. Queue requests return immediately.
	if timeout > 150*time.Second {
		_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(timeout + 30*time.Second))
	}
}
func validDrawing(prompt, size string) bool {
	return strings.TrimSpace(prompt) != "" && len(prompt) <= 16000 && validSize(size)
}
func generateImage(w http.ResponseWriter, r *http.Request, c aiSettings, u user, prompt, size, reference string) {
	prompt = strings.TrimSpace(prompt)
	if c.Drawing == "" || !validDrawing(prompt, size) {
		fail(w, 400, "请检查绘图模型、画幅及提示词（限 16 KB）")
		return
	}
	if !aiAllowed(u.ID) {
		fail(w, 429, "每个账号每分钟最多请求 10 次")
		return
	}
	var refs [][]byte
	if reference != "" {
		raw, e := cleanReference(reference)
		if e != nil {
			fail(w, 400, "参考图无效，请重新选择图片")
			return
		}
		refs = append(refs, raw)
	}
	extendAIWrite(w, drawClient(c.DrawTimeout, 300).Timeout)
	out, problem := executeDrawing(r.Context(), c, u.ID, prompt, size, refs, drawOptions{}, nil)
	if problem != nil {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(problem.code)
		_ = json.NewEncoder(w).Encode(problem.diagnostic)
		return
	}
	reply(w, map[string]any{"src": "data:image/" + out.kind + ";base64," + base64.StdEncoding.EncodeToString(out.data), "model": c.Drawing, "width": out.width, "height": out.height})
}

// Both direct and queued calls use the same client, budget and output checks.
func executeDrawing(ctx context.Context, c aiSettings, owner int64, prompt, size string, refs [][]byte, opts drawOptions, mask []byte) (*drawOutput, *drawProblem) {
	payload := map[string]any{"model": c.Drawing, "prompt": prompt, "size": size, "n": 1}
	if c.Base64 && !isSunburst(c.Drawing) {
		payload["response_format"] = "b64_json"
	}
	if !c.acceptsDrawing(size, len(refs), opts) || opts.Masked != (len(mask) > 0) {
		return nil, problem(400, "capabilities", "当前模型未启用所选参数", "修改画幅、参考图或高级选项。", false)
	}
	if opts.Compression != nil {
		payload["output_compression"] = *opts.Compression
	}
	if opts.Quality != "" {
		payload["quality"] = opts.Quality
	}
	if opts.Complexity != "" {
		payload["complexity"] = opts.Complexity
	}
	if opts.Background != "" {
		payload["background"] = opts.Background
	}
	if opts.Format != "" {
		payload["output_format"] = opts.Format
	}
	body, typ, path, e := drawingBody(payload, refs, mask)
	if e != nil {
		return nil, problem(400, "local_request", "参考图无效，请重新选择图片", "请检查本站配置与输入。", false)
	}
	endpoint := strings.TrimSuffix(c.Endpoint, "/chat/completions") + path
	req, err := http.NewRequestWithContext(ctx, "POST", endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, problem(400, "local_request", "绘图地址无效", "请检查本站配置与输入。", false)
	}
	req.Header.Set("Authorization", "Bearer "+c.Secret)
	req.Header.Set("Content-Type", typ)
	kind := "generate"
	if len(refs) > 0 {
		kind = "edit"
	}
	if ctx.Err() != nil {
		return nil, problem(409, "local_request", "任务已取消", "请检查本站配置与输入。", false)
	}
	m, issue := reserveModelCall(owner, kind, c.Price, c.Drawing)
	if issue != nil {
		return nil, issue
	}
	setJobStage(ctx, "provider")
	res, err := drawClient(c.DrawTimeout, 300).Do(req)
	if err != nil {
		return nil, networkProblem(err)
	}
	defer res.Body.Close()
	reject := func(p *drawProblem) (*drawOutput, *drawProblem) { return nil, traceResponse(p, res, c, prompt) }
	if res.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(io.LimitReader(res.Body, 65537))
		return reject(providerProblem(res.StatusCode, b))
	}
	invalid := func(r, m, a string) (*drawOutput, *drawProblem) { return reject(problem(502, r, m, a, true)) }
	setJobStage(ctx, "receiving")
	b, e := io.ReadAll(io.LimitReader(res.Body, (24<<20)+1))
	if e != nil {
		return reject(networkProblem(e))
	}
	if len(b) > 24<<20 {
		return invalid("response_size", "响应超过 24 MB", "请降低分辨率或更换输出格式。")
	}
	setJobStage(ctx, "decoding")
	var result struct {
		Usage tokenUsage `json:"usage"`
		Error json.RawMessage
		Data  []struct {
			Content string `json:"b64_json"`
			URL     string
		}
	}
	if json.Unmarshal(b, &result) != nil {
		return invalid("invalid_response", "服务商响应不是兼容的 JSON", "请确认使用 Images API，检查代理和返回格式。")
	}
	if len(result.Error) > 0 && string(result.Error) != "null" {
		return reject(providerProblem(200, b))
	}
	if len(result.Data) != 1 {
		return invalid("missing_image", "服务商未返回预期的单张图片", "请核对生成记录和接口返回格式。")
	}
	if result.Data[0].Content == "" {
		if result.Data[0].URL != "" {
			return invalid("url_only", "服务商只返回了图片链接", "本站不会自动访问外部图片链接；请设置返回 b64_json。")
		}
		return invalid("missing_base64", "返回结果缺少图片数据", "请检查接口是否支持 b64_json。")
	}
	data, e := base64.StdEncoding.DecodeString(result.Data[0].Content)
	if e != nil {
		return invalid("invalid_base64", "图片编码无效", "服务商返回的 Base64 数据不完整。")
	}
	if len(data) > 16<<20 {
		return invalid("image_size", "图片超过 16 MB", "请降低分辨率或调整输出格式。")
	}
	cfg, kind, e := image.DecodeConfig(bytes.NewReader(data))
	if e != nil || (kind != "jpeg" && kind != "png" && kind != "webp") || cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > 16384 || cfg.Height > 16384 || int64(cfg.Width)*int64(cfg.Height) > 24000000 {
		return invalid("image_decode", "生成结果不是受支持的图片", "请选择有效的 PNG、JPEG 或 WebP，最多 2400 万像素。")
	}
	if _, _, e = image.Decode(bytes.NewReader(data)); e != nil {
		return invalid("image_decode", "图片不完整或无法解码", "请先核对服务商的生成结果。")
	}
	m.success(result.Usage)
	return &drawOutput{data, kind, cfg.Width, cfg.Height}, nil
}
