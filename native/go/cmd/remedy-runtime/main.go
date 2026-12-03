// Command remedy-runtime is the native runtime probe and production local API.
// Packaged Desktop and `remedy serve` launch this binary as the :7400 authority.
// --serve binds 127.0.0.1:7400 by default; --listen overrides (desktop-chosen
// port or ephemeral). Never implied by --probe alone.
// Python does not bind :7400. `tauri:dev` may still use a live Python sidecar
// unless REMEDY_RUNTIME_SIDECAR=1; packaged builds fail closed without this binary.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"runtime"

	"github.com/AhmiDarrow/RemedyAI/native/go/cli"
	"github.com/AhmiDarrow/RemedyAI/native/go/httpapi"
	"github.com/AhmiDarrow/RemedyAI/native/go/parentwatch"
	"github.com/AhmiDarrow/RemedyAI/native/go/secret"
	"github.com/AhmiDarrow/RemedyAI/native/go/servelock"
	"github.com/AhmiDarrow/RemedyAI/native/go/sysres"
)

const (
	protocolVersion = 1
	toolABIVersion  = 1
	// cliVersion tells the Python `remedy` launcher this build carries the CLI.
	cliVersion = 1
	// defaultServeAddr is the production loopback listen for --serve.
	defaultServeAddr = "127.0.0.1:7400"
)

type probeResult struct {
	Status   string `json:"status"`
	Protocol int    `json:"protocol"`
	ToolABI  int    `json:"tool_abi"`
	OS       string `json:"os"`
	Arch     string `json:"arch"`
	CLI      int    `json:"cli"`
}

func currentProbe() probeResult {
	return probeResult{
		Status:   "ready",
		Protocol: protocolVersion,
		ToolABI:  toolABIVersion,
		OS:       runtime.GOOS,
		Arch:     runtime.GOARCH,
		CLI:      cliVersion,
	}
}

// resolveServeAddr picks the loopback bind for --serve/--listen.
// Explicit --listen wins; bare --serve is production :7400.
func resolveServeAddr(listen string, serve bool) string {
	if listen != "" {
		return listen
	}
	if serve {
		return defaultServeAddr
	}
	return ""
}

func main() {
	if len(os.Args) == 2 && os.Args[1] == "--vault-workspace" {
		if err := runVaultWorkspace(os.Stdin, os.Stdout); err != nil {
			_ = json.NewEncoder(os.Stdout).Encode(map[string]string{"worker_error": err.Error()})
			os.Exit(1)
		}
		return
	}
	// The normal sidecar and CLI cannot reopen the old plaintext profile
	// once this Windows account has an administrator-registered vault.
	if len(os.Args) != 2 || (os.Args[1] != "--probe" && os.Args[1] != "--version") {
		if registered, err := sysres.VaultRegisteredForCurrentUser(); registered || err != nil {
			fmt.Fprintln(os.Stderr, "This Windows account uses Remedy Vault. Open the vault from Remedy Desktop.")
			os.Exit(1)
		}
	}
	// `remedy <command>`: the Python launcher execs this binary with the
	// user's argv, so the CLI lives here. Runtime flags (--probe, --serve,
	// --listen) fall through to the flag parser below.
	if args := os.Args[1:]; cli.IsCLI(args) {
		os.Exit(cli.Run(args, os.Stdout, os.Stderr, os.Stdin, cli.Hooks{
			Serve: func(addr, home string, onBound func(string)) int {
				return serveRuntime(addr, home, false, onBound)
			},
		}, httpapi.Version))
	}

	probe := flag.Bool("probe", false, "emit one JSON readiness record and exit")
	listen := flag.String("listen", "", "loopback HTTP listen address (overrides --serve default; e.g. 127.0.0.1:7410 or 127.0.0.1:0)")
	serve := flag.Bool("serve", false, "serve the production local HTTP API (defaults --listen to 127.0.0.1:7400)")
	smokeFixture := flag.Bool("smoke-fixture", false, "use FixtureTurnRunner instead of cognition (explicit smoke only)")
	flag.Parse()

	if *probe {
		if err := json.NewEncoder(os.Stdout).Encode(currentProbe()); err != nil {
			fmt.Fprintln(os.Stderr, "unable to encode probe")
			os.Exit(1)
		}
		return
	}

	addr := resolveServeAddr(*listen, *serve)
	if addr == "" {
		fmt.Fprintln(os.Stderr, "remedy-runtime requires --probe or --listen/--serve")
		os.Exit(2)
	}

	os.Exit(serveRuntime(addr, httpapi.ResolveHomeDir(""), *smokeFixture, nil))
}

// serveRuntime runs the production local API on addr until interrupted and
// returns the process exit code. onBound, when set, also runs once the
// listener is up (remedy serve prints the WebUI link from it).
func serveRuntime(addr, home string, smoke bool, onBound func(string)) int {
	// Desktop sidecar on macOS: exit when the GUI parent dies (Linux uses
	// PR_SET_PDEATHSIG; Windows uses a kill-on-close job object).
	parentwatch.StartIfDesktopSidecar()

	// SIGTERM too: Linux pdeathsig and the macOS parent-PID watch both send it.
	notify := append([]os.Signal{os.Interrupt}, parentwatch.ShutdownSignals()...)
	ctx, stop := signal.NotifyContext(context.Background(), notify...)
	defer stop()
	// The desktop holds our input open and closes it to ask us to finish and
	// leave: Windows has no SIGTERM to send a process without a console.
	if os.Getenv("REMEDY_STOP_ON_STDIN_CLOSE") == "1" {
		go func() {
			_, _ = io.Copy(io.Discard, os.Stdin)
			stop()
		}()
	}

	serveLock := servelock.New(home)
	if ok, msg := serveLock.TryAcquire(); !ok {
		fmt.Fprintln(os.Stderr, msg)
		return 1
	}
	defer serveLock.Release()
	go serveLock.RunHeartbeat(ctx)

	// Durable Zig HMAC key in the secret store (never logged). httpapi terminal
	// / computer routes install the same on-disk key into remedy_core when they
	// spawn ConPTY; Connect Tailscale management loads remedy_core lazily via
	// native/go/core for CLI/msiexec (no os/exec). Python host_binding shares
	// the file.
	if _, err := secret.EnsureHostSigningKey(""); err != nil {
		fmt.Fprintf(os.Stderr, "remedy-runtime host signing key: %v\n", err)
		return 1
	}

	var runner httpapi.TurnRunner
	var voiceWorker httpapi.VoiceWorker
	var visionWorker httpapi.VisionWorker
	if smoke {
		runner = httpapi.NewFixtureTurnRunner()
	} else {
		// Per-turn ResolveChatModel uses the configured provider or optional RMB.
		cognition := httpapi.NewCognitionTurnRunner(httpapi.ResolveListenModel(home))
		cognition.Config.Reconnects = 6 // about four minutes
		cognition.HomeDir = home
		// Everything a turn needs runs in this process or in a native helper:
		// the prompt, the tools, mail and calendar, voice and vision. No
		// interpreter is started.
		// Voice and vision are native. Speech models run in the remedy-voice
		// helper, started the first time she speaks or listens. Local image
		// descriptions use the optional RMB model the owner installs.
		go httpapi.RemoveLegacyPython(home)
		nativeVoice := httpapi.NewNativeVoiceWorker()
		defer nativeVoice.Close()
		voiceWorker = nativeVoice
		visionWorker = httpapi.NewNativeVisionWorker()
		runner = cognition
	}

	err := httpapi.ListenAndServe(ctx, addr, httpapi.Config{
		TurnRunner:   runner,
		VoiceWorker:  voiceWorker,
		VisionWorker: visionWorker,
		// Starts and stops the local model host (llama-server).
		RmbController: httpapi.NewNativeRmbController(),
		// The real runtime keeps the managed ClaimIDX host (off in --smoke runs).
		ManageClaimidx: !smoke,
		// So does the local search engine web.search prefers.
		ManageSearchHost: !smoke,
		HomeDir:          home,
	}, func(bound string) {
		fmt.Fprintf(os.Stderr, "remedy-runtime listening on http://%s\n", bound)
		if onBound != nil {
			onBound(bound)
		}
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "remedy-runtime serve failed: %v\n", err)
		return 1
	}
	return 0
}
