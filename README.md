# Overwatch Dual (ReFS)

Windows 上管理战网版《守望先锋》国服与国际服双版本的工具集，使用 ReFS 写时复制（Block Cloning）节省磁盘空间，并提供基于 Go + Wails 的桌面管理界面（`OverwatchDualManager`）。

## 目录结构

- `app.go`、`main.go`、`wails.json`、`go.mod`、`go.sum`：Go + Wails 桌面应用入口与配置
- `frontend/dist/`：前端界面资源
- `internal/`：
  - `battlenet/`：战网配置读写、账号识别、本地 DPAPI 登录态快照
  - `config/`：配置管理
  - `refs/`：ReFS 虚拟盘部署、去重与切换逻辑
  - `winapi/`：Windows API 封装
- `scripts/`：配套 PowerShell 运维脚本
  - `settings.example.psd1`：配置模板（复制为 `settings.psd1` 后按需修改）
  - `Create-Overwatch-DevDrive.ps1`：创建 ReFS 虚拟磁盘（VHDX）
  - `Mount-OverwatchDrive.ps1`：挂载 `Overwatch-ReFS.vhdx`
  - `Migrate-Overwatch-ReFS.ps1`：迁移国服与国际服数据到 ReFS
  - `Verify-Overwatch-ReFS.ps1`：校验迁移后的文件 SHA256
  - `Switch-Overwatch.ps1`：切换国服/国际服版本与可选账号/登录态
  - `BattleNet-Session.ps1` / `Manage-BattleNetSnapshot.ps1`：战网会话与快照管理

## 构建 GUI

需要安装 Go 与 [Wails CLI](https://wails.io/)：

```powershell
wails build
```

编译产物位于 `build/bin/OverwatchDualManager.exe`（已被 `.gitignore` 忽略）。

## 安全说明

- 请勿提交 `settings.psd1`（可能包含个人战网账号标识）、`*.vhdx`、日志或任何登录态快照文件。
- 所有本地账号配置与 DPAPI 快照仅保存在本机。
