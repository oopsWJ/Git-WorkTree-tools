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

type Upstream struct {
	Remote   string `json:"remote"`
	Ref      string `json:"ref"`
	Tracking string `json:"tracking"`
}

func (r Repo) upstream(ctx context.Context, branch string) (Upstream, error) {
	var u Upstream
	local := "refs/heads/" + branch
	format := "--format=%(refname)%09%(upstream:remotename)%09%(upstream:remoteref)%09%(upstream)"
	raw, err := git(ctx, r.Root, "for-each-ref", format, local)
	if err != nil {
		return u, err
	}
	parts := strings.Split(raw, "\t")
	if len(parts) != 4 || parts[0] != local {
		return u, fmt.Errorf("本地 %s 分支不存在", branch)
	}
	remote, ref, tracking := parts[1], parts[2], parts[3]
	if remote == "" || ref == "" || tracking == "" {
		return u, fmt.Errorf("本地 %s 未配置可识别的上游，请先设置跟踪分支", branch)
	}
	if remote != "." && !strings.HasPrefix(tracking, "refs/remotes/") {
		return u, fmt.Errorf("拒绝覆盖非远程跟踪引用 %s", tracking)
	}
	return Upstream{Remote: remote, Ref: ref, Tracking: tracking}, nil
}

// 只允许远程跟踪引用回退，本地分支始终只快进。
func (r Repo) fetchTip(ctx context.Context, branch string, upstream Upstream) (string, error) {
	if upstream.Remote != "." {
		if err := r.fetch(ctx, upstream.Remote, "+"+upstream.Ref+":"+upstream.Tracking); err != nil {
			return "", fmt.Errorf("获取 %s 上游失败: %w", branch, err)
		}
	}
	return git(ctx, r.Root, "rev-parse", "--verify", upstream.Tracking+"^{commit}")
}

func (r Repo) compare(ctx context.Context, local, tip string) (int, int, error) {
	counts, err := git(ctx, r.Root, "rev-list", "--left-right", "--count", local+"..."+tip)
	if err != nil {
		return 0, 0, err
	}
	fields := strings.Fields(counts)
	if len(fields) != 2 {
		return 0, 0, errors.New("无法比较本地分支与上游")
	}
	ahead, e1 := strconv.Atoi(fields[0])
	behind, e2 := strconv.Atoi(fields[1])
	if e1 != nil || e2 != nil {
		return 0, 0, errors.New("Git 返回了无效提交数")
	}
	return ahead, behind, nil
}

func (r Repo) UpdateMaster(ctx context.Context) (Update, error) {
	var u Update
	upstream, err := r.upstream(ctx, "master")
	if err != nil {
		return u, err
	}
	u.Upstream = upstream.Tracking
	tip, err := r.fetchTip(ctx, "master", upstream)
	if err != nil {
		return u, err
	}
	ahead, behind, err := r.compare(ctx, master, tip)
	if err != nil {
		return u, err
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
	if err := r.checkClean(ctx, *target); err != nil {
		return err
	}
	return mergeCommit(ctx, *target, tip, "")
}
