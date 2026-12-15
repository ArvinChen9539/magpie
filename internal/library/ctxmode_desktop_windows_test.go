package library

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/yetone/magpie/internal/agent"
)

func TestCtxModeWindowsDesktopCLIs(t *testing.T) {
	var run func(string, []string) (string, error)
	home, ran := ctxHome(t, CtxModeNode, func(name string, args []string) (string, error) {
		if name == "opencode-cli" {
			name = "opencode"
		}
		return run(name, args)
	})
	run = ctxAgentsDo(t, home)
	t.Setenv("PATH", t.TempDir())
	local := filepath.Join(home, "AppData", "Local")
	roaming := filepath.Join(home, "AppData", "Roaming")
	t.Setenv("LOCALAPPDATA", local)
	t.Setenv("APPDATA", roaming)
	arch := "x64"
	if runtime.GOARCH == "arm64" {
		arch = "arm64"
	}
	codexBin := filepath.Join(local, "OpenAI", "Codex", "bin", "f71a721e0e6193a9", "codex.exe")
	openCodeRoot := filepath.Join(roaming, "ai.opencode.desktop", "cli")
	openCodeBin := filepath.Join(openCodeRoot, "2.10.0-"+arch, "opencode-cli.exe")
	bundled := filepath.Join(local, "Programs", "@opencode-aidesktop", "resources", "opencode-cli.exe")
	write(t, bundled, "MZ")
	for _, bin := range []string{
		codexBin,
		openCodeBin,
		filepath.Join(openCodeRoot, "2.9.0-"+arch, "opencode-cli.exe"),
		filepath.Join(openCodeRoot, "2.11.0-"+arch, "opencode.exe"),
		filepath.Join(openCodeRoot, "9.0.0-ia32", "opencode-cli.exe"),
	} {
		write(t, bin, "MZ")
	}
	codex := &agent.Agent{ID: "codex", Name: "Codex", Bin: "codex", Dir: filepath.Join(home, ".codex")}
	openCode := &agent.Agent{ID: "opencode", Name: "OpenCode", Bin: "opencode", Dir: filepath.Join(home, ".config", "opencode")}
	previousDetected, previousStoreBin := detected, ctxCodexStoreBin
	t.Cleanup(func() { detected, ctxCodexStoreBin = previousDetected, previousStoreBin })
	detected = func() []*agent.Agent { return []*agent.Agent{codex, openCode} }
	ctxCodexStoreBin = func() string { return "" }

	for _, item := range []struct {
		id, bin string
	}{{"codex", codexBin}, {"opencode", openCodeBin}, {"opencode", bundled}} {
		t.Run(item.id, func(t *testing.T) {
			if item.bin == bundled {
				if err := os.Rename(openCodeRoot, openCodeRoot+"-disabled"); err != nil {
					t.Fatal(err)
				}
			}
			if row, listed := ctxAgentOf(ReadCtxMode(), item.id); !listed || row.NoCLI {
				t.Fatal("agent missing without a CLI on PATH")
			}
			original := ctxRun
			t.Cleanup(func() { ctxRun = original })
			ctxRun = func(bin string, env []string, args ...string) (string, error) {
				if bin != item.bin {
					t.Fatalf("ran %q, want %q", bin, item.bin)
				}
				return original(bin, env, args...)
			}
			*ran = nil
			for _, on := range []bool{true, false} {
				view, err := SetCtxMode(item.id, on)
				if err != nil {
					t.Fatal(err)
				}
				if row, listed := ctxAgentOf(view, item.id); !listed || row.On != on || row.Err != "" {
					t.Fatalf("after switching to %t, row = %+v, listed = %t", on, row, listed)
				}
			}
			if len(*ran) < 2 {
				t.Fatalf("plugin commands = %v", *ran)
			}
		})
	}
}
