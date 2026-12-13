package router

import (
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"regexp"
	"strings"
)

//go:embed prompts/*.txt
var prosePromptFS embed.FS

// promptProfile is how one image_pipeline.caption family enhances a prompt:
// the enhancer's system prompt and user message, the check its reply must
// pass, and the prompt sent when the enhancer fails.
type promptProfile struct {
	system string
	user   func(prompt string, width, height int) string
	// check turns the enhancer's reply into the prompt sd-server gets, or
	// rejects it.
	check func(prompt, reply string) (string, error)
	// fallback is the prompt sent when the enhancer fails, with source
	// "template". nil sends the original prompt verbatim, with source
	// "original".
	fallback func(prompt string) string
}

// promptProfiles maps each image_pipeline.caption value to its profile.
// Structured JSON profiles (ideogram4, fibo-2.0) live in Go; plain-prose
// profiles are loaded from prompts/<name>.txt at init time.
var promptProfiles = map[string]*promptProfile{
	"ideogram4": &ideogram4Profile,
	"fibo-2.0":  &fibo2Profile,
}

func init() {
	entries, err := fs.ReadDir(prosePromptFS, "prompts")
	if err != nil {
		panic(fmt.Sprintf("read embedded prose prompts: %v", err))
	}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".txt") {
			continue
		}
		raw, err := fs.ReadFile(prosePromptFS, path.Join("prompts", entry.Name()))
		if err != nil {
			panic(fmt.Sprintf("read embedded prompt %s: %v", entry.Name(), err))
		}
		name := strings.TrimSuffix(entry.Name(), ".txt")
		check := checkedZImagePrompt
		if name == "qwen-image-2.1" {
			check = checkedQwenImage21Prompt
		}
		promptProfiles[name] = &promptProfile{
			system: string(raw),
			user:   canvasRequest,
			check:  check,
		}
	}
}

// canvasRequest is the enhancer's user message: the canvas size, so the
// enhancer can lay the scene out for it, then the raw prompt.
func canvasRequest(prompt string, width, height int) string {
	return fmt.Sprintf("Canvas: %d pixels wide (x) by %d pixels tall (y).\n\nRequest: %s", width, height, prompt)
}

// quotedText is a double-quoted span of a prompt: text the image must show.
var quotedText = regexp.MustCompile(`"([^"]+)"`)

// checkedZImagePrompt accepts a non-empty prose reply that keeps every quoted
// span of the prompt word for word, so requested on-image text is not lost.
func checkedZImagePrompt(prompt, content string) (string, error) {
	out := strings.TrimSpace(codeFence.ReplaceAllString(strings.TrimSpace(content), ""))
	if out == "" {
		return "", errors.New("enhancer prompt is empty")
	}
	if isJSONObject(out) {
		return "", errors.New("enhancer prompt is a JSON object, not prose")
	}
	for _, m := range quotedText.FindAllStringSubmatch(prompt, -1) {
		if !strings.Contains(out, m[1]) {
			return "", fmt.Errorf("enhancer prompt dropped the quoted text %q", m[1])
		}
	}
	return out, nil
}

// cjkQuotedText is on-image text in curly or corner-bracket quotes, the way
// Chinese and Japanese requests usually mark it.
var cjkQuotedText = regexp.MustCompile(`“([^”]+)”|「([^」]+)」`)

// The Qwen-Image 2.1 transparency trigger. A request may use the first sentence
// alone or both.
const (
	rgbaTriggerFirst = "This is an RGBA image with transparency."
	rgbaTrigger      = rgbaTriggerFirst + " The image has alpha channel and the background is transparent."
)

// checkedQwenImage21Prompt is the prose check plus two rules: every CJK-quoted
// span of the prompt stays word for word, and an RGBA trigger the prompt opens
// with still opens the reply.
func checkedQwenImage21Prompt(prompt, content string) (string, error) {
	out, err := checkedZImagePrompt(prompt, content)
	if err != nil {
		return "", err
	}
	for _, m := range cjkQuotedText.FindAllStringSubmatch(prompt, -1) {
		if text := m[1] + m[2]; !strings.Contains(out, text) {
			return "", fmt.Errorf("enhancer prompt dropped the quoted text %q", text)
		}
	}
	prompt = strings.TrimSpace(prompt)
	for _, t := range []string{rgbaTrigger, rgbaTriggerFirst} {
		if strings.HasPrefix(prompt, t) {
			if !strings.HasPrefix(out, t) {
				return "", fmt.Errorf("enhancer prompt does not open with %q", t)
			}
			break
		}
	}
	return out, nil
}
