package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"image/jpeg"
	"mime/multipart"
	"net/textproto"
)

// Never forward the original upload or its EXIF. Limit dimensions before decode.
func drawingBody(payload map[string]any, reference string) ([]byte, string, string, error) {
	if reference == "" {
		body, e := json.Marshal(payload)
		return body, "application/json", "/images/generations", e
	}
	invalid := errors.New("参考图仅支持最长边 1280 的 JPEG 预览")
	raw, err := base64.StdEncoding.DecodeString(reference)
	if err != nil || len(raw) > 2<<20 {
		return nil, "", "", invalid
	}
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(raw))
	if err != nil || cfg.Width > 1280 || cfg.Height > 1280 {
		return nil, "", "", invalid
	}
	pic, err := jpeg.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, "", "", invalid
	}
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	for _, name := range []string{"model", "prompt", "size", "response_format"} {
		if v, ok := payload[name].(string); ok {
			if err = w.WriteField(name, v); err != nil {
				return nil, "", "", err
			}
		}
	}
	if err = w.WriteField("n", "1"); err != nil {
		return nil, "", "", err
	}
	part, err := w.CreatePart(textproto.MIMEHeader{"Content-Disposition": {`form-data; name="image"; filename="reference.jpg"`}, "Content-Type": {"image/jpeg"}})
	if err != nil || jpeg.Encode(part, pic, &jpeg.Options{Quality: 90}) != nil || w.Close() != nil {
		return nil, "", "", invalid
	}
	return buf.Bytes(), w.FormDataContentType(), "/images/edits", nil
}
