//go:build linux

package main

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

var badArchive = errors.New("无效或过大的源码包，暂不支持链接文件")

func unpack(dst string, src io.Reader) error {
	z, err := gzip.NewReader(src)
	if err != nil {
		return badArchive
	}
	defer z.Close()
	t := tar.NewReader(z)
	var total int64
	for n := 0; n < 30000; n++ {
		f, err := t.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return badArchive
		}
		if f.Typeflag == tar.TypeXGlobalHeader {
			continue
		}
		prefix, name, ok := strings.Cut(f.Name, "/")
		if !ok || prefix == "" || prefix == ".." || prefix == "." {
			return badArchive
		}
		if f.Typeflag == tar.TypeDir {
			continue
		}
		total += f.Size
		if f.Typeflag != tar.TypeReg || !filepath.IsLocal(name) || path.Clean(name) != name || total > 256<<20 {
			return badArchive
		}
		skip := false
		for _, part := range strings.Split(name, "/") {
			if part == ".git" || part == "node_modules" || part == ".npmrc" || strings.HasPrefix(part, ".env") {
				skip = true
			}
		}
		if skip {
			continue
		}
		dest := filepath.Join(dst, name)
		if os.MkdirAll(filepath.Dir(dest), 0755) != nil {
			return badArchive
		}
		out, err := os.OpenFile(dest, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644|os.FileMode(f.Mode&0111))
		if err != nil {
			return badArchive
		}
		_, err = io.Copy(out, t)
		out.Close()
		if err != nil {
			return badArchive
		}
	}
	return badArchive
}

// Fetch only pinned npm tarballs. Neither the installer nor project scripts get
// network access, host credentials, a Docker socket or a writable host tree.
var npmPath = regexp.MustCompile(`^/(@[a-zA-Z0-9_.-]+/)?[a-zA-Z0-9_.-]+/-/[a-zA-Z0-9_.+-]+\.tgz$`)
var npmClient = &http.Client{Timeout: 45 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

func prepareLock(ctx context.Context, root, cache string) error {
	badLock := errors.New("需要 npm v2/v3 package-lock.json，仅支持公共 npm 仓库的完整性锁定包")
	if _, err := os.Stat(root + "/package.json"); err != nil {
		return errors.New("项目目录缺少 package.json")
	}
	if _, err := os.Stat(root + "/npm-shrinkwrap.json"); err == nil {
		return badLock
	}
	raw, err := os.ReadFile(root + "/package-lock.json")
	if err != nil || len(raw) > 12<<20 {
		return badLock
	}
	var lock map[string]any
	if json.Unmarshal(raw, &lock) != nil {
		return badLock
	}
	packages, ok := lock["packages"].(map[string]any)
	if !ok || len(packages) > 3000 {
		return badLock
	}
	delete(lock, "dependencies")
	lock["lockfileVersion"] = 3
	downloads := map[string]string{}
	for key, item := range packages {
		if key == "" {
			continue
		}
		pkg, ok := item.(map[string]any)
		if !ok {
			return badLock
		}
		addr, _ := pkg["resolved"].(string)
		if pkg["link"] == true {
			if !filepath.IsLocal(addr) || addr == "." || path.Clean(addr) != addr || packages[addr] == nil {
				return badLock
			}
			continue
		}
		if !strings.Contains("/"+key, "/node_modules/") && addr == "" && filepath.IsLocal(key) && path.Clean(key) == key {
			continue
		}
		integrity, _ := pkg["integrity"].(string)
		u, err := url.Parse(addr)
		if err != nil || u.Scheme != "https" || u.Host != "registry.npmjs.org" || u.User != nil || u.RawQuery != "" || u.RawPath != "" || u.Fragment != "" || !npmPath.MatchString(u.Path) || !strings.HasPrefix(integrity, "sha512-") {
			return badLock
		}
		if pkg["os"] != nil && pkg["optional"] == true {
			if osList, ok := pkg["os"].([]any); ok && len(osList) == 1 && osList[0] != "linux" {
				continue
			}
		}
		if downloads[addr] == "" {
			downloads[addr] = strconv.Itoa(len(downloads)) + ".tgz"
		}
		pkg["resolved"] = "file:///packages/" + downloads[addr]
	}
	if err := fetchPackages(ctx, cache, downloads); err != nil {
		return err
	}
	raw, err = json.Marshal(lock)
	if err != nil {
		return badLock
	}
	return os.WriteFile(root+"/package-lock.json", raw, 0644)
}

func fetchPackages(ctx context.Context, cache string, downloads map[string]string) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var wg sync.WaitGroup
	slots := make(chan struct{}, 8)
	for addr, name := range downloads {
		if ctx.Err() != nil {
			break
		}
		slots <- struct{}{}
		wg.Add(1)
		go func() {
			defer func() { <-slots; wg.Done() }()
			req, _ := http.NewRequestWithContext(ctx, "GET", addr, nil)
			res, err := npmClient.Do(req)
			if err != nil {
				cancel()
				return
			}
			defer res.Body.Close()
			if res.StatusCode != 200 {
				cancel()
				return
			}
			f, err := os.Create(cache + "/" + name)
			if err != nil {
				cancel()
				return
			}
			size, err := io.Copy(f, io.LimitReader(res.Body, 96<<20))
			f.Close()
			if err != nil || size >= 96<<20 {
				cancel()
			}
		}()
	}
	wg.Wait()
	if ctx.Err() != nil {
		return errors.New("下载 npm 依赖失败，检查锁文件或构建空间")
	}
	return nil
}
