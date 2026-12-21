package config

import "os"

// RemovedGifSeedDirKey is the retired folder of loose .gif/.mp4 files the
// server used to import into the GIF catalog at start. The catalog now comes
// from versioned GIF packs (TELESRV_GIF_PACKS_DIR); nothing reads this key, a
// server whose .env still has it starts normally and logs one warning.
const RemovedGifSeedDirKey = "TELESRV_GIF_SEED_DIR"

// removedGifSeedDirWarning is the warning line for RemovedGifSeedDirKey when
// it is still set in the process environment or the config file, "" if not.
func removedGifSeedDirWarning(file envSource) string {
	_, inEnv := os.LookupEnv(RemovedGifSeedDirKey)
	_, inFile := file[RemovedGifSeedDirKey]
	if !inEnv && !inFile {
		return ""
	}
	return RemovedGifSeedDirKey + ": ignored, the GIF catalog now comes from GIF packs in " +
		"TELESRV_GIF_PACKS_DIR (see docs/gif-packs.md); remove this line from .env"
}
