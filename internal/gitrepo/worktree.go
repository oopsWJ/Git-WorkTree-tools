package gitrepo

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

type Creation struct {
	Tree   Worktree `json:"worktree"`
	Reused bool     `json:"reused"`
}

func normalizeName(input string) (string, error) {
	name := strings.TrimSpace(input)
	for _, part := range strings.Split(name, "/") {
		if part == "." || part == ".." || part == "" {
			return "", fmt.Errorf("无效的 worktree 名称 %q", input)
		}
	}
	name = name[strings.LastIndex(name, "/")+1:]
	name = strings.Map(func(ch rune) rune {
		if strings.ContainsRune("\\:*?\"<>|", ch) {
			return '-'
		}
		return ch
	}, name)
	name = strings.Trim(name, " .")
	if name == "" || strings.HasPrefix(name, "-") || !filepath.IsLocal(name) || strings.EqualFold(name, ".git") {
		return "", fmt.Errorf("无效的 worktree 名称 %q", input)
	}
	return name, nil
}

func (r Repo) target(name string) string {
	return filepath.Join(filepath.Dir(r.Root), filepath.Base(r.Root)+"-worktrees", name)
}

// 传入路径时必须与 Git 的登记路径完全一致。不能仅按末级目录匹配，否则同名外部工作区可能被误删。
func (r Repo) Resolve(trees []Worktree, input string) (Worktree, error) {
	var path string
	var branch string
	if filepath.IsAbs(input) {
		path = filepath.Clean(input)
		if canonical, err := filepath.EvalSymlinks(path); err == nil {
			path = canonical
		}
	} else if input != "" {
		// 创建可规范化新名称，但定位已有工作区时不做模糊裁剪，尤其不能把 other/alpha 当成 feature/alpha。
		name := input
		if at := strings.LastIndex(input, "/"); at >= 0 {
			branch = input
			name = input[at+1:]
		}
		if !filepath.IsLocal(name) || name == "" || name != strings.Trim(name, " .") || strings.ContainsAny(name, "\\/:*?\"<>|") {
			return Worktree{}, fmt.Errorf("无效的 worktree 名称 %q", input)
		}
		path = r.target(name)
	}
	for _, w := range trees {
		if w.Main || w.Bare {
			continue
		}
		if (input == "" && w.Current) || (path != "" && SamePath(path, w.Path) && (branch == "" || branch == w.Branch)) {
			return w, nil
		}
	}
	if input == "" {
		return Worktree{}, errors.New("请指定 worktree 名称，或在附加工作区内运行")
	}
	return Worktree{}, fmt.Errorf("未找到附加 worktree %q", input)
}

// Check 限制执行 Hook 和删除的目标，只允许附加工作区。
func (r Repo) Check(ctx context.Context, w Worktree) error {
	if w.Bare || w.Main || SamePath(r.Root, w.Path) {
		return errors.New("不允许对主工作区执行此操作")
	}
	return r.CheckPath(ctx, w)
}

// CheckPath 避免失效登记指向同名的普通目录、其他仓库或父仓库。
func (r Repo) CheckPath(ctx context.Context, w Worktree) error {
	if w.Bare {
		return errors.New("裸仓库没有可进入的工作目录")
	}
	if w.Prunable {
		return fmt.Errorf("工作区登记已失效 %s", w.Path)
	}
	info, err := os.Lstat(w.Path)
	if err != nil || !info.IsDir() {
		return fmt.Errorf("worktree 已登记但目录不存在或为链接 %s", w.Path)
	}
	top, err := git(ctx, w.Path, "rev-parse", "--show-toplevel")
	if err != nil || !SamePath(top, w.Path) {
		return fmt.Errorf("工作区实际根目录与登记不一致 %s", w.Path)
	}
	if w.Main && SamePath(r.Root, w.Path) {
		return nil
	}
	path, err := git(ctx, w.Path, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return err
	}
	common, err := git(ctx, r.Root, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return err
	}
	if !SamePath(common, path) {
		return fmt.Errorf("目标工作区未关联当前主仓库 %s", w.Path)
	}
	return nil
}

func (r Repo) Create(ctx context.Context, input, prefix, base string) (Creation, error) {
	name, err := normalizeName(input)
	if err != nil {
		return Creation{}, err
	}
	path := r.target(name)
	branch := prefix + name
	trees, err := r.List(ctx)
	if err != nil {
		return Creation{}, err
	}
	if trees[0].Bare {
		return Creation{}, errors.New("无法从裸仓库创建受管工作区")
	}
	for _, w := range trees {
		if SamePath(path, w.Path) {
			return Creation{w, true}, r.Check(ctx, w)
		}
	}
	if _, err := os.Lstat(path); err == nil {
		return Creation{}, fmt.Errorf("目标路径已存在但不是已登记的 worktree %s", path)
	} else if !os.IsNotExist(err) {
		return Creation{}, err
	}
	if _, err := git(ctx, r.Root, "check-ref-format", "refs/heads/"+branch); err != nil || strings.HasPrefix(branch, "-") {
		return Creation{}, fmt.Errorf("无效分支名 %q", branch)
	}
	for _, w := range trees {
		if w.Branch == branch {
			return Creation{w, true}, r.Check(ctx, w)
		}
	}
	branches, err := r.Branches(ctx)
	if err != nil {
		return Creation{}, err
	}
	args := []string{"worktree", "add"}
	if slices.Contains(branches, branch) {
		args = append(args, "--", path, branch)
	} else {
		if !slices.Contains(branches, base) {
			if slices.Contains(branches, "main") {
				return Creation{}, fmt.Errorf("基础分支不存在 %s，可以用 -b main 指定本地 main 分支", base)
			}
			return Creation{}, fmt.Errorf("基础分支不存在 %s，请用 gwt branches 查看本地分支并通过 -b 指定", base)
		}
		args = append(args, "-b", branch, "--", path, "refs/heads/"+base)
	}
	if _, err := git(ctx, r.Root, args...); err != nil {
		return Creation{}, err
	}
	trees, err = r.List(ctx)
	if err != nil {
		return Creation{}, err
	}
	w, err := r.Resolve(trees, path)
	if err != nil {
		return Creation{}, err
	}
	if w.Branch != branch {
		return Creation{}, fmt.Errorf("新检出的分支已变化 %s", w.Path)
	}
	return Creation{w, false}, nil
}
