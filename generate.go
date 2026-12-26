package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"image"
	"io"
	"net/http"
	"strings"
)

// The authenticated client selects only a configured slot. A provider cannot
// direct us to download arbitrary URLs; only inline image responses are read.
func generateImage(w http.ResponseWriter, r *http.Request, c aiSettings, u user, prompt, size, reference string) {
	prompt = strings.TrimSpace(prompt)
	if c.Drawing == "" || prompt == "" || len(prompt) > 16000 {
		fail(w, 400, "请配置绘图模型，提示词需在 16 KB 内")
		return
	}
	switch size {
	case "1024x1024", "1536x1024", "1024x1536":
	default:
		fail(w, 400, "不支持的画幅")
		return
	}
	if !aiAllowed(u.ID) {
		fail(w, 429, "每个账号每分钟最多请求 10 次")
		return
	}
	payload := map[string]any{"model": c.Drawing, "prompt": prompt, "size": size, "n": 1}
	if c.Base64 {
		payload["response_format"] = "b64_json"
	}
	body, typ, path, e := drawingBody(payload, reference)
	if e != nil {
		fail(w, 400, "参考图无效，请重新选择图片")
		return
	}
	endpoint := strings.TrimSuffix(c.Endpoint, "/chat/completions") + path
	req, err := http.NewRequestWithContext(r.Context(), "POST", endpoint, bytes.NewReader(body))
	if err != nil {
		fail(w, 400, "绘图地址无效")
		return
	}
	req.Header.Set("Authorization", "Bearer "+c.Secret)
	req.Header.Set("Content-Type", typ)
	kind := "generate"
	if reference != "" {
		kind = "edit"
	}
	m := reserve(w, u.ID, kind)
	if m == nil {
		return
	}
	res, err := aiClient.Do(req)
	if err != nil {
		fail(w, 502, "绘图服务连接失败或超时，请先检查服务商任务记录再重试")
		return
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		fail(w, 502, "绘图请求未被接受，请核对模型、画幅、返回格式和额度")
		return
	}
	var result struct {
		Usage tokenUsage `json:"usage"`
		Data  []struct {
			Content string `json:"b64_json"`
		}
	}
	if json.NewDecoder(io.LimitReader(res.Body, 24<<20)).Decode(&result) != nil || len(result.Data) != 1 || result.Data[0].Content == "" {
		fail(w, 502, "需返回单张 b64_json 图片，请检查绘图配置")
		return
	}
	data, err := base64.StdEncoding.DecodeString(result.Data[0].Content)
	if err != nil || len(data) > 16<<20 {
		fail(w, 502, "图片内容无效或超过 16 MB")
		return
	}
	cfg, kind, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || (kind != "jpeg" && kind != "png" && kind != "webp") || cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > 16384 || cfg.Height > 16384 || int64(cfg.Width)*int64(cfg.Height) > 24000000 {
		fail(w, 502, "生成结果不是受支持的图片")
		return
	}
	m.success(result.Usage)
	reply(w, map[string]any{"src": "data:image/" + kind + ";base64," + base64.StdEncoding.EncodeToString(data), "model": c.Drawing, "width": cfg.Width, "height": cfg.Height})
}
