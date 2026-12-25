package cli_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPathReturnsOneExistingDirectory(t *testing.T) {
	f := project(t)
	f.configure(t, `{"on-create":[]}`)
	run(t, "create", "价格")
	root, err := filepath.EvalSymlinks(f.repo)
	if err != nil {
		t.Fatal(err)
	}
	tree, err := filepath.EvalSymlinks(f.tree("价格"))
	if err != nil {
		t.Fatal(err)
	}
	for arg, want := range map[string]string{"价格": tree, "feature/价格": tree, tree: tree, "--main": root} {
		out, diag, err := command(t, "path", arg)
		if err != nil || out != want+"\n" || diag != "" {
			t.Fatalf("%q 返回 %q，诊断 %q %v", arg, out, diag, err)
		}
	}
	var w struct{ Path string }
	if err := json.Unmarshal([]byte(run(t, "path", "价格", "--json")), &w); err != nil || w.Path != tree {
		t.Fatal(w, err)
	}
	for _, args := range [][]string{{"path"}, {"path", "unknown"}, {"path", "other/价格"}, {"path", "--main", "价格"}} {
		if out, _, err := command(t, args...); err == nil || out != "" {
			t.Fatalf("%v 输出 %q %v", args, out, err)
		}
	}
	if err := os.Rename(tree, tree+"-moved"); err != nil {
		t.Fatal(err)
	}
	if out, _, err := command(t, "path", "价格"); err == nil || strings.TrimSpace(out) != "" {
		t.Fatal("失效的工作区不能用于跳转", out, err)
	}
}
