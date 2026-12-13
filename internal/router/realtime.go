package router

import (
	"bufio"
	"bytes"
	"crypto/sha1"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"
)

// realtimeFirstFrameWait is how long a realtime upgrade with no model in the
// URL waits for the client's first frame. A var so tests can shorten it.
var realtimeFirstFrameWait = 5 * time.Second

// sessionMinute is one session_max_minutes unit. A var so tests can shorten it.
var sessionMinute = time.Minute

// maxFirstFrame bounds the first client frame the router reads for a model id.
const maxFirstFrame = 1 << 20

// isWebsocketUpgrade reports whether req asks to switch to a websocket.
func isWebsocketUpgrade(req *http.Request) bool {
	return strings.EqualFold(req.Header.Get("Upgrade"), "websocket")
}

// sessionWriter wraps a proxied websocket upgrade. Once the connection is
// hijacked it counts the session on model_router_realtime_sessions until the
// proxy returns, and closes it with 1001 at session_max_minutes. The proxy call
// it runs under already holds the instance's occupancy slot, so the idle sweep
// and eviction treat the model as busy for the whole session.
type sessionWriter struct {
	http.ResponseWriter
	r     *Router
	model string
	ws    *wsConn
	timer *time.Timer
}

func (s *sessionWriter) Unwrap() http.ResponseWriter { return s.ResponseWriter }

// Hijack hands the proxy the client connection wrapped in a wsConn, which
// counts frames for the Activity row and can send the 1001 close. The 101 head
// still goes out through the inner ReadWriter, so it is not read as a frame;
// ReverseProxy copies frames over the returned conn.
func (s *sessionWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	conn, brw, err := http.NewResponseController(s.ResponseWriter).Hijack()
	if err != nil {
		return nil, nil, err
	}
	// Bytes the server read ahead of the hijack come first, then the socket.
	src := io.Reader(conn)
	if n := brw.Reader.Buffered(); n > 0 {
		ahead, _ := brw.Reader.Peek(n)
		src = io.MultiReader(bytes.NewReader(ahead), conn)
	}
	s.ws = &wsConn{Conn: conn, r: src}
	s.r.metrics.AddRealtimeSession(s.model, 1)
	if n := s.r.cfg().SessionMaxMinutes; n > 0 {
		s.timer = time.AfterFunc(time.Duration(n)*sessionMinute, s.ws.goAway)
	}
	return s.ws, bufio.NewReadWriter(bufio.NewReader(s.ws), brw.Writer), nil
}

// end runs when the proxy returns, which for an upgrade is when the session
// closes.
func (s *sessionWriter) end() {
	if s.ws == nil {
		return
	}
	if s.timer != nil {
		s.timer.Stop()
	}
	s.r.metrics.AddRealtimeSession(s.model, -1)
}

// upgradedWriter stands in for the client's writer once the router has
// answered a websocket upgrade itself. The backend's own 101 head is dropped,
// and an HTTP error written instead of a 101 becomes a close frame on finish,
// since a status line cannot follow a 101.
type upgradedWriter struct {
	conn     net.Conn // replays the frames read while picking the model
	h        http.Header
	status   int
	reason   bytes.Buffer
	hijacked bool
	gone     bool // the client left before a model was picked
}

func (u *upgradedWriter) Header() http.Header { return u.h }

func (u *upgradedWriter) WriteHeader(code int) {
	if u.status == 0 {
		u.status = code
	}
}

func (u *upgradedWriter) Write(p []byte) (int, error) {
	u.WriteHeader(http.StatusOK)
	// A close reason holds at most 123 bytes.
	if n := 123 - u.reason.Len(); n > 0 {
		u.reason.Write(p[:min(n, len(p))])
	}
	return len(p), nil
}

func (u *upgradedWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	u.hijacked = true
	return u.conn, bufio.NewReadWriter(bufio.NewReader(u.conn), bufio.NewWriter(io.Discard)), nil
}

// finish closes the client connection unless the proxy took it over: with
// 1008 and the error text for a 4xx (no such model), else 1011.
func (u *upgradedWriter) finish() {
	if u.hijacked {
		return // the proxy closes the connection when the session ends
	}
	if !u.gone {
		code := 1011
		if u.status > 0 && u.status < 500 {
			code = 1008
		}
		reason := bytes.TrimSpace(u.reason.Bytes())
		frame := []byte{0x88, byte(2 + len(reason)), byte(code >> 8), byte(code)}
		_, _ = u.conn.Write(append(frame, reason...))
	}
	_ = u.conn.Close()
}

// answerUpgrade serves a websocket upgrade that names no model in the URL. It
// answers the handshake itself, waits realtimeFirstFrameWait for the client's
// first frame and copies its session.model (sent in session.update) into the
// query, so the session then routes like ?model= would, peer rewrite included.
// The frames it read reach the backend unchanged, ahead of the rest. With no
// model in the frame, or no frame in time, the path's api_type default serves
// the session. nil means the connection cannot be taken over (no key, or a
// writer that cannot hijack), so the request carries on as plain HTTP.
func (r *Router) answerUpgrade(w http.ResponseWriter, req *http.Request) *upgradedWriter {
	key := req.Header.Get("Sec-WebSocket-Key")
	if key == "" {
		return nil
	}
	conn, brw, err := http.NewResponseController(w).Hijack()
	if err != nil {
		return nil
	}
	u := &upgradedWriter{conn: conn, h: http.Header{}}
	sum := sha1.Sum([]byte(key + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11")) // RFC 6455 accept GUID
	head := "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n" +
		"Sec-WebSocket-Accept: " + base64.StdEncoding.EncodeToString(sum[:]) + "\r\n"
	// shortcut: echoes the client's first offered subprotocol, not the backend's pick, dial the backend before answering if a client needs another.
	if p, _, _ := strings.Cut(req.Header.Get("Sec-WebSocket-Protocol"), ","); strings.TrimSpace(p) != "" {
		head += "Sec-WebSocket-Protocol: " + strings.TrimSpace(p) + "\r\n"
	}
	// No extension was agreed with the client, so the backend must not agree one.
	req.Header.Del("Sec-WebSocket-Extensions")
	if _, err := brw.WriteString(head + "\r\n"); err != nil || brw.Flush() != nil {
		u.gone = true
		return u
	}
	var read bytes.Buffer
	_ = conn.SetReadDeadline(time.Now().Add(realtimeFirstFrameWait))
	text, err := readFirstText(io.TeeReader(brw.Reader, &read), maxFirstFrame)
	_ = conn.SetReadDeadline(time.Time{})
	if err != nil && !errors.Is(err, os.ErrDeadlineExceeded) {
		u.gone = true
		return u
	}
	ahead, _ := brw.Reader.Peek(brw.Reader.Buffered())
	u.conn = &wsConn{Conn: conn, r: io.MultiReader(bytes.NewReader(append(read.Bytes(), ahead...)), conn)}
	var ev struct {
		Session struct {
			Model string `json:"model"`
		} `json:"session"`
	}
	if json.Unmarshal(text, &ev) == nil && ev.Session.Model != "" {
		q := req.URL.Query()
		q.Set("model", ev.Session.Model)
		req.URL.RawQuery = q.Encode()
	}
	return u
}

// readFirstText reads client frames up to the first data frame and returns its
// unmasked payload when that is a text frame of at most limit bytes; nil for a
// binary, continuation or larger frame, whose payload is left unread. Control
// frames before it are read past, and a close frame is io.EOF.
func readFirstText(r io.Reader, limit uint64) ([]byte, error) {
	for {
		var h [14]byte
		if _, err := io.ReadFull(r, h[:2]); err != nil {
			return nil, err
		}
		op, n, ext, maskLen := h[0]&0x0f, uint64(h[1]&0x7f), 0, 0
		switch n {
		case 126:
			ext = 2
		case 127:
			ext = 8
		}
		if h[1]&0x80 != 0 {
			maskLen = 4
		}
		rest := h[2 : 2+ext+maskLen]
		if _, err := io.ReadFull(r, rest); err != nil {
			return nil, err
		}
		switch ext {
		case 2:
			n = uint64(binary.BigEndian.Uint16(rest))
		case 8:
			n = binary.BigEndian.Uint64(rest)
		}
		if n > limit || (op < 8 && op != 1) {
			return nil, nil
		}
		payload := make([]byte, n)
		if _, err := io.ReadFull(r, payload); err != nil {
			return nil, err
		}
		switch op {
		case 1:
			if maskLen == 4 {
				for i := range payload {
					payload[i] ^= rest[ext+i%4]
				}
			}
			return payload, nil
		case 8:
			return nil, io.EOF
		}
	}
}

// wsConn is the client side of a proxied websocket session. It counts frames
// each way for the Activity row and never holds a payload.
type wsConn struct {
	net.Conn
	r       io.Reader
	mu      sync.Mutex
	in, out wsFrames
	code    int
	wmu     sync.Mutex // orders proxy writes with goAway's close frame
	ending  bool       // goAway waits for the frame in flight to finish
	ended   bool       // the close frame is out; later writes are refused
}

func (c *wsConn) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.note(&c.in, p[:n])
	return n, err
}

func (c *wsConn) Write(p []byte) (int, error) {
	c.wmu.Lock()
	defer c.wmu.Unlock()
	if c.ended {
		return 0, net.ErrClosed
	}
	n, err := c.Conn.Write(p)
	c.note(&c.out, p[:n])
	if c.ending {
		c.sendGoingAway()
	}
	return n, err
}

// goAway ends the session with close code 1001 (going away) as soon as the
// client stream is between frames, so a close never lands inside a frame the
// backend is part way through.
func (c *wsConn) goAway() {
	c.wmu.Lock()
	defer c.wmu.Unlock()
	c.ending = true
	c.sendGoingAway()
}

// sendGoingAway writes the 1001 close frame if no frame is part sent, then
// gives the client a second to answer before the proxy's read ends. The
// caller holds wmu.
func (c *wsConn) sendGoingAway() {
	c.mu.Lock()
	between := c.out.left == 0 && len(c.out.hdr) == 0
	c.mu.Unlock()
	if !between || c.ended {
		return
	}
	c.ended = true
	frame := []byte{0x88, 0x02, 0x03, 0xe9}
	if _, err := c.Conn.Write(frame); err == nil {
		c.note(&c.out, frame)
	}
	_ = c.Conn.SetReadDeadline(time.Now().Add(time.Second))
}

// CloseWrite keeps the half-close the proxy sends the client when the backend
// ends; the embedded net.Conn alone would hide it.
func (c *wsConn) CloseWrite() error {
	if cw, ok := c.Conn.(interface{ CloseWrite() error }); ok {
		return cw.CloseWrite()
	}
	return nil
}

func (c *wsConn) note(f *wsFrames, p []byte) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if code := f.feed(p); code != 0 && c.code == 0 {
		c.code = code
	}
}

// counts returns the frames each way and the first close code either side sent.
func (c *wsConn) counts() (in, out, code int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.in.n, c.out.n, c.code
}

// wsFrames follows one direction of a websocket stream (RFC 6455 framing),
// counting frames and reading the status code of a close frame.
type wsFrames struct {
	n      int
	hdr    []byte
	left   uint64 // payload bytes of the current frame not yet seen
	close  bool   // the current frame is a close frame
	masked bool
	mask   [4]byte
	seen   int // close payload bytes read, up to the 2-byte code
	code   [2]byte
}

// feed consumes the next bytes of the stream. It returns the close code when
// this chunk completes one, else 0.
func (f *wsFrames) feed(p []byte) (closeCode int) {
	for len(p) > 0 {
		if f.left == 0 {
			f.hdr = append(f.hdr, p[0])
			p = p[1:]
			need := 2
			if len(f.hdr) >= 2 {
				switch f.hdr[1] & 0x7f {
				case 126:
					need += 2
				case 127:
					need += 8
				}
				if f.hdr[1]&0x80 != 0 {
					need += 4
				}
			}
			if len(f.hdr) < need {
				continue
			}
			size, rest := uint64(f.hdr[1]&0x7f), f.hdr[2:]
			switch size {
			case 126:
				size, rest = uint64(binary.BigEndian.Uint16(rest)), rest[2:]
			case 127:
				size, rest = binary.BigEndian.Uint64(rest), rest[8:]
			}
			f.masked = len(rest) == 4
			copy(f.mask[:], rest)
			f.n++
			f.close = f.hdr[0]&0x0f == 8
			f.seen = 0
			f.left = size
			f.hdr = f.hdr[:0]
			continue
		}
		n := len(p)
		if uint64(n) > f.left {
			n = int(f.left)
		}
		if f.close && f.seen < 2 {
			for _, b := range p[:n] {
				if f.seen == 2 {
					break
				}
				if f.masked {
					b ^= f.mask[f.seen]
				}
				f.code[f.seen] = b
				f.seen++
			}
			if f.seen == 2 {
				closeCode = int(binary.BigEndian.Uint16(f.code[:]))
			}
		}
		f.left -= uint64(n)
		p = p[n:]
	}
	return closeCode
}
