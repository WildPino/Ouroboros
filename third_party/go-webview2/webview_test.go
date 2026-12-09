//go:build windows

package webview2

import (
	"runtime"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/WildPino/ouroboros/third_party/go-webview2/internal/w32"
)

// A failed NewWithOptions must not leave WM_QUIT in the thread's queue: the
// caller's next message box would close at once with its default answer.
func TestFailedCreateLeavesNoQuit(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	// Without a user data folder Embed fails after the window exists.
	if _, err := NewWithOptions(WebViewOptions{WindowOptions: WindowOptions{ClassName: "OuroborosTestWindow"}}); err == nil {
		t.Fatal("NewWithOptions succeeded without a user data folder")
	}
	peek := windows.NewLazySystemDLL("user32.dll").NewProc("PeekMessageW")
	const pmRemove = 0x0001
	var msg w32.Msg
	if r, _, _ := peek.Call(uintptr(unsafe.Pointer(&msg)), 0, w32.WMQuit, w32.WMQuit, pmRemove); r != 0 {
		t.Fatal("WM_QUIT left in the queue after a failed create")
	}
}
