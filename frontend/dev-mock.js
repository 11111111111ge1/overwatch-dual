(() => {
  // Never activate inside real Wails runtime
  if (window.go && window.go.main && window.go.main.App) return;

  const GiB = 1024 * 1024 * 1024;
  const listeners = new Map();

  function emit(eventName, payload) {
    const cbs = listeners.get(eventName) || [];
    for (const cb of cbs) {
      try {
        cb(payload);
      } catch (e) {
        console.error("[MockRuntime]", eventName, e);
      }
    }
  }

  function emitLog(level, text) {
    emit("app:log", {
      time: new Date().toTimeString().slice(0, 8),
      level,
      text,
    });
  }

  function sleep(ms) {
    return new Promise((r) => setTimeout(r, ms));
  }

  const urlParams = new URLSearchParams(window.location.search);
  const initialScenario = urlParams.get("scenario") || "ready_cn";

  function makeBaseState(scenario) {
    const cfg = {
      runtimeDir: "C:\\Overwatch-Dual-ReFS",
      driveLetter: "R",
      volumeLabel: "Overwatch-ReFS",
      capacityGiB: 200,
      cnSource: "D:\\Games\\Overwatch-CN",
      globalSource: "D:\\Games\\Overwatch-Global",
      launcher: "C:\\Program Files (x86)\\Battle.net\\Battle.net Launcher.exe",
      cnBranch: "cn",
      globalBranch: "kr",
      cnRegion: "CN",
      globalRegion: "TW",
      enableAccountSwitch: true,
      enableAuthSnapshot: true,
      autoCloseBattleNet: true,
      autoDedupOnSeasonUpdate: false,
      debugMode: false,
      lastDedupSeason: "2.25",
      lastDedupTime: "2026-12-10T12:00:00Z",
      lastDedupBytes: Math.round(48.6 * GiB),
      cnAccount: "13800138000",
      globalAccount: "player@example.com",
      cnLanguage: "",
      globalLanguage: "",
      battleNetConfigPath: "",
      snapshotRoot: "",
    };

    const state = {
      scenario,
      cfg,
      startupMode: { region: "", account: "", regionCode: "", noLaunch: false },
      vhdxExists: true,
      vhdxSizeBytes: Math.round(74.2 * GiB),
      driveMounted: true,
      driveFreeBytes: Math.round(125.8 * GiB),
      activeMode: "CN", // "CN" | "Global" | "Unknown"
      cnVersion: "2.26.0.1.156318N",
      globalVersion: "2.26.0.1.156318",
      dualMigrated: true,
      productDBRegistered: true,
      shortcutsReady: true,
      currentAccount: "13800138000",
      selectedRegion: "CN",
      runningProcesses: [],
      accounts: [
        { account: "13800138000", region: "CN", note: "国服大号", hasSnapshot: true, snapshotValueCount: 3, snapshotUpdatedUtc: "2026-12-24T06:30:00Z" },
        { account: "player@example.com", region: "TW", note: "台服主号", hasSnapshot: true, snapshotValueCount: 4, snapshotUpdatedUtc: "2026-12-24T05:15:00Z" },
        { account: "player@example.com", region: "KR", note: "韩服小号", hasSnapshot: true, snapshotValueCount: 2, snapshotUpdatedUtc: "2026-12-23T14:20:00Z" },
        { account: "us_alt@example.com", region: "US", note: "美服组排", hasSnapshot: false, snapshotValueCount: 0, snapshotUpdatedUtc: "" },
      ],
      waitTimer: null,
    };

    if (scenario === "ready_global") {
      state.activeMode = "Global";
      state.currentAccount = "player@example.com";
      state.selectedRegion = "TW";
    } else if (scenario === "fresh_install") {
      state.vhdxExists = false;
      state.vhdxSizeBytes = 0;
      state.driveMounted = false;
      state.activeMode = "Unknown";
      state.dualMigrated = false;
      state.productDBRegistered = false;
      state.shortcutsReady = false;
      state.cfg.cnSource = "";
      state.cfg.globalSource = "";
      state.accounts = [];
    } else if (scenario === "vhdx_unmounted") {
      state.vhdxExists = true;
      state.driveMounted = false;
      state.activeMode = "Unknown";
      state.dualMigrated = false;
    } else if (scenario === "season_dedup") {
      state.cfg.lastDedupSeason = "2.25";
      state.cnVersion = "2.26.0.1.156318N";
      state.globalVersion = "2.26.0.1.156318";
    } else if (scenario === "neac_stalled") {
      state.runningProcesses = [
        { pid: 14220, name: "Battle.net.exe" },
        { pid: 22910, name: "NeacLoader.exe" },
      ];
    } else if (scenario === "ow_running") {
      state.runningProcesses = [
        { pid: 14220, name: "Battle.net.exe" },
        { pid: 22910, name: "NeacLoader.exe" },
        { pid: 31804, name: "Overwatch.exe" },
      ];
    } else if (scenario === "quick_switch") {
      state.startupMode = { region: "CN", account: "", regionCode: "CN", noLaunch: false };
    }

    return state;
  }

  let st = makeBaseState(initialScenario);

  function gameVersionForRegion(reg) {
    return String(reg).toUpperCase() === "CN" ? "CN" : "Global";
  }

  function extractSeason(ver) {
    const m = String(ver || "").match(/^(\d+\.\d+)/);
    return m ? m[1] : "";
  }

  function buildStatus() {
    const cfg = st.cfg;
    const driveRoot = `${cfg.driveLetter || "R"}:\\`;
    const activeBranch = st.activeMode === "CN" ? cfg.cnBranch : st.activeMode === "Global" ? cfg.globalBranch : "";
    const activeVer = st.activeMode === "CN" ? st.cnVersion : st.activeMode === "Global" ? st.globalVersion : "";

    const activeFolder = st.driveMounted && st.dualMigrated
      ? { path: driveRoot + "Overwatch", exists: true, branch: activeBranch, version: activeVer, error: "" }
      : { path: driveRoot + "Overwatch", exists: false, branch: "", version: "", error: "" };

    const cnFolder = st.driveMounted && st.dualMigrated && st.activeMode === "Global"
      ? { path: driveRoot + "Overwatch-CN", exists: true, branch: cfg.cnBranch, version: st.cnVersion, error: "" }
      : { path: driveRoot + "Overwatch-CN", exists: false, branch: "", version: "", error: "" };

    const globalFolder = st.driveMounted && st.dualMigrated && st.activeMode === "CN"
      ? { path: driveRoot + "Overwatch-Global", exists: true, branch: cfg.globalBranch, version: st.globalVersion, error: "" }
      : { path: driveRoot + "Overwatch-Global", exists: false, branch: "", version: "", error: "" };

    const snapshots = st.accounts
      .filter((a) => a.hasSnapshot)
      .map((a, idx) => ({
        account: a.account,
        region: a.region,
        unifiedAuthValueCount: a.snapshotValueCount || 2,
        uniqueIds: [`0x0${idx + 1}A4F912`, `0x0${idx + 1}B7C204`],
        updatedUtc: a.snapshotUpdatedUtc || new Date().toISOString(),
      }));

    const accounts = st.accounts.map((a) => {
      const gv = gameVersionForRegion(a.region);
      const isDefault =
        (gv === "CN" && cfg.cnAccount.toLowerCase() === a.account.toLowerCase()) ||
        (gv === "Global" && cfg.globalAccount.toLowerCase() === a.account.toLowerCase() && cfg.globalRegion === a.region);
      return {
        account: a.account,
        region: a.region,
        gameVersion: gv,
        note: a.note || "",
        isCurrent: st.currentAccount.toLowerCase() === a.account.toLowerCase() && st.selectedRegion === a.region,
        isDefaultForRegion: isDefault,
        inBattleNetSavedList: true,
        hasSnapshot: !!a.hasSnapshot,
        snapshotValueCount: a.snapshotValueCount || 0,
        snapshotUpdatedUtc: a.snapshotUpdatedUtc || "",
      };
    });

    const cnSeason = extractSeason(st.cnVersion);
    const globalSeason = extractSeason(st.globalVersion);
    const needsDedup = st.driveMounted && st.dualMigrated && cnSeason && cnSeason === globalSeason && cfg.lastDedupSeason !== cnSeason;

    return {
      configPath: "C:\\Users\\MockUser\\AppData\\Local\\OverwatchDualRefs\\config.json (Mock)",
      vhdxExists: st.vhdxExists,
      vhdxSizeBytes: st.vhdxSizeBytes,
      volume: {
        ready: st.driveMounted,
        driveRoot,
        fileSystem: st.driveMounted ? "ReFS" : "",
        volumeLabel: st.driveMounted ? cfg.volumeLabel : "",
        totalBytes: cfg.capacityGiB * GiB,
        freeBytes: st.driveMounted ? st.driveFreeBytes : 0,
      },
      activeFolder,
      cnFolder,
      globalFolder,
      activeMode: st.driveMounted && st.dualMigrated ? st.activeMode : "Unknown",
      productDB: { exists: true, registered: st.productDBRegistered },
      battleNetConfig: {
        exists: true,
        currentAccount: st.currentAccount,
        selectedRegion: st.selectedRegion,
        language: "zhCN",
        savedAccounts: [...new Set(st.accounts.map((a) => a.account))],
      },
      unifiedAuthCount: snapshots.reduce((acc, s) => acc + s.unifiedAuthValueCount, 0),
      unifiedAuthNames: ["0x01A4F912", "0x02B7C204"],
      runningProcesses: st.runningProcesses,
      accounts,
      snapshots,
      snapshotRoot: cfg.snapshotRoot || "C:\\Users\\MockUser\\AppData\\Local\\OverwatchDualRefs\\Snapshots",
      seasonDedup: {
        ready: st.driveMounted && st.dualMigrated,
        cnVersion: st.cnVersion,
        globalVersion: st.globalVersion,
        cnSeason,
        globalSeason,
        lastDedupSeason: cfg.lastDedupSeason,
        lastDedupTime: cfg.lastDedupTime,
        lastDedupBytes: cfg.lastDedupBytes,
        needsDedup,
        message: !st.driveMounted || !st.dualMigrated
          ? "虚拟盘未就绪或尚未完成双服部署"
          : needsDedup
          ? `检测到新赛季 ${cnSeason} 已双服同步，建议执行块克隆去重以释放重复空间`
          : `当前赛季 ${cnSeason} 已完成去重校验`,
      },
      busy: false,
    };
  }

  function buildPreflight() {
    const cfg = st.cfg;
    return {
      windowsVersion: "10.0.26100.0 (Windows 11 Mock)",
      devDriveSupported: true,
      vhdxExists: st.vhdxExists,
      vhdxSizeBytes: st.vhdxSizeBytes,
      driveReady: st.driveMounted,
      driveFileSystem: st.driveMounted ? "ReFS" : "",
      driveLabel: st.driveMounted ? cfg.volumeLabel : "",
      driveFreeBytes: st.driveMounted ? st.driveFreeBytes : 0,
      hostFreeBytes: Math.round(286.4 * GiB),
      launcherExists: !!cfg.launcher,
      productDBOk: st.productDBRegistered,
      cnSourceStatus: cfg.cnSource
        ? { path: cfg.cnSource, exists: true, branch: cfg.cnBranch, version: st.cnVersion, error: "" }
        : { path: "", exists: false, branch: "", version: "", error: "未配置" },
      globalSourceStatus: cfg.globalSource
        ? { path: cfg.globalSource, exists: true, branch: cfg.globalBranch, version: st.globalVersion, error: "" }
        : { path: "", exists: false, branch: "", version: "", error: "未配置" },
    };
  }

  function buildWizardState() {
    const pre = buildPreflight();
    const sys = buildStatus();
    const step1 = !!st.cfg.runtimeDir && !!st.cfg.launcher && (st.dualMigrated || (pre.cnSourceStatus.exists && pre.globalSourceStatus.exists));
    const step2 = st.vhdxExists && st.driveMounted;
    const step3 = st.dualMigrated;
    const step4 = st.productDBRegistered;
    const step5 = st.shortcutsReady;
    const stepsDone = [step1, step2, step3, step4, step5];
    const firstTodo = stepsDone.findIndex((x) => !x);
    return {
      preflight: pre,
      detectedLauncher: "C:\\Program Files (x86)\\Battle.net\\Battle.net Launcher.exe",
      detectedCNSource: "D:\\Games\\Overwatch-CN",
      detectedGlobalSource: "D:\\Games\\Overwatch-Global",
      activeFolder: sys.activeFolder,
      cnFolder: sys.cnFolder,
      globalFolder: sys.globalFolder,
      vhdxReady: step2,
      dualMigrated: step3,
      shortcutsReady: step5,
      recommendedStep: firstTodo === -1 ? 5 : firstTodo + 1,
      stepsDone,
      allDone: firstTodo === -1,
    };
  }

  function buildUninstallPreview() {
    const cfg = st.cfg;
    return {
      shortcuts: st.shortcutsReady
        ? ["C:\\Users\\MockUser\\Desktop\\守望先锋-国服（ReFS）.lnk", "C:\\Users\\MockUser\\Desktop\\守望先锋-国际服（ReFS）.lnk"]
        : [],
      vhdxPath: `${cfg.runtimeDir}\\Overwatch-ReFS.vhdx`,
      vhdxExists: st.vhdxExists,
      vhdxSizeBytes: st.vhdxSizeBytes,
      driveMounted: st.driveMounted,
      driveRoot: `${cfg.driveLetter || "R"}:\\`,
      configDir: "C:\\Users\\MockUser\\AppData\\Local\\OverwatchDualRefs",
      configDirExists: true,
      snapshotRoot: "C:\\Users\\MockUser\\AppData\\Local\\OverwatchDualRefs\\Snapshots",
      snapshotCount: st.accounts.filter((a) => a.hasSnapshot).length,
      runningProcesses: [...new Set(st.runningProcesses.map((p) => p.name))],
      executablePath: "C:\\Users\\MockUser\\OverwatchDualManager.exe",
    };
  }

  const mockApp = {
    async GetStartupMode() {
      return { ...st.startupMode };
    },
    async Quit() {
      emitLog("info", "[Mock] 收到窗口关闭请求 Quit()");
    },
    async GetConfig() {
      return { ...st.cfg };
    },
    async SaveConfig(nextCfg) {
      st.cfg = { ...st.cfg, ...nextCfg };
      emitLog("ok", "[Mock] 设置已保存");
      return { success: true, message: "设置已保存（Mock）" };
    },
    async GetStatus() {
      return buildStatus();
    },
    async SetDebugMode(enabled) {
      st.cfg.debugMode = !!enabled;
      return { success: true, message: "Debug 模式已更新" };
    },
    async GetGameProcessStatus() {
      const names = [...new Set(st.runningProcesses.map((p) => p.name))];
      return {
        overwatchRunning: names.includes("Overwatch.exe"),
        neacLoaderRunning: names.includes("NeacLoader.exe"),
        processes: names,
      };
    },
    async ForceKillGame() {
      const targets = ["Overwatch.exe", "NeacLoader.exe"];
      const killed = [...new Set(st.runningProcesses.filter((p) => targets.includes(p.name)).map((p) => p.name))];
      st.runningProcesses = st.runningProcesses.filter((p) => !targets.includes(p.name));
      if (killed.length === 0) {
        return { success: true, message: "当前未检测到运行中的游戏（Overwatch.exe）或 NeacLoader.exe 进程" };
      }
      emit("app:game-launch-stalled-cleared", { killed });
      const msg = "[Mock] 已强制关闭：" + killed.join(", ");
      emitLog("ok", msg);
      return { success: true, message: msg };
    },
    async DeduplicateSeasonFiles() {
      emitLog("info", "[Mock] 正在扫描国服与国际服目录文件哈希…");
      await sleep(500);
      st.cfg.lastDedupSeason = extractSeason(st.cnVersion) || "2.26";
      st.cfg.lastDedupTime = new Date().toISOString();
      st.cfg.lastDedupBytes = Math.round(51.4 * GiB);
      const msg = `[Mock] 去重完成：重新块克隆 142 个完全相同文件（51.40 GiB），已记录赛季 ${st.cfg.lastDedupSeason}`;
      emitLog("ok", msg);
      return { success: true, message: msg };
    },
    async AddAccount(account, regionCode, note) {
      const reg = String(regionCode || "CN").toUpperCase();
      const acc = String(account || "").trim();
      const exists = st.accounts.some((a) => a.account.toLowerCase() === acc.toLowerCase() && a.region === reg);
      if (exists) {
        return { success: true, message: `${acc} [${reg}] 已在账号本中` };
      }
      st.accounts.push({ account: acc, region: reg, note: note || "", hasSnapshot: false, snapshotValueCount: 0, snapshotUpdatedUtc: "" });
      emitLog("ok", `[Mock] 已添加账号：${acc} [${reg}]`);
      return { success: true, message: `已添加账号：${acc} [${reg}]` };
    },
    async RemoveAccount(account, regionCode, deleteSnapshot) {
      const reg = String(regionCode || "").toUpperCase();
      st.accounts = st.accounts.filter((a) => !(a.account.toLowerCase() === account.toLowerCase() && a.region === reg));
      emitLog("info", `[Mock] 已移除账号：${account} [${reg}]${deleteSnapshot ? "（含快照）" : ""}`);
      return { success: true, message: `已移除账号：${account} [${reg}]` };
    },
    async SetDefaultAccount(account, regionCode) {
      const reg = String(regionCode || "CN").toUpperCase();
      if (reg === "CN") {
        st.cfg.cnAccount = account;
        st.cfg.cnRegion = "CN";
      } else {
        st.cfg.globalAccount = account;
        st.cfg.globalRegion = reg;
      }
      return { success: true, message: "默认账号已更新" };
    },
    async SwitchRegion(region, noLaunch) {
      const targetReg = region === "CN" ? st.cfg.cnRegion || "CN" : st.cfg.globalRegion || "TW";
      const targetAcc = region === "CN" ? st.cfg.cnAccount : st.cfg.globalAccount;
      return mockApp.SwitchAccount(targetAcc || st.currentAccount, targetReg, noLaunch);
    },
    async SwitchAccount(account, regionCode, noLaunch) {
      const reg = String(regionCode || "CN").toUpperCase();
      const gv = gameVersionForRegion(reg);
      emitLog("info", `[Mock] 开始切换到 ${account} [${reg}]（ReFS ${gv}，不启动战网=${!!noLaunch}）…`);
      await sleep(450);
      if (!st.driveMounted) {
        st.driveMounted = true;
        emitLog("info", "[Mock] 自动挂载 ReFS 虚拟盘完成");
      }
      st.dualMigrated = true;
      st.activeMode = gv;
      st.currentAccount = account;
      st.selectedRegion = reg;
      emitLog("ok", `[Mock] 已切换到 ${account} [${reg}]！`);
      return { success: true, message: `已切换到 ${account} [${reg}]` };
    },
    async SaveCurrentSnapshot() {
      await sleep(300);
      const found = st.accounts.find((a) => a.account.toLowerCase() === st.currentAccount.toLowerCase() && a.region === st.selectedRegion);
      if (found) {
        found.hasSnapshot = true;
        found.snapshotValueCount = 3;
        found.snapshotUpdatedUtc = new Date().toISOString();
      }
      const msg = `[Mock] 已更新当前快照：${st.currentAccount} [${st.selectedRegion}]（3 个 UnifiedAuth 凭证）`;
      emitLog("ok", msg);
      return { success: true, message: msg };
    },
    async SaveAccountSnapshot(account, regionCode) {
      await sleep(300);
      const reg = String(regionCode || "CN").toUpperCase();
      const found = st.accounts.find((a) => a.account.toLowerCase() === account.toLowerCase() && a.region === reg);
      if (found) {
        found.hasSnapshot = true;
        found.snapshotValueCount = 3;
        found.snapshotUpdatedUtc = new Date().toISOString();
      }
      const msg = `[Mock] 已保存快照：${account} [${reg}]（3 个 UnifiedAuth 凭证）`;
      emitLog("ok", msg);
      return { success: true, message: msg };
    },
    async LaunchAndWaitForLogin(regionCode) {
      const reg = String(regionCode || "CN").toUpperCase();
      emitLog("info", `[Mock] 已以 [${reg}] 启动战网，等待新账号登录（3 秒后自动模拟检测到新号，也可手动取消）…`);
      st.waitTimer = setTimeout(() => {
        const newAcc = `new_${reg.toLowerCase()}_${Math.floor(Math.random() * 900 + 100)}@example.com`;
        st.accounts.push({ account: newAcc, region: reg, note: "模拟新号", hasSnapshot: false, snapshotValueCount: 0, snapshotUpdatedUtc: "" });
        emitLog("ok", `[Mock] 检测到新登录账号 ${newAcc}，已自动加入 [${reg}] 账号本！`);
        emit("app:login-wait-done", { found: true, account: newAcc, region: reg });
      }, 3000);
      return { success: true, message: "已启动战网，正在监听新账号登录（Mock 将在 3 秒后自动收录）…" };
    },
    async CancelWaitForLogin() {
      if (st.waitTimer) {
        clearTimeout(st.waitTimer);
        st.waitTimer = null;
      }
      emitLog("info", "[Mock] 已取消新账号登录监听。");
      emit("app:login-wait-done", { found: false, cancelled: true });
    },
    async CloseBattleNet() {
      await sleep(350);
      st.runningProcesses = st.runningProcesses.filter((p) => p.name === "Overwatch.exe" || p.name === "NeacLoader.exe");
      emitLog("ok", "[Mock] 战网与 Agent 已全部安全退出。");
      return { success: true, message: "战网与 Agent 已安全退出" };
    },
    async RestoreSnapshot(account, regionCode, replace) {
      await sleep(300);
      const mode = replace ? "覆盖模式" : "合并模式";
      const msg = `[Mock] 已恢复快照（${mode}）：${account} [${regionCode}]`;
      emitLog("ok", msg);
      return { success: true, message: msg };
    },
    async RemoveSnapshot(account, regionCode) {
      const reg = String(regionCode || "").toUpperCase();
      const found = st.accounts.find((a) => a.account.toLowerCase() === account.toLowerCase() && a.region === reg);
      if (found) {
        found.hasSnapshot = false;
        found.snapshotValueCount = 0;
        found.snapshotUpdatedUtc = "";
      }
      emitLog("info", `[Mock] 已删除快照：${account} [${reg}]`);
      return { success: true, message: `已删除快照：${account} [${reg}]` };
    },
    async RunPreflight() {
      return buildPreflight();
    },
    async MountVHDX() {
      await sleep(400);
      st.vhdxExists = true;
      st.driveMounted = true;
      emitLog("ok", "[Mock] ReFS 虚拟盘挂载完成。");
      return { success: true, message: "ReFS 虚拟盘挂载完成" };
    },
    async CreateVHDX() {
      await sleep(500);
      st.vhdxExists = true;
      st.vhdxSizeBytes = Math.round(1.2 * GiB);
      st.driveMounted = true;
      emitLog("ok", "[Mock] 新建 ReFS Dev Drive 虚拟磁盘完成。");
      return { success: true, message: "新建 ReFS 虚拟磁盘完成" };
    },
    async TestBlockClone() {
      await sleep(450);
      const summary = "64 MiB 同卷块克隆物理增量 0.00 MiB，1 字节 CoW 写时复制隔离校验通过";
      emitLog("ok", "[Mock] 块克隆自检通过：" + summary);
      return { success: true, message: summary };
    },
    async MigrateDualVersions() {
      emitLog("info", "[Mock] 正在复制国服源目录 → ReFS 卷内块克隆 → 增量覆盖国际服 → SHA256 全量校验…");
      await sleep(700);
      st.dualMigrated = true;
      st.activeMode = "CN";
      st.vhdxSizeBytes = Math.round(74.2 * GiB);
      emitLog("ok", "[Mock] 双服 ReFS 克隆迁移与校验全部完成！");
      return { success: true, message: "双服克隆迁移与校验完成" };
    },
    async CreateDesktopShortcuts() {
      st.shortcutsReady = true;
      emitLog("ok", "[Mock] 桌面双快捷方式已更新为无黑框 GUI 启动");
      return { success: true, message: "桌面双快捷方式已更新为无黑框 GUI 启动" };
    },
    async CreateAccountShortcut(account, regionCode) {
      const msg = `[Mock] 已创建账号专属桌面快捷方式：${account} [${regionCode}]`;
      emitLog("ok", msg);
      return { success: true, message: msg };
    },
    async BrowseDirectory(title) {
      return window.prompt(`[Mock] ${title}（请输入模拟目录路径）：`, "D:\\Games\\Overwatch-CN") || "";
    },
    async BrowseFile(title) {
      return window.prompt(`[Mock] ${title}（请输入模拟文件路径）：`, "C:\\Program Files (x86)\\Battle.net\\Battle.net Launcher.exe") || "";
    },
    async GetInstallWizardState() {
      return buildWizardState();
    },
    async LaunchBattleNet() {
      st.productDBRegistered = true;
      emitLog("ok", "[Mock] 已启动战网客户端（并模拟已绑定 R:\\Overwatch）");
      return { success: true, message: "已启动战网客户端" };
    },
    async DismountVHDX() {
      await sleep(300);
      st.driveMounted = false;
      emitLog("ok", "[Mock] ReFS 虚拟盘已安全卸载。");
      return { success: true, message: "ReFS 虚拟盘已安全卸载" };
    },
    async GetUninstallPreview() {
      return buildUninstallPreview();
    },
    async RunUninstall(opts) {
      await sleep(400);
      const removed = [];
      const skipped = [];
      if (opts.removeShortcuts) {
        st.shortcutsReady = false;
        removed.push("桌面快捷方式（2 个）");
      }
      if (opts.dismountVHDX) {
        st.driveMounted = false;
        removed.push("安全卸载 ReFS 虚拟磁盘");
      }
      if (opts.deleteVHDX) {
        st.vhdxExists = false;
        st.vhdxSizeBytes = 0;
        st.dualMigrated = false;
        removed.push("永久删除 Overwatch-ReFS.vhdx");
      }
      if (opts.removeSnapshots) {
        st.accounts.forEach((a) => {
          a.hasSnapshot = false;
          a.snapshotValueCount = 0;
          a.snapshotUpdatedUtc = "";
        });
        removed.push("本地 UnifiedAuth 快照");
      }
      if (opts.removeConfig) {
        removed.push("本地配置与账号本");
      }
      if (removed.length === 0) skipped.push("未勾选任何项目");
      emitLog("ok", "[Mock] 卸载/清理完成");
      return {
        success: true,
        message: "Mock 卸载/清理已完成（未触碰真实磁盘）",
        removedItems: removed,
        skippedItems: skipped,
        errors: [],
      };
    },
  };

  window.go = { main: { App: mockApp } };
  window.runtime = {
    EventsOn(name, cb) {
      if (!listeners.has(name)) listeners.set(name, []);
      listeners.get(name).push(cb);
      return () => {
        const arr = listeners.get(name) || [];
        const i = arr.indexOf(cb);
        if (i >= 0) arr.splice(i, 1);
      };
    },
  };

  // Inject floating Dev Preview Scenario Switcher (only in browser preview)
  function mountPreviewBar() {
    const style = document.createElement("style");
    style.textContent = `
      #dev-mock-bar {
        position: fixed;
        bottom: 14px;
        right: 14px;
        z-index: 2000;
        display: flex;
        align-items: center;
        gap: 6px;
        padding: 5px 9px;
        border-radius: 999px;
        background: rgba(10, 15, 24, 0.92);
        border: 1px solid rgba(0, 174, 255, 0.45);
        box-shadow: 0 8px 24px rgba(0, 0, 0, 0.45);
        font-family: "Segoe UI", "Microsoft YaHei UI", sans-serif;
        font-size: 11.5px;
        color: #cfeaff;
        backdrop-filter: blur(6px);
      }
      #dev-mock-bar.collapsed > *:not(#dev-mock-toggle) { display: none; }
      #dev-mock-bar select, #dev-mock-bar button {
        font-size: 11.5px;
        border-radius: 6px;
        border: 1px solid #304561;
        background: #172233;
        color: #e8eef7;
        padding: 3px 7px;
        cursor: pointer;
      }
      #dev-mock-bar button:hover { border-color: #00aeff; color: #fff; }
      #dev-mock-bar .mock-tag {
        font-weight: 700;
        color: #00aeff;
        padding: 0 4px;
      }
    `;
    document.head.appendChild(style);

    const bar = document.createElement("div");
    bar.id = "dev-mock-bar";
    bar.innerHTML = `
      <span class="mock-tag">UI 预览沙箱</span>
      <select id="dev-mock-scenario" title="切换模拟场景">
        <option value="ready_cn">双服就绪 (国服活动)</option>
        <option value="ready_global">双服就绪 (国际服活动)</option>
        <option value="fresh_install">首次安装 (未部署 ReFS)</option>
        <option value="vhdx_unmounted">VHDX 已建但未挂载</option>
        <option value="season_dedup">新赛季同步 (待去重)</option>
        <option value="neac_stalled">NeacLoader 卡死 35s</option>
        <option value="ow_running">守望先锋运行中</option>
        <option value="quick_switch">快捷方式启动中</option>
      </select>
      <button id="dev-mock-trigger-stall" title="立即触发 30 秒卡死弹窗">模拟卡死弹窗</button>
      <button id="dev-mock-toggle" title="折叠/展开">收起</button>
    `;
    document.body.appendChild(bar);

    const sel = document.getElementById("dev-mock-scenario");
    sel.value = initialScenario;
    sel.addEventListener("change", () => {
      const u = new URL(window.location.href);
      u.searchParams.set("scenario", sel.value);
      window.location.href = u.toString();
    });

    document.getElementById("dev-mock-trigger-stall").addEventListener("click", () => {
      st.runningProcesses = [
        { pid: 14220, name: "Battle.net.exe" },
        { pid: 22910, name: "NeacLoader.exe" },
      ];
      emit("app:game-launch-stalled", { elapsedSeconds: 35, pids: [22910] });
    });

    const toggleBtn = document.getElementById("dev-mock-toggle");
    toggleBtn.addEventListener("click", () => {
      const collapsed = bar.classList.toggle("collapsed");
      toggleBtn.textContent = collapsed ? "预览沙箱" : "收起";
    });

    if (initialScenario === "neac_stalled") {
      setTimeout(() => {
        emit("app:game-launch-stalled", { elapsedSeconds: 35, pids: [22910] });
      }, 350);
    }
  }

  window.addEventListener("DOMContentLoaded", mountPreviewBar);
})();
