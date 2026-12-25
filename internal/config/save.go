package config

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/oopsWJ/Git-WorkTree-tools/internal/platform"
)

type object map[string]json.RawMessage

func (o object) key(name string) string {
	for k := range o {
		if strings.EqualFold(k, name) {
			return k
		}
	}
	return name
}

func (o object) child(key string) (object, error) {
	data, found := o[key]
	if !found {
		return object{}, nil
	}
	var obj object
	if err := json.Unmarshal(data, &obj); err != nil || obj == nil {
		return nil, fmt.Errorf("%s 必须是 JSON 对象", key)
	}
	return obj, nil
}

func (o object) set(key string, v any) error {
	raw, err := json.Marshal(v)
	if err == nil {
		o[key] = raw
	}
	return err
}

// SameSelection 区分 all 和空清单。slices.Equal 会把 nil 和 [] 视为相同。
func (s Selection) SameSelection(other Selection) bool {
	return (s == nil) == (other == nil) && slices.Equal(s, other)
}

// SaveSelections 在锁内比较编辑开始时的清单。不同阶段可合并，同阶段冲突需重新选择。
// 用 RawMessage 保留其他项目、未知字段和大整数，不把默认配置整体写回用户文件。
func (c Config) SaveSelections(home, root string, changes map[string]Selection) error {
	if len(changes) == 0 {
		return nil
	}
	lock, err := platform.Lock(filepath.Join(home, "config.lock"), 3*time.Second)
	if err != nil {
		return err
	}
	defer lock.Close()
	latest, err := Load(home, root)
	if err != nil {
		return err
	}
	for stage, names := range changes {
		now := latest.Selection[stage]
		if !now.SameSelection(c.Selection[stage]) && !now.SameSelection(names) {
			return fmt.Errorf("%s 的 Hook 清单已被其他终端修改，请重新打开设置", stage)
		}
	}
	path := filepath.Join(home, "config.json")
	doc := object{}
	if err := read(path, &doc); err != nil {
		return err
	}
	pkey := doc.key("projects")
	projects, err := doc.child(pkey)
	if err != nil {
		return err
	}
	key := filepath.ToSlash(filepath.Clean(root))
	for k := range projects {
		if projectKey(k) == projectKey(root) {
			key = k
			break
		}
	}
	current, err := projects.child(key)
	if err != nil {
		return err
	}
	for stage, names := range changes {
		if stage != Create && stage != Delete {
			return fmt.Errorf("无效的 hook 阶段 %q", stage)
		}
		for _, name := range names {
			if !validScript(name) {
				return fmt.Errorf("无效的 hook 名称 %s", name)
			}
		}
		var value any = names
		if names == nil {
			value = "all"
		}
		if err := current.set(current.key(stage), value); err != nil {
			return err
		}
	}
	if err := projects.set(key, current); err != nil {
		return err
	}
	if err := doc.set(pkey, projects); err != nil {
		return err
	}
	b, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}
	return platform.Write(path, append(b, '\n'))
}
