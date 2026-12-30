//go:build !windows

package transfer

import (
	"os"
	"syscall"
)

func checkPartialLinks(_ *os.File, st os.FileInfo) error {
	stat, ok := st.Sys().(*syscall.Stat_t)
	if !ok || stat.Nlink != 1 {
		return errUnsafePartial
	}
	return nil
}
