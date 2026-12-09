package gui

import (
	"runtime"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

func TestDiscardQuit(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	postQuit := windows.NewLazySystemDLL("user32.dll").NewProc("PostQuitMessage")
	_, _, _ = postQuit.Call(0)
	discardQuit()
	const wmQuit, pmRemove = 0x0012, 0x0001
	var msg [64]byte // larger than MSG
	if r, _, _ := peekMessage.Call(uintptr(unsafe.Pointer(&msg)), 0, wmQuit, wmQuit, pmRemove); r != 0 {
		t.Fatal("WM_QUIT still in the queue")
	}
}
