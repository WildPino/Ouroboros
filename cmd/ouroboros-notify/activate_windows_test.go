//go:build windows

package main

import (
	"errors"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"git.sr.ht/~jackmordaunt/go-toast/v2/wintoast"
	"golang.org/x/sys/windows"

	"github.com/WildPino/ouroboros/internal/notice"
)

func TestIsActivation(t *testing.T) {
	for _, args := range [][]string{{"-Embedding"}, {"/Embedding"}, {"-embedding"}} {
		if !isActivation(args) {
			t.Errorf("%q is an activation", args)
		}
	}
	for _, args := range [][]string{nil, {"--config", "x"}, {"-Embedding", "x"}} {
		if isActivation(args) {
			t.Errorf("%q is not an activation", args)
		}
	}
}

// TestActivator asks COM for the activation class, as Windows does for a
// click, and calls Activate: the click must arrive on clicked. The class
// is served from this process, so nothing is registered on the machine.
func TestActivator(t *testing.T) {
	useActivator()
	if got := wintoast.GUID_ImplNotificationActivationCallback.String(); got != notice.ActivatorCLSID {
		t.Fatalf("activation class %s, want %s", got, notice.ActivatorCLSID)
	}
	switch err := windows.CoInitializeEx(0, windows.COINIT_MULTITHREADED); {
	case err == nil, errors.Is(err, windows.Errno(1)):
		defer windows.CoUninitialize()
	default:
		t.Fatal(err)
	}
	revoke, err := serveActivator()
	if err != nil {
		t.Fatal(err)
	}
	defer revoke()

	clsid, err := windows.GUIDFromString(notice.ActivatorCLSID)
	if err != nil {
		t.Fatal(err)
	}
	iid, _ := windows.GUIDFromString("{53E31837-6600-4A81-9395-75CFFE746F94}") // INotificationActivationCallback
	const clsctxInprocServer, clsctxLocalServer = 1, 4
	var obj unsafe.Pointer
	create := windows.NewLazySystemDLL("ole32.dll").NewProc("CoCreateInstance")
	hr, _, _ := create.Call(uintptr(unsafe.Pointer(&clsid)), 0, clsctxInprocServer|clsctxLocalServer,
		uintptr(unsafe.Pointer(&iid)), uintptr(unsafe.Pointer(&obj)))
	if int32(hr) < 0 || obj == nil {
		t.Fatalf("CoCreateInstance: %v", windows.Errno(hr))
	}
	appID, _ := windows.UTF16PtrFromString(notice.AppID)
	empty, _ := windows.UTF16PtrFromString("")
	vtbl := *(**[4]uintptr)(obj)
	const activate = 3
	hr, _, _ = syscall.SyscallN(vtbl[activate], uintptr(obj), uintptr(unsafe.Pointer(appID)), uintptr(unsafe.Pointer(empty)), 0, 0)
	if int32(hr) < 0 {
		t.Fatalf("Activate: %v", windows.Errno(hr))
	}
	select {
	case <-clicked:
	case <-time.After(5 * time.Second):
		t.Fatal("the click did not arrive")
	}
}
