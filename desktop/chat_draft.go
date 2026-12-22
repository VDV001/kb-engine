package main

import (
	"bytes"
	"encoding/json/v2"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

// Черновик чата (#540): набранный, но не отправленный вопрос лежит рядом с
// историей (<id>.draft, права 0600) и переживает перезапуск окна.

// maxDraft caps a draft in bytes: поле ввода не должно раздувать папку чатов.
const maxDraft = 64 << 10

// newChatDraft is the file name of the draft of a chat that does not exist yet.
const newChatDraft = "new"

// draftPath is the draft file of chat id ("" — еще не созданный чат); id
// приходит со страницы — только свой вид.
func (d *chatDesk) draftPath(id string) (string, error) {
	if id == "" {
		id = newChatDraft
	} else if !chatIDRe.MatchString(id) {
		return "", fmt.Errorf("нет такого чата: %q", id)
	}
	return filepath.Join(d.dir, id+".draft"), nil
}

// An invalid UTF-8 prefix cannot be mistaken for an old plain-text question,
// even if someone pasted an entire JSON document into the chat.
const composerHeader = "\xffDVK1\n"
const maxComposerBytes = 4 * maxDraft

type draftAttachment struct {
	Ref     string `json:"ref"`
	Title   string `json:"title"`
	Via     string `json:"via"`
	Missing bool   `json:"missing,omitzero"`
}

type chatComposerDraft struct {
	Text     string            `json:"text"`
	Attached []draftAttachment `json:"attached"`
}

func (draft chatComposerDraft) check() error {
	if len(draft.Text) > maxDraft || !utf8.ValidString(draft.Text) {
		return fmt.Errorf("черновик больше %d КБ или повреждён", maxDraft>>10)
	}
	if len(draft.Attached) > maxAttached {
		return fmt.Errorf("можно приложить до %d документов", maxAttached)
	}
	for _, item := range draft.Attached {
		path, file := strings.CutPrefix(item.Ref, "file:")
		if strings.TrimSpace(item.Ref) == "" || len(item.Ref) > maxDraft || (file && !filepath.IsAbs(path)) {
			return errors.New("некорректное вложение черновика")
		}
	}
	return nil
}

func (d *chatDesk) composerDraft(id string) (chatComposerDraft, error) {
	var draft chatComposerDraft
	p, err := d.draftPath(id)
	if err != nil {
		return draft, err
	}
	raw, err := os.ReadFile(p)
	if errors.Is(err, os.ErrNotExist) {
		return draft, nil
	}
	if err != nil {
		return draft, err
	}
	if body, ok := bytes.CutPrefix(raw, []byte(composerHeader)); ok {
		if len(raw) > maxComposerBytes || json.Unmarshal(body, &draft) != nil {
			return chatComposerDraft{}, errors.New("не удалось прочитать черновик")
		}
	} else {
		draft.Text = string(raw)
	}
	if err := draft.check(); err != nil {
		return chatComposerDraft{}, err
	}
	// Don't fetch links or extract document text when reopening a conversation.
	for i, item := range draft.Attached {
		draft.Attached[i].Missing = false
		if path, ok := strings.CutPrefix(item.Ref, "file:"); ok {
			info, err := os.Stat(path)
			draft.Attached[i].Missing = err != nil || !info.Mode().IsRegular() || info.Size() > maxDiskFile
		}
	}
	return draft, nil
}

func (d *chatDesk) Draft(id string) (string, error) {
	draft, err := d.composerDraft(id)
	return draft.Text, err
}

func (d *chatDesk) SaveDraft(id, text string) error {
	return d.saveComposerDraft(id, chatComposerDraft{Text: text})
}

func (d *chatDesk) saveComposerDraft(id string, draft chatComposerDraft) error {
	p, err := d.draftPath(id)
	if err != nil {
		return err
	}
	if err := draft.check(); err != nil {
		return err
	}
	text := draft.Text
	if len(draft.Attached) > 0 {
		for i := range draft.Attached {
			draft.Attached[i].Missing = false
		}
		body, err := json.Marshal(draft)
		if err != nil || len(body)+len(composerHeader) > maxComposerBytes {
			return errors.New("не удалось сохранить вложения черновика")
		}
		text = composerHeader + string(body)
	} else if strings.TrimSpace(text) == "" {
		return d.DropDraft(id)
	}
	if err := os.MkdirAll(d.dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(d.dir, "draft.*.tmp") // 0600
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }() // после rename — уже нет
	if _, err := tmp.WriteString(text); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), p)
}

// DropDraft removes the draft of chat id; нет черновика — не ошибка.
func (d *chatDesk) DropDraft(id string) error {
	p, err := d.draftPath(id)
	if err != nil {
		return err
	}
	if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}
