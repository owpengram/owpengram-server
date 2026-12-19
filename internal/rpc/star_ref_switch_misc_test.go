package rpc

import (
	"testing"

	"github.com/owpengram/owpengram-td/clock"
	"go.uber.org/zap/zaptest"

	"telesrv/internal/store"
)

// starRefSwitchBase is embedded under its own name: the interface has a
// method called StarRefPrograms.
type starRefSwitchBase = store.StarRefPrograms

type starRefSwitchStore struct{ starRefSwitchBase }

type starRefSwitchBots struct {
	BotsService
	refs store.StarRefPrograms
}

func (b starRefSwitchBots) StarRefPrograms() store.StarRefPrograms { return b.refs }

// wave4-misc: TELESRV_STARREF_ENABLED=false hides the program store from the
// user-facing affiliate paths only.
func TestStarRefOfferedFollowsSwitch(t *testing.T) {
	bots := starRefSwitchBots{refs: starRefSwitchStore{}}
	on := New(Config{}, Deps{Bots: bots}, zaptest.NewLogger(t), clock.System)
	off := New(Config{StarRefDisabled: true}, Deps{Bots: bots}, zaptest.NewLogger(t), clock.System)
	if on.starRefOffered() == nil || on.starRefPrograms() == nil {
		t.Fatal("programs on: store hidden")
	}
	if off.starRefOffered() != nil {
		t.Fatal("programs off: store offered")
	}
	if off.starRefPrograms() == nil {
		t.Fatal("programs off: releases and history lost the store")
	}
}
