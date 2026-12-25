package runtime

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestWorkspaceCheckpointStableOnRetouch(t *testing.T) {
	root := t.TempDir()
	file := filepath.Join(root, "example")
	save := func(body string, ts int64) []byte {
		t.Helper()
		if err := os.WriteFile(file, []byte(body), 0644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(file, time.Unix(ts, 0), time.Unix(ts, 0)); err != nil {
			t.Fatal(err)
		}
		archive, err := CreateWorkspaceCheckpoint(root)
		if err != nil {
			t.Fatal(err)
		}
		return archive
	}
	a := save("one", 100)
	if !bytes.Equal(a, save("one", 900)) {
		t.Fatal("timestamp forced duplicate snapshot")
	}
	if bytes.Equal(a, save("two", 900)) {
		t.Fatal("content change not captured")
	}
}
