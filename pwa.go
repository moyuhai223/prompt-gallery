package main

import (
	"embed"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
)

//go:embed pwa/*.png
var pwaIcons embed.FS

//go:embed pwa/panel.html
var pwaPanel string

//go:embed pwa/client.js
var pwaClient []byte

//go:embed pwa/worker.js
var pwaWorker []byte

// The manifest and worker are public, independent of any session. Never serve
// the whole embedded directory or include account state in the offline page.
func servePWA(w http.ResponseWriter, path string) bool {
	h := w.Header()
	switch path {
	case "/manifest.webmanifest":
		name := "Prompt."
		if x, err := brand(); err == nil && x.Name != "" {
			name = x.Name
		}
		h.Set("Content-Type", "application/manifest+json; charset=utf-8")
		manifest := map[string]any{
			"id": "/", "name": name, "short_name": name, "lang": "zh-CN", "description": "管理你的提示词和创作记录",
			"start_url": "/", "scope": "/", "display": "standalone", "background_color": "#f4f8f7", "theme_color": "#087660",
			"icons": []map[string]string{
				{"src": "/pwa/icon-192.png", "sizes": "192x192", "type": "image/png", "purpose": "any"},
				{"src": "/pwa/icon-512.png", "sizes": "512x512", "type": "image/png", "purpose": "any"},
				{"src": "/pwa/maskable.png", "sizes": "512x512", "type": "image/png", "purpose": "maskable"},
			},
		}
		json.NewEncoder(w).Encode(manifest)
	case "/sw.js":
		h.Set("Content-Type", "text/javascript; charset=utf-8")
		// A release changes the installed worker even if the fallback is unchanged.
		fmt.Fprintf(w, "// Prompt %s\n", versionTag)
		w.Write(pwaWorker)
	case "/pwa/icon-180.png", "/pwa/icon-192.png", "/pwa/icon-512.png", "/pwa/maskable.png":
		icon, err := pwaIcons.ReadFile(strings.TrimPrefix(path, "/"))
		if err != nil {
			fail(w, 404, "找不到图标")
			return true
		}
		h.Set("Content-Type", "image/png")
		w.Write(icon)
	default:
		return false
	}
	return true
}
