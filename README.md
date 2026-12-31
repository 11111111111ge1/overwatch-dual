# Overwatch Dual Manager（守望先锋双服 & 多账号管理器）

Windows 上管理战网版《守望先锋》国服与国际服双版本的开源工具集，支持 **ReFS 写时复制块克隆（Win11 22H2+）** 与 **差分 VHDX（NTFS 父子盘，兼容 Win10 与全部 Win11）** 自动适配，采用**无盘符 NTFS 文件夹挂载**，并提供基于 Go + Wails 的战网风格桌面管理界面（`OverwatchDualManager`）。

## 核心特性一览

- **双模虚拟磁盘自动适配（无盘符文件夹挂载）**：
  - 默认 `StorageMode = auto`，自动优先使用 ReFS VHDX；Win10、较早 Win11 或 ReFS 创建/块克隆自检失败时自动降级为差分 VHDX（NTFS 父子盘，无需 Hyper-V）。
  - 统一采用 NTFS 卷挂载点（默认 `<RuntimeDir>\Mount`），“此电脑”中不会出现多余虚拟盘符。
- **单源极简安装向导（5 步引导）**：
  - 无需事先准备双份游戏，只需电脑上已安装任意一个战网版《守望先锋》即可开始；迁移时自动衍生另一版本并通过 `pending-init.json` 跟踪首次增量更新。
  - 自动枚举本机磁盘与可用空间，迁移完成后自动将程序本体集中复制到运行目录，并提供战网目录绑定图文指引与账号录入。
- **战网风格单栏多账号管理 + DPAPI 登录态快照**：
  - 覆盖 `CN`（国服）、`TW`（亚服）、`KR`（韩服）、`US`（美服）、`EU`（欧服）五区服；切服时自动联动对应的国服/国际服游戏数据。
  - 支持「启动战网并监听新账号登录」（最长 3 分钟；仅在目标区服明确且首位账号变化时自动登记，单纯切区或配置改写不视为成功登录；同账号跨区请手动确认添加）、账号备注编辑、账号专属桌面快捷方式，以及基于 Windows DPAPI 的本地 `UnifiedAuth` 登录态快照备份与合并恢复。
- **安全与隐私保护**：
  - **主播模式**：隐藏界面中的邮箱、手机号、BattleTag、路径、账号备注和原始错误等详情，并暂停应用磁盘日志追加。关闭主播模式后可查看详情；旧日志不会自动删除。
  - **Debug 模式**：可拖动、可缩放的悬浮实时日志控制台（支持一键复制与清空）。
- **`NeacLoader.exe` 30 秒卡死告警与强制关闭游戏**：
  - 后台每 2 秒轮询游戏进程；若 `NeacLoader.exe` 驻留超过 30 秒而 `Overwatch.exe` 仍未启动（常见于国服管理员授权失败卡在“正在游戏中”），自动唤起窗口弹窗提示；底部操作栏常驻「强制关闭游戏」按钮（权限不足时自动 UAC 提权 `taskkill /F /T` 兜底）。
- **GitHub Releases 自动更新与安全回滚**：
  - 支持启动静默检查与设置页手动检查新版本、展示 Release Notes、可选自定义下载加速镜像前缀；
  - 下载完成后严格执行 **SHA-256 完整性校验**，通过临时 PowerShell 脚本自动备份旧版、替换新文件并重启。等待新版首次状态与界面初始化成功后发送就绪通知；超时或异常退出执行回滚。

## 存储方案对比（ReFS VHDX vs 差分 VHDX）

默认配置 `StorageMode = auto`（支持在配置或安装向导高级选项中手动指定 `auto` / `refs` / `diff`）。若运行目录中已存在对应的 `.vhdx` 文件，程序会优先按已部署模式运行，避免误切换。

| 对比维度 | ReFS VHDX（Dev Drive） | 差分 VHDX（NTFS 父子盘） |
| :--- | :--- | :--- |
| **适用 Windows 版本** | Windows 11 22H2 及以上（支持 `Format-Volume -DevDrive`） | Windows 10 与全部 Windows 11（家庭版同样原生支持） |
| **是否需要 Hyper-V** | 不需要（基于系统内置 `diskpart` 与 `Mount-DiskImage`） | 不需要（基于系统内置 `diskpart` 与 `Mount-DiskImage`） |
| **虚拟磁盘文件结构** | 单一动态 VHDX（`Overwatch-ReFS.vhdx`），卷内含 `Overwatch` 与备用目录 `Overwatch-CN` / `Overwatch-Global` | 1 个只读父盘 + 2 个差分子盘（`Overwatch-Base.vhdx` 只读基线 + `Overwatch-CN.vhdx` + `Overwatch-Global.vhdx` 及 `diff-state.json`） |
| **空间节省原理** | ReFS 写时复制块克隆（同卷 `CopyFileW`），相同文件共享物理数据块 | 共享只读基线盘，仅在各自差分子盘记录差异块（双源迁移时按 SHA-256 跳过相同文件实现零写入） |
| **跨服切换与 UAC 需求** | 已挂载时**零 UAC** 卷内原子重命名目录（仅首次挂载需 UAC） | 通过**单次 UAC** 换挂目标差分盘到同一固定挂载目录（目标盘已挂载则免 UAC） |
| **同版本切号 UAC 需求** | **零 UAC**（优雅关闭战网、恢复 DPAPI 快照并置顶账号配置） | **零 UAC**（优雅关闭战网、恢复 DPAPI 快照并置顶账号配置） |
| **新赛季自动去重** | **支持**（版本前两位一致、开关启用、游戏与战网/Agent 均不运行时才尝试；先验证当前卷的复制节省效果，统计逻辑文件量和卷空间变化估算） | **不支持**（受只读基线父子盘结构限制） |

## 系统要求与前置条件

- **宿主机挂载文件夹必须位于 NTFS 分区**：`MountDir`（默认 `<RuntimeDir>\Mount`）所在宿主机分区必须为 NTFS，且挂载目标必须是空文件夹（非磁盘根目录、非符号链接或重解析点）。
- **VHDX 路径必须为纯 ASCII 字符**：`RuntimeDir` 及所有 `.vhdx` 路径仅可使用纯 ASCII 字符（不可含中文或特殊字符），以确保系统内置 `diskpart.exe` 脚本正常执行。
- **游戏与空间准备**：
  - 需提前安装至少一份战网版《守望先锋》与战网客户端（`Battle.net Launcher.exe`）；无需 Steam 版。
  - 安装迁移期间建议目标磁盘预留约 **200 GB** 临时可用空间（VHDX 为动态扩展，容量上限可在 `100–2048 GiB` 间配置，默认 `200 GiB`）。

## 使用指南

### 1. 主界面与设置结构

应用采用紧凑的战网风格竖向单栏布局：

- **默认主视图（多账号切换）**：顶部提供「使用国服账号启动 / 使用国际服账号启动」快捷入口与「仅切目录与账号，不启动战网」选项；下方为按区服筛选的多账号列表（支持一键切换、编辑备注、生成账号专属桌面快捷方式、删除）；底部操作栏常驻「强制关闭游戏」。
- **设置页（右上角齿轮按钮）**：分为三个子页签：
  - **常规设置**：切换与显示开关（主播模式、Debug 模式、自动去重、启动静默检查更新）、**版本与 GitHub 自动更新**（当前版本、检查更新、可选下载镜像前缀）、默认账号与语言、VHDX 存储与目录配置、高级路径覆盖。
  - **快照管理**：查看与手动保存当前账号的本地 DPAPI `UnifiedAuth` 快照，支持一键恢复或删除。
  - **存储与工具**：安装/卸载向导入口、常用维护（挂载 VHDX、优雅关闭战网、更新桌面双快捷方式）、环境前置检查、VHDX 存储部署与校验工具箱。

### 2. 五步首次安装向导

首次启动（未检测到受管 VHDX 时）会自动进入安装引导，也可随时从「设置 → 存储与工具」进入：

1. **安装前说明**：了解目录迁移、临时空间预留与 VHDX 目录操作注意事项。
2. **定位游戏文件**：自动探测战网启动器与《守望先锋》游戏目录，读取 `.build.info` 自动识别国服/国际服分支。
3. **选择安装位置**：自动列出本机可用磁盘与剩余空间，选择目标运行目录（可选展开高级 VHDX 设置调整存储模式、挂载点、卷标与容量）。
4. **自动创建与迁移**：依次执行创建并挂载 VHDX 文件夹 → 存储自检（ReFS 块克隆 / 差分读写；自动创建的新盘允许安全降级，已有盘自检失败只停止并保留原盘）→ 迁移游戏文件与 SHA-256 校验，并自动将管理器程序复制到运行目录。
5. **绑定战网目录与登录账号**：按界面图文指引在战网中将《守望先锋》安装位置指向 `<MountDir>\Overwatch`（实时校验 `product.db`），录入常用区服账号并可选创建桌面双快捷方式。

### 3. 安全卸载向导

在「设置 → 存储与工具」点击「卸载 VHDX 文件夹」进入卸载引导：

- 提供三种快捷预设（仅删快捷方式与配置 / 卸载 VHDX 并删快捷方式 / 完全卸载并删除 VHDX）及 5 项独立勾选项。
- 删除 VHDX 前会展示受影响文件清单与体积预览，并要求高危勾选确认；若卸载挂载点失败则中止删除磁盘文件以防损坏；差分模式下仅在全部子盘已确认删除之后处理只读父盘；子盘删除失败会保留父盘、状态与配置。快照清理使用同一预览清单与指纹，只删除可确认归属的快照，保留其他文件；清单变化需重新确认。

### 4. 命令行快捷启动参数

桌面快捷方式（国/国际双快捷方式或账号专属快捷方式）与外部调用支持以下参数（无黑框紧凑窗口模式执行）：

- `--switch CN` / `--switch Global`（兼容 `-switch` 与 `--switch=`）：切换到国服或国际服。
- `--switch-account <账号>` / `--account <账号>`（兼容 `-account` 与 `=`）：指定目标战网账号。
- `--region <区服>` / `-r <区服>`（支持 `CN`、`TW`、`KR`、`US`、`EU`，兼容 `-region` 与 `=`）：指定目标战网区服并自动联动对应游戏数据。
- `--nolaunch` / `-nolaunch`：仅执行目录/VHDX 与账号配置切换，不启动战网客户端。

示例：

```powershell
OverwatchDualManager.exe --switch CN
OverwatchDualManager.exe --switch-account player@example.com --region TW
OverwatchDualManager.exe --switch Global --nolaunch
```

### 5. 自动更新与发版说明

- **客户端更新**：开启「启动时静默检查 GitHub 新版本」后，每次启动会在后台查询 GitHub Releases；也可在「设置 → 常规设置」手动点击「检查更新」。若网络访问 GitHub 较慢，可配置下载加速镜像前缀（例如 `https://gh-proxy.com/`）；所有更新包均在本地强制校验 SHA-256，校验失败立即删除。
- **自动发版流水线**：向 GitHub 推送 `v*` 标签（例如 `git tag v1.0.0 && git push origin v1.0.0`）或在 Actions 中手动触发 `Release` 工作流，CI 将自动运行全量单元测试、`go vet`、注入版本信息构建 `OverwatchDualManager.exe`、生成 `SHA256SUMS.txt` 并发布 GitHub Release。
- **注意**：GitHub Releases 匿名检查更新要求仓库为公开状态；若仓库保持私有，可手动下载构建产物或后续公开仓库后即可启用客户端一键更新。

## 目录结构

```text
.
├── .github/workflows/
│   ├── ci.yml                     # 自动运行 go test / go vet 与生产构建校验
│   └── release.yml                # 打 v* 标签自动构建发布 EXE 与 SHA256SUMS.txt
├── build/
│   ├── appicon.png                # 应用源图标
│   └── windows/icon.ico           # Windows 可执行文件图标
├── frontend/
│   ├── dist/                      # 嵌入生产二进制的前端静态资源（index.html / style.css / app.js / 图片）
│   ├── dev-mock.js                # 本地 UI 预览沙箱 Mock 后端（不打包进生产版）
│   └── preview-server.mjs         # 独立本地 UI 预览 HTTP 服务器
├── internal/
│   ├── battlenet/                 # Battle.net.config 读写、五区服账号本、DPAPI UnifiedAuth 快照
│   ├── config/                    # 配置持久化、校验与旧 settings.psd1 导入
│   ├── refs/                      # ReFS / 差分 VHDX 生命周期、挂载辅助、单源 pending-init、赛季去重与安装/卸载向导
│   ├── updater/                   # GitHub Releases 版本检测、SHA-256 校验下载与回滚安全自更新
│   └── winapi/                    # Windows API 封装（进程管理、提权强杀、磁盘枚举、NTFS 挂载点与块克隆）
├── scripts/                       # 配套 PowerShell 运维脚本与 UI 预览启动脚本
├── app.go / main.go               # Go + Wails 桌面应用入口、Wails 绑定方法与启动参数解析
├── app_test.go / main_test.go     # 应用层与启动参数单元测试
├── wails.json / go.mod / go.sum   # Wails 与 Go 模块配置
├── README.md                      # 项目说明文档
└── TODO.md                        # 功能进度与后续规划
```

## 本地 UI 预览（无需真实环境）

修改 `frontend/dist/` 界面时可启动独立的本地预览服务器，无需编译 Go、也不会触碰真实 VHDX、战网配置或注册表（需要 Node.js 18+）：

```powershell
# 方式 1：一键启动并打开浏览器（支持 -Port、-Scenario、-NoBrowser）
powershell -ExecutionPolicy Bypass -File scripts\Start-UIPreview.ps1

# 方式 2：直接运行 Node 服务（默认 http://127.0.0.1:4173/）
node frontend\preview-server.mjs --port=4173
```

页面右下角 **「UI 预览沙箱」** 悬浮条（或 URL 参数 `?scenario=<名称>`）支持一键切换 `ready_cn`、`ready_global`、`win10_diff_ready`、`win10_diff_fresh`、`fresh_install`、`vhdx_unmounted`、`season_dedup`、`neac_stalled`、`ow_running`、`quick_switch` 等模拟场景。

## 运行测试与本地构建

回归测试使用临时目录、模拟进程/卷/账号以及语法解析夹具；部分系统查询仅只读。更新测试使用临时模拟程序，不替换本项目现有 EXE、挂载真实 VHDX 或切换实际账号。

```powershell
go test -v -count=1 ./...
go vet ./...
node --test tests/frontend.test.mjs
# 统一入口（-Build 使用临时构建文件，不覆盖现有 EXE）
powershell -NoProfile -File scripts/Run-Tests.ps1 -Build
```

本地构建生产可执行文件（支持通过 `-ldflags` 注入版本号）：

```powershell
# 使用 Wails CLI（自动嵌入图标与版本资源）
wails build -ldflags "-H windowsgui -s -w -X overwatch-dual-gui/internal/updater.Version=v1.0.0"

# 或直接使用 Go 编译
go build -tags production -ldflags "-H windowsgui -s -w -X overwatch-dual-gui/internal/updater.Version=v1.0.0" -o build\bin\OverwatchDualManager.exe .
```

## 注意事项与安全边界

- **差分 VHDX 基线盘必须保持只读**：差分模式下 `Overwatch-Base.vhdx` 必须始终保持只读属性，**切勿手动解除只读并挂载写入**，否则会破坏父子盘块索引导致差分链不可恢复。
- **原始游戏与战网数据边界**：迁移、切服与卸载应保留原始游戏源目录、战网客户端本体及非管理器拥有的数据。切号会在确认目标后修改 `Battle.net.config`（保留可用备份）；快照恢复功能会写入本机 `UnifiedAuth` 注册表，覆盖恢复前验证内容，并尝试保留可恢复的旧状态。不要在实际登录状态或游戏运行中强制操作。
- **DPAPI 快照边界**：本地登录态快照仅保存战网原生 Windows DPAPI 加密值，绝不存储明文密码；重装系统或更换 Windows 用户后 DPAPI 无法解密，重新登录一次即可刷新快照。
- **敏感信息防护**：`.gitignore` 已忽略 `settings.psd1`、`*.vhdx`、`*.exe`、`*.log`、`Snapshots/` 等本地文件，请勿手动强制提交个人账号配置或快照文件。


## 当前工作区验收边界

- 新迁移以完整校验、布局复核和迁移记录为准；旧 ReFS 部署只接受可核实的一活动一备用目录。中断中的复制不能直接当作已完成，也不会自动覆盖已有目录；应保留现有数据，核对后改用独立新目录。
- 挂载及换盘须核对真实虚拟磁盘依赖关系，无法识别时停止。不按容量、卷标猜测磁盘，也不清理无法确认证明其归属的残留挂载点。
- 配置、账号本损坏时应先保留原件并修复，程序暂停依赖这些数据的写入操作。快照和战网配置备份请勿共享。
- 下列真实场景须在可丢弃 Windows 测试环境另行验收：首次增量更新后的双服往返、真实开机挂载和跨权限运行、断电恢复、实际空间节省、真实登录态与更新回滚。当前源码隔离回归不能代替上述测试。
- 本次交接只修源码和测试，不推送、不发布、不替换项目原有 EXE。旧 PowerShell 运维脚本目前仅做语法解析，不代表已经通过上述安全回归；优先使用新 GUI 路径并等待实机验收。
