package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/daniil/kb-engine/internal/adapter/desktopconfig"
)

const draftChatID = "0123456789abcdef"

func askedChat(t *testing.T, d *chatDesk) string {
	t.Helper()
	if err := d.SetSettings(desktopconfig.Chat{URL: "http://127.0.0.1:11434/v1", Model: "qwen3"}, ""); err != nil {
		t.Fatal(err)
	}
	c, err := d.Ask(askReq{Question: "вопрос"})
	if err != nil {
		t.Fatal(err)
	}
	return c.ID
}

// Черновик переживает перезапуск: новое хранилище над той же папкой отдает
// его, а файл лежит рядом с историей и открыт только владельцу.
func TestChatDraft_SurvivesRestart(t *testing.T) {
	d, _, _, _ := newTestChatDesk(t)
	if err := d.SaveDraft(draftChatID, "недописанный вопрос"); err != nil {
		t.Fatal(err)
	}
	again := newChatDesk(d.settings, d.dir)
	got, err := again.Draft(draftChatID)
	if err != nil || got != "недописанный вопрос" {
		t.Fatalf("Draft = %q, %v", got, err)
	}
	files, _ := filepath.Glob(filepath.Join(d.dir, "*"+draftChatID+"*"))
	if len(files) != 1 {
		t.Fatalf("файлов черновика %d: %v", len(files), files)
	}
	if st, err := os.Stat(files[0]); err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("права черновика: %v, %v", st, err)
	}
}

// Чат, которого еще нет (новый), тоже хранит черновик; чужие черновики не смешиваются.
func TestChatDraft_NewChatAndOthersAreSeparate(t *testing.T) {
	d, _, _, _ := newTestChatDesk(t)
	if err := d.SaveDraft("", "для нового"); err != nil {
		t.Fatal(err)
	}
	if err := d.SaveDraft(draftChatID, "для чата"); err != nil {
		t.Fatal(err)
	}
	if got, _ := d.Draft(""); got != "для нового" {
		t.Errorf("новый чат: %q", got)
	}
	if got, _ := d.Draft(draftChatID); got != "для чата" {
		t.Errorf("чат: %q", got)
	}
	if got, err := d.Draft("fedcba9876543210"); err != nil || got != "" {
		t.Errorf("нет черновика: %q, %v", got, err)
	}
}

// Пустой текст снимает черновик, файл не остается.
func TestChatDraft_EmptyClears(t *testing.T) {
	d, _, _, _ := newTestChatDesk(t)
	_ = d.SaveDraft(draftChatID, "текст")
	if err := d.SaveDraft(draftChatID, "  \n"); err != nil {
		t.Fatal(err)
	}
	if got, _ := d.Draft(draftChatID); got != "" {
		t.Fatalf("черновик жив: %q", got)
	}
	if files, _ := filepath.Glob(filepath.Join(d.dir, "*"+draftChatID+"*")); len(files) != 0 {
		t.Fatalf("файл остался: %v", files)
	}
}

// Отправка вопроса снимает черновик и чата, и «нового» (из него чат родился);
// удаление чата уносит его черновик.
func TestChatDraft_AskAndDeleteClearIt(t *testing.T) {
	d, _, _, _ := newTestChatDesk(t)
	_ = d.SaveDraft("", "первый вопрос")
	id := askedChat(t, d)
	if got, _ := d.Draft(""); got != "" {
		t.Errorf("черновик нового чата пережил отправку: %q", got)
	}
	_ = d.SaveDraft(id, "второй")
	if _, err := d.Ask(askReq{ID: id, Question: "второй"}); err != nil {
		t.Fatal(err)
	}
	if got, _ := d.Draft(id); got != "" {
		t.Errorf("черновик пережил отправку: %q", got)
	}
	_ = d.SaveDraft(id, "третий")
	if err := d.Delete(id); err != nil {
		t.Fatal(err)
	}
	if got, _ := d.Draft(id); got != "" {
		t.Errorf("черновик пережил удаление чата: %q", got)
	}
}

// Граница доверия: id приходит со страницы, размер ограничен.
func TestChatDraft_Refusals(t *testing.T) {
	d, _, _, _ := newTestChatDesk(t)
	for _, id := range []string{"../etc/passwd", "short", "0123456789ABCDEF", "0123456789abcdef/x"} {
		if err := d.SaveDraft(id, "x"); err == nil {
			t.Errorf("SaveDraft(%q) принят", id)
		}
		if _, err := d.Draft(id); err == nil {
			t.Errorf("Draft(%q) принят", id)
		}
	}
	if err := d.SaveDraft(draftChatID, strings.Repeat("я", maxDraft)); err == nil {
		t.Error("черновик больше предела принят")
	}
}

func TestChatDraftReplyPreservesNewQuestion(t *testing.T) {
	d, _, _, _ := newTestChatDesk(t)
	id := askedChat(t, d)
	if err := d.SaveDraft("", "другой вопрос"); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Ask(askReq{ID: id, Question: "ответ"}); err != nil {
		t.Fatal(err)
	}
	if got, err := d.Draft(""); err != nil || got != "другой вопрос" {
		t.Fatalf("lost unrelated new draft: %q, %v", got, err)
	}
}

func TestChatDraftAttachmentsSurviveRestart(t *testing.T) {
	d, _, _, _ := newTestChatDesk(t)
	file := filepath.Join(t.TempDir(), "source.txt")
	if err := os.WriteFile(file, []byte("private body"), 0600); err != nil {
		t.Fatal(err)
	}
	draft := chatComposerDraft{Text: "вопрос", Attached: []draftAttachment{
		{Ref: "file:" + file, Title: "source.txt", Via: "с диска"},
		{Ref: "url:https://example.test/doc", Title: "example.test", Via: "ссылка"},
	}}
	if err := d.saveComposerDraft("", draft); err != nil {
		t.Fatal(err)
	}
	again := newChatDesk(d.settings, d.dir)
	got, err := again.composerDraft("")
	if err != nil || got.Text != draft.Text || len(got.Attached) != 2 || got.Attached[0].Missing || got.Attached[1].Ref != draft.Attached[1].Ref {
		t.Fatalf("restore failed: %v", err)
	}
	p, _ := d.draftPath("")
	raw, err := os.ReadFile(p)
	if err != nil || strings.Contains(string(raw), "private body") {
		t.Fatal("unexpected file content")
	}
	if err := os.Rename(file, file+".moved"); err != nil {
		t.Fatal(err)
	}
	got, err = again.composerDraft("")
	if err != nil || !got.Attached[0].Missing || got.Attached[1].Missing {
		t.Fatal("unavailable attachment not marked")
	}
	if err := d.saveComposerDraft(draftChatID, chatComposerDraft{Attached: draft.Attached}); err != nil {
		t.Fatal(err)
	}
	if got, err := again.composerDraft(draftChatID); err != nil || len(got.Attached) != 2 {
		t.Fatal("attachment-only draft missing")
	}
	if err := d.saveComposerDraft("", chatComposerDraft{}); err != nil {
		t.Fatal(err)
	}
	if got, err := again.composerDraft(""); err != nil || len(got.Attached) != 0 {
		t.Fatal("cleared draft restored")
	}
}

func TestChatDraftLegacyAndBounds(t *testing.T) {
	d, _, _, _ := newTestChatDesk(t)
	const plain = `{"text":"legacy","attached":[{"ref":"file:/ignored"}]}`
	if err := d.SaveDraft("", plain); err != nil {
		t.Fatal(err)
	}
	got, err := d.composerDraft("")
	if err != nil || got.Text != plain || len(got.Attached) != 0 {
		t.Fatal("legacy text misinterpreted")
	}
	for _, bad := range []chatComposerDraft{
		{Attached: make([]draftAttachment, maxAttached+1)},
		{Attached: []draftAttachment{{Ref: " "}}},
		{Attached: []draftAttachment{{Ref: "file:relative"}}},
		{Attached: []draftAttachment{{Ref: "file:" + strings.Repeat("x", maxDraft+1)}}},
	} {
		if d.saveComposerDraft("", bad) == nil {
			t.Fatal("invalid attachments saved")
		}
	}
	if text, err := d.Draft(""); err != nil || text != plain {
		t.Fatal("draft lost after invalid update")
	}
}

func TestChatDraftRecoveredQuestionKeepsExistingDraft(t *testing.T) {
	d, _, _, _ := newTestChatDesk(t)
	_ = askedChat(t, d)
	if err := d.SaveDraft("", "самостоятельный черновик"); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Ask(askReq{Question: "восстановленный вопрос", Recovered: true}); err != nil {
		t.Fatal(err)
	}
	if s, err := d.Draft(""); err != nil || s != "самостоятельный черновик" {
		t.Fatal("original draft overwritten")
	}
}

func TestChatDraftLegacyProfileOnDisk(t *testing.T) {
	d, _, _, _ := newTestChatDesk(t)
	if err := os.MkdirAll(d.dir, 0700); err != nil {
		t.Fatal(err)
	}
	// Write the old layout directly so new writer and reader cannot drift together.
	const plain = "{\"text\":\"текст\",\"attached\":[{\"ref\":\"file:/ignored\"}]}"
	const question = "  Вопрос\r\nстрока 2  "
	for name, text := range map[string]string{"new.draft": plain, draftChatID + ".draft": question} {
		if err := os.WriteFile(filepath.Join(d.dir, name), []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for range 2 {
		again := newChatDesk(d.settings, d.dir)
		for id, want := range map[string]string{"": plain, draftChatID: question} {
			got, err := again.composerDraft(id)
			if err != nil || got.Text != want || len(got.Attached) != 0 {
				t.Fatalf("legacy %q: %#v, %v", id, got, err)
			}
		}
		if err := again.SaveDraft(draftChatID, question); err != nil {
			t.Fatal(err)
		}
	}
	raw, err := os.ReadFile(filepath.Join(d.dir, "new.draft"))
	if err != nil || string(raw) != plain {
		t.Fatalf("unrelated draft changed: %q, %v", raw, err)
	}
}
