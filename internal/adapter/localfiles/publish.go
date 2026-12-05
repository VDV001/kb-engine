package localfiles

import (
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// PublishNew publishes a complete file under a single name in an opened root.
// Link assigns the final name atomically and refuses any existing destination,
// including a dangling symbolic link.
func PublishNew(root *os.Root, name string, mode fs.FileMode, write func(io.Writer) error) error {
	if !portableName(name) {
		return fmt.Errorf("%w: недопустимое имя файла", fs.ErrInvalid)
	}
	return publishNew(root, name, mode, write)
}

func portableName(name string) bool {
	if !portableSpelling(name) {
		return false
	}
	base, _, _ := strings.Cut(name, ".")
	base = strings.ToUpper(strings.TrimRight(base, " "))
	switch base {
	case "CON", "PRN", "AUX", "NUL", "CONIN$", "CONOUT$":
		return false
	}
	for _, prefix := range []string{"COM", "LPT"} {
		if digit, ok := strings.CutPrefix(base, prefix); ok && digit != "" &&
			strings.Contains("123456789¹²³", digit) && utf8.RuneCountInString(digit) == 1 {
			return false
		}
	}
	return true
}

func portableSpelling(name string) bool {
	return name != "" && len(name) <= 240 && utf8.ValidString(name) &&
		!strings.HasPrefix(name, ".") && strings.TrimFunc(name, unicode.IsSpace) == name &&
		!strings.HasSuffix(name, ".") && !strings.ContainsAny(name, `<>:"/\|?*`) &&
		!strings.ContainsFunc(name, unicode.IsControl)
}

// PublishIndexed creates a new indexable file directly under a configured root.
// It uses the already-open root and refuses an unavailable or replaced folder.
func (s *Source) PublishIndexed(rootPath, name, text string) (string, error) {
	i := slices.Index(s.roots, rootPath)
	if i < 0 {
		return "", fmt.Errorf("%w: папка больше не подключена к поиску", ErrNotAllowed)
	}
	if !s.indexable(name) {
		return "", fmt.Errorf("%w: имя заметки исключено из поиска", fs.ErrInvalid)
	}
	if int64(len(text)) > maxBytes(name) {
		return "", fmt.Errorf("%w: заметка слишком велика для поиска", fs.ErrInvalid)
	}
	root := s.dirs[i]
	info, err := os.Stat(rootPath)
	if err != nil {
		return "", err
	}
	opened, err := root.Stat(".")
	if err != nil {
		return "", err
	}
	if !os.SameFile(info, opened) {
		return "", fmt.Errorf("%w: папка изменилась, переподключите ее в настройках", ErrNotAllowed)
	}
	if err := PublishNew(root, name, 0o600, func(w io.Writer) error {
		_, err := io.WriteString(w, text)
		return err
	}); err != nil {
		return "", err
	}
	return filepath.Join(rootPath, name), nil
}
