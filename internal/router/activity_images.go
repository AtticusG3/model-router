package router

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	_ "image/png"
	"net/http"
	"strings"
)

// thumbFromImageResponse returns a downscaled JPEG thumbnail decoded from the
// first image in an image-generation response — sd.cpp's images[] or the
// OpenAI data[].b64_json. The second return says why no thumbnail was made, so
// a decode failure is not mistaken for a body that never held an image; it is
// empty when a thumbnail was made or the body simply has no image.
func thumbFromImageResponse(body []byte) ([]byte, string) {
	if len(body) == 0 {
		return nil, ""
	}
	var obj struct {
		Images []string `json:"images"`
		Data   []struct {
			B64JSON string `json:"b64_json"`
			URL     string `json:"url"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &obj); err != nil {
		return nil, "response is not complete JSON: " + err.Error()
	}
	var enc string
	for _, s := range obj.Images {
		if s != "" {
			enc = s
			break
		}
	}
	if enc == "" {
		for _, d := range obj.Data {
			if d.B64JSON != "" {
				enc = d.B64JSON
				break
			}
			if d.URL != "" {
				enc = d.URL
				break
			}
		}
	}
	if i := strings.Index(enc, ";base64,"); i >= 0 {
		enc = enc[i+len(";base64,"):]
	}
	if enc == "" {
		return nil, ""
	}
	raw, err := base64.StdEncoding.DecodeString(enc)
	if err != nil {
		// An OpenAI response_format:"url" body carries a link, not bytes; the
		// UI reads that URL straight from the capture, so it is not a failure.
		if strings.HasPrefix(enc, "http") {
			return nil, ""
		}
		return nil, "image base64 decode failed: " + err.Error()
	}
	src, err := decodeImage(raw)
	if err != nil {
		return nil, "image decode failed: " + err.Error()
	}
	out, err := encodeJPEG(src, maxThumbEdge, 80)
	if err != nil {
		return nil, "thumbnail encode failed: " + err.Error()
	}
	return out, ""
}

// imagePreviews decodes each base64 image in a JSON body, in the order
// clipJSON numbers its "[image n: …]" placeholders, into a JPEG with its long
// edge at most maxPreviewEdge. A slot is empty when that image could not be read.
func imagePreviews(body []byte) []preview {
	strs, ok := longJSONStrings(body)
	if !ok {
		return nil
	}
	return imagePreviewsFromStrings(strs)
}

func imagePreviewsFromStrings(strs []jsonString) []preview {
	var out []preview
	for _, s := range strs {
		if s.img == "" {
			continue
		}
		var p preview
		// decodeB64Image checks the decoded bytes are a PNG, JPEG or WEBP.
		raw := decodeB64Image(s.val)
		if src, err := decodeImage(raw); err == nil {
			if jpg, err := encodeJPEG(src, maxPreviewEdge, 85); err == nil {
				p = preview{jpg, "image/jpeg"}
			}
		} else if raw != nil && errors.Is(err, image.ErrFormat) {
			// shortcut: a WEBP (no decoder in the standard library) is kept as sent, add golang.org/x/image/webp if large ones crowd the ring.
			p = preview{raw, http.DetectContentType(raw)}
		}
		out = append(out, p)
	}
	return out
}

func encodeJPEG(src image.Image, maxEdge, quality int) ([]byte, error) {
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, downscale(src, maxEdge), &jpeg.Options{Quality: quality}); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// decodeImage decodes raw unless its header declares more than maxDecodePixels.
func decodeImage(raw []byte) (image.Image, error) {
	cfg, _, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || int64(cfg.Width)*int64(cfg.Height) > maxDecodePixels {
		return nil, fmt.Errorf("%dx%d is over the %d MP decode limit", cfg.Width, cfg.Height, maxDecodePixels/1_000_000)
	}
	src, _, err := image.Decode(bytes.NewReader(raw))
	return src, err
}

// downscale returns src scaled so its long edge is at most max pixels, sampling
// the nearest source pixel.
// shortcut: nearest-neighbour, swap in a box filter if thumbnails look aliased.
func downscale(src image.Image, max int) image.Image {
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= max && h <= max {
		return src
	}
	nw, nh := max, max
	if w >= h {
		nh = h * max / w
	} else {
		nw = w * max / h
	}
	if nw < 1 {
		nw = 1
	}
	if nh < 1 {
		nh = 1
	}
	dst := image.NewRGBA(image.Rect(0, 0, nw, nh))
	for y := range nh {
		for x := range nw {
			dst.Set(x, y, src.At(b.Min.X+x*w/nw, b.Min.Y+y*h/nh))
		}
	}
	return dst
}
