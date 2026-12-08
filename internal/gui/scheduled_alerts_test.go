package gui

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/proc"
	"github.com/yetone/magpie/internal/settings"
	"github.com/yetone/magpie/internal/testenv"
)

func TestWebBackendSendsDailySummary(t *testing.T) {
	const child = "MAGPIE_TEST_WEB_DAILY_SUMMARY"
	if os.Getenv(child) == "" {
		exe, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
		defer cancel()
		cmd := proc.CommandContext(ctx, exe, "-test.run=^TestWebBackendSendsDailySummary$")
		cmd.Env = append(os.Environ(), child+"=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("headless daily summary: %v\n%s", err, out)
		}
		return
	}
	testenv.SetHome(t, t.TempDir())
	testenv.Offline()
	t.Setenv("MAGPIE_ADDR", "127.0.0.1:0")
	var pushes atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		pushes.Add(1)
		w.Write([]byte(`{"code":200,"message":"success"}`))
	}))
	defer server.Close()
	s := settings.Load()
	s.BarkServer, s.BarkKey = server.URL, "fixture-bark-key"
	s.BarkDaily = time.Now().UTC().Format("15:04")
	s.SetClockZone(settings.ClockBarkDaily, "UTC")
	if err := settings.Save(s); err != nil {
		t.Fatal(err)
	}
	barkDailyEvery = 10 * time.Millisecond
	web, err := StartWeb("127.0.0.1:0", "test")
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		web.Close()
		reaching.done.Wait()
	}()
	mark := filepath.Join(settings.Dir(), "bark-daily.json")
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(mark); err == nil && pushes.Load() == 1 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("StartWeb sent %d pushes with no successful daily mark", pushes.Load())
}

func TestDailySummaryDeduplicatesOverlappingModes(t *testing.T) {
	path := filepath.Join(t.TempDir(), "bark-daily.json")
	desktop, web := &barkDaily{path: path}, &barkDaily{path: path}
	s := settings.Settings{BarkKey: "fixture-key", BarkDaily: "21:00", ClockZones: map[string]string{settings.ClockBarkDaily: "Asia/Shanghai"}}
	now := time.Date(2026, 11, 11, 13, 0, 0, 0, time.UTC)
	build := func() (string, string) { return "title", "body" }
	var duplicates int
	duplicate := func(string, string) error { duplicates++; return nil }
	if !desktop.step(now.AddDate(0, 0, -1), s, build, duplicate) {
		t.Fatal("desktop failed to send the previous day")
	}
	if !web.step(now, s, build, func(string, string) error {
		if desktop.step(now, s, build, duplicate) {
			t.Fatal("desktop sent during the web push")
		}
		return nil
	}) {
		t.Fatal("web failed to send the current day")
	}
	if desktop.step(now, s, build, duplicate) || duplicates != 1 {
		t.Fatal("desktop sent after web marked the day as sent")
	}
}

func TestScheduledAlertsPassOwnershipBetweenModes(t *testing.T) {
	dir := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var active atomic.Int32
	started := make(chan string, 4)
	start := func(name string, desktop bool) func() {
		modeCtx, stop := context.WithCancel(ctx)
		done := make(chan struct{})
		go func() {
			defer close(done)
			runScheduledAlerts(modeCtx, dir, time.Millisecond, desktop, func() bool { return true }, func(ctx context.Context) {
				if active.Add(1) != 1 {
					t.Error("desktop and web ran scheduled alerts at the same time")
				}
				defer active.Add(-1)
				select {
				case started <- name:
				case <-ctx.Done():
				}
				<-ctx.Done()
			})
		}()
		finish := func() {
			stop()
			<-done
		}
		t.Cleanup(finish)
		return finish
	}
	await := func(want string) {
		t.Helper()
		select {
		case got := <-started:
			if got != want {
				t.Fatalf("%s acquired ownership, want %s", got, want)
			}
		case <-ctx.Done():
			t.Fatalf("%s did not acquire scheduled-alert ownership", want)
		}
	}
	start("web", false)
	await("web")
	stopDesktop := start("desktop", true)
	await("desktop")
	stopDesktop()
	await("web")
}
