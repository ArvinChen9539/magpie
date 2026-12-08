package plugin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

func nodePlatform(goos, goarch string) (string, string) {
	if goos == "windows" {
		goos = "win32"
	}
	switch goarch {
	case "amd64":
		goarch = "x64"
	case "386":
		goarch = "ia32"
	case "ppc64le":
		goarch = "ppc64"
	}
	return goos, goarch
}

func platformList(raw json.RawMessage) ([]string, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	var list []string
	if err := json.Unmarshal(raw, &list); err == nil {
		return list, nil
	}
	var value string
	if err := json.Unmarshal(raw, &value); err != nil {
		return nil, errors.New("want a string or a list of strings")
	}
	return []string{value}, nil
}

func platformAllows(list []string, value string) bool {
	if len(list) == 1 && list[0] == "any" {
		return true
	}
	hasAllowed, matches := false, false
	for _, entry := range list {
		if denied, ok := strings.CutPrefix(entry, "!"); ok {
			if denied == value {
				return false
			}
		} else {
			hasAllowed = true
			matches = matches || entry == value
		}
	}
	return matches || !hasAllowed
}

func checkPlatform(target, platform, arch string) error {
	manifest := filepath.Join(target, "package.json")
	data, err := readAt(target, manifest)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read plugin platform from %s: %w", manifest, err)
	}
	var pkg struct {
		Name string
		OS   json.RawMessage `json:"os"`
		CPU  json.RawMessage `json:"cpu"`
	}
	if err := json.Unmarshal(data, &pkg); err != nil {
		return fmt.Errorf("read plugin platform from %s: %w", manifest, err)
	}
	osList, err := platformList(pkg.OS)
	if err != nil {
		return fmt.Errorf("%s: invalid os in package.json: %w", manifest, err)
	}
	cpuList, err := platformList(pkg.CPU)
	if err != nil {
		return fmt.Errorf("%s: invalid cpu in package.json: %w", manifest, err)
	}
	if platformAllows(osList, platform) && platformAllows(cpuList, arch) {
		return nil
	}
	name := pkg.Name
	if name == "" {
		name = filepath.Base(target)
	}
	osRule, cpuRule := "any", "any"
	if len(osList) > 0 {
		osRule = strings.Join(osList, ", ")
	}
	if len(cpuList) > 0 {
		cpuRule = strings.Join(cpuList, ", ")
	}
	return fmt.Errorf("%s does not support this platform (%s/%s); package.json requires os [%s] and cpu [%s]", name, platform, arch, osRule, cpuRule)
}

func checkPluginPlatform(spec string) error {
	target := Target(spec)
	if IsPath(spec) {
		info, err := statAt(target, target)
		if errors.Is(err, fs.ErrNotExist) || err == nil && !info.IsDir() {
			return nil
		}
		if err != nil {
			return err
		}
	}
	platform, arch := nodePlatform(runtime.GOOS, runtime.GOARCH)
	return checkPlatform(target, platform, arch)
}

func checkInstalledPlatform(ctx context.Context, bun, name string, before depsState) error {
	if !pkgName.MatchString(name) {
		return nil
	}
	err := checkPluginPlatform(name)
	if err == nil {
		return nil
	}
	if undoErr := before.undo(); undoErr != nil {
		return fmt.Errorf("%w (restoring plugin dependencies: %w)", err, undoErr)
	}
	if _, replaced := before.deps[name]; !replaced {
		return err
	}
	target := Target(name)
	if !within(filepath.Join(Dir(), "node_modules"), target) {
		return err
	}
	if removeErr := os.RemoveAll(target); removeErr != nil {
		return fmt.Errorf("%w (removing the rejected package: %w)", err, removeErr)
	}
	restore, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	args := []string{"install", "--ignore-scripts"}
	if before.hadLock {
		args = append(args, "--frozen-lockfile")
	}
	if out, restoreErr := bunCommand(restore, bun, Dir(), args...).CombinedOutput(); restoreErr != nil {
		return fmt.Errorf("%w (reinstalling the previous package: %w: %s)", err, restoreErr, bunSaid(string(out), 6))
	}
	return err
}
