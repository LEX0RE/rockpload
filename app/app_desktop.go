//go:build !android && !ios

package app

import (
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/LEX0RE/rockpload/app/constant"
	"github.com/LEX0RE/rockpload/app/tools/logger"
	"github.com/LEX0RE/rockpload/app/tools/notify"
	"github.com/LEX0RE/rockpload/app/tools/usererr"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/driver/desktop"
	"github.com/emersion/go-autostart"
	"github.com/gofrs/flock"
)

func (a *App) configureSystemTray() {
	logger.FuncDebug()

	if desk, ok := a.app.(desktop.App); ok {
		menu := fyne.NewMenu("Rockpload",
			fyne.NewMenuItem("Open", func() {
				a.windowHidden = false
				a.window.Show()
			}),
			fyne.NewMenuItem("Notifications", func() {
				a.windowHidden = false
				a.window.Show()

				if a.gui != nil {
					a.gui.ShowNotifications()
				}
			}),
		)

		desk.SetSystemTrayMenu(menu)
	}
}

func (a *App) configureApp() {
	logger.FuncDebug()
}

func (a *App) canRunInTray() bool {
	logger.FuncDebug()

	return true
}

func (a *App) supportsLocalStatsAPI() bool {
	logger.FuncDebug()

	return true
}

func (a *App) startPlatformManagers() {
	logger.FuncDebug()

	a.rlSupervisor.Start()
}

func (a *App) createDuplicateLock() bool {
	logger.FuncDebug()

	lock := flock.New(constant.Paths.AppLock)
	gotLocked, err := lock.TryLock()
	if err != nil {
		logger.Rlogger.Error("Failed to create the lock file", slog.String("Path", constant.Paths.AppLock), slog.Any("err", err))
		a.notifier.Post(notify.Warning("Startup", usererr.New(usererr.CodeAppLock, "Lock file unavailable",
			"Rockpload could not create its lock file, so it can't stop itself from being opened twice.",
			"Check that the folder "+filepath.Dir(constant.Paths.AppLock)+" is writable. Until then, avoid opening Rockpload twice: replays could be uploaded twice.", err),
			notify.DisplayBanner))

		a.duplicateLock = noLock{}
		return true
	}

	a.duplicateLock = lock
	return gotLocked
}

type noLock struct{}

func (noLock) Unlock() error {
	return nil
}

func (a *App) SetAutoStart(value bool) {
	logger.FuncDebug()

	execPath, err := os.Executable()
	if err != nil {
		logger.Rlogger.Error("Failed to get executable path for autostart:", slog.Any("err", err))
		a.reportAutoStart(err)
		return
	}

	asapp := &autostart.App{
		Name:        "lexore-rockpload",
		DisplayName: "Rockpload",
		Exec:        []string{execPath},
	}

	if value {
		err = asapp.Enable()
	} else {
		err = asapp.Disable()
	}

	if err != nil && !os.IsNotExist(err) {
		logger.Rlogger.Error("Failed to enable autostart:", slog.Any("err", err))
		a.reportAutoStart(err)
	}
}

func (a *App) reportAutoStart(err error) {
	logger.FuncDebug()

	a.notifier.Post(notify.Warning("Start with system", usererr.New(usererr.CodeAutoStart, "Start with system not changed",
		"Rockpload could not change whether it starts with your computer.",
		"Try again from Behavior Settings. On Linux, the ~/.config/autostart folder must be writable; on Windows, an antivirus may block it.", err),
		notify.DisplayBanner))
}

func (a *App) restart() {
	logger.FuncDebug()

	a.Close()

	cmd := exec.Command(os.Args[0], os.Args[1:]...)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	cmd.Stdin = os.Stdin

	err := cmd.Start()
	if err != nil {
		logger.Rlogger.Error("restart failed", slog.Any("err", err))
	}

	os.Exit(0)
}
