package runtime

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPlatformAgyUnifiedLogin(t *testing.T) {
	home := t.TempDir()
	t.Setenv("LOOPFORGE_PLATFORM_AGY_HOME", home)
	dir := filepath.Join(home, ".gemini", "antigravity-cli")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	put := func(name, data string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	check := func() {
		t.Helper()
		data, err := platformAgySession()
		if err != nil {
			t.Fatal(err)
		}
		login, err := parseAntigravityLogin(data)
		if err != nil || login.Token.Access != "new-access" || login.Token.Refresh != "platform-managed" || login.Email != "" || strings.Contains(string(data), "original-refresh") {
			t.Fatal("invalid platform session")
		}
	}
	expired := strings.Replace(agyOriginalLogin, "2026-11", "2000-11", 1)
	put(antigravityTokenFile, expired)
	t.Setenv("PATH", home)
	putScript := filepath.Join(home, "agy")
	if err := os.WriteFile(putScript, []byte("#!/bin/sh\n[ \"$1\" = usage ] || exit 1\nprintf '%s' '"+agyRefreshedLogin+"' > .gemini/antigravity-cli/"+antigravityUnifiedTokenFile+"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	check()
	if err := os.Remove(putScript); err != nil {
		t.Fatal(err)
	}
	check()
	if err := os.Remove(filepath.Join(dir, antigravityTokenFile)); err != nil {
		t.Fatal(err)
	}
	check()
	put(antigravityTokenFile, agyRefreshedLogin)
	put(antigravityUnifiedTokenFile, expired)
	check()
	put(antigravityUnifiedTokenFile, strings.Replace(agyRefreshedLogin, "owner@", "another@", 1))
	if _, err := platformAgySession(); err == nil {
		t.Fatal("accepted mismatched platform logins")
	}
}

func TestPlatformAgyIsolatedLoginCleanup(t *testing.T) {
	home, root := t.TempDir(), t.TempDir()
	t.Setenv("LOOPFORGE_PLATFORM_AGY_HOME", home)
	login, _ := runnerLoginSpec(AgentCLIAntigravity)
	host := filepath.Join(home, login.dir)
	temp := filepath.Join(root, "home", login.dir)
	for _, dir := range []string{host, temp} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, antigravityUnifiedTokenFile), []byte(agyRefreshedLogin), 0600); err != nil {
			t.Fatal(err)
		}
	}
	cleanup, _, err := prepareConversationRunnerLogin(root, login, true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(temp, antigravityUnifiedTokenFile)); !os.IsNotExist(err) {
		t.Fatal("stale login retained")
	}
	for _, name := range []string{antigravityUnifiedTokenFile, antigravityUnifiedTokenFile + "-session"} {
		if err := os.WriteFile(filepath.Join(temp, name), []byte("sandbox"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := cleanup(); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{login.file, antigravityUnifiedTokenFile, antigravityUnifiedTokenFile + "-session"} {
		if _, err := os.Stat(filepath.Join(temp, name)); !os.IsNotExist(err) {
			t.Fatal("sandbox credential retained")
		}
	}
	if data, err := os.ReadFile(filepath.Join(host, antigravityUnifiedTokenFile)); err != nil || string(data) != agyRefreshedLogin {
		t.Fatal("shared login changed")
	}
}
