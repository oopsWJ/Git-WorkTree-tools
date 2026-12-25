package config_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/oopsWJ/Git-WorkTree-tools/internal/config"
)

func TestLoadConfigFromLegacyInstallation(t *testing.T) {
	home := t.TempDir()
	path := filepath.Join(home, "config.json")
	data := "\ufeff" + `// 全局
{
  "branchPrefix": "", "syncDirs":[".shared","docs","./DOCS/local",".codegraph"], "syncFiles":[],
  "hookArgs":{"on-delete":{"custom.ps1":{"url":"https://example.com//path","p":"\\\"//literal"}}},
  "projects":{"D:/test":{"on-create":[],"on-delete":["archive-docs.ps1","cleanup.ps1"],"hookArgs":{
      "on-delete":{"backup-files.ps1":[{"Source":"reports"},{"Source":"extra"}]}
  }}}
}`
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(home, "D:/test")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Base != "master" || cfg.Prefix != "" || len(cfg.SyncFiles) != 0 || len(cfg.SyncDirs) != 1 || cfg.SyncDirs[0] != ".shared" {
		t.Fatalf("错误的配置合并结果 %+v", cfg)
	}
	if cfg.Enabled(config.Create, "sync-config.ps1") || !cfg.Enabled(config.Delete, "backup-files.ps1") {
		t.Fatal("清单失效")
	}
	args := cfg.Arguments[config.Delete]
	if len(args["backup-files.ps1"]) != 2 || args["custom.ps1"][0]["url"] != "https://example.com//path" {
		t.Fatal(args)
	}
	other, err := config.Load(home, "D:/other")
	if err != nil {
		t.Fatal(err)
	}
	if len(other.Arguments[config.Delete]["backup-files.ps1"]) != 1 || !other.Enabled(config.Create, "sync-config.ps1") {
		t.Fatalf("默认参数丢失 %+v", other)
	}
}

func TestSaveSelectionPreservesUnknownSettings(t *testing.T) {
	home := t.TempDir()
	path := filepath.Join(home, "config.json")
	src := `// test
{"other":{"id":99999999999999999},"projects":{"D:/app":{"name":"c","on-create":"all","localDirs":["drafts"]},"D:/x":{"note":"safe"}}}`
	if err := os.WriteFile(path, []byte(src), 0600); err != nil {
		t.Fatal(err)
	}
	before, err := config.Load(home, "D:/app")
	if err != nil {
		t.Fatal(err)
	}
	if err := before.SaveSelections(home, "D:/app", map[string]config.Selection{config.Delete: {}}); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(home, "D:/app")
	if err != nil || cfg.FirstCreate || cfg.Enabled(config.Delete, "cleanup.ps1") || !cfg.Enabled(config.Create, "new.ps1") || cfg.LocalDirs[0] != "drafts" {
		t.Fatalf("%+v %v", cfg, err)
	}
	data, err := os.ReadFile(path)
	var stored struct {
		Other    struct{ ID int64 }
		Projects map[string]struct{ Name, Note string }
	}
	if err != nil || json.Unmarshal(data, &stored) != nil || stored.Other.ID != 99999999999999999 || stored.Projects["D:/x"].Note != "safe" || stored.Projects["D:/app"].Name != "c" {
		t.Fatal(string(data), err)
	}
	if err := cfg.SaveSelections(home, "D:/app", map[string]config.Selection{config.Delete: nil}); err != nil {
		t.Fatal(err)
	}
	cfg, err = config.Load(home, "D:/app")
	if err != nil || !cfg.Enabled(config.Delete, "future.ps1") {
		t.Fatal(cfg, err)
	}
}

func TestProtectionDefaultsAndOverrides(t *testing.T) {
	home := t.TempDir()
	path := filepath.Join(home, "config.json")
	load := func(root string) config.Config {
		t.Helper()
		cfg, err := config.Load(home, root)
		if err != nil {
			t.Fatal(err)
		}
		return cfg
	}
	write := func(data string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	defaults := load("repo")
	for _, branch := range []string{"dev", "TEST", "uat"} {
		if !defaults.Protected("custom", branch, "") {
			t.Fatal(branch)
		}
	}
	if defaults.Protected("dev-tools", "feature/dev", "") {
		t.Fatal("误保护普通分支")
	}
	target := filepath.Join(home, "other")
	quoted, _ := json.Marshal(filepath.ToSlash(target))
	write(`{"protectedWorktrees":["staging",` + string(quoted) + `],"projects":{"repo":{"protectedWorktrees":[]}}}`)
	global, local := load("else"), load("repo")
	if !global.Protected("staging", "feature/x", "") || !global.Protected("custom", "x", target) || local.Protected("staging", "dev", target) {
		t.Fatal(global, local)
	}
	for _, invalid := range []string{`null`, `[null]`, `["  dev"]`, `"dev"`} {
		write(`{"protectedWorktrees":` + invalid + `}`)
		if _, err := config.Load(home, "repo"); err == nil {
			t.Fatal(invalid)
		}
	}
}
