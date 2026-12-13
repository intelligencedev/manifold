package desktop

import (
	"errors"
	"os/exec"
	"strconv"
	"unsafe"

	"golang.org/x/sys/windows"
)

func ownProcessGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &windows.SysProcAttr{CreationFlags: windows.CREATE_NEW_PROCESS_GROUP}
}

func killTree(pid int) error {
	return exec.Command("taskkill", "/T", "/F", "/PID", strconv.Itoa(pid)).Run()
}

type processRow struct {
	process
	parent int
}

func processTable() []processRow {
	snapshot, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil
	}
	defer func() { _ = windows.CloseHandle(snapshot) }()
	entry := windows.ProcessEntry32{Size: uint32(unsafe.Sizeof(windows.ProcessEntry32{}))}
	var rows []processRow
	for err := windows.Process32First(snapshot, &entry); err == nil; err = windows.Process32Next(snapshot, &entry) {
		rows = append(rows, processRow{
			process{int(entry.ProcessID), windows.UTF16ToString(entry.ExeFile[:])}, int(entry.ParentProcessID),
		})
	}
	return rows
}

func (p process) kill() error {
	handle, err := windows.OpenProcess(windows.PROCESS_TERMINATE, false, uint32(p.PID))
	if errors.Is(err, windows.ERROR_INVALID_PARAMETER) {
		return nil // already gone
	}
	if err != nil {
		return err
	}
	defer func() { _ = windows.CloseHandle(handle) }()
	return windows.TerminateProcess(handle, 1)
}
