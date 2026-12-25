package stickerpack

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"telesrv/internal/domain"
)

// TestBundledSystemPackVerifies checks the system pack the server ships
// (data/system-pack): every file against its checksum, type and size limit,
// and the system sets the clients rely on.
func TestBundledSystemPackVerifies(t *testing.T) {
	dir := filepath.Join("..", "..", "..", "data", "system-pack")
	if _, err := os.Stat(filepath.Join(dir, ManifestFile)); err != nil {
		t.Fatalf("bundled system pack missing: %v", err)
	}
	p, err := OpenPack(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if err := Verify(context.Background(), p); err != nil {
		t.Fatal(err)
	}
	m := p.Manifest
	if m.Kind != KindSystem || m.PackID != domain.SystemStickerPackID {
		t.Fatalf("pack = %s (%s), want the %s system pack", m.PackID, m.Kind, domain.SystemStickerPackID)
	}
	keys := map[string]bool{}
	for _, s := range m.Sets {
		keys[s.SystemKey] = true
	}
	for _, k := range []string{
		"animated_emoji", "animated_emoji_animations", "emoji_generic_animations",
		"premium_gifts", "emoji_default_statuses", "emoji_default_topic_icons",
		"dice:🎲", "dice:🎯", "dice:🏀", "dice:⚽", "dice:🎳", "dice:🎰",
	} {
		if !keys[k] {
			t.Errorf("system set %q missing", k)
		}
	}
	if len(m.Reactions) == 0 || len(m.Effects) == 0 {
		t.Fatalf("reactions = %d, effects = %d", len(m.Reactions), len(m.Effects))
	}
}
