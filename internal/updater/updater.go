package updater

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/windows"
)

// Build-time metadata injected via -ldflags.
var (
	Version     = "dev"
	Commit      = ""
	BuildDate   = ""
	DefaultRepo = "11111111111ge1/overwatch-dual"
)

// BuildInfo exposes current binary version metadata to the UI.
type BuildInfo struct {
	Version   string `json:"version"`
	Commit    string `json:"commit"`
	BuildDate string `json:"buildDate"`
	Repo      string `json:"repo"`
}

func GetBuildInfo(repoOverride string) BuildInfo {
	repo := strings.TrimSpace(repoOverride)
	if repo == "" {
		repo = DefaultRepo
	}
	return BuildInfo{
		Version:   Version,
		Commit:    Commit,
		BuildDate: BuildDate,
		Repo:      repo,
	}
}

// CheckResult describes the outcome of checking GitHub Releases.
type CheckResult struct {
	Success        bool   `json:"success"`
	Message        string `json:"message"`
	CurrentVersion string `json:"currentVersion"`
	LatestVersion  string `json:"latestVersion"`
	HasUpdate      bool   `json:"hasUpdate"`
	IsDevBuild     bool   `json:"isDevBuild"`
	ReleaseName    string `json:"releaseName"`
	ReleaseNotes   string `json:"releaseNotes"`
	ReleaseURL     string `json:"releaseUrl"`
	PublishedAt    string `json:"publishedAt"`
	AssetName      string `json:"assetName"`
	AssetSize      int64  `json:"assetSize"`
	DownloadURL    string `json:"downloadUrl"`
	ChecksumURL    string `json:"checksumUrl"`
	ExpectedSHA256 string `json:"expectedSha256"`
}

// ProgressEvent reports download / verification progress to the UI.
type ProgressEvent struct {
	Stage      string `json:"stage"` // "checking" | "downloading" | "verifying" | "applying" | "done" | "error"
	Downloaded int64  `json:"downloaded"`
	Total      int64  `json:"total"`
	Percent    int    `json:"percent"`
	Message    string `json:"message"`
}

// Options configures update check & download behavior.
type Options struct {
	Repo       string // "owner/repo", defaults to DefaultRepo
	Mirror     string // optional mirror prefix e.g. "https://gh-proxy.com/"
	APIBaseURL string // override for testing, defaults to "https://api.github.com"
	HTTPClient *http.Client
}

type githubRelease struct {
	TagName     string        `json:"tag_name"`
	Name        string        `json:"name"`
	Body        string        `json:"body"`
	HTMLURL     string        `json:"html_url"`
	PublishedAt string        `json:"published_at"`
	Draft       bool          `json:"draft"`
	Prerelease  bool          `json:"prerelease"`
	Assets      []githubAsset `json:"assets"`
}

type githubAsset struct {
	Name               string `json:"name"`
	Size               int64  `json:"size"`
	BrowserDownloadURL string `json:"browser_download_url"`
	Digest             string `json:"digest"` // GitHub API may provide "sha256:<hex>"
}

func (o Options) effectiveRepo() string {
	r := strings.TrimSpace(o.Repo)
	if r == "" {
		return DefaultRepo
	}
	return strings.Trim(r, "/")
}

func (o Options) effectiveAPIBase() string {
	if strings.TrimSpace(o.APIBaseURL) != "" {
		return strings.TrimRight(strings.TrimSpace(o.APIBaseURL), "/")
	}
	return "https://api.github.com"
}

func (o Options) client(timeout time.Duration) *http.Client {
	if o.HTTPClient != nil {
		return o.HTTPClient
	}
	return &http.Client{Timeout: timeout}
}

// CompareSemver compares two version strings (e.g., "v1.2.3" vs "1.2.4").
// Returns -1 if a < b, 0 if a == b, 1 if a > b.
func CompareSemver(a, b string) int {
	pa, oka := parseSemver(a)
	pb, okb := parseSemver(b)
	if !oka && !okb {
		return strings.Compare(strings.TrimSpace(a), strings.TrimSpace(b))
	}
	if !oka {
		return -1
	}
	if !okb {
		return 1
	}
	for i := 0; i < 3; i++ {
		if pa.nums[i] < pb.nums[i] {
			return -1
		}
		if pa.nums[i] > pb.nums[i] {
			return 1
		}
	}
	// Release > prerelease when major.minor.patch are equal.
	if pa.pre == "" && pb.pre != "" {
		return 1
	}
	if pa.pre != "" && pb.pre == "" {
		return -1
	}
	return strings.Compare(pa.pre, pb.pre)
}

type semver struct {
	nums [3]int
	pre  string
}

func parseSemver(raw string) (semver, bool) {
	s := strings.TrimSpace(raw)
	s = strings.TrimPrefix(s, "v")
	s = strings.TrimPrefix(s, "V")
	if s == "" {
		return semver{}, false
	}
	// Drop build metadata (+...)
	if idx := strings.IndexByte(s, '+'); idx >= 0 {
		s = s[:idx]
	}
	var pre string
	if idx := strings.IndexByte(s, '-'); idx >= 0 {
		pre = s[idx+1:]
		s = s[:idx]
	}
	parts := strings.Split(s, ".")
	if len(parts) < 2 || len(parts) > 3 {
		return semver{}, false
	}
	var out semver
	out.pre = pre
	for i := 0; i < len(parts); i++ {
		n, err := strconv.Atoi(parts[i])
		if err != nil || n < 0 {
			return semver{}, false
		}
		out.nums[i] = n
	}
	return out, true
}

// CheckForUpdate queries GitHub Releases API for the latest published release.
func CheckForUpdate(ctx context.Context, opts Options) CheckResult {
	res := CheckResult{
		CurrentVersion: Version,
		IsDevBuild:     strings.EqualFold(strings.TrimSpace(Version), "dev") || strings.TrimSpace(Version) == "",
	}
	repo := opts.effectiveRepo()
	endpoint := fmt.Sprintf("%s/repos/%s/releases/latest", opts.effectiveAPIBase(), repo)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		res.Message = fmt.Sprintf("构造更新检查请求失败：%v", err)
		return res
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "OverwatchDualManager/"+Version)

	resp, err := opts.client(15 * time.Second).Do(req)
	if err != nil {
		res.Message = fmt.Sprintf("无法连接 GitHub 检查更新（请检查网络或配置代理/加速源）：%v", err)
		return res
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotFound {
		res.Message = fmt.Sprintf("未找到 %s 的公开发行版（可能尚未发布 Release 或仓库仍为私有）。", repo)
		return res
	}
	if resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusTooManyRequests {
		res.Message = "GitHub API 访问受限（频率限制或私有仓库权限不足），请稍后再试。"
		return res
	}
	if resp.StatusCode != http.StatusOK {
		res.Message = fmt.Sprintf("GitHub API 返回异常状态码：HTTP %d", resp.StatusCode)
		return res
	}

	var rel githubRelease
	if err := json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(&rel); err != nil {
		res.Message = fmt.Sprintf("解析 Release 信息失败：%v", err)
		return res
	}
	if strings.TrimSpace(rel.TagName) == "" {
		res.Message = "Release 缺少版本号（tag_name）。"
		return res
	}

	exeAsset, checksumAsset := pickReleaseAssets(rel.Assets)
	res.Success = true
	res.LatestVersion = rel.TagName
	res.ReleaseName = rel.Name
	if res.ReleaseName == "" {
		res.ReleaseName = rel.TagName
	}
	res.ReleaseNotes = rel.Body
	res.ReleaseURL = rel.HTMLURL
	res.PublishedAt = rel.PublishedAt

	if exeAsset != nil {
		res.AssetName = exeAsset.Name
		res.AssetSize = exeAsset.Size
		res.DownloadURL = exeAsset.BrowserDownloadURL
		if strings.HasPrefix(strings.ToLower(exeAsset.Digest), "sha256:") {
			res.ExpectedSHA256 = strings.ToLower(strings.TrimSpace(exeAsset.Digest[len("sha256:"):]))
		}
	}
	if checksumAsset != nil {
		res.ChecksumURL = checksumAsset.BrowserDownloadURL
	}

	if res.IsDevBuild {
		res.HasUpdate = true
		res.Message = fmt.Sprintf("当前为开发构建（%s），检测到最新正式版 %s。", Version, rel.TagName)
	} else if CompareSemver(Version, rel.TagName) < 0 {
		res.HasUpdate = true
		res.Message = fmt.Sprintf("发现新版本 %s（当前 %s）。", rel.TagName, Version)
	} else {
		res.HasUpdate = false
		res.Message = fmt.Sprintf("当前已是最新版本（%s）。", Version)
	}
	return res
}

func pickReleaseAssets(assets []githubAsset) (exeAsset *githubAsset, checksumAsset *githubAsset) {
	for i := range assets {
		a := &assets[i]
		low := strings.ToLower(a.Name)
		if strings.HasSuffix(low, ".exe") {
			if exeAsset == nil || strings.Contains(low, "overwatchdualmanager") {
				exeAsset = a
			}
		}
		if low == "sha256sums.txt" || low == "checksums.txt" || strings.HasSuffix(low, ".sha256") || strings.Contains(low, "sha256") {
			if checksumAsset == nil || low == "sha256sums.txt" {
				checksumAsset = a
			}
		}
	}
	return exeAsset, checksumAsset
}

// BuildCandidateURLs returns ordered download URLs combining optional mirror prefix and direct GitHub URL.
func BuildCandidateURLs(rawURL, mirrorPrefix string) []string {
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" {
		return nil
	}
	mirror := strings.TrimSpace(mirrorPrefix)
	if mirror == "" {
		return []string{rawURL}
	}
	if !strings.HasSuffix(mirror, "/") {
		mirror += "/"
	}
	// Validate mirror is http(s)
	if u, err := url.Parse(mirror); err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return []string{rawURL}
	}
	return []string{mirror + rawURL, rawURL}
}

// ParseSHA256Sums parses standard sha256sum output ("<64-hex>  <filename>") or a single bare hash.
func ParseSHA256Sums(content, targetAssetName string) (string, error) {
	targetLower := strings.ToLower(strings.TrimSpace(targetAssetName))
	lines := strings.Split(content, "\n")
	var singleHash string
	validCount := 0
	for _, rawLine := range lines {
		line := strings.TrimSpace(rawLine)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		hash := strings.ToLower(strings.TrimSpace(fields[0]))
		if !isValidSHA256(hash) {
			continue
		}
		validCount++
		singleHash = hash
		if len(fields) >= 2 {
			name := strings.TrimPrefix(strings.TrimSpace(fields[1]), "*")
			nameBase := strings.ToLower(filepath.Base(name))
			if nameBase == targetLower || strings.ToLower(name) == targetLower {
				return hash, nil
			}
		}
	}
	if validCount == 1 && singleHash != "" {
		return singleHash, nil
	}
	return "", fmt.Errorf("校验文件中未找到 %s 对应的 SHA-256 哈希", targetAssetName)
}

func isValidSHA256(s string) bool {
	if len(s) != 64 {
		return false
	}
	_, err := hex.DecodeString(s)
	return err == nil
}

// FetchExpectedSHA256 resolves the expected SHA-256 hash from CheckResult (API digest or checksum asset).
func FetchExpectedSHA256(ctx context.Context, check CheckResult, opts Options) (string, error) {
	if isValidSHA256(check.ExpectedSHA256) {
		return strings.ToLower(check.ExpectedSHA256), nil
	}
	if strings.TrimSpace(check.ChecksumURL) == "" {
		return "", fmt.Errorf("该 Release 未提供 SHA-256 校验文件，为保障安全已中止自动更新")
	}
	candidates := BuildCandidateURLs(check.ChecksumURL, opts.Mirror)
	var lastErr error
	for _, u := range candidates {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		if err != nil {
			lastErr = err
			continue
		}
		req.Header.Set("User-Agent", "OverwatchDualManager/"+Version)
		resp, err := opts.client(20 * time.Second).Do(req)
		if err != nil {
			lastErr = err
			continue
		}
		body, readErr := io.ReadAll(io.LimitReader(resp.Body, 256<<10))
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK || readErr != nil {
			lastErr = fmt.Errorf("HTTP %d (%v)", resp.StatusCode, readErr)
			continue
		}
		hash, err := ParseSHA256Sums(string(body), check.AssetName)
		if err != nil {
			return "", err
		}
		return hash, nil
	}
	return "", fmt.Errorf("下载 SHA-256 校验文件失败：%v", lastErr)
}

// DownloadAndVerify downloads the release asset into destPath, streams progress, and strictly verifies SHA-256.
func DownloadAndVerify(ctx context.Context, check CheckResult, destPath string, opts Options, onProgress func(ProgressEvent)) (string, error) {
	if strings.TrimSpace(check.DownloadURL) == "" {
		return "", fmt.Errorf("Release 中未找到可下载的 Windows 可执行文件")
	}

	emit := func(ev ProgressEvent) {
		if onProgress != nil {
			onProgress(ev)
		}
	}

	emit(ProgressEvent{Stage: "checking", Message: "正在获取 SHA-256 校验值…"})
	expectedHash, err := FetchExpectedSHA256(ctx, check, opts)
	if err != nil {
		return "", err
	}

	if err := os.MkdirAll(filepath.Dir(destPath), 0o755); err != nil {
		return "", fmt.Errorf("创建临时更新目录失败：%w", err)
	}

	candidates := BuildCandidateURLs(check.DownloadURL, opts.Mirror)
	var lastErr error
	for idx, dlURL := range candidates {
		if idx > 0 {
			emit(ProgressEvent{Stage: "downloading", Message: "镜像下载失败，正在回退直连 GitHub…"})
		}
		actualHash, dlErr := downloadOne(ctx, dlURL, destPath, check.AssetSize, opts.client(10*time.Minute), emit)
		if dlErr != nil {
			_ = os.Remove(destPath)
			lastErr = dlErr
			continue
		}
		emit(ProgressEvent{Stage: "verifying", Percent: 100, Message: "正在校验文件完整性（SHA-256）…"})
		if !strings.EqualFold(actualHash, expectedHash) {
			_ = os.Remove(destPath)
			return "", fmt.Errorf("SHA-256 校验失败！期望 %s，实际 %s，已删除损坏文件", expectedHash, actualHash)
		}
		return expectedHash, nil
	}
	return "", fmt.Errorf("下载更新包失败：%v", lastErr)
}

func downloadOne(ctx context.Context, dlURL, destPath string, hintSize int64, client *http.Client, emit func(ProgressEvent)) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, dlURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "OverwatchDualManager/"+Version)

	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("HTTP %d", resp.StatusCode)
	}

	total := resp.ContentLength
	if total <= 0 {
		total = hintSize
	}

	f, err := os.Create(destPath)
	if err != nil {
		return "", err
	}
	defer f.Close()

	hasher := sha256.New()
	buf := make([]byte, 64*1024)
	var downloaded int64
	lastEmit := time.Time{}

	for {
		n, readErr := resp.Body.Read(buf)
		if n > 0 {
			if _, wErr := f.Write(buf[:n]); wErr != nil {
				return "", wErr
			}
			_, _ = hasher.Write(buf[:n])
			downloaded += int64(n)
			now := time.Now()
			if now.Sub(lastEmit) >= 150*time.Millisecond || readErr == io.EOF {
				pct := 0
				if total > 0 {
					pct = int((downloaded * 100) / total)
					if pct > 99 {
						pct = 99
					}
				}
				emit(ProgressEvent{
					Stage:      "downloading",
					Downloaded: downloaded,
					Total:      total,
					Percent:    pct,
					Message:    fmt.Sprintf("正在下载更新… %d%%", pct),
				})
				lastEmit = now
			}
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return "", readErr
		}
	}
	if err := f.Sync(); err != nil {
		return "", err
	}
	return hex.EncodeToString(hasher.Sum(nil)), nil
}

// ConfirmUpdateReady signals the per-launch event created by the updater. Ordinary
// starts have no event. Restrict the environment value to a GUID, never a path.
func ConfirmUpdateReady() error {
	const envKey = "OW_DUAL_UPDATE_ID"
	id := os.Getenv(envKey)
	if id == "" {
		return nil
	}
	if _, err := hex.DecodeString(id); err != nil || len(id) != 32 {
		return fmt.Errorf("更新标识无效")
	}
	name, err := windows.UTF16PtrFromString(`Local\OverwatchDual-UpdateReady-` + id)
	if err != nil {
		return err
	}
	h, err := windows.OpenEvent(windows.EVENT_MODIFY_STATE, false, name)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(h)
	if err := windows.SetEvent(h); err != nil {
		return err
	}
	return os.Unsetenv(envKey)
}

// updateMutexName scopes replacement to one target executable, even if two
// manager instances have separately staged updates.
func updateMutexName(targetExe string) string {
	absolute, err := filepath.Abs(targetExe)
	if err != nil {
		absolute = filepath.Clean(targetExe)
	}
	digest := sha256.Sum256([]byte(strings.ToLower(absolute)))
	return `Global\OverwatchDual-Replace-` + hex.EncodeToString(digest[:])
}

// BuildReplaceScript generates a PowerShell script that waits for the current process to exit,
// backs up the existing executable, replaces it with the verified new executable, verifies SHA-256,
// relaunches the app, and automatically rolls back to the backup if replacement or verification fails.
func BuildReplaceScript(pid int, targetExe, stagedExe, expectedSHA256, logPath string) string {
	esc := func(s string) string {
		return strings.ReplaceAll(s, "'", "''")
	}
	return fmt.Sprintf(`$ErrorActionPreference = 'Stop'
$OldPid = %d
$TargetExe = '%s'
$StagedExe = '%s'
$ExpectedHash = '%s'
$LogPath = '%s'
$MutexName = '%s'
$BackupExe = "$TargetExe.bak"
$updateID = [Guid]::NewGuid().ToString('N')
if (Test-Path -LiteralPath $BackupExe) { $BackupExe = "$TargetExe.$updateID.bak" }
$ready = $null
$child = $null
$backupReady = $false
$canLaunch = $false
$replaceLock = $null

# The native SHA-256 API avoids dependence on PowerShell module auto-loading.
function Get-UpdateSHA256([string]$path) {
  $stream = [IO.File]::OpenRead($path)
  try {
    $sha = [Security.Cryptography.SHA256]::Create()
    try { return [BitConverter]::ToString($sha.ComputeHash($stream)).Replace('-', '').ToLowerInvariant() }
    finally { $sha.Dispose() }
  } finally { $stream.Dispose() }
}

function Write-UpdateLog([string]$msg) {
  $ts = [DateTime]::Now.ToString('yyyy-MM-dd HH:mm:ss')
  # Avoid leaking the Windows profile path in logs shared for troubleshooting.
  $safeMsg = $msg -replace '(?i)([a-z]:[\\/]users[\\/])[^\\/\r\n]+', '$1***'
  $safeMsg = $safeMsg -replace '[\r\n]', ' '
  Add-Content -LiteralPath $LogPath -Value "[$ts] $safeMsg" -Encoding UTF8 -ErrorAction SilentlyContinue
}

try {
  # Hold a named kernel object for the duration of this process, not a
  # thread-owned mutex: PowerShell can run commands on different threads.
  $createdNew = $false
  $replaceLock = [Threading.Mutex]::new($false, $MutexName, [ref]$createdNew)
  if (-not $createdNew) { throw "Another updater is already replacing this target" }
  Write-UpdateLog "Updater started. Waiting for PID $OldPid to exit..."
  for ($i = 0; $i -lt 60; $i++) {
    if (-not (Get-Process -Id $OldPid -ErrorAction SilentlyContinue)) { break }
    Start-Sleep -Milliseconds 250
  }

  if (Get-Process -Id $OldPid -ErrorAction SilentlyContinue) {
    throw "Original process did not exit. Leaving it running."
  }
  if (-not (Test-Path -LiteralPath $TargetExe -PathType Leaf)) {
    throw "Original executable missing"
  }
  $canLaunch = $true
  if (-not (Test-Path -LiteralPath $StagedExe)) {
    throw "Staged update binary not found: $StagedExe"
  }
  $stagedHash = (Get-UpdateSHA256 $StagedExe)
  if ($stagedHash -ne $ExpectedHash.ToLowerInvariant()) {
    throw "Staged binary SHA-256 mismatch: $stagedHash != $ExpectedHash"
  }

  $originalHash = (Get-UpdateSHA256 $TargetExe)
  [IO.File]::Copy($TargetExe, $BackupExe, $false)
  if ((Get-UpdateSHA256 $BackupExe) -ne $originalHash) {
    throw "Backup verification failed"
  }
  $backupReady = $true
  $canLaunch = $false
  Write-UpdateLog "Backed up old binary to $BackupExe"

  $replaced = $false
  for ($attempt = 1; $attempt -le 10; $attempt++) {
    try {
      [IO.File]::Copy($StagedExe, $TargetExe, $true)
      $replaced = $true
      break
    } catch {
      Write-UpdateLog "Replace attempt $attempt failed: $($_.Exception.Message)"
      Start-Sleep -Milliseconds 500
    }
  }
  if (-not $replaced) {
    throw "Failed to replace $TargetExe after multiple attempts"
  }

  $newHash = (Get-UpdateSHA256 $TargetExe)
  if ($newHash -ne $ExpectedHash.ToLowerInvariant()) {
    throw "Post-copy SHA-256 verification failed: $newHash != $ExpectedHash"
  }

  Write-UpdateLog "Update applied and verified. Relaunching $TargetExe..."
  $ready = [Threading.EventWaitHandle]::new($false, [Threading.EventResetMode]::ManualReset, "Local\OverwatchDual-UpdateReady-$updateID")
  $env:OW_DUAL_UPDATE_ID = $updateID
  try {
    $child = Start-Process -FilePath $TargetExe -WorkingDirectory (Split-Path -Parent $TargetExe) -PassThru
  } finally {
    Remove-Item Env:\OW_DUAL_UPDATE_ID -ErrorAction SilentlyContinue
  }
  $deadline = [DateTime]::UtcNow.AddSeconds(60)
  while (-not $ready.WaitOne(250)) {
    if ($child.HasExited) { throw "Updated app exited before initialization" }
    if ([DateTime]::UtcNow -ge $deadline) { throw "Timed out waiting for updated app startup" }
  }
  if ($child.WaitForExit(2000)) { throw "Updated app exited immediately after initialization" }
  Write-UpdateLog "Updated app confirmed successful initialization."
  Remove-Item -LiteralPath $StagedExe -Force -ErrorAction SilentlyContinue
  Remove-Item -LiteralPath $BackupExe -Force -ErrorAction SilentlyContinue
} catch {
  Write-UpdateLog "Update failed: $($_.Exception.Message). Rolling back..."
  if ($backupReady) {
    try {
      if ($null -ne $child -and -not $child.HasExited) {
        [void]$child.CloseMainWindow()
        if (-not $child.WaitForExit(5000)) {
          $child.Kill()
          if (-not $child.WaitForExit(5000)) { throw "Updated app did not exit" }
        }
      }
      [IO.File]::Copy($BackupExe, $TargetExe, $true)
      if ((Get-UpdateSHA256 $TargetExe) -ne $originalHash) {
        throw "Restored file verification failed"
      }
      $canLaunch = $true
      Write-UpdateLog "Rollback succeeded."
    } catch {
      Write-UpdateLog "Rollback failed: $($_.Exception.Message). Backup retained: $BackupExe"
    }
  }
  if ($canLaunch) {
    Start-Process -FilePath $TargetExe -WorkingDirectory (Split-Path -Parent $TargetExe) -ErrorAction SilentlyContinue
  }
} finally {
  if ($null -ne $ready) { $ready.Dispose() }
  if ($null -ne $child) { $child.Dispose() }
  if ($null -ne $replaceLock) { $replaceLock.Dispose() }
  Remove-Item -LiteralPath $MyInvocation.MyCommand.Path -Force -ErrorAction SilentlyContinue
}
`, pid, esc(targetExe), esc(stagedExe), esc(expectedSHA256), esc(logPath), esc(updateMutexName(targetExe)))
}

// LaunchReplaceScript writes and spawns the detached PowerShell update script.
func LaunchReplaceScript(targetExe, stagedExe, expectedSHA256 string) error {
	// Quick PE header sanity check ("MZ")
	hdr := make([]byte, 2)
	f, err := os.Open(stagedExe)
	if err != nil {
		return fmt.Errorf("无法读取更新文件：%w", err)
	}
	_, readErr := io.ReadFull(f, hdr)
	f.Close()
	if readErr != nil || hdr[0] != 'M' || hdr[1] != 'Z' {
		return fmt.Errorf("下载的文件不是有效的 Windows 可执行文件（缺少 MZ 头）")
	}

	updateDir := filepath.Dir(stagedExe)
	scriptPath := filepath.Join(updateDir, fmt.Sprintf("apply-update-%d.ps1", time.Now().UnixNano()))
	logPath := filepath.Join(updateDir, "update.log")
	script := BuildReplaceScript(os.Getpid(), targetExe, stagedExe, expectedSHA256, logPath)
	// Write UTF-8 with BOM so Windows PowerShell 5.1 parses Unicode paths safely.
	bom := []byte{0xEF, 0xBB, 0xBF}
	if err := os.WriteFile(scriptPath, append(bom, []byte(script)...), 0o600); err != nil {
		return fmt.Errorf("写入更新脚本失败：%w", err)
	}

	sysDir, err := windows.GetSystemDirectory()
	if err != nil {
		return fmt.Errorf("无法查找系统 PowerShell：%w", err)
	}
	psExe := filepath.Join(sysDir, `WindowsPowerShell\v1.0\powershell.exe`)
	cmd := exec.Command(psExe,
		"-NoProfile",
		"-NonInteractive",
		"-ExecutionPolicy", "Bypass",
		"-WindowStyle", "Hidden",
		"-File", scriptPath,
	)
	const createNoWindow = 0x08000000
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: createNoWindow,
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("启动更新替换脚本失败：%w", err)
	}
	return nil
}
