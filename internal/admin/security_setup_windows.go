//go:build windows

package admin

import (
	"fmt"
	"os"
)

func verifySetupOwner(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("setup data directory is not a directory")
	}
	return nil
}
