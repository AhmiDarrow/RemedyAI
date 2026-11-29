package tools

import (
	"encoding/json"
	"os"
	"strings"
)

// RequestsSandbox interprets the privilege boundary before the session binds
// tool arguments. Use the same exact-key rule when executing tools.
func RequestsSandbox(input []byte) bool {
	var fields map[string]json.RawMessage
	if json.Unmarshal(input, &fields) != nil {
		return false
	}
	for name := range fields {
		if name != "sandbox" && strings.EqualFold(name, "sandbox") {
			return false
		}
	}
	var sandbox bool
	return json.Unmarshal(fields["sandbox"], &sandbox) == nil && sandbox
}

// A model-launched process needs the platform and toolchain environment. It
// does not need arbitrary variables from the runtime, such as provider keys,
// connector credentials or setup-injected environment values.
func modelChildEnvironment(overrides map[string]string) map[string]string {
	env := map[string]string{}
	for _, entry := range os.Environ() {
		key, value, ok := strings.Cut(entry, "=")
		if ok && childEnvironmentKey(key) {
			env[key] = value
		}
	}
	for key, value := range overrides {
		for inherited := range env {
			if strings.EqualFold(inherited, key) {
				delete(env, inherited)
			}
		}
		env[key] = value
	}
	return env
}

func childEnvironmentKey(key string) bool {
	key = strings.ToUpper(key)
	switch key {
	case "PATH", "PATHEXT", "HOME", "USERPROFILE", "HOMEDRIVE", "HOMEPATH", "USER", "USERNAME",
		"SYSTEMROOT", "WINDIR", "SYSTEMDRIVE", "COMSPEC", "APPDATA", "LOCALAPPDATA", "PROGRAMDATA",
		"PROGRAMFILES", "PROGRAMFILES(X86)", "PROGRAMW6432", "COMMONPROGRAMFILES",
		"TEMP", "TMP", "TMPDIR", "LANG", "LANGUAGE", "TERM", "TZ",
		"LC_ALL", "LC_CTYPE", "LC_MESSAGES", "LC_COLLATE", "LC_MONETARY", "LC_NUMERIC", "LC_TIME",
		"INCLUDE", "LIB", "LIBPATH", "VSINSTALLDIR", "VCINSTALLDIR", "VCTOOLSINSTALLDIR",
		"WINDOWSSDKDIR", "WINDOWSSDKVERSION", "GOPATH", "GOROOT", "GOCACHE", "GOMODCACHE",
		"CARGO_HOME", "RUSTUP_HOME", "JAVA_HOME", "XDG_CACHE_HOME", "XDG_CONFIG_HOME",
		"XDG_DATA_HOME", "XDG_STATE_HOME", "NO_COLOR", "CI":
		return true
	default:
		return false
	}
}
