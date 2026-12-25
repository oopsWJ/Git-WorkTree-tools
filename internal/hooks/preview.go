package hooks

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/oopsWJ/Git-WorkTree-tools/internal/config"
	"github.com/oopsWJ/Git-WorkTree-tools/internal/gitrepo"
	"github.com/oopsWJ/Git-WorkTree-tools/internal/platform"
)

type BackupPlan struct {
	Source string `json:"source"`
	Target string `json:"target"`
}
type Preview struct {
	Scripts     []string     `json:"hooks"`
	Backups     []BackupPlan `json:"backups"`
	fingerprint [sha256.Size]byte
	custom      bool
}

// 只比较删除所依赖的配置和脚本，包括正文与清单顺序。摘要不进入 JSON，也不泄露脚本参数。
func (r Runner) fingerprint(scripts []Script) ([sha256.Size]byte, error) {
	h := sha256.New()
	encoder := json.NewEncoder(h)
	for _, field := range []any{scripts, r.Config.Arguments[config.Delete], r.Config.SyncDirs, r.Config.SyncFiles, r.Config.LocalDirs} {
		if err := encoder.Encode(field); err != nil {
			return [sha256.Size]byte{}, err
		}
	}
	for _, s := range scripts {
		if s.Path == "" {
			continue
		}
		data, err := os.ReadFile(s.Path)
		if err != nil {
			return [sha256.Size]byte{}, err
		}
		sum := sha256.Sum256(data)
		h.Write(sum[:])
	}
	return [sha256.Size]byte(h.Sum(nil)), nil
}

// 预览只解析计划。既不运行项目代码，也不调用会实际复制、解绑的 on-delete。
func (r Runner) PreviewDelete(w gitrepo.Worktree) (Preview, error) {
	p := Preview{Scripts: []string{}, Backups: []BackupPlan{}}
	scripts, _, err := r.plan(config.Delete)
	if err != nil {
		return p, err
	}
	p.fingerprint, err = r.fingerprint(scripts)
	if err != nil {
		return p, err
	}
	vars := r.variables(w, config.Delete)
	for _, s := range scripts {
		p.Scripts = append(p.Scripts, s.Name)
		p.custom = p.custom || s.Path != ""
		for _, call := range r.Config.Arguments[config.Delete][strings.ToLower(s.Name)] {
			params, err := bind(call, vars)
			if err != nil {
				return p, err
			}
			if s.Path != "" || s.Name != "backup-files.ps1" {
				continue
			}
			b, err := r.backupRequest(w, params)
			if err != nil {
				return p, fmt.Errorf("%s: %w", s.Name, err)
			}
			p.Backups = append(p.Backups, BackupPlan{b.Source, b.Target})
		}
	}
	return p, nil
}

func (r Runner) CheckPlannedLinks(ctx context.Context, w gitrepo.Worktree, plan Preview) error {
	// 自定义删除脚本可能负责解绑。预检不运行脚本，结束后统一以磁盘状态为准。
	if plan.custom {
		return nil
	}
	var planned []string
	if slices.Contains(plan.Scripts, "cleanup.ps1") {
		planned = slices.Concat(r.Config.SyncDirs, r.Config.LocalDirs)
	}
	return platform.CheckRemovalLinks(ctx, w.Path, planned)
}
