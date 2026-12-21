//go:build !linux

package httpapi

import "io/fs"

func cleanupFileBytes(info fs.FileInfo) int64 { return info.Size() }
