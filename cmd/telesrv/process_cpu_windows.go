//go:build windows

package main

import "golang.org/x/sys/windows"

func processCPUSeconds() (float64, bool) {
	handle, err := windows.GetCurrentProcess()
	if err != nil {
		return 0, false
	}
	var creation, exit, kernel, user windows.Filetime
	if err := windows.GetProcessTimes(handle, &creation, &exit, &kernel, &user); err != nil {
		return 0, false
	}
	return float64(filetimeDuration(kernel)+filetimeDuration(user)) * 100 / 1e9, true
}

// filetimeDuration returns a GetProcessTimes kernel/user time as a count of
// 100-nanosecond intervals. Those two values are durations, not dates:
// Filetime.Nanoseconds() would subtract the 1601->1970 epoch offset meant for
// timestamps and turn every realistic CPU time negative.
func filetimeDuration(ft windows.Filetime) uint64 {
	return uint64(ft.HighDateTime)<<32 | uint64(ft.LowDateTime)
}
