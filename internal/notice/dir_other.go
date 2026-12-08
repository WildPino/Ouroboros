//go:build !windows

package notice

import "os"

func ensureDir(dir string) error { return os.MkdirAll(dir, 0o755) }
