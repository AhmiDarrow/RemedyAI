package httpapi

import (
	"context"
	"errors"
	"log"
	"runtime/debug"
)

var errTurnCrashed = errors.New("Something went wrong inside Remedy and this reply stopped. Send continue to pick it up. The details are in her log")

// containLearning, deferred in her background learning, ends that one round when
// something in the owner's files or chats trips a bug.
func containLearning(what string) {
	if p := recover(); p != nil {
		log.Printf("%s crashed: %v\n%s", what, p, debug.Stack())
	}
}

// runContained runs one turn. A crash in it ends that reply, not the runtime with
// every other chat, helper and download in it.
func runContained(runner TurnRunner, ctx context.Context, req TurnRequest, emit func(string) error) (err error) {
	defer func() {
		if p := recover(); p != nil {
			log.Printf("turn in chat %s crashed: %v\n%s", req.SessionID, p, debug.Stack())
			err = errTurnCrashed
		}
	}()
	return runner.RunTurn(ctx, req, emit)
}
