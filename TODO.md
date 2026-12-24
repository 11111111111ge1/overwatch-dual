# TODO

以下为当前项目的功能进度与后续规划（结合现有 Go + Wails 桌面端与 `internal/`、`scripts/` 实现状态整理）。

## 1. 安装 / 卸载引导功能

- [x] **首次安装向导（Install Wizard）**
  - [x] 自动检测系统环境（Windows 版本、ReFS / Dev Drive 支持、磁盘剩余空间）
  - [x] 引导选择或自动识别战网安装路径与国服/国际服游戏目录
  - [x] 分步串联现有能力：`CreateVHDX` → `MountVHDX` → `TestBlockClone` → `MigrateDualVersions` → 战网 `product.db` 绑定引导 → `CreateDesktopShortcuts`
  - [x] 支持中断续跑（自动计算已完成步骤与建议继续步骤）与单步重试
- [x] **卸载与清理向导（Uninstall Wizard）**
  - [x] 提供卸载预设与自由勾选：仅删快捷方式与配置 / 弹出 VHDX 保留磁盘文件 / 完全卸载并删除 VHDX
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
- [x] 在左侧边栏新增「强制关闭游戏」按钮及确认/卡死告警弹窗
- [x] 搭建可脱离开发会话独立运行的本地 UI Mock 预览服务器（支持多场景切换）
- [ ] **UI 整体改版**：精简信息层级、合并重复入口（如工具箱与引导页）、重构视觉风格与交互体验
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
- [ ] 补充 `internal/winapi` 纯逻辑测试（可选）
- [ ] （可选）配置 GitHub Actions 自动跑 `go test ./...` 与打包发布 Release
