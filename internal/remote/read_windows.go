package remote

import (
	"errors"
	"unsafe"

	"golang.org/x/sys/windows"
)

func read(pid int) (process, error) {
	p, err := entry(uint32(pid))
	if err != nil {
		return process{}, err
	}
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return p, nil // a process of the system; without arguments no browser is trusted
	}
	defer windows.CloseHandle(h)
	// A string header and then the text, at most 32767 characters.
	buf := make([]uint64, 1<<13+4)
	var n uint32
	if windows.NtQueryInformationProcess(h, windows.ProcessCommandLineInformation, unsafe.Pointer(&buf[0]), uint32(len(buf)*8), &n) != nil {
		return p, nil
	}
	p.args, _ = windows.DecomposeCommandLine((*windows.NTUnicodeString)(unsafe.Pointer(&buf[0])).String())
	return p, nil
}

func entry(pid uint32) (process, error) {
	all, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return process{}, err
	}
	defer windows.CloseHandle(all)
	e := windows.ProcessEntry32{Size: uint32(unsafe.Sizeof(windows.ProcessEntry32{}))}
	for err = windows.Process32First(all, &e); err == nil; err = windows.Process32Next(all, &e) {
		if e.ProcessID == pid {
			return process{parent: int(e.ParentProcessID), exe: windows.UTF16ToString(e.ExeFile[:])}, nil
		}
	}
	return process{}, errors.New("remote: no such process")
}
