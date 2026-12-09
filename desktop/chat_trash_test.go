package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/daniil/kb-engine/internal/adapter/desktopconfig"
	"github.com/daniil/kb-engine/internal/usecase/chat"
)

// gateModel holds a turn until released: удаление приходит посреди хода.
type gateModel struct{ entered, release chan struct{} }

func (m gateModel) Complete(ctx context.Context, _ []chat.ModelMessage, _ []chat.Tool) (chat.ModelReply, error) {
	close(m.entered)
	select {
	case <-m.release:
	case <-ctx.Done():
		return chat.ModelReply{}, ctx.Err()
	}
	return chat.ModelReply{Content: "ответ"}, nil
}

// Удаление с телефона посреди хода в окне (ревью #662): ход не возвращает
// удаленный чат своим сохранением.
func TestChat_DeleteDuringTurnStaysDeleted(t *testing.T) {
	d, _, _, _ := newTestChatDesk(t)
	_ = d.SetSettings(desktopconfig.Chat{URL: "http://127.0.0.1:11434/v1", Model: "x"}, "")
	c, err := d.Ask(askReq{Question: "q"})
	if err != nil {
		t.Fatal(err)
	}
	g := gateModel{entered: make(chan struct{}), release: make(chan struct{})}
	d.model = func(desktopconfig.Chat, string) chat.Model { return g }
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	asked := make(chan error, 1)
	go func() { _, err := d.ask(ctx, askReq{ID: c.ID, Question: "еще"}, askOut{}); asked <- err }()
	select {
	case <-g.entered:
	case <-ctx.Done():
		t.Fatal("ход не начался")
	}
	deleted := make(chan error, 1)
	go func() { deleted <- d.Delete(c.ID) }()
	time.Sleep(50 * time.Millisecond) // удаление успевает прийти, пока ход идет
	close(g.release)
	for _, ch := range []chan error{asked, deleted} {
		select {
		case <-ch:
		case <-ctx.Done():
			t.Fatal("ход или удаление повисли")
		}
	}
	if list, _ := d.List(); len(list) != 0 {
		t.Fatalf("удаленный чат воскрес после хода: %+v", list)
	}
}

// Удаленный чат — в корзине неделю: вернуть можно, потом он забывается.
func TestChat_TrashRestoresAndForgets(t *testing.T) {
	d, _, _, _ := newTestChatDesk(t)
	_ = d.SetSettings(desktopconfig.Chat{URL: "http://127.0.0.1:11434/v1", Model: "x"}, "")
	c, err := d.Ask(askReq{Question: "сроки поставки"})
	if err != nil {
		t.Fatal(err)
	}
	if err := d.Delete(c.ID); err != nil {
		t.Fatal(err)
	}
	trash, err := d.Trash()
	if err != nil || len(trash) != 1 || trash[0].ID != c.ID || trash[0].Title != "сроки поставки" {
		t.Fatalf("корзина = %+v, %v", trash, err)
	}
	if err := d.Restore(c.ID); err != nil {
		t.Fatal(err)
	}
	if list, _ := d.List(); len(list) != 1 || len(list) == 1 && list[0].ID != c.ID {
		t.Fatalf("после «Вернуть» список = %+v", list)
	}
	if trash, _ := d.Trash(); len(trash) != 0 {
		t.Fatalf("вернутый чат остался в корзине: %+v", trash)
	}
	if err := d.Restore(c.ID); err == nil {
		t.Fatal("вернули чат, которого в корзине нет")
	}
	if err := d.Restore("../../etc"); err == nil {
		t.Fatal("путь вместо id принят")
	}

	if err := d.Delete(c.ID); err != nil {
		t.Fatal(err)
	}
	start := d.now()
	d.now = func() time.Time { return start.Add(trashKeep + time.Hour) }
	if trash, _ := d.Trash(); len(trash) != 0 {
		t.Fatalf("через неделю корзина = %+v", trash)
	}
	if err := d.Restore(c.ID); err == nil {
		t.Fatal("чат старше недели вернулся")
	}
}

// Название без невидимых знаков (ревью безопасности #662): разворот текста и
// нулевая ширина подделывают вид названия в списке.
func TestTitle_DropsInvisibleFormatChars(t *testing.T) {
	if got := title("Пос\u202eтав\u200bки\u2066"); got != "Поставки" {
		t.Fatalf("title = %q", got)
	}
}

// Удаление и корзина не ждут хода в другом чате (ревью #665): ход держит
// замок до трех минут, а удаляют другой чат.
func TestChat_DeleteDoesNotWaitForAnotherTurn(t *testing.T) {
	d, _, _, _ := newTestChatDesk(t)
	_ = d.SetSettings(desktopconfig.Chat{URL: "http://127.0.0.1:11434/v1", Model: "x"}, "")
	a, err := d.Ask(askReq{Question: "a"})
	if err != nil {
		t.Fatal(err)
	}
	b, err := d.Ask(askReq{Question: "b"})
	if err != nil {
		t.Fatal(err)
	}
	g := gateModel{entered: make(chan struct{}), release: make(chan struct{})}
	d.model = func(desktopconfig.Chat, string) chat.Model { return g }
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	turn := make(chan struct{})
	go func() { _, _ = d.ask(ctx, askReq{ID: a.ID, Question: "еще"}, askOut{}); close(turn) }()
	defer func() { close(g.release); <-turn }() // ход дописывает чат до уборки TempDir
	<-g.entered
	done := make(chan struct{})
	go func() { _ = d.Delete(b.ID); _, _ = d.Trash(); close(done) }()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("удаление другого чата ждет конца хода")
	}
}

// Корзина называет чат по имени файла, по которому его вернут, а не по полю
// внутри файла (ревью #665).
func TestChat_TrashIDFromFileName(t *testing.T) {
	d, _, _, _ := newTestChatDesk(t)
	if err := os.MkdirAll(d.trashDir(), 0o700); err != nil {
		t.Fatal(err)
	}
	f := filepath.Join(d.trashDir(), "aaaaaaaaaaaaaaaa.json")
	if err := os.WriteFile(f, []byte(`{"id":"bbbbbbbbbbbbbbbb","title":"x"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	now := d.now()
	_ = os.Chtimes(f, now, now)
	if trash, _ := d.Trash(); len(trash) != 1 || trash[0].ID != "aaaaaaaaaaaaaaaa" {
		t.Fatalf("корзина = %+v", trash)
	}
}

// Просроченное стирается и без вкладки корзины: список чатов чистит ее
// (ревью #665: обещание «неделю» не держалось без показа корзины).
func TestChat_ListPurgesExpiredTrash(t *testing.T) {
	d, _, _, _ := newTestChatDesk(t)
	_ = d.SetSettings(desktopconfig.Chat{URL: "http://127.0.0.1:11434/v1", Model: "x"}, "")
	c, err := d.Ask(askReq{Question: "q"})
	if err != nil {
		t.Fatal(err)
	}
	if err := d.Delete(c.ID); err != nil {
		t.Fatal(err)
	}
	start := d.now()
	d.now = func() time.Time { return start.Add(trashKeep + time.Hour) }
	_, _ = d.List()
	if _, err := os.Stat(filepath.Join(d.trashDir(), c.ID+".json")); err == nil {
		t.Fatal("просроченный чат лежит в корзине")
	}
}

func TestChat_ExpiredTrashRemovalCanRetry(t *testing.T) {
	d, _, _, _ := newTestChatDesk(t)
	_ = d.SetSettings(desktopconfig.Chat{URL: "http://127.0.0.1:11434/v1", Model: "x"}, "")
	chat, err := d.Ask(askReq{Question: "свежий чат"})
	if err != nil {
		t.Fatal(err)
	}
	if err := d.Delete(chat.ID); err != nil {
		t.Fatal(err)
	}

	const expiredID = "aaaaaaaaaaaaaaaa"
	path := filepath.Join(d.trashDir(), expiredID+".json")
	expiredAt := d.now().Add(-trashKeep - time.Hour)
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	// A nonempty directory at the record path makes removal fail on all supported OSes.
	if err := os.WriteFile(filepath.Join(path, "synthetic"), []byte("private fixture"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, expiredAt, expiredAt); err != nil {
		t.Fatal(err)
	}
	restoreErr := d.Restore(expiredID)
	if restoreErr == nil || !strings.Contains(restoreErr.Error(), "не удалось удалить") || strings.Contains(restoreErr.Error(), "private fixture") {
		t.Fatalf("restore expired record = %v", restoreErr)
	}
	trash, err := d.Trash()
	if err != nil || len(trash) != 2 || trash[0].ID != chat.ID || trash[1].ID != expiredID || !trash[1].CleanupFailed || trash[1].Title != "" {
		t.Fatalf("trash after failed cleanup = %+v, %v", trash, err)
	}
	if err := os.Rename(path, filepath.Join(t.TempDir(), "blocked")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("private fixture"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, expiredAt, expiredAt); err != nil {
		t.Fatal(err)
	}
	trash, err = d.Trash()
	if err != nil || len(trash) != 1 || trash[0].ID != chat.ID {
		t.Fatalf("trash after retry = %+v, %v", trash, err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("expired record still on disk: %v", err)
	}
}
