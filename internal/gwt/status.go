package gwt

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/oopsWJ/Git-WorkTree-tools/internal/config"
	"github.com/oopsWJ/Git-WorkTree-tools/internal/gitrepo"
	"github.com/oopsWJ/Git-WorkTree-tools/internal/jobs"
)

type Status struct {
	Protected bool             `json:"protected,omitempty"`
	Tree      gitrepo.Worktree `json:"worktree"`
	Changes   gitrepo.Changes  `json:"changes"`
	Index     jobs.State       `json:"codegraph"`
	Included  *bool            `json:"inMaster"`
	Problem   string           `json:"error,omitempty"`
}

// 一次读取已合入的分支，限制并行 git status 数量，避免大仓库同时抢占磁盘。
func (s Service) Statuses(ctx context.Context, rows []gitrepo.Worktree) []Status {
	cfg, configErr := config.Load(s.Home, s.Repo.Root)
	included, err := s.Repo.Included(ctx, "master")
	if err != nil {
		included = nil
	}
	result := make([]Status, len(rows))
	var workers sync.WaitGroup
	queue := make(chan int, len(rows))
	for i := range rows {
		queue <- i
	}
	close(queue)
	for range min(len(rows), 3) {
		workers.Go(func() {
			for i := range queue {
				w := rows[i]
				st := Status{Tree: w, Protected: w.Main || cfg.Protected(w.Name, w.Branch, w.Path)}
				if configErr != nil {
					st.Problem = configErr.Error()
				}
				if included != nil && w.Branch != "" {
					b := included[w.Branch]
					st.Included = &b
				}
				index, err := jobs.For(s.Home, w.Path).Status()
				if err != nil {
					st.Problem = err.Error()
				} else {
					st.Index = index
				}
				ch, err := w.Changes(ctx)
				if err != nil {
					st.Problem = err.Error()
				} else {
					st.Changes = ch
				}
				result[i] = st
			}
		})
	}
	workers.Wait()
	return result
}

// 只预览当前任务目录中的普通日志，限制读取量以便显示大型索引的输出。
func (s Service) Logs(w gitrepo.Worktree) (string, error) {
	job := jobs.For(s.Home, w.Path)
	st, err := job.Status()
	if err != nil {
		return "", err
	}
	var buf strings.Builder
	for _, path := range []string{st.Log, st.SyncLog, st.Stderr} {
		if path == "" || !gitrepo.SamePath(filepath.Dir(path), job.Dir) {
			continue
		}
		info, err := os.Lstat(path)
		if err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
			continue
		}
		file, err := os.Open(path)
		if err != nil {
			return "", err
		}
		fmt.Fprintln(&buf, filepath.Base(path))
		from := max(0, info.Size()-8192)
		_, err = io.Copy(&buf, io.NewSectionReader(file, from, 8192))
		file.Close()
		if err != nil {
			return "", err
		}
		buf.WriteString("\n")
	}
	if buf.Len() == 0 {
		return IndexText(st) + "\n暂无日志内容", nil
	}
	return buf.String(), nil
}
