//go:build windows

package embeddedpg

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// ownConsole runs cmd in a new console without a window. Its children
// (pg_ctl starts the postmaster, the postmaster starts every backend) inherit
// that console, so the Ctrl+C and close events of owpengram-ctl's window
// never reach PostgreSQL -- see detachedStart.
func ownConsole(cmd *exec.Cmd) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.HideWindow = true
	cmd.SysProcAttr.CreationFlags |= windows.CREATE_NO_WINDOW
}

// killOrphans ends every process running from this install's PostgreSQL
// binaries -- the ones kept under <dataDir>/binaries, or the runtime
// directory older releases extracted them into -- and reports how many it
// ended. Only this install's own copy matches, so another PostgreSQL on the
// machine, or another install's embedded one, is never touched.
func killOrphans(dataDir string) int {
	base := strings.ToLower(longPath(filepath.Clean(dataDir)))
	prefixes := []string{base + `\binaries\`, base + `\runtime\`}
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return 0
	}
	defer windows.CloseHandle(snap)

	self := uint32(os.Getpid())
	var victims []windows.Handle
	var entry windows.ProcessEntry32
	entry.Size = uint32(unsafe.Sizeof(entry))
	for err = windows.Process32First(snap, &entry); err == nil; err = windows.Process32Next(snap, &entry) {
		if entry.ProcessID == 0 || entry.ProcessID == self {
			continue
		}
		h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.PROCESS_TERMINATE|windows.SYNCHRONIZE, false, entry.ProcessID)
		if err != nil {
			continue
		}
		if hasAnyPrefix(strings.ToLower(longPath(imagePath(h))), prefixes) {
			victims = append(victims, h)
			continue
		}
		windows.CloseHandle(h)
	}
	for _, h := range victims {
		_ = windows.TerminateProcess(h, 1)
		// The files it holds are only released once it is really gone.
		_, _ = windows.WaitForSingleObject(h, 5000)
		windows.CloseHandle(h)
	}
	return len(victims)
}

func hasAnyPrefix(s string, prefixes []string) bool {
	for _, p := range prefixes {
		if strings.HasPrefix(s, p) {
			return true
		}
	}
	return false
}

func imagePath(h windows.Handle) string {
	buf := make([]uint16, windows.MAX_LONG_PATH)
	n := uint32(len(buf))
	if err := windows.QueryFullProcessImageName(h, 0, &buf[0], &n); err != nil {
		return ""
	}
	return windows.UTF16ToString(buf[:n])
}

// longPath expands 8.3 short names, so a folder given as C:\PROGRA~1\...
// still matches the long path Windows reports for a running executable.
func longPath(p string) string {
	if p == "" {
		return p
	}
	in, err := windows.UTF16PtrFromString(p)
	if err != nil {
		return p
	}
	buf := make([]uint16, windows.MAX_LONG_PATH)
	n, err := windows.GetLongPathName(in, &buf[0], uint32(len(buf)))
	if err != nil || n == 0 || int(n) > len(buf) {
		return p
	}
	return windows.UTF16ToString(buf[:n])
}
