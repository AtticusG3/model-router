package router

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"model-router/internal/config"
)

// activityStore keeps finished Activity rows and their captures in an
// append-only JSON-lines file, so the Activity page survives a restart.
//
// Files: path is the live file; path.1, path.2 ... are older, rotated files
// (higher is older). The live file rotates once it reaches a segment (an
// eighth of the size cap), and the oldest files are dropped while the total
// is over the cap or a file is older than the age limit. Image previews are
// not stored; a restored row keeps its capture, thumbnail and audio.
type activityStore struct {
	mu      sync.Mutex
	path    string
	maxSize int64
	maxAge  time.Duration
	segment int64
	f       *os.File
	size    int64
	now     func() time.Time
	logf    func(format string, args ...any)
	// failed is set after a write error, so it is logged once, not per row.
	failed bool
}

// storeLine is one line of the file: a finished row (E, with its capture
// when it has one) or the deletion of a capture (Del).
type storeLine struct {
	E        *ActivityEntry   `json:"e,omitempty"`
	C        *ActivityCapture `json:"c,omitempty"`
	Blob     []byte           `json:"b,omitempty"`
	BlobType string           `json:"bt,omitempty"`
	Del      int              `json:"del,omitempty"`
}

func openActivityStore(c *config.ActivityStore, logf func(string, ...any)) (*activityStore, error) {
	s := &activityStore{
		path:    c.Path,
		maxSize: c.MaxMB << 20,
		maxAge:  time.Duration(c.MaxAgeDays) * 24 * time.Hour,
		now:     time.Now,
		logf:    logf,
	}
	s.segment = max(s.maxSize/8, 1<<20)
	if err := os.MkdirAll(filepath.Dir(s.path), 0o750); err != nil {
		return nil, err
	}
	if err := s.openLive(); err != nil {
		return nil, err
	}
	s.prune()
	return s, nil
}

func (s *activityStore) openLive() error {
	f, err := os.OpenFile(s.path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	st, err := f.Stat()
	if err != nil {
		f.Close()
		return err
	}
	s.f, s.size = f, st.Size()
	return nil
}

// files lists the store's files oldest first: path.N ... path.1, path.
func (s *activityStore) files() []string {
	matches, _ := filepath.Glob(s.path + ".*")
	type rot struct {
		name string
		n    int
	}
	var rs []rot
	for _, m := range matches {
		if n, err := strconv.Atoi(strings.TrimPrefix(m, s.path+".")); err == nil && n > 0 {
			rs = append(rs, rot{m, n})
		}
	}
	sort.Slice(rs, func(i, j int) bool { return rs[i].n > rs[j].n })
	out := make([]string, 0, len(rs)+1)
	for _, r := range rs {
		out = append(out, r.name)
	}
	return append(out, s.path)
}

// load reads every row back, oldest first, skipping rows past the age limit.
// A capture deleted later in the files is dropped. A broken line (a write cut
// short by a crash) is skipped.
func (s *activityStore) load() (rows []storeLine) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cutoff := s.now().Add(-s.maxAge)
	idx := map[int]int{}
	for _, name := range s.files() {
		f, err := os.Open(name)
		if err != nil {
			continue
		}
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 64<<10), maxCaptureBytes*2+(1<<20))
		for sc.Scan() {
			var l storeLine
			if json.Unmarshal(sc.Bytes(), &l) != nil {
				continue
			}
			switch {
			case l.Del > 0:
				if i, ok := idx[l.Del]; ok {
					// attachStore sets HasCapture from whether C is present.
					rows[i].C, rows[i].Blob, rows[i].BlobType = nil, nil, ""
				}
			case l.E != nil && !l.E.Timestamp.Before(cutoff):
				idx[l.E.ID] = len(rows)
				rows = append(rows, l)
			}
		}
		f.Close()
	}
	return rows
}

// append writes one line. Errors are logged once and then ignored, so a full
// disk never fails a request.
func (s *activityStore) append(l storeLine) {
	b, err := json.Marshal(l)
	if err != nil {
		return
	}
	b = append(b, '\n')
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.f == nil {
		return
	}
	if s.size > 0 && s.size+int64(len(b)) > s.segment {
		s.rotate()
	}
	n, err := s.f.Write(b)
	s.size += int64(n)
	if err != nil {
		if !s.failed && s.logf != nil {
			s.logf("activity store: write %s: %v (further errors not logged)", s.path, err)
		}
		s.failed = true
		return
	}
	s.failed = false
}

// rotate moves the live file to path.1 (shifting the others up) and starts a
// new one, then prunes. Caller holds s.mu.
func (s *activityStore) rotate() {
	s.f.Close()
	files := s.files()
	// files[:len-1] are the rotated ones, oldest (highest number) first.
	for i := 0; i < len(files)-1; i++ {
		n, _ := strconv.Atoi(strings.TrimPrefix(files[i], s.path+"."))
		_ = os.Rename(files[i], fmt.Sprintf("%s.%d", s.path, n+1))
	}
	_ = os.Rename(s.path, s.path+".1")
	if err := s.openLive(); err != nil {
		s.f = nil
		if s.logf != nil {
			s.logf("activity store: reopen %s: %v; history is no longer written", s.path, err)
		}
		return
	}
	s.pruneLocked()
}

func (s *activityStore) prune() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pruneLocked()
}

// pruneLocked drops rotated files, oldest first, while the total is over the
// size cap, and any rotated file last written before the age limit. The live
// file is never removed. Caller holds s.mu.
func (s *activityStore) pruneLocked() {
	files := s.files()
	var total int64
	sizes := make([]int64, len(files))
	mod := make([]time.Time, len(files))
	for i, name := range files {
		if st, err := os.Stat(name); err == nil {
			sizes[i], mod[i] = st.Size(), st.ModTime()
			total += st.Size()
		}
	}
	cutoff := s.now().Add(-s.maxAge)
	for i := 0; i < len(files)-1; i++ {
		if total > s.maxSize || mod[i].Before(cutoff) {
			if os.Remove(files[i]) == nil {
				total -= sizes[i]
			}
		}
	}
}

func (s *activityStore) close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.f != nil {
		s.f.Close()
		s.f = nil
	}
}
