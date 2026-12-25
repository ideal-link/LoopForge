package httpapi

import (
	"agentflow/internal/repo"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"time"
)

const assetSocket = "/run/loopforge-checkpoints/assets.sock"

func assetAck(c net.Conn, want string) error {
	var buf [3]byte
	if _, err := io.ReadFull(c, buf[:]); err != nil {
		return err
	}
	if string(buf[:]) != want+"\n" {
		return errors.New("asset transfer not acknowledged")
	}
	return nil
}
func assetConn(ctx context.Context, a repo.ProjectAsset, op string, arg int64) (net.Conn, error) {
	if !validWorkbenchAttachmentID(a.ID) || len(a.Digest) != 64 {
		return nil, errors.New("invalid object")
	}
	c, err := (&net.Dialer{Timeout: 5 * time.Second}).DialContext(ctx, "unix", assetSocket)
	if err != nil {
		return nil, err
	}
	c.SetDeadline(time.Now().Add(time.Hour))
	if _, err = fmt.Fprintf(c, "%s %s %d %s\n", op, a.ID, arg, a.Digest); err != nil {
		c.Close()
		return nil, err
	}
	return c, nil
}
func transferAsset(ctx context.Context, a repo.ProjectAsset, op string) error {
	c, err := assetConn(ctx, a, op, a.Size)
	if err != nil {
		return err
	}
	defer c.Close()
	stop := context.AfterFunc(ctx, func() { c.Close() })
	defer stop()
	if op == "PUT" {
		if err = assetAck(c, "GO"); err != nil {
			return err
		}
		f, err := os.Open(assetPath(a.ID))
		if err != nil {
			return err
		}
		defer f.Close()
		if _, err = io.CopyN(c, f, a.Size); err != nil {
			return err
		}
		if err = c.(*net.UnixConn).CloseWrite(); err != nil {
			return err
		}
	}
	return assetAck(c, "OK")
}

func (h *projectAssetHandlers) maintain(ctx context.Context) error {
	_, err := os.Stat(assetSocket)
	bridge := err == nil
	rows, err := h.repo.AssetsForMaintenance(time.Now().UTC(), assetColdSize)
	if err != nil {
		return err
	}
	var last error
	for _, a := range rows {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if !validWorkbenchAttachmentID(a.ID) {
			continue
		}
		if a.Status == "expired" {
			if a.Cloud {
				if err = transferAsset(ctx, a, "DEL"); err != nil {
					last = err
					continue
				}
			}
			if err = os.Remove(assetPath(a.ID)); err != nil && !os.IsNotExist(err) {
				last = err
				continue
			}
			h.repo.FinishAssetMaintenance(a)
		} else if bridge {
			if err = transferAsset(ctx, a, "PUT"); err != nil {
				last = err
				continue
			}
			if h.repo.FinishAssetMaintenance(a) {
				if err = os.Remove(assetPath(a.ID)); err != nil {
					last = err
				}
			}
		}
	}
	return last
}

// ServeContent probes file length before starting the requested range. Delay
// the remote stream until the first read and never fetch on a list request.
type cloudAsset struct {
	ctx    context.Context
	a      repo.ProjectAsset
	pos    int64
	stream net.Conn
	stop   func() bool
}

func (f *cloudAsset) Close() error {
	if f.stream == nil {
		return nil
	}
	f.stop()
	err := f.stream.Close()
	f.stream = nil
	return err
}
func (f *cloudAsset) Seek(off int64, whence int) (int64, error) {
	switch whence {
	case io.SeekStart:
	case io.SeekCurrent:
		off += f.pos
	case io.SeekEnd:
		off += f.a.Size
	default:
		return 0, os.ErrInvalid
	}
	if off < 0 {
		return 0, os.ErrInvalid
	}
	if off != f.pos {
		f.Close()
		f.pos = off
	}
	return off, nil
}
func (f *cloudAsset) Read(b []byte) (int, error) {
	if f.pos >= f.a.Size {
		return 0, io.EOF
	}
	if f.stream == nil {
		c, err := assetConn(f.ctx, f.a, "GET", f.pos)
		if err != nil {
			return 0, err
		}
		f.stream = c
		f.stop = context.AfterFunc(f.ctx, func() { c.Close() })
		if err = assetAck(c, "OK"); err != nil {
			f.Close()
			return 0, err
		}
	}
	n, err := f.stream.Read(b[:min(int64(len(b)), f.a.Size-f.pos)])
	f.pos += int64(n)
	return n, err
}
func openAsset(ctx context.Context, a repo.ProjectAsset) (io.ReadSeekCloser, error) {
	if !validWorkbenchAttachmentID(a.ID) {
		return nil, os.ErrInvalid
	}
	if a.Cloud {
		return &cloudAsset{ctx: ctx, a: a}, nil
	}
	return os.Open(assetPath(a.ID))
}
