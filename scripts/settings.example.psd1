@{
    # 存储模式：auto（推荐：支持 Dev Drive 时优先 ReFS VHDX，Win10 或失败自动降级差分 VHDX）/ refs / diff
    StorageMode = 'auto'
    # 空 NTFS 挂载文件夹（留空默认使用脚本同目录下的 Mount 子文件夹，不占用盘符）
    MountDir = ''
    VolumeLabel = 'Overwatch-ReFS'
    CapacityGiB = 200
    CNSource = 'C:\Program Files (x86)\Overwatch'
    GlobalSource = 'C:\Games\Overwatch-Global-Source'
    Launcher = 'C:\Program Files (x86)\Battle.net\Battle.net Launcher.exe'
    CNBranch = 'cn'
    GlobalBranch = 'kr'
    CNRegion = 'CN'
    GlobalRegion = 'TW'

    EnableAccountSwitch = $false
    EnableAuthSnapshot = $false
    AutoCloseBattleNet = $true
    CNAccount = ''
    GlobalAccount = ''
    CNLanguage = ''
    GlobalLanguage = ''
    BattleNetConfigPath = ''
    SnapshotRoot = ''
}
