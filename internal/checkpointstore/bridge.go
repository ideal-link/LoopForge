// Package checkpointstore talks to an optional host-side object store.
// The platform never receives the cloud credentials or encryption key.
package checkpointstore

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"net"
	"os"
	"regexp"
	"time"
)

const Threshold = 128 << 20
const MaxArchive = 4 << 30
const MaxExpanded = 8 << 30
const SocketEnv = "LOOPFORGE_CHECKPOINT_SOCKET"

var objectID = regexp.MustCompile("^ext1-[0-9a-f]{48}$")

func Enabled() bool { return os.Getenv(SocketEnv) != "" }
func Valid(id string, size int64, digest string) bool {
	b, err := hex.DecodeString(digest)
	return objectID.MatchString(id) && size > 0 && size <= MaxArchive && err == nil && len(b) == sha256.Size
}

type stream struct {
	*net.UnixConn
	stop func() bool
}

func (s *stream) Close() error { s.stop(); return s.UnixConn.Close() }

func connect(ctx context.Context, op, id string) (*stream, error) {
	if !Enabled() || !objectID.MatchString(id) {
		return nil, errors.New("external checkpoint storage unavailable or invalid object")
	}
	c, err := (&net.Dialer{Timeout: 5 * time.Second}).DialContext(ctx, "unix", os.Getenv(SocketEnv))
	if err != nil {
		return nil, fmt.Errorf("checkpoint bridge unavailable: %w", err)
	}
	s := &stream{c.(*net.UnixConn), context.AfterFunc(ctx, func() { c.Close() })}
	deadline := time.Now().Add(14 * time.Minute)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	if err = c.SetDeadline(deadline); err == nil {
		_, err = fmt.Fprintf(c, "%s %s\n", op, id)
	}
	if err != nil {
		s.Close()
		return nil, err
	}
	return s, nil
}

// Put verifies the decrypted object in full before returning a publishable ID.
func Put(ctx context.Context, src io.Reader, size int64, digest string) (string, error) {
	var nonce [24]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return "", err
	}
	id := "ext1-" + hex.EncodeToString(nonce[:])
	if !Valid(id, size, digest) {
		return "", errors.New("invalid checkpoint manifest")
	}
	c, err := connect(ctx, "PUT", id)
	if err != nil {
		return "", err
	}
	defer c.Close()
	if _, err = io.CopyN(c, src, size); err != nil {
		return "", err
	}
	if err = c.CloseWrite(); err != nil {
		return "", err
	}
	ack, err := io.ReadAll(io.LimitReader(c, 4))
	if err != nil || string(ack) != "OK\n" {
		return "", errors.New("external checkpoint upload failed")
	}
	r, err := Open(ctx, id, size, digest)
	if err != nil {
		return "", err
	}
	defer r.Close()
	if _, err = io.Copy(io.Discard, r); err != nil {
		return "", err
	}
	return id, nil
}

type verifiedReader struct {
	source *stream
	digest string
	hash   hash.Hash
	left   int64
}

func Open(ctx context.Context, id string, size int64, digest string) (io.ReadCloser, error) {
	if !Valid(id, size, digest) {
		return nil, errors.New("invalid external checkpoint manifest")
	}
	c, err := connect(ctx, "GET", id)
	if err != nil {
		return nil, err
	}
	if err = c.CloseWrite(); err != nil {
		c.Close()
		return nil, err
	}
	return &verifiedReader{c, digest, sha256.New(), size}, nil
}
func (r *verifiedReader) Close() error { return r.source.Close() }
func (r *verifiedReader) Read(p []byte) (int, error) {
	n, err := r.source.Read(p[:min(int64(len(p)), r.left+1)])
	r.left -= int64(n)
	if r.left < 0 {
		return 0, errors.New("external checkpoint exceeds manifest size")
	}
	r.hash.Write(p[:n])
	if err == io.EOF && (r.left != 0 || hex.EncodeToString(r.hash.Sum(nil)) != r.digest) {
		return n, errors.New("external checkpoint incomplete or checksum mismatch")
	}
	return n, err
}
