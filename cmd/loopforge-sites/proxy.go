//go:build linux

package main

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"runtime"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

// Create only the TCP socket in the application's private network namespace.
// Never dial a user-supplied address, publish a port or join the platform network.
func appSocket(pid string) (net.Conn, error) {
	if n, err := strconv.Atoi(pid); err != nil || n < 2 {
		return nil, errors.New("app stopped")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	here, err := os.Open("/proc/thread-self/ns/net")
	if err != nil {
		return nil, err
	}
	defer here.Close()
	target, err := os.Open("/proc/" + pid + "/ns/net")
	if err != nil {
		return nil, err
	}
	defer target.Close()
	a, ae := here.Stat()
	b, be := target.Stat()
	if ae != nil || be != nil || os.SameFile(a, b) {
		return nil, errors.New("invalid netns")
	}
	if err = unix.Setns(int(target.Fd()), unix.CLONE_NEWNET); err != nil {
		return nil, err
	}
	fd, err := unix.Socket(unix.AF_INET, unix.SOCK_STREAM|unix.SOCK_CLOEXEC, 0)
	if unix.Setns(int(here.Fd()), unix.CLONE_NEWNET) != nil {
		os.Exit(1)
	}
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(fd), "app")
	defer f.Close()
	unix.SetsockoptTimeval(fd, unix.SOL_SOCKET, unix.SO_SNDTIMEO, &unix.Timeval{Sec: 2})
	if err = unix.Connect(fd, &unix.SockaddrInet4{Port: 3000, Addr: [4]byte{127, 0, 0, 1}}); err != nil {
		return nil, err
	}
	return net.FileConn(f)
}
func transport(id string) *http.Transport {
	return &http.Transport{MaxConnsPerHost: 48, IdleConnTimeout: 30 * time.Second, ResponseHeaderTimeout: 60 * time.Second, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		// Re-read on reconnect after a Docker restart.
		pid, err := docker(ctx, "inspect", "-f", "{{.State.Pid}}", "lf-site-"+id)
		if err != nil {
			return nil, err
		}
		return appSocket(pid)
	}}
}
func healthy(ctx context.Context, id, host, path string) bool {
	tr := transport(id)
	defer tr.CloseIdleConnections()
	client := http.Client{Transport: tr, Timeout: 3 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	for i := 0; i < 30 && ctx.Err() == nil; i++ {
		req, err := http.NewRequestWithContext(ctx, "GET", "http://"+host+path, nil)
		if err != nil {
			return false
		}
		resp, err := client.Do(req)
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode >= 200 && resp.StatusCode < 400 {
				return true
			}
		}
		time.Sleep(time.Second)
	}
	return false
}
func proxyFor(id string) *httputil.ReverseProxy {
	return &httputil.ReverseProxy{Transport: transport(id), Rewrite: func(p *httputil.ProxyRequest) {
		p.SetURL(&url.URL{Scheme: "http", Host: "127.0.0.1:3000"})
		p.Out.Host = p.In.Host
		p.SetXForwarded()
		p.Out.Header.Set("X-Forwarded-Proto", "https")
		p.Out.Header.Del("Cf-Access-Jwt-Assertion")
	}}
}
func serveApp(w http.ResponseWriter, r *http.Request) {
	host, _, err := net.SplitHostPort(r.Host)
	if err != nil {
		host = r.Host
	}
	sites.RLock()
	app := sites.byHost[strings.ToLower(host)]
	sites.RUnlock()
	if app == nil {
		http.NotFound(w, r)
		return
	}
	app.ServeHTTP(w, r)
}
