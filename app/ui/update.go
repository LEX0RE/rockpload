package ui

import (
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/LEX0RE/rockpload/app/tools/logger"
	"github.com/LEX0RE/rockpload/app/tools/usererr"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
)

const (
	updateProgressRefreshInterval = 100 * time.Millisecond
	unverifiedInstallDelay        = 3
)

var countdownTick = time.Second

type UpdateApplier func(onProgress func(downloaded int64, total int64), allowInvalidChecksum bool) error

type UpdatePopup struct {
	*Popup

	apply     UpdateApplier
	onApplied func()
	onLater   func()

	busy bool

	description      *widget.Label
	status           *widget.Label
	progress         *widget.ProgressBar
	progressInfinite *widget.ProgressBarInfinite
	buttons          *fyne.Container
	btnUpdate        *widget.Button

	// Only available after a failed checksum, see showFailure
	checksumError  *widget.RichText
	detailsWord    *hoverWord
	details        *fyne.Container
	detailsText    *widget.Label
	unverifiedLink *widget.Hyperlink
}

func NewUpdatePopup(p *Popup, newVersion string, source string, apply UpdateApplier, onApplied func(), onLater func()) *UpdatePopup {
	logger.FuncDebug()

	versionInfo := ""
	if newVersion != "" {
		versionInfo = " (v" + newVersion + ")"
	}

	sourceInfo := ""
	if source != "" {
		sourceInfo = " from " + source
	}

	up := &UpdatePopup{Popup: p, apply: apply, onApplied: onApplied, onLater: onLater}

	up.onClosed = func() {
		if !up.busy {
			up.later()
		}
	}

	up.description = widget.NewLabel("A new update" + versionInfo + " is ready to be installed" + sourceInfo)
	up.description.Wrapping = fyne.TextWrapWord

	up.status = widget.NewLabel("")
	up.status.Wrapping = fyne.TextWrapWord
	up.status.Hide()

	up.progress = widget.NewProgressBar()
	up.progress.Hide()

	up.progressInfinite = widget.NewProgressBarInfinite()
	up.progressInfinite.Stop()
	up.progressInfinite.Hide()

	btnLater := widget.NewButton("Later", up.later)

	up.btnUpdate = widget.NewButtonWithIcon("Update now", theme.ConfirmIcon(), up.startUpdate)
	up.btnUpdate.Importance = widget.HighImportance

	up.detailsText = widget.NewLabel("")
	up.detailsText.Wrapping = fyne.TextWrapBreak
	up.detailsText.TextStyle = fyne.TextStyle{Monospace: true}
	up.detailsText.SizeName = theme.SizeNameCaptionText

	up.unverifiedLink = newTextLink("Install anyway", up.confirmUnverified)

	up.details = container.NewVBox(up.detailsText, container.NewCenter(up.unverifiedLink))
	up.details.Hide()

	up.detailsWord = newHoverWord("Details", up.toggleDetails)

	up.checksumError = widget.NewRichText()
	up.checksumError.Wrapping = fyne.TextWrapWord
	up.checksumError.Hide()

	up.buttons = container.NewVBox(
		container.NewCenter(container.NewHBox(btnLater, up.btnUpdate)),
		up.details,
	)

	content := container.NewVBox(
		up.description,
		up.status,
		up.checksumError,
		container.NewStack(up.progress, up.progressInfinite),
		layout.NewSpacer(),
		up.buttons,
	)

	up.popup.Resize(fyne.NewSize(450, 200))

	up.SetContent(content)

	return up
}

func (up *UpdatePopup) later() {
	logger.FuncDebug()

	up.Hide()

	if up.onLater != nil {
		up.onLater()
	}
}

func (up *UpdatePopup) startUpdate() {
	logger.FuncDebug()

	up.runUpdate(false)
}

func newTextLink(text string, onTapped func()) *widget.Hyperlink {
	link := widget.NewHyperlink(text, nil)
	link.SizeName = theme.SizeNameCaptionText
	link.OnTapped = onTapped

	return link
}

func (up *UpdatePopup) toggleDetails() {
	logger.FuncDebug()

	if up.details.Visible() {
		up.details.Hide()
	} else {
		up.details.Show()
	}
}

func (up *UpdatePopup) showChecksumError(err error) {
	logger.FuncDebug()

	up.details.Hide()

	var explained *usererr.Error
	if !errors.As(err, &explained) || explained.Code != usererr.CodeUpdateChecksum {
		return
	}

	up.detailsText.SetText(usererr.Details(explained.Err))
	up.detailsWord.MouseOut()
	up.checksumError.Segments = errorTextWithWord(up.status.Text, up.detailsWord, up.description.Size().Width)
	up.checksumError.Refresh()

	up.status.Hide()
	up.checksumError.Show()
}

func (up *UpdatePopup) confirmUnverified() {
	logger.FuncDebug()

	warning := widget.NewLabel("This file does NOT match the one that was published.")
	warning.Importance = widget.DangerImportance
	warning.TextStyle = fyne.TextStyle{Bold: true}
	warning.Wrapping = fyne.TextWrapWord

	details := widget.NewLabel("It may be damaged, and Rockpload may not start anymore. It may also have been modified by someone else, " +
		"and could harm your computer or steal your accounts.\n\n" +
		"The safe choice is to cancel and try again later. If you continue, you do it at your own risk.")
	details.Wrapping = fyne.TextWrapWord

	var confirm *dialog.CustomDialog

	btnCancel := widget.NewButton("Cancel", func() { confirm.Hide() })
	btnCancel.Importance = widget.HighImportance

	btnInstall := widget.NewButton("Install unverified file", func() {
		confirm.Hide()
		up.runUpdate(true)
	})
	btnInstall.Importance = widget.DangerImportance
	btnInstall.Disable()

	stopCountdown := func() {}

	accept := widget.NewCheck("I understand the risk", func(checked bool) {
		stopCountdown()

		if checked {
			stopCountdown = enableAfterCountdown(btnInstall, unverifiedInstallDelay)
		}
	})

	confirm = dialog.NewCustomWithoutButtons("Install an unverified update?", container.NewVBox(warning, details, accept), up.parentWindow)
	confirm.SetButtons([]fyne.CanvasObject{btnCancel, btnInstall})
	confirm.SetOnClosed(func() { stopCountdown() })
	confirm.Resize(fyne.NewSize(500, 320))
	confirm.Show()
}

// enableAfterCountdown enables the button after some seconds, shown in its text.
// The returned function cancels it and disables the button again.
func enableAfterCountdown(btn *widget.Button, seconds int) (stop func()) {
	logger.FuncDebug()

	text := btn.Text
	stopped := false

	var step func(remaining int)
	step = func(remaining int) {
		if stopped {
			return
		}

		if remaining == 0 {
			btn.SetText(text)
			btn.Enable()
			return
		}

		btn.SetText(fmt.Sprintf("%s (%d)", text, remaining))
		time.AfterFunc(countdownTick, func() {
			fyne.Do(func() { step(remaining - 1) })
		})
	}
	step(seconds)

	return func() {
		stopped = true
		btn.SetText(text)
		btn.Disable()
	}
}

func (up *UpdatePopup) runUpdate(allowInvalidChecksum bool) {
	logger.FuncDebug()

	if up.busy {
		return
	}

	up.busy = true
	up.buttons.Hide()
	up.setStatus("Downloading update...", widget.MediumImportance)
	up.showProgress(-1, -1)

	go func() {
		err := up.safeApply(allowInvalidChecksum)

		fyne.Do(func() {
			if err != nil {
				logger.Rlogger.Error("Update failed", slog.Any("err", err))
				up.showFailure(err)
				return
			}

			up.setStatus("Update installed, restarting...", widget.SuccessImportance)
			up.showProgress(-1, -1)
			up.onApplied()
		})
	}()
}

func (up *UpdatePopup) safeApply(allowInvalidChecksum bool) (err error) {
	logger.FuncDebug()

	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("unexpected error: %v", r)
		}
	}()

	return up.apply(up.throttledProgress(), allowInvalidChecksum)
}

func (up *UpdatePopup) throttledProgress() func(downloaded int64, total int64) {
	logger.FuncDebug()

	var mu sync.Mutex
	var lastRefresh time.Time

	return func(downloaded int64, total int64) {
		mu.Lock()
		done := total > 0 && downloaded >= total
		if !done && time.Since(lastRefresh) < updateProgressRefreshInterval {
			mu.Unlock()
			return
		}
		lastRefresh = time.Now()
		mu.Unlock()

		fyne.Do(func() {
			if !up.busy {
				return
			}

			if done {
				up.setStatus("Installing update...", widget.MediumImportance)
				up.showProgress(-1, -1)
				return
			}

			if total > 0 {
				up.setStatus(fmt.Sprintf("Downloading update... %s / %s", formatMegabytes(downloaded), formatMegabytes(total)), widget.MediumImportance)
			} else {
				up.setStatus("Downloading update... "+formatMegabytes(downloaded), widget.MediumImportance)
			}

			up.showProgress(downloaded, total)
		})
	}
}

func (up *UpdatePopup) showFailure(err error) {
	logger.FuncDebug()

	up.busy = false
	up.hideProgress()
	up.setStatus("Update failed: "+failureText(err), widget.DangerImportance)

	up.btnUpdate.SetText("Retry")
	up.btnUpdate.SetIcon(theme.ViewRefreshIcon())
	up.showChecksumError(err)
	up.buttons.Show()
}

func failureText(err error) string {
	logger.FuncDebug()

	if explained, ok := errors.AsType[*usererr.Error](err); ok {
		return explained.Message + " " + explained.Fix
	}

	return err.Error()
}

func (up *UpdatePopup) setStatus(text string, importance widget.Importance) {
	logger.FuncDebug()

	logger.FuncDebug()

	up.checksumError.Hide()
	up.status.Importance = importance
	up.status.SetText(text)
	up.status.Show()
}

func (up *UpdatePopup) showProgress(downloaded int64, total int64) {
	logger.FuncDebug()

	logger.FuncDebug()

	if total <= 0 {
		up.progress.Hide()
		if !up.progressInfinite.Running() {
			up.progressInfinite.Start()
		}
		up.progressInfinite.Show()
		return
	}

	up.progressInfinite.Stop()
	up.progressInfinite.Hide()
	up.progress.SetValue(float64(downloaded) / float64(total))
	up.progress.Show()
}

func (up *UpdatePopup) hideProgress() {
	logger.FuncDebug()

	logger.FuncDebug()

	up.progressInfinite.Stop()
	up.progressInfinite.Hide()
	up.progress.Hide()
}

func formatMegabytes(bytes int64) string {
	return fmt.Sprintf("%.1f MB", float64(bytes)/(1024*1024))
}
