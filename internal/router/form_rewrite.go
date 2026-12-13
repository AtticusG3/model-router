package router

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/url"
	"strings"
)

// errBadMultipart marks a multipart body that broke partway through being
// re-streamed (a bad part header, no closing boundary). Part of it has already
// gone upstream, so it cannot be resent as is; proxyTo answers 400, not 502.
var errBadMultipart = errors.New("malformed multipart body")

// rewriteJSONFields strips keys and sets top-level keys on a JSON object body.
// A key ending in "?" in set is written only when absent. Non-JSON or
// non-object bodies are left untouched.
func rewriteJSONFields(req *http.Request, strip []string, set map[string]any) error {
	if req.Body == nil || req.Body == http.NoBody {
		return nil
	}
	if !strings.Contains(req.Header.Get("Content-Type"), "application/json") {
		return nil
	}
	raw, err := io.ReadAll(req.Body)
	req.Body.Close()
	if err != nil {
		return err
	}
	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err != nil || obj == nil {
		req.Body = io.NopCloser(bytes.NewReader(raw))
		return nil
	}
	for _, k := range strip {
		delete(obj, k)
	}
	for k, v := range set {
		if bare, ifAbsent := strings.CutSuffix(k, "?"); ifAbsent {
			if _, exists := obj[bare]; !exists {
				obj[bare] = v
			}
			continue
		}
		obj[k] = v
	}
	out, err := json.Marshal(obj)
	if err != nil {
		return err
	}
	req.Body = io.NopCloser(bytes.NewReader(out))
	req.ContentLength = int64(len(out))
	return nil
}

// editFormField sets field to value in an application/x-www-form-urlencoded or
// multipart/form-data request body; any other body is left alone. A multipart
// body is streamed part by part so file uploads are never buffered.
func editFormField(req *http.Request, field, value string) error {
	if req.Body == nil || req.Body == http.NoBody {
		return nil
	}
	mt, params, err := mime.ParseMediaType(req.Header.Get("Content-Type"))
	if err != nil {
		return nil
	}
	switch mt {
	case "application/x-www-form-urlencoded":
		raw, err := io.ReadAll(req.Body)
		req.Body.Close()
		if err != nil {
			return err
		}
		vals, err := url.ParseQuery(string(raw))
		if err != nil {
			req.Body = io.NopCloser(bytes.NewReader(raw))
			return nil
		}
		vals.Set(field, value)
		out := vals.Encode()
		req.Body = io.NopCloser(strings.NewReader(out))
		req.ContentLength = int64(len(out))
	case "multipart/form-data":
		editMultipartField(req, params["boundary"], field, value)
	}
	return nil
}

// editMultipartField re-streams a multipart body with the same boundary,
// setting field to value. The new length is unknown, so the body goes chunked.
func editMultipartField(req *http.Request, boundary, field, value string) {
	pr, pw := io.Pipe()
	mw := multipart.NewWriter(pw)
	if boundary == "" || mw.SetBoundary(boundary) != nil {
		return
	}
	src := &srcReader{ReadCloser: req.Body}
	ctx := req.Context()
	stop := context.AfterFunc(ctx, func() { pr.CloseWithError(ctx.Err()) })
	go func() {
		defer stop()
		defer src.Close()
		err := copyPartsSetField(multipart.NewReader(src, boundary), mw, field, value)
		if err != nil && src.err == nil {
			err = fmt.Errorf("%w: %v", errBadMultipart, err)
		}
		pw.CloseWithError(err)
	}()
	req.Body, req.ContentLength = pr, -1
}

type srcReader struct {
	io.ReadCloser
	err error
}

func (s *srcReader) Read(p []byte) (int, error) {
	n, err := s.ReadCloser.Read(p)
	if err != nil && err != io.EOF {
		s.err = err
	}
	return n, err
}

func copyPartsSetField(mr *multipart.Reader, mw *multipart.Writer, field, value string) error {
	seen := false
	for {
		p, err := mr.NextRawPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		replace := false
		if p.FileName() == "" && p.FormName() == field {
			if seen {
				continue
			}
			seen = true
			replace = true
		}
		w, err := mw.CreatePart(p.Header)
		if err != nil {
			return err
		}
		if replace {
			_, err = io.WriteString(w, value)
		} else {
			_, err = io.Copy(w, p)
		}
		if err != nil {
			return err
		}
	}
	if !seen {
		if err := mw.WriteField(field, value); err != nil {
			return err
		}
	}
	return mw.Close()
}
