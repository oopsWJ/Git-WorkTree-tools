package gitrepo

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/oopsWJ/Git-WorkTree-tools/internal/platform"
)

type Changes struct {
	Staged    int `json:"staged"`
	Modified  int `json:"modified"`
	Untracked int `json:"untracked"`
	// 即使数量相等，预检后改动的路径或状态集合也可能不同。
	fingerprint [sha256.Size]byte
}

func (s Changes) Dirty() bool { return s.Staged+s.Modified+s.Untracked > 0 }

// Changes 用于列表和刷新，未跟踪目录整组计数，不扫描文件内容。
func (w Worktree) Changes(ctx context.Context) (Changes, error) {
	return w.changes(ctx, false)
}

// DeletionChanges 展开未跟踪目录并复核文件内容。porcelain v2 同时给出每个暂存版本的对象 ID，
// 即使暂存前后 Git 的 XY 状态相同，或磁盘内容刚好相同，仍能识别预检后的改动。
func (w Worktree) DeletionChanges(ctx context.Context) (Changes, error) {
	return w.changes(ctx, true)
}

func (w Worktree) changes(ctx context.Context, verify bool) (Changes, error) {
	var s Changes
	if w.Bare || w.Prunable {
		return s, errors.New("工作区不可用")
	}
	untracked := "normal"
	var root *os.Root
	if verify {
		untracked = "all"
		var err error
		root, err = os.OpenRoot(w.Path)
		if err != nil {
			return s, err
		}
		defer root.Close()
	}
	out, err := git(ctx, w.Path, "--no-optional-locks", "status", "--porcelain=v2", "-z", "--ignore-submodules=none", "--untracked-files="+untracked)
	if err != nil {
		return s, err
	}
	parents := make(map[string]string)
	fingerprint := sha256.New()
	if verify {
		io.WriteString(fingerprint, out)
	}
	records := strings.Split(out, "\x00")
	for i := 0; i < len(records); i++ {
		rec := records[i]
		if rec == "" {
			continue
		}
		if err := ctx.Err(); err != nil {
			return s, err
		}
		var path string
		if strings.HasPrefix(rec, "? ") {
			s.Untracked++
			path = rec[2:]
		} else {
			// 普通、重命名和未合并记录的固定列数不同。最后一个字段允许空格与换行。
			fields := 9
			switch rec[0] {
			case '1':
			case '2':
				fields = 10
				i++ // -z 下旧路径紧随本条记录
			case 'u':
				fields = 11
			default:
				return s, errors.New("无法识别的 Git 状态记录")
			}
			parts := strings.SplitN(rec, " ", fields)
			if len(parts) != fields || len(parts[1]) != 2 {
				return s, errors.New("不完整的 Git 状态记录")
			}
			xy := parts[1]
			if xy[0] != '.' {
				s.Staged++
			}
			if xy[1] != '.' {
				s.Modified++
			}
			// 已暂存且磁盘未改动的文件已有对象 ID。删除记录的磁盘文件可能已不存在。
			if xy[1] == '.' || xy[1] == 'D' {
				continue
			}
			path = parts[fields-1]
		}
		if verify {
			sum, err := workingFileSum(root, filepath.FromSlash(path), parents)
			if err != nil {
				return s, fmt.Errorf("复核工作区文件 %s 失败: %w", path, err)
			}
			fingerprint.Write(sum[:])
		}
	}
	if verify {
		copy(s.fingerprint[:], fingerprint.Sum(nil))
	}
	return s, nil
}

// Git for Windows 会把 junction 下的文件列作未跟踪项。只记录链接的指向，
// 不能穿过共享目录去读主项目的文件。缓存父目录，以免每个文件都重复探测。
func parentLink(root *os.Root, dir string, parents map[string]string) (string, error) {
	if dir == "." {
		return "", nil
	}
	if target, ok := parents[dir]; ok {
		return target, nil
	}
	target, err := parentLink(root, filepath.Dir(dir), parents)
	if err != nil {
		return "", err
	}
	if target == "" {
		info, err := root.Lstat(dir)
		if err != nil {
			return "", err
		}
		if platform.IsLink(info) {
			target, err = root.Readlink(dir)
			if err != nil {
				return "", err
			}
		}
	}
	parents[dir] = target
	return target, nil
}

func workingFileSum(root *os.Root, name string, parents map[string]string) ([sha256.Size]byte, error) {
	var digest [sha256.Size]byte
	if !filepath.IsLocal(name) {
		return digest, fmt.Errorf("Git 返回了非本地路径 %q", name)
	}
	target, err := parentLink(root, filepath.Dir(name), parents)
	if err != nil {
		return digest, err
	}
	if target != "" {
		return sha256.Sum256([]byte("parent-link\x00" + target)), nil
	}
	info, err := root.Lstat(name)
	if os.IsNotExist(err) {
		return sha256.Sum256([]byte("missing")), nil
	}
	if err != nil {
		return digest, err
	}
	if platform.IsLink(info) {
		target, err := root.Readlink(name)
		return sha256.Sum256([]byte("link\x00" + target)), err
	}
	if !info.Mode().IsRegular() {
		return sha256.Sum256([]byte(info.Mode().String())), nil
	}
	file, err := root.Open(name)
	if err != nil {
		return digest, err
	}
	defer file.Close()
	h := sha256.New()
	if _, err = io.Copy(h, file); err != nil {
		return digest, err
	}
	copy(digest[:], h.Sum(nil))
	return digest, nil
}

// Included 仅按提交可达性判断，不把 squash、cherry-pick 或仅合并部分提交标记为已包含。
func (r Repo) Included(ctx context.Context, base string) (map[string]bool, error) {
	ref := "refs/heads/" + base
	raw, err := git(ctx, r.Root, "for-each-ref", "--merged="+ref, "--format=%(refname)", "refs/heads/")
	if err != nil {
		return nil, err
	}
	refs := map[string]bool{}
	for _, line := range strings.Split(raw, "\n") {
		refs[strings.TrimPrefix(line, "refs/heads/")] = true
	}
	return refs, nil
}

func (r Repo) CheckDeletion(ctx context.Context, w Worktree) error {
	if w.Current {
		return errors.New("请先离开待删除的工作区，然后从主仓库运行删除")
	}
	if w.Locked {
		return fmt.Errorf("工作区已被 Git 锁定 %s", w.Path)
	}
	if err := r.Check(ctx, w); err != nil {
		return err
	}
	rows, err := r.List(ctx)
	if err != nil {
		return err
	}
	// Git 的 --force 会递归移除外层目录，即使里面另有已登记的工作区。
	// 预检、删除 Hook 前以及 git worktree remove 前都要检查当前登记。
	for _, other := range rows {
		rel, err := filepath.Rel(w.Path, other.Path)
		if err == nil && rel != "." && filepath.IsLocal(rel) {
			return fmt.Errorf("目录包含另一个已登记的工作区 %s，请先将它移出", other.Path)
		}
	}
	now, err := r.Resolve(rows, w.Path)
	if err != nil {
		return err
	}
	if now.Branch != w.Branch || now.Head != w.Head || now.Locked || now.Prunable || now.Current {
		return errors.New("工作区的分支、提交或锁状态已改变，请重新检查")
	}
	return nil
}

// Remove 只在生命周期锁内、所有删除 Hook 成功并重新校验后调用。
func (r Repo) Remove(ctx context.Context, w Worktree, keepBranch bool) (bool, error) {
	if err := r.CheckDeletion(ctx, w); err != nil {
		return false, err
	}
	// 不信任清单或自定义 Hook 已处理所有目录。此处是调用 Git 前的最后一道检查。
	if err := platform.CheckRemovalLinks(ctx, w.Path, nil); err != nil {
		return false, err
	}
	if _, err := git(ctx, r.Root, "-c", "core.longpaths=true", "worktree", "remove", "--force", "--", w.Path); err != nil {
		return false, fmt.Errorf("移除 worktree 失败，保留分支 %s: %w", w.Branch, err)
	}
	if _, err := os.Lstat(w.Path); !os.IsNotExist(err) {
		return false, fmt.Errorf("Git 返回成功但无法确认目录已移除，保留分支 %s", w.Branch)
	}
	if keepBranch || w.Branch == "" {
		return false, nil
	}
	tip, err := git(ctx, r.Root, "rev-parse", "--verify", "refs/heads/"+w.Branch)
	if err != nil || tip != w.Head {
		return false, fmt.Errorf("工作区已移除，分支 %s 已变化，未删除该分支", w.Branch)
	}
	if _, err := git(ctx, r.Root, "branch", "-D", "--", w.Branch); err != nil {
		return false, fmt.Errorf("工作区已移除，但删除分支失败: %w", err)
	}
	return true, nil
}
