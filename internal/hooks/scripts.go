package hooks

import (
	"bytes"
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"sort"
	"strings"

	"github.com/oopsWJ/Git-WorkTree-tools/internal/config"
)

//go:embed invoke.ps1
var invokeScript string

// 仅识别旧安装中未修改的出厂脚本。相同文件名的用户定制仍交给 PowerShell。
var originals = map[string]map[string]string{
	config.Create: {
		"sync-config.ps1":    "534267b672ce9776382fbf618e8c008f2191fce6538ae731fb00a3c6677fd2a3",
		"init-codegraph.ps1": "28fb71416aac2e42f46fa7a43323753a923413644c525bc48fa5b6ab0111e85b",
	},
	config.Delete: {
		"backup-files.ps1": "e8811b10bdd1ab4081bf8c0fae4be3b8dbf6b46b9c84430d7bfd9eaea0f48d8d",
		"cleanup.ps1":      "41e640817901958db31ed006cc1b14a37fd1419ee2952debbc6db647e4b335a4",
	},
}

type Script struct {
	Name    string `json:"name"`
	Path    string `json:"path,omitempty"`
	Project bool   `json:"project"`
	Enabled bool   `json:"enabled"`
}

func (r Runner) Scripts(stage string) ([]Script, error) {
	var result []Script
	for _, dir := range []struct {
		root    string
		project bool
	}{{r.Home, false}, {filepath.Join(r.Repo.Root, ".gwt"), true}} {
		folder := filepath.Join(dir.root, "hooks", stage)
		list, err := os.ReadDir(folder)
		if err != nil && !os.IsNotExist(err) {
			return nil, err
		}
		scripts := map[string]Script{}
		if !dir.project {
			for name := range originals[stage] {
				scripts[name] = Script{Name: name, Enabled: r.Config.Enabled(stage, name)}
			}
		}
		for _, file := range list {
			if file.IsDir() || !strings.EqualFold(filepath.Ext(file.Name()), ".ps1") {
				continue
			}
			name := strings.ToLower(file.Name())
			path := filepath.Join(folder, file.Name())
			if hash, ok := originals[stage][name]; ok && !dir.project {
				b, err := os.ReadFile(path)
				if err != nil {
					return nil, err
				}
				normalized := strings.ReplaceAll(strings.TrimPrefix(string(b), "\ufeff"), "\r\n", "\n")
				if fmt.Sprintf("%x", sha256.Sum256([]byte(normalized))) == hash {
					continue
				}
			}
			scripts[name] = Script{Name: file.Name(), Path: path, Project: dir.project, Enabled: dir.project || r.Config.Enabled(stage, name)}
		}
		keys := make([]string, 0, len(scripts))
		for name := range scripts {
			keys = append(keys, name)
		}
		slices.Sort(keys)
		for _, key := range keys {
			result = append(result, scripts[key])
		}
	}
	if stage == config.Create {
		sort.SliceStable(result, func(i, j int) bool {
			return !strings.EqualFold(result[i].Name, "init-codegraph.ps1") && strings.EqualFold(result[j].Name, "init-codegraph.ps1")
		})
	}
	return result, nil
}

var token = regexp.MustCompile(`\$\{([^}]*)\}`)

func lookup(values map[string]any, name string) (any, bool) {
	for k, v := range values {
		if strings.EqualFold(k, name) {
			return v, true
		}
	}
	return nil, false
}

func expand(value any, vars map[string]any) (any, error) {
	switch v := value.(type) {
	case []any:
		items := make([]any, len(v))
		for i, item := range v {
			val, err := expand(item, vars)
			if err != nil {
				return nil, err
			}
			items[i] = val
		}
		return items, nil
	case string:
		if match := token.FindStringSubmatch(v); match != nil && match[0] == v {
			if val, ok := lookup(vars, match[1]); ok {
				return val, nil
			}
		}
		var err error
		out := token.ReplaceAllStringFunc(v, func(s string) string {
			raw, ok := lookup(vars, s[2:len(s)-1])
			if !ok {
				err = fmt.Errorf("未知 hook 变量 %s", s)
				return s
			}
			text, ok := raw.(string)
			if !ok {
				err = fmt.Errorf("不能将数组 %s 拼入字符串", s)
			}
			return text
		})
		return out, err
	case bool, float64:
		return v, nil
	default:
		return nil, fmt.Errorf("不支持的 hook 参数类型 %T", value)
	}
}

func bind(call config.Parameters, vars map[string]any) (map[string]any, error) {
	params := map[string]any{}
	for key, value := range call {
		if _, ok := lookup(vars, key); ok {
			return nil, fmt.Errorf("不能覆盖 hook 上下文 %s", key)
		}
		if _, ok := lookup(params, key); ok {
			return nil, fmt.Errorf("重复参数 %s", key)
		}
		v, err := expand(value, vars)
		if err != nil {
			return nil, err
		}
		params[key] = v
	}
	return params, nil
}

func (r Runner) powerShell(ctx context.Context, path string, vars, params map[string]any) (string, error) {
	name := "pwsh"
	if runtime.GOOS == "windows" {
		name = "powershell.exe"
	}
	data, err := json.Marshal(map[string]any{"path": path, "context": vars, "params": params})
	if err != nil {
		return "", err
	}
	cmd := exec.CommandContext(ctx, name, "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-Command", invokeScript)
	cmd.Dir = r.Repo.Cwd
	cmd.Stdin = bytes.NewReader(data)
	output, err := cmd.CombinedOutput()
	text := strings.TrimSpace(string(output))
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		err = fmt.Errorf("退出码 %d %s", exit.ExitCode(), text)
	}
	return text, err
}
