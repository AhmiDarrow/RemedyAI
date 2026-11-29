// Test transport for the disposable CPU inference process. Its upstream is
// an API-key-gated loopback listener. No prompt or response body is logged.
package main

import (
	"crypto/tls"
	"fmt"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"strings"
	"time"
)

func main() {
	if len(os.Args) != 6 {
		os.Exit(2)
	}
	listen, upstream, cert, key, tokenPath := os.Args[1], os.Args[2], os.Args[3], os.Args[4], os.Args[5]
	target, err := url.Parse(upstream)
	if err != nil || target.Scheme != "http" || target.Hostname() != "127.0.0.1" ||
		target.Port() == "" || target.User != nil || target.Path != "" || target.RawQuery != "" {
		os.Exit(2)
	}
	host, _, err := net.SplitHostPort(listen)
	if err != nil || host != "127.0.0.1" {
		os.Exit(2)
	}
	keyFile, err := os.ReadFile(tokenPath)
	if err != nil || strings.TrimSpace(string(keyFile)) == "" {
		os.Exit(2)
	}
	token := "Bearer " + strings.TrimSpace(string(keyFile))
	clear(keyFile)
	proxy := &httputil.ReverseProxy{
		Rewrite: func(request *httputil.ProxyRequest) {
			request.SetURL(target)
			request.Out.Header.Set("Authorization", token)
		},
		Transport:     &http.Transport{ResponseHeaderTimeout: 45 * time.Second},
		FlushInterval: -1,
	}
	mux := http.NewServeMux()
	mux.Handle("POST /v1/chat/completions", proxy)
	server := &http.Server{
		Addr: listen, Handler: mux,
		TLSConfig:         &tls.Config{MinVersion: tls.VersionTLS13},
		ReadHeaderTimeout: 5 * time.Second, WriteTimeout: 130 * time.Second,
	}
	if err := server.ListenAndServeTLS(cert, key); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
