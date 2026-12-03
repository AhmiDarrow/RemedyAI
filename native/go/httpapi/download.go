package httpapi

import (
	"context"
	"errors"
	"io"
	"net/http"
	"sync/atomic"
	"time"
)

// downloadStall is how long a download may bring nothing before it is given
// up. There is no limit on how long one takes: models are gigabytes.
const downloadStall = 90 * time.Second

var errDownloadStalled = errors.New("the download stalled: nothing arrived for a while. Check the connection and try again")

// startDownload sends req and ends it when nothing arrives for stall, from the
// first byte of the answer to the last of the body.
func startDownload(req *http.Request, stall time.Duration) (*http.Response, error) {
	ctx, cancel := context.WithCancel(req.Context())
	b := &stallingBody{cancel: cancel, stall: stall}
	b.timer = time.AfterFunc(stall, func() {
		b.stalled.Store(true)
		cancel()
	})
	resp, err := http.DefaultClient.Do(req.WithContext(ctx))
	if err != nil {
		b.timer.Stop()
		cancel()
		if b.stalled.Load() {
			err = errDownloadStalled
		}
		return nil, err
	}
	b.body, resp.Body = resp.Body, b
	return resp, nil
}

type stallingBody struct {
	body    io.ReadCloser
	cancel  context.CancelFunc
	timer   *time.Timer
	stall   time.Duration
	stalled atomic.Bool
}

func (b *stallingBody) Read(p []byte) (int, error) {
	n, err := b.body.Read(p)
	if n > 0 {
		b.timer.Reset(b.stall)
	}
	if err != nil && err != io.EOF && b.stalled.Load() {
		err = errDownloadStalled
	}
	return n, err
}

func (b *stallingBody) Close() error {
	b.timer.Stop()
	defer b.cancel()
	return b.body.Close()
}
