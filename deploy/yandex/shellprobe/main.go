// Command shellprobe compares the public HOME shell with this checkout.
package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"time"

	"github.com/daniil/kb-engine/internal/adapter/phonepage"
)

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: shellprobe https://server")
		os.Exit(2)
	}
	if err := probe(context.Background(), http.DefaultTransport, os.Args[1]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func probe(ctx context.Context, rt http.RoundTripper, base string) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	client := &http.Client{Transport: rt, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	local := phonepage.Handler()
	paths := phonepage.ShellPaths()
	base = strings.TrimRight(base, "/")
	// A rolling update can mix revisions. Require one complete clean pass.
	for attempt := 1; ; attempt++ {
		var failure error
		for _, path := range paths {
			if err := checkAsset(ctx, client, local, base, path); err != nil {
				failure = fmt.Errorf("%s: %w", path, err)
				break
			}
		}
		if failure == nil || attempt == 3 {
			return failure
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("%w: %w", failure, ctx.Err())
		case <-time.After(time.Second):
		}
	}
}

func checkAsset(ctx context.Context, client *http.Client, local http.Handler, base, path string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+path, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Cache-Control", "no-cache")
	res, err := client.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP %d", res.StatusCode)
	}

	want := httptest.NewRecorder()
	local.ServeHTTP(want, httptest.NewRequest(http.MethodGet, path, nil))
	if want.Code != http.StatusOK {
		return fmt.Errorf("local HTTP %d", want.Code)
	}
	const version = "X-DVK-Shell-Version"
	if got, expected := res.Header.Get(version), want.Header().Get(version); got == "" || got != expected {
		return fmt.Errorf("%s: got %q, want %q", version, got, expected)
	}
	if got, expected := mediaType(path, res.Header), mediaType(path, want.Header()); got == "" || got != expected {
		return fmt.Errorf("Content-Type: got %q, want %q", got, expected)
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, int64(want.Body.Len())+1))
	if err != nil {
		return err
	}
	if !bytes.Equal(body, want.Body.Bytes()) {
		return errors.New("body differs from embedded build")
	}
	return nil
}

func mediaType(path string, h http.Header) string {
	typ, _, err := mime.ParseMediaType(h.Get("Content-Type"))
	if err != nil {
		return ""
	}
	// FileServer can use the host MIME database.
	if strings.HasSuffix(path, ".woff2") && typ == "application/octet-stream" {
		return "font/woff2"
	}
	if typ == "application/javascript" {
		return "text/javascript"
	}
	return typ
}
