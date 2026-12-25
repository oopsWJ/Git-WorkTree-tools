package cli

import (
	"fmt"
	"strings"

	"github.com/oopsWJ/Git-WorkTree-tools/internal/config"
)

type options struct {
	only              []string
	name, base, stage string
	dry, keep         bool
}

func parseOptions(action string, args []string) (options, error) {
	p := options{stage: config.Create}
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case action == "delete" && a == "--dry-run":
			p.dry = true
		case action == "delete" && a == "--keep-branch":
			p.keep = true
		case action == "create" && (a == "-b" || a == "--base"), action == "hook" && (a == "-s" || a == "--stage" || a == "--only"):
			if i+1 >= len(args) || args[i+1] == "" || strings.HasPrefix(args[i+1], "-") {
				return p, fmt.Errorf("%s 缺少参数", a)
			}
			i++
			if action == "create" {
				p.base = args[i]
			} else if a == "--only" {
				p.only = append(p.only, args[i])
			} else {
				p.stage = args[i]
			}
		case action == "create" && strings.HasPrefix(a, "-b") && len(a) > 2:
			p.base = a[2:]
		case action == "create" && strings.HasPrefix(a, "--base=") && len(a) > 7:
			p.base = a[7:]
		case action == "hook" && strings.HasPrefix(a, "-s") && len(a) > 2:
			p.stage = a[2:]
		case action == "hook" && strings.HasPrefix(a, "--stage="):
			p.stage = a[8:]
		case strings.HasPrefix(a, "-") || p.name != "" || strings.TrimSpace(a) == "":
			return p, fmt.Errorf("无法识别的参数 %q", a)
		default:
			p.name = a
		}
	}
	switch strings.ToLower(p.stage) {
	case "create", config.Create:
		p.stage = config.Create
	case "delete", config.Delete:
		if p.only != nil {
			return p, fmt.Errorf("--only 仅适用于 on-create")
		}
		p.stage = config.Delete
	default:
		return p, fmt.Errorf("不支持的 hook 阶段 %s", p.stage)
	}
	return p, nil
}
