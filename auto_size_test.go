package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"strings"
	"testing"
)

func TestAutomaticSizeCapabilities(t *testing.T) {
	for _, model := range []string{"Ink", "gpt-image-2.6-sunburst"} {
		p := aiSettings{Drawing: model}
		for _, refs := range []int{0, 1, 2} {
			for _, size := range []string{"1024x1024", "1536x1024", "1024x1536", "auto"} {
				if !p.acceptsDrawing(size, refs, drawOptions{}) {
					t.Fatalf("%s missing %s with %d references", model, size, refs)
				}
			}
		}
		p.Capabilities = drawCapabilities{Sizes: []string{"1024x1024"}}
		if p.acceptsDrawing("auto", 0, drawOptions{}) || p.acceptsDrawing("auto", 1, drawOptions{}) {
			t.Fatal("explicit sizes must be authoritative")
		}
		p.Capabilities = drawCapabilities{Mode: "edit", Sizes: []string{"auto"}, MaxRefs: 1, Mask: true}
		if p.acceptsDrawing("auto", 0, drawOptions{}) || !p.acceptsDrawing("auto", 1, drawOptions{Masked: true}) || p.acceptsDrawing("auto", 2, drawOptions{}) || p.acceptsDrawing("1024x1024", 1, drawOptions{}) {
			t.Fatal("edit-only capability not respected")
		}
		p.Capabilities = drawCapabilities{Mode: "generate"}
		if p.acceptsDrawing("auto", 1, drawOptions{}) || p.acceptsDrawing("AUTO", 0, drawOptions{}) {
			t.Fatal("invalid drawing mode or size")
		}
	}
}

func TestAutomaticSizeQueueAndWire(t *testing.T) {
	c, src := jobSetup(t)
	c.Count, c.Slots, c.Size = 1, []int{0}, "auto"
	cfg, err := readAI()
	if err != nil {
		t.Fatal(err)
	}
	cfg.Capabilities.Mask = true
	cfg.Others[0].Capabilities.Sizes = []string{"1024x1024"}
	if err := saveAI(cfg); err != nil {
		t.Fatal(err)
	}
	mixed := c
	mixed.Slots = []int{0, 1}
	postTest(t, jobAPI(1), mixed, 400)
	jobCount(t, "queued", 0)
	var out bytes.Buffer
	mask := image.NewNRGBA(image.Rect(0, 0, 16, 8))
	mask.Set(0, 0, color.White)
	if err := png.Encode(&out, mask); err != nil {
		t.Fatal(err)
	}
	requests := []struct {
		refs []string
		mask string
	}{
		{}, {refs: []string{src}}, {refs: []string{src, src}}, {refs: []string{src}, mask: base64.StdEncoding.EncodeToString(out.Bytes())},
	}
	calls := 0
	aiClient = &http.Client{Transport: testRoundTrip(func(r *http.Request) (*http.Response, error) {
		if calls == 0 {
			var body map[string]any
			if r.URL.Path != "/v1/images/generations" || json.NewDecoder(r.Body).Decode(&body) != nil || body["size"] != "auto" || body["aspect_ratio"] != nil || body["n"] != float64(1) {
				t.Fatal("incorrect generation request")
			}
		} else {
			if r.URL.Path != "/v1/images/edits" || r.ParseMultipartForm(4<<20) != nil {
				t.Fatal("expected multipart edit")
			}
			field := "image"
			want := requests[calls]
			if len(want.refs) > 1 {
				field = "image[]"
			}
			if r.FormValue("size") != "auto" || len(r.MultipartForm.Value["size"]) != 1 || r.FormValue("aspect_ratio") != "" || len(r.MultipartForm.File[field]) != len(want.refs) || (len(r.MultipartForm.File["mask"]) > 0) != (want.mask != "") {
				t.Fatal("incorrect edit request")
			}
		}
		calls++
		return jobResponse(200, src), nil
	})}
	for _, input := range requests {
		c.Refs, c.Mask = input.refs, input.mask
		postTest(t, jobAPI(1), c, 200)
		if !runNextJob() {
			t.Fatal("missing job")
		}
	}
	jobCount(t, "done", len(requests))
	if calls != len(requests) || strings.Count(jobGet(t, 1), `"size":"auto"`) != len(requests) {
		t.Fatal("auto must survive all requests and history without retries")
	}
}
