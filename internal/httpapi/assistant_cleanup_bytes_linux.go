package httpapi

import (
	"io/fs"
	"syscall"
)

func cleanupFileBytes(info fs.FileInfo) int64 {
	if st, ok := info.Sys().(*syscall.Stat_t); ok {
		if st.Nlink > 1 {
			return 0
		}
		return st.Blocks * 512
	}
	return info.Size()
}
