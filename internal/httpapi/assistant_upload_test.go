package httpapi

import (
	"bytes"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"os"
	"path/filepath"
	"testing"

	"agentflow/internal/domain"
	"agentflow/internal/runtime"
)

func TestLargeAttachmentRoundTrip(t *testing.T) {
	h, u := workbenchFixture(t)
	data := append(bytes.Repeat([]byte("a"), 8<<20), bytes.Repeat([]byte("z"), 4<<20)...)
	upload := func(offset int, id string, part []byte, status int) []byte {
		t.Helper()
		var body bytes.Buffer
		w := multipart.NewWriter(&body)
		w.WriteField("total", fmt.Sprint(len(data)))
		w.WriteField("offset", fmt.Sprint(offset))
		w.WriteField("uploadId", id)
		f, _ := w.CreateFormFile("file", "large.mp4")
		f.Write(part)
		w.Close()
		c, rec := workbenchContext(u, "POST", "/api/assistant/attachments?chunk=1", &body)
		c.Request.Header.Set("Content-Type", w.FormDataContentType())
		h.uploadAttachment(c)
		if rec.Code != status {
			t.Fatalf("%d %s", rec.Code, rec.Body.String())
		}
		return rec.Body.Bytes()
	}
	var begin struct{ UploadID string }
	if err := json.Unmarshal(upload(0, "", data[:8<<20], 202), &begin); err != nil {
		t.Fatal(err)
	}
	if _, _, err := loadWorkbenchAttachment(u.ID, begin.UploadID); err == nil {
		t.Fatal("partial upload visible")
	}
	upload(1, begin.UploadID, data[:1], 409)
	var att domain.AssistantAttachment
	if err := json.Unmarshal(upload(8<<20, begin.UploadID, data[8<<20:], 201), &att); err != nil || att.Size != int64(len(data)) {
		t.Fatal(err, att)
	}
	src, dst := t.TempDir(), t.TempDir()
	req := assistantRequest{attachmentIDs: map[string]bool{att.ID: true}, attachmentOwners: map[string]int64{att.ID: u.ID}}
	if err := writeConversationAttachments(src, req); err != nil {
		t.Fatal(err)
	}
	var large []runtime.ConversationFile
	if _, err := collectConversationInputs(src, &large); err != nil || len(large) != 1 {
		t.Fatal(err, len(large))
	}
	pool := &runtime.ConversationProcessPool{}
	err := sendConversationChunks(src, large[0], func(part runtime.ConversationFile) error {
		_, err := pool.Handle(t.Context(), dst, "", nil, runtime.ConversationProcessRequest{Operation: "sync", SourceRoot: src, Files: []runtime.ConversationFile{part}}, nil)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(dst, large[0].Path))
	if err != nil || !bytes.Equal(data, got) {
		t.Fatal("corrupted contents", err)
	}
	t.Setenv("LOOPFORGE_ARTIFACT_MAX_MB", "11")
	upload(0, "", data[:1], 413)
}
