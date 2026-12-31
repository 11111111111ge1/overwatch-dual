# TODO

以下为当前项目的功能进度与后续规划（结合现有 Go + Wails 桌面端与 `internal/`、`scripts/` 实现状态整理）。

## 1. 安装 / 卸载引导与 VHDX 文件夹挂载

- [x] **VHDX 无盘符文件夹挂载改造（NTFS Volume Mount Point）**
  - [x] 将 VHDX 挂载方式从独立盘符（`R:\`）改为无盘符空 NTFS 文件夹挂载（默认 `<RuntimeDir>\Mount`，支持自定义），“此电脑”不再出现多余虚拟盘
  - [x] Win32 挂载点检测（`GetVolumeNameForVolumeMountPointW` + `GetVolumeInformationW` + 宿主 NTFS 校验）与 `Add-PartitionAccessPath` / `Remove-PartitionAccessPath` 生命周期管理
- [x] **首次安装向导（Install Wizard）**
  - [x] 自动检测系统环境（Windows 版本、ReFS / Dev Drive 支持、磁盘剩余空间，支持自动适配 ReFS VHDX 或差分 VHDX）
  - [x] 引导选择或自动识别战网安装路径与国服/国际服游戏目录
  - [x] 分步串联现有能力：`CreateVHDX` → `MountVHDX` → `TestBlockClone` → `MigrateDualVersions` → 战网 `product.db` 绑定引导 → `CreateDesktopShortcuts`
  - [x] 支持中断续跑（自动计算已完成步骤与建议继续步骤）与单步重试
- [x] **卸载与清理向导（Uninstall Wizard）**
  - [x] 提供卸载预设与自由勾选：仅删快捷方式与配置 / 弹出 VHDX 保留磁盘文件 / 完全卸载并删除 VHDX（自动处理差分基线盘只读属性与父子盘卸载顺序）
  - [x] 清理桌面快捷方式、安全卸载/删除 VHDX、可选清理 `UnifiedAuth` 快照与本地配置/账号本
  - [x] 删除 VHDX 前增加受影响路径/体积预览、高危勾选确认与二次弹窗确认

## 2. 多账号登录功能

> 现状：已实现本地账号本、DPAPI `UnifiedAuth` 快照保存/恢复、`LaunchAndWaitForLogin` 监听新账号。

- [ ] 完善多账号初次登录与批量录入引导（国服 / 亚服 / 美服 / 欧服 / 韩服区服说明与“记住密码”提示）
- [ ] 支持检测登录态/快照失效（例如需重新输入密码或二步验证时），并在账号列表给出明确状态与一键重登入口
- [ ] 支持按账号一键触发“切换区服 → 恢复快照/引导登录 → 启动战网”完整流程
- [ ] 完善多账号切换失败时的回退策略（保留原 `Battle.net.config` 与快照备份）
- [ ] 优化多账号列表筛选、分组（国服/国际服）及备注编辑体验

## 3. GUI 完善与改版

> 现状：已存在基于 Go + Wails 的 `OverwatchDualManager`（`app.go`、`frontend/dist/`），并已搭建独立本地 UI 预览沙箱（`scripts/Start-UIPreview.ps1`）。

- [x] 接入安装/卸载引导页（Wizard UI）与分步进度展示
- [x] 在底部操作栏新增「强制关闭游戏」按钮及确认/卡死告警弹窗（改版前位于左侧边栏）
- [x] 搭建可脱离开发会话独立运行的本地 UI Mock 预览服务器（支持多场景切换）
- [x] **UI 整体改版**：按战网客户端视觉规范重构为竖向单栏布局，默认仅显示多账号切换页，右上角小齿轮进入设置页，合并快照管理、常用维护、存储部署与引导入口
- [ ] 为可选的账号密码记录功能增加独立的录入、查看/复制与清除交互界面
- [ ] 优化状态反馈（操作进度、错误原因、快捷跳转日志、长时间任务取消能力）
- [ ] （可选）支持系统托盘快捷切换账号与区服、快速关闭游戏

## 4. 强制关闭游戏功能

- [x] 在 `internal/winapi` 与 `app.go` 中实现 `ForceKillProcesses` / `ForceKillGame`（同时覆盖 `Overwatch.exe` 与 `NeacLoader.exe`，权限不足时自动 UAC 提权 `taskkill /F /T` 兜底）
- [x] 后台每 2 秒轮询 `NeacLoader.exe`：超过 30 秒仍未检测到 `Overwatch.exe` 启动时自动唤起窗口并弹出告警确认框；游戏启动或进程退出后自动清除弹窗
- [x] 仅检测到 `NeacLoader.exe` 时一键直接强杀；检测到 `Overwatch.exe` 运行中时二次确认防误触

## 5. 手动记录账号密码（可选，安全存储）

- [ ] 作为**可选项**提供：仅在用户确实需要辅助登录或备忘时开启，默认不要求填写密码
- [ ] **禁止明文存储**：使用 Windows DPAPI 或 Windows 凭据管理器（Credential Manager）加密保存，与现有 `UnifiedAuth` 快照策略一致
- [ ] 支持按账号手动录入、修改、删除记录的账号/密码（以及可选备注，如二步验证方式提示）
- [ ] 界面默认掩码显示，提供“临时显示”与“一键复制”按钮（复制后可提示或定时清空剪贴板）
- [ ] 日志、配置导出、错误提示中严格脱敏，确保绝不输出密码原文

## 6. 自动化测试与工程化

- [x] 补齐后端核心模块的隔离单元测试（`main_test.go`、`app_test.go`、`internal/config`、`internal/battlenet`、`internal/refs`）
- [x] 补充 `internal/winapi` 隔离单元测试（`internal/winapi/winapi_test.go`：覆盖普通目录非挂载点判断与宿主机卷信息解析）
- [x] 配置 GitHub Actions 自动跑 `go test ./...`、`go vet ./...` 与打标签自动打包发布 Release（`.github/workflows/ci.yml`、`.github/workflows/release.yml`）


## 7. Win10 / 较早 Win11 兼容：差分 VHDX 自动降级

- [x] 新增 `StorageMode` 配置项（`auto` / `refs` / `diff`，默认 `auto`）：系统支持 ReFS Dev Drive 时优先使用 ReFS VHDX；Win10、较早 Win11 或 ReFS 创建/块克隆自检失败时自动切换为差分 VHDX（NTFS 父子盘，基于内置 `diskpart`，无需 Hyper-V）
- [x] 实现只读基线盘（`Overwatch-Base.vhdx`）+ 双差分盘（`Overwatch-CN.vhdx` / `Overwatch-Global.vhdx`）创建、智能零写入差量迁移、按需换挂切换与安全卸载清理
- [x] 更新安装/卸载向导、工具箱、设置页、本地 UI 预览沙箱（新增 Win10 差分场景）与配套 PowerShell 脚本
- [x] 补充差分 VHDX 生命周期、自动降级与智能覆盖单元测试
- [ ] （可选）支持差分模式在多次大赛季更新后“重建差分基线”以回收冗余空间

## 8. 已知问题与可靠性增强（VHDX 异常关机挂载恢复）

> 问题记录（2026-12-26 实测复现）：系统在 VHDX 挂载状态下发生异常断电/重启（`Kernel-Power 41`）后，VHDX 头部会保留非零 `LogGuid`（未重放的脏事务日志）。此时 PowerShell 的 `Get-DiskImage` 以及 `Mount-DiskImage`（本质为 `DiskImage.cdxml` 实例方法，挂载前会先隐式通过 `StorageWMI` 执行只读探测 `OpenVirtualDisk(GetInfoOnly=true, ReadOnly=true)`）均会被 `vhdmp.sys` 拒绝（`0xC0000022` / `HRESULT 0x80070005`），导致挂载脚本直接以退出码 `1` 失败；而绕过 `StorageWMI` 的 `diskpart`（`select vdisk` + `attach vdisk`）可直接以读写模式重放脏日志并成功挂载。该问题同时影响盘符模式与新版文件夹挂载模式。

- [x] **挂载脚本脏日志容错与 `diskpart` 自动兜底**：改造 `internal/refs/deploy.go`（`MountVHDX`）、`internal/refs/diff_vhdx.go`（`MountDiffVHDX`）及 `scripts/Mount-OverwatchDrive.ps1`，当 `Get-DiskImage` / `Mount-DiskImage` 报访问被拒绝（`0x80070005`）时自动回退到 `diskpart`（`select vdisk file="..."` + `attach vdisk`）完成读写挂载与脏日志重放，再继续校验分区并绑定挂载点
- [x] **文件夹挂载点异常残留清理**：在无盘符 NTFS 文件夹挂载前，检测并安全清理因异常关机残留的悬空卷挂载点（`ReparsePoint` / `mountvol <dir> /D`），避免挂载报目录被占用
- [x] **提权脚本错误详情回传**：为 `RunElevatedPowerShell` 增加临时错误日志捕获并在失败时回传到 GUI Debug 控制台与 `app.log`，不再仅提示模糊的 `退出码 1`；同时区分 UAC 取消（`ERROR_CANCELLED`）与脚本异常，并在已提权上下文下跳过冗余 `runas`
- [x] （可选）**开机自动挂载（计划任务）**：提供一键开启/关闭以 `SYSTEM` 权限在系统启动时静默挂载 VHDX 的计划任务（复用主程序 `--auto-mount --config` 无界面子命令，接入新版安装引导第 5 步、设置页与卸载向导联动），解决每次重启后“未挂载”与重复弹 UAC 的问题

## 9. GitHub 自动更新

- [x] **版本检测与更新提示**：内置构建版本号（通过 `-ldflags` 注入 `internal/updater.Version` / `Commit` / `BuildDate`），支持启动静默检查与设置页手动检查 GitHub Releases 最新版本，展示更新日志（Release Notes）与版本对比
- [x] **下载与完整性校验**：支持从 GitHub Release 下载最新可执行文件，实时展示下载进度，并基于 Release 附带的 `SHA256SUMS.txt` 或 GitHub API `digest` 严格验证 SHA-256 完整性（支持自定义下载加速镜像前缀并自动回退直连）
- [x] **应用内安全自更新与回滚**：下载校验通过后，动态定位当前运行中的可执行文件，通过临时 PowerShell 替换脚本等待进程退出、备份旧版、覆盖新文件并二次校验 SHA-256 后自动重启；更新或校验失败时自动回滚至旧版本
- [x] **发布流水线联动**：配合第 6 节的 GitHub Actions（`.github/workflows/release.yml`）自动构建 `OverwatchDualManager.exe` 与 `SHA256SUMS.txt` 并发布 Release，形成完整的发版与客户端自动更新闭环

