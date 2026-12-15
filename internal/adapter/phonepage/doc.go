// Package phonepage serves the phone chat page (#622, этап 4): статика под
// /m/, вшитая в бинарь. Данных в ней нет, поэтому она отдается без токена;
// токен телефона и ключ переписки приходят во фрагменте адреса QR и дальше
// живут только в браузере телефона.
package phonepage

import (
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"fmt"
	"io/fs"
	"net/http"
	"strings"
	"time"
)

//go:embed static
var static embed.FS

// csp: только свои файлы и свой kb-сервер; без inline и eval, без чужих фреймов.
const csp = "default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self' data:; connect-src 'self'; " +
	"manifest-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'"

const shellVersionHeader = "X-DVK-Shell-Version"

// Handler serves /m/ (и /m → /m/).
func Handler() http.Handler {
	sub, err := fs.Sub(static, "static")
	if err != nil {
		panic(err) // каталог вшит при сборке
	}
	return shellHandler(sub)
}

func shellHandler(sub fs.FS) http.Handler {
	version, worker, err := versionedWorker(sub)
	if err != nil {
		panic(err)
	}
	page, err := fs.ReadFile(sub, "index.html")
	if err != nil {
		panic(err) // вшитая стартовая страница
	}
	index := strings.Replace(string(page), "__DVK_SHELL_VERSION__", version[:12], 1)
	files := http.StripPrefix("/m/", http.FileServerFS(sub))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/m" {
			http.Redirect(w, r, "/m/", http.StatusMovedPermanently)
			return
		}
		h := w.Header()
		h.Set("Content-Security-Policy", csp)
		h.Set("Referrer-Policy", "no-referrer") // адрес с ключом во фрагменте не уходит дальше
		h.Set("X-Content-Type-Options", "nosniff")
		// Модель телефона для окна («Samsung SM-S918B»): Chrome шлет ее этому
		// адресу дальше в запросах к ящику; Safari не шлет — там «iPhone».
		h.Set("Accept-CH", "Sec-CH-UA-Model")
		h.Set("Cache-Control", "no-cache") // HTTP-кэш перепроверяет файлы по сети
		h.Set(shellVersionHeader, version)
		if r.URL.Path == "/m/" {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			http.ServeContent(w, r, "index.html", time.Time{}, strings.NewReader(index))
			return
		}
		if r.URL.Path == "/m/sw.js" {
			h.Set("Content-Type", "text/javascript; charset=utf-8")
			http.ServeContent(w, r, "sw.js", time.Time{}, strings.NewReader(worker))
			return
		}
		if strings.HasSuffix(r.URL.Path, ".webmanifest") {
			h.Set("Content-Type", "application/manifest+json")
		}
		files.ServeHTTP(w, r)
	})
}

// versionedWorker changes the worker when any embedded asset changes.
func versionedWorker(files fs.FS) (string, string, error) {
	digest := sha256.New()
	err := fs.WalkDir(files, ".", func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil || entry.IsDir() {
			return walkErr
		}
		asset, err := fs.ReadFile(files, path)
		if err != nil {
			return err
		}
		_, _ = fmt.Fprintf(digest, "%s\x00%d\x00", path, len(asset))
		_, _ = digest.Write(asset)
		return nil
	})
	if err != nil {
		return "", "", err
	}
	worker, err := fs.ReadFile(files, "sw.js")
	if err != nil {
		return "", "", err
	}
	version := hex.EncodeToString(digest.Sum(nil))
	return version, strings.Replace(string(worker), "__DVK_SHELL_VERSION__", version, 1), nil
}

// ShellPaths lists public URLs for the embedded files. FileServer redirects
// index.html to its directory, so probe the actual entry point first.
func ShellPaths() []string {
	paths := []string{"/m/"}
	err := fs.WalkDir(static, "static", func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() && name != "static/index.html" {
			paths = append(paths, "/m/"+strings.TrimPrefix(name, "static/"))
		}
		return nil
	})
	if err != nil {
		panic(err)
	}
	return paths
}
