package main

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

const pending = ".dvk-update-pending"
const backupPrefix = ".dvk-backup-"
const rollbackPrefix = ".dvk-rollback-"

func bundle() []string { return append(slices.Clone(files), "DVK-Uninstall.exe") }

// Put both launchers first so neither can run while the helpers are swapped.
func updateNames() []string { return append([]string{legacyLauncher}, bundle()...) }

func (tx *transaction) recoveryNames() ([]string, error) {
	names := updateNames()
	_, renamed := tx.entries[launcher]
	if !renamed {
		// Old journals replaced kb.exe and had no DVK Desktop.exe entry.
		names = slices.Delete(names, 1, 2)
	}
	if len(tx.entries) != len(names) {
		return nil, errors.New("неверный комплект в журнале обновления")
	}
	for _, name := range names {
		rev, ok := tx.entries[name]
		if !ok || !validRecordedRevision(rev, renamed && name == legacyLauncher, tx.entries[launcher].New) {
			return nil, errors.New("неверный журнал обновления")
		}
	}
	return names, nil
}

func validRecordedRevision(rev revision, legacy bool, currentDigest string) bool {
	if rev.Old != "" && !validDigest(rev.Old) {
		return false
	}
	if legacy {
		return rev.New == "" || (rev.Old != "" && rev.New == currentDigest)
	}
	return validDigest(rev.New)
}

func validDigest(sum string) bool {
	var bytes [sha256.Size]byte
	if len(sum) != hex.EncodedLen(len(bytes)) {
		return false
	}
	_, err := hex.Decode(bytes[:], []byte(sum))
	return err == nil
}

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

func (tx *transaction) replace() error {
	names := updateNames()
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
		if tx.entries[name].New == "" {
			continue
		}
		path := filepath.Join(tx.root, "new", name)
		if err := move(path, filepath.Join(tx.dir, name)); err != nil {
			return err
		}
	}
	return nil
}

func (tx *transaction) finish(prefix string) error {
	// ponytail: keep each archive for manual recovery. A future retention
	// policy must verify ownership and hashes before pruning any files.
	return move(tx.root, filepath.Join(filepath.Dir(tx.dir), prefix+rand.Text()))
}

func (tx *transaction) apply(launch func() error) error {
	err := tx.replace()
	if err != nil {
		err = errors.New("замена файлов не удалась. Закройте DVK Desktop через трей и повторите установку")
	} else {
		err = launch()
		if err == nil {
			if tx.finish(backupPrefix) != nil {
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
	names, err := tx.recoveryNames()
	if err != nil {
		return err
	}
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
	return tx.finish(rollbackPrefix)
}

func (tx *transaction) snapshot() error {
	for _, name := range updateNames() {
		sum, err := digest(filepath.Join(tx.dir, name))
		if err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		tx.entries[name] = revision{Old: sum}
	}
	return tx.checkInstalledPackage()
}

func (tx *transaction) stage(read func(string) ([]byte, error)) error {
	if err := tx.snapshot(); err != nil {
		return err
	}
	for _, name := range bundle() {
		data, err := read(name)
		if err != nil || len(data) == 0 {
			return fmt.Errorf("подготовка %s", name)
		}
		path := filepath.Join(tx.root, "new", name)
		if err := writeNew(path, data); err != nil {
			return err
		}
		tx.entries[name] = revision{Old: tx.entries[name].Old, New: fmt.Sprintf("%x", sha256.Sum256(data))}
	}
	legacy := tx.entries[legacyLauncher]
	if legacy.Old != "" {
		staged := filepath.Join(tx.root, "new")
		if err := copyFile(filepath.Join(staged, launcher), filepath.Join(staged, legacyLauncher)); err != nil {
			return err
		}
		legacy.New = tx.entries[launcher].New
		tx.entries[legacyLauncher] = legacy
	}
	return nil
}

func (tx *transaction) checkInstalledPackage() error {
	if tx.entries[legacyLauncher].Old != "" && tx.entries[launcher].Old == "" {
		// ponytail: shipped installers supplied no persistent hash receipt.
		// Require the complete legacy footprint. Proving the original bytes
		// would require trusted manifests for the previously shipped payloads.
		for _, name := range bundle()[1:] {
			if tx.entries[name].Old == "" {
				return errors.New("не удалось подтвердить прежний комплект DVK Desktop")
			}
		}
		return nil
	}
	names := updateNames()
	if !slices.ContainsFunc(names, func(name string) bool { return tx.entries[name].Old != "" }) {
		return nil
	}
	return tx.matchInstalledReceipt(names)
}

// Old shortcuts can start the new version until Windows registrations have
// been updated. Only remove the compatibility copy created by this install.
func (tx *transaction) finishLauncherMigration() error {
	want := tx.entries[legacyLauncher].New
	if want == "" {
		return nil
	}
	path := filepath.Join(tx.dir, legacyLauncher)
	got, err := digest(path)
	if err != nil || (got != "" && got != want) {
		return errors.New("старый путь запуска изменился во время установки")
	}
	if got != "" {
		return os.Remove(path)
	}
	return nil
}

func (tx *transaction) matchInstalledReceipt(names []string) error {
	// Committing a new-name install already archives its manifest. Match
	// every occupied bundle path against one committed revision.
	parent := filepath.Dir(tx.dir)
	archives, err := os.ReadDir(parent)
	if err != nil {
		return err
	}
	for _, archive := range archives {
		if !archive.IsDir() || !strings.HasPrefix(archive.Name(), backupPrefix) {
			continue
		}
		receipt := transaction{}
		data, err := os.ReadFile(filepath.Join(parent, archive.Name(), "manifest.json"))
		if err != nil || json.Unmarshal(data, &receipt.entries) != nil || receipt.entries[launcher].New == "" {
			continue
		}
		if _, err := receipt.recoveryNames(); err != nil {
			continue
		}
		if !slices.ContainsFunc(names, func(name string) bool {
			old := tx.entries[name].Old
			return old != "" && old != receipt.entries[name].New
		}) {
			return nil
		}
	}
	return errors.New("занятые файлы не совпадают с ранее установленным комплектом DVK Desktop")
}

func (tx *transaction) checkRecovery(name string) error {
	rev := tx.entries[name]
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
