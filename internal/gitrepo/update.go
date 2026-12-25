package gitrepo

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

type Update struct {
	Status   string     `json:"status"`
	Upstream string     `json:"upstream"`
	Ahead    int        `json:"ahead"`
	Merged   []Worktree `json:"merged"`
}

func (u Update) Summary() string {
	var header string
	switch u.Status {
	case "fast-forward":
		header = "master 已快进到上游。"
	case "ahead":
		header = fmt.Sprintf("本地 master 领先上游 %d 个提交，只按本地 master 判断。", u.Ahead)
	default:
		header = "master 已与上游一致。"
	}
	rows := []string{header, fmt.Sprintf("提交已被本地 master 包含的附加工作区（%d 个）", len(u.Merged))}
	for _, w := range u.Merged {
		rows = append(rows, w.Branch+"  "+filepath.ToSlash(w.Path))
	}
	return strings.Join(rows, "\n")
}

const master = "refs/heads/master"

func (r Repo) fetch(ctx context.Context, remote, refspec string) error {
	_, err := git(ctx, r.Root, "fetch", "--no-tags", "--no-prune", "--no-recurse-submodules", "--no-write-fetch-head", "--refmap=", "--", remote, refspec)
	return err
}

// 仅刷新 master 配置的上游。远程跟踪引用允许回退，本地 master 永远只允许快进。
func (r Repo) UpdateMaster(ctx context.Context) (Update, error) {
	var u Update
	format := "--format=%(refname)%09%(upstream:remotename)%09%(upstream:remoteref)%09%(upstream)"
	raw, err := git(ctx, r.Root, "for-each-ref", format, master)
	if err != nil {
		return u, err
	}
	parts := strings.Split(raw, "\t")
	if len(parts) != 4 || parts[0] != master {
		return u, errors.New("本地 master 分支不存在")
	}
	remote, ref, tracking := parts[1], parts[2], parts[3]
	if remote == "" || ref == "" || tracking == "" {
		return u, errors.New("本地 master 未配置可识别的上游，请先设置跟踪分支")
	}
	u.Upstream = tracking
	if remote != "." {
		if !strings.HasPrefix(tracking, "refs/remotes/") {
			return u, fmt.Errorf("拒绝覆盖非远程跟踪引用 %s", tracking)
		}
		if err := r.fetch(ctx, remote, "+"+ref+":"+tracking); err != nil {
			return u, fmt.Errorf("获取 master 上游失败: %w", err)
		}
	}
	tip, err := git(ctx, r.Root, "rev-parse", "--verify", tracking+"^{commit}")
	if err != nil {
		return u, err
	}
	counts, err := git(ctx, r.Root, "rev-list", "--left-right", "--count", master+"..."+tip)
	if err != nil {
		return u, err
	}
	fields := strings.Fields(counts)
	if len(fields) != 2 {
		return u, errors.New("无法比较本地 master 与上游")
	}
	ahead, e1 := strconv.Atoi(fields[0])
	behind, e2 := strconv.Atoi(fields[1])
	if e1 != nil || e2 != nil {
		return u, errors.New("Git 返回了无效提交数")
	}
	u.Ahead = ahead
	switch {
	case ahead > 0 && behind > 0:
		return u, errors.New("本地 master 与上游已分叉，无法快进")
	case ahead > 0:
		u.Status = "ahead"
	case behind == 0:
		u.Status = "current"
	default:
		if err := r.advanceMaster(ctx, tip); err != nil {
			return u, fmt.Errorf("快进 master 失败: %w", err)
		}
		u.Status = "fast-forward"
	}
	included, err := r.Included(ctx, "master")
	if err != nil {
		return u, err
	}
	rows, err := r.List(ctx)
	if err != nil {
		return u, err
	}
	u.Merged = []Worktree{}
	for _, w := range rows {
		if w.Main || w.Prunable || w.Bare || w.Branch == "" || w.Branch == "master" || !included[w.Branch] {
			continue
		}
		if info, err := os.Stat(w.Path); err == nil && info.IsDir() {
			u.Merged = append(u.Merged, w)
		}
	}
	return u, nil
}

func (r Repo) advanceMaster(ctx context.Context, tip string) error {
	rows, err := r.List(ctx)
	if err != nil {
		return err
	}
	var target *Worktree
	for _, w := range rows {
		if w.Branch != "master" {
			continue
		}
		if target != nil {
			return errors.New("master 同时被多个工作区检出")
		}
		target = &w
	}
	if target == nil {
		// 由 Git 拒绝非快进或在检查后被检出的引用，避免直接改动工作目录。
		return r.fetch(ctx, ".", tip+":"+master)
	}
	changes, err := target.Changes(ctx)
	if err != nil {
		return err
	}
	if changes.Dirty() {
		return fmt.Errorf("master 工作区有未提交改动 %s", target.Path)
	}
	ref, err := git(ctx, target.Path, "symbolic-ref", "--quiet", "HEAD")
	if err != nil || ref != master {
		return errors.New("工作区已不再检出 master")
	}
	_, err = git(ctx, target.Path, "-c", "branch.master.mergeOptions=", "merge", "--ff-only", "--no-autostash", "--no-overwrite-ignore", "--", tip)
	return err
}
