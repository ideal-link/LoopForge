package httpapi

import (
	"bytes"
	"github.com/gin-gonic/gin"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPublishedMediaPlayback(t *testing.T) {
	h, u := workbenchFixture(t)
	root := t.TempDir()
	name := "sample.mp4"
	path := filepath.Join(root, name)
	if sample := os.Getenv("TEST_MEDIA"); sample != "" {
		src, err := os.Open(sample)
		if err != nil {
			t.Fatal(err)
		}
		defer src.Close()
		dst, err := os.Create(path)
		if err != nil {
			t.Fatal(err)
		}
		_, err = io.Copy(dst, src)
		if err != nil {
			t.Fatal(err)
		}
		if err = dst.Close(); err != nil {
			t.Fatal(err)
		}
	} else {
		if err := os.WriteFile(path, []byte("\x00\x00\x00\x18ftypisom\x00\x00\x00\x00isommp42"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(name, path+".mp4"); err != nil {
		t.Fatal(err)
	}
	s := &AgentToolSession{UserID: u.ID, ChatOwnerID: u.ID, ProjectID: "workbench"}
	for _, bad := range []string{"../sample.mp4", "sample.mp4.mp4", ".git/sample.mp4"} {
		if _, err := s.attachBinary(root, bad, name, "video/mp4"); err == nil {
			t.Fatal(bad)
		}
	}
	if _, err := s.attachBinary(root, name, name, "video/mp4"); err != nil {
		t.Fatal(err)
	}
	items := saveAgentReplyFiles(u.ID, s.takeReplyFiles(), "workbench")
	if len(items) != 1 {
		t.Fatal(items)
	}
	id := items[0].ID
	for _, view := range []string{"media", "download"} {
		c, w := workbenchContext(u, "GET", "/api/assistant/attachments/"+id+"?view="+view, &bytes.Buffer{})
		c.Params = gin.Params{{Key: "id", Value: id}}
		c.Request.Header.Set("Range", "bytes=4-7")
		h.downloadAttachment(c)
		disposition := "inline"
		if view == "download" {
			disposition = "attachment"
		}
		if w.Code != 206 || w.Body.String() != "ftyp" || !strings.HasPrefix(w.Header().Get("Content-Disposition"), disposition) {
			t.Fatal(w.Code, w.Header(), w.Body.String())
		}
	}
	if items[0].Size > 1<<20 {
		t.Setenv("LOOPFORGE_ARTIFACT_MAX_MB", "1")
		if _, err := s.attachBinary(root, name, name, "video/mp4"); err == nil {
			t.Fatal("size limit")
		}
	}
}
