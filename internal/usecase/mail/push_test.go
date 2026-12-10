package mail_test

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/daniil/kb-engine/internal/domain"
	"github.com/daniil/kb-engine/internal/usecase/mail"
)

type fakeSubs struct {
	mu   sync.Mutex
	subs map[string]domain.PushSubscription // device → подписка, один человек

	dropCtxErr []error // ctx.Err() при каждом DropPush
}

func (f *fakeSubs) SetPush(_ context.Context, _ domain.UserID, device string, sub domain.PushSubscription) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.subs[device] = sub
	return nil
}

func (f *fakeSubs) ClearPush(_ context.Context, _ domain.UserID, device string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.subs, device)
	return nil
}

func (f *fakeSubs) DropPush(ctx context.Context, endpoint string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.dropCtxErr = append(f.dropCtxErr, ctx.Err())
	for d, s := range f.subs {
		if s.Endpoint() == endpoint {
			delete(f.subs, d)
		}
	}
	return nil
}

func (f *fakeSubs) Pushes(context.Context, domain.UserID) ([]mail.PhonePush, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []mail.PhonePush
	for d, s := range f.subs {
		out = append(out, mail.PhonePush{Device: d, Sub: s})
	}
	return out, nil
}

type fakePusher struct {
	mu       sync.Mutex
	sent     []string // адреса
	payloads [][]byte
	fail     map[string]error
}

func (f *fakePusher) Send(_ context.Context, sub domain.PushSubscription, payload []byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sent = append(f.sent, sub.Endpoint())
	f.payloads = append(f.payloads, payload)
	return f.fail[sub.Endpoint()]
}

var (
	pushKey  = append([]byte{4}, bytes.Repeat([]byte{1}, 64)...)
	pushAuth = bytes.Repeat([]byte{2}, 16)
)

func sub(t *testing.T, endpoint string) domain.PushSubscription {
	t.Helper()
	s, err := domain.NewPushSubscription(endpoint, pushKey, pushAuth)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

var who = func() domain.UserID {
	id, err := domain.NewUserID("daniil")
	if err != nil {
		panic(err)
	}
	return id
}()

func TestSubscribePush(t *testing.T) {
	subs := &fakeSubs{subs: map[string]domain.PushSubscription{}}
	svc := mail.Service{Subs: subs, Push: &fakePusher{}}
	ctx := context.Background()
	if err := svc.SubscribePush(ctx, who, domain.MailDesk, "p-1", "https://fcm.googleapis.com/fcm/send/a", pushKey, pushAuth); !errors.Is(err, domain.ErrMailPhoneOnly) {
		t.Fatalf("компьютер подписал телефон: %v", err)
	}
	if err := svc.SubscribePush(ctx, who, domain.MailPhone, "p-1", "https://evil.example/a", pushKey, pushAuth); !errors.Is(err, domain.ErrBadPushSubscription) {
		t.Fatalf("чужой адрес: %v", err)
	}
	if err := svc.SubscribePush(ctx, who, domain.MailPhone, "p-1", "https://fcm.googleapis.com/fcm/send/a", pushKey, pushAuth); err != nil {
		t.Fatal(err)
	}
	if s, ok := subs.subs["p-1"]; !ok || s.Endpoint() != "https://fcm.googleapis.com/fcm/send/a" {
		t.Fatalf("подписка %v", subs.subs)
	}
	if err := svc.UnsubscribePush(ctx, who, domain.MailDesk, "p-1"); !errors.Is(err, domain.ErrMailPhoneOnly) {
		t.Fatalf("компьютер отписал телефон: %v", err)
	}
	if err := svc.UnsubscribePush(ctx, who, domain.MailPhone, "p-1"); err != nil || len(subs.subs) != 0 {
		t.Fatalf("отписка: %v, %v", err, subs.subs)
	}
}

func TestTestPush(t *testing.T) {
	const iphone, android = "https://web.push.apple.com/test", "https://fcm.googleapis.com/fcm/send/test"
	subs := &fakeSubs{subs: map[string]domain.PushSubscription{"iphone": sub(t, iphone), "android": sub(t, android)}}
	push := &fakePusher{}
	svc := mail.Service{Subs: subs, Push: push}
	ctx := t.Context()
	if _, err := svc.TestPush(ctx, who, domain.MailDesk, "iphone"); !errors.Is(err, domain.ErrMailPhoneOnly) {
		t.Fatalf("desk can trigger a test push: %v", err)
	}
	if sent, err := svc.TestPush(ctx, who, domain.MailPhone, "missing"); err != nil || sent {
		t.Fatalf("unknown phone: sent=%v, err=%v", sent, err)
	}
	if sent, err := svc.TestPush(ctx, who, domain.MailPhone, "iphone"); err != nil || !sent {
		t.Fatalf("registered phone: sent=%v, err=%v", sent, err)
	}
	if !slices.Equal(push.sent, []string{iphone}) || string(push.payloads[0]) != `{"kind":"test"}` {
		t.Fatalf("wrong recipient or payload: %v, %q", push.sent, push.payloads)
	}
	push.fail = map[string]error{iphone: domain.ErrPushGone}
	if sent, err := svc.TestPush(ctx, who, domain.MailPhone, "iphone"); err != nil || sent {
		t.Fatalf("expired subscription: sent=%v, err=%v", sent, err)
	}
	if _, remains := subs.subs["iphone"]; remains || len(subs.subs) != 1 {
		t.Fatal("expired subscription was not removed independently")
	}
}

func TestNotify(t *testing.T) {
	const a, b, c = "https://fcm.googleapis.com/fcm/send/a", "https://web.push.apple.com/b", "https://updates.push.services.mozilla.com/wpush/v2/c"
	subs := &fakeSubs{subs: map[string]domain.PushSubscription{"p-a": sub(t, a), "p-b": sub(t, b), "p-c": sub(t, c)}}
	push := &fakePusher{fail: map[string]error{
		b: domain.ErrPushGone,
		c: errors.New("timeout"),
	}}
	svc := mail.Service{Subs: subs, Push: push, Logf: func(string, ...any) {}}
	if _, err := svc.Notify(context.Background(), who, domain.MailPhone); !errors.Is(err, domain.ErrMailDeskOnly) {
		t.Fatalf("телефон разослал уведомления: %v", err)
	}
	n, err := svc.Notify(context.Background(), who, domain.MailDesk)
	if err != nil || n != 1 {
		t.Fatalf("Notify = %d, %v; доставлено должно быть 1 из 3", n, err)
	}
	slices.Sort(push.sent)
	want := []string{a, b, c}
	slices.Sort(want)
	if !slices.Equal(push.sent, want) {
		t.Fatalf("разослано %v", push.sent)
	}
	for _, p := range push.payloads {
		if string(p) != mail.NotifyAnswer {
			t.Fatalf("в уведомлении %q, а должен быть только вид события", p)
		}
	}
	if _, ok := subs.subs["p-b"]; ok {
		t.Error("забытая сервисом подписка осталась")
	}
	if _, ok := subs.subs["p-c"]; !ok {
		t.Error("подписку удалили за временную ошибку")
	}
}

func (f *fakePusher) PublicKey(context.Context) (string, error) { return "BKEY", nil }

func TestPushKey(t *testing.T) {
	if k, err := (mail.Service{Push: &fakePusher{}}).PushKey(context.Background()); k != "BKEY" || err != nil {
		t.Fatalf("PushKey = %q, %v", k, err)
	}
	if _, err := (mail.Service{}).PushKey(context.Background()); !errors.Is(err, domain.ErrPushOff) {
		t.Fatalf("без push: %v", err)
	}
	svc := mail.Service{Subs: &fakeSubs{subs: map[string]domain.PushSubscription{}}}
	if _, err := svc.Notify(context.Background(), who, domain.MailDesk); !errors.Is(err, domain.ErrPushOff) {
		t.Fatalf("Notify без push: %v", err)
	}
	if err := svc.SubscribePush(context.Background(), who, domain.MailPhone, "p-1", "https://fcm.googleapis.com/fcm/send/a", pushKey, pushAuth); !errors.Is(err, domain.ErrPushOff) {
		t.Fatalf("SubscribePush без push: %v", err)
	}
}

// Рассылка укладывается в срок, даже если вызывающий его не задал: в
// Serverless Container запрос окна не должен висеть на медленном сервисе push.
func TestNotify_Deadline(t *testing.T) {
	subs := &fakeSubs{subs: map[string]domain.PushSubscription{"p-a": sub(t, "https://fcm.googleapis.com/fcm/send/a")}}
	var left time.Duration
	push := deadlinePusher{fakePusher: &fakePusher{}, left: &left}
	if _, err := (mail.Service{Subs: subs, Push: push}).Notify(context.Background(), who, domain.MailDesk); err != nil {
		t.Fatal(err)
	}
	if left <= 0 || left > mail.NotifyTimeout {
		t.Fatalf("срок рассылки %v, want (0, %v]", left, mail.NotifyTimeout)
	}
}

type deadlinePusher struct {
	*fakePusher
	left *time.Duration
}

func (d deadlinePusher) Send(ctx context.Context, sub domain.PushSubscription, payload []byte) error {
	if dl, ok := ctx.Deadline(); ok {
		*d.left = time.Until(dl)
	}
	return d.fakePusher.Send(ctx, sub, payload)
}

func TestNotify_NoPhones(t *testing.T) {
	svc := mail.Service{Subs: &fakeSubs{subs: map[string]domain.PushSubscription{}}, Push: &fakePusher{}}
	if n, err := svc.Notify(context.Background(), who, domain.MailDesk); n != 0 || err != nil {
		t.Fatalf("Notify = %d, %v", n, err)
	}
}

// Подписку, которую сервис забыл, стирают по адресу и уже не тем сроком, что
// истек на медленном соседе (ревью #643).
func TestNotify_GoneIsDroppedByEndpointWithLiveContext(t *testing.T) {
	const slow, gone = "https://fcm.googleapis.com/fcm/send/slow", "https://web.push.apple.com/gone"
	subs := &fakeSubs{subs: map[string]domain.PushSubscription{"p-slow": sub(t, slow), "p-gone": sub(t, gone)}}
	push := slowPusher{slow: slow, gone: gone}
	if _, err := (mail.Service{Subs: subs, Push: push, Logf: func(string, ...any) {}}).Notify(context.Background(), who, domain.MailDesk); err != nil {
		t.Fatal(err)
	}
	if _, ok := subs.subs["p-gone"]; ok {
		t.Fatal("gone subscription kept")
	}
	if len(subs.dropCtxErr) != 1 || subs.dropCtxErr[0] != nil {
		t.Fatalf("drop ran with ctx err %v", subs.dropCtxErr)
	}
}

// slowPusher holds slow until the notify deadline and answers gone at once.
type slowPusher struct{ slow, gone string }

func (p slowPusher) Send(ctx context.Context, s domain.PushSubscription, _ []byte) error {
	if s.Endpoint() == p.gone {
		return domain.ErrPushGone
	}
	<-ctx.Done()
	return ctx.Err()
}

func (slowPusher) PublicKey(context.Context) (string, error) { return "K", nil }
