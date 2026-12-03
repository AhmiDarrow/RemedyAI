package connect_test

import (
	"context"
	"net"
	"testing"

	"github.com/AhmiDarrow/RemedyAI/native/go/connect"
)

type crashingConn struct{ net.Conn }

func (crashingConn) Read([]byte) (int, error) { panic("a packet tripped a bug") }

func TestACrashInOneConnectionEndsOnlyIt(t *testing.T) {
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()
	if _, err := connect.RunSession(context.Background(), crashingConn{a}, connect.SessionConfig{Home: t.TempDir()}); err == nil {
		t.Fatal("no error")
	}
}
