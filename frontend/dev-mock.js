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
      storageMode: "auto",
      runtimeDir: "C:\\Overwatch-Dual-ReFS",
      mountDir: "C:\\Overwatch-Dual-ReFS\\Mount",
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
      autoDedupOnSeasonUpdate: true,
      streamerMode: false,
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
      windowsVersion: "10.0.26100.0 (Windows 11 Mock)",
      devDriveSupported: true,
      deployedStorageMode: "refs", // "refs" | "diff" | ""
      diffBaseSizeBytes: 0,
      diffCNSizeBytes: 0,
      diffGlobalSizeBytes: 0,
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
      autoMountEnabled: false,
      isElevated: false,
      currentAccount: "13800138000",
      selectedRegion: "CN",
      runningProcesses: [],
      accounts: [
        { account: "13800138000", region: "CN", note: "国服大号", hasSnapshot: true, snapshotValueCount: 3, snapshotUpdatedUtc: "2026-12-24T06:30:00Z" },
        { account: "player@example.com", region: "TW", note: "亚服主号", hasSnapshot: true, snapshotValueCount: 4, snapshotUpdatedUtc: "2026-12-24T05:15:00Z" },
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
      state.deployedStorageMode = "";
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
    } else if (scenario === "win10_diff_ready") {
      state.windowsVersion = "10.0.19045.0 (Windows 10 22H2 Mock)";
      state.devDriveSupported = false;
      state.deployedStorageMode = "diff";
      state.diffBaseSizeBytes = Math.round(64.5 * GiB);
      state.diffCNSizeBytes = Math.round(0.35 * GiB);
      state.diffGlobalSizeBytes = Math.round(4.85 * GiB);
      state.vhdxSizeBytes = state.diffBaseSizeBytes + state.diffCNSizeBytes + state.diffGlobalSizeBytes;
      state.driveMounted = true;
      state.activeMode = "CN";
      state.dualMigrated = true;
    } else if (scenario === "win10_diff_fresh") {
      state.windowsVersion = "10.0.19045.0 (Windows 10 22H2 Mock)";
      state.devDriveSupported = false;
      state.deployedStorageMode = "";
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
    } else if (scenario === "config_error") {
      state.configError = "模拟配置读取失败：C:\\Private\\config.json";
    } else if (scenario === "account_error") {
      state.accountBookError = "模拟账号本读取失败：C:\\Private\\accounts.json";
    } else if (scenario === "process_error") {
      state.processError = "模拟进程枚举失败";
    } else if (scenario === "snapshot_error") {
      state.snapshotWarning = "模拟快照目录不安全";
    } else if (scenario === "login_error") {
      state.loginError = "模拟账号本保存失败";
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

  function effectiveMountDir(cfg) {
    const m = String(cfg.mountDir || "").trim().replace(/[\\/]+$/, "");
    if (m) return m;
    const r = String(cfg.runtimeDir || "").trim().replace(/[\\/]+$/, "");
    return r ? `${r}\\Mount` : "C:\\Overwatch-Dual-ReFS\\Mount";
  }

  function effectiveStorageMode() {
    if (st.deployedStorageMode) return st.deployedStorageMode;
    const pref = (st.cfg.storageMode || "auto").toLowerCase();
    if (pref === "refs" || pref === "diff") return pref;
    return st.devDriveSupported ? "refs" : "diff";
  }

  function buildDiffInfo() {
    const isDiff = st.deployedStorageMode === "diff";
    return {
      baseExists: isDiff && st.vhdxExists,
      baseSizeBytes: isDiff ? st.diffBaseSizeBytes : 0,
      cnExists: isDiff && st.dualMigrated,
      cnSizeBytes: isDiff && st.dualMigrated ? st.diffCNSizeBytes : 0,
      globalExists: isDiff && st.dualMigrated,
      globalSizeBytes: isDiff && st.dualMigrated ? st.diffGlobalSizeBytes : 0,
      totalSizeBytes: isDiff ? st.vhdxSizeBytes : 0,
      stateExists: isDiff && st.dualMigrated,
    };
  }

  function buildStatus() {
    const cfg = st.cfg;
    const mountDir = effectiveMountDir(cfg);
    const mode = effectiveStorageMode();
    const isDiff = mode === "diff";
    const activeBranch = st.activeMode === "CN" ? cfg.cnBranch : st.activeMode === "Global" ? cfg.globalBranch : "";
    const activeVer = st.activeMode === "CN" ? st.cnVersion : st.activeMode === "Global" ? st.globalVersion : "";

    const activeFolder = st.driveMounted && st.dualMigrated
      ? { path: mountDir + "\\Overwatch", exists: true, branch: activeBranch, version: activeVer, error: "" }
      : { path: mountDir + "\\Overwatch", exists: false, branch: "", version: "", error: "" };

    const cnFolder = !isDiff && st.driveMounted && st.dualMigrated && st.activeMode === "Global"
      ? { path: mountDir + "\\Overwatch-CN", exists: true, branch: cfg.cnBranch, version: st.cnVersion, error: "" }
      : { path: mountDir + "\\Overwatch-CN", exists: false, branch: "", version: "", error: "" };

    const globalFolder = !isDiff && st.driveMounted && st.dualMigrated && st.activeMode === "CN"
      ? { path: mountDir + "\\Overwatch-Global", exists: true, branch: cfg.globalBranch, version: st.globalVersion, error: "" }
      : { path: mountDir + "\\Overwatch-Global", exists: false, branch: "", version: "", error: "" };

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
    const needsDedup = !isDiff && st.driveMounted && st.dualMigrated && cnSeason && cnSeason === globalSeason && cfg.lastDedupSeason !== cnSeason;

    return {
      configPath: "C:\\Users\\MockUser\\AppData\\Local\\OverwatchDualRefs\\config.json (Mock)",
      configError: st.configError || "",
      accountBookError: st.accountBookError || "",
      processError: st.processError || "",
      storageMode: st.deployedStorageMode || cfg.storageMode || "auto",
      vhdxExists: st.vhdxExists,
      vhdxSizeBytes: st.vhdxSizeBytes,
      hostFreeBytes: Math.round(286.4 * GiB),
      diffVHDX: buildDiffInfo(),
      dualMigrated: st.dualMigrated,
      volume: {
        ready: st.driveMounted,
        mountPath: mountDir,
        volumeGuid: st.driveMounted ? "\\\\?\\Volume{mock-folder-guid}\\" : "",
        fileSystem: st.driveMounted ? (isDiff ? "NTFS" : "ReFS") : "",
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
        storageMode: mode,
        ready: !isDiff && st.driveMounted && st.dualMigrated,
        cnVersion: st.cnVersion,
        globalVersion: st.globalVersion,
        cnSeason,
        globalSeason,
        lastDedupSeason: cfg.lastDedupSeason,
        lastDedupTime: cfg.lastDedupTime,
        lastDedupBytes: cfg.lastDedupBytes,
        needsDedup,
        message: isDiff
          ? "当前为差分 VHDX 模式（NTFS 父子盘共享基线块），无需也不适用 ReFS 卷内块克隆去重"
          : !st.driveMounted || !st.dualMigrated
          ? "VHDX 文件夹未挂载或尚未完成双服部署"
          : needsDedup
          ? `检测到新赛季 ${cnSeason} 已双服同步，建议执行块克隆去重以释放重复空间`
          : `当前赛季 ${cnSeason} 已完成去重校验`,
      },
      isElevated: !!st.isElevated,
      autoMount: {
        taskName: "OverwatchDualAutoMount",
        enabled: !!st.autoMountEnabled,
        state: st.autoMountEnabled ? "Ready" : "",
        exePath: st.autoMountEnabled ? "C:\\Users\\MockUser\\OverwatchDualManager.exe" : "",
        currentExePath: "C:\\Users\\MockUser\\OverwatchDualManager.exe",
        configPath: st.autoMountEnabled ? "C:\\Users\\MockUser\\AppData\\Local\\OverwatchDualRefs\\config.json" : "",
        exeMatches: !!st.autoMountEnabled,
        configMatches: !!st.autoMountEnabled,
        needsUpdate: false,
      },
      busy: false,
    };
  }

  function buildPreflight() {
    const cfg = st.cfg;
    const mountDir = effectiveMountDir(cfg);
    const mode = effectiveStorageMode();
    const isDiff = mode === "diff";
    return {
      windowsVersion: st.windowsVersion,
      devDriveSupported: st.devDriveSupported,
      diffVHDXSupported: true,
      storageModePref: cfg.storageMode || "auto",
      detectedStorageMode: st.deployedStorageMode,
      effectiveStorageMode: mode,
      vhdxExists: st.vhdxExists,
      vhdxSizeBytes: st.vhdxSizeBytes,
      diffVHDX: buildDiffInfo(),
      mountDir,
      mountHostFS: "NTFS",
      mountHostIsNTFS: true,
      mountReady: st.driveMounted,
      mountFileSystem: st.driveMounted ? (isDiff ? "NTFS" : "ReFS") : "",
      mountLabel: st.driveMounted ? cfg.volumeLabel : "",
      mountFreeBytes: st.driveMounted ? st.driveFreeBytes : 0,
      hostFreeBytes: Math.round(286.4 * GiB),
      launcherExists: !!cfg.launcher,
      productDBExists: true,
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
    const storageOk = pre.devDriveSupported || (pre.storageModePref !== "refs");
    const step1 = storageOk && !!st.cfg.runtimeDir && !!pre.mountHostIsNTFS && !!st.cfg.launcher && (st.dualMigrated || (pre.cnSourceStatus.exists && pre.globalSourceStatus.exists));
    const step2 = st.vhdxExists && st.driveMounted;
    const step3 = st.dualMigrated;
    const step4 = st.productDBRegistered;
    const step5 = st.shortcutsReady;
    const stepsDone = [step1, step2, step3, step4, step5];
    const firstTodo = stepsDone.findIndex((x) => !x);
    return {
      preflight: pre,
      storageMode: pre.effectiveStorageMode,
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
    const mode = effectiveStorageMode();
    const isDiff = mode === "diff";
    const vhdxFiles = !st.vhdxExists
      ? []
      : isDiff
      ? (st.dualMigrated
          ? [`${cfg.runtimeDir}\\Overwatch-CN.vhdx`, `${cfg.runtimeDir}\\Overwatch-Global.vhdx`, `${cfg.runtimeDir}\\Overwatch-Base.vhdx`]
          : [`${cfg.runtimeDir}\\Overwatch-Base.vhdx`])
      : [`${cfg.runtimeDir}\\Overwatch-ReFS.vhdx`];
    return {
      storageMode: mode,
      shortcuts: st.shortcutsReady
        ? (isDiff
            ? ["C:\\Users\\MockUser\\Desktop\\守望先锋-国服（差分VHDX）.lnk", "C:\\Users\\MockUser\\Desktop\\守望先锋-国际服（差分VHDX）.lnk"]
            : ["C:\\Users\\MockUser\\Desktop\\守望先锋-国服（ReFS）.lnk", "C:\\Users\\MockUser\\Desktop\\守望先锋-国际服（ReFS）.lnk"])
        : [],
      vhdxPath: isDiff ? `${cfg.runtimeDir}\\Overwatch-Base.vhdx` : `${cfg.runtimeDir}\\Overwatch-ReFS.vhdx`,
      vhdxFiles,
      vhdxExists: st.vhdxExists,
      vhdxSizeBytes: st.vhdxSizeBytes,
      mounted: st.driveMounted,
      mountDir: effectiveMountDir(cfg),
      autoMountEnabled: !!st.autoMountEnabled,
      configDir: "C:\\Users\\MockUser\\AppData\\Local\\OverwatchDualRefs",
      configDirExists: true,
      snapshotRoot: "C:\\Users\\MockUser\\AppData\\Local\\OverwatchDualRefs\\Snapshots",
      snapshotCount: st.accounts.filter((a) => a.hasSnapshot).length,
      snapshotPlan: st.snapshotWarning ? "" : JSON.stringify([cfg.snapshotRoot || "default", st.accounts.filter(a => a.hasSnapshot).map(a => [a.account, a.region, a.snapshotUpdatedUtc])]),
      snapshotWarning: st.snapshotWarning || "",
      runningProcesses: [...new Set(st.runningProcesses.map((p) => p.name))],
      executablePath: "C:\\Users\\MockUser\\OverwatchDualManager.exe",
    };
  }

  const mockApp = {
    async ConfirmUpdateReady() {},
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
    async SetStreamerMode(enabled) {
      st.cfg.streamerMode = !!enabled;
      return { success: true, message: "主播模式已更新" };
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
    async DeduplicateSeasonFilesAuto() {
      if (!st.cfg.autoDedupOnSeasonUpdate || st.runningProcesses.length || st.processError || st.configError || st.accountBookError) {
        return { success: false, message: "自动去重条件未满足" };
      }
      emitLog("info", "[Mock] 正在扫描国服与国际服目录文件哈希…");
      await sleep(500);
      st.cfg.lastDedupSeason = extractSeason(st.cnVersion) || "2.26";
      st.cfg.lastDedupTime = new Date().toISOString();
      st.cfg.lastDedupBytes = Math.round(51.4 * GiB);
      const msg = `[Mock] 去重完成：重新块克隆 142 个完全相同文件（51.40 GiB），已记录赛季 ${st.cfg.lastDedupSeason}`;
      emitLog("info", msg);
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
      const gv = gameVersionForRegion(reg);
      st.accounts = st.accounts.filter((a) => !(a.account.toLowerCase() === account.toLowerCase() && a.region === reg));
      if (gv === "CN" && st.cfg.cnAccount && st.cfg.cnAccount.toLowerCase() === account.toLowerCase()) {
        const nextCN = st.accounts.find((a) => gameVersionForRegion(a.region) === "CN");
        st.cfg.cnAccount = nextCN ? nextCN.account : "";
        st.cfg.cnRegion = "CN";
      } else if (gv === "Global" && st.cfg.globalAccount && st.cfg.globalAccount.toLowerCase() === account.toLowerCase() && String(st.cfg.globalRegion || "").toUpperCase() === reg) {
        const nextSame = st.accounts.find((a) => a.region.toUpperCase() === reg);
        const nextGlobal = nextSame || st.accounts.find((a) => gameVersionForRegion(a.region) === "Global");
        st.cfg.globalAccount = nextGlobal ? nextGlobal.account : "";
        if (nextGlobal) st.cfg.globalRegion = nextGlobal.region;
      }
      emitLog("info", `[Mock] 已移除账号：${account} [${reg}]${deleteSnapshot ? "（含快照）" : ""}`);
      return { success: true, message: `已移除账号：${account} [${reg}]` };
    },
    async UpdateAccountNote(account, regionCode, note) {
      const reg = String(regionCode || "").toUpperCase();
      const found = st.accounts.find((a) => a.account.toLowerCase() === String(account || "").toLowerCase() && a.region === reg);
      if (!found) {
        return { success: false, message: `未找到账号：${account} [${reg}]` };
      }
      found.note = String(note || "").trim();
      const msg = found.note
        ? `[Mock] 已更新备注：${account} [${reg}] → ${found.note}`
        : `[Mock] 已清空备注：${account} [${reg}]`;
      emitLog("ok", msg);
      return { success: true, message: msg };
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
        emitLog("info", "[Mock] 自动挂载 ReFS VHDX 文件夹完成");
      }
      st.dualMigrated = true;
      st.activeMode = gv;
      st.currentAccount = account;
      st.selectedRegion = reg;
      if (account) {
        if (gv === "CN") {
          st.cfg.cnAccount = account;
          st.cfg.cnRegion = "CN";
        } else {
          st.cfg.globalAccount = account;
          st.cfg.globalRegion = reg;
        }
      }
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
      if (st.currentAccount.toLowerCase() !== account.toLowerCase() || st.selectedRegion !== reg) return { success: false, message: "只能更新当前登录账号" };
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
        if (st.loginError) { emit("app:login-wait-done", { found: false, error: st.loginError }); return; }
        const newAcc = `new_${reg.toLowerCase()}_${Math.floor(Math.random() * 900 + 100)}@example.com`;
        st.accounts.push({ account: newAcc, region: reg, note: "模拟新号", hasSnapshot: false, snapshotValueCount: 0, snapshotUpdatedUtc: "" });
        st.currentAccount = newAcc;
        st.selectedRegion = reg;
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
      emitLog("ok", "[Mock] ReFS VHDX 文件夹挂载完成。");
      return { success: true, message: "ReFS VHDX 文件夹挂载完成" };
    },
    async CreateVHDX() {
      await sleep(500);
      const mode = effectiveStorageMode();
      st.deployedStorageMode = mode;
      st.vhdxExists = true;
      st.driveMounted = true;
      if (mode === "diff") {
        st.diffBaseSizeBytes = Math.round(0.2 * GiB);
        st.vhdxSizeBytes = st.diffBaseSizeBytes;
        emitLog("ok", "[Mock] 新建并挂载差分基线 VHDX（NTFS）文件夹完成。");
        return { success: true, message: "新建差分基线 VHDX（NTFS）文件夹完成" };
      }
      st.vhdxSizeBytes = Math.round(1.2 * GiB);
      emitLog("ok", "[Mock] 新建并挂载 ReFS Dev Drive VHDX 文件夹完成。");
      return { success: true, message: "新建 ReFS VHDX 文件夹完成" };
    },
    async TestBlockClone() {
      await sleep(450);
      if (effectiveStorageMode() === "diff") {
        const summary = "当前为差分 VHDX 模式（NTFS），挂载目录读写正常，可直接执行双服迁移";
        emitLog("ok", "[Mock] 存储自检通过：" + summary);
        return { success: true, message: summary };
      }
      const summary = "64 MiB 同卷块克隆物理增量 0.00 MiB，1 字节 CoW 写时复制隔离校验通过";
      emitLog("ok", "[Mock] 块克隆自检通过：" + summary);
      return { success: true, message: summary };
    },
    async MigrateDualVersions() {
      const mode = effectiveStorageMode();
      if (mode === "diff") {
        emitLog("info", "[Mock] 正在复制国服到基线盘 → 只读锁定 → 创建国服/国际服双差分盘 → 智能零写入覆盖国际服…");
        await sleep(700);
        st.dualMigrated = true;
        st.activeMode = "Global";
        st.diffBaseSizeBytes = Math.round(64.5 * GiB);
        st.diffCNSizeBytes = Math.round(0.05 * GiB);
        st.diffGlobalSizeBytes = Math.round(4.65 * GiB);
        st.vhdxSizeBytes = st.diffBaseSizeBytes + st.diffCNSizeBytes + st.diffGlobalSizeBytes;
        emitLog("ok", "[Mock] 双服差分 VHDX 迁移与校验全部完成！");
        return { success: true, message: "双服差分 VHDX 迁移与校验完成" };
      }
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
    async GetAutoMountStatus() {
      return buildStatus().autoMount;
    },
    async EnableAutoMountTask() {
      await sleep(300);
      st.autoMountEnabled = true;
      emitLog("ok", "[Mock] 已开启开机自动挂载计划任务（OverwatchDualAutoMount）");
      return { success: true, message: "已开启开机自动挂载 VHDX（Mock）" };
    },
    async DisableAutoMountTask() {
      await sleep(300);
      st.autoMountEnabled = false;
      emitLog("info", "[Mock] 已关闭开机自动挂载计划任务（OverwatchDualAutoMount）");
      return { success: true, message: "已关闭开机自动挂载计划任务（Mock）" };
    },
    async GetInstallWizardState() {
      return buildWizardState();
    },
    async ListDisks() {
      const gib = 1024 ** 3;
      return [
        {
          letter: "C:",
          root: "C:\\",
          label: "系统",
          fileSystem: "NTFS",
          driveType: "fixed",
          mediaType: "SSD",
          totalBytes: 512 * gib,
          freeBytes: 248 * gib,
          isSystem: true,
          selectable: true,
          recommended: false,
          badge: "",
          disableReason: "",
        },
        {
          letter: "D:",
          root: "D:\\",
          label: "游戏",
          fileSystem: "NTFS",
          driveType: "fixed",
          mediaType: "SSD",
          totalBytes: 1024 * gib,
          freeBytes: 620 * gib,
          isSystem: false,
          selectable: true,
          recommended: true,
          badge: "推荐",
          disableReason: "",
        },
        {
          letter: "E:",
          root: "E:\\",
          label: "仓库",
          fileSystem: "NTFS",
          driveType: "fixed",
          mediaType: "HDD",
          totalBytes: 2048 * gib,
          freeBytes: 910 * gib,
          isSystem: false,
          selectable: true,
          recommended: false,
          badge: "不推荐",
          disableReason: "",
        },
        {
          letter: "F:",
          root: "F:\\",
          label: "NAS",
          fileSystem: "NTFS",
          driveType: "remote",
          mediaType: "REMOTE",
          totalBytes: 4096 * gib,
          freeBytes: 1800 * gib,
          isSystem: false,
          selectable: false,
          recommended: false,
          badge: "不推荐",
          disableReason: "不支持远程/网络盘",
        },
        {
          letter: "G:",
          root: "G:\\",
          label: "资料",
          fileSystem: "NTFS",
          driveType: "fixed",
          mediaType: "SSD",
          totalBytes: 512 * gib,
          freeBytes: 120 * gib,
          isSystem: false,
          selectable: false,
          recommended: false,
          badge: "不可用",
          disableReason: "可用空间不足 200 GiB",
        },
      ];
    },
    async DetectGameBranch(dir) {
      const low = String(dir || "").toLowerCase();
      if (!low) return { exists: false, branch: "", version: "", error: "目录为空" };
      if (low.includes("global") || low.includes("intl") || low.includes("kr") || low.includes("tw") || low.includes("us") || low.includes("eu")) {
        return { exists: true, branch: "kr", version: "2.26.0.1.156318", error: "" };
      }
      return { exists: true, branch: "cn", version: "2.26.0.1.156318N", error: "" };
    },
    async LaunchBattleNet() {
      st.productDBRegistered = true;
      emitLog("ok", `[Mock] 已启动战网客户端（并模拟已绑定 ${effectiveMountDir(st.cfg)}\\Overwatch）`);
      return { success: true, message: "已启动战网客户端" };
    },
    async DismountVHDX() {
      await sleep(300);
      st.driveMounted = false;
      emitLog("ok", "[Mock] ReFS VHDX 文件夹已安全卸载。");
      return { success: true, message: "ReFS VHDX 文件夹已安全卸载" };
    },
    async GetUninstallPreview() {
      return buildUninstallPreview();
    },
    async RunUninstall(opts) {
      const preview = buildUninstallPreview();
      if (opts.removeSnapshots && (preview.snapshotWarning || !opts.snapshotPlan || opts.snapshotPlan !== preview.snapshotPlan)) return { success: false, message: "快照清单已更改，请重新预览", errors: ["快照未删除"], removedItems: [], skippedItems: [] };
      await sleep(400);
      const removed = [];
      const skipped = [];
      if (opts.removeShortcuts) {
        st.shortcutsReady = false;
        removed.push("桌面快捷方式（2 个）");
      }
      if (opts.removeAutoMount) {
        if (st.autoMountEnabled) {
          st.autoMountEnabled = false;
          removed.push("开机自动挂载计划任务（OverwatchDualAutoMount）");
        } else {
          skipped.push("开机自动挂载计划任务（未开启）");
        }
      }
      if (opts.dismountVHDX) {
        st.driveMounted = false;
        removed.push("安全卸载 ReFS VHDX 文件夹");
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
    async GetBuildInfo() {
      return {
        version: "v1.0.0-preview",
        commit: "mock1234",
        buildDate: "2027-01-01T00:00:00Z",
        repo: "11111111111ge1/overwatch-dual",
      };
    },
    async CheckForUpdate() {
      await sleep(250);
      return {
        success: true,
        message: "发现新版本 v1.1.0（当前 v1.0.0-preview）。",
        currentVersion: "v1.0.0-preview",
        latestVersion: "v1.1.0",
        hasUpdate: true,
        isDevBuild: false,
        releaseName: "v1.1.0",
        releaseNotes: "## 更新内容（预览 Mock）\n- 支持 GitHub Releases 自动检查与 SHA-256 安全自更新\n- 支持 VHDX 无盘符文件夹挂载与 Win10 差分 VHDX 降级",
        releaseUrl: "https://github.com/11111111111ge1/overwatch-dual/releases/tag/v1.1.0",
        publishedAt: "2027-01-01T00:00:00Z",
        assetName: "OverwatchDualManager.exe",
        assetSize: 11800000,
        downloadUrl: "https://github.com/11111111111ge1/overwatch-dual/releases/download/v1.1.0/OverwatchDualManager.exe",
        checksumUrl: "https://github.com/11111111111ge1/overwatch-dual/releases/download/v1.1.0/SHA256SUMS.txt",
        expectedSha256: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
      };
    },
    async DownloadAndApplyUpdate() {
      emit("app:update-progress", { stage: "downloading", percent: 35, message: "正在下载更新… 35%（Mock）" });
      await sleep(300);
      emit("app:update-progress", { stage: "downloading", percent: 85, message: "正在下载更新… 85%（Mock）" });
      await sleep(300);
      emit("app:update-progress", { stage: "verifying", percent: 100, message: "SHA-256 校验通过（Mock）" });
      await sleep(250);
      emitLog("ok", "[Mock] 自动更新流程预览完成（未替换真实文件）");
      return { success: true, message: "Mock 校验通过（预览模式不退出窗口）" };
    },
    async OpenExternalURL(u) {
      emitLog("info", "[Mock] 打开链接：" + u);
      return { success: true, message: "Mock 打开链接" };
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
      #dev-mock-bar select, #dev-mock-bar button, #dev-mock-bar a {
        font-size: 11.5px;
        border-radius: 6px;
        border: 1px solid #304561;
        background: #172233;
        color: #e8eef7;
        padding: 3px 7px;
        cursor: pointer;
        text-decoration: none;
        display: inline-flex;
        align-items: center;
      }
      #dev-mock-bar button:hover, #dev-mock-bar a:hover { border-color: #00aeff; color: #fff; }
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
        <option value="ready_cn">双服就绪 (ReFS 国服活动)</option>
        <option value="ready_global">双服就绪 (ReFS 国际服活动)</option>
        <option value="win10_diff_ready">Win10 差分 VHDX 就绪 (国服)</option>
        <option value="win10_diff_fresh">Win10 首次安装 (自动差分 VHDX)</option>
        <option value="fresh_install">Win11 首次安装 (未部署)</option>
        <option value="vhdx_unmounted">VHDX 已建但未挂载</option>
        <option value="season_dedup">新赛季同步 (待去重)</option>
        <option value="neac_stalled">NeacLoader 卡死 35s</option>
        <option value="ow_running">守望先锋运行中</option>
        <option value="quick_switch">快捷方式启动中</option>
      </select>
      <button id="dev-mock-trigger-stall" title="立即触发 30 秒卡死弹窗">模拟卡死弹窗</button>
      <a id="dev-mock-open-wizard" href="/install-wizard.html" title="打开独立的安装引导预览页">安装引导页</a>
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
