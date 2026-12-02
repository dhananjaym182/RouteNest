//go:build !windows

package admin

import (
	"fmt"
	"os"
	"syscall"
)

// verifySetupOwner requires the invoking account to own the private data
// directory. Package installations run this command as the service user so the
// state files remain readable and writable by the service, not by root.
func verifySetupOwner(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return fmt.Errorf("verify setup data-directory owner: unsupported platform metadata")
	}
	if int(stat.Uid) != os.Geteuid() {
		return fmt.Errorf("run setup as the data-directory owner (uid %d), not uid %d", stat.Uid, os.Geteuid())
	}
	return nil
}
