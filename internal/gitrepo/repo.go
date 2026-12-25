// Package gitrepo 封装 Git 的机器可读输出和工作区变更。参数始终直接交给 Git。
package gitrepo

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

type Worktree struct {
	Name     string `json:"name"`
	Path     string `json:"path"`
	Branch   string `json:"branch"`
	Head     string `json:"head"`
	Main     bool   `json:"main"`
	Current  bool   `json:"current"`
	Bare     bool   `json:"bare,omitempty"`
	Detached bool   `json:"detached,omitempty"`
	Locked   bool   `json:"locked,omitempty"`
	Prunable bool   `json:"prunable,omitempty"`
}
type Repo struct {
	Root string
	Cwd  string
}

func git(ctx context.Context, dir string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "", fmt.Errorf("git %s: %w %s", args[0], err, strings.TrimSpace(stderr.String()))
	}
	return strings.TrimRight(string(out), "\r\n"), nil
}

func SamePath(a, b string) bool {
	a, b = filepath.Clean(a), filepath.Clean(b)
	if runtime.GOOS == "windows" {
		return strings.EqualFold(a, b)
	}
	return a == b
}

func Open(ctx context.Context, cwd string) (Repo, []Worktree, error) {
	rows, err := readTrees(ctx, cwd, cwd)
	if err != nil {
		return Repo{}, nil, fmt.Errorf("无法定位 Git 工作区: %w", err)
	}
	return Repo{Root: rows[0].Path, Cwd: cwd}, rows, nil
}

func (r Repo) List(ctx context.Context) ([]Worktree, error) {
	return readTrees(ctx, r.Root, r.Cwd)
}

// --porcelain -z 的记录以空字段分隔。路径可能含空格和换行，不能按行切分或 TrimSpace。
func readTrees(ctx context.Context, dir, cwd string) ([]Worktree, error) {
	output, err := git(ctx, dir, "worktree", "list", "--porcelain", "-z")
	if err != nil {
		return nil, err
	}
	var trees []Worktree
	var wt *Worktree
	current := -1
	for _, field := range strings.Split(output, "\x00") {
		key, val, _ := strings.Cut(field, " ")
		if key == "worktree" {
			if !filepath.IsAbs(val) {
				return nil, fmt.Errorf("Git 返回非绝对路径 %q", val)
			}
			path := filepath.Clean(val)
			trees = append(trees, Worktree{Name: filepath.Base(path), Path: path, Main: len(trees) == 0})
			wt = &trees[len(trees)-1]
			if rel, e := filepath.Rel(path, cwd); e == nil && (rel == "." || filepath.IsLocal(rel)) && (current < 0 || len(path) > len(trees[current].Path)) {
				current = len(trees) - 1
			}
			continue
		}
		if wt == nil {
			continue
		}
		switch key {
		case "HEAD":
			wt.Head = val
		case "branch":
			wt.Branch = strings.TrimPrefix(val, "refs/heads/")
		case "bare":
			wt.Bare = true
		case "detached":
			wt.Detached = true
		case "prunable":
			wt.Prunable = true
		case "locked":
			wt.Locked = true
		}
	}
	if len(trees) == 0 {
		return nil, errors.New("Git 未返回工作区记录")
	}
	if current >= 0 {
		trees[current].Current = true
	}
	return trees, nil
}

func (r Repo) Branches(ctx context.Context) ([]string, error) {
	out, err := git(ctx, r.Root, "for-each-ref", "--format=%(refname:lstrip=2)", "refs/heads/")
	if err != nil {
		return nil, err
	}
	if out == "" {
		return []string{}, nil
	}
	return strings.Split(out, "\n"), nil
}

func Discover(ctx context.Context) (Repo, []Worktree, error) {
	cwd, err := os.Getwd()
	if err != nil {
		return Repo{}, nil, err
	}
	if canonical, e := filepath.EvalSymlinks(cwd); e == nil {
		cwd = canonical
	}
	return Open(ctx, cwd)
}
