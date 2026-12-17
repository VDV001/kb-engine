package main

import (
	"archive/zip"
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

type zf struct {
	name string
	body string
	mode os.FileMode
}

func makeZip(t *testing.T, files ...zf) string {
	t.Helper()
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	for _, f := range files {
		h := &zip.FileHeader{Name: f.name, Method: zip.Deflate}
		h.SetMode(f.mode)
		fw, err := w.CreateHeader(h)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = fw.Write([]byte(f.body))
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(t.TempDir(), "DVK.zip")
	if err := os.WriteFile(p, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

// Распаковка не выходит из своей папки и не берет ссылки; исполняемый бит
// сохраняется (бандл без него не запустится) (#651).
func TestExtractZipIsStrict(t *testing.T) {
	ok := makeZip(t, zf{"kb.app/Contents/MacOS/kb", "bin", 0o755}, zf{"kb.app/Contents/Info.plist", "plist", 0o644})
	dir := t.TempDir()
	if err := extractZip(ok, dir, 1<<20); err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(filepath.Join(dir, "kb.app/Contents/MacOS/kb"))
	if err != nil || st.Mode()&0o111 == 0 {
		t.Fatalf("exec bit lost: %v %v", st, err)
	}
	for name, z := range map[string]string{
		"zip-slip": makeZip(t, zf{"../evil", "x", 0o644}),
		"absolute": makeZip(t, zf{"/etc/evil", "x", 0o644}),
		"symlink":  makeZip(t, zf{"kb.app/link", "/etc/passwd", os.ModeSymlink | 0o777}),
		"too big":  makeZip(t, zf{"kb.app/big", string(make([]byte, 2<<20)), 0o644}),
	} {
		d := t.TempDir()
		if err := extractZip(z, d, 1<<20); err == nil {
			t.Errorf("%s accepted", name)
		}
		if left, _ := os.ReadDir(d); name != "too big" && len(left) != 0 {
			t.Errorf("%s left files: %d", name, len(left))
		}
	}
}

func TestExtractZipKeepsExistingBundle(t *testing.T) {
	dir := t.TempDir()
	bundle := filepath.Join(dir, "kb.app")
	if err := os.Mkdir(bundle, 0o700); err != nil {
		t.Fatal(err)
	}
	original := filepath.Join(bundle, "original")
	if err := os.WriteFile(original, []byte("existing bundle"), 0o600); err != nil {
		t.Fatal(err)
	}
	archive := makeZip(t, zf{"kb.app/Contents/MacOS/kb", "bin", 0o755})
	if err := extractZip(archive, dir, 1<<20); err == nil {
		t.Fatal("extraction into an existing bundle succeeded")
	}
	if data, err := os.ReadFile(original); err != nil || string(data) != "existing bundle" {
		t.Fatalf("existing bundle changed: %q, %v", data, err)
	}
}

func TestExtractZipChecksBundleLayoutBeforeWriting(t *testing.T) {
	bin := zf{"kb.app/Contents/MacOS/kb", "bin", 0o755}
	for name, extra := range map[string]zf{
		"additional app":   {"Another.app/Contents/Info.plist", "plist", 0o644},
		"outside bundle":   {"notes.txt", "note", 0o644},
		"outside Contents": {"kb.app/notes.txt", "note", 0o644},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			if err := extractZip(makeZip(t, bin, extra), dir, 1<<20); err == nil {
				t.Fatal("unexpected entry accepted")
			}
			if left, err := os.ReadDir(dir); err != nil || len(left) != 0 {
				t.Fatalf("unexpected output: %v, %v", left, err)
			}
		})
	}
}

// Подмена бандла: новый на месте, прежний — рядом .old; негодный архив
// оставляет окно как было и не оставляет мусора (#651).
func TestInstallMac(t *testing.T) {
	root := t.TempDir()
	app := filepath.Join(root, "kb.app")
	if err := os.MkdirAll(filepath.Join(app, "Contents/MacOS"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(app, "Contents/MacOS/kb"), []byte("old"), 0o755); err != nil {
		t.Fatal(err)
	}
	verifyOK := func(string) error { return nil }
	bad := makeZip(t, zf{"kb.app/Contents/Info.plist", "no binary", 0o644})
	if err := installMac(bad, app, verifyOK); err == nil {
		t.Fatal("a bundle without the binary accepted")
	}
	if b, _ := os.ReadFile(filepath.Join(app, "Contents/MacOS/kb")); string(b) != "old" {
		t.Errorf("window changed by a bad archive: %q", b)
	}
	if left, _ := os.ReadDir(root); len(left) != 1 {
		t.Errorf("litter after a bad archive: %v", left)
	}
	good := makeZip(t, zf{"kb.app/Contents/MacOS/kb", "new", 0o755})
	badSignature := errors.New("неверная подпись пакета")
	if err := installMac(good, app, func(candidate string) error {
		if candidate == app {
			t.Fatal("expected verification of the unpacked candidate")
		}
		if b, err := os.ReadFile(filepath.Join(candidate, macBinary)); err != nil || string(b) != "new" {
			t.Fatalf("candidate not fully extracted: %q, %v", b, err)
		}
		return badSignature
	}); !errors.Is(err, badSignature) {
		t.Fatalf("invalid signature accepted: %v", err)
	}
	if b, _ := os.ReadFile(filepath.Join(app, macBinary)); string(b) != "old" {
		t.Fatalf("installed bundle was changed: %q", b)
	}
	if left, _ := os.ReadDir(root); len(left) != 1 {
		t.Fatalf("litter after a bad signature: %v", left)
	}
	if err := installMac(good, app, verifyOK); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(app, "Contents/MacOS/kb")); string(b) != "new" {
		t.Errorf("not replaced: %q", b)
	}
	if b, _ := os.ReadFile(filepath.Join(app+".old", "Contents/MacOS/kb")); string(b) != "old" {
		t.Errorf("no backup: %q", b)
	}
	if err := installMac(good, app, verifyOK); err != nil { // повторная установка заменяет прежний .old
		t.Errorf("second install: %v", err)
	}
}

// Путь бандла берется из пути исполняемого файла: не бандл — нечего менять.
func TestBundleOf(t *testing.T) {
	if got, ok := bundleOf("/Applications/kb.app/Contents/MacOS/kb"); !ok || got != "/Applications/kb.app" {
		t.Errorf("%q %v", got, ok)
	}
	if _, ok := bundleOf("/usr/local/bin/kb"); ok {
		t.Error("a bare binary is not a bundle")
	}
}

func TestInstallMacAcrossBundleNames(t *testing.T) {
	for _, tt := range []struct {
		name      string
		installed string
		archive   string
	}{
		{"branded archive on legacy installation", "kb.app", "DVK Desktop.app"},
		{"legacy archive on branded installation", "DVK Desktop.app", "kb.app"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			app := filepath.Join(dir, tt.installed)
			executable := filepath.Join(app, macBinary)
			if err := os.MkdirAll(filepath.Dir(executable), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(executable, []byte("old"), 0o755); err != nil {
				t.Fatal(err)
			}

			archive := makeZip(t, zf{tt.archive + "/" + macBinary, "new", 0o755})
			err := installMac(archive, app, func(candidate string) error {
				if got := filepath.Base(candidate); got != tt.archive {
					t.Fatalf("verified bundle = %q, want %q", got, tt.archive)
				}
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
			if got, err := os.ReadFile(executable); err != nil || string(got) != "new" {
				t.Errorf("installed executable = %q, %v", got, err)
			}
			if got, err := os.ReadFile(filepath.Join(app+".old", macBinary)); err != nil || string(got) != "old" {
				t.Errorf("backup executable = %q, %v", got, err)
			}
		})
	}
}
