//go:build windows

package procctl

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

// ctlJob is never closed: the handle has to live exactly as long as this
// process does.
var ctlJob windows.Handle

// bindChildrenToCtl puts owpengram-ctl into a Job Object that ends every
// process in it once the job's last handle is closed -- that is, when
// owpengram-ctl exits, however it exits: Ctrl+C, a closed window, Task
// Manager, a crash. Every process it starts afterwards (owpengram-server, the
// admin panel, PostgreSQL and all its backends -- pg_ctl creates no job of
// its own for a process that is already in one) is in the job too, so none of
// them can outlive it and keep the install folder locked. The normal stop
// paths still stop each of them properly first; the job is the backstop.
func bindChildrenToCtl() error {
	if ctlJob != 0 {
		return nil
	}
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return err
	}
	var info windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, err := windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info))); err != nil {
		windows.CloseHandle(job)
		return err
	}
	if err := windows.AssignProcessToJobObject(job, windows.CurrentProcess()); err != nil {
		windows.CloseHandle(job)
		return err
	}
	ctlJob = job
	return nil
}
