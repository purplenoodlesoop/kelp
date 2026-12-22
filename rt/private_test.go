//go:build unix

package rt

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

// What is private stays so under a umask that takes nothing away, and is
// usable under one that takes everything.
func TestPrivateUnderAnyUmask(t *testing.T) {
	for _, mask := range []int{0, 0o777} {
		dir := t.TempDir()
		old := syscall.Umask(mask)
		file := N_Std_File__writePrivate(filepath.Join(dir, "key"), []byte("k"))
		folder := N_Std_File__createPrivateFolder(filepath.Join(dir, "folder"))
		syscall.Umask(old)
		if file.F0 != fileDone || folder.F0 != fileDone {
			t.Fatalf("umask %o: %v, %v", mask, file, folder)
		}
		for name, want := range map[string]os.FileMode{"key": 0o600, "folder": 0o700} {
			info, err := os.Stat(filepath.Join(dir, name))
			if err != nil || info.Mode().Perm() != want {
				t.Errorf("umask %o: %s has %v, %v", mask, name, info.Mode(), err)
			}
		}
	}
}
