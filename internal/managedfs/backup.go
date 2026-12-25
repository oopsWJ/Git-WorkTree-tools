package managedfs

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/oopsWJ/Git-WorkTree-tools/internal/platform"
)

// Backup 按源的一级条目分组。目标出现冲突时，目录整体编号，单个文件保留扩展名。
type Backup struct {
	Source, Target, Tree string
	Flatten              []string
}

type entry struct {
	rel  string
	mode fs.FileMode
	sum  [sha256.Size]byte
}

type group struct {
	source string
	files  []entry
}

type Report struct {
	Paths   []string
	request Backup
	before  []group
}

func contains(base, target string) bool {
	rel, err := filepath.Rel(base, target)
	return err == nil && (rel == "." || filepath.IsLocal(rel))
}
func overlap(a, b string) bool { return contains(a, b) || contains(b, a) }

func (b Backup) Validate() error {
	if b.Source == "" || b.Target == "" || !filepath.IsAbs(b.Source) || !filepath.IsAbs(b.Target) {
		return fmt.Errorf("备份需要明确的 Source 和 Target 绝对路径")
	}
	if overlap(b.Source, b.Target) {
		return fmt.Errorf("归档源与目标路径不能相同或互相包含")
	}
	if b.Tree != "" && overlap(b.Tree, b.Target) {
		return fmt.Errorf("归档目标与待删除工作区重叠")
	}
	if err := checkParents(filepath.Dir(b.Source)); err != nil {
		return err
	}
	return checkParents(b.Target)
}

func fileSum(path string) ([sha256.Size]byte, error) {
	var result [sha256.Size]byte
	f, err := os.Open(path)
	if err != nil {
		return result, err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return result, err
	}
	copy(result[:], h.Sum(nil))
	return result, nil
}

// 不进入旧版共享 docs 根链接，也不跟随分组内的任何链接。
func (b Backup) scan(ctx context.Context) ([]group, error) {
	if err := checkParents(filepath.Dir(b.Source)); err != nil {
		return nil, err
	}
	info, err := os.Lstat(b.Source)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if platform.IsLink(info) {
		return nil, nil
	}
	roots := []string{b.Source}
	if info.IsDir() {
		roots = nil
		items, err := os.ReadDir(b.Source)
		if err != nil {
			return nil, err
		}
		for _, item := range items {
			p := filepath.Join(b.Source, item.Name())
			stat, err := os.Lstat(p)
			if err != nil {
				return nil, err
			}
			if stat.IsDir() && !platform.IsLink(stat) && slices.ContainsFunc(b.Flatten, func(s string) bool { return strings.EqualFold(s, item.Name()) }) {
				children, err := os.ReadDir(p)
				if err != nil {
					return nil, err
				}
				for _, child := range children {
					roots = append(roots, filepath.Join(p, child.Name()))
				}
			} else {
				roots = append(roots, p)
			}
		}
	}
	var groups []group
	for _, root := range roots {
		g := group{source: root}
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			info, err := d.Info()
			if err != nil {
				return err
			}
			if platform.IsLink(info) || (!info.IsDir() && !info.Mode().IsRegular()) {
				return fmt.Errorf("归档源包含链接或特殊文件 %s", path)
			}
			rel, err := filepath.Rel(root, path)
			if err != nil {
				return err
			}
			e := entry{rel: rel, mode: info.Mode()}
			if !info.IsDir() {
				e.sum, err = fileSum(path)
				if err != nil {
					return err
				}
			}
			g.files = append(g.files, e)
			return nil
		})
		if err != nil {
			return nil, err
		}
		groups = append(groups, g)
	}
	return groups, nil
}

// 先完整检查候选分组，再决定是否补写。已有文件绝不覆盖。
func (g group) compatible(ctx context.Context, root string, allowMissing bool) (bool, error) {
	for _, file := range g.files {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		p := filepath.Join(root, file.rel)
		info, err := os.Lstat(p)
		if os.IsNotExist(err) && allowMissing {
			continue
		}
		if err != nil {
			return false, err
		}
		if platform.IsLink(info) {
			return false, fmt.Errorf("归档目标包含链接 %s", p)
		}
		if info.Mode().Type() != file.mode.Type() {
			return false, nil
		}
		if !file.mode.IsDir() {
			sum, err := fileSum(p)
			if err != nil {
				return false, err
			}
			if sum != file.sum {
				return false, nil
			}
		}
	}
	return true, nil
}

func (g group) destination(ctx context.Context, dir string) (string, error) {
	name := filepath.Base(g.source)
	ext := ""
	if !g.files[0].mode.IsDir() {
		ext = filepath.Ext(name)
	}
	for n := 1; ; n++ {
		candidate := name
		if n > 1 {
			candidate = fmt.Sprintf("%s-%d%s", strings.TrimSuffix(name, ext), n, ext)
		}
		path := filepath.Join(dir, candidate)
		ok, err := g.compatible(ctx, path, true)
		if err != nil {
			return "", err
		}
		if ok {
			return path, nil
		}
	}
}

func (g group) copyTo(ctx context.Context, target string) error {
	for _, file := range g.files {
		if err := ctx.Err(); err != nil {
			return err
		}
		path := filepath.Join(target, file.rel)
		info, err := os.Lstat(path)
		if err == nil {
			if platform.IsLink(info) || info.Mode().Type() != file.mode.Type() {
				return fmt.Errorf("归档目标已变化 %s", path)
			}
			continue
		}
		if !os.IsNotExist(err) {
			return err
		}
		if file.mode.IsDir() {
			err = os.Mkdir(path, 0755)
		} else {
			err = copyExclusive(filepath.Join(g.source, file.rel), path, file.mode)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func (b Backup) Copy(ctx context.Context) (Report, error) {
	if err := b.Validate(); err != nil {
		return Report{}, err
	}
	groups, err := b.scan(ctx)
	if err != nil {
		return Report{}, err
	}
	result := Report{request: b, before: groups}
	if len(groups) == 0 {
		return result, nil
	}
	if err := checkParents(b.Target); err != nil {
		return Report{}, err
	}
	if err := os.MkdirAll(b.Target, 0755); err != nil {
		return Report{}, err
	}
	for _, g := range groups {
		dest, err := g.destination(ctx, b.Target)
		if err != nil {
			return result, err
		}
		if err := g.copyTo(ctx, dest); err != nil {
			return result, err
		}
		result.Paths = append(result.Paths, dest)
	}
	return result, result.Verify(ctx)
}

// Verify 在后续自定义 hook 完成后也可再次调用，避免归档后、删除前新写的文件丢失。
func (r Report) Verify(ctx context.Context) error {
	if len(r.before) > 0 {
		if err := checkParents(r.request.Target); err != nil {
			return err
		}
	}
	after, err := r.request.scan(ctx)
	if err != nil {
		return err
	}
	if !slices.EqualFunc(r.before, after, func(a, b group) bool { return a.source == b.source && slices.Equal(a.files, b.files) }) {
		return fmt.Errorf("归档期间源内容发生变化，请停止写入后重试 %s", r.request.Source)
	}
	for i, g := range r.before {
		ok, err := g.compatible(ctx, r.Paths[i], false)
		if err != nil {
			return err
		}
		if !ok {
			return fmt.Errorf("归档校验失败 %s", r.Paths[i])
		}
	}
	return nil
}
