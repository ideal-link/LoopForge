//go:build linux

package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"os"
	"testing"
)

func TestReleaseArchive(t *testing.T) {
	for _, row := range []struct {
		name          string
		kind          byte
		valid, exists bool
	}{
		{"repo/package.json", tar.TypeReg, true, true},
		{"repo/.env", tar.TypeReg, true, false},
		{"repo/.npmrc", tar.TypeReg, true, false},
		{"repo/../../test", tar.TypeReg, false, false},
		{"repo/etc", tar.TypeSymlink, false, false},
		{"repo/data", tar.TypeLink, false, false},
	} {
		var buf bytes.Buffer
		z := gzip.NewWriter(&buf)
		tw := tar.NewWriter(z)
		if err := tw.WriteHeader(&tar.Header{Name: row.name, Typeflag: row.kind, Mode: 0644}); err != nil {
			t.Fatal(err)
		}
		tw.Close()
		z.Close()
		dst := t.TempDir()
		if err := unpack(dst, &buf); (err == nil) != row.valid {
			t.Fatalf("unpack %q %v", row.name, err)
		}
		files, _ := os.ReadDir(dst)
		if (len(files) > 0) != row.exists {
			t.Fatalf("unexpected file: %s", row.name)
		}
	}
}
