package router

import (
	"embed"
	"encoding/json"
	"io/fs"
	"path"
	"strings"
)

//go:embed ui/index.html
var uiIndexHTML string

//go:embed ui/style.css
var uiCSS string

//go:embed ui/app.js
var uiJS string

// uiMediaCaptureJS is the Playground mic and camera capture script. It loads
// before app.js.
//
//go:embed ui/mediacapture.js
var uiMediaCaptureJS string

// uiPixelJS is the 8-bit pixel field drawn behind the UI. It loads before app.js.
//
//go:embed ui/pixel.js
var uiPixelJS string

// uiHolidaysJS is the calendar engine from the calendar-easter-eggs skill, embedded unchanged
// (ui_eggs_test.go fails if it drifts from the skill's copy). uiEggsJS draws the GPU rooms and the
// small seasonal touches on top of it. Both load before app.js.
//
//go:embed ui/holidays.js
var uiHolidaysJS string

//go:embed ui/eggs.js
var uiEggsJS string

// uiAppJS is app.js as served, with the bundled family icons filled in.
var uiAppJS = strings.Replace(uiJS, "__EMBED_FAMILY_ICONS__", familyIconsJSON(), 1)

// webUIHTML is the operator shell served at /ui/. Assembled from go:embed
// files so the fleet needs only the model-router binary.
var webUIHTML = strings.NewReplacer(
	"__EMBED_CSS__", uiCSS,
	"__EMBED_PIXEL_JS__", uiPixelJS,
	"__EMBED_HOLIDAYS_JS__", uiHolidaysJS,
	"__EMBED_EGGS_JS__", uiEggsJS,
	"__EMBED_MEDIA_CAPTURE_JS__", uiMediaCaptureJS,
	"__EMBED_JS__", uiAppJS,
).Replace(uiIndexHTML)

//go:embed ui/families/*.svg
var familyIconFS embed.FS

// familyIconsJSON maps each family id (the file name) to its SVG markup.
func familyIconsJSON() string {
	icons := map[string]string{}
	files, _ := fs.Glob(familyIconFS, "ui/families/*.svg")
	for _, f := range files {
		b, _ := familyIconFS.ReadFile(f)
		icons[strings.TrimSuffix(path.Base(f), ".svg")] = strings.TrimSpace(string(b))
	}
	j, _ := json.Marshal(icons)
	return string(j)
}
