package checkpointstore

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"net"
	"path/filepath"
	"strings"
	"testing"
)

func TestCheckpointBridge(t *testing.T) {
	sock := filepath.Join(t.TempDir(), "b")
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	t.Setenv(SocketEnv, sock)
	data := []byte("compressed-test")
	sha := fmt.Sprintf("%x", sha256.Sum256(data))
	ctx := context.Background()
	for _, bad := range []string{"../danger", "ext1-" + strings.Repeat("a", 47) + "\n"} {
		if _, err := Open(ctx, bad, int64(len(data)), sha); err == nil {
			t.Fatal("invalid key accepted")
		}
	}
	for _, reply := range []string{string(data), "truncated", "compressed-tesX", string(data) + "!"} {
		go func() {
			for _, op := range []string{"PUT", "GET"} {
				c, e := l.Accept()
				if e != nil {
					return
				}
				r := bufio.NewReader(c)
				line, _ := r.ReadString('\n')
				if !strings.HasPrefix(line, op+" ext1-") {
					t.Errorf("bad command %q", line)
				}
				if op == "PUT" {
					b, _ := io.ReadAll(r)
					if !bytes.Equal(b, data) {
						t.Error("bad upload")
					}
					io.WriteString(c, "OK\n")
				} else {
					io.WriteString(c, reply)
				}
				c.Close()
			}
		}()
		id, err := Put(ctx, bytes.NewReader(data), int64(len(data)), sha)
		if (err == nil) != (reply == string(data)) || (err == nil) != Valid(id, int64(len(data)), sha) {
			t.Fatal(id, err, reply)
		}
	}
}
