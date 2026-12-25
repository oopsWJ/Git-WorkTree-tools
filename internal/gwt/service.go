// Package gwt 集中编排 CLI 与 TUI 的工作区、Hook 和索引生命周期。
package gwt

import (
	"context"
	"errors"
	"fmt"

	"github.com/oopsWJ/Git-WorkTree-tools/internal/config"
	"github.com/oopsWJ/Git-WorkTree-tools/internal/gitrepo"
	"github.com/oopsWJ/Git-WorkTree-tools/internal/hooks"
	"github.com/oopsWJ/Git-WorkTree-tools/internal/jobs"
)

type Service struct {
	Repo gitrepo.Repo
	Home string
}

func (s Service) Sync(ctx context.Context, plan gitrepo.SyncPlan) (gitrepo.SyncResult, error) {
	done, err := jobs.For(s.Home, plan.Target.Path).Enter(true)
	if err != nil {
		return gitrepo.SyncResult{}, err
	}
	defer done()
	if plan.Source != nil && plan.Source.Path != "" {
		release, err := jobs.For(s.Home, plan.Source.Path).Enter(false)
		if err != nil {
			return gitrepo.SyncResult{}, err
		}
		defer release()
	}
	return s.Repo.Sync(ctx, plan)
}

func (s Service) Runner() (hooks.Runner, error) {
	cfg, err := config.Load(s.Home, s.Repo.Root)
	if err != nil {
		return hooks.Runner{}, err
	}
	return hooks.Runner{Home: s.Home, Repo: s.Repo, Config: cfg, StartIndex: func(ctx context.Context, path string) (string, error) {
		return jobs.For(s.Home, path).Start(ctx, s.Repo.Root)
	}}, nil
}

type Operation struct {
	Tree          gitrepo.Worktree `json:"worktree"`
	Reused        bool             `json:"reused,omitempty"`
	Removed       bool             `json:"removed,omitempty"`
	BranchDeleted bool             `json:"branchDeleted"`
	hooks.Result
}

func (s Service) Create(ctx context.Context, name, base string) (Operation, error) {
	r, err := s.Runner()
	if err != nil {
		return Operation{}, err
	}
	if base == "" {
		base = r.Config.Base
	}
	made, err := s.Repo.Create(ctx, name, r.Config.Prefix, base)
	if err != nil {
		return Operation{}, err
	}
	op := Operation{Tree: made.Tree, Reused: made.Reused}
	op.Result, err = s.runHooks(ctx, r, made.Tree, config.Create)
	if err != nil {
		return op, fmt.Errorf("工作区已存在 %s，创建后处理未完成: %w", made.Tree.Path, err)
	}
	return op, nil
}

func (s Service) Hook(ctx context.Context, w gitrepo.Worktree, stage string, only ...string) (Operation, error) {
	r, err := s.Runner()
	if err != nil {
		return Operation{}, err
	}
	result, err := s.runHooks(ctx, r, w, stage, only...)
	return Operation{Tree: w, Result: result}, err
}

const protectedReason = "工作区在 protectedWorktrees 保护名单中，禁止删除和运行删除 Hook"

func (s Service) runHooks(ctx context.Context, r hooks.Runner, w gitrepo.Worktree, stage string, only ...string) (hooks.Result, error) {
	done, err := jobs.For(s.Home, w.Path).Enter(stage == config.Delete)
	if err != nil {
		return hooks.Result{}, err
	}
	defer done()
	if err := s.Repo.Check(ctx, w); err != nil {
		return hooks.Result{}, err
	}
	if stage == config.Delete && r.Config.Protected(w.Name, w.Branch, w.Path) {
		return hooks.Result{}, errors.New(protectedReason)
	}
	return r.Run(ctx, w, stage, only...)
}

type Inspection struct {
	Tree         gitrepo.Worktree `json:"worktree"`
	Changes      gitrepo.Changes  `json:"changes"`
	Index        jobs.State       `json:"codegraph"`
	Included     *bool            `json:"inMaster"`
	Blocked      string           `json:"blocked,omitempty"`
	DeleteBranch bool             `json:"deleteBranch"`
	hooks.Preview
}

func (s Service) Inspect(ctx context.Context, w gitrepo.Worktree) (Inspection, error) {
	p := Inspection{Tree: w, DeleteBranch: !w.Main && w.Branch != ""}
	r, err := s.Runner()
	if err != nil {
		return p, err
	}
	p.Index, err = jobs.For(s.Home, w.Path).Status()
	if err != nil {
		return p, err
	}
	protected := r.Config.Protected(w.Name, w.Branch, w.Path)
	if !w.Main && !w.Bare && !protected {
		p.Preview, err = r.PreviewDelete(w)
		if err != nil {
			return p, err
		}
	}
	switch {
	case w.Main || w.Bare:
		p.Blocked = "主工作区受保护"
	case protected:
		p.Blocked = protectedReason
		p.DeleteBranch = false
	case w.Prunable:
		p.Blocked = "登记已失效"
	case w.Current:
		p.Blocked = "当前工作区，请先离开"
	case w.Locked:
		p.Blocked = "已被 Git 锁定"
	case p.Index.Active():
		p.Blocked = "CodeGraph 后台任务仍在执行"
	default:
		if err := s.Repo.CheckDeletion(ctx, w); err != nil {
			p.Blocked = err.Error()
			return p, nil
		}
		if err := jobs.For(s.Home, w.Path).Probe(); err != nil {
			p.Blocked = err.Error()
		} else if err := r.CheckPlannedLinks(ctx, w, p.Preview); err != nil {
			p.Blocked = err.Error()
		}
	}
	if w.Prunable || w.Bare {
		return p, nil
	}
	if !w.Main && p.Blocked != "" {
		if e := s.Repo.Check(ctx, w); e != nil {
			return p, e
		}
	}
	p.Changes, err = w.DeletionChanges(ctx)
	if err != nil {
		return p, err
	}
	if w.Branch != "" {
		if included, err := s.Repo.Included(ctx, "master"); err == nil {
			b := included[w.Branch]
			p.Included = &b
		}
	}
	return p, nil
}

func (s Service) Delete(ctx context.Context, w gitrepo.Worktree, keepBranch bool) (Operation, error) {
	return s.remove(ctx, w, keepBranch, nil)
}

func (s Service) ConfirmDelete(ctx context.Context, inspection Inspection) (Operation, error) {
	if inspection.Blocked != "" {
		return Operation{}, errors.New(inspection.Blocked)
	}
	return s.remove(ctx, inspection.Tree, !inspection.DeleteBranch, &inspection)
}

func (s Service) remove(ctx context.Context, w gitrepo.Worktree, keepBranch bool, inspection *Inspection) (Operation, error) {
	op := Operation{Tree: w}
	if w.Main || w.Bare {
		return op, errors.New("不允许删除主工作区")
	}
	done, err := jobs.For(s.Home, w.Path).Enter(true)
	if err != nil {
		return op, err
	}
	defer done()
	if err := s.Repo.CheckDeletion(ctx, w); err != nil {
		return op, err
	}
	r, err := s.Runner()
	if err != nil {
		return op, err
	}
	var plan *hooks.Preview
	if r.Config.Protected(w.Name, w.Branch, w.Path) {
		return op, errors.New(protectedReason)
	}
	if inspection != nil {
		changes, err := w.DeletionChanges(ctx)
		if err != nil {
			return op, err
		}
		if changes != inspection.Changes {
			return op, errors.New("工作区改动已变化，请重新预检")
		}
		plan = &inspection.Preview
	}
	op.Result, err = r.BeforeDelete(ctx, w, plan)
	if err != nil {
		return op, err
	}
	if err := op.Verify(ctx); err != nil {
		return op, err
	}
	// 归档和外部脚本可能耗时较长，删除前再次读取保护名单。
	cfg, err := config.Load(s.Home, s.Repo.Root)
	if err != nil {
		return op, err
	}
	if cfg.Protected(w.Name, w.Branch, w.Path) {
		return op, errors.New(protectedReason)
	}
	op.BranchDeleted, err = s.Repo.Remove(ctx, w, keepBranch)
	op.Removed = err == nil
	return op, err
}
