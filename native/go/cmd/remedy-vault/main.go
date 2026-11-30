// Command remedy-vault hosts the separately authenticated profile reader.
// It is built separately from the desktop runtime.
package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"time"

	"github.com/AhmiDarrow/RemedyAI/native/go/httpapi"
	"github.com/AhmiDarrow/RemedyAI/native/go/livevault"
	"github.com/AhmiDarrow/RemedyAI/native/go/parentwatch"
	"github.com/AhmiDarrow/RemedyAI/native/go/secret"
	"github.com/AhmiDarrow/RemedyAI/native/go/sysres"
)

const verifierName = ".vault-unlock-verifier.json"

func main() {
	args := os.Args[1:]
	service, err := sysres.RunWindowsService("RemedyVault", func(ctx context.Context, ready func()) error {
		if len(args) != 5 || args[0] != "serve" {
			return errors.New("RemedyVault service requires the serve command")
		}
		return run(ctx, args, func(string) { ready() })
	})
	if !service && err == nil {
		ctx, stop := signal.NotifyContext(context.Background(), append([]os.Signal{os.Interrupt}, parentwatch.ShutdownSignals()...)...)
		defer stop()
		err = run(ctx, args, func(addr string) {
			fmt.Fprintf(os.Stderr, "remedy-vault listening on https://%s\n", addr)
		})
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, ready func(string)) error {
	if len(args) == 3 && args[0] == "verify-migration" {
		return httpapi.VerifyVaultMigration(ctx, args[1], args[2])
	}
	if len(args) >= 4 && args[0] == "read" {
		return readProfile(args[1], args[2], args[3:], os.Stdin, os.Stdout)
	}
	if len(args) == 5 && args[0] == "write" {
		return writeProfile(args[1], args[2], args[3], args[4], os.Stdin, os.Stdout)
	}
	if len(args) == 4 && args[0] == "backup" {
		return exportProfile(args[1], args[2], args[3], os.Stdin)
	}
	if len(args) < 2 || !filepath.IsAbs(args[1]) {
		return usageError()
	}
	home := args[1]
	verifierPath := filepath.Join(home, verifierName)
	switch args[0] {
	case "enroll":
		if len(args) != 2 {
			return usageError()
		}
		return enroll(verifierPath, os.Stdin)
	case "serve":
		if len(args) != 5 {
			return usageError()
		}
		if err := httpapi.ValidateListenAddr(args[2]); err != nil {
			return err
		}
		return serve(ctx, home, verifierPath, args[2], args[3], args[4], ready)
	default:
		return usageError()
	}
}

func usageError() error {
	return errors.New("usage: remedy-vault verify-migration <legacy-profile> <restored-profile> or remedy-vault enroll <private-profile> (passphrase on standard input) or remedy-vault serve <private-profile> <loopback-address> <tls-cert> <tls-key> or remedy-vault read|write|backup <https-origin> <trusted-cert> ...")
}

func enroll(path string, input io.Reader) error {
	secret, err := readSecret(input)
	defer clear(secret)
	if err != nil {
		return err
	}
	v, err := livevault.NewVerifier(secret)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	writeErr := json.NewEncoder(f).Encode(v)
	if err := errors.Join(writeErr, f.Sync(), f.Close()); err != nil {
		_ = os.Remove(path)
		return err
	}
	return nil
}

type passphraseInput struct {
	*bufio.Reader
	file *os.File
}

func newPassphraseInput(input io.Reader) *passphraseInput {
	file, _ := input.(*os.File)
	return &passphraseInput{Reader: bufio.NewReaderSize(input, 1027), file: file}
}

func readSecret(input io.Reader) ([]byte, error) {
	reader, ok := input.(*passphraseInput)
	if !ok {
		reader = newPassphraseInput(input)
	}
	if file := reader.file; file != nil && secret.IsTerminal(file.Fd()) {
		restore, hidden := secret.DisableEcho(file)
		if !hidden {
			return nil, errors.New("could not disable echo for the vault passphrase")
		}
		defer restore()
		fmt.Fprint(os.Stderr, "Vault passphrase: ")
		defer fmt.Fprintln(os.Stderr)
	}
	line, err := reader.ReadSlice('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		clear(line)
		return nil, errors.New("read bounded vault passphrase from standard input")
	}
	return bytes.TrimSuffix(bytes.TrimSuffix(line, []byte("\n")), []byte("\r")), nil
}

func readProfile(origin, certPath string, routes []string, input io.Reader, output io.Writer) error {
	return withLease(origin, certPath, input, func(ctx context.Context, client *livevault.Client, token string) error {
		return readRoutes(ctx, client, token, routes, output)
	})
}

func withLease(origin, certPath string, input io.Reader, run func(context.Context, *livevault.Client, string) error) error {
	cert, err := os.ReadFile(certPath)
	if err != nil {
		return err
	}
	client, err := livevault.NewClient(origin, cert)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	secret, err := readSecret(input)
	defer clear(secret)
	if err != nil {
		return err
	}
	token, err := client.Unlock(ctx, secret)
	clear(secret)
	if err != nil {
		return err
	}
	result := run(ctx, client, token)
	lockCtx, stop := context.WithTimeout(context.Background(), 10*time.Second)
	defer stop()
	return errors.Join(result, client.Lock(lockCtx, token))
}

func readRoutes(ctx context.Context, client *livevault.Client, token string, routes []string, output io.Writer) error {
	for _, route := range routes {
		resp, err := client.Get(ctx, route, token)
		if err != nil {
			return err
		}
		if resp.StatusCode != http.StatusOK {
			resp.Body.Close()
			return fmt.Errorf("vault read returned HTTP %d", resp.StatusCode)
		}
		_, copyErr := io.Copy(output, resp.Body)
		if err := errors.Join(copyErr, resp.Body.Close()); err != nil {
			return err
		}
		if _, err := fmt.Fprintln(output); err != nil {
			return err
		}
	}
	return nil
}

func writeProfile(origin, certPath, route, jsonPath string, input io.Reader, output io.Writer) error {
	payload, err := os.ReadFile(jsonPath)
	if err != nil {
		return err
	}
	return withLease(origin, certPath, input, func(ctx context.Context, client *livevault.Client, token string) error {
		response, err := client.Post(ctx, route, token, "application/json", bytes.NewReader(payload))
		if err != nil {
			return err
		}
		defer response.Body.Close()
		if response.StatusCode < 200 || response.StatusCode >= 300 {
			return fmt.Errorf("vault write returned HTTP %d", response.StatusCode)
		}
		_, err = io.Copy(output, response.Body)
		return err
	})
}

func exportProfile(origin, certPath, destination string, input io.Reader) error {
	// Use one buffer across the independently prompted unlock and backup
	// passphrases so a pipe cannot lose a prefetched second line.
	reader := newPassphraseInput(input)
	return withLease(origin, certPath, reader, func(ctx context.Context, client *livevault.Client, token string) error {
		secret, err := readSecret(reader)
		defer clear(secret)
		if err != nil {
			return err
		}
		response, err := client.Post(ctx, "/api/profile/backup", token, "application/octet-stream", bytes.NewReader(secret))
		clear(secret)
		if err != nil {
			return err
		}
		defer response.Body.Close()
		if response.StatusCode != http.StatusOK {
			return fmt.Errorf("vault backup returned HTTP %d", response.StatusCode)
		}
		file, err := os.OpenFile(destination, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			return err
		}
		_, copyErr := io.Copy(file, response.Body)
		if err := errors.Join(copyErr, file.Sync(), file.Close()); err != nil {
			_ = os.Remove(destination)
			return err
		}
		return nil
	})
}

func serve(ctx context.Context, home, verifierPath, addr, certPath, keyPath string, ready func(string)) error {
	credentials, err := os.Open(verifierPath)
	if err != nil {
		return err
	}
	var verifier livevault.Verifier
	decodeErr := json.NewDecoder(io.LimitReader(credentials, 16<<10)).Decode(&verifier)
	if err := errors.Join(decodeErr, credentials.Close()); err != nil {
		return err
	}
	cert, err := tls.LoadX509KeyPair(certPath, keyPath)
	if err != nil {
		return err
	}
	data, closeData, err := httpapi.OpenVaultProfile(home)
	if err != nil {
		return err
	}
	defer closeData()
	gate, err := livevault.NewGate(verifier, data)
	if err != nil {
		return err
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	defer ln.Close()
	server := &http.Server{
		Handler:           gate,
		TLSConfig:         &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{cert}},
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      45 * time.Second,
		IdleTimeout:       30 * time.Second,
		MaxHeaderBytes:    16 << 10,
	}
	done := make(chan error, 1)
	go func() { done <- server.ServeTLS(ln, "", "") }()
	ready(ln.Addr().String())
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		err := server.Shutdown(shutdown)
		if err != nil {
			_ = server.Close()
		}
		serveErr := <-done
		if errors.Is(serveErr, http.ErrServerClosed) {
			serveErr = nil
		}
		return errors.Join(err, serveErr)
	}
}
