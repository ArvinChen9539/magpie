package daemon

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/testenv"
)

func TestLaunchdWaitsForBootout(t *testing.T) {
	manager := launchd{}
	for _, operation := range []string{"install", "restart", "mended start", "uninstall", "stop", "timeout", "bootout failure", "bootstrap failure"} {
		t.Run(operation, func(t *testing.T) {
			testenv.SetHome(t, t.TempDir())
			if err := os.MkdirAll(filepath.Dir(manager.file()), 0o700); err != nil {
				t.Fatal(err)
			}
			write(t, manager.file(), oldProcessType)
			oldCtl, oldPoll, oldWait := launchctl, launchdPoll, launchdUnloadWait
			t.Cleanup(func() { launchctl, launchdPoll, launchdUnloadWait = oldCtl, oldPoll, oldWait })
			launchdPoll, launchdUnloadWait = time.Millisecond, time.Second
			if operation == "timeout" {
				launchdUnloadWait = 0
			}
			var bootedOut, removed, loaded bool
			var polls, bootstraps int
			lookupError := errors.New("not loaded")
			unloadError := errors.New("could not boot out")
			bootstrapError := errors.New("could not bootstrap")
			launchctl = func(args ...string) (string, error) {
				switch args[0] {
				case "print":
					if bootedOut && !loaded {
						polls++
						if polls >= 3 {
							removed = true
							return "Could not find service", lookupError
						}
					}
				case "bootout":
					if operation == "bootout failure" {
						return "Boot-out failed", unloadError
					}
					bootedOut = true
				case "bootstrap":
					if !removed {
						t.Fatal("bootstrap ran while the old service was still loaded")
					}
					bootstraps++
					if operation == "bootstrap failure" {
						return "Bootstrap failed: 13: Permission denied", bootstrapError
					}
					if bootstraps == 1 {
						return "Bootstrap failed: 5: Input/output error", bootstrapError
					}
					loaded = true
				default:
					t.Fatalf("unexpected launchctl call %v", args)
				}
				return "state = running", nil
			}
			var err error
			switch operation {
			case "install":
				err = manager.install("/opt/magpie", []string{"serve"}, nil)
			case "mended start":
				err = manager.start()
			case "uninstall":
				err = manager.uninstall()
			case "stop":
				err = manager.stop()
			default:
				err = manager.restart()
			}
			switch operation {
			case "timeout":
				if err == nil || !strings.Contains(err.Error(), "service still loaded") || bootstraps != 0 {
					t.Fatalf("timeout returned %v after %d bootstrap attempts", err, bootstraps)
				}
			case "bootout failure":
				if !errors.Is(err, unloadError) || bootstraps != 0 {
					t.Fatalf("failed bootout returned %v after %d bootstrap attempts", err, bootstraps)
				}
			case "bootstrap failure":
				if !errors.Is(err, bootstrapError) || bootstraps != 1 {
					t.Fatalf("permanent bootstrap failure returned %v after %d attempts", err, bootstraps)
				}
			case "uninstall", "stop":
				if err != nil || !removed || bootstraps != 0 {
					t.Fatalf("%s returned %v with removed=%t and %d bootstrap attempts", operation, err, removed, bootstraps)
				}
			default:
				if err != nil || !loaded || bootstraps != 2 {
					t.Fatalf("%s returned %v with loaded=%t after %d bootstrap attempts", operation, err, loaded, bootstraps)
				}
			}
		})
	}
}
