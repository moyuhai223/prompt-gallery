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
)

type drawOutput struct {
	data          []byte
	kind          string
	width, height int
}
type drawProblem struct {
	code int
	msg  string
}

func validDrawing(prompt, size string) bool {
	return strings.TrimSpace(prompt) != "" && len(prompt) <= 16000 && (size == "1024x1024" || size == "1536x1024" || size == "1024x1536")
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
	out, problem := executeDrawing(r.Context(), c, u.ID, prompt, size, refs)
	if problem != nil {
		fail(w, problem.code, problem.msg)
		return
	}
	reply(w, map[string]any{"src": "data:image/" + out.kind + ";base64," + base64.StdEncoding.EncodeToString(out.data), "model": c.Drawing, "width": out.width, "height": out.height})
}

// Both direct and queued calls use the same client, budget and output checks.
func executeDrawing(ctx context.Context, c aiSettings, owner int64, prompt, size string, refs [][]byte) (*drawOutput, *drawProblem) {
	payload := map[string]any{"model": c.Drawing, "prompt": prompt, "size": size, "n": 1}
	if c.Base64 {
		payload["response_format"] = "b64_json"
	}
	body, typ, path, e := drawingBody(payload, refs)
	if e != nil {
		return nil, &drawProblem{400, "参考图无效，请重新选择图片"}
	}
	endpoint := strings.TrimSuffix(c.Endpoint, "/chat/completions") + path
	req, err := http.NewRequestWithContext(ctx, "POST", endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, &drawProblem{400, "绘图地址无效"}
	}
	req.Header.Set("Authorization", "Bearer "+c.Secret)
	req.Header.Set("Content-Type", typ)
	kind := "generate"
	if len(refs) > 0 {
		kind = "edit"
	}
	if ctx.Err() != nil {
		return nil, &drawProblem{409, "任务已取消"}
	}
	m, problem := reserveCall(owner, kind, c.Price)
	if problem != nil {
		return nil, problem
	}
	res, err := aiClient.Do(req)
	if err != nil {
		return nil, &drawProblem{502, "绘图服务连接失败或超时，请先检查服务商任务记录再重试"}
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return nil, &drawProblem{502, "绘图请求未被接受，请核对模型、画幅、返回格式和额度"}
	}
	var result struct {
		Usage tokenUsage `json:"usage"`
		Data  []struct {
			Content string `json:"b64_json"`
		}
	}
	if json.NewDecoder(io.LimitReader(res.Body, 24<<20)).Decode(&result) != nil || len(result.Data) != 1 || result.Data[0].Content == "" {
		return nil, &drawProblem{502, "需返回单张 b64_json 图片，请检查绘图配置"}
	}
	data, err := base64.StdEncoding.DecodeString(result.Data[0].Content)
	if err != nil || len(data) > 16<<20 {
		return nil, &drawProblem{502, "图片内容无效或超过 16 MB"}
	}
	cfg, kind, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || (kind != "jpeg" && kind != "png" && kind != "webp") || cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > 16384 || cfg.Height > 16384 || int64(cfg.Width)*int64(cfg.Height) > 24000000 {
		return nil, &drawProblem{502, "生成结果不是受支持的图片"}
	}
	m.success(result.Usage)
	return &drawOutput{data, kind, cfg.Width, cfg.Height}, nil
}
