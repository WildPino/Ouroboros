package setup

import (
	"fmt"
	"runtime"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// The Start menu shortcut is written through the shell's own ShellLink
// object, so that its format is whatever Windows expects. The COM calls are
// made by hand to avoid a dependency for two interfaces.

var procCoCreateInstance = windows.NewLazySystemDLL("ole32.dll").NewProc("CoCreateInstance")

var (
	clsidShellLink    = windows.GUID{Data1: 0x00021401, Data4: [8]byte{0xC0, 0, 0, 0, 0, 0, 0, 0x46}}
	iidIShellLinkW    = windows.GUID{Data1: 0x000214F9, Data4: [8]byte{0xC0, 0, 0, 0, 0, 0, 0, 0x46}}
	iidIPersistFile   = windows.GUID{Data1: 0x0000010B, Data4: [8]byte{0xC0, 0, 0, 0, 0, 0, 0, 0x46}}
	iidIPropertyStore = windows.GUID{Data1: 0x886D8EEB, Data2: 0x8CF2, Data3: 0x4446,
		Data4: [8]byte{0x8D, 0x02, 0xCD, 0xBA, 0x1D, 0xBD, 0xCF, 0x99}}
)

// pkeyAppUserModelID is System.AppUserModel.ID, which ties Windows
// notifications to the shortcut (DESIGN.md §3.11).
var pkeyAppUserModelID = propertyKey{
	fmtid: windows.GUID{Data1: 0x9F4C2855, Data2: 0x9F79, Data3: 0x4B39, Data4: [8]byte{0xA8, 0xD0, 0xE1, 0xD4, 0x2D, 0xE1, 0xD5, 0xF3}},
	pid:   5,
}

// pkeyToastActivatorCLSID is System.AppUserModel.ToastActivatorCLSID, the
// COM class that Windows starts when a notification is clicked.
var pkeyToastActivatorCLSID = propertyKey{fmtid: pkeyAppUserModelID.fmtid, pid: 26}

type propertyKey struct {
	fmtid windows.GUID
	pid   uint32
}

// propVariant is a PROPVARIANT holding a string (VT_LPWSTR) or a pointer
// to a class ID (VT_CLSID).
type propVariant struct {
	vt       uint16
	reserved [3]uint16
	val      unsafe.Pointer
	_        uintptr
}

const (
	vtLPWSTR = 31
	vtCLSID  = 72
)

// Method indexes in the interfaces' virtual tables.
const (
	vtQueryInterface = 0
	vtRelease        = 2

	slGetPath             = 3
	slSetDescription      = 7
	slSetWorkingDirectory = 9
	slSetIconLocation     = 17
	slSetPath             = 20

	pfLoad = 5
	pfSave = 6

	psGetValue = 5
	psSetValue = 6
	psCommit   = 7
)

const (
	clsctxInprocServer = 1
	sFalse             = windows.Errno(1)
	rpcEChangedMode    = windows.Errno(0x80010106)
)

type comObject struct{ p unsafe.Pointer }

// call invokes a method of the object. Addresses are passed as
// unsafe.Pointer and become numbers only here: an address converted
// earlier would go stale if the goroutine stack moved before the call, and
// the method would write to the old stack. Held in an interface, what they
// point to stays on the heap, which does not move.
func (o comObject) call(method int, args ...any) error {
	a := make([]uintptr, 1, 1+len(args))
	a[0] = uintptr(o.p)
	for _, x := range args {
		switch v := x.(type) {
		case unsafe.Pointer:
			a = append(a, uintptr(v))
		case int:
			a = append(a, uintptr(v))
		case uint32:
			a = append(a, uintptr(v))
		default:
			return fmt.Errorf("COM call: unsupported argument type %T", x)
		}
	}
	vtbl := *(**[32]uintptr)(o.p)
	hr, _, _ := syscall.SyscallN(vtbl[method], a...)
	runtime.KeepAlive(args)
	if int32(hr) < 0 {
		return windows.Errno(hr)
	}
	return nil
}

func (o comObject) release() { o.call(vtRelease) }

// withShellLink runs fn with a new ShellLink object and its IPersistFile
// interface, on a thread initialized for COM.
func withShellLink(fn func(link, file comObject) error) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	switch err := windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED); err {
	case nil, sFalse:
		defer windows.CoUninitialize()
	case rpcEChangedMode:
		// Already initialized differently on this thread; ShellLink works in
		// either apartment.
	default:
		return fmt.Errorf("initialize COM: %w", err)
	}

	var link unsafe.Pointer
	hr, _, _ := procCoCreateInstance.Call(uintptr(unsafe.Pointer(&clsidShellLink)), 0, clsctxInprocServer,
		uintptr(unsafe.Pointer(&iidIShellLinkW)), uintptr(unsafe.Pointer(&link)))
	if int32(hr) < 0 {
		return fmt.Errorf("create ShellLink: %w", windows.Errno(hr))
	}
	l := comObject{link}
	defer l.release()
	var file unsafe.Pointer
	if err := l.call(vtQueryInterface, unsafe.Pointer(&iidIPersistFile), unsafe.Pointer(&file)); err != nil {
		return fmt.Errorf("query IPersistFile: %w", err)
	}
	f := comObject{file}
	defer f.release()
	return fn(l, f)
}

// createShortcut writes a shortcut at lnk that starts target in its own
// folder, with target's icon, the application ID appID and the notification
// activator class activator.
func createShortcut(lnk, target, workDir, description, appID string, activator windows.GUID) error {
	strs := map[string]*uint16{}
	for _, s := range []string{lnk, target, workDir, description, appID} {
		p, err := windows.UTF16PtrFromString(s)
		if err != nil {
			return err
		}
		strs[s] = p
	}
	ptr := func(s string) unsafe.Pointer { return unsafe.Pointer(strs[s]) }
	err := withShellLink(func(link, file comObject) error {
		steps := []struct {
			what string
			err  error
		}{
			{"set path", link.call(slSetPath, ptr(target))},
			{"set working directory", link.call(slSetWorkingDirectory, ptr(workDir))},
			{"set description", link.call(slSetDescription, ptr(description))},
			{"set icon", link.call(slSetIconLocation, ptr(target), 0)},
			{"set application ID", setAppID(link, strs[appID], &activator)},
			{"save", file.call(pfSave, ptr(lnk), 1)},
		}
		for _, s := range steps {
			if s.err != nil {
				return fmt.Errorf("shortcut %s: %s: %w", lnk, s.what, s.err)
			}
		}
		return nil
	})
	runtime.KeepAlive(strs)
	return err
}

func setAppID(link comObject, id *uint16, activator *windows.GUID) error {
	var store unsafe.Pointer
	if err := link.call(vtQueryInterface, unsafe.Pointer(&iidIPropertyStore), unsafe.Pointer(&store)); err != nil {
		return fmt.Errorf("query IPropertyStore: %w", err)
	}
	s := comObject{store}
	defer s.release()
	// SetValue copies the string.
	v := propVariant{vt: vtLPWSTR, val: unsafe.Pointer(id)}
	if err := s.call(psSetValue, unsafe.Pointer(&pkeyAppUserModelID), unsafe.Pointer(&v)); err != nil {
		return err
	}
	c := propVariant{vt: vtCLSID, val: unsafe.Pointer(activator)}
	if err := s.call(psSetValue, unsafe.Pointer(&pkeyToastActivatorCLSID), unsafe.Pointer(&c)); err != nil {
		return err
	}
	return s.call(psCommit)
}

// shortcutIDs returns the application ID and the notification activator
// class of the shortcut at lnk.
func shortcutIDs(lnk string) (appID string, activator windows.GUID, err error) {
	name, err := windows.UTF16PtrFromString(lnk)
	if err != nil {
		return "", activator, err
	}
	err = withShellLink(func(link, file comObject) error {
		if err := file.call(pfLoad, unsafe.Pointer(name), 0); err != nil {
			return fmt.Errorf("load shortcut %s: %w", lnk, err)
		}
		var store unsafe.Pointer
		if err := link.call(vtQueryInterface, unsafe.Pointer(&iidIPropertyStore), unsafe.Pointer(&store)); err != nil {
			return fmt.Errorf("query IPropertyStore: %w", err)
		}
		s := comObject{store}
		defer s.release()
		var v propVariant
		if err := s.call(psGetValue, unsafe.Pointer(&pkeyAppUserModelID), unsafe.Pointer(&v)); err != nil {
			return err
		}
		if v.vt == vtLPWSTR && v.val != nil {
			appID = windows.UTF16PtrToString((*uint16)(v.val))
			windows.CoTaskMemFree(v.val)
		}
		var c propVariant
		if err := s.call(psGetValue, unsafe.Pointer(&pkeyToastActivatorCLSID), unsafe.Pointer(&c)); err != nil {
			return err
		}
		if c.vt == vtCLSID && c.val != nil {
			activator = *(*windows.GUID)(c.val)
			windows.CoTaskMemFree(c.val)
		}
		return nil
	})
	runtime.KeepAlive(name)
	return appID, activator, err
}

// shortcutTarget returns the path that the shortcut at lnk starts.
func shortcutTarget(lnk string) (string, error) {
	name, err := windows.UTF16PtrFromString(lnk)
	if err != nil {
		return "", err
	}
	buf := make([]uint16, windows.MAX_LONG_PATH)
	const slgpRawPath = 4
	err = withShellLink(func(link, file comObject) error {
		if err := file.call(pfLoad, unsafe.Pointer(name), 0); err != nil {
			return fmt.Errorf("load shortcut %s: %w", lnk, err)
		}
		return link.call(slGetPath, unsafe.Pointer(&buf[0]), len(buf), 0, slgpRawPath)
	})
	runtime.KeepAlive(name)
	if err != nil {
		return "", err
	}
	return windows.UTF16ToString(buf), nil
}
