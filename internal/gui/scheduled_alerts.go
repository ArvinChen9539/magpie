package gui

import (
	"context"
	"path/filepath"
	"sync"
	"time"

	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/settings"
)

func startWebAlerts() {
	wake := make(chan struct{}, 1)
	onAlerts = func() {
		select {
		case wake <- struct{}{}:
		default:
		}
	}
	keepScheduledAlerts(wake, false, func(_, title, body string) {
		alertPush(title, body)
	})
}

func keepScheduledAlerts(wake <-chan struct{}, desktop bool, send func(kind, title, body string)) {
	dir := settings.Dir()
	keepReaching(func(ctx context.Context) {
		runScheduledAlerts(ctx, dir, time.Minute, desktop, func() bool { return len(channels(settings.Load())) > 0 }, func(ctx context.Context) {
			var watchers sync.WaitGroup
			watchers.Go(func() {
				provider.WatchSignIns(ctx, func(alert provider.SignInAlert) {
					title, body := signInText(trayLang(settings.Shared().Lang, systemLang), alert, time.Now())
					send(signInKind(alert.Provider), title, body)
				})
			})
			watchers.Go(func() {
				provider.WatchQuotas(ctx, wake, func(alert provider.QuotaAlert) {
					s := settings.Load()
					title, body := alertText(trayLang(s.Lang, systemLang), alert, s.BalanceAlert, s.QuotaLeft, time.Now())
					send("magpie-alert-", title, body)
				})
			})
			watchers.Wait()
		})
	})
}

func runScheduledAlerts(ctx context.Context, dir string, every time.Duration, desktop bool, channelsReady func() bool, run func(context.Context)) {
	shared := filepath.Join(dir, "scheduled-alerts.lock")
	native := filepath.Join(dir, "desktop-alerts.lock")
	if desktop {
		watchScheduledAlerts(ctx, native, every, func() bool { return true }, func(ctx context.Context) {
			watchScheduledAlerts(ctx, shared, every, func() bool { return true }, run)
		})
		return
	}
	watchScheduledAlerts(ctx, shared, every, func() bool {
		if !channelsReady() {
			return false
		}
		unlock, held := tryAlertLock(native)
		if held {
			unlock()
		}
		return held
	}, run)
}

func watchScheduledAlerts(ctx context.Context, path string, every time.Duration, enabled func() bool, run func(context.Context)) {
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	var stop func()
	defer func() {
		if stop != nil {
			stop()
		}
	}()
	for ctx.Err() == nil {
		if !enabled() {
			if stop != nil {
				stop()
				stop = nil
			}
		} else if stop == nil {
			if unlock, held := tryAlertLock(path); held {
				runCtx, cancel := context.WithCancel(ctx)
				done := make(chan struct{})
				go func() {
					defer close(done)
					run(runCtx)
				}()
				stop = func() {
					cancel()
					<-done
					unlock()
				}
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
