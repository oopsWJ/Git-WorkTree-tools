package gitrepo

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// ResolveUpdate 允许通过当前目录、绝对路径、工作区名或完整分支名选择。命名冲突时不猜测。
func ResolveUpdate(rows []Worktree, input string) (Worktree, error) {
	var found Worktree
	absolute := filepath.IsAbs(input)
	if absolute {
		if canonical, err := filepath.EvalSymlinks(input); err == nil {
			input = canonical
		}
	}
	for _, w := range rows {
		match := input == w.Branch || input == w.Name
		if absolute {
			match = SamePath(input, w.Path)
		} else if input == "" {
			match = w.Current
		}
		if !match {
			continue
		}
		if found.Path != "" {
			return Worktree{}, fmt.Errorf("工作区 %q 有多个匹配，请用绝对路径指定", input)
		}
		found = w
	}
	if found.Path == "" {
		return Worktree{}, fmt.Errorf("没有找到工作区 %q，请用 gwt ls 查看", input)
	}
	return found, nil
}

// CheckedOut 要求精确匹配本地分支。合并到 dev 时不能因为目录名叫 dev 就选中 feature/dev。
func CheckedOut(rows []Worktree, branch string) (Worktree, error) {
	var found Worktree
	for _, w := range rows {
		if branch != "" && w.Branch == branch {
			if found.Path != "" {
				return Worktree{}, fmt.Errorf("%s 同时被多个工作区检出", branch)
			}
			found = w
		}
	}
	if found.Path == "" {
		return Worktree{}, fmt.Errorf("分支 %q 没有对应的工作区，请先检出目标分支", branch)
	}
	return found, nil
}

type SyncPlan struct {
	Target   Worktree  `json:"target"`
	Source   *Worktree `json:"source,omitempty"`
	Upstream Upstream  `json:"upstream"`
}

func (p SyncPlan) Text() string {
	t, u := p.Target, p.Upstream
	lines := []string{"目标  " + t.Branch + "  " + t.Head, t.Path, "上游  " + u.Remote + "  " + u.Ref}
	if p.Source == nil {
		lines = append(lines, "获取上游提交。仅在本地落后时更新该目录的代码（快进）。",
			"如果本地和上游各有新提交，停止并交给你手动合并。不推送，不切换分支。")
	} else {
		lines = append(lines, "来源  "+p.Source.Branch+"  "+p.Source.Head,
			"1. 拉取并更新目标目录。目标有未推送提交时停止。",
			"2. 在目标目录合入来源的本地提交，必要时生成合并提交。",
			"3. 仅推送目标分支到 "+u.Remote+"/"+strings.TrimPrefix(u.Ref, "refs/heads/")+"。推送失败时保留本地合并。")
	}
	return strings.Join(append(lines, "有未提交改动或冲突就停止。保留现场，不自动暂存或回退。"), "\n")
}

func (r Repo) Plan(ctx context.Context, rows []Worktree, target Worktree, source string) (SyncPlan, error) {
	var p SyncPlan
	if target.Branch == "" || target.Detached || target.Bare || target.Prunable {
		return p, errors.New("请选择已检出本地分支的有效工作区")
	}
	w, err := CheckedOut(rows, target.Branch)
	if err != nil {
		return p, err
	}
	if !SamePath(w.Path, target.Path) || w.Head != target.Head {
		return p, errors.New("目标工作区已变化，请刷新后重试")
	}
	p.Target = w
	p.Upstream, err = r.upstream(ctx, w.Branch)
	if err != nil || source == "" {
		return p, err
	}
	if source == w.Branch {
		return p, errors.New("来源与目标不能是同一分支")
	}
	if p.Upstream.Remote == "." || p.Upstream.Ref != "refs/heads/"+w.Branch {
		return p, fmt.Errorf("组合操作要求 %s 跟踪同名远程分支，当前为 %s %s，请手动核对", w.Branch, p.Upstream.Remote, p.Upstream.Ref)
	}
	// 允许合入没有挂载目录的本地分支，只接受完整分支名，不解析任意提交表达式。
	for _, row := range rows {
		if row.Branch == source {
			src, err := CheckedOut(rows, source)
			if err != nil {
				return p, err
			}
			p.Source = &src
			return p, nil
		}
	}
	ref := "refs/heads/" + source
	if _, err := git(ctx, r.Root, "check-ref-format", ref); err != nil {
		return p, fmt.Errorf("无效的来源分支 %q", source)
	}
	head, err := git(ctx, r.Root, "rev-parse", "--verify", ref+"^{commit}")
	if err != nil {
		return p, fmt.Errorf("找不到本地来源分支 %q", source)
	}
	p.Source = &Worktree{Branch: source, Head: head}
	return p, nil
}

func (r Repo) checkClean(ctx context.Context, w Worktree) error {
	if err := r.CheckPath(ctx, w); err != nil {
		return err
	}
	ref, err := git(ctx, w.Path, "symbolic-ref", "--quiet", "HEAD")
	if err != nil || ref != "refs/heads/"+w.Branch {
		return fmt.Errorf("%s 已不再检出 %s，请刷新后重试", w.Path, w.Branch)
	}
	dir, err := git(ctx, w.Path, "rev-parse", "--absolute-git-dir")
	if err != nil {
		return err
	}
	// 合并后已经解决全部冲突或交互式变基暂停时，git status 仍可能报告干净。
	for _, marker := range []string{"MERGE_HEAD", "CHERRY_PICK_HEAD", "REVERT_HEAD", "rebase-merge", "rebase-apply", "sequencer", "BISECT_START"} {
		if _, err := os.Lstat(filepath.Join(dir, marker)); err == nil {
			return fmt.Errorf("%s 有未完成的 Git 操作 %s，请在 %s 手动处理", w.Branch, marker, w.Path)
		} else if !os.IsNotExist(err) {
			return err
		}
	}
	ch, err := w.Changes(ctx)
	if err != nil {
		return err
	}
	if ch.Dirty() {
		return fmt.Errorf("%s 有未提交改动（暂存 %d，修改 %d，未跟踪 %d），请在 %s 手动处理", w.Branch, ch.Staged, ch.Modified, ch.Untracked, w.Path)
	}
	return nil
}

// CheckSync 仅读取本地状态。网络请求、合并和推送之间也要复核，操作锁无法阻止 IDE 或其他 Git 客户端改动。
func (r Repo) CheckSync(ctx context.Context, p SyncPlan) error {
	rows, err := r.List(ctx)
	if err != nil {
		return err
	}
	source := ""
	if p.Source != nil {
		source = p.Source.Branch
	}
	now, err := r.Plan(ctx, rows, p.Target, source)
	if err != nil {
		return err
	}
	if now.Upstream != p.Upstream {
		return errors.New("上游配置已变化，请重新检查")
	}
	if p.Source != nil {
		// 多个推送地址可能出现部分成功，在获取远端之前就拒绝。
		urls, err := git(ctx, p.Target.Path, "remote", "get-url", "--push", "--all", "--", p.Upstream.Remote)
		if err != nil || urls == "" || strings.Contains(urls, "\n") {
			return fmt.Errorf("无法确认 %s 只有一个推送地址，请手动核对", p.Upstream.Remote)
		}
		if now.Source.Head != p.Source.Head || now.Source.Path != p.Source.Path {
			return errors.New("来源工作区或提交已变化，请重新检查")
		}
		if p.Source.Path != "" {
			if err := r.checkClean(ctx, *p.Source); err != nil {
				return err
			}
		}
	}
	return r.checkClean(ctx, p.Target)
}

type SyncResult struct {
	Branch   string `json:"branch"`
	Head     string `json:"head"`
	Upstream string `json:"upstream"`
	Status   string `json:"status"`
	Ahead    int    `json:"ahead"`
	Source   string `json:"source,omitempty"`
	Pushed   bool   `json:"pushed"`
}

func (s SyncResult) Summary() string {
	switch s.Status {
	case "pushed":
		return fmt.Sprintf("已将 %s 合入 %s 并推送至 %s。\n%s", s.Source, s.Branch, s.Upstream, s.Head)
	case "included":
		return fmt.Sprintf("%s 已包含 %s 的提交，无需推送。", s.Branch, s.Source)
	case "fast-forward":
		return fmt.Sprintf("%s 已快进至 %s。\n%s", s.Branch, s.Upstream, s.Head)
	case "ahead":
		return fmt.Sprintf("%s 领先上游 %d 个提交，保留本地提交，未推送。", s.Branch, s.Ahead)
	default:
		return s.Branch + " 已与上游一致。"
	}
}

func mergeCommit(ctx context.Context, w Worktree, tip, source string) error {
	args := []string{"-c", "branch." + w.Branch + ".mergeOptions=", "-c", "rerere.enabled=false",
		"merge", "--no-edit", "--no-autostash", "--no-overwrite-ignore"}
	if source == "" {
		args = append(args, "--ff-only")
	} else {
		args = append(args, "--ff", "-m", fmt.Sprintf("Merge branch '%s' into %s", source, w.Branch))
	}
	_, err := git(ctx, w.Path, append(args, "--", tip)...)
	return err
}

func (r Repo) Sync(ctx context.Context, p SyncPlan) (SyncResult, error) {
	t := p.Target
	result := SyncResult{Branch: t.Branch, Head: t.Head, Upstream: p.Upstream.Tracking, Status: "current"}
	if err := r.CheckSync(ctx, p); err != nil {
		return result, err
	}
	tip, err := r.fetchTip(ctx, t.Branch, p.Upstream)
	if err != nil {
		return result, err
	}
	ahead, behind, err := r.compare(ctx, t.Head, tip)
	if err != nil {
		return result, err
	}
	result.Ahead = ahead
	switch {
	case ahead > 0 && behind > 0:
		return result, fmt.Errorf("%s 与上游已分叉，无法快进，请在 %s 手动合并", t.Branch, t.Path)
	case ahead > 0 && p.Source != nil:
		return result, fmt.Errorf("%s 领先上游 %d 个提交，为避免一并推送请先手动处理 %s", t.Branch, ahead, t.Path)
	case ahead > 0:
		result.Status = "ahead"
	case behind > 0:
		if err := r.CheckSync(ctx, p); err != nil {
			return result, err
		}
		if err := mergeCommit(ctx, t, tip, ""); err != nil {
			return result, fmt.Errorf("快进 %s 失败，请检查 %s: %w", t.Branch, t.Path, err)
		}
		p.Target.Head, result.Head, result.Status = tip, tip, "fast-forward"
	}
	if p.Source == nil {
		return result, nil
	}
	return r.mergePush(ctx, p, result)
}

func (r Repo) mergePush(ctx context.Context, p SyncPlan, result SyncResult) (SyncResult, error) {
	t, source, u := p.Target, *p.Source, p.Upstream
	result.Source = source.Branch
	if err := r.CheckSync(ctx, p); err != nil {
		return result, err
	}
	if err := mergeCommit(ctx, t, source.Head, source.Branch); err != nil {
		return result, fmt.Errorf("合并 %s → %s 失败，未推送。请在 %s 运行 git status，若有冲突请手动解决后执行 git merge --continue，或用 git merge --abort 取消合并: %w", source.Branch, t.Branch, t.Path, err)
	}
	// 推送固定提交，不推送操作期间其他进程可能写入的分支头。
	head, err := git(ctx, t.Path, "rev-parse", "--verify", "HEAD")
	if err != nil {
		return result, err
	}
	if head == t.Head {
		result.Status = "included"
		return result, nil
	}
	if head != source.Head {
		parents, err := git(ctx, t.Path, "show", "-s", "--format=%P", head)
		if err != nil || parents != t.Head+" "+source.Head {
			return result, fmt.Errorf("合并结果与计划不一致，未推送，请检查 %s", t.Path)
		}
	}
	p.Target.Head, result.Head = head, head
	if err := r.CheckSync(ctx, p); err != nil {
		return result, fmt.Errorf("已在 %s 合并，未推送: %w", t.Path, err)
	}
	_, err = git(ctx, t.Path, "-c", "remote."+u.Remote+".mirror=false", "push", "--no-follow-tags", "--no-recurse-submodules", "--no-force", "--", u.Remote, head+":"+u.Ref)
	if err != nil {
		return result, fmt.Errorf("推送 %s 到 %s 失败，本地合并保留在 %s，请核对远端后手动处理: %w", t.Branch, u.Remote, t.Path, err)
	}
	result.Status, result.Pushed = "pushed", true
	return result, nil
}
