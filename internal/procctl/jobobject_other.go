//go:build !windows

package procctl

// bindChildrenToCtl: nothing to do outside Windows. owpengram-ctl stops the
// server, the admin panel and PostgreSQL on SIGINT, SIGTERM and SIGHUP; after
// a SIGKILL the next start (or `owpengram-ctl stop`) stops what was left.
func bindChildrenToCtl() error { return nil }
