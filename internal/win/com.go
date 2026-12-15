// Package win wraps the handful of Win32 / COM calls the tool needs:
// AppUserModelID property stores, .lnk shortcuts, icon extraction, process
// enumeration and message boxes. Only golang.org/x/sys/windows is used.
package win

import (
	"fmt"
	"runtime"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	ole32   = windows.NewLazySystemDLL("ole32.dll")
	shell32 = windows.NewLazySystemDLL("shell32.dll")
	user32  = windows.NewLazySystemDLL("user32.dll")
	gdi32   = windows.NewLazySystemDLL("gdi32.dll")

	procCoInitializeEx   = ole32.NewProc("CoInitializeEx")
	procCoUninitialize   = ole32.NewProc("CoUninitialize")
	procCoCreateInstance = ole32.NewProc("CoCreateInstance")
	procPropVariantClear = ole32.NewProc("PropVariantClear")
)

func mustGUID(s string) windows.GUID {
	g, err := windows.GUIDFromString(s)
	if err != nil {
		panic(err)
	}
	return g
}

var (
	iidIPropertyStore = mustGUID("{886D8EEB-8CF2-4446-8D02-CDBA1DBDCF99}")
	clsidShellLink    = mustGUID("{00021401-0000-0000-C000-000000000046}")
	iidIShellLinkW    = mustGUID("{000214F9-0000-0000-C000-000000000046}")
	iidIPersistFile   = mustGUID("{0000010B-0000-0000-C000-000000000046}")
	fmtidAppUserModel = mustGUID("{9F4C2855-9F79-4B39-A8D0-E1D42DE1D5F3}")
)

// PKEY_AppUserModel_* property ids (all share fmtidAppUserModel).
const (
	pidRelaunchCommand = 2
	pidRelaunchIcon    = 3
	pidRelaunchDisplay = 4
	pidAppID           = 5
)

const (
	vtLPWSTR           = 31
	clsctxInprocServer = 1
	rpcEChangedMode    = 0x80010106
)

// HResultError is a failed COM call.
type HResultError struct {
	Op string
	HR uintptr
}

func (e *HResultError) Error() string {
	return fmt.Sprintf("%s failed: HRESULT 0x%08X", e.Op, uint32(e.HR))
}

func hrErr(op string, hr uintptr) error {
	if int32(hr) < 0 {
		return &HResultError{op, hr}
	}
	return nil
}

// iface is a COM interface pointer: its first field points at the vtable.
type iface struct{ vtbl *[32]uintptr }

// call invokes vtable slot index. uintptrescapes keeps pointer arguments
// (converted inline with uintptr(unsafe.Pointer(x))) alive and unmoved for the
// duration of the call, as for syscall.SyscallN itself.
//
//go:uintptrescapes
func (o *iface) call(index int, args ...uintptr) uintptr {
	all := append([]uintptr{uintptr(unsafe.Pointer(o))}, args...)
	r, _, _ := syscall.SyscallN(o.vtbl[index], all...)
	return r
}

func (o *iface) release() { o.call(2) }

func (o *iface) query(iid *windows.GUID) (*iface, error) {
	var out *iface
	hr := o.call(0, uintptr(unsafe.Pointer(iid)), uintptr(unsafe.Pointer(&out)))
	if err := hrErr("QueryInterface", hr); err != nil {
		return nil, err
	}
	return out, nil
}

// WithCOM runs fn on a locked OS thread with an STA initialised. Safe to nest
// and to call from a thread that already initialised COM.
func WithCOM(fn func() error) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	hr, _, _ := procCoInitializeEx.Call(0, 0x2 /* COINIT_APARTMENTTHREADED */)
	switch {
	case hr == 0 || hr == 1: // S_OK, S_FALSE
		defer procCoUninitialize.Call()
	case hr == rpcEChangedMode:
		// Already initialised differently on this thread; usable as is.
	default:
		return hrErr("CoInitializeEx", hr)
	}
	return fn()
}

func coCreate(clsid, iid *windows.GUID) (*iface, error) {
	var out *iface
	hr, _, _ := procCoCreateInstance.Call(
		uintptr(unsafe.Pointer(clsid)), 0, clsctxInprocServer,
		uintptr(unsafe.Pointer(iid)), uintptr(unsafe.Pointer(&out)))
	if err := hrErr("CoCreateInstance", hr); err != nil {
		return nil, err
	}
	return out, nil
}

// --- IPropertyStore --------------------------------------------------------

type propertyKey struct {
	fmtid windows.GUID
	pid   uint32
}

// propVariant matches PROPVARIANT's layout for the pointer-sized members we
// use (VT_LPWSTR): 8 bytes of header, then the value.
type propVariant struct {
	vt         uint16
	r1, r2, r3 uint16
	val        unsafe.Pointer
	val2       uintptr
}

// IPropertyStore vtable: 3 GetCount, 4 GetAt, 5 GetValue, 6 SetValue, 7 Commit.
func storeSetString(ps *iface, pid uint32, value string) error {
	p, err := windows.UTF16PtrFromString(value)
	if err != nil {
		return err
	}
	key := propertyKey{fmtidAppUserModel, pid}
	pv := propVariant{vt: vtLPWSTR, val: unsafe.Pointer(p)}
	hr := ps.call(6, uintptr(unsafe.Pointer(&key)), uintptr(unsafe.Pointer(&pv)))
	runtime.KeepAlive(p)
	return hrErr("IPropertyStore.SetValue", hr)
}

func storeGetString(ps *iface, pid uint32) string {
	key := propertyKey{fmtidAppUserModel, pid}
	var pv propVariant
	if hr := ps.call(5, uintptr(unsafe.Pointer(&key)), uintptr(unsafe.Pointer(&pv))); int32(hr) < 0 {
		return ""
	}
	defer procPropVariantClear.Call(uintptr(unsafe.Pointer(&pv)))
	if pv.vt != vtLPWSTR || pv.val == nil {
		return ""
	}
	return windows.UTF16PtrToString((*uint16)(pv.val))
}

func storeCommit(ps *iface) error { return hrErr("IPropertyStore.Commit", ps.call(7)) }
