package hooks_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/oopsWJ/Git-WorkTree-tools/internal/config"
	"github.com/oopsWJ/Git-WorkTree-tools/internal/gitrepo"
	"github.com/oopsWJ/Git-WorkTree-tools/internal/hooks"
)

func TestTypedArgumentsAndFailClosed(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows PowerShell 5.1")
	}
	dir := t.TempDir()
	root, tree, home := filepath.Join(dir, "演示 [二] & test"), filepath.Join(dir, "alpha"), filepath.Join(dir, "home")
	create := filepath.Join(root, ".gwt", "hooks", "on-create")
	del := filepath.Join(home, "hooks", "on-delete")
	for _, p := range []string{create, del, tree} {
		if err := os.MkdirAll(p, 0755); err != nil {
			t.Fatal(err)
		}
	}
	put := func(path, text string) {
		t.Helper()
		if err := os.WriteFile(path, []byte("\ufeff"+text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	put(filepath.Join(create, "run me.ps1"), `[CmdletBinding()]
param([string]$Source, [string[]]$Tags, [bool]$Enabled, [int]$Count, [string[]]$SyncDirs)
@{value=$Source;tags=$Tags;flag=$Enabled;num=$Count;sync=$SyncDirs;ctx="$mainRepoPath|$stage|$action|$worktreeBranch"} | ConvertTo-Json | Set-Content -LiteralPath "$WorktreePath\context.json" -Encoding UTF8`)
	put(filepath.Join(del, "a-guard.ps1"), "exit 7")
	put(filepath.Join(home, "config.json"), `{"projects":{`+quoted(filepath.ToSlash(root))+`:{"on-create":[]}},"syncDirs":[".shared"],"hookArgs":{"on-create":{"run me.ps1":{
"Source":"${mainProjectPath}/源","Tags":["${projectName}","https://example.invalid//files","$(throw \"literal\")"],"Enabled":false,"Count":42}}}}`)
	cfg, err := config.Load(home, root)
	if err != nil {
		t.Fatal(err)
	}
	runner := hooks.Runner{Home: home, Repo: gitrepo.Repo{Root: root, Cwd: root}, Config: cfg}
	wt := gitrepo.Worktree{Path: tree, Name: "alpha", Branch: "feature/alpha"}
	result, err := runner.Run(t.Context(), wt, config.Create)
	if err != nil || len(result.Warnings) > 0 {
		t.Fatal(result, err)
	}
	data, err := os.ReadFile(filepath.Join(tree, "context.json"))
	if err != nil {
		t.Fatal(err)
	}
	var v struct {
		Value, Ctx string
		Num        int
		Flag       bool
		Sync, Tags []string
	}
	err = json.Unmarshal(bytes.TrimPrefix(data, []byte{0xef, 0xbb, 0xbf}), &v)
	if err != nil || v.Value != root+"/源" || v.Ctx != root+"|on-create|create|feature/alpha" || v.Num != 42 || v.Flag || len(v.Sync) != 1 || len(v.Tags) != 3 || v.Tags[2] != `$(throw "literal")` {
		t.Fatal(string(data), err)
	}
	result, err = runner.Run(t.Context(), wt, config.Delete)
	if err == nil || !strings.Contains(err.Error(), "退出码 7") {
		t.Fatal(result, err)
	}
}

func quoted(s string) string { b, _ := json.Marshal(s); return string(b) }
