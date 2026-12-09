// Package blobfs keeps blob.Store objects as files under one root: ключ
// `users/u1/kb/catalog.json` — файл `<root>/users/u1/kb/catalog.json`. Так
// сервер работает на Маке и в тестах тем же кодом, что и с бакетом.
package blobfs

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"

	"github.com/daniil/kb-engine/internal/adapter/blob"
	"github.com/daniil/kb-engine/internal/adapter/filelock"
)

// LockName is the store's lock file inside the root; ключом он быть не может.
const LockName = ".blobfs.lock"

// Store is a blob.Store on the local disk.
type Store struct {
	root string
}

var _ blob.Store = (*Store)(nil)

// New opens (and creates, mode 0700) the store rooted at root.
func New(root string) (*Store, error) {
	if root == "" {
		return nil, errors.New("blobfs: empty root")
	}
	abs, err := filepath.Abs(root)
	if err != nil {
		return nil, fmt.Errorf("blobfs: %w", err)
	}
	if err := os.MkdirAll(abs, 0o700); err != nil {
		return nil, fmt.Errorf("blobfs: %w", err)
	}
	return &Store{root: abs}, nil
}

// Get reads the object at key.
func (s *Store) Get(_ context.Context, key string) (blob.Object, error) {
	path, err := localPath(key)
	if err != nil {
		return blob.Object{}, err
	}
	root, err := os.OpenRoot(s.root)
	if errors.Is(err, fs.ErrNotExist) {
		return blob.Object{}, fmt.Errorf("%w: %s", blob.ErrNotFound, key)
	}
	if err != nil {
		return blob.Object{}, err
	}
	defer func() { _ = root.Close() }()
	data, err := readLimited(root, path)
	if errors.Is(err, fs.ErrNotExist) {
		return blob.Object{}, fmt.Errorf("%w: %s", blob.ErrNotFound, key)
	}
	if err != nil {
		return blob.Object{}, err
	}
	return blob.Object{Data: data, ETag: etagOf(data)}, nil
}

// Put writes data at key if the stored version is still ifMatch (or, with an
// empty ifMatch, if the key does not exist yet).
//
// ponytail: один замок на все хранилище, а не на ключ, и версия считается
// перечитыванием и SHA-256 текущего файла. Потолок — записи разных ключей ждут
// друг друга, а запись 23 МБ индекса держит замок на чтение и хэш 23 МБ; на
// двух пользователях это доли секунды. Путь апгрейда — замок на ключ и ETag в
// файле рядом с данными. В облаке этого кода нет: там blobs3.
//
// ponytail: на APFS ключи, различающиеся только регистром или нормализацией
// Unicode (й в NFC и NFD), — один файл, а в бакете два объекта. Потолок —
// такие ключи здесь конфликтуют или делят данные; ключи базы приходят из имен
// файлов той же APFS и уже уникальны в ней. Путь апгрейда — приводить ключ к
// NFC (golang.org/x/text) и отказывать в ключах, равных без учета регистра.
func (s *Store) Put(ctx context.Context, key string, data []byte, ifMatch string) (string, error) {
	path, err := localPath(key)
	if err != nil {
		return "", err
	}
	if len(data) > blob.MaxObjectSize {
		return "", fmt.Errorf("%w: %d bytes", blob.ErrTooLarge, len(data))
	}
	root, err := os.OpenRoot(s.root)
	if err != nil {
		return "", err
	}
	defer func() { _ = root.Close() }()
	etag := etagOf(data)
	// Замок внутри корня: хранилищу нужен только свой каталог (смонтированный
	// том, родитель только для чтения). Его имя отказано как ключ.
	err = filelock.WithRootContext(ctx, root, strings.TrimSuffix(LockName, filelock.Suffix), func() error {
		if err := collides(root, path); err != nil {
			return fmt.Errorf("%w: %s: %w", blob.ErrInvalidKey, key, err)
		}
		cur, err := readLimited(root, path)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			if ifMatch != "" {
				return fmt.Errorf("%w: %s is gone", blob.ErrConflict, key)
			}
		case err != nil:
			return err
		case ifMatch == "":
			return fmt.Errorf("%w: %s already exists", blob.ErrConflict, key)
		case etagOf(cur) != ifMatch:
			return fmt.Errorf("%w: %s", blob.ErrConflict, key)
		}
		return writeAtomic(root, path, data)
	})
	if err != nil {
		return "", err
	}
	return etag, nil
}

// WithFileLock coordinates an update of an existing regular object with
// path-based writers that use filelock.With on that file. The callback may
// use the store's ordinary conditional writes; the lock order is file, store.
func (s *Store) WithFileLock(ctx context.Context, key string, fn func() error) error {
	path, err := localPath(key)
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(s.root)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	if err := collides(root, path); err != nil {
		return fmt.Errorf("%w: %s: %w", blob.ErrInvalidKey, key, err)
	}
	if err := checkObjectLock(root, path); err != nil {
		return err
	}
	return filelock.WithRootContext(ctx, root, path, func() error {
		info, err := root.Lstat(path)
		if err != nil {
			return err
		}
		// Do not take a lock beside a symlink while CLI locks its target.
		if !info.Mode().IsRegular() {
			return fmt.Errorf("%w: %s is not a regular file", blob.ErrInvalidKey, key)
		}
		if err := checkObjectLock(root, path); err != nil {
			return err
		}
		return fn()
	})
}

func checkObjectLock(root *os.Root, path string) error {
	name := path + filelock.Suffix
	objectLock, err := root.Lstat(name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !objectLock.Mode().IsRegular() {
		return fmt.Errorf("%w: %s is not a regular lock file", blob.ErrInvalidKey, name)
	}
	storeLock, err := root.Lstat(LockName)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !storeLock.Mode().IsRegular() {
		return fmt.Errorf("%w: %s is not a regular lock file", blob.ErrInvalidKey, LockName)
	}
	if os.SameFile(objectLock, storeLock) {
		return fmt.Errorf("%w: %s aliases the store lock", blob.ErrInvalidKey, name)
	}
	return nil
}

// localPath validates a store key and converts it to an OS-relative path.
func localPath(key string) (string, error) {
	if err := blob.ValidKey(key); err != nil {
		return "", err
	}
	if key == LockName {
		return "", fmt.Errorf("%w: %q is the store's lock", blob.ErrInvalidKey, key)
	}
	path, err := filepath.Localize(key)
	if err != nil {
		return "", fmt.Errorf("%w: %q: %w", blob.ErrInvalidKey, key, err)
	}
	return path, nil
}

// errCollides: в бакете «a» и «a/b» — независимые ключи, а на диске один из
// них был бы каталогом другого.
var errCollides = errors.New("на диске ключ пересекается с каталогом или файлом другого ключа")

// collides reports whether path is a directory or sits under a regular file.
func collides(root *os.Root, path string) error {
	if info, err := root.Lstat(path); err == nil && info.IsDir() {
		return errCollides
	}
	for dir := filepath.Dir(path); dir != "."; dir = filepath.Dir(dir) {
		info, err := root.Lstat(dir)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		if !info.IsDir() {
			return errCollides
		}
	}
	return nil
}

func etagOf(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// readLimited reads a file of at most blob.MaxObjectSize bytes. Каталог на
// месте ключа и путь под обычным файлом — «объекта нет», как в бакете.
func readLimited(root *os.Root, path string) ([]byte, error) {
	f, err := root.Open(path)
	if errors.Is(err, syscall.ENOTDIR) {
		return nil, fmt.Errorf("%w: %w", fs.ErrNotExist, err)
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	if info, err := f.Stat(); err != nil {
		return nil, err
	} else if info.IsDir() {
		return nil, fmt.Errorf("%w: %s is a directory", fs.ErrNotExist, path)
	}
	data, err := io.ReadAll(io.LimitReader(f, blob.MaxObjectSize+1))
	if err != nil {
		return nil, err
	}
	if len(data) > blob.MaxObjectSize {
		return nil, fmt.Errorf("%w: %s", blob.ErrTooLarge, path)
	}
	return data, nil
}

// writeAtomic replaces path with data through a temp file in the same
// directory: читатель видит либо старую версию, либо новую, но не половину.
func writeAtomic(root *os.Root, path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := root.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	dirRoot, err := root.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer func() { _ = dirRoot.Close() }()
	tmpName := ".blob-" + rand.Text() + ".tmp"
	tmp, err := dirRoot.OpenFile(tmpName, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer func() { _ = dirRoot.Remove(tmpName) }()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	// Sync до rename: иначе после сбоя питания на месте файла мог бы
	// оказаться пустой, а старой версии уже нет.
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := dirRoot.Rename(tmpName, filepath.Base(path)); err != nil {
		return err
	}
	// ponytail: Windows FlushFileBuffers requires write access, which the
	// directory handle from Root.Open does not have. The file is synced above;
	// persisting the rename across power loss needs a Windows-specific solution
	// that also preserves handle-relative path confinement.
	if runtime.GOOS == "windows" {
		return nil
	}
	// Sync каталога: без него после сбоя питания rename мог не дойти до
	// диска, и подтвержденная запись вернулась бы к старой версии.
	d, err := dirRoot.Open(".")
	if err != nil {
		return err
	}
	defer func() { _ = d.Close() }()
	return d.Sync()
}

// GetIfChanged reads the object unless its version is still etag. На диске
// файл читается в любом случае — экономится только разбор у вызывающего.
func (s *Store) GetIfChanged(ctx context.Context, key, etag string) (blob.Object, error) {
	o, err := s.Get(ctx, key)
	if err != nil {
		return blob.Object{}, err
	}
	if etag != "" && o.ETag == etag {
		return blob.Object{}, fmt.Errorf("%w: %s", blob.ErrNotModified, key)
	}
	return o, nil
}

// Delete removes key; ключа нет — не ошибка.
func (s *Store) Delete(_ context.Context, key string) error {
	path, err := localPath(key)
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(s.root)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	if err := root.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// Purge removes every file under prefix (blob.Purger): «users/a/» — дерево,
// «auth/seen/a.» — файлы, имя которых начинается с «a.». Опустевшие каталоги
// уходят вместе с файлами. Версий на диске нет, поэтому уходит все.
func (s *Store) Purge(ctx context.Context, prefix string) (int, error) {
	if err := blob.ValidPurgePrefix(prefix); err != nil {
		return 0, err
	}
	root, err := os.OpenRoot(s.root)
	if err != nil {
		return 0, err
	}
	defer func() { _ = root.Close() }()
	body, tree := strings.CutSuffix(prefix, "/")
	target := filepath.FromSlash(body)
	removed := 0
	err = filelock.WithRootContext(ctx, root, strings.TrimSuffix(LockName, filelock.Suffix), func() error {
		if tree {
			// Файл с таким именем не под префиксом «users/a/»: только каталог.
			fi, err := root.Lstat(target)
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			if err != nil {
				return err
			}
			if !fi.IsDir() {
				return nil
			}
			n, err := removeCounting(root, target)
			removed = n
			pruneEmpty(root, filepath.Dir(target))
			return err
		}
		dir, base := filepath.Split(target)
		entries, err := fs.ReadDir(root.FS(), filepath.ToSlash(filepath.Clean(dir)))
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		for _, e := range entries {
			if !strings.HasPrefix(e.Name(), base) {
				continue
			}
			n, err := removeCounting(root, filepath.Join(dir, e.Name()))
			removed += n
			if err != nil {
				return err
			}
		}
		pruneEmpty(root, filepath.Clean(dir))
		return nil
	})
	return removed, err
}

// removeCounting removes a file or a directory with its content and returns
// how many files went.
func removeCounting(root *os.Root, path string) (int, error) {
	info, err := root.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	if !info.IsDir() {
		if err := root.Remove(path); err != nil {
			return 0, err
		}
		return 1, nil
	}
	n := 0
	_ = fs.WalkDir(root.FS(), filepath.ToSlash(path), func(_ string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			n++
		}
		return nil
	})
	return n, root.RemoveAll(path)
}

// pruneEmpty removes dir and its parents while they are empty, never the root.
func pruneEmpty(root *os.Root, dir string) {
	for dir != "." {
		if root.Remove(dir) != nil { // не пуст — стоп
			return
		}
		dir = filepath.Dir(dir)
	}
}
