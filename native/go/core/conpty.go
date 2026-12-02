package core

import (
	"encoding/json"
	"fmt"
	"runtime"
	"unsafe"
)

// ConptyAvailable reports CreatePseudoConsole availability.
func ConptyAvailable() (bool, error) {
	lib, err := Open()
	if err != nil {
		return false, err
	}
	var flag uint8
	status, err := lib.call("remedy_core_conpty_available", uint8Ptr(&flag))
	if err != nil {
		return false, err
	}
	st := int32(status)
	if st == StatusUnsupported {
		return false, nil
	}
	if err := lib.check("conpty_available", st); err != nil {
		return false, err
	}
	return flag != 0, nil
}

// ConptySpawnAuthorized starts argv under ConPTY with a capability token.
// argv[0] must be absolute. cols/rows of 0 default inside Zig (120x40).
func ConptySpawnAuthorized(
	argv []string,
	cwd string,
	env map[string]string,
	replaceEnv bool,
	cols, rows uint16,
	token []byte,
	subject, scope string,
	ownerConfirmed bool,
	nowMS uint64,
) (pid uint32, handle uint64, err error) {
	lib, err := Open()
	if err != nil {
		return 0, 0, err
	}
	if len(token) == 0 {
		return 0, 0, fmt.Errorf("conpty_spawn_authorized: empty token")
	}
	argvRaw, err := json.Marshal(argv)
	if err != nil {
		return 0, 0, err
	}
	var cwdRaw []byte
	if cwd != "" {
		cwdRaw = []byte(cwd)
	}
	envRaw, err := spawnEnvJSON(env, replaceEnv)
	if err != nil {
		return 0, 0, err
	}
	if subject == "" {
		subject = DefaultSpawnSubject
	}
	if scope == "" {
		scope = DefaultSpawnScope
	}
	subjectRaw := []byte(subject)
	scopeRaw := []byte(scope)
	tokenRaw := append([]byte(nil), token...)
	confirmed := uint8(0)
	if ownerConfirmed {
		confirmed = 1
	}
	args := new(processConptySpawnAuthIn)
	args.processSpawnAuthIn = newSpawnAuthIn(argvRaw, cwdRaw, envRaw, tokenRaw, subjectRaw, scopeRaw, confirmed, nowMS)
	args.cols = cols
	args.rows = rows
	out := new(processSpawnOut)
	status, err := lib.call(
		"remedy_core_conpty_spawn_authorized_pack",
		uintptr(unsafe.Pointer(args)),
		uintptr(unsafe.Pointer(out)),
	)
	runtime.KeepAlive(argvRaw)
	runtime.KeepAlive(cwdRaw)
	runtime.KeepAlive(envRaw)
	runtime.KeepAlive(tokenRaw)
	runtime.KeepAlive(subjectRaw)
	runtime.KeepAlive(scopeRaw)
	runtime.KeepAlive(args)
	runtime.KeepAlive(out)
	if err != nil {
		return 0, 0, err
	}
	if err := lib.check("conpty_spawn_authorized", int32(status)); err != nil {
		return 0, 0, err
	}
	return out.PID, out.Handle, nil
}

// ConptyWrite writes bytes to the session stdin pipe.
func ConptyWrite(handle uint64, data []byte) (int, error) {
	lib, err := Open()
	if err != nil {
		return 0, err
	}
	var written uintptr
	status, err := lib.call(
		"remedy_core_conpty_write",
		uintptr(handle),
		bytesPtr(data), uintptr(len(data)),
		sizePtr(&written),
	)
	runtime.KeepAlive(data)
	if err != nil {
		return 0, err
	}
	if err := lib.check("conpty_write", int32(status)); err != nil {
		return 0, err
	}
	return int(written), nil
}

// ConptyRead reads up to maxLen from the session stdout pipe.
func ConptyRead(handle uint64, maxLen int) ([]byte, error) {
	lib, err := Open()
	if err != nil {
		return nil, err
	}
	if maxLen <= 0 {
		return nil, nil
	}
	buf := make([]byte, maxLen)
	var got uintptr
	status, err := lib.call(
		"remedy_core_conpty_read",
		uintptr(handle),
		bytesPtr(buf), uintptr(len(buf)),
		sizePtr(&got),
	)
	if err != nil {
		return nil, err
	}
	if err := lib.check("conpty_read", int32(status)); err != nil {
		return nil, err
	}
	if got == 0 {
		return nil, nil
	}
	return append([]byte(nil), buf[:got]...), nil
}

// ConptyPoll returns exit code when exited, or nil while still running.
func ConptyPoll(handle uint64) (*uint32, error) {
	lib, err := Open()
	if err != nil {
		return nil, err
	}
	var exited uint8
	var code uint32
	status, err := lib.call(
		"remedy_core_conpty_poll",
		uintptr(handle),
		uint8Ptr(&exited),
		uint32Ptr(&code),
	)
	if err != nil {
		return nil, err
	}
	if err := lib.check("conpty_poll", int32(status)); err != nil {
		return nil, err
	}
	if exited == 0 {
		return nil, nil
	}
	c := code
	return &c, nil
}

// ConptyKill terminates the ConPTY child.
func ConptyKill(handle uint64) error {
	lib, err := Open()
	if err != nil {
		return err
	}
	status, err := lib.call("remedy_core_conpty_kill", uintptr(handle))
	if err != nil {
		return err
	}
	return lib.check("conpty_kill", int32(status))
}

// ConptyShutdown ends the child and the pseudo console without freeing the
// session: a read blocked on the output returns EOF. ConptyClose frees it once
// no other call on the handle is in flight.
func ConptyShutdown(handle uint64) error {
	lib, err := Open()
	if err != nil {
		return err
	}
	status, err := lib.call("remedy_core_conpty_shutdown", uintptr(handle))
	if err != nil {
		return err
	}
	return lib.check("conpty_shutdown", int32(status))
}

// ConptyResize tells the pseudo console its new size. A core built before this
// export answers with an error, never a silent success.
func ConptyResize(handle uint64, cols, rows uint16) error {
	lib, err := Open()
	if err != nil {
		return err
	}
	status, err := lib.call("remedy_core_conpty_resize", uintptr(handle), uintptr(cols), uintptr(rows))
	if err != nil {
		return err
	}
	return lib.check("conpty_resize", int32(status))
}

// ConptyClosePipe closes stdin (0) or stdout (1).
func ConptyClosePipe(handle uint64, which uint32) error {
	lib, err := Open()
	if err != nil {
		return err
	}
	status, err := lib.call("remedy_core_conpty_close_pipe", uintptr(handle), uintptr(which))
	if err != nil {
		return err
	}
	return lib.check("conpty_close_pipe", int32(status))
}

// ConptyClose releases the session handle.
func ConptyClose(handle uint64) error {
	lib, err := Open()
	if err != nil {
		return err
	}
	status, err := lib.call("remedy_core_conpty_close", uintptr(handle))
	if err != nil {
		return err
	}
	return lib.check("conpty_close", int32(status))
}
