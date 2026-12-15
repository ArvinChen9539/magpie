package agent

import (
	"encoding/hex"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

func CodexDesktopCacheBin() string {
	local := os.Getenv("LOCALAPPDATA")
	if runtime.GOOS != "windows" || !filepath.IsAbs(local) {
		return ""
	}
	root := filepath.Join(local, "OpenAI", "Codex", "bin")
	entries, _ := os.ReadDir(root)
	var newest string
	var newestTime time.Time
	for _, entry := range entries {
		if !entry.IsDir() || len(entry.Name()) != 16 {
			continue
		}
		if _, err := hex.DecodeString(entry.Name()); err != nil {
			continue
		}
		path := filepath.Join(root, entry.Name(), "codex.exe")
		info, err := os.Lstat(path)
		if err == nil && info.Mode().IsRegular() && (newest == "" || info.ModTime().After(newestTime)) {
			newest, newestTime = path, info.ModTime()
		}
	}
	return newest
}

func OpenCodeDesktopBin() string {
	if runtime.GOOS != "windows" {
		return ""
	}
	if bin := openCodeStagedCLI(); bin != "" {
		return bin
	}
	for _, dir := range openCodeDesktopCLIDirs() {
		if !filepath.IsAbs(dir) {
			continue
		}
		path := filepath.Join(dir, "opencode-cli.exe")
		if info, err := os.Lstat(path); err == nil && info.Mode().IsRegular() {
			return path
		}
	}
	return ""
}

func openCodeStagedCLI() string {
	roaming, err := os.UserConfigDir()
	if err != nil || !filepath.IsAbs(roaming) {
		return ""
	}
	root := filepath.Join(roaming, openCodeDesktop.id, "cli")
	entries, _ := os.ReadDir(root)
	switch runtime.GOARCH {
	case "amd64":
		return openCodeStageBin(root, entries, "x64")
	case "arm64":
		if path := openCodeStageBin(root, entries, "arm64"); path != "" {
			return path
		}
		return openCodeStageBin(root, entries, "x64")
	}
	return ""
}

func openCodeStageBin(root string, entries []os.DirEntry, arch string) string {
	var newest, version string
	for _, entry := range entries {
		stageVersion, matches := strings.CutSuffix(entry.Name(), "-"+arch)
		if !entry.IsDir() || !matches || stageVersion == "" || parseVersion(stageVersion) != stageVersion {
			continue
		}
		if version != "" && !Newer(stageVersion, version) {
			continue
		}
		path := filepath.Join(root, entry.Name(), "opencode-cli.exe")
		if info, err := os.Lstat(path); err == nil && info.Mode().IsRegular() {
			newest, version = path, stageVersion
		}
	}
	return newest
}
