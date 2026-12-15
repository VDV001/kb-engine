package main

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
)

const pending = ".dvk-update-pending"

func bundle() []string { return append(slices.Clone(files), "DVK-Uninstall.exe") }

type revision struct{ Old, New string }
type transaction struct {
	dir, root string
	entries   map[string]revision
}

// Missing files have a distinct identity, including on a first install.
func digest(path string) (string, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil || !info.Mode().IsRegular() {
		return "", errors.New("ожидался обычный файл")
	}
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", h.Sum(nil)), nil
}

func writeNew(path string, data []byte) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0700)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	return errors.Join(err, f.Close())
}

// Publish a complete journal in one rename, before moving any live file.
// Only fixed bundle names are ever used to construct paths.
func prepare(dir string, read func(string) ([]byte, error)) (*transaction, error) {
	root, err := os.MkdirTemp(dir, ".dvk-stage-")
	if err != nil {
		return nil, err
	}
	published := false
	defer func() {
		if !published {
			_ = os.RemoveAll(root)
		} // only this invocation's unpublished staging directory
	}()
	tx := &transaction{dir, root, make(map[string]revision)}
	for _, sub := range []string{"old", "new"} {
		if err := os.Mkdir(filepath.Join(root, sub), 0700); err != nil {
			return nil, err
		}
	}
	if err := tx.stage(read); err != nil {
		return nil, err
	}
	data, err := json.Marshal(tx.entries)
	if err != nil {
		return nil, err
	}
	if err := writeNew(filepath.Join(root, "manifest.json"), data); err != nil {
		return nil, err
	}
	tx.root = filepath.Join(dir, pending)
	if err := move(root, tx.root); err != nil {
		return nil, err
	}
	published = true
	return tx, nil
}

func (tx *transaction) save(name string) error {
	path := filepath.Join(tx.dir, name)
	old, err := digest(path)
	if err != nil || old != tx.entries[name].Old {
		return fmt.Errorf("изменён %s", name)
	}
	if old == "" {
		return nil
	}
	return move(path, filepath.Join(tx.root, "old", name))
}

// Take kb.exe offline first and publish it last, including on rollback.
func (tx *transaction) replace() error {
	names := bundle()
	for _, name := range names {
		if sum, err := digest(filepath.Join(tx.dir, name)); err != nil || sum != tx.entries[name].Old {
			return fmt.Errorf("изменён %s", name)
		}
		if sum, err := digest(filepath.Join(tx.root, "new", name)); err != nil || sum != tx.entries[name].New {
			return fmt.Errorf("повреждён %s", name)
		}
	}
	for _, name := range names {
		if err := tx.save(name); err != nil {
			return err
		}
	}
	for _, name := range slices.Backward(names) {
		path := filepath.Join(tx.root, "new", name)
		if err := move(path, filepath.Join(tx.dir, name)); err != nil {
			return err
		}
	}
	return nil
}

func (tx *transaction) finish(kind string) error {
	// ponytail: keep each archive for manual recovery. A future retention
	// policy must verify ownership and hashes before pruning any files.
	return move(tx.root, filepath.Join(filepath.Dir(tx.dir), ".dvk-"+kind+"-"+rand.Text()))
}

func (tx *transaction) apply(launch func() error) error {
	err := tx.replace()
	if err != nil {
		err = errors.New("замена файлов не удалась. Закройте DVK Desktop через трей и повторите установку")
	} else {
		err = launch()
		if err == nil {
			if tx.finish("backup") != nil {
				return errors.New("окно готово, но обновление не зафиксировано. Закройте окно и повторите установку")
			}
			return nil
		}
	}
	if recoverUpdate(tx.dir) != nil {
		return fmt.Errorf("%w. Восстановление не завершено. Закройте DVK Desktop и повторите запуск установщика", err)
	}
	return fmt.Errorf("%w. Файлы возвращены в исходное состояние", err)
}

func recoverUpdate(dir string) error {
	root := filepath.Join(dir, pending)
	if _, err := os.Lstat(root); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	for _, sub := range []string{"", "new", "old"} {
		info, err := os.Lstat(filepath.Join(root, sub))
		if err != nil || !info.IsDir() {
			return errors.New("повреждён каталог восстановления")
		}
	}
	tx := transaction{dir: dir, root: root}
	data, err := os.ReadFile(filepath.Join(root, "manifest.json"))
	if err != nil || json.Unmarshal(data, &tx.entries) != nil {
		return errors.New("повреждён журнал обновления")
	}
	return tx.rollback()
}

func (tx *transaction) rollback() error {
	names := bundle()
	// Do not take a runnable launcher offline until the entire recovery set
	// has been checked. The move operations still recheck each file.
	for _, name := range names {
		if err := tx.checkRecovery(name); err != nil {
			return err
		}
	}
	// A published file has left staging and either has a backup or was
	// absent originally. Neither a lost staged file nor a second interruption
	// during rollback should prevent restoration of an intact backup.
	for _, name := range names {
		if err := tx.withdraw(name); err != nil {
			return err
		}
	}
	for _, name := range slices.Backward(names) {
		if err := tx.restore(name); err != nil {
			return err
		}
	}
	return tx.finish("rollback")
}

func (tx *transaction) stage(read func(string) ([]byte, error)) error {
	for _, name := range bundle() {
		data, err := read(name)
		if err != nil || len(data) == 0 {
			return fmt.Errorf("подготовка %s", name)
		}
		path := filepath.Join(tx.root, "new", name)
		if err := writeNew(path, data); err != nil {
			return err
		}
		old, err := digest(filepath.Join(tx.dir, name))
		if err != nil {
			return err
		}
		tx.entries[name] = revision{old, fmt.Sprintf("%x", sha256.Sum256(data))}
	}
	return nil
}

func (tx *transaction) checkRecovery(name string) error {
	rev := tx.entries[name]
	if len(rev.New) != 64 {
		return errors.New("неверный журнал обновления")
	}
	live, err := digest(filepath.Join(tx.dir, name))
	if err != nil {
		return err
	}
	backup, err := digest(filepath.Join(tx.root, "old", name))
	if err != nil {
		return err
	}
	if backup == "" && live == rev.Old {
		return nil
	}
	if backup != rev.Old {
		return fmt.Errorf("повреждён резерв %s", name)
	}
	if live == "" {
		return nil
	}
	if live != rev.New {
		return fmt.Errorf("неизвестная версия %s", name)
	}
	if _, err := os.Lstat(filepath.Join(tx.root, "new", name)); !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("занято место для возврата %s", name)
	}
	return nil
}

func (tx *transaction) withdraw(name string) error {

	rev := tx.entries[name]
	if len(rev.New) != 64 {
		return errors.New("неверный журнал обновления")
	}
	live := filepath.Join(tx.dir, name)
	stage := filepath.Join(tx.root, "new", name)
	sum, err := digest(live)
	if err != nil {
		return err
	}
	if sum == "" {
		return nil
	}
	if rev.Old != "" {
		if _, err := os.Lstat(filepath.Join(tx.root, "old", name)); errors.Is(err, os.ErrNotExist) {
			return nil
		} else if err != nil {
			return err
		}
	}
	if sum != rev.New {
		return fmt.Errorf("неизвестная версия %s", name)
	}
	if err := move(live, stage); err != nil {
		return err
	}
	return nil
}
func (tx *transaction) restore(name string) error {

	live := filepath.Join(tx.dir, name)
	old := filepath.Join(tx.root, "old", name)
	sum, err := digest(live)
	if err != nil {
		return err
	}
	backup, err := digest(old)
	if err != nil {
		return err
	}
	want := tx.entries[name].Old
	if backup == "" && sum == want {
		return nil
	}
	if sum != "" || backup == "" || backup != want {
		return fmt.Errorf("конфликт восстановления %s", name)
	}
	if err := move(old, live); err != nil {
		return err
	}
	return nil
}
