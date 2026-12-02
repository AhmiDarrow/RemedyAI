package httpapi

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/AhmiDarrow/RemedyAI/native/go/core"
	"github.com/AhmiDarrow/RemedyAI/native/go/secret"
)

// maxTermSide is ConPTY's largest size per side (a signed 16-bit COORD).
const maxTermSide = 32767

const (
	idleKeepaliveS = 10.0
	idleGraceS     = 60.0
	readChunk      = 8192
	maxInputBytes  = 65536
	maxQueueBytes  = 512 * 1024
	maxSSEBatch    = 16 * 1024
	winUTF8Init    = "[Console]::OutputEncoding=[System.Text.Encoding]::UTF8;" +
		" [Console]::InputEncoding=[System.Text.Encoding]::UTF8;" +
		" chcp 65001 > $null"
)

var ansiRE = regexp.MustCompile(
	`\x1b\[[0-9;?]*[ -/]*[@-~]` +
		`|\x1b\][^\x07]*(?:\x07|\x1b\\)` +
		`|\x1b[()][0-9A-Za-z]` +
		`|\x1b[=>]`,
)

// TerminalProc is the ConPTY / test-double process surface.
type TerminalProc interface {
	Write(data []byte) error
	ReadSync(n int) ([]byte, error)
	Poll() *int
	Kill()
	Resize(cols, rows int) error
}

// TerminalSpawnFunc is a test hook (cwd, cols, rows) -> proc.
type TerminalSpawnFunc func(cwd string, cols, rows int) (TerminalProc, error)

type terminalSession struct {
	id         string
	proc       TerminalProc
	cwd        string
	q          chan []byte
	closed     bool
	returnCode *int
	created    time.Time
	dropped    int
	mu         sync.Mutex
	idleTimer  *time.Timer
}

type terminalRegistry struct {
	mu    sync.Mutex
	byID  map[string]*terminalSession
	spawn TerminalSpawnFunc
}

func newTerminalRegistry() *terminalRegistry {
	return &terminalRegistry{byID: make(map[string]*terminalSession)}
}

func stripANSI(text string) string {
	text = ansiRE.ReplaceAllString(text, "")
	var b strings.Builder
	for _, r := range text {
		if r == '\n' || r == '\t' || r == '\r' || r >= 32 {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func pickShell() (string, []string) {
	if runtime.GOOS == "windows" {
		args := []string{"-NoLogo", "-NoProfile", "-NoExit", "-Command", winUTF8Init}
		pf := os.Getenv("ProgramFiles")
		if pf == "" {
			pf = `C:\Program Files`
		}
		pf86 := os.Getenv("ProgramFiles(X86)")
		if pf86 == "" {
			pf86 = `C:\Program Files (x86)`
		}
		sysroot := os.Getenv("SystemRoot")
		if sysroot == "" {
			sysroot = `C:\Windows`
		}
		for _, c := range []string{
			filepath.Join(pf, "PowerShell", "7", "pwsh.exe"),
			filepath.Join(pf86, "PowerShell", "7", "pwsh.exe"),
			filepath.Join(sysroot, "System32", "WindowsPowerShell", "v1.0", "powershell.exe"),
			`C:\Windows\System32\WindowsPowerShell\v1.0\powershell.exe`,
		} {
			if st, err := os.Stat(c); err == nil && !st.IsDir() {
				return c, args
			}
		}
		// Fail closed: no absolute shell found (Go cannot soft-fallback via os/exec).
		return "", nil
	}
	shell := strings.TrimSpace(os.Getenv("SHELL"))
	if shell == "" {
		shell = "/bin/sh"
	}
	if st, err := os.Stat(shell); err == nil && !st.IsDir() {
		return shell, []string{"-i"}
	}
	if st, err := os.Stat("/bin/sh"); err == nil && !st.IsDir() {
		return "/bin/sh", nil
	}
	return "", nil
}

func defaultTerminalCWD(homeDir string) string {
	cfg := LoadConfig(homeDir)
	raw := strings.TrimSpace(cfgString(cfg, "project_path", ""))
	if !isUnsetProjectPath(raw) && !isPackagedInstallDir(raw) {
		if st, err := os.Stat(raw); err == nil && st.IsDir() {
			abs, err := filepath.Abs(raw)
			if err == nil {
				return abs
			}
			return raw
		}
	}
	if owner := defaultOwnerFilesBase(); owner != "" {
		return owner
	}
	return ""
}

func (reg *terminalRegistry) setSpawnOverride(fn TerminalSpawnFunc) {
	reg.mu.Lock()
	reg.spawn = fn
	reg.mu.Unlock()
}

func (reg *terminalRegistry) open(homeDir, cwd string, cols, rows, limit int) (*terminalSession, string, error) {
	reg.mu.Lock()
	defer reg.mu.Unlock()
	if limit > 0 && len(reg.byID) >= limit {
		return nil, "", fmt.Errorf("%d terminals are open, the most terminal_max allows; close one or raise terminal_max in Settings", len(reg.byID))
	}
	if cwd != "" {
		if st, err := os.Stat(cwd); err != nil || !st.IsDir() {
			cwd = defaultTerminalCWD(homeDir)
		}
	} else {
		cwd = defaultTerminalCWD(homeDir)
	}
	var proc TerminalProc
	var err error
	shellName := ""
	if reg.spawn != nil {
		proc, err = reg.spawn(cwd, cols, rows)
		if err != nil {
			return nil, "", err
		}
		shell, _ := pickShell()
		shellName = filepath.Base(shell)
	} else {
		shell, args := pickShell()
		if shell == "" {
			return nil, "", fmt.Errorf("no absolute shell found")
		}
		shellName = filepath.Base(shell)
		argv := append([]string{shell}, args...)
		proc, err = spawnConptyTerminal(homeDir, argv, cwd, cols, rows)
		if err != nil {
			return nil, "", err
		}
	}
	sess := &terminalSession{
		id:      fmt.Sprintf("term-%s", randomHex(12)),
		proc:    proc,
		cwd:     cwd,
		q:       make(chan []byte, 64),
		created: time.Now(),
	}
	go sess.pump()
	reg.byID[sess.id] = sess
	return sess, shellName, nil
}

func spawnConptyTerminal(homeDir string, argv []string, cwd string, cols, rows int) (TerminalProc, error) {
	if runtime.GOOS != "windows" {
		return nil, fmt.Errorf("%w: ConPTY is Windows-only; no pipe fallback in Go", core.ErrUnavailable)
	}
	ok, err := core.ConptyAvailable()
	if err != nil {
		return nil, fmt.Errorf("ConPTY unavailable: %w", err)
	}
	if !ok {
		// Fail closed (Python soft-falls back to pipes; Go cannot use os/exec).
		return nil, fmt.Errorf("%w: ConPTY not supported on this host", core.ErrUnsupported)
	}
	key, err := secret.EnsureHostSigningKey(ResolveHomeDir(homeDir))
	if err != nil {
		return nil, err
	}
	if err := core.EnsureSigningKey(key); err != nil {
		return nil, err
	}
	env := map[string]string{}
	for _, e := range os.Environ() {
		if i := strings.IndexByte(e, '='); i > 0 {
			env[e[:i]] = e[i+1:]
		}
	}
	token, nowMS, err := core.IssueProcessSpawnToken(argv, env, false, false)
	if err != nil {
		return nil, err
	}
	c, r := uint16(cols), uint16(rows)
	if c == 0 {
		c = 120
	}
	if r == 0 {
		r = 40
	}
	var handle uint64
	if err := core.WithWriteJail(nil, func() error {
		var err error
		_, handle, err = core.ConptySpawnAuthorized(argv, cwd, env, false, c, r, token, "", "", false, nowMS)
		return err
	}); err != nil {
		return nil, err
	}
	return &conptyProc{handle: handle}, nil
}

type conptyProc struct {
	handle     uint64
	returnCode *int
	mu         sync.Mutex
	// Kill closes in three steps so nothing touches the session after it is
	// freed and nothing waits on a read that cannot end:
	//  1. closing stops new short calls (write, resize, poll); Kill waits for
	//     the ones in flight, so none races the shutdown.
	//  2. The core shuts the console down while the reader keeps draining it
	//     (before Windows 11 24H2, ClosePseudoConsole waits until its last
	//     output has been read). The shutdown ends the read with EOF.
	//  3. freeing stops new reads; Kill waits for the last one, then frees.
	closing bool
	freeing bool
	calls   sync.WaitGroup // short calls in flight
	reads   sync.WaitGroup // the blocking read in flight
}

// useCall returns the live handle for a short call, or false once the terminal
// is closing. The caller must call p.calls.Done when its call returns.
func (p *conptyProc) useCall() (uint64, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closing || p.handle == 0 {
		return 0, false
	}
	p.calls.Add(1)
	return p.handle, true
}

// useRead is useCall for the blocking read, which keeps going while the
// console shuts down and stops only once the session is about to be freed.
func (p *conptyProc) useRead() (uint64, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.freeing || p.handle == 0 {
		return 0, false
	}
	p.reads.Add(1)
	return p.handle, true
}

func (p *conptyProc) Write(data []byte) error {
	h, ok := p.useCall()
	if !ok {
		return errors.New("terminal has exited")
	}
	defer p.calls.Done()
	_, err := core.ConptyWrite(h, data)
	return err
}

// ReadSync blocks until output arrives, or returns EOF once the console has
// been shut down.
func (p *conptyProc) ReadSync(n int) ([]byte, error) {
	h, ok := p.useRead()
	if !ok {
		return nil, io.EOF
	}
	defer p.reads.Done()
	return core.ConptyRead(h, n)
}

func (p *conptyProc) Poll() *int {
	p.mu.Lock()
	if p.returnCode != nil {
		rc := p.returnCode
		p.mu.Unlock()
		return rc
	}
	p.mu.Unlock()
	h, ok := p.useCall()
	if !ok {
		p.mu.Lock()
		defer p.mu.Unlock()
		return p.returnCode
	}
	code, err := core.ConptyPoll(h)
	p.calls.Done()
	if err != nil || code == nil {
		return nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.returnCode == nil {
		c := int(*code)
		p.returnCode = &c
	}
	return p.returnCode
}

func (p *conptyProc) Kill() {
	p.mu.Lock()
	if p.closing || p.handle == 0 {
		p.mu.Unlock()
		return
	}
	p.closing = true
	h := p.handle
	if p.returnCode == nil {
		c := 1
		p.returnCode = &c
	}
	p.mu.Unlock()
	p.calls.Wait()
	if err := core.ConptyShutdown(h); err != nil {
		// A core older than this runtime cannot end a blocked read without
		// freeing the memory that read is using. Stop the shell and keep the
		// session allocated rather than free it under the reader.
		// shortcut: leaks one console session per close on a mismatched core; the core and runtime ship together, so this only happens on a broken install.
		_ = core.ConptyKill(h)
		_ = core.ConptyClosePipe(h, core.ConptyPipeStdin)
		p.mu.Lock()
		p.freeing, p.handle = true, 0
		p.mu.Unlock()
		return
	}
	p.mu.Lock()
	p.freeing = true
	p.mu.Unlock()
	p.reads.Wait()
	_ = core.ConptyClose(h)
	p.mu.Lock()
	p.handle = 0
	p.mu.Unlock()
}

func (p *conptyProc) Resize(cols, rows int) error {
	h, ok := p.useCall()
	if !ok {
		return errors.New("terminal has exited")
	}
	defer p.calls.Done()
	return core.ConptyResize(h, uint16(clampTermSide(cols, 20)), uint16(clampTermSide(rows, 5)))
}

// clampTermSide keeps a size between a usable floor and ConPTY's own ceiling.
func clampTermSide(n, floor int) int {
	return max(floor, min(maxTermSide, n))
}

// terminalMax is terminal_max: open terminals allowed at once. 0 (default) is
// no limit. At the limit a new one is refused; a running one is never closed
// to make room.
func terminalMax(cfg ConfigMap) int {
	return max(0, cfgInt(cfg, "terminal_max", 0))
}

func (s *terminalSession) pump() {
	// Read until EOF even after close: Kill ends the read, and a reader that
	// stops early can leave the pseudo console unable to flush while it closes.
	// push drops the output once the session is closed.
	for {
		data, err := s.proc.ReadSync(readChunk)
		if err != nil || len(data) == 0 {
			break
		}
		s.push(data)
	}
	if code := s.proc.Poll(); code != nil {
		s.mu.Lock()
		s.returnCode = code
		s.mu.Unlock()
	}
	select {
	case s.q <- nil:
	default:
	}
}

func (s *terminalSession) push(data []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	if len(s.q)*readChunk >= maxQueueBytes {
		s.dropped += len(data)
		return
	}
	select {
	case s.q <- append([]byte(nil), data...):
	default:
		s.dropped += len(data)
	}
}

func (s *terminalSession) write(data string) error {
	s.mu.Lock()
	closed := s.closed
	s.mu.Unlock()
	if closed {
		return errTerminalClosed
	}
	if len(data) > maxInputBytes {
		return errTerminalInputTooLarge
	}
	raw := []byte(data)
	if !utf8.Valid(raw) {
		raw = []byte(strings.ToValidUTF8(data, "�"))
	}
	if len(raw) == 0 {
		return nil
	}
	return s.proc.Write(raw)
}

func (s *terminalSession) resize(cols, rows int) error {
	return s.proc.Resize(cols, rows)
}

func (s *terminalSession) close() {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.closed = true
	if s.idleTimer != nil {
		s.idleTimer.Stop()
		s.idleTimer = nil
	}
	s.mu.Unlock()
	s.proc.Kill()
	select {
	case s.q <- nil:
	default:
	}
}

func (s *terminalSession) scheduleIdleClose(reg *terminalRegistry) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.idleTimer != nil {
		s.idleTimer.Stop()
	}
	s.idleTimer = time.AfterFunc(time.Duration(idleGraceS*float64(time.Second)), func() {
		s.close()
		reg.mu.Lock()
		delete(reg.byID, s.id)
		reg.mu.Unlock()
	})
}

func (s *terminalSession) cancelIdleClose() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.idleTimer != nil {
		s.idleTimer.Stop()
		s.idleTimer = nil
	}
}

var (
	errTerminalClosed        = errString("Terminal closed")
	errTerminalInputTooLarge = errString("Input too large (max 65536 bytes)")
)

func randomHex(nBytes int) string {
	b := make([]byte, nBytes)
	if _, err := rand.Read(b); err != nil {
		return fmt.Sprintf("%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(b)[:nBytes]
}

func (s *Server) terminals() *terminalRegistry {
	s.termOnce.Do(func() {
		s.termReg = newTerminalRegistry()
	})
	return s.termReg
}

func (s *Server) handleTerminalOpen(w http.ResponseWriter, r *http.Request) {
	var req struct {
		CWD  *string `json:"cwd"`
		Cols int     `json:"cols"`
		Rows int     `json:"rows"`
	}
	req.Cols, req.Rows = 100, 28
	if r.Body != nil {
		defer r.Body.Close()
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"detail": "invalid JSON body"})
			return
		}
	}
	req.Cols, req.Rows = clampTermSide(req.Cols, 20), clampTermSide(req.Rows, 5)
	cwd := ""
	if req.CWD != nil {
		cwd = strings.TrimSpace(*req.CWD)
	}
	sess, shell, err := s.terminals().open(s.homeDir, cwd, req.Cols, req.Rows, terminalMax(LoadConfig(s.homeDir)))
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{
			"detail": "Could not start terminal: " + err.Error(),
		})
		return
	}
	var cwdOut any
	if sess.cwd != "" {
		cwdOut = sess.cwd
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"terminal_id": sess.id,
		"cwd":         cwdOut,
		"shell":       shell,
	})
}

func (s *Server) handleTerminalStream(w http.ResponseWriter, r *http.Request) {
	tid := r.PathValue("terminal_id")
	reg := s.terminals()
	reg.mu.Lock()
	sess := reg.byID[tid]
	reg.mu.Unlock()
	if sess == nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"detail": "Terminal not found"})
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"detail": "streaming unsupported"})
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	_, _ = fmt.Fprintf(w, ": connected\n\n")
	flusher.Flush()

	sess.cancelIdleClose()
	lastTouch := time.Now()
	dropped := sess.dropped
	defer func() {
		sess.mu.Lock()
		closed := sess.closed
		sess.mu.Unlock()
		if !closed {
			sess.scheduleIdleClose(reg)
		} else {
			reg.mu.Lock()
			delete(reg.byID, sess.id)
			reg.mu.Unlock()
		}
	}()

	for {
		select {
		case <-r.Context().Done():
			return
		case chunk, ok := <-sess.q:
			if !ok || chunk == nil {
				code := sess.returnCode
				if code == nil {
					code = sess.proc.Poll()
				}
				payload, _ := json.Marshal(map[string]any{"type": "exit", "code": code})
				_, _ = fmt.Fprintf(w, "event: exit\ndata: %s\n\n", payload)
				flusher.Flush()
				return
			}
			lastTouch = time.Now()
			parts := [][]byte{chunk}
			total := len(chunk)
			for total < maxSSEBatch {
				select {
				case nxt := <-sess.q:
					if nxt == nil {
						select {
						case sess.q <- nil:
						default:
						}
						goto flush
					}
					parts = append(parts, nxt)
					total += len(nxt)
				default:
					goto flush
				}
			}
		flush:
			if sess.dropped != dropped {
				notice := fmt.Sprintf("\n[output truncated: %d bytes dropped]\n", sess.dropped-dropped)
				parts = append([][]byte{[]byte(notice)}, parts...)
				dropped = sess.dropped
			}
			text := stripANSI(string(bytesJoin(parts)))
			if text == "" {
				continue
			}
			payload, _ := json.Marshal(map[string]any{"type": "output", "text": text})
			_, _ = fmt.Fprintf(w, "event: output\ndata: %s\n\n", payload)
			flusher.Flush()
		case <-time.After(50 * time.Millisecond):
			if time.Since(lastTouch).Seconds() >= idleKeepaliveS {
				_, _ = fmt.Fprintf(w, ": keepalive\n\n")
				flusher.Flush()
				lastTouch = time.Now()
			}
		}
	}
}

func bytesJoin(parts [][]byte) []byte {
	n := 0
	for _, p := range parts {
		n += len(p)
	}
	out := make([]byte, 0, n)
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
}

func (s *Server) handleTerminalInput(w http.ResponseWriter, r *http.Request) {
	tid := r.PathValue("terminal_id")
	reg := s.terminals()
	reg.mu.Lock()
	sess := reg.byID[tid]
	reg.mu.Unlock()
	if sess == nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"detail": "Terminal not found"})
		return
	}
	var req struct {
		Data string `json:"data"`
	}
	if r.Body != nil {
		defer r.Body.Close()
		if err := json.NewDecoder(io.LimitReader(r.Body, maxInputBytes+1024)).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"detail": "invalid JSON body"})
			return
		}
	}
	if err := sess.write(req.Data); err != nil {
		if err == errTerminalClosed {
			writeJSON(w, http.StatusGone, map[string]string{"detail": err.Error()})
			return
		}
		if err == errTerminalInputTooLarge {
			writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"detail": err.Error()})
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]string{"detail": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleTerminalResize(w http.ResponseWriter, r *http.Request) {
	tid := r.PathValue("terminal_id")
	reg := s.terminals()
	reg.mu.Lock()
	sess := reg.byID[tid]
	reg.mu.Unlock()
	if sess == nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"detail": "Terminal not found"})
		return
	}
	var req struct {
		Cols int `json:"cols"`
		Rows int `json:"rows"`
	}
	req.Cols, req.Rows = 100, 28
	if r.Body != nil {
		defer r.Body.Close()
		_ = json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&req)
	}
	if err := sess.resize(req.Cols, req.Rows); err != nil {
		// Say so: the panel would otherwise draw at a size the shell never learned.
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleTerminalClose(w http.ResponseWriter, r *http.Request) {
	tid := r.PathValue("terminal_id")
	reg := s.terminals()
	reg.mu.Lock()
	sess := reg.byID[tid]
	if sess != nil {
		delete(reg.byID, tid)
	}
	reg.mu.Unlock()
	if sess == nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"detail": "Terminal not found"})
		return
	}
	sess.close()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
