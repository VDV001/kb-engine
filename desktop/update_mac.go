package main

import (
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// maxBundle — предел распакованной сборки окна: Go-бинарь с рамкой весит
// десятки МБ, архив-бомба до сотен ГБ — не наш выпуск.
const maxBundle = 300 << 20

// macBinary — исполняемый файл внутри бандла (justfile: Contents/MacOS/kb).
const macBinary = "Contents/MacOS/kb"

// extractZip unpacks zipPath into dir, строго (#651): пути только внутри dir
// (zip-slip и абсолютные — отказ), ссылки не берутся, общий размер не больше
// limit; исполняемый бит сохраняется. Все записи проверяются до первой записи на
// диск; ошибка при записи стирает уже созданное.
func extractZip(zipPath, dir string, limit int64) error {
	r, err := zip.OpenReader(zipPath)
	if err != nil {
		return err
	}
	defer func() { _ = r.Close() }()
	bundle, err := checkZip(r.File, limit)
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	// The archive owns a newly created bundle, so a failed extraction can
	// remove its work without touching a pre-existing bundle.
	if err := root.Mkdir(bundle, 0o755); err != nil {
		return err
	}
	extracted := false
	defer func() {
		if !extracted {
			_ = root.RemoveAll(bundle)
		}
	}()
	appRoot, err := root.OpenRoot(bundle)
	if err != nil {
		return err
	}
	defer func() { _ = appRoot.Close() }()

	var written int64
	for _, f := range r.File {
		_, rel, ok := strings.Cut(f.Name, "/")
		if !ok || rel == "" {
			continue // the bundle directory already exists
		}
		dst, err := filepath.Localize(strings.TrimSuffix(rel, "/"))
		if err != nil {
			return err
		}
		if f.FileInfo().IsDir() {
			if err := appRoot.MkdirAll(dst, 0o755); err != nil {
				return err
			}
			continue
		}
		if err := appRoot.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return err
		}
		perm := os.FileMode(0o644)
		if f.Mode()&0o111 != 0 {
			perm = 0o755
		}
		n, err := copyEntry(appRoot, f, dst, perm, limit-written)
		written += n
		if err != nil {
			return err
		}
	}
	extracted = true
	return nil
}

// checkZip checks the complete archive before writing: one app bundle with
// Contents, regular files and directories, no duplicate names, bounded size.
func checkZip(files []*zip.File, limit int64) (string, error) {
	var bundle string
	var total uint64
	seen := make(map[string]bool, len(files))
	for _, f := range files {
		name := strings.TrimSuffix(f.Name, "/")
		if _, err := filepath.Localize(name); err != nil || name == "." || strings.ContainsRune(name, '\\') {
			return "", fmt.Errorf("архив: путь вне папки: %q", f.Name)
		}
		mode := f.Mode()
		if !mode.IsRegular() && !mode.IsDir() {
			return "", fmt.Errorf("архив: ссылки и устройства не берутся: %q", f.Name)
		}
		top, rel, inside := strings.Cut(name, "/")
		if !strings.HasSuffix(top, ".app") || top == ".app" || (bundle != "" && bundle != top) {
			return "", errors.New("в архиве должен быть один бандл .app")
		}
		switch {
		case !inside, rel == "Contents":
			if !mode.IsDir() {
				return "", fmt.Errorf("архив: ожидался каталог: %q", f.Name)
			}
		case !strings.HasPrefix(rel, "Contents/"):
			return "", fmt.Errorf("архив: запись вне Contents: %q", f.Name)
		}
		if seen[name] {
			return "", fmt.Errorf("архив: повтор имени: %q", f.Name)
		}
		seen[name] = true
		bundle = top
		if limit < 0 || f.UncompressedSize64 > uint64(limit)-total {
			return "", errors.New("архив: распакованное больше предела")
		}
		total += f.UncompressedSize64
	}
	if bundle == "" {
		return "", errors.New("в архиве должен быть один бандл .app")
	}
	return bundle, nil
}

// copyEntry writes one archive file; больше max байт — отказ (заголовок мог соврать).
func copyEntry(root *os.Root, f *zip.File, dst string, perm os.FileMode, max int64) (int64, error) {
	in, err := f.Open()
	if err != nil {
		return 0, err
	}
	defer func() { _ = in.Close() }()
	out, err := root.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, perm)
	if err != nil {
		return 0, err
	}
	n, err := io.Copy(out, io.LimitReader(in, max+1))
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err == nil && n > max {
		err = errors.New("архив: распакованное больше предела")
	}
	return n, err
}

// verifyMacBundle проверяет исполняемый файл и ресурсы после распаковки.
func verifyMacBundle(ctx context.Context, bundle string) error {
	out, err := exec.CommandContext(ctx, "/usr/bin/codesign", "--verify", "--deep", "--strict", bundle).CombinedOutput()
	if err != nil {
		return fmt.Errorf("macOS не приняла подпись новой сборки: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	return nil
}

// installMac replaces the window bundle with the one in zipPath (#651): новый
// собирается рядом (одна файловая система — rename атомарен), прежний уходит в
// <бандл>.old, при сбое возвращается на место. Окно запущенным не трогается:
// macOS держит бинарь открытым, перезапуск — отдельным шагом.
func installMac(zipPath, bundle string, verify func(string) error) error {
	tmp, err := os.MkdirTemp(filepath.Dir(bundle), ".dvk-new-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	if err := extractZip(zipPath, tmp, maxBundle); err != nil {
		return err
	}
	apps, _ := filepath.Glob(filepath.Join(tmp, "*.app"))
	if len(apps) != 1 {
		return errors.New("в архиве должен быть один бандл .app")
	}
	bin, err := os.Stat(filepath.Join(apps[0], macBinary))
	if err != nil || !bin.Mode().IsRegular() || bin.Mode()&0o111 == 0 {
		return errors.New("в сборке нет исполняемого файла окна")
	}
	if err := verify(apps[0]); err != nil {
		return err
	}
	old := bundle + ".old"
	if err := os.RemoveAll(old); err != nil {
		return err
	}
	if err := os.Rename(bundle, old); err != nil {
		return err
	}
	if err := os.Rename(apps[0], bundle); err != nil {
		if rerr := os.Rename(old, bundle); rerr != nil {
			return errors.Join(err, rerr)
		}
		return err
	}
	return nil
}

// bundleOf is the .app bundle the executable runs from; не бандл — менять нечего.
func bundleOf(exe string) (string, bool) {
	macos := filepath.Dir(exe)
	contents := filepath.Dir(macos)
	app := filepath.Dir(contents)
	if filepath.Base(macos) != "MacOS" || filepath.Base(contents) != "Contents" || !strings.HasSuffix(app, ".app") {
		return "", false
	}
	return app, true
}
