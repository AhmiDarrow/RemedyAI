package tools

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/AhmiDarrow/RemedyAI/native/go/core"
	"github.com/AhmiDarrow/RemedyAI/native/go/secret"
)

// bash is the command-string shell a frontier model actually writes, and jobs
// is the background half of it. Neither of them is a second execution path:
// bash builds the platform shell argv and hands it to spawnAuthorized, the
// same call shell.exec makes, so the Zig deny classifier (which already
// unwraps cmd / bash / pwsh wrappers and scans the payload — see
// policy.isDangerousProcess), the capability token, the write jail and the
// kill-tree all see the real command.

const (
	bashDefaultTimeoutMS = 600_000
	bashMaxTimeoutMS     = 600_000
	bashOutputHead       = 64 << 10
	bashOutputTail       = 64 << 10

	jobLogLimit      = 8 << 20
	jobsListLimit    = 50
	jobTailDefault   = 500
	jobTailMaxLines  = 2000
	jobTailMaxBytes  = 512 << 10
	jobReadDefault   = 2000
	jobListTailLines = 20
	jobIDRandomBytes = 6
	jobWaitDefaultMS = 60_000
	// Under the five minutes a provider keeps a prompt cached, so a long build
	// costs few round trips and the next one is still cheap.
	jobWaitMaxMS = 270_000
)

// sessionIDPattern is what may become a directory name under <home>/sessions.
var sessionIDPattern = regexp.MustCompile(`^[A-Za-z0-9._-]{1,128}$`)

// RegisterShellTools installs bash and jobs.
func RegisterShellTools(registry *Registry) error {
	if registry == nil {
		return fmt.Errorf("%w: nil registry", ErrInvalidDescriptor)
	}

	if err := registry.Register(Descriptor{
		ID:           "bash",
		Version:      1,
		Description:  bashToolDescription(),
		Runtime:      RuntimeZig,
		Risk:         RiskMutation,
		Capabilities: []string{"process.spawn"},
		InputSchema: json.RawMessage(`{
			"type":"object",
			"required":["command"],
			"properties":{
				"command":{"type":"string","minLength":1,"description":"The command line to run, exactly as you would type it in a terminal. Pipes, redirection and && are the host shell's."},
				"description":{"type":"string","description":"What this command does, in 3 to 8 plain words for the person watching, in their language: Running the desktop tests. Shown while it runs. Always give one."},
				"sandbox":{"type":"boolean","description":"Run a Windows cmd.exe command without network or project access in a disposable scratch directory. Leave shell and cwd unset. Host commands require owner approval."},
				"cwd":{"type":"string","description":"Absolute working directory. Defaults to the bound project folder; a directory outside the allowed scope is clamped back to it."},
				"timeout_ms":{"type":"integer","minimum":1,"maximum":600000,"description":"Kill the command after this long (default 600000, ten minutes). On timeout exit_code is 1 and timed_out is true."},
				"background":{"type":"boolean","description":"Return a job_id immediately so other work can continue. Use jobs wait for the result."},
				"shell":{"type":"string","enum":["bash","powershell"],"description":"Windows only: run this one command in Git Bash or in PowerShell instead of the default shell. Ignored elsewhere."},
				"wsl":{"type":"boolean","description":"Run the command in WSL bash instead of the host shell. Windows drive-letter paths (C:\\...) in the command and cwd are converted to /mnt/c/.... Only available on Windows."},
				"env":{"type":"object","additionalProperties":{"type":"string"},"description":"Extra environment variables merged into the child's environment. Module-search paths (PYTHONPATH, NODE_PATH, …) are refused."},
				"write_roots":{"type":"array","items":{"type":"string","minLength":1},"maxItems":16,"description":"Write-jail roots (bound by the runtime from the session; model-supplied values are ignored)"},
				` + propHomeDir + `,
				"session_id":{"type":"string","description":"Session that owns a background job (bound by the runtime; model-supplied values are ignored)"}
			},
			"additionalProperties":false
		}`),
		OutputSchema: json.RawMessage(`{
			"type":"object",
			"properties":{
				"exit_code":{"type":"integer","minimum":0},
				"timed_out":{"type":"boolean"},
				"stdout":{"type":"string"},
				"stderr":{"type":"string"},
				"stdout_truncated":{"type":"boolean"},
				"stderr_truncated":{"type":"boolean"},
				"command":{"type":"string"},
				"cwd":{"type":"string"},
				"job_id":{"type":"string"},
				"status":{"type":"string"},
				"log_path":{"type":"string"},
				"pid":{"type":"integer","minimum":0},
				"shell":{"type":"string"},
				"scratch_dir":{"type":"string"}
			},
			"additionalProperties":false
		}`),
	}, ExecutorFunc(executeBash)); err != nil {
		return err
	}

	if err := registry.Register(Descriptor{
		ID:           "jobs",
		Version:      1,
		Description:  jobsToolDescription(),
		Runtime:      RuntimeGo,
		Risk:         RiskMutation,
		Capabilities: []string{"process.spawn"},
		InputSchema: json.RawMessage(`{
			"type":"object",
			"required":["action"],
			"properties":{
				"action":{"type":"string","enum":["list","tail","read","wait","kill"],"description":"List this session's jobs, tail or read a log, wait for the job to exit, or kill a job."},
				"job_id":{"type":"string","description":"Job ID from bash with background:true. Required for all actions except list."},
				"wait_ms":{"type":"integer","minimum":1,"maximum":270000,"description":"Maximum time to wait with action=wait (default 60000). Returns early if the job finishes."},
				"lines":{"type":"integer","minimum":1,"maximum":2000,"description":"How many lines tail or read returns (default 500 for tail, 2000 for read, maximum 2000)."},
				"offset":{"type":"integer","minimum":1,"description":"1-based line to start from for action=read. Pass next_offset from a previous read to continue. Ignored for tail."},
				` + propHomeDir + `,
				"session_id":{"type":"string","description":"Session that owns the jobs (bound by the runtime; model-supplied values are ignored)"}
			},
			"additionalProperties":false
		}`),
		OutputSchema: json.RawMessage(`{
			"type":"object",
			"required":["action"],
			"properties":{
				"action":{"type":"string"},
				"jobs":{"type":"array","items":{"type":"object"}},
				"job":{"type":"object"},
				"count":{"type":"integer","minimum":0},
				"output":{"type":"string"},
				"truncated":{"type":"boolean"},
				"total_lines":{"type":"integer","minimum":0},
				"offset":{"type":"integer","minimum":0},
				"next_offset":{"type":"integer","minimum":0},
				"note":{"type":"string"}
			},
			"additionalProperties":false
		}`),
	}, ExecutorFunc(executeJobs)); err != nil {
		return err
	}

	return nil
}

// ---------------------------------------------------------------------------
// bash
// ---------------------------------------------------------------------------

type vaultSandboxSigningKey struct{}

// ExecuteVaultSandbox runs a foreground scratch command with a one-time
// signing key held only in this process. The caller supplies no spawn options.
func ExecuteVaultSandbox(ctx context.Context, command string) (Result, error) {
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return Result{}, err
	}
	defer clear(key)
	input, err := json.Marshal(map[string]any{"command": command, "sandbox": true, "timeout_ms": 20000})
	if err != nil {
		return Result{}, err
	}
	return executeBash(context.WithValue(ctx, vaultSandboxSigningKey{}, key), Request{Input: input})
}

func executeBash(ctx context.Context, request Request) (Result, error) {
	var body struct {
		Command    string            `json:"command"`
		Cwd        string            `json:"cwd"`
		TimeoutMS  uint32            `json:"timeout_ms"`
		Background bool              `json:"background"`
		Sandbox    bool              `json:"sandbox"`
		WSL        bool              `json:"wsl"`
		Shell      string            `json:"shell"`
		Env        map[string]string `json:"env"`
		WriteRoots []string          `json:"write_roots"`
		HomeDir    string            `json:"home_dir"`
		SessionID  string            `json:"session_id"`
	}
	if err := json.Unmarshal(request.Input, &body); err != nil {
		return Result{}, fmt.Errorf("%w: %v", ErrInvalidInput, err)
	}
	body.Sandbox = RequestsSandbox(request.Input)
	command := strings.TrimSpace(body.Command)
	if command == "" {
		return Result{}, fmt.Errorf("%w: command is required — pass the command line as a single string", ErrInvalidInput)
	}
	if body.Sandbox && (body.Cwd != "" || body.WSL || body.Background || body.Shell != "") {
		return Result{}, fmt.Errorf("%w: sandboxed bash uses a temporary directory and system cmd.exe, without WSL or background jobs", ErrInvalidInput)
	}
	cwd, err := normalizeBashCwd(body.Cwd)
	if err != nil {
		return Result{}, err
	}
	if bad := modelSpawnEnvKey(body.Env); bad != "" {
		return Result{}, fmt.Errorf(
			"%w: %s cannot be set from a tool call — it changes what runs or where it connects "+
				"without the command showing it. Put it on the command line instead",
			ErrInvalidInput, bad)
	}

	var (
		argv      []string
		shellKind string
	)
	if body.Sandbox {
		systemRoot := strings.TrimSpace(os.Getenv("SystemRoot"))
		if runtime.GOOS != "windows" || !filepath.IsAbs(systemRoot) {
			return Result{}, fmt.Errorf("%w: the AppContainer sandbox requires Windows", ErrInvalidInput)
		}
		executable := filepath.Join(systemRoot, "System32", "cmd.exe")
		argv = []string{executable, "/d", "/c", command}
		shellKind = "Windows Command Prompt (AppContainer)"
	} else if body.WSL {
		if runtime.GOOS != "windows" {
			return Result{}, fmt.Errorf("%w: wsl:true is only available on Windows", ErrInvalidInput)
		}
		command = rewriteWindowsPathsForWSL(command)
		// wsl.exe itself starts in the Windows folder, which is what the
		// write jail checks; only its --cd takes the /mnt/<drive> spelling.
		// Handing the spawn the /mnt path refused every WSL command in a
		// bound project.
		wslCwd := ""
		if cwd != "" {
			wslCwd = windowsPathToWSL(cwd)
		}
		argv, err = wslArgvFor(command, wslCwd, lookPath)
		if err != nil {
			return Result{}, err
		}
		shellKind = hostShellWSL
	} else {
		// Intercept file-search / file-read idioms on Windows. A reminder in
		// the prompt is not enough; the tool has to refuse to run them.
		if runtime.GOOS == "windows" {
			if msg := interceptWindowsFileIdiom(command); msg != "" {
				return Result{}, fmt.Errorf("%s", msg)
			}
		}
		// A shell named for this one call stands in for the owner's choice.
		getenv := os.Getenv
		if pick := strings.ToLower(strings.TrimSpace(body.Shell)); pick == "bash" || pick == "powershell" {
			getenv = func(key string) string {
				if key == RemedyShellEnv {
					return pick
				}
				return os.Getenv(key)
			}
		}
		argv, shellKind, err = platformShellArgvFor(runtime.GOOS, command, getenv, lookPath)
		if err != nil {
			return Result{}, err
		}
	}

	spec := shellSpawnSpec{argv: argv, cwd: cwd, env: body.Env, writeRoots: body.WriteRoots, sandbox: body.Sandbox}
	scratch := ""
	if !body.Sandbox {
		spec, scratch = withScratchEnv(spec, body.HomeDir, body.SessionID)
	}

	if body.Background {
		return startBackgroundJob(ctx, spec, command, body.HomeDir, body.SessionID, shellKind, scratch)
	}

	timeout := body.TimeoutMS
	if timeout == 0 {
		timeout = bashDefaultTimeoutMS
	}
	if timeout > bashMaxTimeoutMS {
		timeout = bashMaxTimeoutMS
	}
	proc, err := spawnAuthorized(ctx, spec)
	if err != nil {
		return Result{}, err
	}
	capture := waitShellCapture(ctx, proc, time.Duration(timeout)*time.Millisecond)
	if capture.err != nil {
		return Result{}, capture.err
	}
	stdout, outClipped := clipHeadTail(capture.stdout)
	stderr, errClipped := clipHeadTail(capture.stderr)
	payload := map[string]any{
		"exit_code":        capture.exitCode,
		"timed_out":        capture.timedOut,
		"stdout":           stdout,
		"stderr":           stderr,
		"stdout_truncated": outClipped,
		"stderr_truncated": errClipped,
		"command":          command,
		"cwd":              cwd,
		"shell":            shellKind,
	}
	if scratch != "" {
		payload["scratch_dir"] = scratch
	}
	out, err := json.Marshal(payload)
	return Result{Output: out}, err
}

func normalizeBashCwd(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", nil
	}
	cwd := normalizeInputPath(raw, userHomeDir(), hostPathOS())
	if !isAbsPath(cwd, hostPathOS()) && !filepath.IsAbs(cwd) {
		return "", fmt.Errorf("%w: cwd must be an absolute path when set (got %q)", ErrInvalidInput, raw)
	}
	return cwd, nil
}

// clipHeadTail keeps the first and last 64 KB of a captured stream. A verbose
// test run has its failing summary at the end, so a head-only clip hides
// exactly the part the model needs.
func clipHeadTail(b []byte) (string, bool) {
	if len(b) <= bashOutputHead+bashOutputTail {
		return string(b), false
	}
	head := b[:runeFloorAt(b, bashOutputHead)]
	start := runeCeilAt(b, len(b)-bashOutputTail)
	note := fmt.Sprintf("\n…[remedy: omitted %d bytes from the middle of %d total; rerun redirected to a file and use read with offset/limit, or start with background:true and jobs read, to page the rest]…\n", start-len(head), len(b))
	return string(head) + note + string(b[start:]), true
}

// runeFloorAt returns the largest index <= i that starts a rune.
func runeFloorAt(b []byte, i int) int {
	for i > 0 && i < len(b) && !utf8.RuneStart(b[i]) {
		i--
	}
	return i
}

// runeCeilAt returns the smallest index >= i that starts a rune.
func runeCeilAt(b []byte, i int) int {
	for i < len(b) && !utf8.RuneStart(b[i]) {
		i++
	}
	return i
}

// ---------------------------------------------------------------------------
// background jobs
// ---------------------------------------------------------------------------

// jobRecord is the on-disk state of one background command. It is the source
// of truth for list / tail / kill, so a job survives a turn ending.
type jobRecord struct {
	ID        string `json:"id"`
	SessionID string `json:"session_id"`
	Command   string `json:"command"`
	Cwd       string `json:"cwd"`
	PID       uint32 `json:"pid"`
	Status    string `json:"status"`
	ExitCode  *int64 `json:"exit_code,omitempty"`
	StartedMS int64  `json:"started_ms"`
	EndedMS   int64  `json:"ended_ms,omitempty"`
	LogPath   string `json:"log_path"`
}

// jobStateMu serializes record writes with the reads list/tail/kill make.
var jobStateMu sync.Mutex

func jobsDir(home, sessionID string) (string, error) {
	home = strings.TrimSpace(home)
	if home == "" {
		home = resolveToolHome()
	}
	if home == "" {
		return "", fmt.Errorf("%w: no Remedy home is available, so background jobs cannot be tracked", ErrInvalidInput)
	}
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		return "", fmt.Errorf("%w: background jobs belong to a session and this call has none", ErrInvalidInput)
	}
	if !sessionIDPattern.MatchString(sid) {
		return "", fmt.Errorf("%w: session id %q is not a usable directory name", ErrInvalidInput, sid)
	}
	return filepath.Join(home, "sessions", sid, "jobs"), nil
}

func newJobID() string {
	buf := make([]byte, jobIDRandomBytes)
	if _, err := rand.Read(buf); err != nil {
		return fmt.Sprintf("job_%d", time.Now().UnixNano())
	}
	return "job_" + hex.EncodeToString(buf)
}

func startBackgroundJob(ctx context.Context, spec shellSpawnSpec, command, home, sessionID, shellKind, scratch string) (Result, error) {
	dir, err := jobsDir(home, sessionID)
	if err != nil {
		return Result{}, err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return Result{}, fmt.Errorf("%w: could not create the job directory %s: %v", ErrInvalidInput, dir, err)
	}
	id := newJobID()
	logPath := filepath.Join(dir, id+".log")
	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return Result{}, fmt.Errorf("%w: could not open the job log %s: %v", ErrInvalidInput, logPath, err)
	}
	proc, err := spawnAuthorized(ctx, spec)
	if err != nil {
		_ = logFile.Close()
		_ = os.Remove(logPath)
		return Result{}, err
	}
	record := jobRecord{
		ID:        id,
		SessionID: strings.TrimSpace(sessionID),
		Command:   command,
		Cwd:       spec.cwd,
		PID:       proc.PID,
		Status:    "running",
		StartedMS: time.Now().UnixMilli(),
		LogPath:   filepath.ToSlash(logPath),
	}
	if err := writeJobRecord(dir, record); err != nil {
		_ = core.ProcessKillTree(proc.PID)
		_ = logFile.Close()
		return Result{}, err
	}
	// The job outlives this tool call by design, so it is reaped on its own
	// goroutine and never on the call's context.
	done := make(chan struct{})
	jobDone.Store(id, done)
	go func() {
		defer func() { jobDone.Delete(id); close(done) }()
		superviseJob(dir, record, proc, logFile)
	}()

	payload := map[string]any{
		"job_id":   id,
		"status":   "running",
		"log_path": record.LogPath,
		"pid":      int64(proc.PID),
		"command":  command,
		"cwd":      spec.cwd,
		"shell":    shellKind,
	}
	if scratch != "" {
		payload["scratch_dir"] = scratch
	}
	out, err := json.Marshal(payload)
	return Result{Output: out}, err
}

// jobDone holds a channel per running job, closed once its supervisor has
// closed the log and written the final record.
var jobDone sync.Map

// superviseJob streams the child's output into the job log, waits for it and
// records the outcome.
func superviseJob(dir string, record jobRecord, proc core.PipedProcess, logFile *os.File) {
	stdin, stdout, stderr := proc.Files()
	_ = stdin.Close()
	sink := &lockedLimitWriter{w: logFile, limit: jobLogLimit}

	var wg sync.WaitGroup
	wg.Add(2)
	go func() { defer wg.Done(); _, _ = io.Copy(sink, stdout) }()
	go func() { defer wg.Done(); _, _ = io.Copy(sink, stderr) }()

	var (
		code    *uint32
		waitErr error
	)
	for {
		c, err := core.ProcessWait(proc.Handle, 200)
		if err != nil {
			waitErr = err
			break
		}
		if c != nil {
			code = c
			break
		}
	}
	wg.Wait()
	_ = stdout.Close()
	_ = stderr.Close()
	_ = core.ProcessClose(proc.Handle)
	_ = logFile.Close()

	jobStateMu.Lock()
	current, err := readJobRecord(dir, record.ID)
	jobStateMu.Unlock()
	if err == nil {
		record = current
	}
	record.EndedMS = time.Now().UnixMilli()
	switch {
	case waitErr != nil:
		record.Status = "failed"
	case record.Status == "killed":
		// A kill already recorded the outcome; keep it and add the code.
	default:
		record.Status = "exited"
	}
	if code != nil {
		exit := int64(*code)
		record.ExitCode = &exit
	}
	_ = writeJobRecord(dir, record)
}

// lockedLimitWriter bounds one job log and is safe for the two copy goroutines.
type lockedLimitWriter struct {
	mu      sync.Mutex
	w       io.Writer
	limit   int
	written int
	noted   bool
}

func (l *lockedLimitWriter) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	room := l.limit - l.written
	if room <= 0 {
		if !l.noted {
			l.noted = true
			_, _ = l.w.Write([]byte(fmt.Sprintf("\n[remedy: job log stopped at the %d-byte limit]\n", l.limit)))
		}
		return len(p), nil
	}
	if room > len(p) {
		room = len(p)
	}
	n, err := l.w.Write(p[:room])
	l.written += n
	return len(p), err
}

func jobRecordPath(dir, id string) string { return filepath.Join(dir, id+".json") }

func writeJobRecord(dir string, record jobRecord) error {
	data, err := json.Marshal(record)
	if err != nil {
		return err
	}
	jobStateMu.Lock()
	defer jobStateMu.Unlock()
	tmp := jobRecordPath(dir, record.ID) + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return fmt.Errorf("%w: could not record job %s: %v", ErrInvalidInput, record.ID, err)
	}
	if err := secret.ReplaceFile(tmp, jobRecordPath(dir, record.ID)); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("%w: could not record job %s: %v", ErrInvalidInput, record.ID, err)
	}
	return nil
}

func readJobRecord(dir, id string) (jobRecord, error) {
	var record jobRecord
	data, err := os.ReadFile(jobRecordPath(dir, id))
	if err != nil {
		return record, err
	}
	err = json.Unmarshal(data, &record)
	return record, err
}

// ---------------------------------------------------------------------------
// jobs
// ---------------------------------------------------------------------------

func executeJobs(ctx context.Context, request Request) (Result, error) {
	var body struct {
		Action    string `json:"action"`
		JobID     string `json:"job_id"`
		Lines     int    `json:"lines"`
		Offset    int    `json:"offset"`
		WaitMS    int    `json:"wait_ms"`
		HomeDir   string `json:"home_dir"`
		SessionID string `json:"session_id"`
	}
	if err := json.Unmarshal(request.Input, &body); err != nil {
		return Result{}, fmt.Errorf("%w: %v", ErrInvalidInput, err)
	}
	dir, err := jobsDir(body.HomeDir, body.SessionID)
	if err != nil {
		return Result{}, err
	}
	action := strings.TrimSpace(body.Action)
	switch action {
	case "list":
		return listJobs(dir)
	case "tail":
		return tailJob(dir, body.JobID, body.Lines)
	case "read":
		return readJob(dir, body.JobID, body.Offset, body.Lines)
	case "wait":
		return waitJob(ctx, dir, body.JobID, body.WaitMS)
	case "kill":
		return killJob(dir, body.JobID)
	default:
		return Result{}, fmt.Errorf("%w: action must be list, tail, read, wait or kill (got %q)", ErrInvalidInput, action)
	}
}

func listJobs(dir string) (Result, error) {
	entries, err := os.ReadDir(dir)
	if err != nil && !os.IsNotExist(err) {
		return Result{}, fmt.Errorf("%w: could not read the job directory %s: %v", ErrInvalidInput, dir, err)
	}
	records := make([]jobRecord, 0, len(entries))
	jobStateMu.Lock()
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		id := strings.TrimSuffix(entry.Name(), ".json")
		if record, err := readJobRecord(dir, id); err == nil {
			records = append(records, record)
		}
	}
	jobStateMu.Unlock()
	sort.Slice(records, func(i, j int) bool { return records[i].StartedMS > records[j].StartedMS })
	if len(records) > jobsListLimit {
		records = records[:jobsListLimit]
	}
	rows := make([]map[string]any, 0, len(records))
	for _, record := range records {
		row := jobPublic(record)
		if tail, truncated, err := tailFile(record.LogPath, jobListTailLines); err == nil {
			row["log_tail"] = tail
			if truncated {
				row["log_truncated"] = true
			}
		}
		rows = append(rows, row)
	}
	out, err := json.Marshal(map[string]any{"action": "list", "jobs": rows, "count": len(rows)})
	return Result{Output: out}, err
}

func tailJob(dir, id string, lines int) (Result, error) {
	record, err := requireJob(dir, id)
	if err != nil {
		return Result{}, err
	}
	if lines <= 0 {
		lines = jobTailDefault
	}
	if lines > jobTailMaxLines {
		lines = jobTailMaxLines
	}
	page, err := pageJobLog(record.LogPath, 0, lines, true)
	if err != nil {
		return Result{}, err
	}
	result := map[string]any{
		"action": "tail", "job": jobPublic(record), "output": page.text,
		"truncated": page.truncated, "total_lines": page.total, "offset": page.offset,
		"next_offset": page.next,
	}
	if page.truncated {
		result["note"] = page.note
	}
	out, err := json.Marshal(result)
	return Result{Output: out}, err
}

func readJob(dir, id string, offset, lines int) (Result, error) {
	record, err := requireJob(dir, id)
	if err != nil {
		return Result{}, err
	}
	if lines <= 0 {
		lines = jobReadDefault
	}
	if lines > jobTailMaxLines {
		lines = jobTailMaxLines
	}
	if offset <= 0 {
		offset = 1
	}
	page, err := pageJobLog(record.LogPath, offset, lines, false)
	if err != nil {
		return Result{}, err
	}
	result := map[string]any{
		"action": "read", "job": jobPublic(record), "output": page.text,
		"truncated": page.truncated, "total_lines": page.total, "offset": page.offset,
		"next_offset": page.next,
	}
	if page.note != "" {
		result["note"] = page.note
	}
	out, err := json.Marshal(result)
	return Result{Output: out}, err
}

type steerWakeKey struct{}

// WithSteerWake lets a user message end a job wait while the job keeps running.
func WithSteerWake(ctx context.Context, wake <-chan struct{}) context.Context {
	return context.WithValue(ctx, steerWakeKey{}, wake)
}

// JobWaitMax is the longest one jobs wait can take.
const JobWaitMax = jobWaitMaxMS * time.Millisecond

func waitJob(ctx context.Context, dir, id string, waitMS int) (Result, error) {
	record, err := requireJob(dir, id)
	if err != nil {
		return Result{}, err
	}
	if waitMS <= 0 {
		waitMS = jobWaitDefaultMS
	}
	waitEndedForSteer := false
	if done, supervising := jobDone.Load(record.ID); supervising {
		steerWake, _ := ctx.Value(steerWakeKey{}).(<-chan struct{})
		timer := time.NewTimer(time.Duration(min(waitMS, jobWaitMaxMS)) * time.Millisecond)
		defer timer.Stop()
		select {
		case <-done.(chan struct{}):
		case <-timer.C:
		case <-steerWake:
			waitEndedForSteer = true
		case <-ctx.Done():
			return Result{}, ctx.Err()
		}
	}
	// A completion can land between the first read and the supervisor lookup.
	record, err = requireJob(dir, id)
	if err != nil {
		return Result{}, err
	}
	result := map[string]any{"action": "wait", "job": jobPublic(record)}
	if waitEndedForSteer && record.Status == "running" {
		result["note"] = "The job is still running. The person sent a message while you were waiting."
	}
	if tail, truncated, err := tailFile(record.LogPath, jobListTailLines); err == nil {
		result["output"] = tail
		result["truncated"] = truncated
	}
	out, err := json.Marshal(result)
	return Result{Output: out}, err
}

func killJob(dir, id string) (Result, error) {
	record, err := requireJob(dir, id)
	if err != nil {
		return Result{}, err
	}
	if record.Status != "running" {
		out, merr := json.Marshal(map[string]any{"action": "kill", "job": jobPublic(record)})
		return Result{Output: out}, merr
	}
	if err := core.ProcessKillTree(record.PID); err != nil {
		return Result{}, fmt.Errorf("job %s (pid %d) could not be killed: %w", record.ID, record.PID, err)
	}
	record.Status = "killed"
	record.EndedMS = time.Now().UnixMilli()
	if err := writeJobRecord(dir, record); err != nil {
		return Result{}, err
	}
	// Wait for the supervisor to close the log and write the final record, so
	// the answer carries the exit code and nothing is still writing to the
	// job folder once the kill returns.
	if ch, ok := jobDone.Load(record.ID); ok {
		select {
		case <-ch.(chan struct{}):
			jobStateMu.Lock()
			if final, rerr := readJobRecord(dir, record.ID); rerr == nil {
				record = final
			}
			jobStateMu.Unlock()
		case <-time.After(5 * time.Second):
		}
	}
	out, err := json.Marshal(map[string]any{"action": "kill", "job": jobPublic(record)})
	return Result{Output: out}, err
}

func requireJob(dir, id string) (jobRecord, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return jobRecord{}, fmt.Errorf("%w: job_id is required — call jobs with action list to see the ids", ErrInvalidInput)
	}
	if !sessionIDPattern.MatchString(id) {
		return jobRecord{}, fmt.Errorf("%w: %q is not a job id", ErrInvalidInput, id)
	}
	jobStateMu.Lock()
	record, err := readJobRecord(dir, id)
	jobStateMu.Unlock()
	if err != nil {
		return jobRecord{}, fmt.Errorf("%w: no job %q in this session — call jobs with action list", ErrInvalidInput, id)
	}
	return record, nil
}

func jobPublic(record jobRecord) map[string]any {
	row := map[string]any{
		"id":         record.ID,
		"command":    record.Command,
		"status":     record.Status,
		"pid":        int64(record.PID),
		"started_ms": record.StartedMS,
		"log_path":   record.LogPath,
	}
	if record.Cwd != "" {
		row["cwd"] = record.Cwd
	}
	if record.ExitCode != nil {
		row["exit_code"] = *record.ExitCode
	}
	if record.EndedMS != 0 {
		row["ended_ms"] = record.EndedMS
	}
	return row
}

type jobLogPage struct {
	text      string
	total     int
	offset    int
	next      int
	truncated bool
	note      string
}

// pageJobLog returns a line window of a job log. fromEnd true means the last
// n lines (tail); otherwise offset is a 1-based start line. The returned page
// is also bounded by jobTailMaxBytes so one enormous line cannot flood the
// transcript. The note always explains how to page for the rest.
func pageJobLog(path string, offset, n int, fromEnd bool) (jobLogPage, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return jobLogPage{}, nil
		}
		return jobLogPage{}, fmt.Errorf("%w: could not read the job log %s: %v", ErrInvalidInput, path, err)
	}
	lines := splitLines(string(data))
	total := len(lines)
	if total == 0 {
		return jobLogPage{total: 0, offset: 1}, nil
	}
	if n <= 0 {
		n = jobReadDefault
	}
	if n > jobTailMaxLines {
		n = jobTailMaxLines
	}

	start := 0
	if fromEnd {
		if n < total {
			start = total - n
		}
	} else {
		start = offset - 1
		if start < 0 {
			start = 0
		}
		if start >= total {
			return jobLogPage{}, fmt.Errorf("%w: offset %d is past the last line of the job log (total_lines %d)",
				ErrInvalidInput, offset, total)
		}
	}

	var b strings.Builder
	last := start
	truncated := start > 0
	for i := start; i < total; i++ {
		if i-start >= n {
			truncated = true
			break
		}
		line := lines[i]
		if b.Len()+len(line)+1 > jobTailMaxBytes && b.Len() > 0 {
			truncated = true
			break
		}
		if b.Len() > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(line)
		last = i + 1
	}
	if last < total {
		truncated = true
	}
	next := 0
	if truncated && last < total {
		next = last + 1
	}
	page := jobLogPage{
		text:      b.String(),
		total:     total,
		offset:    start + 1,
		next:      next,
		truncated: truncated,
	}
	if truncated && next > 0 {
		page.note = fmt.Sprintf(
			"showing lines %d-%d of %d; pass action=read and offset=%d (lines up to %d) to continue, or offset=1 to read from the start",
			page.offset, last, total, next, jobTailMaxLines)
	} else if truncated && start > 0 {
		page.note = fmt.Sprintf(
			"showing lines %d-%d of %d; pass action=read and offset=1 (lines up to %d) to page from the start",
			page.offset, last, total, jobTailMaxLines)
	}
	return page, nil
}

// tailFile returns the last n lines of a job log, bounded by bytes as well as
// lines so a single enormous line cannot flood the transcript.
func tailFile(path string, n int) (string, bool, error) {
	page, err := pageJobLog(path, 0, n, true)
	return page.text, page.truncated, err
}
