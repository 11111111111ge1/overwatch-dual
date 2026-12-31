const App = () => window.go.main.App;

let currentCfg = null;
let currentStatus = null;
let selectedRegionFilter = "ALL";
let autoQuitTimer = null;
let toastTimer = null;
let debugMode = false;
let streamerMode = false;
const logEntries = [];

let autoDedupTriggered = false;
let wizardMode = "install"; // "install" | "uninstall"
let wizardStep = 1;
let wizardInitialized = false;
let wizardState = null;
let uninstallPreview = null;
let setupBannerDismissed = false;
let elevatedBannerDismissed = false;
let killModalMode = null; // "stall" | "confirm" | null
let lastNonWizardTab = "switch";
let editingNoteTarget = null; // { account, region, regLabel }
let latestUpdateCheck = null;
let updateBannerDismissed = false;
let updateApplying = false;

const REGION_LABELS = {
  CN: "国服",
  TW: "亚服",
  KR: "韩服",
  US: "美服",
  EU: "欧服",
};

function regionLabel(code) {
  const key = String(code || "").toUpperCase();
  return REGION_LABELS[key] || code || "";
}

function maskAccount(raw) {
  const s = String(raw || "");
  if (!streamerMode || !s) return s;

  // Email: keep recognizable prefix/suffix and masked domain + TLD
  const atIdx = s.indexOf("@");
  if (atIdx > 0 && atIdx < s.length - 1) {
    const local = s.slice(0, atIdx);
    const domain = s.slice(atIdx + 1);
    let maskedLocal;
    if (local.length <= 1) maskedLocal = "*";
    else if (local.length === 2) maskedLocal = local[0] + "*";
    else if (local.length <= 4) maskedLocal = local[0] + "***";
    else maskedLocal = local.slice(0, 2) + "***" + local.slice(-1);

    const dotIdx = domain.lastIndexOf(".");
    let maskedDomain;
    if (dotIdx > 0 && dotIdx < domain.length - 1) {
      maskedDomain = domain[0] + "***" + domain.slice(dotIdx);
    } else {
      maskedDomain = domain.length > 1 ? domain[0] + "***" : "*";
    }
    return `${maskedLocal}@${maskedDomain}`;
  }

  // Phone number (optional +country code and 7-15 digits)
  const compact = s.replace(/[\s-]/g, "");
  const phoneMatch = compact.match(/^(\+86)?(1[3-9]\d{9})$/) || compact.match(/^(\+\d{1,3}?)?(\d{7,15})$/);
  if (phoneMatch) {
    const prefix = phoneMatch[1] || "";
    const digits = phoneMatch[2];
    if (digits.length >= 8) {
      return `${prefix}${digits.slice(0, 3)}****${digits.slice(-4)}`;
    }
    return `${prefix}${digits.slice(0, 2)}***${digits.slice(-2)}`;
  }

  // BattleTag (Name#1234)
  const hashIdx = s.indexOf("#");
  if (hashIdx > 0 && hashIdx < s.length - 1) {
    const name = s.slice(0, hashIdx);
    const tag = s.slice(hashIdx + 1);
    const maskedName = name.length <= 2 ? name[0] + "*" : name.slice(0, 2) + "***";
    const maskedTag = tag.length <= 2 ? "**" : "**" + tag.slice(-2);
    return `${maskedName}#${maskedTag}`;
  }

  // Generic account identifier
  if (s.length <= 1) return "*";
  if (s.length === 2) return s[0] + "*";
  if (s.length <= 5) return s[0] + "***" + s.slice(-1);
  return s.slice(0, 2) + "***" + s.slice(-2);
}

function maskPath(raw) {
  const s = String(raw || "");
  if (!streamerMode || !s) return s;
  return s.replace(/([A-Za-z]:\\Users\\)([^\\/\s"'<>|]+)/gi, (_, prefix, user) => {
    const maskedUser = user.length <= 1 ? "*" : user[0] + "***";
    return prefix + maskedUser;
  });
}

function collectKnownAccounts() {
  const set = new Set();
  if (currentCfg) {
    if (currentCfg.cnAccount) set.add(currentCfg.cnAccount);
    if (currentCfg.globalAccount) set.add(currentCfg.globalAccount);
  }
  if (currentStatus) {
    if (currentStatus.battleNetConfig) {
      if (currentStatus.battleNetConfig.currentAccount) set.add(currentStatus.battleNetConfig.currentAccount);
      for (const acc of (currentStatus.battleNetConfig.savedAccounts || [])) {
        if (acc) set.add(acc);
      }
    }
    for (const a of (currentStatus.accounts || [])) {
      if (a && a.account) set.add(a.account);
    }
  }
  return [...set].sort((a, b) => b.length - a.length);
}

function escapeRegExp(s) {
  return String(s).replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
}

function maskSensitiveText(raw) {
  let text = String(raw || "");
  if (!streamerMode || !text) return text;
  for (const acc of collectKnownAccounts()) {
    if (acc.length < 3) continue;
    const re = new RegExp(escapeRegExp(acc), "gi");
    text = text.replace(re, maskAccount(acc));
  }
  text = text.replace(/[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}/g, (m) => maskAccount(m));
  text = text.replace(/(^|[^\d])(1[3-9]\d{9})(?!\d)/g, (_, lead, phone) => lead + maskAccount(phone));
  return maskPath(text);
}

function setMaskedInput(id, rawVal, maskFn, lockHint) {
  const el = document.getElementById(id);
  if (!el) return;
  const val = rawVal || "";
  el.dataset.rawValue = val;
  el.dataset.dirty = "false";
  if (streamerMode && val) {
    const masked = maskFn(val);
    el.value = masked;
    if (masked !== val) {
      el.readOnly = true;
      el.classList.add("input-masked");
      el.title = lockHint || "主播模式已打码保护，关闭主播模式后可编辑";
      return;
    }
  }
  el.value = val;
  el.readOnly = false;
  el.classList.remove("input-masked");
  el.title = "";
}

function getMaskedInputValue(id) {
  const el = document.getElementById(id);
  if (!el) return "";
  if (el.classList.contains("input-masked") && el.dataset.dirty !== "true") {
    return (el.dataset.rawValue || "").trim();
  }
  return el.value.trim();
}

function renderLogBox() {
  const box = document.getElementById("log-box");
  if (!box) return;
  box.innerHTML = "";
  for (const entry of logEntries) {
    const line = document.createElement("div");
    line.className = "log-line";
    const tSpan = document.createElement("span");
    tSpan.className = "log-time";
    tSpan.textContent = `[${entry.time}]`;
    const mSpan = document.createElement("span");
    mSpan.className = entry.level === "ok" ? "log-ok" : entry.level === "err" ? "log-err" : "log-info";
    mSpan.textContent = maskSensitiveText(entry.text);
    line.appendChild(tSpan);
    line.appendChild(mSpan);
    box.appendChild(line);
  }
  if (debugMode) box.scrollTop = box.scrollHeight;
}

function setStreamerMode(enabled, persist = true) {
  streamerMode = !!enabled;
  const chk = document.getElementById("cfg-streamerMode");
  if (chk) chk.checked = streamerMode;

  if (currentCfg) {
    currentCfg.streamerMode = streamerMode;
    fillSettingsForm(currentCfg);
  }
  if (currentStatus && currentCfg) {
    renderStatus(currentStatus, currentCfg);
  }
  if (wizardState && currentCfg) {
    renderInstallWizard(wizardState, currentCfg, true);
  }
  if (uninstallPreview) {
    renderUninstallPreview(uninstallPreview);
  }
  renderLogBox();

  if (persist && window.go && window.go.main && window.go.main.App) {
    App().SetStreamerMode(streamerMode).catch(() => {});
  }
}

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

let currentView = "switch"; // "switch" | "settings" | "wizard"
let currentSettingsTab = "general"; // "general" | "snapshots" | "deploy"

function updateTopbarChrome() {
  const brand = document.getElementById("topbar-brand");
  const back = document.getElementById("topbar-back");
  const titleEl = document.getElementById("topbar-page-title");
  const gearBtn = document.getElementById("btn-open-settings");
  const footer = document.getElementById("main-footer");

  const isPrimary = currentView === "switch";
  if (brand) brand.classList.toggle("hidden", !isPrimary);
  if (back) back.classList.toggle("hidden", isPrimary);
  if (footer) footer.classList.toggle("hidden", !isPrimary);
  if (gearBtn) gearBtn.classList.toggle("active", currentView === "settings");

  if (titleEl) {
    if (currentView === "settings") {
      titleEl.textContent = "设置";
    } else if (currentView === "wizard") {
      titleEl.textContent = wizardMode === "uninstall" ? "卸载 VHDX 文件夹" : "首次安装引导";
    }
  }
}

function updateSetupBannerVisibility() {
  const banner = document.getElementById("setup-banner");
  if (!banner) return;
  const needsSetup = currentStatus && !currentStatus.vhdxExists && !currentStatus.volume.ready;
  const shouldShow = !setupBannerDismissed && needsSetup && currentView !== "wizard";
  banner.classList.toggle("hidden", !shouldShow);
}

function switchTab(tabName) {
  const target = (tabName === "settings" || tabName === "wizard") ? tabName : "switch";
  if (target !== "wizard") {
    lastNonWizardTab = target;
  }
  currentView = target;
  document.querySelectorAll(".panel").forEach(p => {
    p.classList.toggle("active", p.id === "tab-" + target);
  });
  updateTopbarChrome();
  updateSetupBannerVisibility();
  const content = document.querySelector(".content");
  if (content) content.scrollTop = 0;
}

function switchSettingsTab(subTab) {
  const target = (subTab === "snapshots" || subTab === "deploy") ? subTab : "general";
  currentSettingsTab = target;
  document.querySelectorAll(".settings-tab").forEach(btn => {
    btn.classList.toggle("active", btn.dataset.settingsTab === target);
  });
  document.querySelectorAll(".settings-pane").forEach(pane => {
    pane.classList.toggle("active", pane.id === "settings-pane-" + target);
  });
  const content = document.querySelector(".content");
  if (content) content.scrollTop = 0;
}

function openWizard(mode) {
  if (currentView !== "wizard") {
    lastNonWizardTab = currentView;
  }
  setWizardMode(mode);
  switchTab("wizard");
}

function effectiveMountDir(cfg) {
  if (!cfg) return "";
  const m = (cfg.mountDir || "").trim().replace(/[\\/]+$/, "");
  if (m) return m;
  const r = (cfg.runtimeDir || "").trim().replace(/[\\/]+$/, "");
  return r ? `${r}\\Mount` : "";
}

function storageModeLabel(mode) {
  if (mode === "diff") return "差分 VHDX (NTFS)";
  if (mode === "refs") return "ReFS VHDX";
  return "自动适配 (ReFS/差分)";
}

function setWizardMode(mode) {
  wizardMode = mode === "uninstall" ? "uninstall" : "install";
  const titleEl = document.getElementById("wizard-title");
  const subEl = document.getElementById("wizard-subtitle");
  if (wizardMode === "install") {
    if (titleEl) titleEl.textContent = "首次安装引导";
    if (subEl) {
      subEl.textContent = "";
      subEl.classList.add("hidden");
    }
  } else {
    if (titleEl) titleEl.textContent = "卸载 VHDX 文件夹引导";
    if (subEl) {
      subEl.textContent = "按需安全卸载 VHDX 文件夹与清理本地受管文件。";
      subEl.classList.remove("hidden");
    }
  }
  document.getElementById("wizard-install-view").classList.toggle("hidden", wizardMode !== "install");
  document.getElementById("wizard-uninstall-view").classList.toggle("hidden", wizardMode !== "uninstall");
  updateTopbarChrome();
  if (wizardMode === "install") {
    refreshInstallWizard(!wizardInitialized);
  } else {
    refreshUninstallPreview();
  }
}

function setWizardStep(step) {
  wizardStep = Math.max(1, step);
  if (wizardState && currentCfg) {
    renderInstallWizard(wizardState, currentCfg, false);
  }
}

async function refreshInstallWizard() {
  try {
    currentCfg = await App().GetConfig();
    wizardState = await App().GetInstallWizardState();
    renderInstallWizard(wizardState, currentCfg, true);
  } catch (e) {
    appendLog("err", "获取安装引导状态失败：" + e);
  }
}

let wiz2DetectedBranch = ""; // "cn" | "global" | ""
let wiz3Disks = [];
let wiz3SelectedLetter = "";

function pickDefaultDiskLetter(disks) {
  const selectable = (disks || []).filter(d => d && d.selectable);
  if (selectable.length === 0) return "";
  // 1. Non-system SSD
  const nonSysSSD = selectable.find(d => !d.isSystem && d.mediaType === "SSD");
  if (nonSysSSD) return nonSysSSD.letter;
  // 2. System SSD (C:)
  const sysSSD = selectable.find(d => d.isSystem && d.mediaType === "SSD");
  if (sysSSD) return sysSSD.letter;
  // 3. HDD
  const hdd = selectable.find(d => d.mediaType === "HDD");
  if (hdd) return hdd.letter;
  // 4. Fallback
  return selectable[0].letter;
}

function diskMediaText(d) {
  if (!d) return "未知磁盘";
  switch (d.mediaType) {
    case "SSD": return "固态硬盘";
    case "HDD": return "机械硬盘";
    case "REMOTE": return "远程/网络盘";
    case "REMOVABLE": return "移动磁盘";
    case "CDROM": return "光驱";
    case "RAMDISK": return "内存盘";
    default: return d.driveType === "fixed" ? "本地磁盘" : "其他磁盘";
  }
}

function formatDiskGiB(bytes) {
  if (!bytes || bytes <= 0) return "0G";
  const g = bytes / (1024 ** 3);
  return (g >= 100 ? Math.round(g) : g.toFixed(1)) + "G";
}

function renderWiz3DiskList() {
  const box = document.getElementById("wiz3-disk-list");
  if (!box) return;
  if (!wiz3Disks || wiz3Disks.length === 0) {
    box.innerHTML = `<div class="mono-dim">未检测到可用磁盘，请直接填写下方安装位置。</div>`;
    return;
  }
  box.innerHTML = wiz3Disks.map(d => {
    const letterChar = (d.letter || "").replace(/:$/, "");
    const selected = d.selectable && d.letter === wiz3SelectedLetter;
    const media = diskMediaText(d);
    let badgeHtml = "";
    if (d.badge) {
      let cls = "wiz3-disk-badge-warn";
      if (d.badge === "推荐") cls = "wiz3-disk-badge-ok";
      else if (!d.selectable) cls = "wiz3-disk-badge-err";
      badgeHtml = `<span class="wiz3-disk-badge ${cls}">${escapeHtml(d.badge)}</span>`;
    }
    const subParts = [];
    if (d.totalBytes > 0) {
      subParts.push(`总容量 ${formatDiskGiB(d.totalBytes)}`);
      subParts.push(`可用空间 ${formatDiskGiB(d.freeBytes)}`);
    }
    if (!d.selectable && d.disableReason) {
      subParts.push(d.disableReason);
    }
    return `
      <button type="button" class="wiz3-disk-item ${selected ? "selected" : ""}" data-disk-letter="${escapeHtml(d.letter)}" ${d.selectable ? "" : "disabled"}>
        <div class="wiz3-disk-left">
          <span class="wiz3-disk-letter">${escapeHtml(letterChar)} 盘</span>
          <div class="wiz3-disk-meta">
            <div class="wiz3-disk-title">
              <span>${escapeHtml(media)}</span>
              ${d.label ? `<span class="mono-dim">(${escapeHtml(d.label)})</span>` : ""}
              ${badgeHtml}
            </div>
            <div class="wiz3-disk-sub">${escapeHtml(subParts.join(" · "))}</div>
          </div>
        </div>
        <span class="wiz3-disk-radio" aria-hidden="true"></span>
      </button>
    `;
  }).join("");

  box.querySelectorAll(".wiz3-disk-item:not(:disabled)").forEach(btn => {
    btn.addEventListener("click", () => {
      const letter = btn.dataset.diskLetter;
      if (!letter) return;
      wiz3SelectedLetter = letter;
      renderWiz3DiskList();
      const input = document.getElementById("wiz3-runtimeDir");
      if (input) {
        const pathHint = "主播模式已隐藏路径中的用户名，关闭主播模式或点「浏览」可修改";
        setMaskedInput("wiz3-runtimeDir", `${letter}\\Overwatch-Dual`, maskPath, pathHint);
      }
    });
  });
}

async function loadWiz3Disks(cfg) {
  try {
    wiz3Disks = await App().ListDisks();
  } catch (e) {
    wiz3Disks = [];
    appendLog("err", "获取磁盘列表失败：" + e);
  }
  const curRuntime = (cfg && cfg.runtimeDir) || "";
  const curLetterMatch = curRuntime.match(/^([A-Za-z]:)/);
  const curLetter = curLetterMatch ? curLetterMatch[1].toUpperCase() : "";
  const curSelectable = wiz3Disks.some(d => d.letter === curLetter && d.selectable);
  if (wiz3SelectedLetter && wiz3Disks.some(d => d.letter === wiz3SelectedLetter && d.selectable)) {
    // keep current choice
  } else if (curSelectable) {
    wiz3SelectedLetter = curLetter;
  } else {
    wiz3SelectedLetter = pickDefaultDiskLetter(wiz3Disks);
  }
  renderWiz3DiskList();
  const pathHint = "主播模式已隐藏路径中的用户名，关闭主播模式或点「浏览」可修改";
  const defaultPath = wiz3SelectedLetter ? `${wiz3SelectedLetter}\\Overwatch-Dual` : (curRuntime || "D:\\Overwatch-Dual");
  setMaskedInput("wiz3-runtimeDir", defaultPath, maskPath, pathHint);
}

let wiz4Running = false;
let wiz5RegionFilter = "ALL";

function setWiz4StepState(key, state, statusText) {
  const el = document.querySelector(`#wiz4-steps .wiz4-step[data-mstep="${key}"]`);
  if (!el) return;
  el.classList.remove("active", "done", "err");
  if (state) el.classList.add(state);
  const stEl = el.querySelector(".wiz4-step-status");
  if (stEl) stEl.textContent = statusText || "";
}

async function runWiz4Migration() {
  if (wiz4Running) return;
  wiz4Running = true;

  const titleEl = document.getElementById("wiz4-title");
  const subEl = document.getElementById("wiz4-subtitle");
  const barEl = document.getElementById("wiz4-progress-bar");
  const errEl = document.getElementById("wiz4-error-box");
  const retryBtn = document.getElementById("btn-wiz4-retry");
  const nextBtn = document.getElementById("btn-wiz4-next");
  const prevBtn = document.getElementById("btn-wiz4-prev");

  if (titleEl) titleEl.textContent = "正在迁移游戏文件…";
  if (subEl) subEl.textContent = "迁移过程中请勿关闭本程序或手动操作游戏目录。";
  if (barEl) { barEl.className = "wiz4-progress-bar"; barEl.style.width = "10%"; }
  if (errEl) { errEl.classList.add("hidden"); errEl.textContent = ""; }
  if (retryBtn) retryBtn.classList.add("hidden");
  if (nextBtn) nextBtn.disabled = true;
  if (prevBtn) prevBtn.disabled = true;

  setWiz4StepState("vhdx", "", "等待中");
  setWiz4StepState("check", "", "等待中");
  setWiz4StepState("migrate", "", "等待中");

  const failAt = (stepKey, msg) => {
    setWiz4StepState(stepKey, "err", "失败");
    if (barEl) barEl.className = "wiz4-progress-bar err";
    if (titleEl) titleEl.textContent = "迁移未完成";
    if (subEl) subEl.textContent = "请查看下方原因后点击「重试迁移」。";
    if (errEl) { errEl.classList.remove("hidden"); errEl.textContent = msg || "发生未知错误"; }
    if (retryBtn) retryBtn.classList.remove("hidden");
    if (prevBtn) prevBtn.disabled = false;
    wiz4Running = false;
  };

  try {
    const ws = await App().GetInstallWizardState();
    wizardState = ws;

    // 1. Create / Mount VHDX
    setWiz4StepState("vhdx", "active", "等待授权…");
    if (barEl) barEl.style.width = "22%";
    if (!ws.vhdxReady) {
      const pre = ws.preflight || {};
      const r1 = pre.vhdxExists ? await runOp(() => App().MountVHDX()) : await runOp(() => App().CreateVHDX());
      if (!r1 || !r1.success) {
        const rawMsg = (r1 && r1.message) || "创建或挂载 VHDX 失败";
        if (rawMsg.includes("已取消管理员权限授权")) {
          return failAt("vhdx", "你取消了管理员权限授权（UAC）。创建和挂载虚拟磁盘需要一次管理员授权，点击「重试迁移」可重新授权。");
        }
        return failAt("vhdx", rawMsg);
      }
    }
    setWiz4StepState("vhdx", "done", "已完成");
    if (barEl) barEl.style.width = "45%";

    // 2. Storage self-test
    setWiz4StepState("check", "active", "校验中…");
    const r2 = await runOp(() => App().TestBlockClone());
    if (!r2 || !r2.success) {
      return failAt("check", (r2 && r2.message) || "存储自检未通过");
    }
    setWiz4StepState("check", "done", "已完成");
    if (barEl) barEl.style.width = "68%";

    // 3. Migrate & verify
    setWiz4StepState("migrate", "active", "迁移中…");
    const wsAfterCheck = await App().GetInstallWizardState();
    if (!wsAfterCheck.dualMigrated) {
      const r3 = await runOp(() => App().MigrateDualVersions());
      if (!r3 || !r3.success) {
        return failAt("migrate", (r3 && r3.message) || "游戏文件迁移失败");
      }
    }
    setWiz4StepState("migrate", "done", "已完成");
    if (barEl) { barEl.className = "wiz4-progress-bar done"; barEl.style.width = "100%"; }
    if (titleEl) titleEl.textContent = "迁移完成";
    if (subEl) subEl.textContent = "游戏文件已准备就绪，可以继续登录战网账号。";
    if (nextBtn) nextBtn.disabled = false;
    if (prevBtn) prevBtn.disabled = false;
    await refreshAll();
    wizardState = await App().GetInstallWizardState();
  } catch (e) {
    return failAt("migrate", String(e));
  } finally {
    wiz4Running = false;
  }
}

function renderWiz5Summary(ws, cfg) {
  const effectiveCfg = cfg || currentCfg;
  const effectiveWs = ws || wizardState;
  const pre = (effectiveWs && effectiveWs.preflight) || {};
  const mountDir = pre.mountDir || effectiveMountDir(effectiveCfg) || "C:\\Overwatch-Dual\\Mount";
  const activeDirRaw = `${mountDir}\\Overwatch`;

  const codeEl = document.getElementById("wiz5-active-dir-code");
  if (codeEl) {
    codeEl.textContent = maskPath(activeDirRaw);
    codeEl.dataset.rawValue = activeDirRaw;
  }

  const bindBadge = document.getElementById("wiz5-bind-badge");
  if (bindBadge) {
    if (pre.productDBOk) {
      bindBadge.textContent = "已绑定";
      bindBadge.className = "pill pill-cn";
    } else {
      bindBadge.textContent = "未绑定";
      bindBadge.className = "pill pill-muted";
    }
  }

  // 仅当本机不存在 C:\ProgramData\Battle.net\Agent\product.db 时才显示独立「启动战网」按钮
  const launchBnetBtn = document.getElementById("btn-wiz5-launch-bnet");
  if (launchBnetBtn) {
    launchBnetBtn.classList.toggle("hidden", pre.productDBExists !== false);
  }

  renderWiz5AccountsList((currentStatus && currentStatus.accounts) || []);

  const amChk = document.getElementById("wiz5-enable-automount");
  const amLbl = document.getElementById("wiz5-automount-label");
  const am = currentStatus && currentStatus.autoMount;
  if (amLbl) {
    if (am && am.enabled && !am.needsUpdate) {
      amLbl.textContent = "开机自动挂载 VHDX（已开启，无需重复授权）";
    } else if (am && am.enabled && am.needsUpdate) {
      amLbl.textContent = "更新开机自动挂载任务路径（程序位置已变更 · 需一次授权）";
    } else {
      amLbl.textContent = "开启开机自动挂载 VHDX（重启后静默挂载，日常切服免管理员弹窗 · 需一次授权）";
    }
  }
  if (amChk && am && am.enabled && !am.needsUpdate) {
    amChk.checked = true;
  }
}

function renderWiz5AccountsList(accounts) {
  const box = document.getElementById("wiz5-accounts-list");
  if (!box) return;
  box.innerHTML = "";
  const list = accounts || [];
  const filtered = wiz5RegionFilter === "ALL"
    ? list
    : list.filter(a => a.region === wiz5RegionFilter);

  if (filtered.length === 0) {
    box.innerHTML = `<div class="empty-hint">该筛选条件下暂无账号。点击右上角「+ 添加账号」，选择区服并启动战网登录即可自动收录。</div>`;
    return;
  }

  for (const a of filtered) {
    const item = document.createElement("div");
    item.className = "account-row";
    const isCN = a.region === "CN";
    const onlineDot = a.isCurrent ? `<span class="online-dot" title="当前活动账号"></span>` : "";
    const curTag = a.isCurrent ? `<span class="account-tag is-cur">当前</span>` : "";
    const noteText = a.note ? ` · ${escapeHtml(a.note)}` : "";
    const displayAcc = maskAccount(a.account);
    const regLabel = regionLabel(a.region);

    item.innerHTML = `
      <div class="account-identity">
        <div class="region-badge ${isCN ? "is-cn" : "is-global"}">${escapeHtml(regLabel)}${onlineDot}</div>
        <div class="account-info">
          <div class="account-name-row">
            <span class="account-name" title="${escapeHtml(displayAcc)}">${escapeHtml(displayAcc)}</span>
            ${curTag}
          </div>
          <div class="account-sub">${escapeHtml(regLabel)}${noteText}</div>
          <div class="account-links">
            <button type="button" class="btn-link-action" data-act-note title="编辑此账号的备注">备注</button>
            <button type="button" class="btn-link-action is-danger" data-act-remove title="从账号本删除此账号">删除此账号</button>
          </div>
        </div>
      </div>
    `;

    item.querySelector("[data-act-note]").addEventListener("click", () => {
      openNoteModal(a.account, a.region, regLabel, a.note || "");
    });
    item.querySelector("[data-act-remove]").addEventListener("click", async () => {
      const ok = a.hasSnapshot
        ? confirm(`删除此账号 ${maskAccount(a.account)} [${regLabel}]？\n按「确定」同时删除该区服登录信息快照；按「取消」放弃。`)
        : confirm(`确定删除此账号 ${maskAccount(a.account)} [${regLabel}]？`);
      if (!ok) return;
      await App().RemoveAccount(a.account, a.region, a.hasSnapshot);
      await refreshAll();
    });

    box.appendChild(item);
  }
}

function renderInstallWizard(ws, cfg, syncInputs) {
  // 新版首次安装引导（1 欢迎 -> 2 定位游戏 -> 3 选择磁盘 -> 4 迁移进度 -> 5 登录账号）。
  const welcomeCard = document.getElementById("wiz-page-welcome");
  const locateCard = document.getElementById("wiz-page-locate");
  const targetCard = document.getElementById("wiz-page-target");
  const migrateCard = document.getElementById("wiz-page-migrate");
  const loginCard = document.getElementById("wiz-page-login");
  if (welcomeCard) welcomeCard.classList.toggle("hidden", wizardStep !== 1);
  if (locateCard) locateCard.classList.toggle("hidden", wizardStep !== 2);
  if (targetCard) targetCard.classList.toggle("hidden", wizardStep !== 3);
  if (migrateCard) migrateCard.classList.toggle("hidden", wizardStep !== 4);
  if (loginCard) loginCard.classList.toggle("hidden", wizardStep !== 5);
  if (wizardStep === 5) renderWiz5Summary(ws, cfg);
  if (wizardStep === 3 && syncInputs && cfg) {
    const pathHint = "主播模式已隐藏路径中的用户名，关闭主播模式或点「浏览」可修改";
    const modeEl = document.getElementById("wiz3-storageMode");
    if (modeEl) modeEl.value = cfg.storageMode || "auto";
    // 若 mountDir 仍是默认派生的 <runtimeDir>\Mount，则留空，确保切换磁盘时自动跟随新目录
    const cleanRuntime = (cfg.runtimeDir || "").trim().replace(/[\\/]+$/, "");
    const cleanMount = (cfg.mountDir || "").trim().replace(/[\\/]+$/, "");
    const defaultMount = cleanRuntime ? `${cleanRuntime}\\Mount` : "";
    const isCustomMount = cleanMount && defaultMount && cleanMount.toLowerCase() !== defaultMount.toLowerCase();
    setMaskedInput("wiz3-mountDir", isCustomMount ? cfg.mountDir : "", maskPath, pathHint);
    const labelEl = document.getElementById("wiz3-volumeLabel");
    if (labelEl) labelEl.value = cfg.volumeLabel || "Overwatch-ReFS";
    const capEl = document.getElementById("wiz3-capacityGiB");
    if (capEl) capEl.value = cfg.capacityGiB || 200;
  }
  if (wizardStep === 2 && syncInputs && cfg) {
    const pathHint = "主播模式已隐藏路径中的用户名，关闭主播模式或点「浏览」可修改";
    const pre = (ws && ws.preflight) || {};
    const curLauncher = cfg.launcher || (ws && ws.detectedLauncher) || "";
    const hasCN = !!(cfg.cnSource || (ws && ws.detectedCNSource));
    const hasGlobal = !!(cfg.globalSource || (ws && ws.detectedGlobalSource));
    const curGameDir = cfg.cnSource || cfg.globalSource || (ws && (ws.detectedCNSource || ws.detectedGlobalSource)) || "";

    setMaskedInput("wiz2-launcher", curLauncher, maskPath, pathHint);
    setMaskedInput("wiz2-gameDir", curGameDir, maskPath, pathHint);
    if (!wiz2DetectedBranch) {
      if (hasCN) wiz2DetectedBranch = "cn";
      else if (hasGlobal) wiz2DetectedBranch = "global";
    }

    const hintEl = document.getElementById("wiz2-status-hint");
    const launcherOk = !!(pre.launcherExists || (ws && ws.detectedLauncher) || cfg.launcher);
    const gameOk = !!curGameDir;

    if (hintEl) {
      if (launcherOk && gameOk) {
        hintEl.textContent = "请确认以下路径无误。";
      } else if (launcherOk || gameOk) {
        const missing = !launcherOk ? "战网启动器" : "游戏目录";
        hintEl.textContent = `未找到${missing}，请点击「浏览」手动选择。`;
      } else {
        hintEl.textContent = "未找到战网启动器和游戏目录，请点击「浏览」手动选择。";
      }
    }
  }
}

function updateUninstallBtnState() {
  const s = document.getElementById("uninst-shortcuts").checked;
  const am = document.getElementById("uninst-automount").checked;
  const d = document.getElementById("uninst-dismount").checked;
  const del = document.getElementById("uninst-delete-vhdx").checked;
  const sn = document.getElementById("uninst-snapshots").checked;
  const cf = document.getElementById("uninst-config").checked;
  const guard = document.getElementById("uninst-danger-guard");
  const confirmDanger = document.getElementById("uninst-confirm-danger").checked;

  guard.classList.toggle("hidden", !del);
  const anyChecked = s || am || d || del || sn || cf;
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
  const vhdxFiles = p.vhdxFiles || (p.vhdxExists ? [p.vhdxPath] : []);
  const modeLabel = storageModeLabel(p.storageMode);
  const vhdxSummary = p.vhdxExists
    ? `${vhdxFiles.length} 个文件，共 ${fmtGiB(p.vhdxSizeBytes)}`
    : "不存在";

  const maskedMountDir = maskPath(p.mountDir);
  const maskedConfigDir = maskPath(p.configDir);
  const items = [
    ["存储方案", modeLabel, true],
    ["受管桌面快捷方式", scCount > 0 ? `${scCount} 个` : "无", scCount === 0],
    ["开机自动挂载任务", p.autoMountEnabled ? "已开启 (SYSTEM 计划任务)" : "未开启", !p.autoMountEnabled],
    ["受管 VHDX 文件", vhdxSummary, !p.vhdxExists],
    ["文件夹挂载状态", p.mounted ? `已挂载 (${maskedMountDir})` : `未挂载 (${maskedMountDir})`, !p.mounted],
    ["本地 UnifiedAuth 快照", p.snapshotCount > 0 ? `${p.snapshotCount} 份` : "无", p.snapshotCount === 0],
    ["本地配置目录", p.configDirExists ? maskedConfigDir : "不存在", !p.configDirExists],
    ["运行中相关进程", procs.length > 0 ? procs.join(", ") : "空闲（已退出）", procs.length === 0],
  ];
  document.getElementById("uninst-preview-grid").innerHTML = items.map(([k, v, ok]) => `
    <div class="kv-item"><span class="kv-k">${escapeHtml(k)}</span><span class="kv-v ${ok ? "kv-ok" : "kv-bad"}">${escapeHtml(v)}</span></div>
  `).join("");

  document.getElementById("btn-uninst-close-bnet").classList.toggle("hidden", procs.length === 0);
  document.getElementById("uninst-shortcuts-label").textContent =
    `删除本工具创建的桌面快捷方式（当前检测到 ${scCount} 个）`;
  document.getElementById("uninst-automount-label").textContent =
    `移除开机自动挂载计划任务（当前：${p.autoMountEnabled ? "已开启，需要 UAC" : "未开启"}）`;
  document.getElementById("uninst-dismount-label").textContent =
    `安全卸载 VHDX 文件夹 ${maskedMountDir}（需要 UAC，当前：${p.mounted ? "已挂载" : "未挂载"}）`;
  const fileNames = vhdxFiles.map(f => f.split("\\").pop()).join(" + ");
  document.getElementById("uninst-delete-vhdx-label").textContent =
    `永久删除受管 VHDX 文件（${p.vhdxExists ? `${fmtGiB(p.vhdxSizeBytes)}：${fileNames}` : "不存在"}）`;
  document.getElementById("uninst-snapshots-label").textContent =
    `删除本地 UnifiedAuth（DPAPI）登录态快照（当前 ${p.snapshotCount} 份）`;
  document.getElementById("uninst-config-label").textContent =
    `删除本地配置、账号本与日志（${maskedConfigDir}）`;
  const dangerText = document.getElementById("uninst-danger-text");
  if (dangerText) {
    dangerText.textContent = p.storageMode === "diff"
      ? "我已知晓：删除全部差分 VHDX 文件（Overwatch-Base / CN / Global.vhdx）将永久移除其中的双服游戏副本且无法撤销（若需继续游玩，请在战网中重新定位原游戏目录）。"
      : "我已知晓：删除受管 VHDX 文件将永久移除其中的双服游戏副本且无法撤销（若需继续游玩，请在战网中重新定位原游戏目录）。";
  }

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
  bar.className = "banner toast-bar " + (level === "ok" ? "toast-ok" : level === "err" ? "toast-err" : "toast-info");
  txt.textContent = maskSensitiveText(text);
  if (toastTimer) clearTimeout(toastTimer);
  if (level !== "err") {
    toastTimer = setTimeout(() => { bar.classList.add("hidden"); }, 6000);
  }
}

function appendLog(level, text, timeStr) {
  const ts = timeStr || new Date().toTimeString().slice(0, 8);
  logEntries.push({ time: ts, level, text: String(text || "") });
  if (logEntries.length > 500) logEntries.shift();

  const box = document.getElementById("log-box");
  if (box) {
    const line = document.createElement("div");
    line.className = "log-line";
    const tSpan = document.createElement("span");
    tSpan.className = "log-time";
    tSpan.textContent = `[${ts}]`;
    const mSpan = document.createElement("span");
    mSpan.className = level === "ok" ? "log-ok" : level === "err" ? "log-err" : "log-info";
    mSpan.textContent = maskSensitiveText(text);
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
    "btn-switch-cn", "btn-switch-global", "btn-save-cur-snap-settings",
    "btn-mount-quick", "btn-mount-inline", "btn-close-bnet", "btn-create-vhdx",
    "btn-test-clone", "btn-migrate"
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
    streamerMode = !!(currentCfg && currentCfg.streamerMode);
    currentStatus = await App().GetStatus();
    renderStatus(currentStatus, currentCfg);
    fillSettingsForm(currentCfg);
  } catch (e) {
    appendLog("err", "刷新状态失败：" + e);
  }
}

function renderStatus(st, cfg) {
  const mountDir = (st.volume && st.volume.mountPath) || effectiveMountDir(cfg);
  const isDiff = st.storageMode === "diff";
  const modeTag = isDiff ? "差分 VHDX" : "ReFS";

  // Topbar active mode pill
  const pill = document.getElementById("pill-active");
  if (pill) {
    if (st.activeMode === "CN") {
      pill.textContent = "国服活动";
      pill.className = "pill pill-cn";
    } else if (st.activeMode === "Global") {
      pill.textContent = "国际服活动";
      pill.className = "pill pill-global";
    } else {
      pill.textContent = st.volume.ready ? "未知分支" : "未挂载";
      pill.className = "pill pill-muted";
    }
    pill.title = `${modeTag} · ${maskPath(mountDir)}`;
  }

  // Hero active highlight
  const btnCN = document.getElementById("btn-switch-cn");
  const btnGlobal = document.getElementById("btn-switch-global");
  if (btnCN) btnCN.classList.toggle("is-active", st.activeMode === "CN");
  if (btnGlobal) btnGlobal.classList.toggle("is-active", st.activeMode === "Global");

  const procs = st.runningProcesses || [];
  const procNames = [...new Set(procs.map(p => p.name))];
  const gameActive = procNames.includes("Overwatch.exe") || procNames.includes("NeacLoader.exe");
  const killBtn = document.getElementById("btn-force-kill-game");
  if (killBtn) {
    killBtn.classList.toggle("is-alert", gameActive);
  }

  const mountInlineBtn = document.getElementById("btn-mount-inline");
  if (mountInlineBtn) {
    mountInlineBtn.classList.toggle("hidden", !(st.vhdxExists && !st.volume.ready));
    mountInlineBtn.title = maskPath(st.volume.ready ? st.volume.mountPath : mountDir);
  }

  // Hero descriptions
  document.getElementById("hero-cn-desc").textContent =
    cfg.cnAccount ? maskAccount(cfg.cnAccount) : "未设默认";
  const globalRegText = regionLabel(cfg.globalRegion) || "国际服";
  document.getElementById("hero-global-desc").textContent =
    `${globalRegText} · ${cfg.globalAccount ? maskAccount(cfg.globalAccount) : "未设默认"}`;

  renderAccountsTable(st.accounts || []);
  renderWiz5AccountsList(st.accounts || []);
  document.getElementById("snap-root-label").textContent = maskPath(st.snapshotRoot);
  renderSnapshotsTable(st.snapshots || []);

  // Season dedup status
  const sd = st.seasonDedup;
  const sBanner = document.getElementById("season-banner");
  const sDesc = document.getElementById("dedup-status-desc");
  const btnDedupDeploy = document.getElementById("btn-dedup-deploy");
  if (btnDedupDeploy) btnDedupDeploy.disabled = isDiff;
  if (sd && sd.ready) {
    const lastInfo = sd.lastDedupSeason
      ? `上次去重：${sd.lastDedupSeason} 赛季（${sd.lastDedupTime ? new Date(sd.lastDedupTime).toLocaleString() : ""}，重新共享 ${fmtGiB(sd.lastDedupBytes)}）`
      : "尚未执行过块克隆去重";
    if (sDesc) {
      sDesc.textContent = `国服 ${sd.cnVersion} (前两位 ${sd.cnSeason}) / 国际服 ${sd.globalVersion} (前两位 ${sd.globalSeason}) · ${sd.message} · ${lastInfo}`;
    }
    const diskFreeBytes = st.hostFreeBytes || (st.volume && st.volume.freeBytes) || 0;
    const lowDiskSpace = diskFreeBytes > 0 && diskFreeBytes < 100 * 1024 ** 3;
    if (sd.needsDedup && lowDiskSpace) {
      sBanner.classList.remove("hidden");
      document.getElementById("season-banner-text").textContent =
        `${sd.message}（当前磁盘剩余 ${fmtGiB(diskFreeBytes)}，小于 100 GiB）`;
    } else {
      sBanner.classList.add("hidden");
    }
  } else {
    sBanner.classList.add("hidden");
    if (sDesc && sd && sd.message) sDesc.textContent = sd.message;
  }

  // Elevated main-process advisory banner
  const elevBanner = document.getElementById("elevated-banner");
  if (elevBanner) {
    elevBanner.classList.toggle("hidden", !(st.isElevated && !elevatedBannerDismissed));
  }

  // Auto-mount Scheduled Task card in Settings -> Storage & Tools
  renderAutoMountCard(st.autoMount);

  updateSetupBannerVisibility();
}

function renderAutoMountCard(am) {
  const pill = document.getElementById("automount-status-pill");
  const desc = document.getElementById("automount-status-desc");
  const enableBtn = document.getElementById("btn-automount-enable");
  const enableText = document.getElementById("btn-automount-enable-text");
  const disableBtn = document.getElementById("btn-automount-disable");
  if (!pill || !enableBtn || !disableBtn) return;

  if (am && am.enabled && !am.needsUpdate) {
    pill.textContent = "已开启";
    pill.className = "pill pill-cn";
    if (desc) {
      desc.textContent = "已注册 SYSTEM 开机自动挂载任务（" + (am.taskName || "OverwatchDualAutoMount") + "），重启后自动静默挂载 VHDX 并支持异常断电脏日志自动恢复。";
    }
    enableBtn.classList.add("hidden");
    disableBtn.classList.remove("hidden");
  } else if (am && am.enabled && am.needsUpdate) {
    pill.textContent = "路径需更新";
    pill.className = "pill pill-global";
    if (desc) {
      desc.textContent = "检测到开机自动挂载任务指向的程序或配置路径与当前位置不一致，建议点击下方按钮更新任务路径。";
    }
    if (enableText) enableText.textContent = "更新任务路径";
    enableBtn.classList.remove("hidden");
    disableBtn.classList.remove("hidden");
  } else {
    pill.textContent = "未开启";
    pill.className = "pill pill-muted";
    if (desc) {
      desc.textContent = "开机时由 Windows 计划任务以 SYSTEM 权限静默挂载 VHDX 文件夹（含异常断电脏日志自动恢复），日常使用免重复弹管理员授权。";
    }
    if (enableText) enableText.textContent = "开启开机自动挂载";
    enableBtn.classList.remove("hidden");
    disableBtn.classList.add("hidden");
  }
}

function renderAccountsTable(accounts) {
  const box = document.getElementById("accounts-table");
  box.innerHTML = "";
  const filtered = selectedRegionFilter === "ALL"
    ? accounts
    : accounts.filter(a => a.region === selectedRegionFilter);

  if (filtered.length === 0) {
    box.innerHTML = `<div class="empty-hint">该筛选条件下暂无账号。点击右上角「+ 添加账号」，选择区服并启动战网登录即可自动收录。</div>`;
    return;
  }

  for (const a of filtered) {
    const item = document.createElement("div");
    item.className = "account-row";
    const isCN = a.region === "CN";
    const onlineDot = a.isCurrent ? `<span class="online-dot" title="当前活动账号"></span>` : "";
    const curTag = a.isCurrent ? `<span class="account-tag is-cur">当前</span>` : "";
    const defTag = a.isDefaultForRegion ? `<span class="account-tag is-def">${a.gameVersion === "CN" ? "国服默认" : "国际默认"}</span>` : "";
    const noteText = a.note ? ` · ${escapeHtml(a.note)}` : "";

    const displayAcc = maskAccount(a.account);
    const regLabel = regionLabel(a.region);
    item.innerHTML = `
      <div class="account-identity">
        <div class="region-badge ${isCN ? "is-cn" : "is-global"}">${escapeHtml(regLabel)}${onlineDot}</div>
        <div class="account-info">
          <div class="account-name-row">
            <span class="account-name" title="${escapeHtml(displayAcc)}">${escapeHtml(displayAcc)}</span>
            ${curTag}${defTag}
          </div>
          <div class="account-sub">${escapeHtml(regLabel)}${noteText}</div>
          <div class="account-links">
            <button type="button" class="btn-link-action" data-busy-lock data-act-snap title="保存或更新此账号的登录信息快照">更新登录信息</button>
            <button type="button" class="btn-link-action" data-act-note title="编辑此账号的备注">备注</button>
            <button type="button" class="btn-link-action" data-act-shortcut title="在桌面创建此账号的一键快捷方式">创建桌面快捷方式</button>
            <button type="button" class="btn-link-action is-danger" data-act-remove title="从账号本删除此账号">删除此账号</button>
          </div>
        </div>
      </div>
      <button type="button" class="btn btn-primary btn-sm account-switch-btn" data-busy-lock data-act-switch>启动</button>
    `;

    item.querySelector("[data-act-switch]").addEventListener("click", () => {
      const noLaunch = document.getElementById("chk-nolaunch").checked;
      runOp(() => App().SwitchAccount(a.account, a.region, noLaunch));
    });
    item.querySelector("[data-act-snap]").addEventListener("click", () => {
      runOp(() => App().SaveAccountSnapshot(a.account, a.region, true));
    });
    item.querySelector("[data-act-note]").addEventListener("click", () => {
      openNoteModal(a.account, a.region, regLabel, a.note || "");
    });
    item.querySelector("[data-act-shortcut]").addEventListener("click", async () => {
      const res = await App().CreateAccountShortcut(a.account, a.region, a.note || "");
      if (!res.success) appendLog("err", res.message);
    });
    item.querySelector("[data-act-remove]").addEventListener("click", async () => {
      const ok = a.hasSnapshot
        ? confirm(`删除此账号 ${maskAccount(a.account)} [${regLabel}]？\n按「确定」同时删除该区服登录信息快照；按「取消」放弃。`)
        : confirm(`确定删除此账号 ${maskAccount(a.account)} [${regLabel}]？`);
      if (!ok) return;
      await App().RemoveAccount(a.account, a.region, a.hasSnapshot);
      await refreshAll();
    });

    box.appendChild(item);
  }
}

function openNoteModal(account, region, regLabel, currentNote) {
  editingNoteTarget = { account, region, regLabel };
  document.getElementById("note-modal-target").textContent = `${maskAccount(account)} [${regLabel}]`;
  const input = document.getElementById("note-modal-input");
  input.value = currentNote || "";
  document.getElementById("note-modal").classList.remove("hidden");
  setTimeout(() => { input.focus(); input.select(); }, 0);
}

function hideNoteModal() {
  editingNoteTarget = null;
  document.getElementById("note-modal").classList.add("hidden");
}

async function saveNoteModal() {
  if (!editingNoteTarget) return;
  const { account, region } = editingNoteTarget;
  const note = document.getElementById("note-modal-input").value.trim();
  const saveBtn = document.getElementById("btn-note-modal-save");
  saveBtn.disabled = true;
  try {
    const res = await App().UpdateAccountNote(account, region, note);
    if (!res.success) {
      appendLog("err", res.message);
    } else {
      hideNoteModal();
      await refreshAll();
    }
  } catch (e) {
    appendLog("err", "保存备注失败：" + e);
  } finally {
    saveBtn.disabled = false;
  }
}

function renderSnapshotsTable(snapshots) {
  const table = document.getElementById("snapshot-table");
  table.innerHTML = "";
  if (!snapshots || snapshots.length === 0) {
    table.innerHTML = `<div class="empty-hint">暂无本地快照。登录某账号（勾选“记住密码”）后点击上方「保存当前快照」。</div>`;
    return;
  }
  for (const s of snapshots) {
    const item = document.createElement("div");
    item.className = "snap-row";
    const localTime = s.updatedUtc ? new Date(s.updatedUtc).toLocaleString() : "--";
    const displayAcc = maskAccount(s.account);
    const regLabel = regionLabel(s.region);
    item.innerHTML = `
      <div class="snap-card-head">
        <div class="snap-card-title">
          <span title="${escapeHtml(displayAcc)}">${escapeHtml(displayAcc)}</span>
          <span class="pill ${s.region === "CN" ? "pill-cn" : "pill-global"}">${escapeHtml(regLabel)}</span>
        </div>
      </div>
      <div class="snap-card-sub">凭证: ${s.unifiedAuthValueCount} 个 (${escapeHtml((s.uniqueIds || []).join(", ") || "无")}) · ${escapeHtml(localTime)}</div>
      <div class="snap-card-actions">
        <button type="button" class="btn btn-secondary btn-xs" data-busy-lock data-restore-merge>合并恢复</button>
        <button type="button" class="btn btn-warn btn-xs" data-busy-lock data-restore-replace>覆盖恢复</button>
        <button type="button" class="btn btn-danger btn-xs" data-remove-snap>删除</button>
      </div>
    `;
    item.querySelector("[data-restore-merge]").addEventListener("click", () => runOp(() => App().RestoreSnapshot(s.account, s.region, false)));
    item.querySelector("[data-restore-replace]").addEventListener("click", () => {
      if (confirm(`确定使用覆盖模式恢复 ${maskAccount(s.account)} [${regLabel}] 吗？这会先清空当前 UnifiedAuth 中的其他条目。`)) {
        runOp(() => App().RestoreSnapshot(s.account, s.region, true));
      }
    });
    item.querySelector("[data-remove-snap]").addEventListener("click", async () => {
      if (confirm(`确定删除 ${maskAccount(s.account)} [${regLabel}] 的本地快照？`)) {
        await App().RemoveSnapshot(s.account, s.region);
        await refreshAll();
      }
    });
    table.appendChild(item);
  }
}

function fillSettingsForm(cfg) {
  const pathHint = "主播模式已隐藏路径中的用户名，关闭主播模式或点「浏览」可修改";
  const accHint = "主播模式已打码保护，关闭主播模式后可编辑";
  document.getElementById("cfg-storageMode").value = cfg.storageMode || "auto";
  setMaskedInput("cfg-runtimeDir", cfg.runtimeDir || "", maskPath, pathHint);
  setMaskedInput("cfg-mountDir", effectiveMountDir(cfg), maskPath, pathHint);
  setMaskedInput("cfg-launcher", cfg.launcher || "", maskPath, pathHint);
  document.getElementById("cfg-volumeLabel").value = cfg.volumeLabel || "Overwatch-ReFS";
  document.getElementById("cfg-capacityGiB").value = cfg.capacityGiB || 200;
  document.getElementById("cfg-cnBranch").value = cfg.cnBranch || "cn";
  document.getElementById("cfg-cnRegion").value = cfg.cnRegion || "CN";
  document.getElementById("cfg-globalBranch").value = cfg.globalBranch || "kr";
  document.getElementById("cfg-globalRegion").value = cfg.globalRegion || "TW";
  setMaskedInput("cfg-cnSource", cfg.cnSource || "", maskPath, pathHint);
  setMaskedInput("cfg-globalSource", cfg.globalSource || "", maskPath, pathHint);
  document.getElementById("cfg-enableAccountSwitch").checked = !!cfg.enableAccountSwitch;
  document.getElementById("cfg-enableAuthSnapshot").checked = !!cfg.enableAuthSnapshot;
  document.getElementById("cfg-autoCloseBattleNet").checked = !!cfg.autoCloseBattleNet;
  document.getElementById("cfg-autoDedupOnSeasonUpdate").checked = !!cfg.autoDedupOnSeasonUpdate;
  document.getElementById("cfg-streamerMode").checked = !!cfg.streamerMode;
  document.getElementById("cfg-debugMode").checked = !!cfg.debugMode;
  const chkAutoUpdate = document.getElementById("cfg-autoCheckUpdate");
  if (chkAutoUpdate) chkAutoUpdate.checked = cfg.autoCheckUpdate !== false;
  const inpMirror = document.getElementById("cfg-updateMirror");
  if (inpMirror) inpMirror.value = cfg.updateMirror || "";
  setMaskedInput("cfg-cnAccount", cfg.cnAccount || "", maskAccount, accHint);
  setMaskedInput("cfg-globalAccount", cfg.globalAccount || "", maskAccount, accHint);
  document.getElementById("cfg-cnLanguage").value = cfg.cnLanguage || "";
  document.getElementById("cfg-globalLanguage").value = cfg.globalLanguage || "";
  setMaskedInput("cfg-battleNetConfigPath", cfg.battleNetConfigPath || "", maskPath, pathHint);
  setMaskedInput("cfg-snapshotRoot", cfg.snapshotRoot || "", maskPath, pathHint);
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
  // Topbar gear settings toggle & back button
  document.getElementById("btn-open-settings").addEventListener("click", () => {
    if (currentView === "settings") {
      switchTab("switch");
    } else {
      switchTab("settings");
    }
  });
  document.getElementById("btn-nav-back").addEventListener("click", () => {
    if (currentView === "wizard") {
      switchTab(lastNonWizardTab || "switch");
    } else {
      switchTab("switch");
    }
  });

  // Settings sub-tabs
  document.querySelectorAll(".settings-tab").forEach(btn => {
    btn.addEventListener("click", () => switchSettingsTab(btn.dataset.settingsTab));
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
  const btnDismissElev = document.getElementById("btn-dismiss-elevated-banner");
  if (btnDismissElev) {
    btnDismissElev.addEventListener("click", () => {
      elevatedBannerDismissed = true;
      document.getElementById("elevated-banner").classList.add("hidden");
    });
  }
  const btnAutoMountEnable = document.getElementById("btn-automount-enable");
  if (btnAutoMountEnable) {
    btnAutoMountEnable.addEventListener("click", () => runOp(() => App().EnableAutoMountTask()));
  }
  const btnAutoMountDisable = document.getElementById("btn-automount-disable");
  if (btnAutoMountDisable) {
    btnAutoMountDisable.addEventListener("click", () => runOp(() => App().DisableAutoMountTask()));
  }
  document.getElementById("btn-settings-install-wizard").addEventListener("click", () => openWizard("install"));
  document.getElementById("btn-settings-uninstall-wizard").addEventListener("click", () => openWizard("uninstall"));

  const btnWelcomeCancel = document.getElementById("btn-wiz-welcome-cancel");
  if (btnWelcomeCancel) {
    btnWelcomeCancel.addEventListener("click", () => App().Quit());
  }
  const btnWelcomeStart = document.getElementById("btn-wiz-welcome-start");
  if (btnWelcomeStart) {
    btnWelcomeStart.addEventListener("click", async () => {
      wizardStep = 2;
      await refreshInstallWizard();
    });
  }

  // New Wizard Page 2: Locate game files (auto-detected on entry)
  const btnWiz2Prev = document.getElementById("btn-wiz2-prev");
  if (btnWiz2Prev) {
    btnWiz2Prev.addEventListener("click", () => setWizardStep(1));
  }

  const btnWiz2Next = document.getElementById("btn-wiz2-next");
  if (btnWiz2Next) {
    btnWiz2Next.addEventListener("click", async () => {
      const launcher = getMaskedInputValue("wiz2-launcher").trim();
      const gameDir = getMaskedInputValue("wiz2-gameDir").trim();
      if (!launcher) {
        showToast("info", "请先选择战网启动器路径");
        return;
      }
      if (!gameDir) {
        showToast("info", "请先选择《守望先锋》游戏目录");
        return;
      }
      if (!currentCfg) currentCfg = await App().GetConfig();
      const cnBranch = currentCfg.cnBranch || "cn";
      const glBranch = currentCfg.globalBranch || "kr";
      let targetBranch = wiz2DetectedBranch;
      if (typeof App().DetectGameBranch === "function") {
        const info = await App().DetectGameBranch(gameDir);
        if (!info || !info.exists || info.error) {
          showToast("err", `无效的游戏目录：${(info && info.error) || "未找到 .build.info"}`);
          return;
        }
        if (info.branch === glBranch) {
          targetBranch = "global";
        } else if (info.branch === cnBranch) {
          targetBranch = "cn";
        } else {
          showToast("err", `未识别的游戏分支（${info.branch || "未知"}），请确认选择的是战网版《守望先锋》目录`);
          return;
        }
      }
      wiz2DetectedBranch = targetBranch;
      const next = Object.assign({}, currentCfg, { launcher });
      if (targetBranch === "global") {
        next.globalSource = gameDir;
        next.cnSource = "";
      } else {
        next.cnSource = gameDir;
        next.globalSource = "";
      }
      const res = await App().SaveConfig(next);
      if (!res.success) {
        appendLog("err", res.message);
        showToast("err", "保存失败：" + res.message);
        return;
      }
      await refreshAll();
      wizardStep = 3;
      renderInstallWizard(wizardState, currentCfg, true);
      await loadWiz3Disks(currentCfg);
    });
  }

  // New Wizard Page 3: Choose install disk & advanced VHDX settings
  const btnWiz3Prev = document.getElementById("btn-wiz3-prev");
  if (btnWiz3Prev) {
    btnWiz3Prev.addEventListener("click", () => setWizardStep(2));
  }
  const btnWiz3Next = document.getElementById("btn-wiz3-next");
  if (btnWiz3Next) {
    btnWiz3Next.addEventListener("click", async () => {
      const runtimeDir = getMaskedInputValue("wiz3-runtimeDir").trim();
      if (!runtimeDir) {
        showToast("info", "请选择或填写安装位置");
        return;
      }
      if (!currentCfg) currentCfg = await App().GetConfig();
      const next = Object.assign({}, currentCfg, {
        runtimeDir,
        storageMode: (document.getElementById("wiz3-storageMode").value || "auto"),
        mountDir: getMaskedInputValue("wiz3-mountDir").trim(),
        volumeLabel: (document.getElementById("wiz3-volumeLabel").value || "").trim() || "Overwatch-ReFS",
        capacityGiB: parseInt(document.getElementById("wiz3-capacityGiB").value, 10) || 200,
      });
      const res = await App().SaveConfig(next);
      if (!res.success) {
        appendLog("err", res.message);
        showToast("err", "保存失败：" + res.message);
        return;
      }
      await refreshAll();
      wizardStep = 4;
      renderInstallWizard(wizardState, currentCfg, false);
      runWiz4Migration();
    });
  }

  // New Wizard Page 4: Migration progress
  const btnWiz4Prev = document.getElementById("btn-wiz4-prev");
  if (btnWiz4Prev) {
    btnWiz4Prev.addEventListener("click", () => {
      if (!wiz4Running) setWizardStep(3);
    });
  }
  const btnWiz4Retry = document.getElementById("btn-wiz4-retry");
  if (btnWiz4Retry) {
    btnWiz4Retry.addEventListener("click", () => runWiz4Migration());
  }
  const btnWiz4Next = document.getElementById("btn-wiz4-next");
  if (btnWiz4Next) {
    btnWiz4Next.addEventListener("click", () => {
      wizardStep = 5;
      renderInstallWizard(wizardState, currentCfg, false);
    });
  }

  // New Wizard Page 5: Bind game dir & multi-account login
  const btnWiz5CopyDir = document.getElementById("btn-wiz5-copy-dir");
  if (btnWiz5CopyDir) {
    btnWiz5CopyDir.addEventListener("click", async () => {
      const codeEl = document.getElementById("wiz5-active-dir-code");
      const txt = (codeEl && (codeEl.dataset.rawValue || codeEl.textContent)) || "";
      if (!txt) return;
      try {
        await navigator.clipboard.writeText(txt);
        showToast("ok", "已复制游戏目录路径：" + maskPath(txt));
      } catch {}
    });
  }
  const btnWiz5LaunchBnet = document.getElementById("btn-wiz5-launch-bnet");
  if (btnWiz5LaunchBnet) {
    btnWiz5LaunchBnet.addEventListener("click", async () => {
      const res = await App().LaunchBattleNet();
      if (!res.success) {
        appendLog("err", res.message);
        showToast("err", res.message);
      }
    });
  }
  const btnWiz5RecheckBind = document.getElementById("btn-wiz5-recheck-bind");
  if (btnWiz5RecheckBind) {
    btnWiz5RecheckBind.addEventListener("click", async () => {
      wizardState = await App().GetInstallWizardState();
      renderWiz5Summary(wizardState, currentCfg);
      if (wizardState && wizardState.preflight && wizardState.preflight.productDBOk) {
        showToast("ok", "已检测到战网绑定到新游戏目录！");
      } else {
        showToast("info", "暂未检测到绑定，请在战网中点击「进入游戏」旁的齿轮图标重新定位游戏目录。");
      }
    });
  }

  document.querySelectorAll("#wiz5-region-filters .filter-tab").forEach(tab => {
    tab.addEventListener("click", () => {
      wiz5RegionFilter = tab.dataset.region || "ALL";
      document.querySelectorAll("#wiz5-region-filters .filter-tab").forEach(t => {
        t.classList.toggle("active", t === tab);
      });
      renderWiz5AccountsList((currentStatus && currentStatus.accounts) || []);
    });
  });

  const btnWiz5AddAccount = document.getElementById("btn-wiz5-add-account");
  if (btnWiz5AddAccount) {
    btnWiz5AddAccount.addEventListener("click", () => {
      if (window.__openAddAccountModal) {
        window.__openAddAccountModal(wiz5RegionFilter);
      }
    });
  }
  const btnWiz5Prev = document.getElementById("btn-wiz5-prev");
  if (btnWiz5Prev) {
    btnWiz5Prev.addEventListener("click", () => setWizardStep(4));
  }
  const finishWizard = async () => {
    const createShortcuts = !!document.getElementById("wiz5-create-shortcuts")?.checked;
    if (createShortcuts && typeof App().CreateDesktopShortcuts === "function") {
      try {
        await App().CreateDesktopShortcuts();
      } catch (e) {
        appendLog("err", "创建桌面快捷方式失败：" + e);
      }
    }
    const wantAutoMount = !!document.getElementById("wiz5-enable-automount")?.checked;
    const am = currentStatus && currentStatus.autoMount;
    const needAutoMountApply = wantAutoMount && (!am || !am.enabled || am.needsUpdate);
    if (needAutoMountApply && typeof App().EnableAutoMountTask === "function") {
      try {
        const amRes = await runOp(() => App().EnableAutoMountTask());
        if (amRes && !amRes.success) {
          if (String(amRes.message || "").includes("已取消管理员权限授权")) {
            showToast("info", "已跳过开机自动挂载，可随时在「设置 → 存储与工具」中开启。");
          }
        }
      } catch (e) {
        appendLog("err", "配置开机自动挂载失败：" + e);
      }
    }
    await refreshAll();
    switchTab("switch");
    // 仅在 ReFS 双服已就绪、无待初始化占位、且确实需要去重时，才在后台静默去重
    const isDiff = (currentStatus && currentStatus.storageMode === "diff") || (wizardState && wizardState.storageMode === "diff");
    const hasPending = !!(wizardState && (wizardState.pendingCN || wizardState.pendingGlobal));
    const needsDedup = !!(currentStatus && currentStatus.seasonDedup && currentStatus.seasonDedup.needsDedup);
    const dedupFn = App().DeduplicateSeasonFilesAuto || App().DeduplicateSeasonFiles;
    if (!isDiff && !hasPending && needsDedup && typeof dedupFn === "function") {
      Promise.resolve(dedupFn.call(App())).then(() => refreshAll()).catch((e) => {
        appendLog("info", "后台自动去重已跳过：" + e);
      });
    }
  };
  const btnWiz5Skip = document.getElementById("btn-wiz5-skip");
  if (btnWiz5Skip) btnWiz5Skip.addEventListener("click", finishWizard);
  const btnWiz5Done = document.getElementById("btn-wiz5-done");
  if (btnWiz5Done) btnWiz5Done.addEventListener("click", finishWizard);

  // Uninstall Wizard events
  document.getElementById("btn-uninst-refresh").addEventListener("click", refreshUninstallPreview);
  document.getElementById("btn-uninst-close-bnet").addEventListener("click", async () => {
    await runOp(() => App().CloseBattleNet());
    await refreshUninstallPreview();
  });

  const applyUninstPreset = (s, am, d, del, sn, cf) => {
    document.getElementById("uninst-shortcuts").checked = s;
    document.getElementById("uninst-automount").checked = am;
    document.getElementById("uninst-dismount").checked = d;
    document.getElementById("uninst-delete-vhdx").checked = del;
    document.getElementById("uninst-snapshots").checked = sn;
    document.getElementById("uninst-config").checked = cf;
    document.getElementById("uninst-confirm-danger").checked = false;
    updateUninstallBtnState();
  };
  document.getElementById("btn-preset-light").addEventListener("click", () => applyUninstPreset(true, false, false, false, false, true));
  document.getElementById("btn-preset-dismount").addEventListener("click", () => applyUninstPreset(true, true, true, false, false, false));
  document.getElementById("btn-preset-full").addEventListener("click", () => applyUninstPreset(true, true, true, true, true, true));

  document.getElementById("uninst-delete-vhdx").addEventListener("change", (e) => {
    if (e.target.checked) {
      document.getElementById("uninst-dismount").checked = true;
      if (uninstallPreview && uninstallPreview.autoMountEnabled) {
        document.getElementById("uninst-automount").checked = true;
      }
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
  ["uninst-shortcuts", "uninst-automount", "uninst-snapshots", "uninst-config", "uninst-confirm-danger"].forEach(id => {
    document.getElementById(id).addEventListener("change", updateUninstallBtnState);
  });

  document.getElementById("btn-run-uninstall").addEventListener("click", async () => {
    const opts = {
      removeShortcuts: document.getElementById("uninst-shortcuts").checked,
      removeAutoMount: document.getElementById("uninst-automount").checked,
      dismountVHDX: document.getElementById("uninst-dismount").checked,
      deleteVHDX: document.getElementById("uninst-delete-vhdx").checked,
      removeSnapshots: document.getElementById("uninst-snapshots").checked,
      removeConfig: document.getElementById("uninst-config").checked,
    };
    const isDiffUninst = uninstallPreview && uninstallPreview.storageMode === "diff";
    const summary = [];
    if (opts.removeShortcuts) summary.push("• 删除桌面快捷方式");
    if (opts.removeAutoMount) summary.push("• 移除开机自动挂载计划任务");
    if (opts.dismountVHDX) summary.push(`• 安全卸载 ${isDiffUninst ? "差分" : "ReFS"} VHDX 文件夹`);
    if (opts.deleteVHDX) summary.push(`• 永久删除受管 VHDX 文件（不可撤销！）`);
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
      html += `<div style="margin-top:8px;">如需彻底移除本程序，关闭窗口后手动删除可执行文件即可：<br/><code>${escapeHtml(maskPath(uninstallPreview.executablePath))}</code></div>`;
    }
    body.innerHTML = html;
    document.getElementById("uninst-confirm-danger").checked = false;
    await refreshUninstallPreview();
  });

  // Streamer mode & Debug toggle in Settings & detached console controls
  document.getElementById("cfg-streamerMode").addEventListener("change", (e) => {
    setStreamerMode(e.target.checked, true);
  });
  document.getElementById("cfg-debugMode").addEventListener("change", (e) => {
    setDebugMode(e.target.checked, true);
  });
  document.getElementById("btn-close-debug").addEventListener("click", () => setDebugMode(false, true));
  document.getElementById("btn-open-debug-from-toast").addEventListener("click", () => setDebugMode(true, true));
  document.getElementById("btn-dedup-deploy").addEventListener("click", () => runOp(() => App().DeduplicateSeasonFiles()));
  document.getElementById("btn-dedup-banner").addEventListener("click", () => runOp(() => App().DeduplicateSeasonFiles()));
  document.getElementById("btn-clear-log").addEventListener("click", () => {
    document.getElementById("log-box").innerHTML = "";
    logEntries.length = 0;
  });
  document.getElementById("btn-copy-log").addEventListener("click", async () => {
    try {
      const lines = logEntries.map(e => `[${e.time}] [${e.level}] ${maskSensitiveText(e.text)}`);
      await navigator.clipboard.writeText(lines.join("\n"));
      showToast("ok", "已复制 Debug 日志到剪贴板");
    } catch {}
  });
  makeDebugDraggable();

  // Region filters
  document.querySelectorAll("#region-filters .filter-tab").forEach(pill => {
    pill.addEventListener("click", () => {
      document.querySelectorAll("#region-filters .filter-tab").forEach(p => p.classList.remove("active"));
      pill.classList.add("active");
      selectedRegionFilter = pill.dataset.region;
      if (currentStatus) renderAccountsTable(currentStatus.accounts || []);
    });
  });

  document.getElementById("btn-refresh").addEventListener("click", refreshAll);
  document.getElementById("btn-save-cur-snap-settings").addEventListener("click", () => runOp(() => App().SaveCurrentSnapshot()));
  document.getElementById("btn-mount-inline").addEventListener("click", () => runOp(() => App().MountVHDX()));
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

  // Note modal events
  document.getElementById("btn-note-modal-cancel").addEventListener("click", hideNoteModal);
  document.getElementById("btn-note-modal-save").addEventListener("click", saveNoteModal);
  document.getElementById("note-modal-input").addEventListener("keydown", (e) => {
    if (e.key === "Enter") {
      e.preventDefault();
      saveNoteModal();
    } else if (e.key === "Escape") {
      hideNoteModal();
    }
  });

  // Add account modal (select region buttons + optional note -> launch Battle.net)
  let selectedAddRegion = "CN";
  let pendingAddNote = "";
  let waitingForLogin = false;

  const addModal = document.getElementById("add-account-modal");
  const addNoteInput = document.getElementById("add-note-input");
  const addWaitStatus = document.getElementById("add-wait-status");
  const addCancelBtn = document.getElementById("btn-add-modal-cancel");
  const waitLoginBtn = document.getElementById("btn-wait-login");
  const cancelWaitBtn = document.getElementById("btn-cancel-wait");
  const addRegionBtns = Array.from(document.querySelectorAll("#add-region-group .region-btn"));

  const setAddRegion = (reg) => {
    selectedAddRegion = reg;
    for (const btn of addRegionBtns) {
      const active = btn.dataset.region === reg;
      btn.classList.toggle("active", active);
      btn.setAttribute("aria-checked", active ? "true" : "false");
    }
  };

  const setAddWaitingUI = (waiting) => {
    waitingForLogin = waiting;
    waitLoginBtn.classList.toggle("hidden", waiting);
    addCancelBtn.classList.toggle("hidden", waiting);
    cancelWaitBtn.classList.toggle("hidden", !waiting);
    addWaitStatus.classList.toggle("hidden", !waiting);
    addNoteInput.disabled = waiting;
    for (const btn of addRegionBtns) btn.disabled = waiting;
  };

  const openAddAccountModal = (preferredRegion) => {
    if (!waitingForLogin) {
      const reg = (preferredRegion && preferredRegion !== "ALL")
        ? preferredRegion
        : (selectedRegionFilter && selectedRegionFilter !== "ALL" ? selectedRegionFilter : "");
      if (reg) setAddRegion(reg);
      addNoteInput.value = "";
      setAddWaitingUI(false);
    }
    addModal.classList.remove("hidden");
    if (!waitingForLogin) {
      setTimeout(() => addNoteInput.focus(), 0);
    }
  };
  window.__openAddAccountModal = openAddAccountModal;

  const hideAddAccountModal = () => {
    if (waitingForLogin) return;
    addModal.classList.add("hidden");
  };

  window.__onAddLoginWaitDone = async (payload) => {
    const noteToSave = pendingAddNote;
    pendingAddNote = "";
    if (payload && payload.found && noteToSave && payload.account && payload.region) {
      try {
        await App().UpdateAccountNote(payload.account, payload.region, noteToSave);
      } catch (e) {
        appendLog("err", `保存备注失败：${e}`);
      }
    }
    setAddWaitingUI(false);
    if (payload && (payload.found || payload.cancelled)) {
      addModal.classList.add("hidden");
    }
    if (payload && payload.found) {
      await refreshAll();
      if (wizardStep === 5) renderWiz5Summary(wizardState, currentCfg);
    }
  };

  for (const btn of addRegionBtns) {
    btn.addEventListener("click", () => {
      if (!waitingForLogin) setAddRegion(btn.dataset.region);
    });
  }

  document.getElementById("btn-toggle-add").addEventListener("click", () => openAddAccountModal());
  addCancelBtn.addEventListener("click", hideAddAccountModal);
  addModal.addEventListener("click", (e) => {
    if (e.target === addModal) hideAddAccountModal();
  });
  addNoteInput.addEventListener("keydown", (e) => {
    if (e.key === "Enter" && !waitingForLogin) {
      e.preventDefault();
      waitLoginBtn.click();
    } else if (e.key === "Escape") {
      hideAddAccountModal();
    }
  });
  waitLoginBtn.addEventListener("click", async () => {
    pendingAddNote = addNoteInput.value.trim();
    setAddWaitingUI(true);
    setButtonsBusy(true);
    const res = await App().LaunchAndWaitForLogin(selectedAddRegion);
    if (!res.success) {
      pendingAddNote = "";
      appendLog("err", res.message);
      setAddWaitingUI(false);
      setButtonsBusy(false);
    } else {
      addWaitStatus.textContent = res.message || "已启动战网，正在等待新账号登录…";
      showToast("info", res.message);
    }
  });
  cancelWaitBtn.addEventListener("click", async () => {
    await App().CancelWaitForLogin();
  });

  document.getElementById("btn-mount-quick").addEventListener("click", () => runOp(() => App().MountVHDX()));
  document.getElementById("btn-close-bnet").addEventListener("click", () => runOp(() => App().CloseBattleNet()));
  document.getElementById("btn-shortcuts-quick").addEventListener("click", () => runOp(() => App().CreateDesktopShortcuts()));

  document.getElementById("btn-preflight").addEventListener("click", async () => {
    const rep = await App().RunPreflight();
    const box = document.getElementById("preflight-result");
    const mode = rep.effectiveStorageMode || "refs";
    const pref = rep.storageModePref || "auto";
    const devDriveText = rep.devDriveSupported
      ? "支持"
      : (pref === "refs" ? "不支持（强制 ReFS 需 Win11 22H2+）" : "不支持 → 自动切换差分 VHDX（兼容 Win10）");
    const items = [
      ["Windows 版本", rep.windowsVersion || "未知", true],
      ["Dev Drive (ReFS) 支持", devDriveText, rep.devDriveSupported || pref !== "refs"],
      ["当前选用存储模式", storageModeLabel(mode) + (pref === "auto" ? "（自动）" : "（手动）"), true],
      ["挂载文件夹宿主分区", rep.mountHostIsNTFS ? `${rep.mountHostFS}（支持挂载点）` : `${rep.mountHostFS || "未知"}（需 NTFS）`, rep.mountHostIsNTFS],
      ["VHDX 镜像文件", rep.vhdxExists ? `已存在 (共 ${fmtGiB(rep.vhdxSizeBytes)})` : "未创建", rep.vhdxExists],
      ["VHDX 文件夹挂载", rep.mountReady ? `${maskPath(rep.mountDir)} (${rep.mountFileSystem} / ${rep.mountLabel}，剩 ${fmtGiB(rep.mountFreeBytes)})` : `未挂载 (${maskPath(rep.mountDir)})`, rep.mountReady],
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
    if (confirm("将新建一个独立的动态 VHDX（支持 ReFS 时优先 ReFS，不支持或失败自动换差分 VHDX）并无盘符挂载到目标空 NTFS 文件夹（绝不触碰物理分区），确定继续？")) {
      runOp(() => App().CreateVHDX());
    }
  });
  document.getElementById("btn-test-clone").addEventListener("click", () => runOp(() => App().TestBlockClone()));
  document.getElementById("btn-migrate").addEventListener("click", () => {
    if (confirm("将把国服与国际服源目录迁移到 VHDX 文件夹并执行全量 SHA256 校验（原源目录保持不变），确定开始？")) {
      runOp(() => App().MigrateDualVersions());
    }
  });

  document.getElementById("settings-form").addEventListener("submit", async (e) => {
    e.preventDefault();
    const next = {
      storageMode: document.getElementById("cfg-storageMode").value || "auto",
      runtimeDir: getMaskedInputValue("cfg-runtimeDir"),
      mountDir: getMaskedInputValue("cfg-mountDir"),
      launcher: getMaskedInputValue("cfg-launcher"),
      volumeLabel: document.getElementById("cfg-volumeLabel").value.trim(),
      capacityGiB: parseInt(document.getElementById("cfg-capacityGiB").value, 10) || 200,
      cnBranch: document.getElementById("cfg-cnBranch").value.trim(),
      cnRegion: document.getElementById("cfg-cnRegion").value.trim().toUpperCase(),
      globalBranch: document.getElementById("cfg-globalBranch").value.trim(),
      globalRegion: document.getElementById("cfg-globalRegion").value.trim().toUpperCase(),
      cnSource: getMaskedInputValue("cfg-cnSource"),
      globalSource: getMaskedInputValue("cfg-globalSource"),
      enableAccountSwitch: document.getElementById("cfg-enableAccountSwitch").checked,
      enableAuthSnapshot: document.getElementById("cfg-enableAuthSnapshot").checked,
      autoCloseBattleNet: document.getElementById("cfg-autoCloseBattleNet").checked,
      autoDedupOnSeasonUpdate: document.getElementById("cfg-autoDedupOnSeasonUpdate").checked,
      streamerMode: document.getElementById("cfg-streamerMode").checked,
      debugMode: document.getElementById("cfg-debugMode").checked,
      autoCheckUpdate: document.getElementById("cfg-autoCheckUpdate") ? document.getElementById("cfg-autoCheckUpdate").checked : true,
      updateRepo: currentCfg ? (currentCfg.updateRepo || "") : "",
      updateMirror: document.getElementById("cfg-updateMirror") ? document.getElementById("cfg-updateMirror").value.trim() : "",
      lastDedupSeason: currentCfg ? currentCfg.lastDedupSeason : "",
      lastDedupTime: currentCfg ? currentCfg.lastDedupTime : "",
      lastDedupBytes: currentCfg ? currentCfg.lastDedupBytes : 0,
      lastActiveMode: currentCfg ? (currentCfg.lastActiveMode || "") : "",
      cnAccount: getMaskedInputValue("cfg-cnAccount"),
      globalAccount: getMaskedInputValue("cfg-globalAccount"),
      cnLanguage: document.getElementById("cfg-cnLanguage").value.trim(),
      globalLanguage: document.getElementById("cfg-globalLanguage").value.trim(),
      battleNetConfigPath: getMaskedInputValue("cfg-battleNetConfigPath"),
      snapshotRoot: getMaskedInputValue("cfg-snapshotRoot"),
    };
    const res = await App().SaveConfig(next);
    if (!res.success) appendLog("err", res.message);
    await refreshAll();
  });

  document.querySelectorAll("[data-browse-dir]").forEach(btn => {
    btn.addEventListener("click", async () => {
      const dir = await App().BrowseDirectory("选择目录");
      if (dir) {
        setMaskedInput(btn.dataset.browseDir, dir, maskPath, "主播模式已隐藏路径中的用户名，关闭主播模式或点「浏览」可修改");
      }
    });
  });
  document.querySelectorAll("[data-browse-file]").forEach(btn => {
    btn.addEventListener("click", async () => {
      const file = await App().BrowseFile("选择可执行文件", "*.exe");
      if (file) {
        setMaskedInput(btn.dataset.browseFile, file, maskPath, "主播模式已隐藏路径中的用户名，关闭主播模式或点「浏览」可修改");
      }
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

  // Update controls
  const btnCheckUpdate = document.getElementById("btn-check-update");
  if (btnCheckUpdate) {
    btnCheckUpdate.addEventListener("click", () => checkForUpdateUI(false));
  }
  const btnOpenUpdateBanner = document.getElementById("btn-open-update-banner");
  if (btnOpenUpdateBanner) {
    btnOpenUpdateBanner.addEventListener("click", () => {
      if (latestUpdateCheck) showUpdateModal(latestUpdateCheck);
    });
  }
  const btnDismissUpdateBanner = document.getElementById("btn-dismiss-update-banner");
  if (btnDismissUpdateBanner) {
    btnDismissUpdateBanner.addEventListener("click", () => {
      updateBannerDismissed = true;
      document.getElementById("update-banner").classList.add("hidden");
    });
  }
  const btnUpdateClose = document.getElementById("btn-update-modal-close");
  if (btnUpdateClose) {
    btnUpdateClose.addEventListener("click", () => {
      if (!updateApplying) hideUpdateModal();
    });
  }
  const btnUpdateLink = document.getElementById("btn-update-modal-link");
  if (btnUpdateLink) {
    btnUpdateLink.addEventListener("click", () => {
      if (latestUpdateCheck && latestUpdateCheck.releaseUrl && typeof App().OpenExternalURL === "function") {
        App().OpenExternalURL(latestUpdateCheck.releaseUrl);
      }
    });
  }
  const btnUpdateApply = document.getElementById("btn-update-modal-apply");
  if (btnUpdateApply) {
    btnUpdateApply.addEventListener("click", () => applyUpdateUI());
  }
}

async function loadBuildInfoUI() {
  if (typeof App().GetBuildInfo !== "function") return;
  try {
    const info = await App().GetBuildInfo();
    const verEl = document.getElementById("about-version-val");
    if (verEl && info) {
      const suffix = info.commit ? ` (${info.commit.slice(0, 7)})` : "";
      verEl.textContent = `${info.version || "dev"}${suffix}`;
    }
  } catch (_) {}
}

function showUpdateModal(res) {
  latestUpdateCheck = res;
  const modal = document.getElementById("update-modal");
  const titleEl = document.getElementById("update-modal-title");
  const metaEl = document.getElementById("update-modal-meta");
  const notesEl = document.getElementById("update-modal-notes");
  const progWrap = document.getElementById("update-progress-wrap");
  const applyBtn = document.getElementById("btn-update-modal-apply");
  const linkBtn = document.getElementById("btn-update-modal-link");
  if (!modal) return;

  titleEl.textContent = res.hasUpdate ? `发现新版本 ${res.latestVersion}` : `版本信息（${res.currentVersion}）`;
  const sizeMB = res.assetSize > 0 ? ` · ${(res.assetSize / (1024 * 1024)).toFixed(1)} MB` : "";
  const pub = res.publishedAt ? ` · ${res.publishedAt.slice(0, 10)}` : "";
  metaEl.textContent = `当前：${res.currentVersion || "dev"} → 最新：${res.latestVersion || "--"}${sizeMB}${pub}`;
  notesEl.textContent = (res.releaseNotes || "").trim() || "该版本未填写更新日志。";
  progWrap.classList.add("hidden");
  applyBtn.disabled = !res.hasUpdate || !res.downloadUrl;
  applyBtn.textContent = res.hasUpdate ? "下载并安全更新" : "已是最新版本";
  if (linkBtn) linkBtn.classList.toggle("hidden", !res.releaseUrl);
  modal.classList.remove("hidden");
}

function hideUpdateModal() {
  const modal = document.getElementById("update-modal");
  if (modal) modal.classList.add("hidden");
}

async function checkForUpdateUI(silent) {
  if (typeof App().CheckForUpdate !== "function") return;
  const statusEl = document.getElementById("about-update-status");
  if (!silent && statusEl) statusEl.textContent = "正在检查…";
  try {
    const res = await App().CheckForUpdate();
    latestUpdateCheck = res;
    if (statusEl) {
      statusEl.textContent = res.message || (res.success ? "检查完成" : "检查失败");
      statusEl.className = "kv-v " + (res.success ? "kv-ok" : "kv-bad");
    }
    if (res.success && res.hasUpdate) {
      const banner = document.getElementById("update-banner");
      const bannerText = document.getElementById("update-banner-text");
      if (banner && bannerText && !updateBannerDismissed) {
        bannerText.textContent = `发现新版本 ${res.latestVersion}（当前 ${res.currentVersion}），支持 SHA-256 校验安全更新。`;
        banner.classList.remove("hidden");
      }
      if (!silent) showUpdateModal(res);
    } else if (!silent) {
      showToast(res.success ? "ok" : "err", res.message || "检查更新完成");
    }
  } catch (e) {
    if (statusEl) {
      statusEl.textContent = "检查失败：" + e;
      statusEl.className = "kv-v kv-bad";
    }
    if (!silent) showToast("err", "检查更新失败：" + e);
  }
}

async function applyUpdateUI() {
  if (updateApplying || typeof App().DownloadAndApplyUpdate !== "function") return;
  updateApplying = true;
  const applyBtn = document.getElementById("btn-update-modal-apply");
  const closeBtn = document.getElementById("btn-update-modal-close");
  const progWrap = document.getElementById("update-progress-wrap");
  const progBar = document.getElementById("update-progress-bar");
  const progText = document.getElementById("update-progress-text");
  if (applyBtn) {
    applyBtn.disabled = true;
    applyBtn.textContent = "正在更新…";
  }
  if (closeBtn) closeBtn.disabled = true;
  if (progWrap) progWrap.classList.remove("hidden");
  if (progBar) progBar.style.width = "5%";
  if (progText) progText.textContent = "正在连接 GitHub 获取更新包…";

  try {
    const res = await App().DownloadAndApplyUpdate();
    if (res && res.success) {
      if (progBar) progBar.style.width = "100%";
      if (progText) progText.textContent = res.message || "校验通过，即将重启…";
      showToast("ok", res.message || "更新校验通过，正在自动重启…");
    } else {
      if (progText) progText.textContent = (res && res.message) || "更新失败";
      showToast("err", (res && res.message) || "更新失败");
    }
  } catch (e) {
    if (progText) progText.textContent = "更新失败：" + e;
    showToast("err", "更新失败：" + e);
  } finally {
    updateApplying = false;
    if (applyBtn) {
      applyBtn.disabled = false;
      applyBtn.textContent = "下载并安全更新";
    }
    if (closeBtn) closeBtn.disabled = false;
  }
}

async function init() {
  setupEvents();

  if (window.runtime && window.runtime.EventsOn) {
    window.runtime.EventsOn("app:log", (payload) => {
      if (payload) appendLog(payload.level || "info", payload.text || "", payload.time);
    });
    window.runtime.EventsOn("app:login-wait-done", async (payload) => {
      if (window.__onAddLoginWaitDone) {
        await window.__onAddLoginWaitDone(payload);
      } else {
        document.getElementById("btn-wait-login").classList.remove("hidden");
        document.getElementById("btn-cancel-wait").classList.add("hidden");
      }
      setButtonsBusy(false);
      await refreshAll();
    });
    window.runtime.EventsOn("app:game-launch-stalled", () => {
      showGameKillModal(
        "stall",
        "检测到游戏可能未启动成功",
        "可能是国服管理员权限授权失败导致战网卡在“正在游戏中”，是否强制关闭游戏？",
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
    window.runtime.EventsOn("app:update-progress", (ev) => {
      if (!ev) return;
      const progWrap = document.getElementById("update-progress-wrap");
      const progBar = document.getElementById("update-progress-bar");
      const progText = document.getElementById("update-progress-text");
      if (progWrap) progWrap.classList.remove("hidden");
      if (progBar && typeof ev.percent === "number") {
        progBar.style.width = `${Math.max(4, Math.min(100, ev.percent))}%`;
      }
      if (progText && ev.message) {
        progText.textContent = ev.message;
      }
    });
  }
  await refreshAll();
  await loadBuildInfoUI();
  setStreamerMode(!!(currentCfg && currentCfg.streamerMode), false);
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
      bText.textContent = `快捷启动模式：正在切换到 ${maskAccount(mode.account)} [${regionLabel(regCode)}]…`;
      res = await runOp(() => App().SwitchAccount(mode.account, regCode, !!mode.noLaunch));
    } else {
      bText.textContent = `快捷启动模式：正在切换到 ${mode.region === "CN" ? "国服" : "国际服"}…`;
      res = await runOp(() => App().SwitchRegion(mode.region, !!mode.noLaunch));
    }
    if (res && res.success) {
      banner.classList.add("hidden");
      showToast("ok", res.message || "切换完成！");
    } else {
      bText.textContent = `切换未完成：${res ? res.message : "发生错误"}`;
      setDebugMode(true, false);
    }
    return;
  }

  // Normal interactive mode: silently check for GitHub updates in background.
  if (currentCfg && currentCfg.autoCheckUpdate !== false) {
    setTimeout(() => checkForUpdateUI(true), 1500);
  }

  // Normal interactive mode: automatically open install wizard on first launch.
  // Keep #setup-banner as a fallback whenever the user leaves the wizard before deploying.
  if (!setupBannerDismissed && currentStatus && !currentStatus.vhdxExists && !currentStatus.volume.ready) {
    openWizard("install");
    return;
  }

  // Normal interactive mode: if new synchronized Major.Minor season detected, auto-run block-clone dedup once.
  // Only check whether the game itself (Overwatch.exe / NeacLoader.exe) is running, ignoring Battle.net.
  if (
    !autoDedupTriggered &&
    currentCfg && currentCfg.autoDedupOnSeasonUpdate &&
    currentStatus && currentStatus.seasonDedup && currentStatus.seasonDedup.needsDedup
  ) {
    autoDedupTriggered = true;
    const gameRunning = (currentStatus.runningProcesses || []).some(p => {
      const name = String(p.name || "").toLowerCase();
      return name === "overwatch.exe" || name === "neacloader.exe";
    });
    if (gameRunning) {
      appendLog("info", "检测到游戏正在运行，已终止本次自动校验去重任务。");
    } else {
      showToast("info", `检测到新赛季 ${currentStatus.seasonDedup.cnSeason} 已双服同步，正在后台校验并重新块克隆去重…`);
      await runOp(() => (App().DeduplicateSeasonFilesAuto ? App().DeduplicateSeasonFilesAuto() : App().DeduplicateSeasonFiles()));
    }
  }
}

window.addEventListener("DOMContentLoaded", init);
