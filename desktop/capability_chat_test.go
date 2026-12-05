package main

import (
	"context"
	"testing"

	"github.com/daniil/kb-engine/internal/adapter/desktopconfig"
	"github.com/daniil/kb-engine/internal/adapter/google"
	"github.com/daniil/kb-engine/internal/domain"
	"github.com/daniil/kb-engine/internal/usecase/chat"
)

func TestDriveCapabilityRevokesImplicitChatSearchAndPreviouslyFoundDocument(t *testing.T) {
	desk, _, _, _ := newTestChatDesk(t)
	settings := desk.settings
	if err := settings.updateConfig(func(cfg *desktopconfig.Config) {
		cfg.Connections = []desktopconfig.Connection{{ID: "account", Kind: desktopconfig.ConnGoogle, Enabled: true}}
		cfg.Sources = append(cfg.WithSources().Sources,
			desktopconfig.Source{ID: "docs", Kind: desktopconfig.KindGDrive, URL: driveLink, Conn: "account", Enabled: true})
	}); err != nil {
		t.Fatal(err)
	}
	searches := 0
	settings.drive = func(context.Context, string, string, string) ([]google.File, error) {
		searches++
		return nil, nil
	}
	reads := 0
	desk.driveRead = func(context.Context, string, string) (chat.Doc, error) {
		reads++
		return chat.Doc{}, nil
	}
	desk.useSources(nil)
	const ref = "url:https://docs.google.com/document/d/d1/edit"
	desk.remember([]chat.Doc{{Ref: ref, SourceID: "docs"}})
	if _, err := desk.read(t.Context(), ref); err != nil {
		t.Fatalf("legacy chat policy changed: %v", err)
	}
	if err := (&App{settings: settings}).SetCapabilityAccess(domain.SearchGoogleDriveID, "account", false); err != nil {
		t.Fatal(err)
	}
	_ = settings.searchSources(t.Context(), "test", true)
	if searches != 0 {
		t.Fatal("revoked automated search reached Google")
	}
	_ = settings.SearchSources(t.Context(), "test")
	if searches != 1 {
		t.Fatal("user's own search was blocked")
	}
	if _, err := desk.read(t.Context(), ref); err == nil || reads != 1 {
		t.Fatalf("stale result bypassed revoke: reads=%d, err=%v", reads, err)
	}
}
