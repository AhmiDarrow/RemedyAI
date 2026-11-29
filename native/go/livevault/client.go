package livevault

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Client connects to a loopback vault using a certificate provisioned through
// a trusted, administrator-controlled path. It never follows redirects or
// consults the user's proxy environment or ambient trust store.
type Client struct {
	base *url.URL
	http *http.Client
}

func NewClient(origin string, certificate []byte) (*Client, error) {
	base, err := url.Parse(origin)
	if err != nil || base.Scheme != "https" || base.User != nil || base.Port() == "" ||
		base.Path != "" || base.RawQuery != "" || base.Fragment != "" {
		return nil, errors.New("vault origin must be a loopback HTTPS URL with a port")
	}
	ip := net.ParseIP(base.Hostname())
	if ip == nil || !ip.IsLoopback() {
		return nil, errors.New("vault origin must resolve to a loopback IP")
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(certificate) {
		return nil, errors.New("invalid vault TLS certificate")
	}
	httpClient := &http.Client{
		Timeout: 45 * time.Second,
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS13, RootCAs: roots},
		},
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return errors.New("vault endpoint unexpectedly redirected")
		},
	}
	return &Client{base: base, http: httpClient}, nil
}

func (c *Client) Unlock(ctx context.Context, phrase []byte) (string, error) {
	resp, err := c.request(ctx, http.MethodPost, "/v1/unlock", "", "application/octet-stream", bytes.NewReader(phrase))
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("vault unlock returned HTTP %d", resp.StatusCode)
	}
	var value struct {
		Token string `json:"token"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1024)).Decode(&value); err != nil {
		return "", err
	}
	if len(value.Token) != 64 {
		return "", errors.New("vault returned an invalid lease")
	}
	return value.Token, nil
}

func (c *Client) Lock(ctx context.Context, token string) error {
	resp, err := c.request(ctx, http.MethodPost, "/v1/lock", token, "", nil)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		return fmt.Errorf("vault lock returned HTTP %d", resp.StatusCode)
	}
	return nil
}

func (c *Client) Get(ctx context.Context, route, token string) (*http.Response, error) {
	return c.request(ctx, http.MethodGet, route, token, "", nil)
}

func (c *Client) Post(ctx context.Context, route, token, contentType string, body io.Reader) (*http.Response, error) {
	return c.request(ctx, http.MethodPost, route, token, contentType, body)
}

func (c *Client) request(ctx context.Context, method, route, token, contentType string, body io.Reader) (*http.Response, error) {
	target, err := url.Parse(route)
	if err != nil || target.Host != "" || target.IsAbs() || !strings.HasPrefix(target.Path, "/") || target.Fragment != "" {
		return nil, errors.New("invalid vault request path")
	}
	target.Scheme = c.base.Scheme
	target.Host = c.base.Host
	req, err := http.NewRequestWithContext(ctx, method, target.String(), body)
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", contentType)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	return c.http.Do(req)
}
