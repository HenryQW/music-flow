package flow

import (
	"os"
	"testing"

	"golang.org/x/sys/unix"
)

// MUSIC_FLOW_TEST_OPEN_FALLBACK=1 runs the whole package as on a kernel
// without openat2, such as the Linux 4.4 NAS. Only tests read it.
func TestMain(m *testing.M) {
	if os.Getenv("MUSIC_FLOW_TEST_OPEN_FALLBACK") == "1" {
		openat2 = func(int, string, *unix.OpenHow) (int, error) { return -1, unix.ENOSYS }
		openat2Missing.Store(true)
	}
	os.Exit(m.Run())
}
