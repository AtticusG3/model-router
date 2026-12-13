package router

import (
	"encoding/base64"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"model-router/internal/config"
)

func TestEveryCaptionFormatHasAProfile(t *testing.T) {
	for _, name := range config.ImageCaptionFormats {
		if promptProfiles[name] == nil {
			t.Errorf("caption %q passes config but has no prompt profile", name)
		}
	}
	if len(promptProfiles) != len(config.ImageCaptionFormats) {
		t.Errorf("%d profiles, %d allowed captions", len(promptProfiles), len(config.ImageCaptionFormats))
	}
}

func TestProsePromptProfiles(t *testing.T) {
	profiles := []struct {
		name  string
		prose string
	}{
		{"z-image", `A sunlit corner bakery with a wooden sign reading "FRESH BREAD" above the door.`},
		{"z-anime", `An anime illustration of a bakery at dawn with a sign reading "FRESH BREAD". Clean line work.`},
		{"krea2", `A small corner bakery at dawn with a wooden sign reading "FRESH BREAD" in cream letters.`},
		{"flux2-klein", `A corner bakery at dawn, warm light spilling onto wet stones, a wooden sign reading "FRESH BREAD". Style: photograph. Mood: quiet.`},
		{"flux3-klein", `Wide shot of a small corner bakery at dawn with a wooden sign reading "FRESH BREAD" above the door.`},
		{"qwen-image-2.1", `The image is a wide photograph of a corner bakery whose sign reads "FRESH BREAD" and "夜市面馆" in crisp lettering.`},
	}

	png := base64.StdEncoding.EncodeToString([]byte("\x89PNG\r\n\x1a\n" + strings.Repeat("\x00", 16)))

	for _, p := range profiles {
		t.Run(p.name, func(t *testing.T) {
			prof := promptProfiles[p.name]
			if prof == nil || strings.TrimSpace(prof.system) == "" {
				t.Fatalf("missing embedded prompt profile %q", p.name)
			}

			t.Run("enhances plain prompt", func(t *testing.T) {
				fe := &fakeEnhancer{content: p.prose}
				c := newCaptionRigFor(t, p.name, fe, "{model: enhancer-a, timeout_seconds: 5}", true)
				const prompt = `a bakery at dawn with a sign that says "FRESH BREAD"`
				rec := c.send(t, txt2imgPath, `{"prompt":"a bakery at dawn with a sign that says \"FRESH BREAD\"","width":1344,"height":768}`, "")

				if got := c.sent(t); got != p.prose {
					t.Fatalf("sd-server prompt = %s\nwant %s", got, p.prose)
				}
				h := rec.Header()
				if got, _ := url.PathUnescape(h.Get("X-SD-Shim-Prompt-Original")); got != prompt || h.Get("X-SD-Shim-Prompt-Source") != "enhancer" {
					t.Fatalf("headers = %v", h)
				}
				chats := fe.chats()
				if len(chats) != 1 {
					t.Fatalf("enhancer asked %d times", len(chats))
				}
				msgs, _ := chats[0]["messages"].([]any)
				sys, _ := msgs[0].(map[string]any)
				user, _ := msgs[1].(map[string]any)
				if sys["content"] != prof.system {
					t.Fatalf("system prompt mismatch for %s", p.name)
				}
				if s, _ := user["content"].(string); !strings.Contains(s, "1344 pixels wide (x) by 768 pixels tall (y)") || !strings.HasSuffix(s, "Request: "+prompt) {
					t.Fatalf("user message = %q", s)
				}
			})

			t.Run("failure sends prompt verbatim", func(t *testing.T) {
				const prompt = `a shop window with a sign that says "CLOSED"`
				cases := []struct {
					name   string
					fe     *fakeEnhancer
					noLoad bool
				}{
					{name: "model not running", fe: &fakeEnhancer{content: p.prose}, noLoad: true},
					{name: "http 500", fe: &fakeEnhancer{status: http.StatusInternalServerError}},
					{name: "quoted text dropped", fe: &fakeEnhancer{content: p.prose}},
					{name: "json reply", fe: &fakeEnhancer{content: `{"prompt":"a shop window with a sign that says \"CLOSED\""}`}},
				}
				for _, tc := range cases {
					t.Run(tc.name, func(t *testing.T) {
						c := newCaptionRigFor(t, p.name, tc.fe, "{model: enhancer-a, timeout_seconds: 1}", !tc.noLoad)
						rec := c.send(t, txt2imgPath, `{"prompt":"a shop window with a sign that says \"CLOSED\""}`, "")
						if got := c.sent(t); got != prompt {
							t.Fatalf("sd-server prompt = %s, want verbatim", got)
						}
						if src := rec.Header().Get("X-SD-Shim-Prompt-Source"); src != "original" {
							t.Fatalf("source = %q", src)
						}
					})
				}
			})

			t.Run("leaves opt-out and img2img untouched", func(t *testing.T) {
				cases := []struct{ name, path, body string }{
					{"enhance_prompt false", txt2imgPath, `{"prompt":"a red car","enhance_prompt":false}`},
					{"img2img", "/sdapi/v1/img2img", `{"prompt":"a red car","init_images":["` + png + `"]}`},
				}
				for _, tc := range cases {
					t.Run(tc.name, func(t *testing.T) {
						fe := &fakeEnhancer{content: p.prose}
						c := newCaptionRigFor(t, p.name, fe, "{model: enhancer-a, timeout_seconds: 5}", true)
						rec := c.send(t, tc.path, tc.body, "")
						if got := c.sent(t); got != "a red car" {
							t.Fatalf("sd-server prompt = %q", got)
						}
						if len(fe.chats()) != 0 || rec.Header().Get("X-SD-Shim-Prompt-Source") != "" {
							t.Fatalf("enhancer asked %d times, source %q", len(fe.chats()), rec.Header().Get("X-SD-Shim-Prompt-Source"))
						}
					})
				}
			})
		})
	}
}

func TestQwenImage21CheckKeepsCJKQuotesAndRGBATrigger(t *testing.T) {
	const full = rgbaTrigger + " A red paper lantern."
	const sample = `The image is a wide photograph of a stall whose sign reads "夜市面馆".`
	cases := []struct {
		name, prompt, reply string
		ok                  bool
	}{
		{"curly quotes kept", `一家面馆，招牌写着“夜市面馆”`, sample, true},
		{"curly quotes translated", `一家面馆，招牌写着“夜市面馆”`, `The image is a wide photograph of a stall whose sign reads "NIGHT NOODLE HOUSE".`, false},
		{"corner quotes changed", `一家书店，招牌写着「旧书屋」`, `The image is a wide photograph of a shop whose sign reads "旧书店".`, false},
		{"full trigger kept", full, rgbaTrigger + " The image is a square illustration of a red paper lantern.", true},
		{"second sentence dropped", full, rgbaTriggerFirst + " The image is a square illustration of a red paper lantern.", false},
		{"first sentence alone kept", rgbaTriggerFirst + " A red paper lantern.", rgbaTriggerFirst + " The image is a square illustration of a red paper lantern.", true},
		{"trigger moved", full, "The image is a square illustration of a red paper lantern. " + rgbaTrigger, false},
	}
	prof := promptProfiles["qwen-image-2.1"]
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := prof.check(tc.prompt, tc.reply)
			if (err == nil) != tc.ok {
				t.Fatalf("check error = %v, want ok %v", err, tc.ok)
			}
		})
	}
}
