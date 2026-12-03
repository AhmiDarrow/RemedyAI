// Package tools defines the language-neutral Remedy Tool ABI and registry.
package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

var (
	ErrInvalidDescriptor     = errors.New("invalid tool descriptor")
	ErrAlreadyRegistered     = errors.New("tool version is already registered")
	ErrToolNotFound          = errors.New("tool version is not registered")
	ErrInvalidInput          = errors.New("tool input failed schema validation")
	ErrInvalidOutput         = errors.New("tool output failed schema validation")
	ErrAuthorizationRequired = errors.New("tool authorization is required")
	ErrUnauthorized          = errors.New("tool authorization failed")
)

type Risk uint8

const (
	RiskReadOnly Risk = iota
	RiskMutation
	RiskCheckpoint
)

type Runtime string

const (
	RuntimeGo     Runtime = "go"
	RuntimeZig    Runtime = "zig"
	RuntimePython Runtime = "python"
	RuntimeWASM   Runtime = "wasm"
)

type Descriptor struct {
	ID           string          `json:"id"`
	Version      uint32          `json:"version"`
	Description  string          `json:"description"`
	Runtime      Runtime         `json:"runtime"`
	Risk         Risk            `json:"risk"`
	Capabilities []string        `json:"capabilities"`
	Permissions  []string        `json:"permissions"`
	InputSchema  json.RawMessage `json:"input_schema"`
	OutputSchema json.RawMessage `json:"output_schema"`
	// Deadline bounds one Execute of this tool. Zero means the executor owns
	// its own timeout (shell.exec) or no bound was assigned.
	Deadline time.Duration `json:"deadline_ns,omitempty"`
}

type Request struct {
	ToolID          string
	Version         uint32
	Input           json.RawMessage
	CapabilityToken []byte
}

// ImageResult is a binary image a tool produced alongside its JSON output.
// The runtime turns it into a transcript image block. It is deliberately not
// base64 inside Output: the model would then pay for the same pixels twice,
// once as an image and once as a wall of text it cannot read.
type ImageResult struct {
	MediaType string
	Data      []byte
}

type Result struct {
	Output   json.RawMessage
	Evidence []byte
	// Images carries non-text results (screenshot, read of an image file).
	Images []ImageResult
}
type Executor interface {
	Execute(context.Context, Request) (Result, error)
}
type ExecutorFunc func(context.Context, Request) (Result, error)

func (f ExecutorFunc) Execute(ctx context.Context, request Request) (Result, error) {
	return f(ctx, request)
}

// Authorizer verifies the immutable descriptor and request snapshot before an
// executor receives control. Implementations validate capability tokens and
// bind them to the descriptor's declared risk, capabilities, and permissions.
type Authorizer interface {
	Authorize(context.Context, Descriptor, Request) error
}

type AuthorizerFunc func(context.Context, Descriptor, Request) error

func (f AuthorizerFunc) Authorize(ctx context.Context, descriptor Descriptor, request Request) error {
	return f(ctx, descriptor, request)
}

type registered struct {
	descriptor    Descriptor
	input, output *jsonschema.Schema
	executor      Executor
}
type key struct {
	id      string
	version uint32
}
type Registry struct {
	mu         sync.RWMutex
	tools      map[key]registered
	authorizer Authorizer
}

// NewRegistry accepts an optional process-wide authorizer. The variadic shape
// keeps construction source-compatible while rejecting ambiguous policies.
func NewRegistry(authorizers ...Authorizer) *Registry {
	var authorizer Authorizer
	if len(authorizers) == 1 {
		authorizer = authorizers[0]
	}
	return &Registry{tools: make(map[key]registered), authorizer: authorizer}
}

func (r *Registry) Register(descriptor Descriptor, executor Executor) error {
	if descriptor.ID == "" || descriptor.Version == 0 || descriptor.Description == "" || executor == nil {
		return ErrInvalidDescriptor
	}
	if descriptor.Runtime != RuntimeGo && descriptor.Runtime != RuntimeZig && descriptor.Runtime != RuntimePython && descriptor.Runtime != RuntimeWASM {
		return ErrInvalidDescriptor
	}
	if descriptor.Risk > RiskCheckpoint {
		return ErrInvalidDescriptor
	}
	input, err := compileSchema(descriptor.ID+"-input", descriptor.InputSchema)
	if err != nil {
		return fmt.Errorf("%w: input: %v", ErrInvalidDescriptor, err)
	}
	output, err := compileSchema(descriptor.ID+"-output", descriptor.OutputSchema)
	if err != nil {
		return fmt.Errorf("%w: output: %v", ErrInvalidDescriptor, err)
	}
	k := key{descriptor.ID, descriptor.Version}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.tools[k]; exists {
		return ErrAlreadyRegistered
	}
	descriptor.Capabilities = append([]string(nil), descriptor.Capabilities...)
	descriptor.Permissions = append([]string(nil), descriptor.Permissions...)
	descriptor.InputSchema = append(json.RawMessage(nil), descriptor.InputSchema...)
	descriptor.OutputSchema = append(json.RawMessage(nil), descriptor.OutputSchema...)
	r.tools[k] = registered{descriptor: descriptor, input: input, output: output, executor: executor}
	return nil
}

// Unregister removes every version of a tool and reports whether there was
// one. For tools that come and go while the runtime runs (a connector that
// is removed or drops its connection); built-in tools are never unregistered.
func (r *Registry) Unregister(id string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	found := false
	for k := range r.tools {
		if k.id == id {
			delete(r.tools, k)
			found = true
		}
	}
	return found
}

// SetDeadline assigns the per-Execute deadline of a registered tool version.
// Callers that build a registry (NewDefaultToolRegistry) apply their defaults
// here after registration so executors keep declaring only what they know.
func (r *Registry) SetDeadline(id string, version uint32, deadline time.Duration) error {
	if deadline < 0 {
		return fmt.Errorf("%w: negative deadline", ErrInvalidDescriptor)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	k := key{id, version}
	tool, ok := r.tools[k]
	if !ok {
		return ErrToolNotFound
	}
	tool.descriptor.Deadline = deadline
	r.tools[k] = tool
	return nil
}

// WrapExecutor replaces the executor of a registered version. version 0 means
// the latest. Used to route an already-registered tool (computer.snapshot)
// through a second backend without re-registering the id.
func (r *Registry) WrapExecutor(id string, version uint32, wrap func(Executor) Executor) error {
	if wrap == nil {
		return ErrInvalidDescriptor
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	k, err := r.lookupLocked(id, version)
	if err != nil {
		return err
	}
	tool := r.tools[k]
	next := wrap(tool.executor)
	if next == nil {
		return ErrInvalidDescriptor
	}
	tool.executor = next
	r.tools[k] = tool
	return nil
}

// ReplaceSchemas recompiles input and/or output schemas of a registered
// version. A nil/empty blob leaves that side unchanged.
func (r *Registry) ReplaceSchemas(id string, version uint32, input, output json.RawMessage) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	k, err := r.lookupLocked(id, version)
	if err != nil {
		return err
	}
	tool := r.tools[k]
	if len(input) > 0 {
		compiled, err := compileSchema(id+"-input", input)
		if err != nil {
			return fmt.Errorf("%w: input: %v", ErrInvalidDescriptor, err)
		}
		tool.input = compiled
		tool.descriptor.InputSchema = append(json.RawMessage(nil), input...)
	}
	if len(output) > 0 {
		compiled, err := compileSchema(id+"-output", output)
		if err != nil {
			return fmt.Errorf("%w: output: %v", ErrInvalidDescriptor, err)
		}
		tool.output = compiled
		tool.descriptor.OutputSchema = append(json.RawMessage(nil), output...)
	}
	r.tools[k] = tool
	return nil
}

func (r *Registry) lookupLocked(id string, version uint32) (key, error) {
	if version == 0 {
		var latest uint32
		for k := range r.tools {
			if k.id == id && k.version > latest {
				latest = k.version
			}
		}
		version = latest
	}
	k := key{id, version}
	if _, ok := r.tools[k]; !ok {
		return key{}, ErrToolNotFound
	}
	return k, nil
}

// SetDefaultDeadlines assigns rule(descriptor) to every registered version
// that has no Deadline yet. Descriptors that declared their own keep it.
func (r *Registry) SetDefaultDeadlines(rule func(Descriptor) time.Duration) {
	if rule == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for k, tool := range r.tools {
		if tool.descriptor.Deadline != 0 {
			continue
		}
		if d := rule(cloneDescriptor(tool.descriptor)); d > 0 {
			tool.descriptor.Deadline = d
			r.tools[k] = tool
		}
	}
}

func (r *Registry) Resolve(id string, version uint32) (Descriptor, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	tool, ok := r.tools[key{id, version}]
	if !ok {
		return Descriptor{}, ErrToolNotFound
	}
	return cloneDescriptor(tool.descriptor), nil
}

func (r *Registry) Latest(id string) (Descriptor, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	var latest Descriptor
	for k, tool := range r.tools {
		if k.id == id && k.version > latest.Version {
			latest = tool.descriptor
		}
	}
	if latest.Version == 0 {
		return Descriptor{}, ErrToolNotFound
	}
	return cloneDescriptor(latest), nil
}

// List returns the latest version of every registered tool id (stable by id).
func (r *Registry) List() []Descriptor {
	r.mu.RLock()
	defer r.mu.RUnlock()
	latest := map[string]Descriptor{}
	for k, tool := range r.tools {
		prev, ok := latest[k.id]
		if !ok || k.version > prev.Version {
			latest[k.id] = tool.descriptor
		}
	}
	out := make([]Descriptor, 0, len(latest))
	for _, d := range latest {
		out = append(out, cloneDescriptor(d))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

func (r *Registry) Execute(ctx context.Context, request Request) (Result, error) {
	r.mu.RLock()
	tool, ok := r.tools[key{request.ToolID, request.Version}]
	r.mu.RUnlock()
	if !ok {
		return Result{}, ErrToolNotFound
	}
	descriptor := cloneDescriptor(tool.descriptor)
	execRequest := cloneRequest(request)
	input, err := decodeJSON(execRequest.Input)
	if err != nil {
		return Result{}, fmt.Errorf("%w: %v", ErrInvalidInput, err)
	}
	if verr := tool.input.Validate(input); verr != nil {
		// Models often quote numbers and booleans ("max_results": "5"). Take
		// the value the schema asks for when the string is exactly that, and
		// check again; anything else is still refused.
		fixed, changed := coerceToSchema(input, descriptor.InputSchema)
		if !changed || tool.input.Validate(fixed) != nil {
			return Result{}, fmt.Errorf("%w: %v", ErrInvalidInput, verr)
		}
		raw, err := json.Marshal(fixed)
		if err != nil {
			return Result{}, fmt.Errorf("%w: %v", ErrInvalidInput, verr)
		}
		input, execRequest.Input = fixed, raw
	}
	protected := descriptor.Risk != RiskReadOnly || len(descriptor.Capabilities) != 0 || len(descriptor.Permissions) != 0
	if protected {
		if r.authorizer == nil || len(request.CapabilityToken) == 0 {
			return Result{}, ErrAuthorizationRequired
		}
		authRequest := cloneRequest(request)
		if err := r.authorizer.Authorize(ctx, descriptor, authRequest); err != nil {
			return Result{}, fmt.Errorf("%w: %v", ErrUnauthorized, err)
		}
	}
	result, err := tool.executor.Execute(ctx, execRequest)
	if err != nil {
		return result, err
	}
	output, err := decodeJSON(result.Output)
	if err != nil {
		return Result{}, fmt.Errorf("%w: %v", ErrInvalidOutput, err)
	}
	if verr := tool.output.Validate(output); verr != nil {
		// A successful execution already happened (side effects included);
		// dropping its payload would hide real work from the model. Surface
		// the contract drift in the log and hand the payload through.
		slog.Warn("tool output failed schema validation",
			"tool", descriptor.ID, "version", descriptor.Version, "error", verr.Error())
	}
	return result, nil
}

func cloneDescriptor(descriptor Descriptor) Descriptor {
	descriptor.Capabilities = append([]string(nil), descriptor.Capabilities...)
	descriptor.Permissions = append([]string(nil), descriptor.Permissions...)
	descriptor.InputSchema = append(json.RawMessage(nil), descriptor.InputSchema...)
	descriptor.OutputSchema = append(json.RawMessage(nil), descriptor.OutputSchema...)
	return descriptor
}

func cloneRequest(request Request) Request {
	request.Input = append(json.RawMessage(nil), request.Input...)
	request.CapabilityToken = append([]byte(nil), request.CapabilityToken...)
	return request
}

func compileSchema(name string, raw json.RawMessage) (*jsonschema.Schema, error) {
	document, err := jsonschema.UnmarshalJSON(bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	compiler := jsonschema.NewCompiler()
	compiler.AssertFormat()
	compiler.UseLoader(denyLoader{})
	location := "urn:remedy:tool:" + name
	if err := compiler.AddResource(location, document); err != nil {
		return nil, err
	}
	return compiler.Compile(location)
}

type denyLoader struct{}

func (denyLoader) Load(string) (any, error) {
	return nil, errors.New("external schema references are disabled")
}

func decodeJSON(raw []byte) (any, error) {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		return nil, err
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		return nil, errors.New("multiple JSON values")
	}
	return value, nil
}

// coerceToSchema turns top-level string values into the integer, number or
// boolean their property declares, when the string is exactly such a value,
// and lowers a time or size limit above its maximum to that maximum: a model
// that asks for 620 s where 600 s is the most wants the most.
func coerceToSchema(input any, schema json.RawMessage) (any, bool) {
	obj, ok := input.(map[string]any)
	if !ok {
		return input, false
	}
	var doc struct {
		Properties map[string]struct {
			Type    any          `json:"type"`
			Maximum *json.Number `json:"maximum"`
		} `json:"properties"`
	}
	if json.Unmarshal(schema, &doc) != nil {
		return input, false
	}
	out := make(map[string]any, len(obj))
	changed := false
	for k, v := range obj {
		out[k] = v
		str, isStr := v.(string)
		prop, known := doc.Properties[k]
		if !isStr || !known {
			continue
		}
		types := []string{}
		switch t := prop.Type.(type) {
		case string:
			types = append(types, t)
		case []any:
			for _, x := range t {
				if s, ok := x.(string); ok {
					types = append(types, s)
				}
			}
		}
		str = strings.TrimSpace(str)
		for _, t := range types {
			if t == "string" {
				break // a string is allowed as it is
			}
			if t == "integer" {
				if n, err := strconv.ParseInt(str, 10, 64); err == nil {
					out[k], changed = json.Number(strconv.FormatInt(n, 10)), true
					break
				}
			}
			if t == "number" {
				if f, err := strconv.ParseFloat(str, 64); err == nil && !math.IsInf(f, 0) && !math.IsNaN(f) {
					out[k], changed = json.Number(str), true
					break
				}
			}
			if t == "boolean" && (str == "true" || str == "false") {
				out[k], changed = str == "true", true
				break
			}
		}
	}
	for k, v := range out {
		n, isNum := v.(json.Number)
		most := doc.Properties[k].Maximum
		if !isNum || most == nil || !isLimitField(k) {
			continue
		}
		got, err1 := n.Float64()
		top, err2 := most.Float64()
		if err1 == nil && err2 == nil && got > top {
			out[k], changed = *most, true
		}
	}
	return out, changed
}

// isLimitField says a property is a cap on time or size, where less than asked
// is still what was asked for. Never a value that picks something (a key code).
func isLimitField(name string) bool {
	switch name {
	case "timeout_ms", "timeout_s", "wait_ms", "limit", "lines", "context":
		return true
	}
	return strings.HasPrefix(name, "max_")
}
