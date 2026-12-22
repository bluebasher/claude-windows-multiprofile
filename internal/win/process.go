package win

import (
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Process is one running process, as far as the current user can see it.
type Process struct {
	PID         uint32
	ParentPID   uint32
	Name        string // image name, e.g. Claude.exe
	ExePath     string // "" when not readable
	CommandLine string // "" when not readable
}

const processCommandLineInformation = 60 // PROCESSINFOCLASS, Windows 8.1+

// Processes lists running processes. When withDetails returns true for an
// image name, that process's full path and command line are read too (that
// needs a handle, so it is only done for the processes asked about).
func Processes(withDetails func(name string) bool) ([]Process, error) {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil, err
	}
	defer windows.CloseHandle(snap)

	var list []Process
	var entry windows.ProcessEntry32
	entry.Size = uint32(unsafe.Sizeof(entry))
	for err = windows.Process32First(snap, &entry); err == nil; err = windows.Process32Next(snap, &entry) {
		p := Process{
			PID:       entry.ProcessID,
			ParentPID: entry.ParentProcessID,
			Name:      windows.UTF16ToString(entry.ExeFile[:]),
		}
		if withDetails != nil && withDetails(p.Name) {
			p.ExePath, p.CommandLine = processDetails(p.PID)
		}
		list = append(list, p)
	}
	return list, nil
}

func processDetails(pid uint32) (exe, cmdline string) {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return "", ""
	}
	defer windows.CloseHandle(h)

	buf := make([]uint16, windows.MAX_LONG_PATH)
	size := uint32(len(buf))
	if windows.QueryFullProcessImageName(h, 0, &buf[0], &size) == nil {
		exe = windows.UTF16ToString(buf[:size])
	}

	// ProcessCommandLineInformation returns a UNICODE_STRING followed by its
	// characters in the same buffer.
	var need uint32
	_ = windows.NtQueryInformationProcess(h, processCommandLineInformation, nil, 0, &need)
	if need == 0 {
		return exe, ""
	}
	raw := make([]byte, need)
	if windows.NtQueryInformationProcess(h, processCommandLineInformation, unsafe.Pointer(&raw[0]), need, &need) != nil {
		return exe, ""
	}
	us := (*windows.NTUnicodeString)(unsafe.Pointer(&raw[0]))
	if us.Length > 0 && us.Buffer != nil {
		cmdline = windows.UTF16ToString(unsafe.Slice(us.Buffer, us.Length/2))
	}
	return exe, cmdline
}

// Descendants returns root and every process below it in the parent chain.
func Descendants(all []Process, root uint32) []uint32 {
	children := map[uint32][]uint32{}
	for _, p := range all {
		if p.PID != p.ParentPID {
			children[p.ParentPID] = append(children[p.ParentPID], p.PID)
		}
	}
	out := []uint32{root}
	seen := map[uint32]bool{root: true}
	for i := 0; i < len(out); i++ {
		for _, c := range children[out[i]] {
			if !seen[c] {
				seen[c] = true
				out = append(out, c)
			}
		}
	}
	return out
}

// Terminate force-ends pids. Errors (already gone, no access) are ignored.
func Terminate(pids []uint32) {
	for _, pid := range pids {
		if h, err := windows.OpenProcess(windows.PROCESS_TERMINATE, false, pid); err == nil {
			_ = windows.TerminateProcess(h, 1)
			windows.CloseHandle(h)
		}
	}
}

// WaitExit waits up to timeout for pid to end. It returns true when the
// process is gone (or never existed).
func WaitExit(pid uint32, timeout time.Duration) bool {
	h, err := windows.OpenProcess(windows.SYNCHRONIZE, false, pid)
	if err != nil {
		return true
	}
	defer windows.CloseHandle(h)
	ev, _ := windows.WaitForSingleObject(h, uint32(timeout/time.Millisecond))
	return ev == windows.WAIT_OBJECT_0
}

// SameFile compares two Windows paths case-insensitively.
func SameFile(a, b string) bool {
	return a != "" && strings.EqualFold(strings.TrimRight(a, `\`), strings.TrimRight(b, `\`))
}
