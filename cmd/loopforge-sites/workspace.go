//go:build linux

package main

import (
	"context"
	"crypto/sha512"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/goccy/go-yaml"
	"os"
	"path"
	"strings"
)

//go:embed workspace.sh
var workspaceScript string

func buildPlan(ctx context.Context, src, root, cache string, mono bool) (string, error) {
	if _, err := os.Stat(path.Join(src, root, "package.json")); err != nil {
		return "", errors.New("项目目录缺少 package.json")
	}
	if mono {
		if _, err := os.Stat(src + "/pnpm-lock.yaml"); err == nil {
			return "pnpm", preparePNPM(ctx, src, cache)
		}
		if _, err := os.Stat(src + "/package-lock.json"); err == nil {
			return "npm-workspace", prepareLock(ctx, src, cache)
		}
	}
	return "npm", prepareLock(ctx, path.Join(src, root), cache)
}

const pnpmURL = "https://registry.npmjs.org/pnpm/-/pnpm-10.28.2.tgz"
const pnpmSRI = "QYcvA3rSL3NI47Heu69+hnz9RI8nJtnPdMCPGVB8MdLI56EVJbmD/rwt9kC1Q43uYCPrsfhO1DzC1lTSvDJiZA=="

func preparePNPM(ctx context.Context, src, cache string) error {
	var lock struct {
		Version  string `yaml:"lockfileVersion"`
		Packages map[string]struct {
			Resolution struct {
				Integrity string `yaml:"integrity"`
				Tarball   string `yaml:"tarball"`
			} `yaml:"resolution"`
			OS  []string `yaml:"os"`
			CPU []string `yaml:"cpu"`
		} `yaml:"packages"`
	}
	bad := errors.New("需要 pnpm v9 锁文件与公共 npm 仓库的 sha512 锁定包")
	raw, err := os.ReadFile(src + "/pnpm-lock.yaml")
	if err != nil || len(raw) > 6<<20 || yaml.Unmarshal(raw, &lock) != nil || !strings.HasPrefix(lock.Version, "9.") || len(lock.Packages) > 3000 {
		return bad
	}
	downloads := map[string]string{pnpmURL: "pnpm.tgz"}
	routes := map[string]string{}
	for spec, pkg := range lock.Packages {
		if len(pkg.OS) == 1 && pkg.OS[0] != "linux" || len(pkg.CPU) == 1 && pkg.CPU[0] != "x64" {
			continue
		}
		idx := strings.LastIndexByte(spec, '@')
		if idx < 1 || pkg.Resolution.Tarball != "" || !strings.HasPrefix(pkg.Resolution.Integrity, "sha512-") {
			return bad
		}
		name, ver := spec[:idx], spec[idx+1:]
		uri := "/" + name + "/-/" + path.Base(name) + "-" + ver + ".tgz"
		if !npmPath.MatchString(uri) {
			return bad
		}
		file := fmt.Sprintf("%d.tgz", len(routes))
		routes[uri] = file
		downloads["https://registry.npmjs.org"+uri] = file
	}
	if err := fetchPackages(ctx, cache, downloads); err != nil {
		return err
	}
	payload, err := os.ReadFile(cache + "/pnpm.tgz")
	if err != nil {
		return err
	}
	sum := sha512.Sum512(payload)
	if base64.StdEncoding.EncodeToString(sum[:]) != pnpmSRI {
		return errors.New("pnpm 工具完整性检查失败")
	}
	b, _ := json.Marshal(routes)
	return os.WriteFile(cache+"/registry.json", b, 0644)
}
