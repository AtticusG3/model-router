package router

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"model-router/internal/config"
)

// ProcessState mirrors llama-swap's lifecycle states.
type ProcessState string

const (
	StateStopped  ProcessState = "stopped"
	StateStarting ProcessState = "starting"
	StateRunning  ProcessState = "running"
	StateStopping ProcessState = "stopping"
	StateFailed   ProcessState = "failed"
)

// Managed is a supervised backend process for one instance of a stanza.
type Managed struct {
	stanza *config.Stanza
	logger *Logger
	// id is the instance key: the model id, or "model#n" for extra copies.
	id string
	// command and env are rendered for this instance's port and GPU.
	command  string
	env      []string
	proxyURL string

	mu     sync.Mutex
	state  ProcessState
	proc   Proc
	port   int
	gpuIdx int
	// spawn, if set, overrides the GOOS spawnProc. Tests inject a fake.
	spawn    spawner
	lastUsed time.Time
	// readyAt is when this backend last reported healthy. HoldSeconds protects
	// it from eviction until readyAt+HoldSeconds, so a model with a long warm-up
	// is not yanked away before a client can reach it.
	readyAt time.Time
	// progress is the last numeric "progress" a loading health body reported.
	progress    float64
	hasProgress bool

	// loraMu serialises LoRA cache warms; loraWarmed records whether this
	// instance's cache has been filled. A restart clears the cache and the flag.
	loraMu     sync.Mutex
	loraWarmed bool

	stopCh chan struct{}
	// waitDone is closed by the single Wait owner (watch) when the process exits.
	waitDone chan struct{}
	// startWait is closed when the in-flight Start attempt finishes. Joiners block on it.
	startWait chan struct{}
	startErr  error
	// shutdown is closed by the router on process shutdown. Nil in tests that
	// never shut down. A nil channel never fires in select.
	shutdown <-chan struct{}
}

// State returns the current process state.
func (m *Managed) State() ProcessState {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.state
}

// stz is the stanza this backend currently follows. Apply swaps it when a
// reload changes anything but the launch.
func (m *Managed) stz() *config.Stanza {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.stanza
}

// retarget points a running backend at the reloaded stanza. The caller has
// checked that the launch is unchanged, so the process keeps running.
func (m *Managed) retarget(s *config.Stanza) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.stanza = s
	if instanceIndex(m.id) == 0 {
		m.proxyURL = s.Proxy
	}
}

// proxy is the upstream URL requests are sent to.
func (m *Managed) proxy() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.proxyURL
}

// readyTime is when the backend last reported healthy; zero if never.
func (m *Managed) readyTime() time.Time {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.readyAt
}

// markUsed resets the idle-TTL stale clock. Pool occupancy lives on Router.
func (m *Managed) markUsed() {
	m.mu.Lock()
	m.lastUsed = time.Now()
	m.mu.Unlock()
}

// loraWarmPath is the sd-server endpoint that fills its LoRA cache.
const loraWarmPath = "/sdapi/v1/loras"

// loraWarmClient bounds the LoRA cache warm call; the shim uses the same 30s.
var loraWarmClient = &http.Client{Timeout: 30 * time.Second}

// warmLoRAs asks sd-server to list its LoRAs, which fills the cache. A no-op
// once warmed unless force is set. The lock serialises concurrent warms so a
// burst of LoRA requests sends one GET.
func (m *Managed) warmLoRAs(force bool) bool {
	proxy := m.proxy()
	m.loraMu.Lock()
	defer m.loraMu.Unlock()
	if m.loraWarmed && !force {
		return true
	}
	resp, err := loraWarmClient.Get(proxy + loraWarmPath)
	if err != nil {
		m.logger.Warnf("%s: LoRA warm failed: %v", m.id, err)
		return false
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK {
		m.logger.Warnf("%s: LoRA warm returned %d", m.id, resp.StatusCode)
		return false
	}
	m.loraWarmed = true
	return true
}

// newManaged constructs a supervisor for a stanza. The port is the backend port.
func newManaged(s *config.Stanza, port int, logger *Logger) *Managed {
	return &Managed{
		stanza:   s,
		logger:   logger,
		id:       s.ModelID,
		command:  s.Command,
		env:      s.Env,
		proxyURL: s.Proxy,
		port:     port,
		state:    StateStopped,
		stopCh:   make(chan struct{}),
	}
}

// joinedStart is a Start error observed by a caller that waited on someone
// else's attempt. That caller must not release the reservation or stop the
// process; the owner does.
type joinedStart struct{ err error }

func (e joinedStart) Error() string { return e.err.Error() }
func (e joinedStart) Unwrap() error { return e.err }

// Start spawns the backend and waits for its health endpoint to return 200,
// or until the spin-up timeout. It returns the chosen GPU index on success.
//
// A second Start while this one is still spinning up waits for it instead of
// reporting success early. Callers (the upstream UI included) then proxy only
// once the backend is actually healthy.
//
// The process is deliberately NOT bound to the caller's context: a backend
// spawned for a peer load() must outlive the request that triggered it, or the
// process is killed as soon as the request completes. The health poll runs to
// the spin-up deadline even if the client disconnects (the model still becomes
// ready for the next request).
func (m *Managed) Start() (int, error) {
	m.mu.Lock()
	if m.state == StateRunning {
		idx := m.gpuIdx
		m.mu.Unlock()
		return idx, nil
	}
	if m.state == StateStarting {
		ch := m.startWait
		m.mu.Unlock()
		if ch != nil {
			<-ch
		}
		return m.joinedResult()
	}
	ch := make(chan struct{})
	m.startWait = ch
	m.startErr = nil
	m.state = StateStarting
	m.gpuIdx = -1
	m.stopCh = make(chan struct{})
	m.proc = nil
	m.waitDone = nil
	m.progress, m.hasProgress = 0, false
	m.loraMu.Lock()
	m.loraWarmed = false
	m.loraMu.Unlock()
	spawn := m.spawn
	cmd, env := m.command, m.env
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		if m.state != StateRunning && m.startErr == nil {
			m.startErr = fmt.Errorf("start failed for %s", m.id)
			m.state = StateFailed
		}
		m.mu.Unlock()
		close(ch)
	}()

	if spawn == nil {
		spawn = spawnProc
	}
	proc, err := spawn(cmd, env)
	if err != nil {
		return -1, m.fail(err)
	}

	m.mu.Lock()
	m.proc = proc
	m.waitDone = make(chan struct{})
	m.mu.Unlock()

	go m.copyLogs(proc.Stdout())
	go m.copyLogs(proc.Stderr())
	go m.watch()

	m.logger.Infof("started %s (pid %d, port %d)", m.id, proc.PID(), m.port)

	m.mu.Lock()
	stopCh := m.stopCh
	m.mu.Unlock()

	// Wait for health. Unload/evict closes stopCh so a non-generating
	// spin-up can be replaced instead of blocking admission for spin_up_seconds.
	spinUp := time.Duration(m.stz().SpinUpSeconds) * time.Second
	deadline := time.Now().Add(spinUp)
	healthOK := false
	var lastProgress float64
	seenProgress := false
	for time.Now().Before(deadline) {
		progress, hasProgress, err := m.health()
		if err == nil {
			healthOK = true
			break
		}
		// A new progress number proves the load is moving, so it buys a full
		// spin-up window from now. A repeat or a missing number does not.
		if hasProgress && (!seenProgress || progress != lastProgress) {
			lastProgress, seenProgress = progress, true
			m.mu.Lock()
			m.progress, m.hasProgress = progress, true
			m.mu.Unlock()
			deadline = time.Now().Add(spinUp)
		}
		m.mu.Lock()
		alive := m.proc != nil && m.proc.Alive()
		m.mu.Unlock()
		if !alive {
			return -1, m.fail(fmt.Errorf("exited during start for %s", m.id))
		}
		timer := time.NewTimer(500 * time.Millisecond)
		select {
		case <-stopCh:
			timer.Stop()
			return -1, m.fail(fmt.Errorf("stopped during start for %s", m.id))
		case <-timer.C:
		}
	}
	if !healthOK {
		m.logger.Errorf("health check for %s never returned 200 within %ds", m.id, m.stz().SpinUpSeconds)
		m.stop()
		return -1, m.fail(fmt.Errorf("health check timed out for %s", m.id))
	}

	// Confirm the *spawned* process is actually alive. The health endpoint can
	// be served by a foreign process that grabbed our port (e.g. an orphaned
	// backend from a previous instance), which would otherwise let us mark a
	// dead child as healthy and restart-loop forever.
	m.mu.Lock()
	aliveProc := m.proc
	m.mu.Unlock()
	if aliveProc == nil || !aliveProc.Alive() {
		m.logger.Errorf("%s: health passed but spawned process is not alive (port %d held by another process?)", m.id, m.port)
		m.stop()
		return -1, m.fail(fmt.Errorf("process not alive after health check for %s", m.id))
	}

	now := time.Now()
	m.mu.Lock()
	if m.state == StateStopping {
		m.mu.Unlock()
		return -1, m.fail(fmt.Errorf("stopped during start for %s", m.id))
	}
	m.state = StateRunning
	m.lastUsed = now
	m.readyAt = now
	m.mu.Unlock()

	// Record the GPU this model landed on (set by the router after Start).
	m.logger.Infof("%s healthy on port %d", m.id, m.port)

	// Fill the LoRA cache once the backend is ready so the first request that
	// names one is not rejected. A restart clears the cache and the flag.
	if m.stz().ImagePipeline != nil {
		go m.warmLoRAs(false)
	}

	return m.gpuIndex(), nil
}

func (m *Managed) joinedResult() (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.state == StateRunning {
		return m.gpuIdx, nil
	}
	if m.startErr != nil {
		return -1, joinedStart{err: m.startErr}
	}
	return -1, joinedStart{err: fmt.Errorf("model failed to start")}
}

func (m *Managed) shuttingDown() bool {
	if m.shutdown == nil {
		return false
	}
	select {
	case <-m.shutdown:
		return true
	default:
		return false
	}
}

func (m *Managed) gpuIndex() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.gpuIdx
}

// place renders the backend command for the GPU admission chose. A start
// already in flight keeps the command it spawned with.
func (m *Managed) place(gpu int) {
	cmd, env := m.stz().Render(instanceIndex(m.id), gpu)
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.state == StateStarting || m.state == StateRunning {
		return
	}
	m.command, m.env = cmd, env
}

// SetGPU records which GPU this backend was admitted to.
func (m *Managed) SetGPU(idx int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.gpuIdx = idx
}

// maxPartialLine bounds an unterminated line: a progress bar that only uses
// carriage returns never sends a newline.
const maxPartialLine = 16 << 10

// copyLogs feeds backend stdout/stderr to the upstream log ring. A read can end
// mid-line, so the unterminated tail is held until its newline arrives.
func (m *Managed) copyLogs(r io.Reader) {
	if r == nil {
		return
	}
	buf := make([]byte, 16<<10)
	var pending string
	emit := func(line string) {
		line = strings.TrimRight(line, "\r")
		if line == "" {
			return
		}
		if len(line) > 2000 {
			line = line[:2000] + "..."
		}
		m.logger.Upstreamf(m.id, "%s", line)
	}
	for {
		n, err := r.Read(buf)
		if n > 0 {
			pending += string(buf[:n])
			for {
				line, rest, ok := strings.Cut(pending, "\n")
				if !ok {
					break
				}
				emit(line)
				pending = rest
			}
			if len(pending) > maxPartialLine {
				emit(pending)
				pending = ""
			}
		}
		if err != nil {
			emit(pending)
			return
		}
	}
}

// health polls the stanza's health endpoint. When it is not healthy, a numeric
// "progress" field in a JSON body is returned so Start can extend spin-up.
func (m *Managed) health() (progress float64, hasProgress bool, err error) {
	url := fmt.Sprintf("http://127.0.0.1:%d%s", m.port, m.stz().HealthCheck)
	client := &http.Client{Timeout: 3 * time.Second}
	resp, err := client.Get(url)
	if err != nil {
		return 0, false, err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode == http.StatusOK {
		return 0, false, nil
	}
	var v struct {
		Progress *float64 `json:"progress"`
	}
	if json.Unmarshal(body, &v) == nil && v.Progress != nil {
		progress, hasProgress = *v.Progress, true
	}
	return progress, hasProgress, fmt.Errorf("health %s -> %d", url, resp.StatusCode)
}

// watch is the single Wait owner. It restarts the backend if it dies
// unexpectedly while it is supposed to be running (crash/restart).
func (m *Managed) watch() {
	m.mu.Lock()
	proc := m.proc
	waitDone := m.waitDone
	stopCh := m.stopCh
	m.mu.Unlock()
	if proc == nil {
		return
	}
	err := proc.Wait()
	if waitDone != nil {
		close(waitDone)
	}

	m.mu.Lock()
	wasRunning := m.state == StateRunning
	if wasRunning || m.state == StateStopping {
		m.state = StateStopped
	}
	m.mu.Unlock()

	if !wasRunning || m.shuttingDown() {
		return // intentional stop, or the process is shutting down
	}
	m.logger.Errorf("%s exited unexpectedly: %v", m.id, err)

	// Backoff restart, up to a cap. Keep trying while the router still wants
	// this model (i.e. it hasn't been explicitly unloaded).
	backoff := time.Second
	for {
		select {
		case <-stopCh:
			return
		case <-m.shutdown:
			return
		case <-time.After(backoff):
		}
		if m.shuttingDown() {
			return
		}
		m.mu.Lock()
		if m.state == StateStopping {
			m.mu.Unlock()
			return
		}
		m.mu.Unlock()
		m.logger.Infof("restarting %s", m.id)
		if _, err := m.Start(); err == nil {
			return
		}
		backoff *= 2
		if backoff > 30*time.Second {
			backoff = 30 * time.Second
		}
	}
}

// Stop gracefully stops the backend: SIGTERM to the process group, then SIGKILL
// after a short grace period.
func (m *Managed) Stop() {
	m.stop()
}

func (m *Managed) stop() {
	m.mu.Lock()
	if m.stopCh != nil {
		select {
		case <-m.stopCh:
		default:
			close(m.stopCh)
		}
	}
	proc := m.proc
	waitDone := m.waitDone
	m.state = StateStopping
	m.mu.Unlock()
	if proc == nil {
		m.mu.Lock()
		m.state = StateStopped
		m.mu.Unlock()
		return
	}
	_ = proc.SignalTerm()
	if waitDone == nil {
		m.mu.Lock()
		m.state = StateStopped
		m.mu.Unlock()
		return
	}
	select {
	case <-waitDone:
	case <-time.After(10 * time.Second):
		_ = proc.Kill()
		<-waitDone
	}
	m.mu.Lock()
	m.state = StateStopped
	m.mu.Unlock()
}

func (m *Managed) fail(err error) error {
	m.mu.Lock()
	m.state = StateFailed
	m.startErr = err
	m.mu.Unlock()
	m.logger.Errorf("[%s] %s", m.id, err.Error())
	return err
}

// IsStale reports whether a running backend has been idle longer than its TTL.
// ttl <= 0 means never stale (resident). SweepStale unloads a stale instance
// when it has no in-flight request; evictToFit also prefers stale occupants.
func (m *Managed) IsStale(now time.Time) bool {
	// A pinned stanza is never stale, whatever its TTL says: the sweep must
	// not unload a model a service is depending on.
	s := m.stz()
	if s.Pin {
		return false
	}
	ttl := s.IdleTTLSeconds
	if ttl <= 0 {
		return false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.state != StateRunning {
		return false
	}
	return now.Sub(m.lastUsed) > time.Duration(ttl)*time.Second
}

// InHold reports whether the stanza's hold window is still open: the backend
// became healthy less than HoldSeconds ago. Held models are not evicted for any
// reason, so a client has time to reach a model that just finished a long
// warm-up (calibration, cold load) before admission reclaims its VRAM.
// 0 = no hold. Only running backends hold; starting ones are protected anyway.
func (m *Managed) InHold(now time.Time) bool {
	hold := m.stz().HoldSeconds
	if hold <= 0 {
		return false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.state != StateRunning || m.readyAt.IsZero() {
		return false
	}
	return now.Before(m.readyAt.Add(time.Duration(hold) * time.Second))
}

func (m *Managed) setLastUsed(t time.Time) {
	m.mu.Lock()
	m.lastUsed = t
	m.mu.Unlock()
}
