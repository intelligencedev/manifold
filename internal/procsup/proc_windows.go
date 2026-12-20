//go:build windows

package procsup

import (
	"os/exec"
	"unsafe"

	"golang.org/x/sys/windows"
)

// platform holds the Job Object. JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE makes the
// OS kill the whole tree when the last handle closes, including when the app
// crashes, so no reaper is needed for Windows children in practice.
type platform struct{ job windows.Handle }

func prepare(cmd *exec.Cmd) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &windows.SysProcAttr{}
	}
	cmd.SysProcAttr.CreationFlags |= windows.CREATE_NEW_PROCESS_GROUP
}

func attach(cmd *exec.Cmd) (platform, error) {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return platform{}, err
	}
	info := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
	info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, err := windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info))); err != nil {
		windows.CloseHandle(job)
		return platform{}, err
	}
	h, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(cmd.Process.Pid))
	if err != nil {
		windows.CloseHandle(job)
		return platform{}, err
	}
	defer windows.CloseHandle(h)
	if err := windows.AssignProcessToJobObject(job, h); err != nil {
		windows.CloseHandle(job)
		return platform{}, err
	}
	return platform{job: job}, nil
}

// Windows has no SIGTERM for arbitrary children; terminate the job.
func (p platform) terminate(int) { _ = windows.TerminateJobObject(p.job, 1) }
func (p platform) kill(int)      { _ = windows.TerminateJobObject(p.job, 1) }
func (p platform) close() {
	if p.job != 0 {
		windows.CloseHandle(p.job)
	}
}

func startTime(pid int) (int64, error) {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return 0, err
	}
	defer windows.CloseHandle(h)
	var creation, exit, kernel, user windows.Filetime
	if err := windows.GetProcessTimes(h, &creation, &exit, &kernel, &user); err != nil {
		return 0, err
	}
	return creation.Nanoseconds(), nil
}

// reapTree terminates a survivor. Children were in a kill-on-close job, so
// this only matters if the job could not be created on the earlier boot.
func reapTree(pid int) error {
	h, err := windows.OpenProcess(windows.PROCESS_TERMINATE, false, uint32(pid))
	if err != nil {
		return err
	}
	defer windows.CloseHandle(h)
	return windows.TerminateProcess(h, 1)
}
