// Command owpengram-ctl is the whole owpengram server as one foreground
// program: it runs the admin panel and owpengram-server, starts the embedded
// PostgreSQL when that is what was chosen, and keeps them running until it is
// stopped (Ctrl+C, closing its window, or `owpengram-ctl stop`). Everything
// else -- where PostgreSQL and media live, the server's name, mail, operators
// -- is set in the admin panel; see internal/procctl for how the pieces fit.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"telesrv/internal/procctl"
)

func main() {
	root := flag.String("root", ".", "project root (the folder containing bin/, .env and data/)")
	flag.Usage = usage
	flag.Parse()

	args := flag.Args()
	command := "run"
	if len(args) > 0 {
		command = args[0]
	}

	absRoot, err := filepath.Abs(*root)
	if err != nil {
		fmt.Fprintln(os.Stderr, "owpengram-ctl:", err)
		os.Exit(1)
	}
	// Paths given on the command line (backup --out, verify/restore BUNDLE)
	// are relative to where the operator typed them, not to the root.
	startDir, _ = os.Getwd()
	// Relative paths in .env (data/..., logs/...) are meant against the root,
	// for this process and for the ones it starts.
	if err := os.Chdir(absRoot); err != nil {
		fmt.Fprintln(os.Stderr, "owpengram-ctl:", err)
		os.Exit(1)
	}
	m := procctl.NewManager(absRoot)

	ctx, stop := signal.NotifyContext(context.Background(), stopSignals()...)
	defer stop()

	switch command {
	case "run", "start":
		err = cmdRun(ctx, m)
	case "stop":
		err = cmdStop(m)
	case "restart":
		err = cmdRestart(m)
	case "status":
		err = cmdStatus(m)
	case "logs":
		err = cmdLogs(m)
	case "update":
		err = cmdUpdate(ctx, m)
	case "backup":
		err = cmdBackup(ctx, m, args[1:])
	case "verify":
		err = cmdVerify(args[1:])
	case "restore":
		err = cmdRestore(ctx, m, args[1:])
	default:
		fmt.Fprintf(os.Stderr, "owpengram-ctl: unknown command %q\n\n", command)
		usage()
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "owpengram-ctl:", err)
		os.Exit(1)
	}
}

// stopSignals are the signals that stop owpengram-ctl cleanly: Ctrl+C, a
// polite kill, and SIGHUP -- what a Unix terminal sends when its window is
// closed. Go's default for SIGHUP is to exit on the spot, which skipped
// stopping PostgreSQL (it runs in a session of its own, so it got no SIGHUP
// and kept running). When SIGHUP is ignored (started under nohup) it stays
// ignored: handling it would make ctl stop when the operator logs out. On
// Windows closing the window arrives as SIGTERM.
func stopSignals() []os.Signal {
	signals := []os.Signal{os.Interrupt, syscall.SIGTERM}
	if !signal.Ignored(syscall.SIGHUP) {
		signals = append(signals, syscall.SIGHUP)
	}
	return signals
}

func usage() {
	fmt.Fprint(os.Stderr, `owpengram-ctl -- runs the OwpenGram server and its admin panel

Usage:
  owpengram-ctl [-root PATH] [command]

Commands:
  run      (default) start the admin panel and the server and keep them
           running until this program is stopped. On a fresh install it
           creates .env and prints the admin panel address and first password;
           everything else is configured in the admin panel.
  stop     stop a running owpengram-ctl (and with it the server and admin panel)
  restart  restart the server and the admin panel of a running owpengram-ctl
  status   show whether owpengram-ctl, the server and the admin panel are up
  logs     print the current run's startup log
  update   update (git pull + rebuild, or for a release-archive install: download
           and verify the newest release) and restart the server and admin panel of a
           running owpengram-ctl
  backup [--out DIR] [--no-media]
           write a backup bundle (database, media, data/, .env and keys) to
           DIR (default <root>/backups). With the built-in PostgreSQL the server is
           paused for the database copy and started again right after.
  verify BUNDLE
           re-check every checksum and archive of a backup bundle
  restore BUNDLE [--force]
           put a backup bundle back; owpengram-ctl must be stopped. Without
           --force only an empty install is restored; with it, whatever would
           be replaced is renamed to *.pre-restore-<time>, never deleted.
`)
}

func cmdRun(ctx context.Context, m *procctl.Manager) error {
	// Capture the first-run state BEFORE BootstrapEnv writes .env, so the
	// printed flow knows whether this is a fresh install (the server waits for
	// the setup wizard) or an already-configured one (everything comes up at
	// once).
	firstRun := !m.StorageConfigured()

	logf := func(format string, args ...any) {
		fmt.Printf("%s  %s\n", time.Now().Format("15:04:05"), fmt.Sprintf(format, args...))
	}
	// BootstrapEnv also migrates retired .env keys; say what it changed.
	m.Logf = logf

	generatedPassword, err := m.BootstrapEnv()
	if err != nil {
		return fmt.Errorf("bootstrap .env: %w", err)
	}

	// printSummary prints the "Ready." block. On a fresh install the web client
	// is announced separately (it only becomes reachable after the setup), so
	// showWebClient is false for the panel-first announcement.
	printSummary := func(showWebClient bool) {
		fmt.Println()
		fmt.Println("  Ready.")
		if groups, err := m.ReadEnvGroups(); err == nil {
			if url, ok := procctl.AdminUIURL(groups); ok {
				fmt.Printf("    Admin panel: %s\n", url)
			} else {
				fmt.Println("    Admin panel: (TELESRV_ADMIN_UI_ADDR is not set)")
			}
			if showWebClient {
				if url, ok := procctl.WebClientURL(groups); ok {
					fmt.Printf("    Web client:  %s\n", url)
				}
			}
		}
		if generatedPassword != "" {
			fmt.Printf("\n    Login: %s\n", procctl.AdminBreakGlassUsername)
			fmt.Printf("    Initial admin password: %s\n", generatedPassword)
		}
		fmt.Println()
		fmt.Println("Press Ctrl+C to stop the server and the admin panel.")
	}

	// Fresh install: announce the panel as soon as it listens so the operator
	// can run the setup; the server (and web client) come only after that.
	// Configured install: print everything together once the server is up.
	onAdminReady := func() {
		if firstRun {
			printSummary(false)
		}
	}

	onServerReady := func() {
		if firstRun {
			// The web client just became reachable; the panel was already
			// announced above.
			if groups, err := m.ReadEnvGroups(); err == nil {
				if url, ok := procctl.WebClientURL(groups); ok {
					fmt.Printf("\n  Web client: %s\n", url)
				}
			}
		} else {
			printSummary(true)
		}
	}

	if err := m.Run(ctx, logf, onAdminReady, onServerReady); err != nil {
		return err
	}
	fmt.Println("Stopped.")
	return nil
}

func cmdStop(m *procctl.Manager) error {
	wasRunning, err := m.RequestStop(60 * time.Second)
	if err != nil {
		return err
	}
	if !wasRunning {
		// One that was ended by force can leave its PostgreSQL running.
		if m.StopLeftoverPostgres() {
			fmt.Println("owpengram-ctl is not running; stopped the PostgreSQL it left running.")
			return nil
		}
		fmt.Println("owpengram-ctl is not running.")
		return nil
	}
	fmt.Println("Stopped.")
	return nil
}

func cmdRestart(m *procctl.Manager) error {
	if !m.Status().CtlAlive {
		return fmt.Errorf("owpengram-ctl is not running -- start it with `owpengram-ctl`")
	}
	m.StopChildren()
	fmt.Println("Restarting the server and the admin panel.")
	return nil
}

func cmdUpdate(ctx context.Context, m *procctl.Manager) error {
	log, err := m.Update(ctx)
	fmt.Println(strings.TrimSpace(log))
	if errors.Is(err, procctl.ErrAlreadyUpToDate) {
		return nil
	}
	if err != nil {
		return err
	}
	// The supervisor starts both again from the rebuilt binaries.
	if st := m.Status(); st.CtlAlive {
		m.StopChildren()
		fmt.Println("Restarting the server and the admin panel.")
	} else {
		fmt.Println("owpengram-ctl is not running; the new build is used the next time it starts.")
	}
	return nil
}

func cmdStatus(m *procctl.Manager) error {
	st := m.Status()
	fmt.Printf("owpengram-ctl:            %s\n", aliveLabel(st.CtlAlive, st.CtlPID))
	fmt.Printf("owpengram-server:       %s\n", aliveLabel(st.ServerAlive, st.ServerPID))
	fmt.Printf("owpengram-admin-panel:  %s\n", aliveLabel(st.AdminAlive, st.AdminPID))
	return nil
}

func aliveLabel(alive bool, pid int) string {
	if alive {
		return fmt.Sprintf("running (pid=%d)", pid)
	}
	return "stopped"
}

func cmdLogs(m *procctl.Manager) error {
	lines, err := m.StartupLogTail()
	if err != nil {
		return err
	}
	for _, line := range lines {
		fmt.Println(line)
	}
	return nil
}
