package main

import (
	"context"
	"errors"
	"fmt"

	"go.uber.org/zap"
)

// errStoppedDuringStartup ends run() when the server was asked to stop
// (SIGINT/SIGTERM) while it was still starting -- e.g. a restart from the
// admin panel in the middle of a long media seed. It is a clean exit, not a
// failure.
var errStoppedDuringStartup = errors.New("stopped during startup")

// decorativeSeedFailed handles a failed startup seed of decorative content:
// sticker and emoji sets, GIF packs, wallpapers, picker icons, the Premium
// promo videos, service-account avatars. Without it a client misses a
// picture, not a feature, so the failure is logged as a WARN and startup
// goes on (issue #10: a broken media seed used to end startup, and the
// supervisor restarted the server into the same failure forever).
//
// The one exception is a stop in progress: when ctx is done the seed failed
// because the server is shutting down, so startup ends too, cleanly.
func decorativeSeedFailed(ctx context.Context, logger *zap.Logger, what string, err error, fields ...zap.Field) error {
	if ctx.Err() != nil {
		return fmt.Errorf("%s: %w", what, errStoppedDuringStartup)
	}
	logger.Warn(what+" failed; the server starts without it", append(fields, zap.Error(err))...)
	return nil
}
