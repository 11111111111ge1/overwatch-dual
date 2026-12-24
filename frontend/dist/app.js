const App = () => window.go.main.App;

let currentCfg = null;
let currentStatus = null;
let selectedRegionFilter = "ALL";
let autoQuitTimer = null;
let toastTimer = null;
let debugMode = false;
const logHistory = [];

let autoDedupTriggered = false;
let wizardMode = "install"; // "install" | "uninstall"
let wizardStep = 1;
let wizardInitialized = false;
let wizardState = null;
let uninstallPreview = null;
let setupBannerDismissed = false;
let killModalMode = null; // "stall" | "confirm" | null
let lastNonWizardTab = "switch";

function showGameKillModal(mode, title, descHtml, cancelText, confirmText) {
  killModalMode = mode;
  document.getElementById("game-kill-modal-title").textContent = title;
  document.getElementById("game-kill-modal-desc").innerHTML = descHtml;
  document.getElementById("btn-kill-modal-cancel").textContent = cancelText || "暂不关闭";
  document.getElementById("btn-kill-modal-confirm").textContent = confirmText || "强制关闭游戏";
  document.getElementById("game-kill-modal").classList.remove("hidden");
}

function hideGameKillModal() {
  killModalMode = null;
  document.getElementById("game-kill-modal").classList.add("hidden");
}

async function executeForceKillGame() {
  const btn = document.getElementById("btn-force-kill-game");
  const confirmBtn = document.getElementById("btn-kill-modal-confirm");
  if (btn) btn.disabled = true;
  if (confirmBtn) confirmBtn.disabled = true;
  try {
    const res = await App().ForceKillGame();
    hideGameKillModal();
    if (res) {
      showToast(res.success ? "ok" : "err", res.message);
    }
    await refreshAll();
  } catch (e) {
    appendLog("err", "强制关闭游戏失败：" + e);
  } finally {
    if (btn) btn.disabled = false;
    if (confirmBtn) confirmBtn.disabled = false;
  }
}

function switchTab(tabName) {
  const workspace = document.querySelector(".workspace");
  const isWizard = tabName === "wizard";
  if (workspace) {
    workspace.classList.toggle("no-sidebar", isWizard);
  }
  if (!isWizard) {
    lastNonWizardTab = tabName;
  }
  document.querySelectorAll(".nav-item").forEach(t => {
    t.classList.toggle("active", !isWizard && t.dataset.tab === tabName);
  });
  document.querySelectorAll(".panel").forEach(p => {
    p.classList.toggle("active", p.id === "tab-" + tabName);
  });
}

function openWizard(mode) {
  const activePanel = document.querySelector(".panel.active");
  if (activePanel && activePanel.id && activePanel.id !== "tab-wizard") {
    lastNonWizardTab = activePanel.id.replace(/^tab-/, "");
  }
  setWizardMode(mode);
  switchTab("wizard");
}

function setWizardMode(mode) {
  wizardMode = mode === "uninstall" ? "uninstall" : "install";
  const titleEl = document.getElementById("wizard-title");
  const subEl = document.getElementById("wizard-subtitle");
  if (wizardMode === "install") {
    if (titleEl) titleEl.textContent = "首次安装引导";
    if (subEl) subEl.textContent = "分步完成 ReFS 双服首次部署（支持中断续跑）。";
  } else {
    if (titleEl) titleEl.textContent = "卸载虚拟卷引导";
    if (subEl) subEl.textContent = "按需安全卸载 ReFS 虚拟磁盘与清理本地受管文件。";
  }
  document.getElementById("wizard-install-view").classList.toggle("hidden", wizardMode !== "install");
  document.getElementById("wizard-uninstall-view").classList.toggle("hidden", wizardMode !== "uninstall");
  if (wizardMode === "install") {
    refreshInstallWizard(!wizardInitialized);
  } else {
    refreshUninstallPreview();
  }
}

function setWizardStep(step) {
  wizardStep = Math.max(1, Math.min(5, step));
  if (wizardState && currentCfg) {
    renderInstallWizard(wizardState, currentCfg, false);
  }
}

async function refreshInstallWizard(jumpToRecommended = false) {
  try {
    currentCfg = await App().GetConfig();
    wizardState = await App().GetInstallWizardState();
    if (jumpToRecommended && wizardState && wizardState.recommendedStep) {
      wizardStep = wizardState.recommendedStep;
      wizardInitialized = true;
    }
    renderInstallWizard(wizardState, currentCfg, true);
  } catch (e) {
    appendLog("err", "获取安装引导状态失败：" + e);
  }
}

function renderInstallWizard(ws, cfg, syncInputs) {
  const doneArr = ws.stepsDone || [false, false, false, false, false];
  const doneCount = doneArr.filter(Boolean).length;

  // Stepper chips
  document.querySelectorAll("#wizard-stepper .step-chip").forEach(chip => {
    const s = parseInt(chip.dataset.step, 10);
    const isDone = !!doneArr[s - 1];
    chip.classList.toggle("active", s === wizardStep);
    chip.classList.toggle("done", isDone);
    const numEl = chip.querySelector(".step-num");
    if (numEl) numEl.textContent = isDone ? "✓" : String(s);
  });

  for (let i = 1; i <= 5; i++) {
    const card = document.getElementById("wiz-step-" + i);
    if (card) card.classList.toggle("hidden", i !== wizardStep);
  }

  document.getElementById("btn-wiz-prev").disabled = wizardStep <= 1;
  document.getElementById("btn-wiz-next").disabled = wizardStep >= 5;
  document.getElementById("wiz-progress-text").textContent = ws.allDone
    ? "全部 5 步已完成，可随时前往「多账号切换」开始使用！"
    : `已完成 ${doneCount} / 5 步 · 建议当前处理：步骤 ${ws.recommendedStep}`;

  const pre = ws.preflight || {};

  // Step 1: Env & paths
  const envItems = [
    ["Windows 版本", pre.windowsVersion || "未知", true],
    ["Dev Drive (ReFS) 支持", pre.devDriveSupported ? "支持" : "不支持（需 Win11 22H2+）", !!pre.devDriveSupported],
    ["宿主机剩余空间", fmtGiB(pre.hostFreeBytes), (pre.hostFreeBytes || 0) > 20 * 1024 ** 3],
    ["战网启动器", pre.launcherExists ? "已就绪" : (ws.detectedLauncher ? "可自动探测" : "未找到"), !!pre.launcherExists],
    [
      "国服源目录",
      pre.cnSourceStatus && pre.cnSourceStatus.exists && !pre.cnSourceStatus.error
        ? `${pre.cnSourceStatus.branch} (${pre.cnSourceStatus.version || "ok"})`
        : ws.dualMigrated ? "已迁移（无需源目录）" : (ws.detectedCNSource ? "可自动探测" : "未就绪"),
      ws.dualMigrated || (pre.cnSourceStatus && pre.cnSourceStatus.exists && !pre.cnSourceStatus.error && pre.cnSourceStatus.branch === cfg.cnBranch)
    ],
    [
      "国际服源目录",
      pre.globalSourceStatus && pre.globalSourceStatus.exists && !pre.globalSourceStatus.error
        ? `${pre.globalSourceStatus.branch} (${pre.globalSourceStatus.version || "ok"})`
        : ws.dualMigrated ? "已迁移（无需源目录）" : (ws.detectedGlobalSource ? "可自动探测" : "未就绪"),
      ws.dualMigrated || (pre.globalSourceStatus && pre.globalSourceStatus.exists && !pre.globalSourceStatus.error && pre.globalSourceStatus.branch === cfg.globalBranch)
    ],
  ];
  document.getElementById("wiz-env-grid").innerHTML = envItems.map(([k, v, ok]) => `
    <div class="kv-item"><span class="kv-k">${escapeHtml(k)}</span><span class="kv-v ${ok ? "kv-ok" : "kv-bad"}">${escapeHtml(v)}</span></div>
  `).join("");

  if (syncInputs) {
    document.getElementById("wiz-runtimeDir").value = cfg.runtimeDir || "";
    document.getElementById("wiz-launcher").value = cfg.launcher || "";
    document.getElementById("wiz-driveLetter").value = cfg.driveLetter || "R";
    document.getElementById("wiz-capacityGiB").value = cfg.capacityGiB || 200;
    document.getElementById("wiz-volumeLabel").value = cfg.volumeLabel || "Overwatch-ReFS";
    document.getElementById("wiz-cnSource").value = cfg.cnSource || "";
    document.getElementById("wiz-globalSource").value = cfg.globalSource || "";
  }

  // Step 2: VHDX
  const b2 = document.getElementById("wiz-step2-badge");
  if (ws.vhdxReady) {
    b2.textContent = "已就绪";
    b2.className = "pill pill-cn";
  } else if (pre.vhdxExists) {
    b2.textContent = "已创建，待挂载";
    b2.className = "pill pill-global";
  } else {
    b2.textContent = "待创建";
    b2.className = "pill pill-muted";
  }
  const vhdxPath = (cfg.runtimeDir || "") + "\\Overwatch-ReFS.vhdx";
  const s2Items = [
    ["VHDX 文件", pre.vhdxExists ? `已存在 (${fmtGiB(pre.vhdxSizeBytes)})` : "尚未创建", !!pre.vhdxExists],
    ["目标路径", vhdxPath, true],
    ["挂载状态", pre.driveReady ? `${cfg.driveLetter}:\\ (${pre.driveFileSystem} / ${pre.driveLabel})` : `${cfg.driveLetter}:\\ 未挂载`, !!ws.vhdxReady],
    ["虚拟盘可用空间", pre.driveReady ? fmtGiB(pre.driveFreeBytes) : "--", !!ws.vhdxReady],
  ];
  document.getElementById("wiz-step2-info").innerHTML = s2Items.map(([k, v, ok]) => `
    <div class="kv-item"><span class="kv-k">${escapeHtml(k)}</span><span class="kv-v ${ok ? "kv-ok" : "kv-bad"}">${escapeHtml(v)}</span></div>
  `).join("");
  document.getElementById("btn-wiz-create-vhdx").classList.toggle("hidden", !!pre.vhdxExists);
  document.getElementById("btn-wiz-mount-vhdx").classList.toggle("hidden", !pre.vhdxExists || !!ws.vhdxReady);

  // Step 3: Clone test & migrate
  const b3 = document.getElementById("wiz-step3-badge");
  if (ws.dualMigrated) {
    b3.textContent = "双服已就绪";
    b3.className = "pill pill-cn";
  } else if (ws.vhdxReady) {
    b3.textContent = "待迁移";
    b3.className = "pill pill-global";
  } else {
    b3.textContent = "需先挂载虚拟盘";
    b3.className = "pill pill-muted";
  }
  const fmtDir = (d) => (d && d.exists) ? `${d.branch || "?"} (${d.version || "ok"})` : "无";
  const s3Items = [
    ["活动目录 (Overwatch)", fmtDir(ws.activeFolder), !!(ws.activeFolder && ws.activeFolder.exists && !ws.activeFolder.error)],
    ["国服备份 (Overwatch-CN)", fmtDir(ws.cnFolder), !!(ws.cnFolder && ws.cnFolder.exists && !ws.cnFolder.error)],
    ["国际服备份 (Overwatch-Global)", fmtDir(ws.globalFolder), !!(ws.globalFolder && ws.globalFolder.exists && !ws.globalFolder.error)],
    ["迁移状态", ws.dualMigrated ? "已完成双服 ReFS 部署" : "尚未完成双服迁移", !!ws.dualMigrated],
  ];
  document.getElementById("wiz-step3-info").innerHTML = s3Items.map(([k, v, ok]) => `
    <div class="kv-item"><span class="kv-k">${escapeHtml(k)}</span><span class="kv-v ${ok ? "kv-ok" : "kv-bad"}">${escapeHtml(v)}</span></div>
  `).join("");
  document.getElementById("btn-wiz-migrate").disabled = !ws.vhdxReady || !!ws.dualMigrated;
  document.getElementById("btn-wiz-test-clone").disabled = !ws.vhdxReady;

  // Step 4: Bind product.db
  const b4 = document.getElementById("wiz-step4-badge");
  if (pre.productDBOk) {
    b4.textContent = "已绑定";
    b4.className = "pill pill-cn";
  } else {
    b4.textContent = "未绑定";
    b4.className = "pill pill-muted";
  }
  document.getElementById("wiz-active-dir-code").textContent = `${cfg.driveLetter || "R"}:\\Overwatch`;

  // Step 5: Shortcuts & summary
  const b5 = document.getElementById("wiz-step5-badge");
  if (ws.shortcutsReady) {
    b5.textContent = "已创建";
    b5.className = "pill pill-cn";
  } else {
    b5.textContent = "待创建";
    b5.className = "pill pill-muted";
  }
  const s5Items = [
    ["1. 环境与路径", doneArr[0] ? "已完成" : "待完善", doneArr[0]],
    ["2. ReFS 虚拟磁盘", doneArr[1] ? "已就绪" : "未就绪", doneArr[1]],
    ["3. 双服克隆迁移", doneArr[2] ? "已完成" : "未完成", doneArr[2]],
    ["4. 战网目录绑定", doneArr[3] ? "已绑定" : "未绑定", doneArr[3]],
    ["5. 桌面双快捷方式", doneArr[4] ? "已创建" : "未创建", doneArr[4]],
  ];
  document.getElementById("wiz-step5-summary").innerHTML = s5Items.map(([k, v, ok]) => `
    <div class="kv-item"><span class="kv-k">${escapeHtml(k)}</span><span class="kv-v ${ok ? "kv-ok" : "kv-bad"}">${escapeHtml(v)}</span></div>
  `).join("");
}

function updateUninstallBtnState() {
  const s = document.getElementById("uninst-shortcuts").checked;
  const d = document.getElementById("uninst-dismount").checked;
  const del = document.getElementById("uninst-delete-vhdx").checked;
  const sn = document.getElementById("uninst-snapshots").checked;
  const cf = document.getElementById("uninst-config").checked;
  const guard = document.getElementById("uninst-danger-guard");
  const confirmDanger = document.getElementById("uninst-confirm-danger").checked;

  guard.classList.toggle("hidden", !del);
  const anyChecked = s || d || del || sn || cf;
  document.getElementById("btn-run-uninstall").disabled = !anyChecked || (del && !confirmDanger);
}

async function refreshUninstallPreview() {
  try {
    uninstallPreview = await App().GetUninstallPreview();
    renderUninstallPreview(uninstallPreview);
  } catch (e) {
    appendLog("err", "获取卸载预览失败：" + e);
  }
}

function renderUninstallPreview(p) {
  const scCount = (p.shortcuts || []).length;
  const procs = p.runningProcesses || [];
  const items = [
    ["受管桌面快捷方式", scCount > 0 ? `${scCount} 个` : "无", scCount === 0],
    ["ReFS 虚拟磁盘", p.vhdxExists ? `存在 (${fmtGiB(p.vhdxSizeBytes)})` : "不存在", !p.vhdxExists],
    ["虚拟盘挂载状态", p.driveMounted ? `已挂载 (${p.driveRoot})` : "未挂载", !p.driveMounted],
    ["本地 UnifiedAuth 快照", p.snapshotCount > 0 ? `${p.snapshotCount} 份` : "无", p.snapshotCount === 0],
    ["本地配置目录", p.configDirExists ? p.configDir : "不存在", !p.configDirExists],
    ["运行中相关进程", procs.length > 0 ? procs.join(", ") : "空闲（已退出）", procs.length === 0],
  ];
  document.getElementById("uninst-preview-grid").innerHTML = items.map(([k, v, ok]) => `
    <div class="kv-item"><span class="kv-k">${escapeHtml(k)}</span><span class="kv-v ${ok ? "kv-ok" : "kv-bad"}">${escapeHtml(v)}</span></div>
  `).join("");

  document.getElementById("btn-uninst-close-bnet").classList.toggle("hidden", procs.length === 0);
  document.getElementById("uninst-shortcuts-label").textContent =
    `删除本工具创建的桌面快捷方式（当前检测到 ${scCount} 个）`;
  document.getElementById("uninst-dismount-label").textContent =
    `安全卸载（弹出）ReFS 虚拟磁盘 ${p.driveRoot}（需要 UAC，当前：${p.driveMounted ? "已挂载" : "未挂载"}）`;
  document.getElementById("uninst-delete-vhdx-label").textContent =
    `永久删除 ReFS 虚拟磁盘文件（${p.vhdxExists ? fmtGiB(p.vhdxSizeBytes) : "不存在"}，路径：${p.vhdxPath}）`;
  document.getElementById("uninst-snapshots-label").textContent =
    `删除本地 UnifiedAuth（DPAPI）登录态快照（当前 ${p.snapshotCount} 份）`;
  document.getElementById("uninst-config-label").textContent =
    `删除本地配置、账号本与日志（${p.configDir}）`;

  updateUninstallBtnState();
}

function setDebugMode(enabled, persist = true) {
  debugMode = !!enabled;
  const chk = document.getElementById("cfg-debugMode");
  const panel = document.getElementById("debug-console");
  if (chk) chk.checked = debugMode;
  if (panel) {
    if (debugMode) {
      panel.classList.remove("hidden");
      const box = document.getElementById("log-box");
      if (box) box.scrollTop = box.scrollHeight;
    } else {
      panel.classList.add("hidden");
    }
  }
  if (persist && window.go && window.go.main && window.go.main.App) {
    App().SetDebugMode(debugMode).catch(() => {});
  }
}

function showToast(level, text) {
  const bar = document.getElementById("toast-bar");
  const txt = document.getElementById("toast-text");
  if (!bar || !txt) return;
  bar.className = "toast-bar " + (level === "ok" ? "toast-ok" : level === "err" ? "toast-err" : "toast-info");
  txt.textContent = text;
  if (toastTimer) clearTimeout(toastTimer);
  if (level !== "err") {
    toastTimer = setTimeout(() => { bar.classList.add("hidden"); }, 6000);
  }
}

function appendLog(level, text, timeStr) {
  const ts = timeStr || new Date().toTimeString().slice(0, 8);
  logHistory.push(`[${ts}] [${level}] ${text}`);
  if (logHistory.length > 500) logHistory.shift();

  const box = document.getElementById("log-box");
  if (box) {
    const line = document.createElement("div");
    line.className = "log-line";
    const tSpan = document.createElement("span");
    tSpan.className = "log-time";
    tSpan.textContent = `[${ts}]`;
    const mSpan = document.createElement("span");
    mSpan.className = level === "ok" ? "log-ok" : level === "err" ? "log-err" : "log-info";
    mSpan.textContent = text;
    line.appendChild(tSpan);
    line.appendChild(mSpan);
    box.appendChild(line);
    if (debugMode) box.scrollTop = box.scrollHeight;
  }

  // Always surface concise feedback via toast when debug console is hidden
  if (level === "ok" || level === "err") {
    showToast(level, text);
  }
}

function fmtGiB(bytes) {
  if (!bytes || bytes <= 0) return "0.00 GiB";
  return (bytes / (1024 * 1024 * 1024)).toFixed(2) + " GiB";
}

function escapeHtml(s) {
  return String(s).replace(/[&<>"']/g, c => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" }[c]));
}

function setButtonsBusy(busy) {
  const ids = [
    "btn-switch-cn", "btn-switch-global", "btn-save-cur-snap",
    "btn-mount-quick", "btn-close-bnet", "btn-create-vhdx",
    "btn-mount-deploy", "btn-test-clone", "btn-migrate"
  ];
  for (const id of ids) {
    const el = document.getElementById(id);
    if (el) el.disabled = busy;
  }
  document.querySelectorAll("[data-busy-lock]").forEach(el => { el.disabled = busy; });
}

async function refreshAll() {
  try {
    currentCfg = await App().GetConfig();
    currentStatus = await App().GetStatus();
    renderStatus(currentStatus, currentCfg);
    fillSettingsForm(currentCfg);
  } catch (e) {
    appendLog("err", "刷新状态失败：" + e);
  }
}

function renderStatus(st, cfg) {
  const pill = document.getElementById("pill-active");
  if (st.activeMode === "CN") {
    pill.textContent = "ReFS 活动：国服 (CN)";
    pill.className = "pill pill-cn side-pill";
  } else if (st.activeMode === "Global") {
    pill.textContent = "ReFS 活动：国际服 (Global)";
    pill.className = "pill pill-global side-pill";
  } else {
    pill.textContent = st.volume.ready ? "ReFS 活动：未知" : "虚拟盘未挂载";
    pill.className = "pill pill-muted side-pill";
  }

  // Left sidebar summary
  document.getElementById("side-drive").textContent = st.volume.ready
    ? `${st.volume.driveRoot} (${fmtGiB(st.volume.freeBytes)})`
    : `${cfg.driveLetter}:\\ 未挂载`;
  document.getElementById("side-branch").textContent = (st.activeFolder && st.activeFolder.exists)
    ? (st.activeFolder.branch || "?")
    : "未就绪";
  const bc = st.battleNetConfig;
  document.getElementById("side-account").textContent = bc.exists && bc.currentAccount
    ? `${bc.currentAccount}`
    : "--";
  document.getElementById("side-account").title = bc.currentAccount || "";
  document.getElementById("side-proc").textContent = st.runningProcesses.length === 0
    ? "空闲"
    : [...new Set(st.runningProcesses.map(p => p.name.replace(".exe", "")))].join(",");

  // Card 1: ReFS Drive
  if (st.volume.ready) {
    document.getElementById("st-drive-main").textContent = `${st.volume.driveRoot} (${st.volume.fileSystem})`;
    document.getElementById("st-drive-sub").textContent =
      `卷标 ${st.volume.volumeLabel} · 可用 ${fmtGiB(st.volume.freeBytes)} / VHDX ${fmtGiB(st.vhdxSizeBytes)}`;
  } else {
    document.getElementById("st-drive-main").textContent = `${cfg.driveLetter}:\\ 未挂载`;
    document.getElementById("st-drive-sub").textContent = st.vhdxExists
      ? `VHDX 存在（${fmtGiB(st.vhdxSizeBytes)}），点「挂载 ReFS 盘」`
      : "尚未创建 Overwatch-ReFS.vhdx";
  }

  // Card 2: Active game dir
  if (st.activeFolder && st.activeFolder.exists) {
    document.getElementById("st-branch-main").textContent =
      `${st.activeFolder.branch || "?"} · ${st.activeFolder.version || "未知版本"}`;
    const other = st.cnFolder && st.cnFolder.exists
      ? `备份中：Overwatch-CN (${st.cnFolder.branch})`
      : st.globalFolder && st.globalFolder.exists
      ? `备份中：Overwatch-Global (${st.globalFolder.branch})`
      : "未检测到另一版本目录";
    document.getElementById("st-branch-sub").textContent =
      `${other} · product.db ${st.productDB.registered ? "已绑定" : "未绑定"}`;
  } else {
    document.getElementById("st-branch-main").textContent = "未就绪";
    document.getElementById("st-branch-sub").textContent = st.volume.ready ? "未找到活动 Overwatch 目录" : "请先挂载 ReFS 虚拟盘";
  }

  // Card 3: Battle.net config & UnifiedAuth
  document.getElementById("st-bnet-main").textContent = bc.exists
    ? `${bc.currentAccount || "(无默认账号)"} [${bc.selectedRegion}]`
    : "未找到 Battle.net.config";
  document.getElementById("st-bnet-sub").textContent =
    `语言：${bc.language || "默认"} · UnifiedAuth 凭证：${st.unifiedAuthCount} 个`;

  // Card 4: Running processes
  if (st.runningProcesses.length === 0) {
    document.getElementById("st-proc-main").textContent = "全部已退出（空闲）";
    document.getElementById("st-proc-sub").textContent = "可直接切换目录与账号";
  } else {
    const names = [...new Set(st.runningProcesses.map(p => p.name))];
    document.getElementById("st-proc-main").textContent = names.join(", ");
    document.getElementById("st-proc-sub").textContent = names.includes("Overwatch.exe")
      ? "《守望先锋》运行中（如需强杀可点左下角「强制关闭游戏」）"
      : names.includes("NeacLoader.exe")
      ? "检测到 NeacLoader.exe 后台运行，若游戏未启动可点左下角「强制关闭游戏」"
      : cfg.autoCloseBattleNet ? "切换时自动优雅关闭战网并等 Agent 退出" : "切换前请先手动退出战网";
  }

  // Hero descriptions
  document.getElementById("hero-cn-desc").textContent =
    `分支 ${cfg.cnBranch} · 区服 ${cfg.cnRegion} · 默认账号 ${cfg.cnAccount || "(未设置)"}`;
  document.getElementById("hero-global-desc").textContent =
    `分支 ${cfg.globalBranch} · 区服 ${cfg.globalRegion} · 默认账号 ${cfg.globalAccount || "(未设置)"}`;

  // Datalist for saved accounts
  const dl = document.getElementById("saved-accounts-datalist");
  dl.innerHTML = "";
  for (const acc of (bc.savedAccounts || [])) {
    const opt = document.createElement("option");
    opt.value = acc;
    dl.appendChild(opt);
  }

  renderAccountsTable(st.accounts || []);
  document.getElementById("snap-root-label").textContent = st.snapshotRoot;
  renderSnapshotsTable(st.snapshots || []);

  // Season dedup status
  const sd = st.seasonDedup;
  const sBanner = document.getElementById("season-banner");
  const sDesc = document.getElementById("dedup-status-desc");
  if (sd && sd.ready) {
    const lastInfo = sd.lastDedupSeason
      ? `上次去重：${sd.lastDedupSeason} 赛季（${sd.lastDedupTime ? new Date(sd.lastDedupTime).toLocaleString() : ""}，重新共享 ${fmtGiB(sd.lastDedupBytes)}）`
      : "尚未执行过块克隆去重";
    if (sDesc) {
      sDesc.textContent = `国服 ${sd.cnVersion} (前两位 ${sd.cnSeason}) / 国际服 ${sd.globalVersion} (前两位 ${sd.globalSeason}) · ${sd.message} · ${lastInfo}`;
    }
    if (sd.needsDedup) {
      sBanner.classList.remove("hidden");
      document.getElementById("season-banner-text").textContent = sd.message;
    } else {
      sBanner.classList.add("hidden");
    }
  } else {
    sBanner.classList.add("hidden");
    if (sDesc && sd && sd.message) sDesc.textContent = sd.message;
  }
}

function renderAccountsTable(accounts) {
  const box = document.getElementById("accounts-table");
  box.innerHTML = "";
  const filtered = selectedRegionFilter === "ALL"
    ? accounts
    : accounts.filter(a => a.region === selectedRegionFilter);

  if (filtered.length === 0) {
    box.innerHTML = `<div class="mono-dim">该筛选条件下暂无账号。点击右上角「+ 添加账号」录入（支持同邮箱多区服及国服手机号）。</div>`;
    return;
  }

  for (const a of filtered) {
    const item = document.createElement("div");
    item.className = "snap-item";
    const regPillClass = a.region === "CN" ? "pill-cn" : "pill-global";
    const curBadge = a.isCurrent ? `<span class="badge-cur">当前</span>` : "";
    const defBadge = a.isDefaultForRegion ? `<span class="badge-def">${a.gameVersion === "CN" ? "国服默认" : "国际服默认"}</span>` : "";
    const snapBadge = a.hasSnapshot
      ? `<span class="badge-snap">快照 · ${a.snapshotValueCount}凭证</span>`
      : `<span class="mono-dim" style="margin-left:6px;">[无快照]</span>`;
    const noteText = a.note ? ` · ${escapeHtml(a.note)}` : "";
    const snapTime = a.snapshotUpdatedUtc ? ` · 快照更新 ${new Date(a.snapshotUpdatedUtc).toLocaleString()}` : "";

    item.innerHTML = `
      <div class="snap-meta">
        <div class="snap-title">
          <span class="pill ${regPillClass}" style="padding:1px 7px;margin-right:6px;">${escapeHtml(a.region)}</span>
          <span style="font-family:Consolas,monospace;">${escapeHtml(a.account)}</span>
          ${curBadge}${defBadge}${snapBadge}
        </div>
        <div class="snap-sub">联动 ReFS：${a.gameVersion === "CN" ? "国服 (cn)" : "国际服 (kr)"}${noteText}${escapeHtml(snapTime)}</div>
      </div>
      <div class="snap-actions">
        <button class="btn btn-primary btn-sm" data-busy-lock data-act-switch>切换</button>
        <button class="btn btn-secondary btn-sm" data-busy-lock data-act-snap>存快照</button>
        <button class="btn btn-ghost btn-sm" data-act-default title="设为国服/国际服默认快捷方式账号">设默认</button>
        <button class="btn btn-ghost btn-sm" data-act-shortcut title="在桌面创建此账号的一键快捷方式">建快捷方式</button>
        <button class="btn btn-danger btn-sm" data-act-remove title="从账号本移除">×</button>
      </div>
    `;

    item.querySelector("[data-act-switch]").addEventListener("click", () => {
      const noLaunch = document.getElementById("chk-nolaunch").checked;
      runOp(() => App().SwitchAccount(a.account, a.region, noLaunch));
    });
    item.querySelector("[data-act-snap]").addEventListener("click", () => {
      runOp(() => App().SaveAccountSnapshot(a.account, a.region, true));
    });
    item.querySelector("[data-act-default]").addEventListener("click", async () => {
      const res = await App().SetDefaultAccount(a.account, a.region);
      appendLog(res.success ? "ok" : "err", res.success ? `已设 ${a.account} [${a.region}] 为默认快捷方式账号` : res.message);
      await refreshAll();
    });
    item.querySelector("[data-act-shortcut]").addEventListener("click", async () => {
      const res = await App().CreateAccountShortcut(a.account, a.region, a.note || "");
      if (!res.success) appendLog("err", res.message);
    });
    item.querySelector("[data-act-remove]").addEventListener("click", async () => {
      const ok = a.hasSnapshot
        ? confirm(`移除 ${a.account} [${a.region}]？\n按「确定」同时删除该区服快照；按「取消」放弃。`)
        : confirm(`确定从本地账号本移除 ${a.account} [${a.region}]？`);
      if (!ok) return;
      await App().RemoveAccount(a.account, a.region, a.hasSnapshot);
      await refreshAll();
    });

    box.appendChild(item);
  }
}

function renderSnapshotsTable(snapshots) {
  const table = document.getElementById("snapshot-table");
  table.innerHTML = "";
  if (!snapshots || snapshots.length === 0) {
    table.innerHTML = `<div class="mono-dim">暂无本地快照。登录某账号（勾选“记住密码”）后点左下角「更新当前快照」即可保存。</div>`;
    return;
  }
  for (const s of snapshots) {
    const item = document.createElement("div");
    item.className = "snap-item";
    const localTime = s.updatedUtc ? new Date(s.updatedUtc).toLocaleString() : "--";
    item.innerHTML = `
      <div class="snap-meta">
        <div class="snap-title">${escapeHtml(s.account)} <span class="pill ${s.region === "CN" ? "pill-cn" : "pill-global"}" style="margin-left:6px;padding:1px 7px;">${escapeHtml(s.region)}</span></div>
        <div class="snap-sub">UnifiedAuth 凭证: ${s.unifiedAuthValueCount} 个 (${(s.uniqueIds || []).join(", ") || "无"}) · 更新于 ${escapeHtml(localTime)}</div>
      </div>
      <div class="snap-actions">
        <button class="btn btn-secondary btn-sm" data-busy-lock data-restore-merge>合并恢复</button>
        <button class="btn btn-warn btn-sm" data-busy-lock data-restore-replace>覆盖恢复</button>
        <button class="btn btn-danger btn-sm" data-remove-snap>删除</button>
      </div>
    `;
    item.querySelector("[data-restore-merge]").addEventListener("click", () => runOp(() => App().RestoreSnapshot(s.account, s.region, false)));
    item.querySelector("[data-restore-replace]").addEventListener("click", () => {
      if (confirm(`确定使用覆盖模式恢复 ${s.account} [${s.region}] 吗？这会先清空当前 UnifiedAuth 中的其他条目。`)) {
        runOp(() => App().RestoreSnapshot(s.account, s.region, true));
      }
    });
    item.querySelector("[data-remove-snap]").addEventListener("click", async () => {
      if (confirm(`确定删除 ${s.account} [${s.region}] 的本地快照？`)) {
        await App().RemoveSnapshot(s.account, s.region);
        await refreshAll();
      }
    });
    table.appendChild(item);
  }
}

function fillSettingsForm(cfg) {
  document.getElementById("cfg-runtimeDir").value = cfg.runtimeDir || "";
  document.getElementById("cfg-launcher").value = cfg.launcher || "";
  document.getElementById("cfg-driveLetter").value = cfg.driveLetter || "R";
  document.getElementById("cfg-volumeLabel").value = cfg.volumeLabel || "Overwatch-ReFS";
  document.getElementById("cfg-capacityGiB").value = cfg.capacityGiB || 200;
  document.getElementById("cfg-cnBranch").value = cfg.cnBranch || "cn";
  document.getElementById("cfg-cnRegion").value = cfg.cnRegion || "CN";
  document.getElementById("cfg-globalBranch").value = cfg.globalBranch || "kr";
  document.getElementById("cfg-globalRegion").value = cfg.globalRegion || "TW";
  document.getElementById("cfg-cnSource").value = cfg.cnSource || "";
  document.getElementById("cfg-globalSource").value = cfg.globalSource || "";
  document.getElementById("cfg-enableAccountSwitch").checked = !!cfg.enableAccountSwitch;
  document.getElementById("cfg-enableAuthSnapshot").checked = !!cfg.enableAuthSnapshot;
  document.getElementById("cfg-autoCloseBattleNet").checked = !!cfg.autoCloseBattleNet;
  document.getElementById("cfg-autoDedupOnSeasonUpdate").checked = !!cfg.autoDedupOnSeasonUpdate;
  document.getElementById("cfg-debugMode").checked = !!cfg.debugMode;
  document.getElementById("cfg-cnAccount").value = cfg.cnAccount || "";
  document.getElementById("cfg-globalAccount").value = cfg.globalAccount || "";
  document.getElementById("cfg-cnLanguage").value = cfg.cnLanguage || "";
  document.getElementById("cfg-globalLanguage").value = cfg.globalLanguage || "";
  document.getElementById("cfg-battleNetConfigPath").value = cfg.battleNetConfigPath || "";
  document.getElementById("cfg-snapshotRoot").value = cfg.snapshotRoot || "";
}

async function runOp(fn) {
  setButtonsBusy(true);
  try {
    const res = await fn();
    await refreshAll();
    return res;
  } catch (e) {
    appendLog("err", String(e));
    return { success: false, message: String(e) };
  } finally {
    setButtonsBusy(false);
  }
}

function makeDebugDraggable() {
  const panel = document.getElementById("debug-console");
  const header = document.getElementById("debug-console-header");
  let dragging = false, startX = 0, startY = 0, startLeft = 0, startTop = 0;

  header.addEventListener("mousedown", (e) => {
    if (e.target.closest("button")) return;
    dragging = true;
    const rect = panel.getBoundingClientRect();
    panel.style.left = rect.left + "px";
    panel.style.top = rect.top + "px";
    panel.style.right = "auto";
    panel.style.bottom = "auto";
    startX = e.clientX;
    startY = e.clientY;
    startLeft = rect.left;
    startTop = rect.top;
    e.preventDefault();
  });
  window.addEventListener("mousemove", (e) => {
    if (!dragging) return;
    const nextLeft = Math.max(8, Math.min(window.innerWidth - 160, startLeft + (e.clientX - startX)));
    const nextTop = Math.max(8, Math.min(window.innerHeight - 60, startTop + (e.clientY - startY)));
    panel.style.left = nextLeft + "px";
    panel.style.top = nextTop + "px";
  });
  window.addEventListener("mouseup", () => { dragging = false; });
}

function setupEvents() {
  // Left sidebar nav
  document.querySelectorAll(".nav-item").forEach(btn => {
    btn.addEventListener("click", () => switchTab(btn.dataset.tab));
  });

  // Setup banner & Wizard events
  document.getElementById("btn-open-wizard-banner").addEventListener("click", () => {
    document.getElementById("setup-banner").classList.add("hidden");
    openWizard("install");
  });
  document.getElementById("btn-dismiss-setup-banner").addEventListener("click", () => {
    setupBannerDismissed = true;
    document.getElementById("setup-banner").classList.add("hidden");
  });
  document.getElementById("btn-wiz-back").addEventListener("click", () => {
    switchTab(lastNonWizardTab || "switch");
  });
  document.getElementById("btn-settings-install-wizard").addEventListener("click", () => openWizard("install"));
  document.getElementById("btn-settings-uninstall-wizard").addEventListener("click", () => openWizard("uninstall"));

  document.querySelectorAll("#wizard-stepper .step-chip").forEach(chip => {
    chip.addEventListener("click", () => setWizardStep(parseInt(chip.dataset.step, 10)));
  });
  document.getElementById("btn-wiz-prev").addEventListener("click", () => setWizardStep(wizardStep - 1));
  document.getElementById("btn-wiz-next").addEventListener("click", () => setWizardStep(wizardStep + 1));
  document.getElementById("btn-wiz-refresh").addEventListener("click", () => refreshInstallWizard(false));
  document.getElementById("btn-wiz-recheck-1").addEventListener("click", () => refreshInstallWizard(false));
  document.getElementById("btn-wiz-recheck-4").addEventListener("click", async () => {
    await refreshInstallWizard(false);
    if (wizardState && wizardState.preflight && wizardState.preflight.productDBOk) {
      showToast("ok", "已检测到战网绑定到活动目录！可进入下一步。");
    } else {
      showToast("info", "暂未检测到 product.db 绑定，请确认已在战网完成“定位游戏”。");
    }
  });

  document.getElementById("btn-wiz-autodetect").addEventListener("click", async () => {
    await refreshInstallWizard(false);
    if (!wizardState) return;
    let found = 0;
    if (wizardState.detectedLauncher) {
      document.getElementById("wiz-launcher").value = wizardState.detectedLauncher;
      found++;
    }
    if (wizardState.detectedCNSource) {
      document.getElementById("wiz-cnSource").value = wizardState.detectedCNSource;
      found++;
    }
    if (wizardState.detectedGlobalSource) {
      document.getElementById("wiz-globalSource").value = wizardState.detectedGlobalSource;
      found++;
    }
    showToast(found > 0 ? "ok" : "info", found > 0 ? `已自动填充 ${found} 项探测到的路径，请核对后保存。` : "未自动探测到新的路径，请点击「浏览」手动选择。");
  });

  document.getElementById("btn-wiz-save-step1").addEventListener("click", async () => {
    if (!currentCfg) currentCfg = await App().GetConfig();
    const next = Object.assign({}, currentCfg, {
      runtimeDir: document.getElementById("wiz-runtimeDir").value.trim(),
      launcher: document.getElementById("wiz-launcher").value.trim(),
      driveLetter: document.getElementById("wiz-driveLetter").value.trim().toUpperCase(),
      capacityGiB: parseInt(document.getElementById("wiz-capacityGiB").value, 10) || 200,
      volumeLabel: document.getElementById("wiz-volumeLabel").value.trim(),
      cnSource: document.getElementById("wiz-cnSource").value.trim(),
      globalSource: document.getElementById("wiz-globalSource").value.trim(),
    });
    const res = await App().SaveConfig(next);
    if (!res.success) {
      appendLog("err", res.message);
      return;
    }
    await refreshAll();
    await refreshInstallWizard(false);
    setWizardStep(2);
  });

  document.getElementById("btn-wiz-create-vhdx").addEventListener("click", async () => {
    if (!confirm("将新建一个独立的动态 ReFS Dev Drive 虚拟磁盘（绝不触碰物理分区），确定继续？")) return;
    const res = await runOp(() => App().CreateVHDX());
    await refreshInstallWizard(false);
    if (res && res.success && wizardState && wizardState.vhdxReady) setWizardStep(3);
  });
  document.getElementById("btn-wiz-mount-vhdx").addEventListener("click", async () => {
    const res = await runOp(() => App().MountVHDX());
    await refreshInstallWizard(false);
    if (res && res.success && wizardState && wizardState.vhdxReady) setWizardStep(3);
  });
  document.getElementById("btn-wiz-test-clone").addEventListener("click", async () => {
    const res = await runOp(() => App().TestBlockClone());
    const box = document.getElementById("wiz-clone-result");
    if (res) {
      box.classList.remove("hidden");
      box.textContent = (res.success ? "自检通过：" : "自检失败：") + res.message;
    }
    await refreshInstallWizard(false);
  });
  document.getElementById("btn-wiz-migrate").addEventListener("click", async () => {
    if (!confirm("将把国服与国际服源目录迁移到 ReFS 虚拟盘并执行全量 SHA256 校验（原源目录保持不变），确定开始？")) return;
    const res = await runOp(() => App().MigrateDualVersions());
    await refreshInstallWizard(false);
    if (res && res.success && wizardState && wizardState.dualMigrated) setWizardStep(4);
  });
  document.getElementById("btn-wiz-copy-active").addEventListener("click", async () => {
    const txt = document.getElementById("wiz-active-dir-code").textContent;
    try {
      await navigator.clipboard.writeText(txt);
      showToast("ok", "已复制活动目录路径：" + txt);
    } catch {}
  });
  document.getElementById("btn-wiz-launch-bnet").addEventListener("click", async () => {
    const res = await App().LaunchBattleNet();
    if (!res.success) appendLog("err", res.message);
  });
  document.getElementById("btn-wiz-shortcuts").addEventListener("click", async () => {
    await runOp(() => App().CreateDesktopShortcuts());
    await refreshInstallWizard(false);
  });
  document.getElementById("btn-wiz-go-switch").addEventListener("click", () => switchTab("switch"));

  // Uninstall Wizard events
  document.getElementById("btn-uninst-refresh").addEventListener("click", refreshUninstallPreview);
  document.getElementById("btn-uninst-close-bnet").addEventListener("click", async () => {
    await runOp(() => App().CloseBattleNet());
    await refreshUninstallPreview();
  });

  const applyUninstPreset = (s, d, del, sn, cf) => {
    document.getElementById("uninst-shortcuts").checked = s;
    document.getElementById("uninst-dismount").checked = d;
    document.getElementById("uninst-delete-vhdx").checked = del;
    document.getElementById("uninst-snapshots").checked = sn;
    document.getElementById("uninst-config").checked = cf;
    document.getElementById("uninst-confirm-danger").checked = false;
    updateUninstallBtnState();
  };
  document.getElementById("btn-preset-light").addEventListener("click", () => applyUninstPreset(true, false, false, false, true));
  document.getElementById("btn-preset-dismount").addEventListener("click", () => applyUninstPreset(true, true, false, false, false));
  document.getElementById("btn-preset-full").addEventListener("click", () => applyUninstPreset(true, true, true, true, true));

  document.getElementById("uninst-delete-vhdx").addEventListener("change", (e) => {
    if (e.target.checked) {
      document.getElementById("uninst-dismount").checked = true;
      document.getElementById("uninst-confirm-danger").checked = false;
    }
    updateUninstallBtnState();
  });
  document.getElementById("uninst-dismount").addEventListener("change", (e) => {
    if (!e.target.checked && document.getElementById("uninst-delete-vhdx").checked) {
      document.getElementById("uninst-delete-vhdx").checked = false;
      document.getElementById("uninst-confirm-danger").checked = false;
    }
    updateUninstallBtnState();
  });
  ["uninst-shortcuts", "uninst-snapshots", "uninst-config", "uninst-confirm-danger"].forEach(id => {
    document.getElementById(id).addEventListener("change", updateUninstallBtnState);
  });

  document.getElementById("btn-run-uninstall").addEventListener("click", async () => {
    const opts = {
      removeShortcuts: document.getElementById("uninst-shortcuts").checked,
      dismountVHDX: document.getElementById("uninst-dismount").checked,
      deleteVHDX: document.getElementById("uninst-delete-vhdx").checked,
      removeSnapshots: document.getElementById("uninst-snapshots").checked,
      removeConfig: document.getElementById("uninst-config").checked,
    };
    const summary = [];
    if (opts.removeShortcuts) summary.push("• 删除桌面快捷方式");
    if (opts.dismountVHDX) summary.push("• 安全卸载 ReFS 虚拟磁盘");
    if (opts.deleteVHDX) summary.push("• 永久删除 Overwatch-ReFS.vhdx（不可撤销！）");
    if (opts.removeSnapshots) summary.push("• 删除本地 UnifiedAuth 快照");
    if (opts.removeConfig) summary.push("• 删除本地配置与账号本");
    if (!confirm("即将执行以下卸载/清理操作：\n\n" + summary.join("\n") + "\n\n确定继续吗？")) return;

    const res = await runOp(() => App().RunUninstall(opts));
    const card = document.getElementById("uninst-result-card");
    const pill = document.getElementById("uninst-result-pill");
    const body = document.getElementById("uninst-result-body");
    card.classList.remove("hidden");
    pill.textContent = res && res.success ? "已完成" : "存在失败项";
    pill.className = "pill " + (res && res.success ? "pill-cn" : "pill-muted");

    let html = `<div><strong>${escapeHtml(res ? res.message : "未知结果")}</strong></div>`;
    if (res && res.removedItems && res.removedItems.length > 0) {
      html += `<div style="margin-top:8px;color:var(--ok);">已处理：</div><ul class="uninst-list">${res.removedItems.map(x => `<li>${escapeHtml(x)}</li>`).join("")}</ul>`;
    }
    if (res && res.skippedItems && res.skippedItems.length > 0) {
      html += `<div style="margin-top:6px;">已跳过：</div><ul class="uninst-list">${res.skippedItems.map(x => `<li>${escapeHtml(x)}</li>`).join("")}</ul>`;
    }
    if (res && res.errors && res.errors.length > 0) {
      html += `<div style="margin-top:6px;color:var(--err);">错误：</div><ul class="uninst-list">${res.errors.map(x => `<li>${escapeHtml(x)}</li>`).join("")}</ul>`;
    }
    if (uninstallPreview && uninstallPreview.executablePath) {
      html += `<div style="margin-top:8px;">如需彻底移除本程序，关闭窗口后手动删除可执行文件即可：<br/><code>${escapeHtml(uninstallPreview.executablePath)}</code></div>`;
    }
    body.innerHTML = html;
    document.getElementById("uninst-confirm-danger").checked = false;
    await refreshUninstallPreview();
  });

  // Debug toggle in Settings & detached console controls
  document.getElementById("cfg-debugMode").addEventListener("change", (e) => {
    setDebugMode(e.target.checked, true);
  });
  document.getElementById("btn-close-debug").addEventListener("click", () => setDebugMode(false, true));
  document.getElementById("btn-open-debug-from-toast").addEventListener("click", () => setDebugMode(true, true));
  document.getElementById("btn-dedup-deploy").addEventListener("click", () => runOp(() => App().DeduplicateSeasonFiles()));
  document.getElementById("btn-dedup-banner").addEventListener("click", () => runOp(() => App().DeduplicateSeasonFiles()));
  document.getElementById("btn-clear-log").addEventListener("click", () => {
    document.getElementById("log-box").innerHTML = "";
    logHistory.length = 0;
  });
  document.getElementById("btn-copy-log").addEventListener("click", async () => {
    try {
      await navigator.clipboard.writeText(logHistory.join("\n"));
      showToast("ok", "已复制 Debug 日志到剪贴板");
    } catch {}
  });
  makeDebugDraggable();

  // Region filters
  document.querySelectorAll("#region-filters .filter-pill").forEach(pill => {
    pill.addEventListener("click", () => {
      document.querySelectorAll("#region-filters .filter-pill").forEach(p => p.classList.remove("active"));
      pill.classList.add("active");
      selectedRegionFilter = pill.dataset.region;
      if (currentStatus) renderAccountsTable(currentStatus.accounts || []);
    });
  });

  document.getElementById("btn-refresh").addEventListener("click", refreshAll);
  document.getElementById("btn-save-cur-snap").addEventListener("click", () => runOp(() => App().SaveCurrentSnapshot()));
  document.getElementById("btn-force-kill-game").addEventListener("click", async () => {
    try {
      const gps = await App().GetGameProcessStatus();
      if (!gps.overwatchRunning && !gps.neacLoaderRunning) {
        showToast("info", "当前未检测到运行中的游戏（Overwatch.exe）或 NeacLoader.exe 进程");
        return;
      }
      if (gps.neacLoaderRunning && !gps.overwatchRunning) {
        await executeForceKillGame();
        return;
      }
      showGameKillModal(
        "confirm",
        "确认强制关闭游戏",
        "检测到《守望先锋》（<code>Overwatch.exe</code>）正在运行，强制关闭将立即结束游戏及相关加载进程，未保存的设置或对局进度可能丢失，是否继续？",
        "取消",
        "强制关闭游戏"
      );
    } catch (e) {
      appendLog("err", "检测游戏进程失败：" + e);
    }
  });
  document.getElementById("btn-kill-modal-cancel").addEventListener("click", hideGameKillModal);
  document.getElementById("btn-kill-modal-confirm").addEventListener("click", executeForceKillGame);

  // Quick CN / Global switch
  document.getElementById("btn-switch-cn").addEventListener("click", () => {
    const noLaunch = document.getElementById("chk-nolaunch").checked;
    runOp(() => App().SwitchRegion("CN", noLaunch));
  });
  document.getElementById("btn-switch-global").addEventListener("click", () => {
    const noLaunch = document.getElementById("chk-nolaunch").checked;
    runOp(() => App().SwitchRegion("Global", noLaunch));
  });

  // Add account drawer
  document.getElementById("btn-toggle-add").addEventListener("click", () => {
    document.getElementById("add-account-box").classList.toggle("hidden");
  });
  document.getElementById("btn-confirm-add").addEventListener("click", async () => {
    const reg = document.getElementById("add-region").value;
    const acc = document.getElementById("add-account-input").value.trim();
    const note = document.getElementById("add-note-input").value.trim();
    if (!acc) {
      appendLog("err", "请输入账号邮箱或手机号。");
      return;
    }
    const res = await App().AddAccount(acc, reg, note);
    if (!res.success) appendLog("err", res.message);
    else {
      document.getElementById("add-account-input").value = "";
      document.getElementById("add-note-input").value = "";
    }
    await refreshAll();
  });
  document.getElementById("btn-wait-login").addEventListener("click", async () => {
    const reg = document.getElementById("add-region").value;
    document.getElementById("btn-wait-login").classList.add("hidden");
    document.getElementById("btn-cancel-wait").classList.remove("hidden");
    setButtonsBusy(true);
    const res = await App().LaunchAndWaitForLogin(reg);
    if (!res.success) {
      appendLog("err", res.message);
      document.getElementById("btn-wait-login").classList.remove("hidden");
      document.getElementById("btn-cancel-wait").classList.add("hidden");
      setButtonsBusy(false);
    } else {
      showToast("info", res.message);
    }
  });
  document.getElementById("btn-cancel-wait").addEventListener("click", async () => {
    await App().CancelWaitForLogin();
  });

  document.getElementById("btn-mount-quick").addEventListener("click", () => runOp(() => App().MountVHDX()));
  document.getElementById("btn-mount-deploy").addEventListener("click", () => runOp(() => App().MountVHDX()));
  document.getElementById("btn-close-bnet").addEventListener("click", () => runOp(() => App().CloseBattleNet()));
  document.getElementById("btn-shortcuts-quick").addEventListener("click", () => runOp(() => App().CreateDesktopShortcuts()));
  document.getElementById("btn-shortcuts-deploy").addEventListener("click", () => runOp(() => App().CreateDesktopShortcuts()));

  document.getElementById("btn-preflight").addEventListener("click", async () => {
    const rep = await App().RunPreflight();
    const box = document.getElementById("preflight-result");
    const items = [
      ["Windows 版本", rep.windowsVersion || "未知", true],
      ["Dev Drive (ReFS) 支持", rep.devDriveSupported ? "支持" : "不支持", rep.devDriveSupported],
      ["VHDX 虚拟磁盘", rep.vhdxExists ? `已存在 (${fmtGiB(rep.vhdxSizeBytes)})` : "未创建", rep.vhdxExists],
      ["ReFS 虚拟盘挂载", rep.driveReady ? `${rep.driveFileSystem} / ${rep.driveLabel} (剩 ${fmtGiB(rep.driveFreeBytes)})` : "未挂载", rep.driveReady],
      ["宿主机磁盘剩余空间", fmtGiB(rep.hostFreeBytes), rep.hostFreeBytes > 20 * 1024 ** 3],
      ["战网启动器", rep.launcherExists ? "存在" : "未找到", rep.launcherExists],
      ["Agent product.db 绑定", rep.productDBOk ? "已绑定活动目录" : "未绑定", rep.productDBOk],
      ["国服源目录分支", rep.cnSourceStatus.exists ? `${rep.cnSourceStatus.branch} (${rep.cnSourceStatus.version})` : "不存在/未配置", rep.cnSourceStatus.exists && !rep.cnSourceStatus.error],
      ["国际服源目录分支", rep.globalSourceStatus.exists ? `${rep.globalSourceStatus.branch} (${rep.globalSourceStatus.version})` : "不存在/未配置", rep.globalSourceStatus.exists && !rep.globalSourceStatus.error],
    ];
    box.innerHTML = items.map(([k, v, ok]) => `
      <div class="kv-item"><span class="kv-k">${escapeHtml(k)}</span><span class="kv-v ${ok ? "kv-ok" : "kv-bad"}">${escapeHtml(v)}</span></div>
    `).join("");
    appendLog("ok", "环境前置检查完成。");
  });

  document.getElementById("btn-create-vhdx").addEventListener("click", () => {
    if (confirm("将新建一个独立的动态 ReFS Dev Drive 虚拟磁盘（绝不触碰物理分区），确定继续？")) {
      runOp(() => App().CreateVHDX());
    }
  });
  document.getElementById("btn-test-clone").addEventListener("click", () => runOp(() => App().TestBlockClone()));
  document.getElementById("btn-migrate").addEventListener("click", () => {
    if (confirm("将把国服与国际服源目录迁移到 ReFS 虚拟盘并执行全量 SHA256 校验（原源目录保持不变），确定开始？")) {
      runOp(() => App().MigrateDualVersions());
    }
  });

  document.getElementById("settings-form").addEventListener("submit", async (e) => {
    e.preventDefault();
    const next = {
      runtimeDir: document.getElementById("cfg-runtimeDir").value.trim(),
      launcher: document.getElementById("cfg-launcher").value.trim(),
      driveLetter: document.getElementById("cfg-driveLetter").value.trim().toUpperCase(),
      volumeLabel: document.getElementById("cfg-volumeLabel").value.trim(),
      capacityGiB: parseInt(document.getElementById("cfg-capacityGiB").value, 10) || 200,
      cnBranch: document.getElementById("cfg-cnBranch").value.trim(),
      cnRegion: document.getElementById("cfg-cnRegion").value.trim().toUpperCase(),
      globalBranch: document.getElementById("cfg-globalBranch").value.trim(),
      globalRegion: document.getElementById("cfg-globalRegion").value.trim().toUpperCase(),
      cnSource: document.getElementById("cfg-cnSource").value.trim(),
      globalSource: document.getElementById("cfg-globalSource").value.trim(),
      enableAccountSwitch: document.getElementById("cfg-enableAccountSwitch").checked,
      enableAuthSnapshot: document.getElementById("cfg-enableAuthSnapshot").checked,
      autoCloseBattleNet: document.getElementById("cfg-autoCloseBattleNet").checked,
      autoDedupOnSeasonUpdate: document.getElementById("cfg-autoDedupOnSeasonUpdate").checked,
      debugMode: document.getElementById("cfg-debugMode").checked,
      lastDedupSeason: currentCfg ? currentCfg.lastDedupSeason : "",
      lastDedupTime: currentCfg ? currentCfg.lastDedupTime : "",
      lastDedupBytes: currentCfg ? currentCfg.lastDedupBytes : 0,
      cnAccount: document.getElementById("cfg-cnAccount").value.trim(),
      globalAccount: document.getElementById("cfg-globalAccount").value.trim(),
      cnLanguage: document.getElementById("cfg-cnLanguage").value.trim(),
      globalLanguage: document.getElementById("cfg-globalLanguage").value.trim(),
      battleNetConfigPath: document.getElementById("cfg-battleNetConfigPath").value.trim(),
      snapshotRoot: document.getElementById("cfg-snapshotRoot").value.trim(),
    };
    const res = await App().SaveConfig(next);
    if (!res.success) appendLog("err", res.message);
    await refreshAll();
  });

  document.querySelectorAll("[data-browse-dir]").forEach(btn => {
    btn.addEventListener("click", async () => {
      const dir = await App().BrowseDirectory("选择目录");
      if (dir) document.getElementById(btn.dataset.browseDir).value = dir;
    });
  });
  document.querySelectorAll("[data-browse-file]").forEach(btn => {
    btn.addEventListener("click", async () => {
      const file = await App().BrowseFile("选择可执行文件", "*.exe");
      if (file) document.getElementById(btn.dataset.browseFile).value = file;
    });
  });

  document.getElementById("btn-cancel-autoquit").addEventListener("click", () => {
    if (autoQuitTimer) {
      clearInterval(autoQuitTimer);
      autoQuitTimer = null;
    }
    document.getElementById("quick-banner").classList.add("hidden");
    appendLog("info", "已取消自动关闭，留在管理窗口。");
  });
}

async function init() {
  setupEvents();

  if (window.runtime && window.runtime.EventsOn) {
    window.runtime.EventsOn("app:log", (payload) => {
      if (payload) appendLog(payload.level || "info", payload.text || "", payload.time);
    });
    window.runtime.EventsOn("app:login-wait-done", async () => {
      document.getElementById("btn-wait-login").classList.remove("hidden");
      document.getElementById("btn-cancel-wait").classList.add("hidden");
      setButtonsBusy(false);
      await refreshAll();
    });
    window.runtime.EventsOn("app:game-launch-stalled", (payload) => {
      const sec = (payload && payload.elapsedSeconds) ? payload.elapsedSeconds : 30;
      showGameKillModal(
        "stall",
        "检测到游戏可能未启动成功",
        `后台进程 <code>NeacLoader.exe</code> 已运行 ${escapeHtml(sec)} 秒，但仍未检测到《守望先锋》（<code>Overwatch.exe</code>）启动。<br/>可能是国服管理员权限授权失败导致战网卡在“正在游戏中”，是否强制关闭游戏？`,
        "暂不关闭",
        "强制关闭游戏"
      );
      refreshAll();
    });
    window.runtime.EventsOn("app:game-launch-stalled-cleared", () => {
      if (killModalMode === "stall") {
        hideGameKillModal();
      }
      refreshAll();
    });
  }
  await refreshAll();
  setDebugMode(!!(currentCfg && currentCfg.debugMode), false);
  appendLog("info", "就绪。配置文件：" + (currentStatus ? currentStatus.configPath : ""));

  const mode = await App().GetStartupMode();
  if (mode && (mode.account || mode.region)) {
    const banner = document.getElementById("quick-banner");
    const bText = document.getElementById("quick-banner-text");
    banner.classList.remove("hidden");
    let res;
    if (mode.account) {
      const regCode = mode.regionCode || "CN";
      bText.textContent = `快捷启动模式：正在切换到 ${mode.account} [${regCode}]…`;
      res = await runOp(() => App().SwitchAccount(mode.account, regCode, !!mode.noLaunch));
    } else {
      bText.textContent = `快捷启动模式：正在切换到 ${mode.region === "CN" ? "国服 (CN)" : "国际服 (Global)"}…`;
      res = await runOp(() => App().SwitchRegion(mode.region, !!mode.noLaunch));
    }
    if (res && res.success) {
      let sec = 3;
      bText.textContent = `切换完成！${sec} 秒后自动关闭窗口…`;
      autoQuitTimer = setInterval(() => {
        sec--;
        if (sec <= 0) {
          clearInterval(autoQuitTimer);
          App().Quit();
        } else {
          bText.textContent = `切换完成！${sec} 秒后自动关闭窗口…`;
        }
      }, 1000);
    } else {
      bText.textContent = `切换未完成：${res ? res.message : "发生错误"}`;
      setDebugMode(true, false);
    }
    return;
  }

  // Normal interactive mode: show setup guide banner if ReFS is not deployed yet
  if (!setupBannerDismissed && currentStatus && !currentStatus.vhdxExists && !currentStatus.volume.ready) {
    document.getElementById("setup-banner").classList.remove("hidden");
  }

  // Normal interactive mode: if new synchronized Major.Minor season detected and idle, auto-run block-clone dedup once
  if (
    !autoDedupTriggered &&
    currentCfg && currentCfg.autoDedupOnSeasonUpdate &&
    currentStatus && currentStatus.seasonDedup && currentStatus.seasonDedup.needsDedup &&
    currentStatus.runningProcesses && currentStatus.runningProcesses.length === 0
  ) {
    autoDedupTriggered = true;
    showToast("info", `检测到新赛季 ${currentStatus.seasonDedup.cnSeason} 已双服同步，正在后台校验并重新块克隆去重…`);
    await runOp(() => App().DeduplicateSeasonFiles());
  }
}

window.addEventListener("DOMContentLoaded", init);
