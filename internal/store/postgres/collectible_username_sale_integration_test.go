package postgres

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"telesrv/internal/domain"
)

// A user buying their own editable username converts it: the editable slot and
// the users.username scalar are released and the asset takes the name in the
// same transaction. Without the flag, or for somebody else's name, the mint is
// still refused.
func TestCollectibleUsernameMintConvertsOwnEditableUsername(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	seed := time.Now().UnixNano() % 1_000_000
	name := fmt.Sprintf("Conv%d", seed)
	owner := collectibleTestUser(t, pool, 3_700_000_000+seed, name)
	other := collectibleTestUser(t, pool, 3_710_000_000+seed, "")
	setEditableUsername(t, pool, owner, name)
	cleanupCollectible(t, pool, lowerASCII(name))
	registry := NewCollectibleUsernameStore(pool)

	if _, _, err := registry.MintCollectibleUsername(ctx, mintRequest(name, owner, "")); !errors.Is(err, domain.ErrUsernameOccupied) {
		t.Fatalf("mint without conversion: err=%v, want occupied", err)
	}
	foreign := mintRequest(name, other, "")
	foreign.ConvertOwnerUsername = true
	if _, _, err := registry.MintCollectibleUsername(ctx, foreign); !errors.Is(err, domain.ErrUsernameOccupied) {
		t.Fatalf("conversion by another user: err=%v, want occupied", err)
	}

	req := mintRequest(name, owner, fmt.Sprintf("conv-%d", seed))
	req.ConvertOwnerUsername = true
	asset, created, err := registry.MintCollectibleUsername(ctx, req)
	if err != nil || !created || !asset.Owned() || asset.Owner != owner {
		t.Fatalf("conversion mint = %+v created=%v err=%v", asset, created, err)
	}
	rows := registryRows(t, pool, owner)
	if len(rows) != 1 || !rows[0].Collectible() || rows[0].Editable || rows[0].Username != name || !rows[0].Active {
		t.Fatalf("registry after conversion = %+v", rows)
	}
	var scalar string
	if err := pool.QueryRow(ctx, `SELECT username FROM users WHERE id = $1`, owner.ID).Scan(&scalar); err != nil {
		t.Fatal(err)
	}
	if scalar != "" {
		t.Fatalf("users.username = %q after conversion, want empty", scalar)
	}
	// Replaying the command is a no-op.
	if again, created, err := registry.MintCollectibleUsername(ctx, req); err != nil || created || again.ID != asset.ID {
		t.Fatalf("replay = %+v created=%v err=%v", again, created, err)
	}
	// The editable slot is free for a new name afterwards.
	setEditableUsername(t, pool, owner, fmt.Sprintf("after%d", seed))
	if rows := registryRows(t, pool, owner); len(rows) != 2 {
		t.Fatalf("registry after new editable = %+v", rows)
	}
}

// RequireVault lets exactly one buyer move a vault asset out; the second gets
// ErrUsernameOccupied instead of taking it from the first.
func TestCollectibleUsernameTransferRequireVault(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	seed := time.Now().UnixNano() % 1_000_000
	name := fmt.Sprintf("vault%d", seed)
	first := collectibleTestUser(t, pool, 3_720_000_000+seed, "")
	second := collectibleTestUser(t, pool, 3_730_000_000+seed, "")
	cleanupCollectible(t, pool, lowerASCII(name))
	registry := NewCollectibleUsernameStore(pool)
	if _, _, err := registry.MintCollectibleUsername(ctx, mintRequest(name, domain.Peer{}, "")); err != nil {
		t.Fatal(err)
	}
	take := func(to domain.Peer, key string) error {
		_, _, err := registry.TransferCollectibleUsername(ctx, domain.TransferCollectibleUsernameRequest{
			Username: name, To: to, CommandKey: key, RequireVault: true,
		})
		return err
	}
	if err := take(first, fmt.Sprintf("rv1-%d", seed)); err != nil {
		t.Fatalf("first buyer: %v", err)
	}
	if err := take(second, fmt.Sprintf("rv2-%d", seed)); !errors.Is(err, domain.ErrUsernameOccupied) {
		t.Fatalf("second buyer: err=%v, want occupied", err)
	}
	// The first command replays cleanly even though the asset is no longer in
	// the vault.
	if err := take(first, fmt.Sprintf("rv1-%d", seed)); err != nil {
		t.Fatalf("replay first buyer: %v", err)
	}
	asset, err := registry.CollectibleUsername(ctx, name)
	if err != nil || asset.Owner != first {
		t.Fatalf("asset = %+v err=%v, want owned by first", asset, err)
	}
}
