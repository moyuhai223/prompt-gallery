package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image/jpeg"
	"mime/multipart"
	"net/textproto"
)

// Never forward the original upload or its EXIF. Limit dimensions before decode.
func cleanReference(reference string) ([]byte, error) {
	invalid := errors.New("参考图仅支持最长边 1280 的 JPEG 预览")
	raw, err := base64.StdEncoding.DecodeString(reference)
	if err != nil || len(raw) > 2<<20 {
		return nil, invalid
	}
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(raw))
	if err != nil || cfg.Width > 1280 || cfg.Height > 1280 {
		return nil, invalid
	}
	pic, err := jpeg.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, invalid
	}
	var clean bytes.Buffer
	if jpeg.Encode(&clean, pic, &jpeg.Options{Quality: 90}) != nil || clean.Len() > 2<<20 {
		return nil, invalid
	}
	return clean.Bytes(), nil
}
func drawingBody(payload map[string]any, refs [][]byte) ([]byte, string, string, error) {
	if len(refs) == 0 {
		body, e := json.Marshal(payload)
		return body, "application/json", "/images/generations", e
	}
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	for _, name := range []string{"model", "prompt", "size", "response_format"} {
		if v, ok := payload[name].(string); ok {
			if err := w.WriteField(name, v); err != nil {
				return nil, "", "", err
			}
		}
	}
	if err := w.WriteField("n", "1"); err != nil {
		return nil, "", "", err
	}
	name := "image"
	if len(refs) > 1 {
		name = "image[]"
	}
	for i, raw := range refs {
		disposition := fmt.Sprintf(`form-data; name="%s"; filename="reference-%d.jpg"`, name, i+1)
		part, err := w.CreatePart(textproto.MIMEHeader{"Content-Disposition": {disposition}, "Content-Type": {"image/jpeg"}})
		if err != nil {
			return nil, "", "", err
		}
		if _, err = part.Write(raw); err != nil {
			return nil, "", "", err
		}
	}
	if err := w.Close(); err != nil {
		return nil, "", "", err
	}
	return buf.Bytes(), w.FormDataContentType(), "/images/edits", nil
}
