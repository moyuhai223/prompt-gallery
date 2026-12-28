package main

import (
	"strings"
	"testing"
)

func TestPlanUpdate(t *testing.T) {
	sha := strings.Repeat("1", 64)
	asset := `{"name":"install.sh","state":"uploaded","digest":"sha256:` + sha + `"}`
	stable := `{"tag_name":"v2.9.0","assets":[` + asset + `]}`
	rc := `{"tag_name":"v2.10.0-rc.10","prerelease":true,"assets":[` + asset + `]}`
	list := `[` + rc + `,{"tag_name":"v99.0.0","draft":true},{"tag_name":"v99.0.1-rc.3"},{"tag_name":"v99.0.2","prerelease":true},{"tag_name":"v99.x"},` + stable + `,{"tag_name":"v2.10.0-rc.2","prerelease":true}]`
	hundred := `[` + strings.Repeat(`{},`, 99) + stable + `]`
	for _, tc := range []struct{ name, channel, old, data, want string }{
		{"stable follows stable", "latest", "v2.1.0", list, "v2.9.0 " + sha},
		{"rc numeric order", "latest", "v2.9.0-rc.1", list, "v2.10.0-rc.10 " + sha},
		{"stable opt in", "preview", "v2.9.0", list, "v2.10.0-rc.10 " + sha},
		{"explicit stable ignores rc", "stable", "v2.8.0", list, "v2.9.0 " + sha},
		{"explicit testing never substitutes stable", "preview", "v2.8.0", "[" + stable + "]", "current"},
		{"superseded testing blocked", "preview", "v2.8.0", "[" + rc + "," + strings.Replace(stable, "v2.9.0", "v2.10.0", 1) + "]", "current"},
		{"rc to matching stable", "stable", "v2.9.0-rc.7", list, "v2.9.0 " + sha},
		{"rc to final", "latest", "v2.9.0-rc.7", "[" + stable + "]", "v2.9.0 " + sha},
		{"no downgrade", "stable", "v2.10.0-rc.1", list, "current"},
		{"no reinstall", "latest", "v2.10.0-rc.10", list, "current"},
		{"request next page", "latest", "v2.0.0", hundred, "more"},
		{"later page", "preview", "v2.0.0", hundred + list, "v2.10.0-rc.10 " + sha},
		{"empty final page", "latest", "v2.0.0", hundred + "[]", "v2.9.0 " + sha},
		{"bad tag", "preview", "v2.0.1", `[{"tag_name":"v99.0.0/other"}]`, ""},
		{"bad installed", "latest", "2.8", list, ""},
		{"invalid channel", "other", "v2.0.0", list, ""},
		{"missing asset", "stable", "v2.0.0", `[{"tag_name":"v2.9.1"},` + stable + `]`, ""},
		{"repeated asset", "preview", "v2.0.0", strings.Replace(list, asset, asset+","+asset, 1), ""},
		{"bad digest", "preview", "v2.0.0", strings.Replace(list, sha, "abc", 1), ""},
		{"uploading", "preview", "v2.0.0", strings.Replace(list, "uploaded", "new", 1), ""},
		{"api error", "latest", "v2.0.0", `{"message":"unavailable"}`, ""},
		{"truncated", "latest", "v2.0.0", hundred + "[", ""},
		{"empty", "latest", "v2.0.0", "", ""},
		{"null", "latest", "v2.0.0", "null", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := planUpdate(tc.channel, tc.old, strings.NewReader(tc.data))
			if got != tc.want || (err != nil) != (tc.want == "") {
				t.Fatalf("got %q, %v; expected %q", got, err, tc.want)
			}
		})
	}
}
