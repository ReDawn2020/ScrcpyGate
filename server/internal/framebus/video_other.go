//go:build !windows

package framebus

import (
	"os"
	"path"
	"runtime"
)

func encoderAvailable() bool { return runtime.GOOS == "linux" }

// VideoReady checks the fixed socket without starting an encoder for an idle page.
// Dial still verifies the peer credentials before accepting video.
func VideoReady(dir string) bool {
	if dir == "" {
		return false
	}
	fi, err := os.Lstat(path.Join(dir, "video.sock"))
	return err == nil && fi.Mode()&os.ModeSocket != 0
}
