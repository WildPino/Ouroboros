//go:build windows

package lock

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"sync"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Tests use the per-session namespace: creating Global objects needs a
// privilege that a normal user does not have.
func testName(t *testing.T) string {
	return fmt.Sprintf(`Local\OuroborosTest-%d-%s`, os.Getpid(), t.Name())
}

func TestAcquireExcludes(t *testing.T) {
	name := testName(t)
	l, err := Acquire(name)
	if err != nil {
		t.Fatal(err)
	}
	// Even from this same goroutine, a second acquisition must fail: the
	// mutex is held by a different OS thread.
	if _, err := Acquire(name); !errors.Is(err, ErrLocked) {
		t.Fatalf("second Acquire: %v, want ErrLocked", err)
	}
	if err := l.Release(); err != nil {
		t.Fatal(err)
	}
	if err := l.Release(); err != nil {
		t.Fatalf("second Release: %v", err)
	}
	l2, err := Acquire(name)
	if err != nil {
		t.Fatalf("after release: %v", err)
	}
	l2.Release()
}

func TestAcquireConcurrent(t *testing.T) {
	name := testName(t)
	held, err := Acquire(name)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Release()
	var wg sync.WaitGroup
	errs := make(chan error, 16)
	for range 16 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			l, err := Acquire(name)
			if err == nil {
				l.Release()
			}
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if !errors.Is(err, ErrLocked) {
			t.Fatalf("Acquire while held: %v, want ErrLocked", err)
		}
	}
}

func TestReleaseNil(t *testing.T) {
	var l *Lock
	if err := l.Release(); err != nil {
		t.Fatal(err)
	}
}

func TestHeld(t *testing.T) {
	name := testName(t)
	if held, err := Held(name); err != nil || held {
		t.Fatalf("before Acquire: held=%v err=%v", held, err)
	}
	l, err := Acquire(name)
	if err != nil {
		t.Fatal(err)
	}
	if held, err := Held(name); err != nil || !held {
		t.Fatalf("while held: held=%v err=%v", held, err)
	}
	// The probe must not have taken the mutex.
	if _, err := Acquire(name); !errors.Is(err, ErrLocked) {
		t.Fatalf("Acquire after probe: %v, want ErrLocked", err)
	}
	l.Release()
	if held, err := Held(name); err != nil || held {
		t.Fatalf("after Release: held=%v err=%v", held, err)
	}
}

// TestMutexDACL checks that the mutex lets SYSTEM and Administrators in,
// whoever created it, so that an administrator sees a run of the scheduled
// task. The creator owns the mutex and may read its security without
// being an administrator.
func TestMutexDACL(t *testing.T) {
	name := testName(t)
	l, err := Acquire(name)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Release()
	n, _ := windows.UTF16PtrFromString(name)
	h, err := windows.OpenMutex(windows.READ_CONTROL, false, n)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(h)
	sd, err := windows.GetSecurityInfo(h, windows.SE_KERNEL_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		t.Fatal(err)
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		t.Fatal(err)
	}
	var sids []string
	for i := uint32(0); i < uint32(dacl.AceCount); i++ {
		var ace *windows.ACCESS_ALLOWED_ACE
		if err := windows.GetAce(dacl, i, &ace); err != nil {
			t.Fatal(err)
		}
		sid := (*windows.SID)(unsafe.Pointer(&ace.SidStart))
		if ace.Mask&windows.SYNCHRONIZE == 0 {
			t.Errorf("%s may not wait on the mutex: mask %#x", sid, ace.Mask)
		}
		sids = append(sids, sid.String())
	}
	if want := []string{"S-1-5-18", "S-1-5-32-544"}; !slices.Equal(sids, want) {
		t.Errorf("DACL entries for %q, want %q", sids, want)
	}
}

// TestHeldWithoutAccess treats a mutex this process may not open as held.
func TestHeldWithoutAccess(t *testing.T) {
	name := testName(t)
	n, _ := windows.UTF16PtrFromString(name)
	// No entry at all: only the creator's handle has access.
	sd, err := windows.SecurityDescriptorFromString("D:P")
	if err != nil {
		t.Fatal(err)
	}
	sa := &windows.SecurityAttributes{SecurityDescriptor: sd}
	sa.Length = uint32(unsafe.Sizeof(*sa))
	h, err := windows.CreateMutex(sa, false, n)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(h)
	if held, err := Held(name); err != nil || !held {
		t.Errorf("Held = %v, %v", held, err)
	}
	if _, err := Acquire(name); !errors.Is(err, ErrLocked) {
		t.Errorf("Acquire = %v, want ErrLocked", err)
	}
}
