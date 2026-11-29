package httpapi

import (
	"context"
	"fmt"
	"runtime"
)

// NewNativeVisionWorker exposes optional RMB vision and the llama.cpp installer.
func NewNativeVisionWorker() VisionWorker {
	return rmbVisionWorker{newNativeVisionWorker()}
}

// The production runtime installs llama.cpp independently of model weights.
// The legacy worker remains responsible for existing installations and cleanup.
type rmbVisionWorker struct{ *nativeVisionWorker }

func (w rmbVisionWorker) Activate(ctx context.Context, home string, _ bool) (map[string]any, error) {
	return w.Start(ctx, home)
}

func (rmbVisionWorker) Install(context.Context, string, string, string, bool) (map[string]any, error) {
	return map[string]any{"ok": false, "error": "Choose an optional GGUF in Settings → Local models."}, nil
}

func (rmbVisionWorker) Start(_ context.Context, home string) (map[string]any, error) {
	if shared := sharedRmbMind(home, LoadConfig(home)); shared != nil {
		return map[string]any{"ok": true, "already_running": true, "shared": "rmb",
			"base_url": shared.BaseURL, "model_id": shared.Model}, nil
	}
	return map[string]any{"ok": false, "error": "Start an RMB model with an image projector in Settings → Local models."}, nil
}

func (w rmbVisionWorker) ReinstallRuntime(_ context.Context, home string, preferCUDA bool) (map[string]any, error) {
	home = ResolveHomeDir(home)
	state := mergeRmbState(loadRmbJSON(home))
	if rmbPortOpen(anyString(state["host"]), anyInt(state["port"], rmbDefaultPort)) {
		return map[string]any{"ok": false, "error": "Stop the RMB host before installing a runtime."}, nil
	}
	rid := rmbRuntimeID(runtime.GOOS, runtime.GOARCH, preferCUDA)
	rt, ok := w.runtimes[rid]
	if !ok {
		return nil, fmt.Errorf("no llama.cpp installer for %s/%s; set Runtime binary in Local models", runtime.GOOS, runtime.GOARCH)
	}
	return w.startInstall(home, visionModelSpec{}, rt, false), nil
}

func rmbRuntimeID(goos, arch string, preferGPU bool) string {
	switch {
	case goos == "windows" && arch == "amd64" && preferGPU:
		return "win-cuda-12.4-x64"
	case goos == "windows" && arch == "amd64":
		return "win-cpu-x64"
	case goos == "windows" && arch == "arm64":
		return "win-cpu-arm64"
	case goos == "linux" && arch == "amd64" && preferGPU:
		return "linux-vulkan-x64"
	case goos == "linux" && arch == "amd64":
		return "linux-cpu-x64"
	case goos == "linux" && arch == "arm64":
		return "linux-cpu-arm64"
	case goos == "darwin" && arch == "amd64":
		return "macos-x64"
	case goos == "darwin" && arch == "arm64":
		return "macos-arm64"
	default:
		return ""
	}
}
