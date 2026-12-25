//go:build linux

// LoopForge's optional Linux Node host. Its control API is Unix-only.
package main

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"golang.org/x/sys/unix"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

//go:embed static.cjs
var staticServer string

const base = "/var/lib/loopforge-sites"
const socket = "/run/loopforge-checkpoints/sites.sock"
const image = "node:22-bookworm-slim"

var jobID = regexp.MustCompile(`^[A-Z2-7]{26}$`)
var slotID = regexp.MustCompile(`^lf-[a-f0-9]{20}$`)
var subdir = regexp.MustCompile(`^[a-zA-Z0-9_-][a-zA-Z0-9_./-]{0,127}$`)
var checkPath = regexp.MustCompile(`^/[a-zA-Z0-9_./-]{0,150}$`)
var sites = struct {
	sync.RWMutex
	byHost map[string]http.Handler
	slots  map[string]string
}{byHost: map[string]http.Handler{}, slots: map[string]string{}}
var buildLock = make(chan struct{}, 1)
var bindings = map[string]string{}

func hostname(slot string) string {
	if name := bindings[slot]; name != "" {
		return name
	}
	if suffix := os.Getenv("SITES_SUFFIX"); suffix != "" {
		return slot + "." + suffix
	}
	return slot + ".localhost"
}
func docker(ctx context.Context, args ...string) (string, error) {
	b, err := exec.CommandContext(ctx, "docker", args...).Output()
	return strings.TrimSpace(string(b)), err
}
func cleanup(id string) {
	if !jobID.MatchString(id) {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	docker(ctx, "rm", "-f", "lf-build-"+id)
	docker(ctx, "rm", "-f", "lf-site-"+id)
	os.RemoveAll(base + "/" + id)
}
func setRoute(slot, id string) {
	sites.Lock()
	defer sites.Unlock()
	host := hostname(slot)
	if id == "" {
		delete(sites.slots, slot)
		delete(sites.byHost, host)
		return
	}
	sites.slots[slot] = id
	sites.byHost[host] = proxyFor(id)
}
func saveRoute(slot, id string) error {
	file := base + "/" + slot + ".route"
	if err := os.WriteFile(file+".tmp", []byte(id), 0600); err != nil {
		return err
	}
	if err := os.Rename(file+".tmp", file); err != nil {
		return err
	}
	setRoute(slot, id)
	return nil
}
func control(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	slot, id := q.Get("slot"), q.Get("id")
	if !slotID.MatchString(slot) {
		http.Error(w, "无效站点", 400)
		return
	}
	sites.RLock()
	old, count := sites.slots[slot], len(sites.slots)
	sites.RUnlock()
	if r.Method == "GET" && r.URL.Path == "/info" {
		json.NewEncoder(w).Encode(map[string]string{"host": hostname(slot), "active": old})
		return
	}
	if r.Method != "POST" || !jobID.MatchString(id) {
		http.Error(w, "无效操作", 400)
		return
	}
	select {
	case buildLock <- struct{}{}:
		defer func() { <-buildLock }()
	default:
		http.Error(w, "已有其他构建，请稍后重试", 409)
		return
	}
	sites.RLock()
	current := sites.slots[slot]
	sites.RUnlock()
	if current != old || q.Get("previous") != old || old == id {
		http.Error(w, "站点当前版本不符，请核对状态", 409)
		return
	}
	if r.URL.Path == "/stop" {
		if saveRoute(slot, "") != nil {
			http.Error(w, "保存失败", 500)
			return
		}
		cleanup(old)
		w.WriteHeader(204)
		return
	}
	if r.URL.Path != "/deploy" || count >= 8 && old == "" {
		http.Error(w, "站点数量达到上限", 400)
		return
	}
	if err := deploy(r, slot, id); err != nil {
		log.Printf("build %s: %v", id, err)
		http.Error(w, err.Error(), 422)
		return
	}
	cleanup(old)
	w.WriteHeader(204)
}
func deploy(r *http.Request, slot, id string) error {
	q := r.URL.Query()
	output := q.Get("output")
	if output != "" && (!subdir.MatchString(output) || filepath.Clean(output) != output) {
		return errors.New("静态输出目录无效")
	}
	root, health := q.Get("root"), q.Get("health")
	if root != "" && (!subdir.MatchString(root) || filepath.Clean(root) != root) || !checkPath.MatchString(health) {
		return errors.New("项目目录或健康检查路径无效")
	}
	path := base + "/" + id
	var fs unix.Statfs_t
	if unix.Statfs(base, &fs) != nil || fs.Bavail*uint64(fs.Bsize) < 5<<30 {
		return errors.New("剩余空间不足 5 GiB")
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Minute)
	defer cancel()
	if os.Mkdir(path, 0700) != nil {
		return errors.New("构建目录不可用")
	}
	done := false
	defer func() {
		if !done {
			cleanup(id)
		}
	}()
	tmp := base + "/scratch"
	if unix.Mount("tmpfs", tmp, "tmpfs", unix.MS_NOSUID|unix.MS_NODEV, "size=1024m,nr_inodes=150000,mode=0755") != nil {
		return errors.New("无法分配临时构建空间")
	}
	defer unix.Unmount(tmp, unix.MNT_DETACH)
	src, packages := tmp+"/app", tmp+"/packages"
	if os.Mkdir(src, 0755) != nil || os.Mkdir(packages, 0755) != nil {
		return errors.New("无法初始化目录")
	}
	if err := unpack(src, http.MaxBytesReader(nil, r.Body, 96<<20)); err != nil {
		return err
	}
	if err := prepareLock(ctx, filepath.Join(src, root), packages); err != nil {
		return err
	}
	if exec.CommandContext(ctx, "chown", "-R", "1000:1000", src).Run() != nil {
		return errors.New("设置构建权限失败")
	}
	common := []string{"run", "--pull=never", "--label", "loopforge.site=" + slot, "--network=none", "--user=1000:1000", "--cap-drop=ALL", "--security-opt=no-new-privileges", "--read-only", "--pids-limit=160", "--cpus=1", "--init", "--log-opt=max-size=1m", "--log-opt=max-file=2", "--tmpfs", "/tmp:rw,nosuid,nodev,size=192m,mode=1777", "-e", "HOME=/tmp", "-e", "npm_config_cache=/tmp/npm", "-w", filepath.Join("/app", root)}
	args := append(common, "--rm", "--name=lf-build-"+id, "--memory=1500m", "-v", src+":/app", "-v", packages+":/packages:ro", image, "sh", "-ec", "npm ci --offline --no-audit --no-fund || exit 41; npm run build --if-present || exit 42")
	cmd := exec.CommandContext(ctx, "docker", args...)
	if err := cmd.Run(); err != nil {
		if cmd.ProcessState != nil {
			switch cmd.ProcessState.ExitCode() {
			case 41:
				return errors.New("npm ci 失败，请核对锁文件和离线依赖")
			case 42:
				return errors.New("npm run build 失败，请检查构建脚本能否离线运行")
			}
		}
		return errors.New("构建容器退出或超时，请检查资源占用")
	}
	if exec.CommandContext(ctx, "cp", "-a", src+"/.", path).Run() != nil {
		return errors.New("保存构建产物失败")
	}
	// User-controlled files are never executed or followed by the host.
	if os.Chmod(path, 0755) != nil {
		return errors.New("保存构建权限失败")
	}
	args = append(common, "-d", "--restart=unless-stopped", "--name=lf-site-"+id, "--memory=384m", "-v", path+":/app:ro", "-e", "NODE_ENV=production", "-e", "HOST=0.0.0.0", "-e", "HOSTNAME=0.0.0.0", "-e", "PORT=3000", image)
	if output == "" {
		args = append(args, "npm", "start")
	} else {
		args = append(args, "node", "-e", staticServer, "--", output)
	}
	if _, err := docker(ctx, args...); err != nil {
		return errors.New("应用容器启动失败")
	}
	if !healthy(ctx, id, hostname(slot), health) {
		return errors.New("健康检查未通过，请检查 npm start、3000 端口及探测路径")
	}
	if ctx.Err() != nil || saveRoute(slot, id) != nil {
		return errors.New("切换版本失败")
	}
	done = true
	return nil
}
func main() {
	if b, err := os.ReadFile("/etc/loopforge-sites.json"); err == nil {
		if json.Unmarshal(b, &bindings) != nil {
			log.Fatal("invalid site bindings")
		}
	}
	if err := os.MkdirAll(base+"/scratch", 0700); err != nil {
		log.Fatal(err)
	}
	unix.Unmount(base+"/scratch", unix.MNT_DETACH)
	files, _ := filepath.Glob(base + "/*.route")
	used := map[string]bool{}
	for _, name := range files {
		raw, err := os.ReadFile(name)
		slot := strings.TrimSuffix(filepath.Base(name), ".route")
		if err != nil || !slotID.MatchString(slot) || len(raw) > 0 && !jobID.Match(raw) {
			log.Fatal("invalid site record")
		}
		if len(raw) > 0 {
			if sites.byHost[hostname(slot)] != nil {
				log.Fatal("duplicate hostname")
			}
			setRoute(slot, string(raw))
			used[string(raw)] = true
		}
	}
	dirs, _ := os.ReadDir(base)
	for _, d := range dirs {
		if d.IsDir() && jobID.MatchString(d.Name()) && !used[d.Name()] {
			cleanup(d.Name())
		}
	}
	os.MkdirAll(filepath.Dir(socket), 0700)
	os.Remove(socket)
	l, err := net.Listen("unix", socket)
	if err != nil {
		log.Fatal(err)
	}
	if err = os.Chmod(socket, 0600); err != nil {
		log.Fatal(err)
	}
	go func() {
		log.Fatal((&http.Server{Addr: "127.0.0.1:8091", ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 60 * time.Second, Handler: http.HandlerFunc(serveApp)}).ListenAndServe())
	}()
	fmt.Println("Node host ready")
	log.Fatal((&http.Server{Handler: http.HandlerFunc(control), ReadTimeout: 12 * time.Minute, ReadHeaderTimeout: 5 * time.Second}).Serve(l))
}
