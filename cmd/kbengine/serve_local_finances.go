package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/daniil/kb-engine/internal/adapter/blob"
	"github.com/daniil/kb-engine/internal/adapter/blob/blobfs"
	"github.com/daniil/kb-engine/internal/adapter/catalogjson"
	"github.com/daniil/kb-engine/internal/adapter/userauth"
)

// runServeLocalFinances is the private window-to-engine protocol. The window
// sends a per-process token over stdin; EOF shuts down the engine even if the
// window crashes. Stdout is reserved for the bound address.
func runServeLocalFinances(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("serve-local-finances", flag.ContinueOnError)
	fs.SetOutput(stderr)
	dir := fs.String("data", "", "local storage directory")
	if code, stop := parseFlags(fs, args); stop {
		return code
	}
	if *dir == "" || fs.NArg() != 0 {
		fmt.Fprintln(stderr, "serve-local-finances: --data is required")
		return 2
	}
	input := bufio.NewReaderSize(stdin, 256)
	line, err := input.ReadSlice('\n')
	token := strings.TrimSpace(string(line))
	if err != nil || len(token) != 43 {
		fmt.Fprintln(stderr, "serve-local-finances: invalid startup token")
		return 2
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		_, _ = io.Copy(io.Discard, input)
		cancel()
	}()
	if err := serveLocalFinances(ctx, *dir, token, stdout, stderr); err != nil {
		fmt.Fprintln(stderr, "serve-local-finances:", err)
		return 1
	}
	return 0
}

func serveLocalFinances(ctx context.Context, dir, token string, stdout, stderr io.Writer) error {
	handler, err := localFinanceHandler(ctx, dir, stderr)
	if err != nil {
		return err
	}
	// Bind before announcing the address. The window only sends credentials
	// to an address received through the pipe from its already-bound child.
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return err
	}
	defer func() { _ = listener.Close() }()
	if _, err := fmt.Fprintln(stdout, listener.Addr()); err != nil {
		return err
	}
	server := newServeServer(listener.Addr().String(), handler, token, nil)
	return serveHTTPUntil(ctx, server, func() error { return server.Serve(listener) })
}

func localFinanceHandler(ctx context.Context, dir string, stderr io.Writer) (http.Handler, error) {
	store, err := blobfs.New(dir)
	if err != nil {
		return nil, err
	}
	key := userauth.LocalFinanceCatalogKey()
	if _, err := store.Put(ctx, key, []byte("{\"entries\":[]}\n"), ""); err != nil && !errors.Is(err, blob.ErrConflict) {
		return nil, err
	}
	source, err := storeCatalogSource(ctx, store, key, stderr)
	if err != nil {
		return nil, err
	}
	source.writer = storeCatalogWriter{w: lockedLocalCatalog{store: store, key: key}, now: time.Now}
	return buildServeHandlerFrom(source, "", "", "", "", "", "", "", "", nil)
}

// lockedLocalCatalog uses the same sidecar as local CLI edits and retains
// blobfs confinement, size limits and conditional writes.
type lockedLocalCatalog struct {
	store *blobfs.Store
	key   string
}

func (w lockedLocalCatalog) Update(ctx context.Context, change func([]byte) ([]byte, error)) error {
	return w.store.WithFileLock(ctx, w.key, func() error {
		return catalogjson.NewStoreWriter(w.store, w.key).Update(ctx, change)
	})
}
