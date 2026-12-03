package httpapi

import (
	"context"
	"errors"
	"testing"
)

type crashingRunner struct{}

func (crashingRunner) RunTurn(context.Context, TurnRequest, func(string) error) error {
	var m map[string]int
	m["x"] = 1
	return nil
}

func TestACrashEndsTheReplyNotTheRuntime(t *testing.T) {
	err := runContained(crashingRunner{}, context.Background(), TurnRequest{SessionID: "s1"}, func(string) error { return nil })
	if !errors.Is(err, errTurnCrashed) {
		t.Fatal(err)
	}
}
