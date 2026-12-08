package plugin

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func writePlatformManifest(t *testing.T, target, contents string) {
	t.Helper()
	if err := os.MkdirAll(target, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(target, "package.json"), []byte(contents), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestPluginPlatformMetadata(t *testing.T) {
	for _, test := range []struct {
		name, fields, platform, arch, want string
	}{
		{"undeclared", "", "linux", "x64", ""},
		{"matching", `,"os":["darwin"],"cpu":["arm64"]`, "darwin", "arm64", ""},
		{"wrong OS", `,"os":["darwin"],"cpu":["arm64"]`, "linux", "arm64", "linux/arm64"},
		{"wrong CPU", `,"os":["darwin"],"cpu":["arm64"]`, "darwin", "x64", "darwin/x64"},
		{"negation wins", `,"os":["linux","!linux"]`, "linux", "x64", "os [linux, !linux]"},
		{"denial only", `,"os":["!win32"],"cpu":"!arm64"`, "linux", "x64", ""},
		{"string and any", `,"os":"win32","cpu":["any"]`, "win32", "x64", ""},
		{"empty and null", `,"os":[],"cpu":null`, "linux", "x64", ""},
		{"invalid CPU", `,"cpu":42`, "linux", "x64", "invalid cpu"},
	} {
		t.Run(test.name, func(t *testing.T) {
			target := t.TempDir()
			writePlatformManifest(t, target, `{"name":"platform-fixture"`+test.fields+`}`)
			err := checkPlatform(target, test.platform, test.arch)
			if test.want == "" && err != nil || test.want != "" && (err == nil || !strings.Contains(err.Error(), test.want)) {
				t.Fatalf("checkPlatform: %v, want %q", err, test.want)
			}
		})
	}
	if platform, arch := nodePlatform("windows", "amd64"); platform != "win32" || arch != "x64" {
		t.Fatalf("Windows/amd64 = %s/%s", platform, arch)
	}
}

func TestPluginPlatformLocalAddAndEnable(t *testing.T) {
	storeSandbox(t)
	t.Cleanup(Settle)
	target := t.TempDir()
	platform, arch := nodePlatform(runtime.GOOS, runtime.GOARCH)
	manifest := `{"name":"platform-fixture","main":"index.js","os":["!` + platform + `"]}`
	writePlatformManifest(t, target, manifest)
	_, err := AddExact(context.Background(), target)
	if err == nil || !strings.Contains(err.Error(), platform+"/"+arch) || len(Load().Plugins) != 0 {
		t.Fatalf("incompatible local add: %v, list %+v", err, Load().Plugins)
	}
	list, err := json.Marshal(List{Plugins: []Entry{{Spec: target, Off: true}}})
	if err != nil {
		t.Fatal(err)
	}
	writeList(t, string(list))
	if err := SetOff(target, false); err == nil || !Load().Plugins[0].Off {
		t.Fatalf("incompatible enable: %v, list %+v", err, Load().Plugins)
	}
	writePlatformManifest(t, target, `{"name":"platform-fixture","main":"index.js","os":"`+platform+`","cpu":"`+arch+`"}`)
	if err := SetOff(target, false); err != nil || Load().Plugins[0].Off {
		t.Fatalf("compatible enable: %v, list %+v", err, Load().Plugins)
	}
}

func TestPluginPlatformRejectsInstalledPackages(t *testing.T) {
	const name = "platform-fixture"
	for _, test := range []struct {
		name, spec          string
		replacing, updating bool
	}{
		{"npm", name + "@2.0.0", false, false},
		{"git", "github:fixture/platform", false, false},
		{"npm replacement", name + "@2.0.0", true, false},
		{"git update", "github:fixture/platform", true, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			storeSandbox(t)
			t.Cleanup(Settle)
			self, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			t.Setenv("MAGPIE_BUN", self)
			t.Setenv("MAGPIE_TEST_BUN_STARTUP", "ok")
			target := Target(name)
			packageFile := filepath.Join(Dir(), "package.json")
			lock := filepath.Join(Dir(), "bun.lock")
			const oldPackage = `{"name":"platform-fixture","version":"1.0.0","main":"index.js"}`
			oldSpec := name + "@1.0.0"
			if test.updating {
				oldSpec = test.spec
			}
			write := func(file, body string) {
				t.Helper()
				if err := os.WriteFile(file, []byte(body), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if test.replacing {
				writePlatformManifest(t, target, oldPackage)
				write(packageFile, `{"dependencies":{"`+name+`":"`+oldSpec+`"}}`)
				write(lock, "prior lock")
				writeList(t, `{"plugins":[{"spec":"`+oldSpec+`","off":true}]}`)
			}
			_, arch := nodePlatform(runtime.GOOS, runtime.GOARCH)
			orig := bunCommand
			defer func() { bunCommand = orig }()
			var calls []string
			bunCommand = func(ctx context.Context, bun, dir string, args ...string) *exec.Cmd {
				calls = append(calls, strings.Join(args, " "))
				switch args[0] {
				case "add", "update":
					writePlatformManifest(t, target, `{"name":"platform-fixture","main":"index.js","version":"2.0.0","cpu":["!`+arch+`"]}`)
					write(packageFile, `{"dependencies":{"`+name+`":"`+test.spec+`"}}`)
					write(lock, "rejected lock")
				case "install":
					writePlatformManifest(t, target, oldPackage)
				default:
					t.Fatalf("unexpected Bun args %q", args)
				}
				return command(ctx, self, "--version")
			}
			if test.updating {
				_, err = runBun(context.Background(), self, "update", "--ignore-scripts", name)
			} else {
				_, err = AddExact(context.Background(), test.spec)
			}
			if err == nil || !strings.Contains(err.Error(), "cpu [!"+arch+"]") {
				t.Fatalf("incompatible install: %v", err)
			}
			deps, err := pkgDeps()
			if err != nil {
				t.Fatal(err)
			}
			rows := Load().Plugins
			if test.replacing {
				if len(rows) != 1 || rows[0].Spec != oldSpec || !rows[0].Off || deps[name] != oldSpec || Installed(name) != "1.0.0" {
					t.Fatalf("replacement altered previous state: rows %+v, deps %+v, installed %s", rows, deps, Installed(name))
				}
				if data, err := os.ReadFile(lock); err != nil || string(data) != "prior lock" || len(calls) != 2 || calls[1] != "install --ignore-scripts --frozen-lockfile" {
					t.Fatalf("replacement recovery: lock %q (%v), calls %q", data, err, calls)
				}
				return
			}
			if len(rows) != 0 || len(deps) != 0 || len(calls) != 1 || !strings.Contains(calls[0], "--ignore-scripts") {
				t.Fatalf("rejected install: rows %+v, deps %+v, calls %q", rows, deps, calls)
			}
			for _, file := range []string{target, lock} {
				if _, err := os.Stat(file); !errors.Is(err, fs.ErrNotExist) {
					t.Errorf("rejected install left %s: %v", file, err)
				}
			}
		})
	}
}
