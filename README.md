# GWT · Git Worktree Tools

在同一个项目里并行开发多个分支。Go 版提供命令行和中文终端界面，使用系统 Git，在 Windows 上通过 Junction 共享开发工具配置。工作区的文档、代码和 CodeGraph 索引相互独立。

## Windows 一键安装

先安装 Git for Windows，确保终端能运行 `git --version`。安装只使用当前用户的目录和 PATH，无需管理员权限。

- **使用安装包**。将 `gwt-windows-amd64.zip` 完整解压后双击 `install.cmd`，无需安装 Go。升级时解压新包，再运行一次。
- **使用源码**。安装 Go 1.25 或更高版本后，双击仓库根目录的 `install.cmd`。每次都会先构建当前源码。运行 `.\build.ps1 -Package` 可在 `dist` 生成独立安装包。

安装后在新终端检查命令路径，进入任意 Git 仓库即可使用。

```powershell
Get-Command gwt
gwt help
gwt ls
gwt tui
```

默认程序是 `%USERPROFILE%\.gwt\gwt.exe`。直接编辑同目录下的 **`config.json`**，下次启动即生效，无需重新构建。建议用 UTF-8 保存。安装和升级遵循以下规则。

- 首次安装从包内的 `config.example.json` 创建配置。只有旧版 `config.defaults.json` 时，沿用该文件的内容。已有 `config.json` 原样保留，全局 Hook 和任务记录也会保留。
- 旧版 `gwt.ps1` 和 `gwt.cmd` 可能优先于 `gwt.exe`。安装器会在同目录将它们改名为 `*.bak`，已有同名备份时另加唯一编号。显式调用旧脚本的快捷方式须改为调用 `gwt.exe`。如需恢复旧版，关闭 GWT，移走 `gwt.exe`，将对应的两个备份改回原名。
- 安装器只在用户 PATH 缺少安装目录时添加它。若终端仍找到旧命令，可用 `Get-Command gwt -All` 查看冲突，或直接运行 `& "$HOME\.gwt\gwt.exe" help`。程序被占用时请等后台任务结束并关闭 GWT 再升级。
- 已设置 `GWT_HOME` 时，安装和运行都使用该目录。安装时请使用绝对路径，安装器不会替你持久化这个变量。临时试装时先指定新的 `GWT_HOME`，再运行 `.\install.cmd -NoPath`，可跳过修改 PATH。

## 只构建和试用

构建需要 Go 1.25 或更高版本和 Git。建议使用 Windows Terminal。下面的命令在本仓库根目录运行，编译产物写入 `dist\gwt.exe`，不会安装到系统或修改 PATH。

```powershell
.\build.ps1
$gwt = (Resolve-Path -LiteralPath .\dist\gwt.exe).ProviderPath
& $gwt help
& $gwt ls --json
& $gwt tui
```

也可以直接用 `go build -mod=readonly -trimpath -o dist/gwt.exe ./cmd/gwt` 编译。Windows 构建脚本默认选择 amd64，即使本机 Go 工具链是 32 位也能构建 64 位程序。交叉编译时可给脚本传入 `-Arch arm64` 或 `-Arch 386`。

未安装时可用上面的 `& $gwt` 调用新程序，与旧版并用。两版默认共用 `~/.gwt`，进入界面和只读查询不会重写配置。首次交互创建和编辑 Hook 时，确认保存才会写入清单。

在另一个测试仓库中试用时，可以临时指定 `$env:GWT_HOME = Join-Path $env:TEMP 'gwt-sandbox'`。结束后恢复之前的值或关闭该终端。这个设置只隔离用户配置、全局 Hook 和任务记录，Git 操作和项目 Hook 仍作用于当前仓库。**同一工作区不要同时使用不同的 GWT_HOME**，它们没有共用操作锁。

## 日常使用

在主仓库或任意附加工作区的子目录运行。已安装时直接使用 `gwt`。仅试用时将下面的 `gwt` 替换为 `& $gwt`。

```powershell
gwt branches
gwt create order-import -b main
gwt status order-import
gwt codegraph status order-import
gwt delete order-import --dry-run
```

如果主仓库是 `D:\src\store`，默认将在 `D:\src\store-worktrees\order-import` 检出 `feature/order-import`。基础分支默认是本地 `master`，只有 `main` 的仓库请显式使用 `-b main`。已登记的同名工作区会复用并补跑创建 Hook。已有分支直接挂载，分支已在别处检出时复用对应的附加工作区，不重置分支。未登记的同名目录不会被接管。

| 命令 | 行为 |
| --- | --- |
| `gwt`、`gwt tui` | 打开终端界面。无交互终端时，无参数命令输出列表 |
| `gwt ls`、`gwt branches` | 列出 Git 工作区、本地分支 |
| `gwt path [name]`、`gwt path --main` | 选择或指定工作区，返回绝对路径。单独的 `--main` 指主目录，与分支名称无关 |
| `gwt create [name] [-b <base>]` | 创建、挂载或复用。终端内省略名称会进入向导 |
| `gwt status [name]` | 汇总变更和索引。指定附加工作区时还会展示删除预检 |
| `gwt delete [name] [--dry-run] [--keep-branch]` | 不带参数时进入选择和预检。带名称时遵循下方的删除规则 |
| `gwt hook [name] [-s on-create\|on-delete]` | 运行指定阶段，默认 `on-create`。在附加工作区内可省略名称 |
| `gwt hook [name] --only <脚本名>` | 只补跑本次指定的创建 Hook，可重复传入 `--only` |
| `gwt hooks run [name] [-s <stage>]` | 等价于 `gwt hook`，也兼容 `run-hook` 和 `run-hooks` |
| `gwt hooks` | 编辑当前项目启用的全局 Hook。管道中或传入 `--json` 时只列出脚本 |
| `gwt update [工作区] [--dry-run]` | 获取指定工作区的上游，仅快进，不推送。省略工作区时更新当前目录所属工作区 |
| `gwt merge <来源分支> <目标分支> [--dry-run] [--no-push]` | 将来源分支合并到目标分支：来源的提交进入目标，来源分支不变。执行顺序为更新目标 → 在目标合入来源 → 推送目标；加 `--no-push` 只合并不推送 |
| `gwt push [工作区\|分支] [--dry-run]` | 仅推送该分支已核对的提交：先获取上游，本地领先才推送；落后或分叉时停止，不强推 |
| `gwt update-master` | 获取本地 `master` 的配置上游并仅允许快进，列出提交已包含的附加工作区 |
| `gwt codegraph status [name]` | 查询任务状态和日志位置。在附加工作区内可省略名称 |

非交互命令支持 `--json`。成功结果写到标准输出，错误和警告写到标准错误。出错时退出码非零。名称可以写为受管目录名或与其分支一致的全名。手工创建在其他位置的工作区请传 Git 登记的绝对路径，或从 TUI 选择。

### 从 PowerShell 切换目录

子进程无法修改父终端的目录。`gwt path` 将选择器画到终端的标准错误流，标准输出仅返回路径。取消时没有输出。不要将两个流合并。

```powershell
$target = gwt path
if ($LASTEXITCODE -eq 0 -and $target) {
    Set-Location -LiteralPath $target
}
```

也可以把 `path` 换成 `path order-import` 或 `path --main` 直接定位。Windows PowerShell 5.1 捕获含中文的原生命令输出时，应先将当前控制台的输出编码切换为 UTF-8。

### 终端界面

| 按键 | 操作 |
| --- | --- |
| ↑ ↓、`j` `k`、PgUp PgDn | 移动选择或滚动长文本 |
| `/`、Enter、Esc | 过滤工作区或基础分支，应用筛选，取消或清除筛选 |
| Enter、`i` | 查看路径、分支、提交、变更和索引状态 |
| `n` | 输入名称，选择基础分支。首次创建时选择全局 Hook |
| `d` | 只读查看所选工作区的删除计划、风险和阻塞原因。按 `b` 切换是否保留本地分支。只有按 `y` 才执行删除，Esc 取消 |
| `h` | 编辑 Hook。Tab 切换阶段，空格切换单项，`a` 全选，`x` 清空，Enter 保存 |
| `c` | 在所选附加工作区勾选要补跑的创建 Hook。默认全不选，空格切换，`a` 全选，`x` 清空。Enter 看计划，`y` 执行，Esc 返回勾选 |
| `u` | 查看所选工作区的分支和上游，`y` 确认更新。仅在本地落后时更新代码，不推送 |
| `U`（Shift + u） | 旧版小写 `u` 的功能。固定更新本地 `master`，列出已包含的工作区，不清理、不推送 |
| `m` | 只合并：将所选分支（来源）合并到之后选择的目标分支，不推送。语义同 IDEA 的"将 'X' 合并到 'Y'"：来源的提交进入目标，来源分支不变。例：光标停在 `feature/order` 时按 `m` 并选择 `dev`，即把 `feature/order` 合并到 `dev`，结果保留在本地，需要发布时再按 `p`。Enter 看计划，`y` 确认 |
| `M`（Shift + m） | 合并并推送：同 `m`，但合并成功后把目标分支推送到其上游 |
| `p` | 仅推送所选分支：获取上游后，本地领先才推送已核对的提交；落后或分叉时停止，不强推 |
| `r` | 重新读取本地工作区列表、文件变更、master 包含情况和索引状态，不获取远端代码。索引运行时列表自动刷新 |
| `l`、`?`、`q` | 查看所选工作区的索引日志末尾、查看按键说明、退出 |

列表中的 `*` 表示当前目录所属工作区，`+`、`~` 和 `?` 分别是已暂存、已修改和未跟踪条目数。列表把未跟踪目录合并计数，预检会展开文件。合入状态只看本地 `master` 是否包含分支的最新提交。squash、rebase 或 cherry-pick 后提交 ID 变化时，结果可能显示未包含。缺少 `master` 时合入状态未知，`update-master` 不会改动其他分支。

### 只补跑部分创建 Hook

例如刚补了主仓库的工具配置，希望只同步配置文件。在列表按 `c`，勾选 `sync-config.ps1`，按 Enter 核对工作区和脚本，再按 `y`。不会同时启动 CodeGraph，也不会改变 `h` 保存的清单。

```powershell
gwt hook order-import --only sync-config.ps1
gwt hook order-import --only global/sync-config.ps1 --only project/prepare.ps1
```

只在当前启用的创建脚本中选择，沿用原来的执行顺序和参数。全局和项目脚本同名时必须用 `global/`、`project/` 区分。任一指定脚本不存在或未启用时整次取消。完整创建、复用和未传 `--only` 的补跑仍执行全部已启用脚本。删除 Hook 不支持部分执行。

### 更新工作区和合并到环境分支

假设 `feature/order-import` 是需求分支，`dev` 已在另一个工作区检出并跟踪 `origin/dev`。进入任一工作区即可操作，无需手动切换目录。先用下面两条命令核对目标路径、分支、提交和上游。预览只检查本地状态，不访问远端，无法预知最新提交、合并冲突或远端权限。

```powershell
gwt update dev --dry-run
gwt merge feature/order-import dev --dry-run
```

只需要同步代码时运行 `gwt update dev`。可用工作区名、完整分支名或 Git 登记的绝对路径，重名时用路径。GWT 只获取该分支配置的上游。本地落后时快进，即把分支和目录更新至上游提交，不生成合并提交。本地领先时保留提交，双方都有新提交时停止。没有上游时先手动核对跟踪分支。

**运行 `gwt merge feature/order-import dev` 会直接合并并推送**，已经包含更新步骤。方向同 IDEA 的"将 'X' 合并到 'Y'"：即把 `feature/order-import` 合并到 `dev`，`dev` 更新并推送，`feature/order-import` 保持不变。只想合并、稍后手动发布时加 `--no-push`（同界面 `m`），随后可用 `gwt push dev` 单独推送（同界面 `p`）。命令行使用完整本地分支名，目标必须在本仓库唯一的工作区检出、跟踪同名远程分支且只有一个推送地址。来源可以是未检出的本地分支。合入的是本地来源提交，不自动拉取或推送来源分支。

1. 检查双方工作区。未提交改动不再一律拦截：与合并内容不冲突时放行并保留在目标目录；已暂存的内容、会与合并冲突的改动或未完成的 Git 操作会让 Git 拒绝合并，现场保持原样交给你手动处理。获取目标上游后，若目标分叉，或有未推送提交且本次要推送，停止并交由手动处理。
2. 更新目标，在目标目录执行普通合并。能快进时快进，必要时生成合并提交。已包含来源时不产生新提交。冲突时保留目标目录里的冲突和已完成的更新，不推送。进入提示的目录用 `git status` 查看，解决冲突并暂存后执行 `git merge --continue`，核对后手动推送。要取消本次合并可用 `git merge --abort`。
3. 复核分支、提交和本地改动，仅向目标上游推送已核对的提交，不强推。推送失败时保留本地结果，请检查远端状态后手动处理。GWT 不会自动暂存、清空改动或回退已完成的步骤。

## 删除和归档

**`gwt delete <name>` 会强制移除工作区并删除对应本地分支，无额外确认。** 未提交的代码、忽略文件、只在暂存区里的版本都可能丢失。建议先运行 `gwt delete <name> --dry-run` 或在 TUI 按 `d`。加 `--keep-branch` 只保留本地分支，仍会移除目录。

- 预检只展示 Git 状态、分支、启用脚本、备份来源与目标以及已知阻塞原因，不执行 Hook。实际复制时才检查内容冲突、权限和空间。命令行预检和下一次删除是两次独立调用。
- TUI 确认时再检查分支、HEAD、Git 报告的文件变更和删除 Hook。忽略文件不在 Git 状态清单中。操作锁不能阻止编辑器写入，请先保存并暂停修改。
- 默认把附加工作区 `docs` 下的磁盘内容复制到主仓库 `docs/local`，包含被忽略的文档和附件。`docs/local/a.md` 会归档为 `docs/local/a.md`，不多套一层 `local`。
- 同名同内容复用，目录中有冲突时整个目录另存为 `需求-2`、`需求-3`，根文件冲突时保留扩展名，如 `notes-2.md`。文件按 SHA-256 校验，不覆盖旧备份。
- 旧版共享的 `docs` 根链接会跳过归档，清理时只解绑。源内部链接、目标链接、复制校验失败或删除 Hook 报错都会中止删除。已完成的复制和自定义脚本副作用不会自动撤销。
- **Windows 目录链接保护**。Git for Windows 强制删除工作区时可能沿 Junction 删除链接目标中的文件。Go 版会在所有删除 Hook 完成后检查整个工作区，包括被忽略的目录。残留目录链接或检查失败都会阻止调用 Git。请确认链接归属，恢复 `cleanup.ps1` 和对应目录配置，或自行确认并解绑。请勿直接递归删除链接目录。
- 主工作区、当前工作区、Git 锁定或正在运行 GWT 索引任务的工作区受保护。若目录内还有本仓库登记的其他工作区，需先移出内层工作区。请单独检查嵌入的其他仓库和忽略目录。
- 默认保护 `dev`、`test`、`uat`，列表标注 `[保护]`。命中 `protectedWorktrees` 时，GWT 禁止删除目录、保留分支删除以及单独执行删除 Hook。保护不影响更新和作为合并目标，直接使用 Git 不受这份配置限制。
- `gwt hook <name> -s on-delete` 会**实际归档并解绑**，保留工作区和分支。直接调用 `git worktree remove` 会绕过 GWT Hook。

## 配置与扩展

配置按 [程序内置默认值](internal/config/defaults.json)、`~/.gwt/config.defaults.json`、`~/.gwt/config.json` 的顺序加载。文件可省略，兼容 UTF-8 BOM 和字符串外的 `//` 行注释。保存清单时会重新序列化 JSON，保留其他项目和额外字段，去掉注释。新版本之间会检查同一阶段的并发编辑，冲突时重新打开设置。

```json
{
  "defaultBaseBranch": "master",
  "branchPrefix": "feature/",
  "protectedWorktrees": ["dev", "test", "uat"],
  "syncDirs": [".claude", ".codex", ".agents"],
  "syncFiles": ["AGENTS.md", "CLAUDE.md"],
  "localDirs": ["docs"],
  "projects": {
    "D:/src/store": {
      "protectedWorktrees": ["dev", "test", "uat", "release/stable", "D:/work/qa"],
      "on-create": ["sync-config.ps1"],
      "on-delete": ["backup-files.ps1", "cleanup.ps1"],
      "hookArgs": {
        "on-delete": {
          "backup-files.ps1": [
            {
              "Source": "${worktreePath}/docs",
              "Target": "${mainRepoPath}/docs/local",
              "FlattenDirectories": ["local"]
            },
            {
              "Source": "${worktreePath}/drafts",
              "Target": "${mainRepoPath}/archive/${worktreeName}"
            }
          ]
        }
      }
    }
  }
}
```

项目键为主仓库绝对路径。上例只对 `D:/src/store` 关闭自动索引、额外归档草稿并扩展保护名单。全局 `branchPrefix` 设为 `""` 时直接以工作区名称创建分支。项目可以覆盖 `localDirs`、两个阶段的启用清单以及 `hookArgs`。

`protectedWorktrees` 中的每项匹配完整工作区目录名、完整本地分支名（均忽略大小写）或绝对路径，不做子串匹配。项目名单整体替换全局名单，省略时继承，`[]` 关闭该项目的名单保护。即使目录叫 `integration`，只要检出 `dev` 也会受到默认保护。

- `sync-config.ps1` 由 Go 创建缺少的目录链接和文件副本，不覆盖已有内容。`localDirs` 中的一级目录和 `.codegraph` 不作为共享目录。修改 Junction 内文件会同时影响主仓库。
- `init-codegraph.ps1` 在其他创建 Hook 之后调度后台任务。`backup-files.ps1` 和 `cleanup.ps1` 负责备份和解绑。沿用这些脚本名便于复用旧清单，四个内置处理器可以脱离旧安装运行。
- 全局脚本在 `~/.gwt/hooks/<阶段>/`。原装旧脚本按内容识别，避免重复执行，手工定制的同名脚本交给 PowerShell。清单为 `"all"` 时包含将来新增的脚本，文件名数组只启用列出的脚本，`[]` 关闭该阶段全部全局脚本。
- **仅对可信仓库执行创建、删除和补跑命令。** 主仓库 `.gwt/hooks/<阶段>/` 的项目脚本默认执行，不受全局清单控制。按 `c` 或使用 `--only` 时只执行选中的脚本。先运行全局脚本，再运行项目脚本，各目录按文件名排序，创建阶段名为 `init-codegraph.ps1` 的脚本统一最后运行。创建 Hook 失败会告警，删除 Hook 失败会阻止删除。
- `hookArgs` 可在全局和项目中设置。对象执行一次，对象数组按顺序执行多次，同阶段同名脚本的项目配置整组替换默认参数。备份的 `Source` 为文件或目录，`Target` 为目录，相对路径从调用者所在目录解析。目标不能与源或待删除工作区重叠。

自定义脚本使用 Windows PowerShell 5.1，含中文时请保存为 UTF-8 BOM。下面的例子放在项目的 `.gwt/hooks/on-create/show-path.ps1`，可以从 `hookArgs.on-create` 传入 `"show-path.ps1": { "Label": "订单" }`。

```powershell
[CmdletBinding()]
param([string]$Label = '工作区')

Write-Host "$Label $worktreeBranch  $worktreePath"
```

可用上下文包括 `mainRepoPath`（兼容 `mainProjectPath`）、`projectName`、`worktreePath`、`worktreeName`、`worktreeBranch`、`gwtHome`、`stage`、`action`、`syncDirs`、`syncFiles`、`localDirs`。JSON 参数中的 `${变量名}` 只展开一次，数组变量应作为完整参数值传入。脚本可直接读取这些变量，或声明同名上下文参数。

## CodeGraph 可选集成

找不到 `codegraph` 时跳过索引。已安装时，由同一可执行文件启动后台进程，创建命令无需等待扫描。使用 `gwt codegraph status <name>` 查看进度，状态与日志位于 `~/.gwt/jobs/codegraph/<路径摘要>/`。

- 已有完整索引会保留。未完成的索引不会被自动覆盖，请先检查日志和占用进程。
- 快照复用针对 Windows npm 安装的 CodeGraph 1.3.1，需要 Python 3 的 SQLite 标准库和该包自带的 Node、SDK。快照和增量同步脚本已嵌入程序。其他版本、源锁被占用或不能复用时回退到独立的 `codegraph init`。
- 快照校验后，后台进程持有工作区索引锁直到增量同步结束。同步失败时保留已发布的快照，查看错误日志，确认无进程占用后再用 CodeGraph 同步。补跑创建 Hook 会保留已有完整库。
- 任务状态包括 `none`、`queued`、`running`、`completed`、`failed`、`interrupted`。同一工作区的活跃任务会去重。使用相同配置目录时兼容旧版任务锁。

## 开发与验证

[入口](cmd/gwt/main.go) 分派前台命令和索引进程。[CLI](internal/cli) 和 [TUI](internal/tui) 共用 [工作区服务](internal/gwt)。Git 操作在 [gitrepo](internal/gitrepo)，用户配置与脚本在 [config](internal/config) 和 [hooks](internal/hooks)，目录与归档在 [managedfs](internal/managedfs)，后台任务在 [jobs](internal/jobs)，操作系统差异集中在 [platform](internal/platform) 和目录链接实现。

```powershell
.\build.ps1 -Test -Package
go mod verify
python -B .\internal\jobs\tests\codegraph-snapshot.tests.py
```

`-Test` 运行 `go vet` 和 `go test` 后构建，再用临时目录和 `-NoPath` 验证安装、外置配置和升级。`-Package` 仅打包程序、安装脚本、配置模板、README 和许可证。交叉编译时请在目标架构上运行测试。真实索引测试默认跳过，在具备上述依赖的 Windows 终端中设置 `$env:GWT_REAL_CODEGRAPH = '1'` 后再次运行 `.\build.ps1 -Test` 即可启用。日常使用只需可执行文件和 Git，自定义 PowerShell Hook 与索引功能按需依赖外部工具。
