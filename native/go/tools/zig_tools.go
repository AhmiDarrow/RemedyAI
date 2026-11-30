package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/AhmiDarrow/RemedyAI/native/go/core"
	"github.com/AhmiDarrow/RemedyAI/native/go/secret"
)

// shellCaptureLimit bounds each captured stream so a runaway child cannot
// exhaust the host. Excess bytes are dropped and noted on the stream.
const shellCaptureLimit = 32 << 20

// RegisterZigHostTools installs RuntimeZig Tool ABI executors that call
// remedy_core through native/go/core. Registration always succeeds; execute
// fails closed when the library is missing or the host export is unsupported.
// No Python / os/exec soft fallback.
func RegisterZigHostTools(registry *Registry) error {
	if registry == nil {
		return fmt.Errorf("%w: nil registry", ErrInvalidDescriptor)
	}

	if err := registry.Register(Descriptor{
		ID:           "computer.screenshot",
		Version:      1,
		Description:  "Capture visual details to a PNG. For exact window text use computer.uia.read_text, or read the browser DOM or source file when available. A screenshot alone cannot verify exact text.",
		Runtime:      RuntimeZig,
		Risk:         RiskReadOnly,
		Capabilities: []string{"computer.read"},
		InputSchema: json.RawMessage(`{
			"type":"object",
			"properties":{
				"label":{"type":"string"},
				"x":{"type":"integer"},
				"y":{"type":"integer"},
				"width":{"type":"integer","minimum":1},
				"height":{"type":"integer","minimum":1},
				"scale":{"type":"number","exclusiveMinimum":0}
			},
			"additionalProperties":false
		}`),
		OutputSchema: json.RawMessage(`{
			"type":"object",
			"required":["path","width","height","origin"],
			"properties":{
				"path":{"type":"string","minLength":1},
				"width":{"type":"integer","minimum":1},
				"height":{"type":"integer","minimum":1},
				"origin":{
					"type":"object",
					"required":["x","y"],
					"properties":{
						"x":{"type":"integer"},
						"y":{"type":"integer"}
					},
					"additionalProperties":false
				},
				"requested":{
					"type":"object",
					"properties":{
						"x":{"type":"integer"},
						"y":{"type":"integer"},
						"width":{"type":"integer"},
						"height":{"type":"integer"},
						"scale":{"type":"number"}
					},
					"additionalProperties":false
				}
			},
			"additionalProperties":false
		}`),
	}, ExecutorFunc(executeComputerScreenshot)); err != nil {
		return err
	}

	if err := registry.Register(Descriptor{
		ID:           "computer.print_window",
		Version:      1,
		Description:  "Capture an HWND via Zig PrintWindow (occluded-window safe) to PNG under REMEDY_HOME/computer/shots",
		Runtime:      RuntimeZig,
		Risk:         RiskReadOnly,
		Capabilities: []string{"computer.read"},
		InputSchema: json.RawMessage(`{
			"type":"object",
			"required":["hwnd"],
			"properties":{
				"hwnd":{"type":"integer","minimum":1},
				"label":{"type":"string"}
			},
			"additionalProperties":false
		}`),
		OutputSchema: json.RawMessage(`{
			"type":"object",
			"required":["path","width","height","origin","hwnd","method"],
			"properties":{
				"path":{"type":"string","minLength":1},
				"width":{"type":"integer","minimum":1},
				"height":{"type":"integer","minimum":1},
				"origin":{
					"type":"object",
					"required":["x","y"],
					"properties":{
						"x":{"type":"integer"},
						"y":{"type":"integer"}
					},
					"additionalProperties":false
				},
				"hwnd":{"type":"integer","minimum":1},
				"method":{"type":"string","const":"PrintWindow"}
			},
			"additionalProperties":false
		}`),
	}, ExecutorFunc(executeComputerPrintWindow)); err != nil {
		return err
	}

	if err := registry.Register(Descriptor{
		ID:           "computer.windows",
		Version:      1,
		Description:  "List visible titled top-level windows (Zig)",
		Runtime:      RuntimeZig,
		Risk:         RiskReadOnly,
		Capabilities: []string{"computer.read"},
		InputSchema: json.RawMessage(`{
			"type":"object",
			"properties":{
				"limit":{"type":"integer","minimum":1,"maximum":200}
			},
			"additionalProperties":false
		}`),
		OutputSchema: json.RawMessage(`{
			"type":"object",
			"required":["windows","total"],
			"properties":{
				"windows":{"type":"array"},
				"total":{"type":"integer","minimum":0}
			},
			"additionalProperties":false
		}`),
	}, ExecutorFunc(executeComputerWindows)); err != nil {
		return err
	}

	if err := registry.Register(Descriptor{
		ID:           "computer.foreground",
		Version:      1,
		Description:  "Foreground window detail {hwnd,title,pid,exe} via Zig (Windows + Linux/X11)",
		Runtime:      RuntimeZig,
		Risk:         RiskReadOnly,
		Capabilities: []string{"computer.read"},
		InputSchema: json.RawMessage(`{
			"type":"object",
			"additionalProperties":false
		}`),
		OutputSchema: json.RawMessage(`{
			"type":"object",
			"required":["hwnd","title","pid","exe"],
			"properties":{
				"hwnd":{"type":"integer","minimum":0},
				"title":{"type":"string"},
				"pid":{"type":"integer","minimum":0},
				"exe":{"type":"string"}
			},
			"additionalProperties":false
		}`),
	}, ExecutorFunc(executeComputerForeground)); err != nil {
		return err
	}

	if err := registry.Register(Descriptor{
		ID:           "computer.monitors",
		Version:      1,
		Description:  "List display monitors with bounds and scale (Zig)",
		Runtime:      RuntimeZig,
		Risk:         RiskReadOnly,
		Capabilities: []string{"computer.read"},
		InputSchema: json.RawMessage(`{
			"type":"object",
			"additionalProperties":false
		}`),
		OutputSchema: json.RawMessage(`{
			"type":"object",
			"required":["monitors","total"],
			"properties":{
				"monitors":{"type":"array"},
				"total":{"type":"integer","minimum":0}
			},
			"additionalProperties":false
		}`),
	}, ExecutorFunc(executeComputerMonitors)); err != nil {
		return err
	}

	if err := registry.Register(Descriptor{
		ID:           "computer.snapshot",
		Version:      1,
		Description:  "Accessibility control snapshot: Browser rail when Desktop is connected and hwnd is unset; otherwise Zig UIA (Windows) or AT-SPI (Linux)",
		Runtime:      RuntimeZig,
		Risk:         RiskReadOnly,
		Capabilities: []string{"computer.read"},
		InputSchema: json.RawMessage(`{
			"type":"object",
			"properties":{
				"hwnd":{"type":"integer","minimum":0},
				"max_elements":{"type":"integer","minimum":1,"maximum":120},
				"preferred_only":{"type":"boolean"},
				"limit":{"type":"integer","minimum":1,"maximum":200},
				"session_id":{"type":"string"},
				"timeout_s":{"type":"number","minimum":0.05,"maximum":120}
			},
			"additionalProperties":false
		}`),
		OutputSchema: json.RawMessage(`{
			"type":"object",
			"required":["source","available","controls","total"],
			"properties":{
				"source":{"type":"string","enum":["uia","atspi","browser","none"]},
				"available":{"type":"boolean"},
				"controls":{"type":"array"},
				"total":{"type":"integer","minimum":0}
			},
			"additionalProperties":false
		}`),
	}, ExecutorFunc(executeComputerSnapshot)); err != nil {
		return err
	}

	if err := registry.Register(Descriptor{
		ID:           "computer.uia.focused",
		Version:      1,
		Description:  "Focused UIA element {name,role,value} via Zig (Windows; fail closed)",
		Runtime:      RuntimeZig,
		Risk:         RiskReadOnly,
		Capabilities: []string{"computer.read"},
		InputSchema: json.RawMessage(`{
			"type":"object",
			"additionalProperties":false
		}`),
		OutputSchema: json.RawMessage(`{
			"type":"object",
			"required":["available","element"],
			"properties":{
				"available":{"type":"boolean"},
				"element":{
					"oneOf":[
						{"type":"null"},
						{
							"type":"object",
							"properties":{
								"name":{"type":"string"},
								"role":{"type":"string"},
								"value":{"type":"string"}
							},
							"additionalProperties":true
						}
					]
				}
			},
			"additionalProperties":false
		}`),
	}, ExecutorFunc(executeComputerUIAFocused)); err != nil {
		return err
	}

	if err := registry.Register(Descriptor{
		ID:           "computer.uia.read_text",
		Version:      1,
		Description:  "Read text and field values directly from the Windows accessibility tree. Use this for exact desktop text when the app exposes it.",
		Runtime:      RuntimeZig,
		Risk:         RiskReadOnly,
		Capabilities: []string{"computer.read"},
		InputSchema: json.RawMessage(`{
			"type":"object",
			"required":["hwnd"],
			"properties":{
				"hwnd":{"type":"integer","minimum":1},
				"max_chars":{"type":"integer","minimum":1,"maximum":100000}
			},
			"additionalProperties":false
		}`),
		OutputSchema: json.RawMessage(`{
			"type":"object",
			"required":["available","hwnd","payload"],
			"properties":{
				"available":{"type":"boolean"},
				"hwnd":{"type":"integer","minimum":1},
				"payload":{
					"oneOf":[
						{"type":"null"},
						{
							"type":"object",
							"properties":{
								"title":{"type":"string"},
								"text":{"type":"string"},
								"fields":{"type":"array"}
							},
							"additionalProperties":true
						}
					]
				}
			},
			"additionalProperties":false
		}`),
	}, ExecutorFunc(executeComputerUIAReadText)); err != nil {
		return err
	}

	if err := registry.Register(Descriptor{
		ID:           "computer.uia.action",
		Version:      1,
		Description:  "Invoke/set_value/toggle/scroll_into_view on a UIA element by hwnd+name+role (Zig; fail closed)",
		Runtime:      RuntimeZig,
		Risk:         RiskMutation,
		Capabilities: []string{"computer.input"},
		InputSchema: json.RawMessage(`{
			"type":"object",
			"required":["hwnd","name","action"],
			"properties":{
				"hwnd":{"type":"integer","minimum":1},
				"name":{"type":"string","minLength":1,"maxLength":512},
				"role":{"type":"string","maxLength":128},
				"action":{"type":"string","enum":["invoke","set_value","toggle","scroll_into_view"]},
				"text":{"type":"string","maxLength":8000},
				"page_context":{"type":"string","maxLength":4000}
			},
			"additionalProperties":false
		}`),
		OutputSchema: json.RawMessage(`{
			"type":"object",
			"required":["ok","message","hwnd","name","action"],
			"properties":{
				"ok":{"type":"boolean"},
				"message":{"type":"string"},
				"verified":{"type":"boolean"},
				"hwnd":{"type":"integer","minimum":1},
				"name":{"type":"string"},
				"role":{"type":"string"},
				"action":{"type":"string","enum":["invoke","set_value","toggle","scroll_into_view"]}
			},
			"additionalProperties":false
		}`),
	}, ExecutorFunc(executeComputerUIAAction)); err != nil {
		return err
	}

	if err := registry.Register(Descriptor{
		ID:           "computer.click",
		Version:      1,
		Description:  "Click at virtual-screen physical pixels via Zig SendInput/X11 (fail closed)",
		Runtime:      RuntimeZig,
		Risk:         RiskMutation,
		Capabilities: []string{"computer.input"},
		InputSchema: json.RawMessage(`{
			"type":"object",
			"required":["x","y"],
			"properties":{
				"x":{"type":"integer"},
				"y":{"type":"integer"},
				"button":{"type":"string","enum":["left","right","middle"]},
				"clicks":{"type":"integer","minimum":1,"maximum":3},
				"label":{"type":"string","maxLength":512},
				"page_context":{"type":"string","maxLength":4000}
			},
			"additionalProperties":false
		}`),
		OutputSchema: json.RawMessage(`{
			"type":"object",
			"required":["ok","x","y","button","clicks"],
			"properties":{
				"ok":{"type":"boolean","const":true},
				"x":{"type":"integer"},
				"y":{"type":"integer"},
				"button":{"type":"string","enum":["left","right","middle"]},
				"clicks":{"type":"integer","minimum":1}
			},
			"additionalProperties":false
		}`),
	}, ExecutorFunc(executeComputerClick)); err != nil {
		return err
	}

	if err := registry.Register(Descriptor{
		ID:           "computer.type",
		Version:      1,
		Description:  "Type UTF-8 text via Zig Unicode key events (fail closed)",
		Runtime:      RuntimeZig,
		Risk:         RiskMutation,
		Capabilities: []string{"computer.input"},
		InputSchema: json.RawMessage(`{
			"type":"object",
			"required":["text"],
			"properties":{
				"text":{"type":"string","minLength":1,"maxLength":8000},
				"per_char_delay_ms":{"type":"integer","minimum":0,"maximum":200},
				"label":{"type":"string","maxLength":512},
				"page_context":{"type":"string","maxLength":4000}
			},
			"additionalProperties":false
		}`),
		OutputSchema: json.RawMessage(`{
			"type":"object",
			"required":["ok","chars"],
			"properties":{
				"ok":{"type":"boolean","const":true},
				"chars":{"type":"integer","minimum":0}
			},
			"additionalProperties":false
		}`),
	}, ExecutorFunc(executeComputerType)); err != nil {
		return err
	}

	if err := registry.Register(Descriptor{
		ID:           "computer.key",
		Version:      1,
		Description:  "Press a key or combo via Zig (enter, tab, ctrl+s, alt+f4, …; fail closed)",
		Runtime:      RuntimeZig,
		Risk:         RiskMutation,
		Capabilities: []string{"computer.input"},
		InputSchema: json.RawMessage(`{
			"type":"object",
			"required":["key"],
			"properties":{
				"key":{"type":"string","minLength":1,"maxLength":64},
				"label":{"type":"string","maxLength":512},
				"page_context":{"type":"string","maxLength":4000}
			},
			"additionalProperties":false
		}`),
		OutputSchema: json.RawMessage(`{
			"type":"object",
			"required":["ok","key","vks"],
			"properties":{
				"ok":{"type":"boolean","const":true},
				"key":{"type":"string","minLength":1},
				"vks":{"type":"array","items":{"type":"integer","minimum":0,"maximum":65535},"minItems":1}
			},
			"additionalProperties":false
		}`),
	}, ExecutorFunc(executeComputerKey)); err != nil {
		return err
	}

	if err := registry.Register(Descriptor{
		ID:           "computer.key_hold",
		Version:      1,
		Description:  "Press and hold a single key via Zig for hold_ms (enter, a, f4, …; no combos; fail closed)",
		Runtime:      RuntimeZig,
		Risk:         RiskMutation,
		Capabilities: []string{"computer.input"},
		InputSchema: json.RawMessage(`{
			"type":"object",
			"required":["key","hold_ms"],
			"properties":{
				"key":{"type":"string","minLength":1,"maxLength":64},
				"hold_ms":{"type":"integer","minimum":0,"maximum":60000}
			},
			"additionalProperties":false
		}`),
		OutputSchema: json.RawMessage(`{
			"type":"object",
			"required":["ok","key","vk","hold_ms"],
			"properties":{
				"ok":{"type":"boolean","const":true},
				"key":{"type":"string","minLength":1},
				"vk":{"type":"integer","minimum":0,"maximum":65535},
				"hold_ms":{"type":"integer","minimum":0,"maximum":60000}
			},
			"additionalProperties":false
		}`),
	}, ExecutorFunc(executeComputerKeyHold)); err != nil {
		return err
	}

	if err := registry.Register(Descriptor{
		ID:           "computer.move",
		Version:      1,
		Description:  "Move the pointer to virtual-screen physical pixels via Zig (hover without click)",
		Runtime:      RuntimeZig,
		Risk:         RiskMutation,
		Capabilities: []string{"computer.input"},
		InputSchema: json.RawMessage(`{
			"type":"object",
			"required":["x","y"],
			"properties":{
				"x":{"type":"integer"},
				"y":{"type":"integer"}
			},
			"additionalProperties":false
		}`),
		OutputSchema: json.RawMessage(`{
			"type":"object",
			"required":["ok","x","y"],
			"properties":{
				"ok":{"type":"boolean","const":true},
				"x":{"type":"integer"},
				"y":{"type":"integer"}
			},
			"additionalProperties":false
		}`),
	}, ExecutorFunc(executeComputerMove)); err != nil {
		return err
	}

	if err := registry.Register(Descriptor{
		ID:           "computer.scroll",
		Version:      1,
		Description:  "Scroll at virtual-screen pixels via Zig (dy>0 up, dx>0 right)",
		Runtime:      RuntimeZig,
		Risk:         RiskMutation,
		Capabilities: []string{"computer.input"},
		InputSchema: json.RawMessage(`{
			"type":"object",
			"required":["x","y"],
			"properties":{
				"x":{"type":"integer"},
				"y":{"type":"integer"},
				"dx":{"type":"integer"},
				"dy":{"type":"integer"}
			},
			"additionalProperties":false
		}`),
		OutputSchema: json.RawMessage(`{
			"type":"object",
			"required":["ok","x","y","dx","dy"],
			"properties":{
				"ok":{"type":"boolean","const":true},
				"x":{"type":"integer"},
				"y":{"type":"integer"},
				"dx":{"type":"integer"},
				"dy":{"type":"integer"}
			},
			"additionalProperties":false
		}`),
	}, ExecutorFunc(executeComputerScroll)); err != nil {
		return err
	}

	if err := registry.Register(Descriptor{
		ID:           "computer.drag",
		Version:      1,
		Description:  "Drag from (x1,y1) to (x2,y2) via Zig interpolated mouse path",
		Runtime:      RuntimeZig,
		Risk:         RiskMutation,
		Capabilities: []string{"computer.input"},
		InputSchema: json.RawMessage(`{
			"type":"object",
			"required":["x1","y1","x2","y2"],
			"properties":{
				"x1":{"type":"integer"},
				"y1":{"type":"integer"},
				"x2":{"type":"integer"},
				"y2":{"type":"integer"},
				"steps":{"type":"integer","minimum":1,"maximum":200}
			},
			"additionalProperties":false
		}`),
		OutputSchema: json.RawMessage(`{
			"type":"object",
			"required":["ok","x1","y1","x2","y2","steps"],
			"properties":{
				"ok":{"type":"boolean","const":true},
				"x1":{"type":"integer"},
				"y1":{"type":"integer"},
				"x2":{"type":"integer"},
				"y2":{"type":"integer"},
				"steps":{"type":"integer","minimum":1}
			},
			"additionalProperties":false
		}`),
	}, ExecutorFunc(executeComputerDrag)); err != nil {
		return err
	}

	if err := registry.Register(Descriptor{
		ID:           "computer.focus",
		Version:      1,
		Description:  "Focus/restore a top-level window by hwnd via Zig (fail closed)",
		Runtime:      RuntimeZig,
		Risk:         RiskMutation,
		Capabilities: []string{"computer.input"},
		InputSchema: json.RawMessage(`{
			"type":"object",
			"required":["hwnd"],
			"properties":{
				"hwnd":{"type":"integer","minimum":1}
			},
			"additionalProperties":false
		}`),
		OutputSchema: json.RawMessage(`{
			"type":"object",
			"required":["ok","hwnd","focused"],
			"properties":{
				"ok":{"type":"boolean"},
				"hwnd":{"type":"integer","minimum":1},
				"focused":{"type":"boolean"}
			},
			"additionalProperties":false
		}`),
	}, ExecutorFunc(executeComputerFocus)); err != nil {
		return err
	}

	if err := registry.Register(Descriptor{
		ID:           "computer.window",
		Version:      1,
		Description:  "Minimize/maximize/restore/close/move/resize a window by hwnd via Zig (fail closed)",
		Runtime:      RuntimeZig,
		Risk:         RiskMutation,
		Capabilities: []string{"computer.input"},
		InputSchema: json.RawMessage(`{
			"type":"object",
			"required":["hwnd","action"],
			"properties":{
				"hwnd":{"type":"integer","minimum":1},
				"action":{"type":"string","enum":["minimize","maximize","restore","close","move","resize"]},
				"x":{"type":"integer"},
				"y":{"type":"integer"},
				"width":{"type":"integer","minimum":0},
				"height":{"type":"integer","minimum":0}
			},
			"additionalProperties":false
		}`),
		OutputSchema: json.RawMessage(`{
			"type":"object",
			"required":["ok","hwnd","action"],
			"properties":{
				"ok":{"type":"boolean","const":true},
				"hwnd":{"type":"integer","minimum":1},
				"action":{"type":"string","enum":["minimize","maximize","restore","close","move","resize"]},
				"x":{"type":"integer"},
				"y":{"type":"integer"},
				"width":{"type":"integer","minimum":0},
				"height":{"type":"integer","minimum":0}
			},
			"additionalProperties":false
		}`),
	}, ExecutorFunc(executeComputerWindow)); err != nil {
		return err
	}

	if err := registry.Register(Descriptor{
		ID:           "clipboard.read",
		Version:      1,
		Description:  "Read OS text clipboard via Zig (CF_UNICODETEXT / X11 CLIPBOARD)",
		Runtime:      RuntimeZig,
		Risk:         RiskReadOnly,
		Capabilities: []string{"computer.read"},
		InputSchema: json.RawMessage(`{
			"type":"object",
			"additionalProperties":false
		}`),
		OutputSchema: json.RawMessage(`{
			"type":"object",
			"required":["text","chars"],
			"properties":{
				"text":{"type":"string"},
				"chars":{"type":"integer","minimum":0}
			},
			"additionalProperties":false
		}`),
	}, ExecutorFunc(executeClipboardRead)); err != nil {
		return err
	}

	if err := registry.Register(Descriptor{
		ID:           "clipboard.read_files",
		Version:      1,
		Description:  "Read CF_HDROP clipboard file paths via Zig (Windows; empty when absent)",
		Runtime:      RuntimeZig,
		Risk:         RiskReadOnly,
		Capabilities: []string{"computer.read"},
		InputSchema: json.RawMessage(`{
			"type":"object",
			"additionalProperties":false
		}`),
		OutputSchema: json.RawMessage(`{
			"type":"object",
			"required":["files","count"],
			"properties":{
				"files":{"type":"array","items":{"type":"string"}},
				"count":{"type":"integer","minimum":0}
			},
			"additionalProperties":false
		}`),
	}, ExecutorFunc(executeClipboardReadFiles)); err != nil {
		return err
	}

	if err := registry.Register(Descriptor{
		ID:           "clipboard.read_image",
		Version:      1,
		Description:  "Read CF_DIB clipboard image as PNG under REMEDY_HOME/computer/clipboard (Windows; path-based to avoid Tool ABI payload bloat)",
		Runtime:      RuntimeZig,
		Risk:         RiskReadOnly,
		Capabilities: []string{"computer.read"},
		InputSchema: json.RawMessage(`{
			"type":"object",
			"properties":{
				"label":{"type":"string"}
			},
			"additionalProperties":false
		}`),
		OutputSchema: json.RawMessage(`{
			"type":"object",
			"required":["available","path","bytes"],
			"properties":{
				"available":{"type":"boolean"},
				"path":{"type":"string"},
				"bytes":{"type":"integer","minimum":0}
			},
			"additionalProperties":false
		}`),
	}, ExecutorFunc(executeClipboardReadImage)); err != nil {
		return err
	}

	if err := registry.Register(Descriptor{
		ID:           "clipboard.write",
		Version:      1,
		Description:  "Replace OS text clipboard via Zig (UTF-8)",
		Runtime:      RuntimeZig,
		Risk:         RiskMutation,
		Capabilities: []string{"computer.input"},
		InputSchema: json.RawMessage(`{
			"type":"object",
			"required":["text"],
			"properties":{
				"text":{"type":"string","maxLength":1000000}
			},
			"additionalProperties":false
		}`),
		OutputSchema: json.RawMessage(`{
			"type":"object",
			"required":["ok","chars"],
			"properties":{
				"ok":{"type":"boolean","const":true},
				"chars":{"type":"integer","minimum":0}
			},
			"additionalProperties":false
		}`),
	}, ExecutorFunc(executeClipboardWrite)); err != nil {
		return err
	}

	if err := registry.Register(Descriptor{
		ID:           "shell.exec",
		Version:      1,
		Description:  "Authorized one-shot argv capture via Zig. argv[0] may be absolute, a bare name (resolved on PATH) or a path relative to cwd; it is resolved to an absolute file before authorization. Cancellation kills the process tree. No os/exec.",
		Runtime:      RuntimeZig,
		Risk:         RiskMutation,
		Capabilities: []string{"process.spawn"},
		InputSchema: json.RawMessage(`{
			"type":"object",
			"required":["argv"],
			"properties":{
				"sandbox":{"type":"boolean","description":"Run without network or project access in a Windows AppContainer. Leave cwd unset."},
				"argv":{
					"type":"array",
					"minItems":1,
					"maxItems":256,
					"items":{"type":"string","minLength":1}
				},
				"cwd":{"type":"string"},
				"env":{
					"type":"object",
					"additionalProperties":{"type":"string"}
				},
				"timeout_ms":{"type":"integer","minimum":1,"maximum":600000},
				"owner_confirmed":{"type":"boolean"},
				"write_roots":{
					"type":"array",
					"items":{"type":"string","minLength":1},
					"maxItems":16
				}
			},
			"additionalProperties":false
		}`),
		OutputSchema: json.RawMessage(`{
			"type":"object",
			"required":["exit_code","timed_out","stdout","stderr"],
			"properties":{
				"exit_code":{"type":"integer","minimum":0},
				"timed_out":{"type":"boolean"},
				"stdout":{"type":"string"},
				"stderr":{"type":"string"}
			},
			"additionalProperties":false
		}`),
	}, ExecutorFunc(executeShellExec)); err != nil {
		return err
	}

	return nil
}

func executeComputerScreenshot(_ context.Context, request Request) (Result, error) {
	var body struct {
		Label  string   `json:"label"`
		X      *int     `json:"x"`
		Y      *int     `json:"y"`
		Width  *int     `json:"width"`
		Height *int     `json:"height"`
		Scale  *float64 `json:"scale"`
	}
	if len(request.Input) > 0 {
		if err := json.Unmarshal(request.Input, &body); err != nil {
			return Result{}, ErrInvalidInput
		}
	}
	label := strings.TrimSpace(body.Label)
	if label == "" {
		label = "capture"
	}
	home := resolveToolHome()
	if home == "" {
		return Result{}, fmt.Errorf("%w: REMEDY_HOME required for computer.screenshot", core.ErrUnavailable)
	}
	hasBounds := body.X != nil && body.Y != nil && body.Width != nil && body.Height != nil
	var info map[string]any
	var err error
	if hasBounds {
		scale := 1.0
		if body.Scale != nil && *body.Scale > 0 {
			scale = *body.Scale
		}
		info, err = core.ScreenshotRegionPNG(home, label, *body.X, *body.Y, *body.Width, *body.Height, scale)
	} else {
		info, err = core.ScreenshotPNG(home, label)
	}
	if err != nil {
		return Result{}, err
	}
	out, err := json.Marshal(info)
	return Result{Output: out}, err
}

func executeComputerPrintWindow(_ context.Context, request Request) (Result, error) {
	var body struct {
		HWND  *uint64 `json:"hwnd"`
		Label string  `json:"label"`
	}
	if err := json.Unmarshal(request.Input, &body); err != nil {
		return Result{}, ErrInvalidInput
	}
	if body.HWND == nil || *body.HWND == 0 {
		return Result{}, ErrInvalidInput
	}
	label := strings.TrimSpace(body.Label)
	if label == "" {
		label = "hwnd"
	}
	home := resolveToolHome()
	if home == "" {
		return Result{}, fmt.Errorf("%w: REMEDY_HOME required for computer.print_window", core.ErrUnavailable)
	}
	info, err := core.PrintWindowPNG(home, label, *body.HWND)
	if err != nil {
		return Result{}, err
	}
	out, err := json.Marshal(info)
	return Result{Output: out}, err
}

func executeComputerWindows(_ context.Context, request Request) (Result, error) {
	var body struct {
		Limit int `json:"limit"`
	}
	if len(request.Input) > 0 {
		if err := json.Unmarshal(request.Input, &body); err != nil {
			return Result{}, ErrInvalidInput
		}
	}
	limit := body.Limit
	if limit <= 0 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}
	raw, err := core.ListWindowsJSON(uint32(limit))
	if err != nil {
		return Result{}, err
	}
	var windows []any
	if len(raw) == 0 {
		windows = []any{}
	} else if err := json.Unmarshal(raw, &windows); err != nil {
		return Result{}, fmt.Errorf("list_windows: invalid JSON: %w", err)
	}
	out, err := json.Marshal(map[string]any{
		"windows": windows,
		"total":   len(windows),
	})
	return Result{Output: out}, err
}

func executeComputerForeground(_ context.Context, request Request) (Result, error) {
	if len(request.Input) > 0 {
		var body map[string]any
		if err := json.Unmarshal(request.Input, &body); err != nil {
			return Result{}, ErrInvalidInput
		}
		if len(body) != 0 {
			return Result{}, ErrInvalidInput
		}
	}
	raw, err := core.ForegroundDetailJSON()
	if err != nil {
		return Result{}, err
	}
	var detail struct {
		HWND  uint64 `json:"hwnd"`
		Title string `json:"title"`
		PID   uint32 `json:"pid"`
		Exe   string `json:"exe"`
	}
	if len(raw) == 0 {
		raw = []byte(`{}`)
	}
	if err := json.Unmarshal(raw, &detail); err != nil {
		return Result{}, fmt.Errorf("foreground_detail: invalid JSON: %w", err)
	}
	out, err := json.Marshal(map[string]any{
		"hwnd": detail.HWND, "title": detail.Title, "pid": detail.PID, "exe": detail.Exe,
	})
	return Result{Output: out}, err
}

func executeComputerMonitors(context.Context, Request) (Result, error) {
	raw, err := core.ListMonitorsJSON()
	if err != nil {
		return Result{}, err
	}
	var monitors []any
	if len(raw) == 0 {
		monitors = []any{}
	} else if err := json.Unmarshal(raw, &monitors); err != nil {
		return Result{}, fmt.Errorf("list_monitors: invalid JSON: %w", err)
	}
	out, err := json.Marshal(map[string]any{
		"monitors": monitors,
		"total":    len(monitors),
	})
	return Result{Output: out}, err
}

func executeComputerSnapshot(_ context.Context, request Request) (Result, error) {
	var body struct {
		HWND          *uint64 `json:"hwnd"`
		MaxElements   int     `json:"max_elements"`
		PreferredOnly *bool   `json:"preferred_only"`
		Limit         int     `json:"limit"`
	}
	if len(request.Input) > 0 {
		if err := json.Unmarshal(request.Input, &body); err != nil {
			return Result{}, ErrInvalidInput
		}
	}

	switch runtime.GOOS {
	case "windows":
		hwnd := uint64(0)
		if body.HWND != nil {
			hwnd = *body.HWND
		}
		maxElements := uint32(0)
		if body.MaxElements > 0 {
			maxElements = uint32(body.MaxElements)
		}
		preferred := true
		if body.PreferredOnly != nil {
			preferred = *body.PreferredOnly
		}
		available, err := core.UIAAvailable()
		if err != nil {
			return Result{}, err
		}
		if !available {
			out, err := json.Marshal(map[string]any{
				"source": "uia", "available": false, "controls": []any{}, "total": 0,
			})
			return Result{Output: out}, err
		}
		raw, err := core.UIAControlSnapshotJSON(hwnd, maxElements, preferred)
		if err != nil {
			return Result{}, err
		}
		controls, err := decodeJSONArrayOrNull(raw)
		if err != nil {
			return Result{}, fmt.Errorf("uia_control_snapshot: invalid JSON: %w", err)
		}
		out, err := json.Marshal(map[string]any{
			"source": "uia", "available": true, "controls": controls, "total": len(controls),
		})
		return Result{Output: out}, err
	case "linux":
		limit := body.Limit
		if limit <= 0 {
			limit = 40
		}
		if limit > 200 {
			limit = 200
		}
		raw, err := core.A11ySnapshotJSON(uint32(limit))
		if err != nil {
			return Result{}, err
		}
		controls, err := decodeJSONArrayOrNull(raw)
		if err != nil {
			return Result{}, fmt.Errorf("a11y_snapshot: invalid JSON: %w", err)
		}
		out, err := json.Marshal(map[string]any{
			"source": "atspi", "available": true, "controls": controls, "total": len(controls),
		})
		return Result{Output: out}, err
	case "darwin":
		limit := body.Limit
		if limit <= 0 {
			limit = 40
		}
		if limit > 200 {
			limit = 200
		}
		raw, err := core.A11ySnapshotJSON(uint32(limit))
		if err != nil {
			return Result{}, err
		}
		controls, err := decodeJSONArrayOrNull(raw)
		if err != nil {
			return Result{}, fmt.Errorf("a11y_snapshot: invalid JSON: %w", err)
		}
		out, err := json.Marshal(map[string]any{
			"source": "ax", "available": true, "controls": controls, "total": len(controls),
		})
		return Result{Output: out}, err
	default:
		return Result{}, core.PlatformUnsupported("computer.snapshot")
	}
}

func executeComputerUIAFocused(_ context.Context, request Request) (Result, error) {
	if len(request.Input) > 0 {
		var body map[string]any
		if err := json.Unmarshal(request.Input, &body); err != nil {
			return Result{}, ErrInvalidInput
		}
		if len(body) != 0 {
			return Result{}, ErrInvalidInput
		}
	}
	available, err := core.UIAAvailable()
	if err != nil {
		return Result{}, err
	}
	if !available {
		out, err := json.Marshal(map[string]any{"available": false, "element": nil})
		return Result{Output: out}, err
	}
	raw, err := core.UIAFocusedElementJSON()
	if err != nil {
		return Result{}, err
	}
	element, err := decodeJSONObjectOrNull(raw)
	if err != nil {
		return Result{}, fmt.Errorf("uia_focused_element: invalid JSON: %w", err)
	}
	redactSecretElement(element)
	out, err := json.Marshal(map[string]any{"available": true, "element": element})
	return Result{Output: out}, err
}

func executeComputerUIAReadText(_ context.Context, request Request) (Result, error) {
	var body struct {
		HWND     *uint64 `json:"hwnd"`
		MaxChars int     `json:"max_chars"`
	}
	if err := json.Unmarshal(request.Input, &body); err != nil {
		return Result{}, ErrInvalidInput
	}
	if body.HWND == nil || *body.HWND == 0 {
		return Result{}, ErrInvalidInput
	}
	if body.MaxChars < 0 || body.MaxChars > 100000 {
		return Result{}, ErrInvalidInput
	}
	hwnd := *body.HWND
	available, err := core.UIAAvailable()
	if err != nil {
		return Result{}, err
	}
	if !available {
		out, err := json.Marshal(map[string]any{
			"available": false, "hwnd": hwnd, "payload": nil,
		})
		return Result{Output: out}, err
	}
	maxChars := uint32(0)
	if body.MaxChars > 0 {
		maxChars = uint32(body.MaxChars)
	}
	raw, err := core.UIAReadWindowTextJSON(hwnd, maxChars)
	if err != nil {
		return Result{}, err
	}
	payload, err := decodeJSONObjectOrNull(raw)
	if err != nil {
		return Result{}, fmt.Errorf("uia_read_window_text: invalid JSON: %w", err)
	}
	redactSecretWindowPayload(payload)
	out, err := json.Marshal(map[string]any{
		"available": true, "hwnd": hwnd, "payload": payload,
	})
	return Result{Output: out}, err
}

func executeComputerUIAAction(_ context.Context, request Request) (Result, error) {
	var body struct {
		HWND   *uint64 `json:"hwnd"`
		Name   string  `json:"name"`
		Role   string  `json:"role"`
		Action string  `json:"action"`
		Text   string  `json:"text"`
	}
	if err := json.Unmarshal(request.Input, &body); err != nil {
		return Result{}, ErrInvalidInput
	}
	if body.HWND == nil || *body.HWND == 0 {
		return Result{}, ErrInvalidInput
	}
	name := strings.TrimSpace(body.Name)
	if name == "" || len(name) > 512 {
		return Result{}, ErrInvalidInput
	}
	role := strings.TrimSpace(body.Role)
	if len(role) > 128 {
		return Result{}, ErrInvalidInput
	}
	action := strings.ToLower(strings.TrimSpace(body.Action))
	switch action {
	case "invoke", "set_value", "toggle", "scroll_into_view":
	default:
		return Result{}, ErrInvalidInput
	}
	if len(body.Text) > 8000 {
		return Result{}, ErrInvalidInput
	}
	if action == "set_value" && vaultHandleIn(body.Text) {
		return Result{}, fmt.Errorf("%w: vault handles cannot be set without a live site binding on this path", ErrInvalidInput)
	}
	hwnd := *body.HWND
	raw, err := core.UIAElementActionJSON(hwnd, name, role, action, body.Text)
	if err != nil {
		return Result{}, err
	}
	var zigOut struct {
		OK       bool   `json:"ok"`
		Message  string `json:"message"`
		Verified *bool  `json:"verified"`
	}
	if err := json.Unmarshal(raw, &zigOut); err != nil {
		return Result{}, fmt.Errorf("uia_element_action: invalid JSON: %w", err)
	}
	payload := map[string]any{
		"ok": zigOut.OK, "message": zigOut.Message,
		"hwnd": hwnd, "name": name, "role": role, "action": action,
	}
	if zigOut.Verified != nil {
		payload["verified"] = *zigOut.Verified
	}
	out, err := json.Marshal(payload)
	return Result{Output: out}, err
}

func executeComputerClick(_ context.Context, request Request) (Result, error) {
	var body struct {
		X      *int   `json:"x"`
		Y      *int   `json:"y"`
		Button string `json:"button"`
		Clicks int    `json:"clicks"`
	}
	if err := json.Unmarshal(request.Input, &body); err != nil {
		return Result{}, ErrInvalidInput
	}
	if body.X == nil || body.Y == nil {
		return Result{}, ErrInvalidInput
	}
	buttonName := strings.ToLower(strings.TrimSpace(body.Button))
	if buttonName == "" {
		buttonName = "left"
	}
	var button uint32
	switch buttonName {
	case "left":
		button = core.MouseLeft
	case "right":
		button = core.MouseRight
	case "middle":
		button = core.MouseMiddle
	default:
		return Result{}, ErrInvalidInput
	}
	clicks := body.Clicks
	if clicks <= 0 {
		clicks = 1
	}
	if clicks > 3 {
		return Result{}, ErrInvalidInput
	}
	xy, ok := screenCoords(*body.X, *body.Y)
	if !ok {
		return Result{}, ErrInvalidInput
	}
	if err := core.MouseClick(xy[0], xy[1], button, uint32(clicks)); err != nil {
		return Result{}, err
	}
	out, err := json.Marshal(map[string]any{
		"ok": true, "x": *body.X, "y": *body.Y, "button": buttonName, "clicks": clicks,
	})
	return Result{Output: out}, err
}

func executeComputerType(_ context.Context, request Request) (Result, error) {
	var body struct {
		Text           string `json:"text"`
		PerCharDelayMS *int   `json:"per_char_delay_ms"`
	}
	if err := json.Unmarshal(request.Input, &body); err != nil {
		return Result{}, ErrInvalidInput
	}
	if body.Text == "" {
		return Result{}, ErrInvalidInput
	}
	if len(body.Text) > 8000 {
		return Result{}, ErrInvalidInput
	}
	if vaultHandleIn(body.Text) {
		return Result{}, fmt.Errorf("%w: vault handles cannot be typed into whatever is focused — name the field (computer.uia.action) so the site binding can run", ErrInvalidInput)
	}
	delay := uint32(5)
	if body.PerCharDelayMS != nil {
		if *body.PerCharDelayMS < 0 || *body.PerCharDelayMS > 200 {
			return Result{}, ErrInvalidInput
		}
		delay = uint32(*body.PerCharDelayMS)
	}
	if err := core.TypeText(body.Text, delay); err != nil {
		return Result{}, err
	}
	out, err := json.Marshal(map[string]any{
		"ok": true, "chars": len([]rune(body.Text)),
	})
	return Result{Output: out}, err
}

func executeComputerKey(_ context.Context, request Request) (Result, error) {
	var body struct {
		Key string `json:"key"`
	}
	if err := json.Unmarshal(request.Input, &body); err != nil {
		return Result{}, ErrInvalidInput
	}
	key := strings.TrimSpace(body.Key)
	if key == "" || len(key) > 64 {
		return Result{}, ErrInvalidInput
	}
	vks, err := resolveKeyCombo(key)
	if err != nil {
		if errors.Is(err, core.ErrUnavailable) || errors.Is(err, core.ErrUnsupported) {
			return Result{}, err
		}
		var hostErr *core.HostError
		if errors.As(err, &hostErr) {
			return Result{}, err
		}
		return Result{}, fmt.Errorf("%w: %v", ErrInvalidInput, err)
	}
	if err := core.KeyCombo(vks); err != nil {
		return Result{}, err
	}
	vkOut := make([]int, len(vks))
	for i, vk := range vks {
		vkOut[i] = int(vk)
	}
	out, err := json.Marshal(map[string]any{
		"ok": true, "key": key, "vks": vkOut,
	})
	return Result{Output: out}, err
}

func executeComputerKeyHold(_ context.Context, request Request) (Result, error) {
	var body struct {
		Key    string `json:"key"`
		HoldMS *int   `json:"hold_ms"`
	}
	if err := json.Unmarshal(request.Input, &body); err != nil {
		return Result{}, ErrInvalidInput
	}
	key := strings.TrimSpace(body.Key)
	if key == "" || len(key) > 64 {
		return Result{}, ErrInvalidInput
	}
	if body.HoldMS == nil || *body.HoldMS < 0 || *body.HoldMS > 60000 {
		return Result{}, ErrInvalidInput
	}
	vks, err := resolveKeyCombo(key)
	if err != nil {
		if errors.Is(err, core.ErrUnavailable) || errors.Is(err, core.ErrUnsupported) {
			return Result{}, err
		}
		var hostErr *core.HostError
		if errors.As(err, &hostErr) {
			return Result{}, err
		}
		return Result{}, fmt.Errorf("%w: %v", ErrInvalidInput, err)
	}
	if len(vks) != 1 {
		return Result{}, fmt.Errorf("%w: key_hold requires a single key, not a combo", ErrInvalidInput)
	}
	holdMS := uint32(*body.HoldMS)
	if err := core.KeyHold(vks[0], holdMS); err != nil {
		return Result{}, err
	}
	out, err := json.Marshal(map[string]any{
		"ok": true, "key": key, "vk": int(vks[0]), "hold_ms": *body.HoldMS,
	})
	return Result{Output: out}, err
}

func executeComputerMove(_ context.Context, request Request) (Result, error) {
	var body struct {
		X *int `json:"x"`
		Y *int `json:"y"`
	}
	if err := json.Unmarshal(request.Input, &body); err != nil {
		return Result{}, ErrInvalidInput
	}
	if body.X == nil || body.Y == nil {
		return Result{}, ErrInvalidInput
	}
	xy, ok := screenCoords(*body.X, *body.Y)
	if !ok {
		return Result{}, ErrInvalidInput
	}
	if err := core.MouseMove(xy[0], xy[1]); err != nil {
		return Result{}, err
	}
	out, err := json.Marshal(map[string]any{"ok": true, "x": *body.X, "y": *body.Y})
	return Result{Output: out}, err
}

func executeComputerScroll(_ context.Context, request Request) (Result, error) {
	var body struct {
		X  *int `json:"x"`
		Y  *int `json:"y"`
		Dx int  `json:"dx"`
		Dy int  `json:"dy"`
	}
	if err := json.Unmarshal(request.Input, &body); err != nil {
		return Result{}, ErrInvalidInput
	}
	if body.X == nil || body.Y == nil {
		return Result{}, ErrInvalidInput
	}
	xy, ok := screenCoords(*body.X, *body.Y)
	if !ok || body.Dx < -maxScrollClicks || body.Dx > maxScrollClicks ||
		body.Dy < -maxScrollClicks || body.Dy > maxScrollClicks {
		return Result{}, ErrInvalidInput
	}
	if err := core.MouseScroll(xy[0], xy[1], int32(body.Dx), int32(body.Dy)); err != nil {
		return Result{}, err
	}
	out, err := json.Marshal(map[string]any{
		"ok": true, "x": *body.X, "y": *body.Y, "dx": body.Dx, "dy": body.Dy,
	})
	return Result{Output: out}, err
}

// maxScreenCoord bounds the pixel coordinates the computer tools accept. A
// virtual desktop spans at most a few tens of thousands of pixels (negative on
// monitors left of or above the primary), so anything wider is a bad call.
// Without the bound int32() wrapped huge values onto real screen positions and
// the native drag maths overflowed.
const maxScreenCoord = 1 << 16

// maxScrollClicks bounds one computer.scroll call. The X11 backend sends one
// button event per click, so an unbounded dy froze input for minutes.
const maxScrollClicks = 100

func screenCoords(values ...int) ([]int32, bool) {
	out := make([]int32, len(values))
	for i, v := range values {
		if v < -maxScreenCoord || v > maxScreenCoord {
			return nil, false
		}
		out[i] = int32(v)
	}
	return out, true
}

func executeComputerDrag(_ context.Context, request Request) (Result, error) {
	var body struct {
		X1    *int `json:"x1"`
		Y1    *int `json:"y1"`
		X2    *int `json:"x2"`
		Y2    *int `json:"y2"`
		Steps int  `json:"steps"`
	}
	if err := json.Unmarshal(request.Input, &body); err != nil {
		return Result{}, ErrInvalidInput
	}
	if body.X1 == nil || body.Y1 == nil || body.X2 == nil || body.Y2 == nil {
		return Result{}, ErrInvalidInput
	}
	steps := body.Steps
	if steps <= 0 {
		steps = 12
	}
	if steps > 200 {
		return Result{}, ErrInvalidInput
	}
	pts, ok := screenCoords(*body.X1, *body.Y1, *body.X2, *body.Y2)
	if !ok {
		return Result{}, ErrInvalidInput
	}
	if err := core.MouseDrag(pts[0], pts[1], pts[2], pts[3], uint32(steps)); err != nil {
		return Result{}, err
	}
	out, err := json.Marshal(map[string]any{
		"ok": true,
		"x1": *body.X1, "y1": *body.Y1, "x2": *body.X2, "y2": *body.Y2,
		"steps": steps,
	})
	return Result{Output: out}, err
}

func executeComputerFocus(_ context.Context, request Request) (Result, error) {
	var body struct {
		HWND *uint64 `json:"hwnd"`
	}
	if err := json.Unmarshal(request.Input, &body); err != nil {
		return Result{}, ErrInvalidInput
	}
	if body.HWND == nil || *body.HWND == 0 {
		return Result{}, ErrInvalidInput
	}
	hwnd := *body.HWND
	focused, err := core.FocusWindow(hwnd)
	if err != nil {
		return Result{}, err
	}
	out, err := json.Marshal(map[string]any{
		"ok": focused, "hwnd": hwnd, "focused": focused,
	})
	return Result{Output: out}, err
}

func executeComputerWindow(_ context.Context, request Request) (Result, error) {
	var body struct {
		HWND   *uint64 `json:"hwnd"`
		Action string  `json:"action"`
		X      *int    `json:"x"`
		Y      *int    `json:"y"`
		Width  *int    `json:"width"`
		Height *int    `json:"height"`
	}
	if err := json.Unmarshal(request.Input, &body); err != nil {
		return Result{}, ErrInvalidInput
	}
	if body.HWND == nil || *body.HWND == 0 {
		return Result{}, ErrInvalidInput
	}
	action := strings.ToLower(strings.TrimSpace(body.Action))
	hwnd := *body.HWND
	var verb uint32
	switch action {
	case "minimize":
		verb = core.WindowMinimize
	case "maximize":
		verb = core.WindowMaximize
	case "restore":
		verb = core.WindowRestore
	case "close":
		verb = core.WindowClose
	case "move", "resize":
		verb = core.WindowMoveResize
	default:
		return Result{}, ErrInvalidInput
	}

	var x, y, width, height int32
	if action == "move" || action == "resize" {
		if action == "move" && (body.X == nil || body.Y == nil) {
			return Result{}, fmt.Errorf("%w: move requires x and y", ErrInvalidInput)
		}
		if action == "resize" && (body.Width == nil || body.Height == nil) {
			return Result{}, fmt.Errorf("%w: resize requires width and height", ErrInvalidInput)
		}
		needRect := body.X == nil || body.Y == nil || body.Width == nil || body.Height == nil
		if needRect {
			left, top, right, bottom, err := core.WindowRect(hwnd)
			if err != nil {
				return Result{}, err
			}
			x, y = left, top
			width = right - left
			if width < 0 {
				width = 0
			}
			height = bottom - top
			if height < 0 {
				height = 0
			}
		}
		if body.X != nil {
			x = int32(*body.X)
		}
		if body.Y != nil {
			y = int32(*body.Y)
		}
		if body.Width != nil {
			if *body.Width < 0 {
				return Result{}, ErrInvalidInput
			}
			width = int32(*body.Width)
		}
		if body.Height != nil {
			if *body.Height < 0 {
				return Result{}, ErrInvalidInput
			}
			height = int32(*body.Height)
		}
	}

	if err := core.ManageWindow(hwnd, verb, x, y, width, height); err != nil {
		return Result{}, err
	}
	payload := map[string]any{"ok": true, "hwnd": hwnd, "action": action}
	if action == "move" || action == "resize" {
		payload["x"] = int(x)
		payload["y"] = int(y)
		payload["width"] = int(width)
		payload["height"] = int(height)
	}
	out, err := json.Marshal(payload)
	return Result{Output: out}, err
}

func executeClipboardRead(_ context.Context, request Request) (Result, error) {
	if len(request.Input) > 0 {
		var body map[string]any
		if err := json.Unmarshal(request.Input, &body); err != nil {
			return Result{}, ErrInvalidInput
		}
		if len(body) != 0 {
			return Result{}, ErrInvalidInput
		}
	}
	text, err := core.ClipboardGetText()
	if err != nil {
		return Result{}, err
	}
	out, err := json.Marshal(map[string]any{
		"text": text, "chars": len([]rune(text)),
	})
	return Result{Output: out}, err
}

func executeClipboardReadFiles(_ context.Context, request Request) (Result, error) {
	if len(request.Input) > 0 {
		var body map[string]any
		if err := json.Unmarshal(request.Input, &body); err != nil {
			return Result{}, ErrInvalidInput
		}
		if len(body) != 0 {
			return Result{}, ErrInvalidInput
		}
	}
	files, err := core.ClipboardGetFiles()
	if err != nil {
		return Result{}, err
	}
	if files == nil {
		files = []string{}
	}
	out, err := json.Marshal(map[string]any{
		"files": files, "count": len(files),
	})
	return Result{Output: out}, err
}

func executeClipboardReadImage(_ context.Context, request Request) (Result, error) {
	label := "clipboard"
	if len(request.Input) > 0 {
		var body map[string]any
		if err := json.Unmarshal(request.Input, &body); err != nil {
			return Result{}, ErrInvalidInput
		}
		for key, value := range body {
			if key != "label" {
				return Result{}, ErrInvalidInput
			}
			s, ok := value.(string)
			if !ok {
				return Result{}, ErrInvalidInput
			}
			if trimmed := strings.TrimSpace(s); trimmed != "" {
				label = trimmed
			}
		}
	}
	png, err := core.ClipboardGetImagePNG()
	if err != nil {
		return Result{}, err
	}
	if len(png) == 0 {
		out, err := json.Marshal(map[string]any{
			"available": false, "path": "", "bytes": 0,
		})
		return Result{Output: out}, err
	}
	home := resolveToolHome()
	if home == "" {
		return Result{}, fmt.Errorf("%w: REMEDY_HOME required for clipboard.read_image", core.ErrUnavailable)
	}
	path, err := core.WriteClipboardPNG(home, label, png)
	if err != nil {
		return Result{}, err
	}
	out, err := json.Marshal(map[string]any{
		"available": true, "path": path, "bytes": len(png),
	})
	return Result{Output: out}, err
}

func executeClipboardWrite(_ context.Context, request Request) (Result, error) {
	var body struct {
		Text *string `json:"text"`
	}
	if err := json.Unmarshal(request.Input, &body); err != nil {
		return Result{}, ErrInvalidInput
	}
	if body.Text == nil {
		return Result{}, ErrInvalidInput
	}
	if len(*body.Text) > 1_000_000 {
		return Result{}, ErrInvalidInput
	}
	if err := core.ClipboardSetText(*body.Text); err != nil {
		return Result{}, err
	}
	out, err := json.Marshal(map[string]any{
		"ok": true, "chars": len([]rune(*body.Text)),
	})
	return Result{Output: out}, err
}

// modelInterpreterPathEnv are module-search-path variables that turn a benign
// command into arbitrary code execution: the interpreter imports from the
// supplied directory before running anything the classifier inspected. The Zig
// host cannot blanket-deny them because the runtime itself sets PYTHONPATH when
// it spawns its own worker; a tool call has no such need, so they are refused
// here, where "supplied by the model" is what the caller actually knows.
var modelInterpreterPathEnv = []string{
	"PYTHONPATH",
	"PYTHONHOME",
	"CLASSPATH",
	"GEM_PATH",
	"GEM_HOME",
	"LUA_PATH",
	"LUA_CPATH",
	"PSMODULEPATH",
	"NODE_PATH",
	"LD_PRELOAD",
	"LD_LIBRARY_PATH",
	"LD_AUDIT",
	"GIT_SSH_COMMAND",
	"GIT_EXEC_PATH",
	"BROWSER",
	"PYTHONSTARTUP",
	"PERL5OPT",
	"NODE_OPTIONS",
	"RUBYOPT",
	"BASH_ENV",
	"ENV",
	"PROMPT_COMMAND",
	"DOTNET_STARTUP_HOOKS",
	"JAVA_TOOL_OPTIONS",
}

// modelDeniedEnvKey returns the first refused variable, or "".
func modelDeniedEnvKey(env map[string]string) string {
	for key := range env {
		trimmed := strings.TrimSpace(key)
		upper := strings.ToUpper(trimmed)
		if strings.HasPrefix(upper, "DYLD_") {
			return trimmed
		}
		for _, denied := range modelInterpreterPathEnv {
			if strings.EqualFold(trimmed, denied) {
				return denied
			}
		}
	}
	return ""
}

// modelSpawnSteeringEnv are variables a command's own text never shows but
// that decide which program runs (PATH, a pager, an editor, an askpass), run
// a command from git config (GIT_CONFIG_COUNT / GIT_CONFIG_KEY_n /
// GIT_CONFIG_VALUE_n can set core.pager, core.sshCommand, ...), run code in
// the shell itself (PS4 with SHELLOPTS=xtrace, ZDOTDIR), or send traffic
// through someone else's proxy. The shell guard and the write jail read the
// command, not its environment, so a tool call may not set them. They are not
// in modelInterpreterPathEnv because a delegated agent inherits the owner's
// own PATH and proxy, which is right for it.
var modelSpawnSteeringEnv = []string{
	"PATH",
	"GIT_CONFIG",
	"GIT_CONFIG_COUNT",
	"GIT_CONFIG_PARAMETERS",
	"GIT_ASKPASS",
	"SSH_ASKPASS",
	"GIT_PROXY_COMMAND",
	"GIT_EXTERNAL_DIFF",
	"GIT_PAGER",
	"PAGER",
	"GIT_EDITOR",
	"GIT_SEQUENCE_EDITOR",
	"EDITOR",
	"VISUAL",
	"LESSOPEN",
	"LESSCLOSE",
	"PS4",
	"SHELLOPTS",
	"BASHOPTS",
	"ZDOTDIR",
	"PERL5LIB",
	"PERLLIB",
	"RUBYLIB",
	"HTTP_PROXY",
	"HTTPS_PROXY",
	"ALL_PROXY",
	"FTP_PROXY",
}

// modelSpawnEnvKey returns the first variable a bash or shell.exec call may
// not set, or "": everything modelDeniedEnvKey refuses, plus the variables
// above and any GIT_CONFIG_* key.
func modelSpawnEnvKey(env map[string]string) string {
	if bad := modelDeniedEnvKey(env); bad != "" {
		return bad
	}
	for key := range env {
		trimmed := strings.TrimSpace(key)
		if strings.HasPrefix(strings.ToUpper(trimmed), "GIT_CONFIG_") {
			return trimmed
		}
		for _, denied := range modelSpawnSteeringEnv {
			if strings.EqualFold(trimmed, denied) {
				return denied
			}
		}
	}
	return ""
}

func vaultHandleIn(text string) bool {
	low := strings.ToLower(text)
	return strings.Contains(text, "{{") && strings.Contains(low, "vault:")
}

func secretFieldBlob(name, role, typ string) string {
	return strings.ToLower(strings.TrimSpace(name + " " + role + " " + typ))
}

func looksSecretField(name, role, typ string) bool {
	blob := secretFieldBlob(name, role, typ)
	for _, k := range []string{"password", "passwd", "passcode", "secret", "otp", "cvv", "cvc", "pin", "ssn"} {
		if strings.Contains(blob, k) {
			return true
		}
	}
	return typ == "password"
}

func redactSecretElement(el map[string]any) {
	if el == nil {
		return
	}
	name, _ := el["name"].(string)
	role, _ := el["role"].(string)
	typ, _ := el["type"].(string)
	if !looksSecretField(name, role, typ) {
		return
	}
	if s, ok := el["value"].(string); ok && s != "" {
		el["value"] = "[redacted]"
		el["value_redacted"] = true
	}
}

func redactSecretWindowPayload(payload map[string]any) {
	if payload == nil {
		return
	}
	fields, ok := payload["fields"].([]any)
	if !ok {
		return
	}
	for _, raw := range fields {
		el, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		redactSecretElement(el)
	}
}

func executeShellExec(ctx context.Context, request Request) (Result, error) {
	var body struct {
		Argv           []string          `json:"argv"`
		Sandbox        bool              `json:"sandbox"`
		Cwd            string            `json:"cwd"`
		Env            map[string]string `json:"env"`
		TimeoutMS      uint32            `json:"timeout_ms"`
		OwnerConfirmed bool              `json:"owner_confirmed"`
		WriteRoots     []string          `json:"write_roots"`
	}
	if err := json.Unmarshal(request.Input, &body); err != nil {
		return Result{}, ErrInvalidInput
	}
	body.Sandbox = RequestsSandbox(request.Input)
	if len(body.Argv) == 0 {
		return Result{}, ErrInvalidInput
	}
	for _, arg := range body.Argv {
		if arg == "" {
			return Result{}, ErrInvalidInput
		}
	}
	if body.Cwd != "" && !filepath.IsAbs(body.Cwd) {
		return Result{}, fmt.Errorf("%w: cwd must be absolute when set", ErrInvalidInput)
	}
	if bad := modelSpawnEnvKey(body.Env); bad != "" {
		return Result{}, fmt.Errorf(
			"%w: %s cannot be set from a tool call — it changes what runs or where it connects "+
				"without the command showing it. Put it on the command line instead",
			ErrInvalidInput, bad)
	}
	argv0, err := resolveShellArgv0(body.Argv[0], body.Cwd)
	if err != nil {
		return Result{}, err
	}
	argv := append([]string{argv0}, body.Argv[1:]...)
	// Omitted/0 used to become Zig's 60s default — too short for cargo/pytest/npm.
	// Build-scale default: 10 minutes (schema max is 600000).
	if body.TimeoutMS == 0 {
		body.TimeoutMS = 600_000
	}
	proc, err := spawnAuthorized(ctx, shellSpawnSpec{
		argv:       argv,
		cwd:        body.Cwd,
		env:        body.Env,
		writeRoots: body.WriteRoots,
		sandbox:    body.Sandbox,
	})
	if err != nil {
		return Result{}, err
	}
	capture := waitShellCapture(ctx, proc, time.Duration(body.TimeoutMS)*time.Millisecond)
	if capture.err != nil {
		return Result{}, capture.err
	}
	out, err := json.Marshal(map[string]any{
		"exit_code": capture.exitCode,
		"timed_out": capture.timedOut,
		"stdout":    string(capture.stdout),
		"stderr":    string(capture.stderr),
	})
	return Result{Output: out}, err
}

// resolveShellArgv0 turns argv[0] into the absolute file the Zig spawn
// authorizes. Absolute paths pass through; a path with separators resolves
// against cwd (or the runtime's working directory when cwd is inherited); a
// bare name resolves on PATH. A name found only via the current directory is
// refused (exec.ErrDot) so a planted binary in the project cannot shadow a
// system tool.
func resolveShellArgv0(argv0, cwd string) (string, error) {
	if filepath.IsAbs(argv0) {
		return argv0, nil
	}
	candidate := argv0
	if strings.ContainsAny(argv0, `/\`) {
		base := cwd
		if base == "" {
			wd, err := os.Getwd()
			if err != nil {
				return "", fmt.Errorf("%w: argv[0] %q is relative and the working directory is unknown: %v", ErrInvalidInput, argv0, err)
			}
			base = wd
		}
		candidate = filepath.Join(base, argv0)
	}
	resolved, err := lookPath(candidate)
	if err != nil {
		return "", fmt.Errorf("%w: argv[0] %q could not be resolved to an absolute executable: %v", ErrInvalidInput, argv0, err)
	}
	abs, err := filepath.Abs(resolved)
	if err != nil {
		return "", fmt.Errorf("%w: argv[0] %q could not be made absolute: %v", ErrInvalidInput, argv0, err)
	}
	return abs, nil
}

// shellSpawnSpec is one authorized child process: the argv the Zig deny
// classifier will see, the working directory, the merged environment and the
// write-jail roots for its lifetime.
type shellSpawnSpec struct {
	argv                    []string
	cwd                     string
	env                     map[string]string
	writeRoots              []string
	inheritOwnerEnvironment bool
	sandbox                 bool
}

// spawnAuthorized mints the capability token for spec and starts the child
// under the write jail. Every process Remedy runs for the model — shell.exec
// and bash — comes through here, so the deny classifier, the token binding and
// the jail always see the same argv the child is actually given. There is no
// second, unpoliced spawn path.
//
// owner_confirmed is never set from a tool call: only the approval queue may
// clear an owner checkpoint, so the Zig owner bit stays false here.
func spawnAuthorized(ctx context.Context, spec shellSpawnSpec) (core.PipedProcess, error) {
	if err := ctx.Err(); err != nil {
		return core.PipedProcess{}, fmt.Errorf("shell spawn: %w", err)
	}
	if spawnNamesSecret(spec.argv, spec.cwd) {
		return core.PipedProcess{}, fmt.Errorf("%w: the command names a path that leads into the auth secrets folder", ErrInvalidInput)
	}
	key, _ := ctx.Value(vaultSandboxSigningKey{}).([]byte)
	if !spec.sandbox || len(key) == 0 {
		var err error
		key, err = secret.EnsureHostSigningKey(resolveToolHome())
		if err != nil {
			return core.PipedProcess{}, fmt.Errorf("shell spawn signing key: %w", err)
		}
	}
	if err := core.EnsureSigningKey(key); err != nil {
		return core.PipedProcess{}, err
	}
	if spec.sandbox {
		if runtime.GOOS != "windows" || spec.cwd != "" || len(spec.writeRoots) != 0 {
			return core.PipedProcess{}, fmt.Errorf("%w: AppContainer requires Windows and its own temporary working directory", ErrInvalidInput)
		}
		env := modelChildEnvironment(spec.env)
		token, nowMS, err := core.IssueAppContainerSpawnToken(spec.argv, env)
		if err != nil {
			return core.PipedProcess{}, err
		}
		return core.ProcessSpawnAppContainerAuthorized(spec.argv, env, token, nowMS)
	}
	// write_roots come from the session binder (project/home). Empty means the
	// jail is unbound for this spawn (Full access scope); Zig still refuses
	// auth paths.
	roots := make([]string, 0, len(spec.writeRoots))
	for _, r := range spec.writeRoots {
		r = strings.TrimSpace(r)
		if r != "" && filepath.IsAbs(r) {
			roots = append(roots, r)
		}
	}
	env := spec.env
	replaceEnv := !spec.inheritOwnerEnvironment
	if replaceEnv {
		env = modelChildEnvironment(env)
	}
	token, nowMS, err := core.IssueProcessSpawnToken(spec.argv, env, replaceEnv, false)
	if err != nil {
		return core.PipedProcess{}, err
	}
	return spawnShellUnderJail(roots, spec.argv, spec.cwd, env, replaceEnv, token, false, nowMS)
}

// spawnNamesSecret reports a word of the command that, read as a path from
// the command's folder, leads into the auth secrets once links and junctions
// are resolved. The core reads the spelling only, so `findstr . link/token`
// through a junction printed the file, and a bare `auth/token` run from the
// Remedy home named no home at all. A filter, like the rest of the shell
// checks: it sees the paths the command names, not the ones a program
// computes.
func spawnNamesSecret(argv []string, cwd string) bool {
	if cwd != "" && isSecretAuthPath(cwd) {
		return true
	}
	for _, arg := range argv {
		words := strings.FieldsFunc(arg, func(r rune) bool {
			return r == ' ' || r == '\t' || r == '\r' || r == '\n' || strings.ContainsRune(`"'|;&<>()=,`, r)
		})
		for _, w := range append(words, arg) {
			if !filepath.IsAbs(w) {
				if cwd == "" {
					continue
				}
				w = filepath.Join(cwd, w)
			}
			if isSecretAuthPath(w) {
				return true
			}
		}
	}
	return false
}

// spawnShellUnderJail installs the write roots and spawns under the core
// write-jail lock so no other spawn can observe a foreign root set.
func spawnShellUnderJail(
	roots, argv []string,
	cwd string,
	env map[string]string,
	replaceEnv bool,
	token []byte,
	ownerConfirmed bool,
	nowMS uint64,
) (core.PipedProcess, error) {
	var proc core.PipedProcess
	err := core.WithWriteJail(roots, func() error {
		var err error
		proc, err = core.ProcessSpawnPipedAuthorized(argv, cwd, env, replaceEnv, token, "", "", ownerConfirmed, nowMS)
		return err
	})
	if err != nil {
		return core.PipedProcess{}, err
	}
	return proc, nil
}

type shellCapture struct {
	exitCode uint32
	timedOut bool
	stdout   []byte
	stderr   []byte
	err      error
}

// waitShellCapture drains the child's pipes and waits for exit, the tool
// timeout, or ctx. Timeout: kill tree, exit_code 1, timed_out true (Python
// signal-cli parity). ctx done: kill tree and return ctx's error so the
// executor reports the call as cancelled rather than as tool output.
func waitShellCapture(ctx context.Context, proc core.PipedProcess, timeout time.Duration) shellCapture {
	stdin, stdout, stderr := proc.Files()
	_ = stdin.Close() // one-shot: the child never gets interactive input

	var outBuf, errBuf boundedBuffer
	readers := make(chan struct{})
	go func() {
		defer close(readers)
		var wg sync.WaitGroup
		wg.Add(2)
		go func() { defer wg.Done(); _, _ = io.Copy(&outBuf, stdout) }()
		go func() { defer wg.Done(); _, _ = io.Copy(&errBuf, stderr) }()
		wg.Wait()
	}()

	type exitStatus struct {
		code uint32
		err  error
	}
	exited := make(chan exitStatus, 1)
	go func() {
		for {
			code, err := core.ProcessWait(proc.Handle, 100)
			if err != nil {
				exited <- exitStatus{err: err}
				return
			}
			if code != nil {
				exited <- exitStatus{code: *code}
				return
			}
		}
	}()

	finish := func(result shellCapture) shellCapture {
		// Pipe EOF follows the last writer in the job; give stragglers a
		// bounded grace period, then close our ends and move on.
		select {
		case <-readers:
		case <-time.After(2 * time.Second):
		}
		_ = stdout.Close()
		_ = stderr.Close()
		_ = core.ProcessClose(proc.Handle)
		result.stdout = outBuf.Bytes("stdout")
		result.stderr = errBuf.Bytes("stderr")
		return result
	}
	killAndReap := func() {
		_ = core.ProcessKillTree(proc.PID)
		select {
		case <-exited:
		case <-time.After(3 * time.Second):
		}
	}

	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case st := <-exited:
		// A cancel or timeout that races with wait must still be reported
		// as cancel/timeout, not as process_wait: invalid argument after
		// the child is already being torn down.
		if err := ctx.Err(); err != nil {
			return finish(shellCapture{err: fmt.Errorf("shell.exec: %w", err)})
		}
		if st.err != nil {
			return finish(shellCapture{err: fmt.Errorf("shell.exec wait: %w", st.err)})
		}
		return finish(shellCapture{exitCode: st.code})
	case <-timer.C:
		killAndReap()
		return finish(shellCapture{exitCode: 1, timedOut: true})
	case <-ctx.Done():
		killAndReap()
		return finish(shellCapture{err: fmt.Errorf("shell.exec: %w", ctx.Err())})
	}
}

// boundedBuffer keeps the first shellCaptureLimit bytes and counts the rest.
type boundedBuffer struct {
	mu      sync.Mutex
	buf     []byte
	dropped int64
}

func (b *boundedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	room := shellCaptureLimit - len(b.buf)
	if room > len(p) {
		room = len(p)
	}
	if room > 0 {
		b.buf = append(b.buf, p[:room]...)
	}
	b.dropped += int64(len(p) - room)
	return len(p), nil
}

func (b *boundedBuffer) Bytes(stream string) []byte {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.dropped == 0 {
		return append([]byte(nil), b.buf...)
	}
	note := fmt.Sprintf("\n[remedy: %d bytes of %s dropped after %d-byte capture limit]\n", b.dropped, stream, shellCaptureLimit)
	return append(append([]byte(nil), b.buf...), note...)
}

func decodeJSONArrayOrNull(raw []byte) ([]any, error) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return []any{}, nil
	}
	var controls []any
	if err := json.Unmarshal(raw, &controls); err != nil {
		return nil, err
	}
	if controls == nil {
		controls = []any{}
	}
	return controls, nil
}

func decodeJSONObjectOrNull(raw []byte) (map[string]any, error) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return nil, nil
	}
	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err != nil {
		return nil, err
	}
	return obj, nil
}

func resolveToolHome() string {
	if env := strings.TrimSpace(os.Getenv("REMEDY_HOME")); env != "" {
		return env
	}
	userHome, err := os.UserHomeDir()
	if err != nil || userHome == "" {
		return ""
	}
	return filepath.Join(userHome, ".remedy")
}

// Named VKs matching Python desktop_policy.VK (plus Arrow* aliases).
var namedVirtualKeys = map[string]uint16{
	"enter": 0x0D, "return": 0x0D,
	"tab":    0x09,
	"escape": 0x1B, "esc": 0x1B,
	"backspace": 0x08,
	"delete":    0x2E, "del": 0x2E,
	"space": 0x20,
	"up":    0x26, "arrowup": 0x26,
	"down": 0x28, "arrowdown": 0x28,
	"left": 0x25, "arrowleft": 0x25,
	"right": 0x27, "arrowright": 0x27,
	"home": 0x24, "end": 0x23,
	"pageup": 0x21, "pagedown": 0x22,
	"f1": 0x70, "f2": 0x71, "f3": 0x72, "f4": 0x73,
	"f5": 0x74, "f6": 0x75, "f7": 0x76, "f8": 0x77,
	"f9": 0x78, "f10": 0x79, "f11": 0x7A, "f12": 0x7B,
	"insert": 0x2D, "ins": 0x2D,
	"printscreen": 0x2C, "prtsc": 0x2C, "prtscn": 0x2C,
	"ctrl": 0x11, "control": 0x11,
	"alt":   0x12,
	"shift": 0x10,
	"win":   0x5B, "meta": 0x5B, "cmd": 0x5B, "super": 0x5B,
}

var modifierVirtualKeys = map[uint16]struct{}{
	0x10: {}, 0x11: {}, 0x12: {}, 0x5B: {},
}

// resolveKeyCombo maps "ctrl+s" / "enter" / "?" to ordered VKs (modifiers first).
// Matches Python desktop_policy.resolve_key_combo.
func resolveKeyCombo(key string) ([]uint16, error) {
	normalized := strings.ReplaceAll(strings.TrimSpace(key), "-", "+")
	rawParts := strings.Split(normalized, "+")
	parts := make([]string, 0, len(rawParts))
	for _, p := range rawParts {
		p = strings.ToLower(strings.TrimSpace(p))
		if p != "" {
			parts = append(parts, p)
		}
	}
	if len(parts) == 0 {
		return nil, fmt.Errorf("empty key")
	}
	mods := make([]uint16, 0, 4)
	mains := make([]uint16, 0, 4)
	hasMod := func(vk uint16) bool {
		for _, m := range mods {
			if m == vk {
				return true
			}
		}
		return false
	}
	for _, p := range parts {
		if vk, ok := namedVirtualKeys[p]; ok {
			if _, isMod := modifierVirtualKeys[vk]; isMod {
				mods = append(mods, vk)
			} else {
				mains = append(mains, vk)
			}
			continue
		}
		runes := []rune(p)
		if len(runes) != 1 {
			return nil, fmt.Errorf("unknown key: %q", p)
		}
		ch := runes[0]
		// ASCII letters/digits map to stable Win32 VKs without layout scan.
		if ch >= 'a' && ch <= 'z' {
			mains = append(mains, uint16(ch-'a'+0x41))
			continue
		}
		if ch >= 'A' && ch <= 'Z' {
			if !hasMod(0x10) {
				mods = append(mods, 0x10)
			}
			mains = append(mains, uint16(ch-'A'+0x41))
			continue
		}
		if ch >= '0' && ch <= '9' {
			mains = append(mains, uint16(ch))
			continue
		}
		scan, err := core.VkKeyScan(uint32(ch))
		if err != nil {
			return nil, err
		}
		if scan == -1 {
			return nil, fmt.Errorf("key has no VK mapping on this layout: %q", p)
		}
		shiftState := (scan >> 8) & 0xFF
		if shiftState&1 != 0 && !hasMod(0x10) {
			mods = append(mods, 0x10)
		}
		if shiftState&2 != 0 && !hasMod(0x11) {
			mods = append(mods, 0x11)
		}
		if shiftState&4 != 0 && !hasMod(0x12) {
			mods = append(mods, 0x12)
		}
		mains = append(mains, uint16(scan&0xFF))
	}
	return append(mods, mains...), nil
}
