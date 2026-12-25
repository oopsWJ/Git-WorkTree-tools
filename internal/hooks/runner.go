// Package hooks 将全局和项目脚本编排为一次生命周期操作。
// 内置处理器和外部 PowerShell 脚本使用相同的脚本名称、参数、清单和失败语义。
package hooks

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/oopsWJ/Git-WorkTree-tools/internal/config"
	"github.com/oopsWJ/Git-WorkTree-tools/internal/gitrepo"
	"github.com/oopsWJ/Git-WorkTree-tools/internal/managedfs"
)

type Runner struct {
	Home       string
	Repo       gitrepo.Repo
	Config     config.Config
	StartIndex func(context.Context, string) (string, error)
}

type Result struct {
	Executed []string `json:"hooks"`
	Warnings []string `json:"warnings,omitempty"`
	Archives []string `json:"archives,omitempty"`
	Output   []string `json:"-"`
	reports  []managedfs.Report
}

func (res Result) Verify(ctx context.Context) error {
	for _, report := range res.reports {
		if err := report.Verify(ctx); err != nil {
			return err
		}
	}
	return nil
}

func (r Runner) variables(tree gitrepo.Worktree, stage string) map[string]any {
	return map[string]any{
		"action": strings.TrimPrefix(stage, "on-"), "stage": stage,
		"mainProjectPath": r.Repo.Root, "mainRepoPath": r.Repo.Root, "projectName": filepath.Base(r.Repo.Root),
		"worktreePath": tree.Path, "worktreeName": tree.Name, "worktreeBranch": tree.Branch,
		"gwtHome": r.Home, "syncFiles": r.Config.SyncFiles, "syncDirs": r.Config.SyncDirs, "localDirs": r.Config.LocalDirs,
	}
}

func (r Runner) Run(ctx context.Context, tree gitrepo.Worktree, stage string, only ...string) (Result, error) {
	return r.run(ctx, tree, stage, nil, only)
}

func (r Runner) BeforeDelete(ctx context.Context, tree gitrepo.Worktree, confirmed *Preview) (Result, error) {
	return r.run(ctx, tree, config.Delete, confirmed, nil)
}

func (r Runner) run(ctx context.Context, tree gitrepo.Worktree, stage string, confirmed *Preview, only []string) (Result, error) {
	res := Result{Executed: []string{}}
	if stage != config.Create && stage != config.Delete {
		return res, fmt.Errorf("不支持的 hook 阶段 %q", stage)
	}
	scripts, missing, err := r.plan(stage)
	if err != nil {
		return res, err
	}
	res.Warnings = append(res.Warnings, missing...)
	if only != nil {
		if stage != config.Create {
			return res, fmt.Errorf("只有补跑创建 Hook 支持选择脚本")
		}
		scripts, err = selectScripts(scripts, only)
		if err != nil {
			return res, err
		}
	}
	if confirmed != nil {
		digest, err := r.fingerprint(scripts)
		if err != nil {
			return res, err
		}
		if digest != confirmed.fingerprint {
			return res, fmt.Errorf("备份配置或删除脚本已改变，请重新预检")
		}
	}
	vars := r.variables(tree, stage)
	for _, script := range scripts {
		name := strings.ToLower(script.Name)
		calls := r.Config.Arguments[stage][name]
		if calls == nil {
			calls = config.Calls{{}}
		}
		for _, call := range calls {
			if err := ctx.Err(); err != nil {
				return res, err
			}
			params, err := bind(call, vars)
			if err == nil {
				err = r.execute(ctx, tree, script, vars, params, &res)
			}
			if err != nil {
				failure := fmt.Errorf("%s hook %s 失败: %w", stage, script.Name, err)
				if stage == config.Delete {
					return res, failure
				}
				res.Warnings = append(res.Warnings, failure.Error())
				break
			}
			res.Executed = append(res.Executed, script.Name)
		}
	}
	return res, nil
}

func (s Script) ID() string {
	if s.Project {
		return "project/" + s.Name
	}
	return "global/" + s.Name
}

// 先完整校验本次选择，再按原计划顺序执行。项目与全局可有同名文件。
func selectScripts(scripts []Script, only []string) ([]Script, error) {
	if len(only) == 0 {
		return nil, fmt.Errorf("请至少选择一个创建 Hook")
	}
	wanted := make(map[string]bool)
	for _, name := range only {
		var id string
		for _, s := range scripts {
			if strings.EqualFold(name, s.Name) || strings.EqualFold(name, s.ID()) {
				if id != "" {
					return nil, fmt.Errorf("存在同名 Hook %s，请用 global/ 或 project/ 指定来源", name)
				}
				id = s.ID()
			}
		}
		if id == "" {
			return nil, fmt.Errorf("创建 Hook 未启用或不存在 %q，请重新检查清单", name)
		}
		wanted[id] = true
	}
	return slices.DeleteFunc(scripts, func(s Script) bool { return !wanted[s.ID()] }), nil
}

// 预检和实际执行使用同一份选取规则。缺失已选脚本时不能把该阶段误报为成功。
func (r Runner) plan(stage string) ([]Script, []string, error) {
	all, err := r.Scripts(stage)
	if err != nil {
		return nil, nil, err
	}
	var selected []Script
	names, global := map[string]bool{}, map[string]bool{}
	for _, s := range all {
		if !s.Enabled {
			continue
		}
		selected = append(selected, s)
		name := strings.ToLower(s.Name)
		names[name] = true
		if !s.Project {
			global[name] = true
		}
	}
	missing := map[string]bool{}
	for name := range r.Config.Arguments[stage] {
		if !names[name] && r.Config.Enabled(stage, name) {
			missing[name] = true
		}
	}
	for _, name := range r.Config.Selection[stage] {
		if !global[name] {
			missing[name] = true
		}
	}
	var warnings []string
	for name := range missing {
		warnings = append(warnings, fmt.Sprintf("未找到 %s 配置的脚本 %s", stage, name))
	}
	slices.Sort(warnings)
	if stage == config.Delete && len(warnings) > 0 {
		return nil, nil, fmt.Errorf("%s", strings.Join(warnings, "，"))
	}
	return selected, warnings, nil
}

func (r Runner) execute(ctx context.Context, tree gitrepo.Worktree, s Script, vars, params map[string]any, res *Result) error {
	if s.Path != "" {
		text, err := r.powerShell(ctx, s.Path, vars, params)
		if text != "" {
			res.Output = append(res.Output, text)
		}
		return err
	}
	layout := managedfs.Layout{Main: r.Repo.Root, Tree: tree.Path, SyncDirs: r.Config.SyncDirs, SyncFiles: r.Config.SyncFiles, LocalDirs: r.Config.LocalDirs}
	if s.Name != "backup-files.ps1" && len(params) != 0 {
		return fmt.Errorf("内置 %s 不接受额外参数", s.Name)
	}
	switch s.Name {
	case "sync-config.ps1":
		notices, err := layout.Sync()
		res.Warnings = append(res.Warnings, notices...)
		return err
	case "cleanup.ps1":
		return layout.Cleanup()
	case "backup-files.ps1":
		request, err := r.backupRequest(tree, params)
		if err != nil {
			return err
		}
		report, err := request.Copy(ctx)
		if err != nil {
			return err
		}
		res.Archives = append(res.Archives, report.Paths...)
		res.reports = append(res.reports, report)
		return nil
	case "init-codegraph.ps1":
		if r.StartIndex == nil {
			return fmt.Errorf("未配置 CodeGraph 调度器")
		}
		msg, err := r.StartIndex(ctx, tree.Path)
		if msg != "" {
			res.Output = append(res.Output, msg)
		}
		return err
	}
	return fmt.Errorf("无效脚本 %q", s.Name)
}

func (r Runner) backupRequest(tree gitrepo.Worktree, params map[string]any) (managedfs.Backup, error) {
	b := managedfs.Backup{Tree: tree.Path}
	for name, v := range params {
		switch strings.ToLower(name) {
		case "source", "target":
			path, ok := v.(string)
			if !ok || strings.TrimSpace(path) == "" {
				return b, fmt.Errorf("%s 需要非空路径", name)
			}
			if !filepath.IsAbs(path) {
				path = filepath.Join(r.Repo.Cwd, path)
			}
			if strings.EqualFold(name, "source") {
				b.Source = filepath.Clean(path)
			} else {
				b.Target = filepath.Clean(path)
			}
		case "flattendirectories":
			switch value := v.(type) {
			case string:
				b.Flatten = []string{value}
			case []string:
				b.Flatten = value
			case []any:
				for _, item := range value {
					dir, ok := item.(string)
					if !ok {
						return b, fmt.Errorf("FlattenDirectories 需要目录名数组")
					}
					b.Flatten = append(b.Flatten, dir)
				}
			default:
				return b, fmt.Errorf("FlattenDirectories 需要目录名数组")
			}
		default:
			return b, fmt.Errorf("脚本未声明参数 -%s", name)
		}
	}
	return b, b.Validate()
}
