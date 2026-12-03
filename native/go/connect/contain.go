package connect

import (
	"fmt"
	"log"
	"runtime/debug"
)

// contained, deferred where bytes from outside are read, ends that connection
// when they trip a bug. Without it one packet could end the whole runtime.
func contained(what string, err *error) {
	if p := recover(); p != nil {
		log.Printf("connect: %s crashed: %v\n%s", what, p, debug.Stack())
		if err != nil {
			*err = fmt.Errorf("%s crashed", what)
		}
	}
}
