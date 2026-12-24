# Overwatch Dual (ReFS)

Windows 上管理战网版《守望先锋》国服与国际服双版本的工具集，使用 ReFS 写时复制（Block Cloning）节省磁盘空间，并提供基于 Go + Wails 的桌面管理界面（`OverwatchDualManager`）。

## 目录结构

- `app.go`、`main.go`、`wails.json`、`go.mod`、`go.sum`：Go + Wails 桌面应用入口与配置
- `app_test.go`、`main_test.go`：应用层与启动参数单元测试
- `frontend/`：
  - `dist/`：正式打包进可执行文件的前端资源（`index.html`、`style.css`、`app.js`）
  - `preview-server.mjs`、`dev-mock.js`：独立本地 UI 预览服务器与 Mock 沙箱（不会打包进生产版本）
- `internal/`：
  - `battlenet/`：战网配置读写、五区服账号本、本地 DPAPI 登录态快照及单元测试
  - `config/`：配置读写、旧 `.psd1` 导入与校验及单元测试
  - `refs/`：ReFS 虚拟盘部署、赛季块克隆去重、安装/卸载向导逻辑及单元测试
  - `winapi/`：Windows API 封装（进程检测、优雅关闭、提权强杀、卷信息与 `CopyFileW` 块克隆）
- `scripts/`：配套 PowerShell 脚本
  - `Start-UIPreview.ps1`：一键启动独立 UI 预览沙箱并打开浏览器
  - `settings.example.psd1`：配置模板（复制为 `settings.psd1` 后按需修改）
  - `Create-Overwatch-DevDrive.ps1`：创建 ReFS 虚拟磁盘（VHDX）
  - `Mount-OverwatchDrive.ps1`：挂载 `Overwatch-ReFS.vhdx`
  - `Migrate-Overwatch-ReFS.ps1`：迁移国服与国际服数据到 ReFS
  - `Verify-Overwatch-ReFS.ps1`：校验迁移后的文件 SHA256
  - `Switch-Overwatch.ps1`：切换国服/国际服版本与可选账号/登录态
  - `BattleNet-Session.ps1` / `Manage-BattleNetSnapshot.ps1`：战网会话与快照管理
- `TODO.md`：功能进度与后续规划

## 本地 UI 预览（无需真实环境 / 可独立运行）

修改 `frontend/dist/` 界面时，可以直接启动独立的本地预览服务器，无需编译 Go、也不会触碰真实 `R:\` 盘、战网配置或注册表（需要 Node.js 18+）：

```powershell
# 方式 1：一键启动并自动打开浏览器（支持 -Port、-Scenario、-NoBrowser）
powershell -ExecutionPolicy Bypass -File scripts\Start-UIPreview.ps1

# 方式 2：直接运行 Node 服务（默认 http://127.0.0.1:4173/）
node frontend\preview-server.mjs --port=4173
```

打开后可通过右下角 **「UI 预览沙箱」** 悬浮条一键切换模拟场景（双服就绪、首次安装、VHDX 未挂载、新赛季待去重、`NeacLoader.exe` 卡死弹窗、游戏运行中、快捷方式启动等），修改 `frontend/dist/` 后刷新浏览器即可生效。

## 运行后端单元测试

所有后端单元测试均使用临时目录与轻量 Mock 隔离，不触碰真实磁盘、战网或注册表：

```powershell
go test -v -count=1 ./...
go vet ./...
```

## 构建 GUI

已安装 Go（可选安装 [Wails CLI](https://wails.io/)）：

```powershell
# 使用 Wails CLI
wails build

# 或直接使用 Go 编译（与本仓库前端静态资源兼容）
go build -tags production -ldflags "-H windowsgui -s -w" -o build\bin\OverwatchDualManager.exe .
```

编译产物位于 `build/bin/OverwatchDualManager.exe`（已被 `.gitignore` 忽略）。

## 安全说明

- 请勿提交 `settings.psd1`（可能包含个人战网账号标识）、`*.vhdx`、日志或任何登录态快照文件。
- 所有本地账号配置与 DPAPI 快照仅保存在本机。
