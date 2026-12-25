// Package config 加载旧版 gwt 用户配置，并解析当前仓库的有效设置。
package config

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
)

//go:embed defaults.json
var defaults []byte

const (
	Create = "on-create"
	Delete = "on-delete"
)

// nil 表示 all，非 nil 空切片表示禁用该阶段全部全局 hook。
type Selection []string

func (s *Selection) UnmarshalJSON(data []byte) error {
	if bytes.Equal(data, []byte(`"all"`)) {
		*s = nil
		return nil
	}
	var names []string
	if err := json.Unmarshal(data, &names); err != nil || names == nil {
		return errors.New("hook 清单必须是 \"all\" 或文件名数组")
	}
	for i, name := range names {
		if !validScript(name) {
			return fmt.Errorf("无效的 hook 名称 %q", name)
		}
		names[i] = strings.ToLower(name)
	}
	*s = names
	return nil
}

type Parameters map[string]any
type Calls []Parameters

func (calls *Calls) UnmarshalJSON(data []byte) error {
	var groups []Parameters
	if len(data) > 0 && data[0] == '{' {
		var params Parameters
		if err := json.Unmarshal(data, &params); err != nil {
			return err
		}
		groups = []Parameters{params}
	} else if err := json.Unmarshal(data, &groups); err != nil {
		return fmt.Errorf("hook 参数应为对象或对象数组: %w", err)
	}
	if len(groups) == 0 || slices.ContainsFunc(groups, func(p Parameters) bool { return p == nil }) {
		return errors.New("hook 参数组不能为空，请用清单禁用脚本")
	}
	*calls = groups
	return nil
}

type arguments map[string]map[string]Calls

type protections []string

func (p *protections) UnmarshalJSON(data []byte) error {
	var entries []string
	if err := json.Unmarshal(data, &entries); err != nil || entries == nil {
		return errors.New("protectedWorktrees 必须是名称、分支或绝对路径的数组")
	}
	for _, entry := range entries {
		if entry == "" || entry != strings.TrimSpace(entry) {
			return fmt.Errorf("无效的 protectedWorktrees 条目 %q", entry)
		}
	}
	*p = entries
	return nil
}

type project struct {
	Protected protections `json:"protectedWorktrees"`
	LocalDirs []string    `json:"localDirs"`
	OnCreate  *Selection  `json:"on-create"`
	OnDelete  Selection   `json:"on-delete"`
	Args      arguments   `json:"hookArgs"`
}
type file struct {
	Protected protections        `json:"protectedWorktrees"`
	Base      string             `json:"defaultBaseBranch"`
	Prefix    string             `json:"branchPrefix"`
	SyncDirs  []string           `json:"syncDirs"`
	SyncFiles []string           `json:"syncFiles"`
	LocalDirs []string           `json:"localDirs"`
	Args      arguments          `json:"hookArgs"`
	Projects  map[string]project `json:"projects"`
}

type Config struct {
	ProtectedWorktrees             []string
	Base, Prefix                   string
	LocalDirs, SyncDirs, SyncFiles []string
	Selection                      map[string]Selection
	Arguments                      arguments
	FirstCreate                    bool
}

// 按完整名称匹配，避免把 feature/dev-tools 这样的普通需求分支当成 dev。
func (c Config) Protected(name, branch, path string) bool {
	for _, entry := range c.ProtectedWorktrees {
		if strings.EqualFold(entry, name) || strings.EqualFold(entry, branch) ||
			(filepath.IsAbs(entry) && projectKey(entry) == projectKey(path)) {
			return true
		}
	}
	return false
}

func (c Config) Enabled(stage, name string) bool {
	names := c.Selection[stage]
	return names == nil || slices.Contains(names, strings.ToLower(name))
}

func Home() (string, error) {
	if home := os.Getenv("GWT_HOME"); home != "" {
		return filepath.Abs(home)
	}
	base, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(base, ".gwt"), nil
}

func projectKey(path string) string {
	v := filepath.ToSlash(filepath.Clean(strings.ReplaceAll(path, `\`, "/")))
	if runtime.GOOS == "windows" {
		// Git 会把形如 USERNA~1 的 Windows 短路径还原为长路径。保留不可访问的旧项目键。
		if strings.Contains(v, "~") {
			if long, err := filepath.EvalSymlinks(filepath.FromSlash(v)); err == nil {
				v = filepath.ToSlash(long)
			}
		}
		return strings.ToLower(v)
	}
	return v
}

func validScript(name string) bool {
	return len(name) > 4 && strings.EqualFold(filepath.Ext(name), ".ps1") && !strings.ContainsAny(name, "\\/:")
}

// 老版支持 UTF-8 BOM 和 // 行注释，不能截断引号内的 URL、转义字符和 UNC 路径。
func parse(data []byte, dest any) error {
	src := bytes.TrimPrefix(data, []byte{0xef, 0xbb, 0xbf})
	quoted := false
	for i := 0; i < len(src); i++ {
		switch {
		case quoted && src[i] == '\\':
			i++
		case src[i] == '"':
			quoted = !quoted
		case !quoted && src[i] == '/' && i+1 < len(src) && src[i+1] == '/':
			for ; i < len(src) && src[i] != '\n' && src[i] != '\r'; i++ {
				src[i] = ' '
			}
		}
	}
	if trimmed := bytes.TrimSpace(src); len(trimmed) == 0 || trimmed[0] != '{' {
		return errors.New("配置必须是 JSON 对象")
	}
	return json.Unmarshal(src, dest)
}

func read(path string, dest any) error {
	b, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := parse(b, dest); err != nil {
		return fmt.Errorf("读取 %s 失败: %w", path, err)
	}
	return nil
}

func Load(home, root string) (Config, error) {
	var src file
	if err := json.Unmarshal(defaults, &src); err != nil {
		return Config{}, err
	}
	cfg := Config{Arguments: make(arguments)}
	if err := cfg.merge(src.Args); err != nil {
		return Config{}, err
	}
	for _, name := range []string{"config.defaults.json", "config.json"} {
		// 逐层合并参数。数组和空前缀直接覆盖，参数以同阶段同脚本为单位替换。
		src.Args = nil
		if err := read(filepath.Join(home, name), &src); err != nil {
			return Config{}, err
		}
		if err := cfg.merge(src.Args); err != nil {
			return Config{}, fmt.Errorf("%s: %w", name, err)
		}
	}
	var p project
	found := false
	for key, entry := range src.Projects {
		if projectKey(key) == projectKey(root) {
			if found {
				return Config{}, fmt.Errorf("重复的项目配置 %s", key)
			}
			found, p = true, entry
		}
	}
	if err := cfg.merge(p.Args); err != nil {
		return Config{}, err
	}
	if p.LocalDirs != nil {
		src.LocalDirs = p.LocalDirs
	}
	cfg.ProtectedWorktrees = src.Protected
	if p.Protected != nil {
		cfg.ProtectedWorktrees = p.Protected
	}
	cfg.Base, cfg.Prefix = src.Base, src.Prefix
	cfg.LocalDirs = src.LocalDirs
	cfg.FirstCreate = p.OnCreate == nil
	var onCreate Selection
	if p.OnCreate != nil {
		onCreate = *p.OnCreate
	}
	if slices.Contains(p.OnDelete, "archive-docs.ps1") {
		if _, err := os.Lstat(filepath.Join(home, "hooks", Delete, "archive-docs.ps1")); os.IsNotExist(err) {
			for i, name := range p.OnDelete {
				if name == "archive-docs.ps1" {
					p.OnDelete[i] = "backup-files.ps1"
				}
			}
		}
	}
	cfg.Selection = map[string]Selection{Create: onCreate, Delete: p.OnDelete}
	if err := cfg.paths(src); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

func (c *Config) merge(src arguments) error {
	for stage, items := range src {
		if stage != Create && stage != Delete {
			return fmt.Errorf("无效的 hook 阶段 %q", stage)
		}
		if c.Arguments[stage] == nil {
			c.Arguments[stage] = map[string]Calls{}
		}
		for name, calls := range items {
			if !validScript(name) {
				return fmt.Errorf("无效的 hookArgs.%s 脚本名 %q", stage, name)
			}
			c.Arguments[stage][strings.ToLower(name)] = calls
		}
	}
	return nil
}

func relative(value string) (string, error) {
	v := strings.ReplaceAll(value, `\`, "/")
	for _, part := range strings.Split(v, "/") {
		if part == ".." || strings.EqualFold(part, ".git") || strings.ContainsAny(part, "<>:\"|?*") || strings.HasSuffix(part, " ") || (part != "." && strings.HasSuffix(part, ".")) {
			return "", fmt.Errorf("配置路径 %q 必须位于工作区内且不能指向 .git", value)
		}
	}
	cleaned := filepath.Clean(v)
	if cleaned == "." || !filepath.IsLocal(cleaned) {
		return "", fmt.Errorf("无效的相对路径 %q", value)
	}
	return filepath.ToSlash(cleaned), nil
}

func (c *Config) paths(src file) error {
	for _, dir := range src.LocalDirs {
		if cleaned, err := relative(dir); err != nil || cleaned != dir || strings.Contains(dir, "/") {
			return fmt.Errorf("无效的 localDirs 一级目录 %q", dir)
		}
	}
	c.SyncFiles = []string{}
	c.SyncDirs = []string{}
	for _, value := range src.SyncDirs {
		dir, err := relative(value)
		if err != nil {
			return err
		}
		root, _, _ := strings.Cut(dir, "/")
		if strings.EqualFold(root, ".codegraph") || slices.ContainsFunc(src.LocalDirs, func(s string) bool { return strings.EqualFold(s, root) }) {
			continue
		}
		c.SyncDirs = append(c.SyncDirs, dir)
	}
	for _, v := range src.SyncFiles {
		path, err := relative(v)
		if err != nil {
			return err
		}
		c.SyncFiles = append(c.SyncFiles, path)
	}
	return nil
}
