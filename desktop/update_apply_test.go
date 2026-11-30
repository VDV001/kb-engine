package main

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/daniil/kb-engine/internal/domain"
)

func TestStartVerifiedWindowsInstaller(t *testing.T) {
	valid := []byte("verified installer")
	pub, src := signedRelease(t, "v0.41.0", valid)
	desk := newUpdateDesk("v0.40.0", src, pub, "windows-amd64", nil)
	offer, err := desk.u.Check(t.Context())
	if err != nil || !offer.Available() {
		t.Fatalf("signed update not available: %v", err)
	}

	for _, tt := range []struct {
		name string
		data []byte
		want error
	}{
		{name: "matches signed offer", data: valid},
		{name: "changed bytes at same size", data: []byte("modified installer"), want: domain.ErrReleaseAssetMismatch},
		{name: "short copy", data: []byte("short"), want: domain.ErrReleaseAssetMismatch},
	} {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "DVK-Setup.exe")
			if err := os.WriteFile(path, tt.data, 0o600); err != nil {
				t.Fatal(err)
			}
			var launched string
			err := startVerifiedWindowsInstaller(path, offer, func(path string) error {
				launched = path
				return nil
			})
			if !errors.Is(err, tt.want) {
				t.Fatalf("error = %v, want %v", err, tt.want)
			}
			if (tt.want == nil && launched != path) || (tt.want != nil && launched != "") {
				t.Fatalf("unexpected launch: %q", launched)
			}
		})
	}
}
