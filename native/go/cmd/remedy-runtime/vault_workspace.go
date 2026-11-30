package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"time"

	"github.com/AhmiDarrow/RemedyAI/native/go/sysres"
	"github.com/AhmiDarrow/RemedyAI/native/go/tools"
)

// runVaultWorkspace is a one-shot worker invoked by the desktop under the
// current Windows user. It opens no server, database, provider or vault lease.
func runVaultWorkspace(input io.Reader, output io.Writer) error {
	if !sysres.StandardWindowsProcess() {
		return errors.New("protected workspace tools require a standard Windows process")
	}
	var request struct {
		Tool      string
		Workspace string
		Args      json.RawMessage
	}
	decoder := json.NewDecoder(io.LimitReader(input, 128<<10))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&request); err != nil {
		return err
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return errors.New("expected one workspace request")
	}
	var args map[string]json.RawMessage
	if err := json.Unmarshal(request.Args, &args); err != nil || args == nil {
		return errors.New("workspace tool arguments must be an object")
	}
	registry := tools.NewRegistry(tools.AuthorizerFunc(func(context.Context, tools.Descriptor, tools.Request) error {
		// This process has only the signed-in user's permissions. The desktop
		// authorizes the action before starting the worker.
		return nil
	}))
	ctx, cancel := context.WithTimeout(context.Background(), 24*time.Second)
	defer cancel()
	var id string
	switch request.Tool {
	case "workspace_read":
		var name string
		if len(args) != 1 || json.Unmarshal(args["path"], &name) != nil {
			return errors.New("workspace read accepts only a relative path")
		}
		text, err := tools.ReadProtectedWorkspaceText(request.Workspace, name)
		if err != nil {
			return err
		}
		return json.NewEncoder(output).Encode(text)
	case "workspace_write", "workspace_edit", "workspace_glob", "workspace_grep":
		id = request.Tool[len("workspace_"):]
		root := filepath.Clean(request.Workspace)
		if !filepath.IsAbs(root) || filepath.Dir(root) == root {
			return errors.New("select an absolute project folder below the drive root")
		}
		if raw, ok := args["path"]; ok {
			var name string
			if err := json.Unmarshal(raw, &name); err != nil {
				return err
			}
			if !filepath.IsLocal(name) || strings.Contains(name, ":") ||
				strings.Contains("/"+filepath.ToSlash(name)+"/", "/../") {
				return errors.New("workspace paths must be relative and stay inside the selected project")
			}
		}
		if err := tools.RegisterFileTools(registry); err != nil {
			return err
		}
		args["workspace_root"], _ = json.Marshal(root)
		args["access_scope"] = json.RawMessage(`"project"`)
	case "sandbox_command":
		if len(args) != 1 || args["command"] == nil {
			return errors.New("the sandbox accepts only a command")
		}
		var command string
		if err := json.Unmarshal(args["command"], &command); err != nil {
			return err
		}
		result, err := tools.ExecuteVaultSandbox(ctx, command)
		return writeVaultWorkspaceResult(output, result, err)
	case "alongside_fetch":
		if len(args) != 1 || args["url"] == nil {
			return errors.New("Alongside accepts one public URL")
		}
		if err := tools.RegisterWebTools(registry, tools.WebOptions{}); err != nil {
			return err
		}
		id = "web.fetch"
		args["max_chars"] = json.RawMessage("4000")
	default:
		return errors.New("unsupported protected workspace action")
	}
	payload, err := json.Marshal(args)
	if err != nil {
		return err
	}
	result, err := registry.Execute(ctx, tools.Request{ToolID: id, Version: 1, Input: payload, CapabilityToken: []byte{1}})
	return writeVaultWorkspaceResult(output, result, err)
}

func writeVaultWorkspaceResult(output io.Writer, result tools.Result, err error) error {
	if err != nil {
		return err
	}
	if !json.Valid(result.Output) {
		return errors.New("invalid workspace tool response")
	}
	_, err = fmt.Fprintln(output, string(result.Output))
	return err
}
