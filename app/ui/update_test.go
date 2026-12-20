package ui

import (
	"errors"
	"log/slog"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/widget"

	"github.com/LEX0RE/rockpload/app/tools/logger"
	"github.com/LEX0RE/rockpload/app/tools/usererr"
)

func newTestUpdatePopup(t *testing.T, failure error) (*UpdatePopup, fyne.Window, chan bool) {
	t.Helper()

	previousLogger := logger.Rlogger
	t.Cleanup(func() { logger.Rlogger = previousLogger })
	logger.Rlogger = slog.New(slog.DiscardHandler)

	test.NewTempApp(t)
	window := test.NewTempWindow(t, widget.NewLabel(""))
	window.Resize(fyne.NewSize(700, 450))

	calls := make(chan bool, 1)
	apply := func(_ func(int64, int64), allowInvalidChecksum bool) error {
		calls <- allowInvalidChecksum
		return failure
	}

	up := NewUpdatePopup(NewPopup("New Update!", window, nil, nil), "2.0.0", "GitHub", apply, func() {}, func() {})
	up.Show()

	return up, window, calls
}

// relayout does what the real driver does on every frame
func relayout(up *UpdatePopup) {
	for range 3 {
		up.popup.Content.Refresh()
		up.popup.Refresh()
	}
}

func setCountdownTick(t *testing.T, tick time.Duration) {
	t.Helper()

	previous := countdownTick
	t.Cleanup(func() { countdownTick = previous })
	countdownTick = tick
}

func waitEnabled(t *testing.T, btn *widget.Button) {
	t.Helper()

	for deadline := time.Now().Add(5 * time.Second); btn.Disabled(); time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the button was never enabled")
		}
	}
}

func runAndWaitFailure(t *testing.T, up *UpdatePopup, calls chan bool, start func()) bool {
	t.Helper()

	start()
	allowed := <-calls

	for deadline := time.Now().Add(5 * time.Second); !up.buttons.Visible(); time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the failure was never shown")
		}
	}

	return allowed
}

func findInOverlay[T fyne.CanvasObject](t *testing.T, window fyne.Window, match func(T) bool) T {
	t.Helper()

	for _, object := range test.LaidOutObjects(window.Canvas().Overlays().Top()) {
		if found, ok := object.(T); ok && match(found) {
			return found
		}
	}

	t.Fatal("widget not found in the dialog")
	panic("unreachable")
}

func TestUnverifiedInstallNeedsExplicitApproval(t *testing.T) {
	up, window, calls := newTestUpdatePopup(t, usererr.New(usererr.CodeUpdateChecksum, "title", "message", "fix", errors.New("expected a, got b")))

	if up.checksumError.Visible() || up.details.Visible() {
		t.Fatal("details offered before any failure")
	}
	if runAndWaitFailure(t, up, calls, func() { test.Tap(up.btnUpdate) }) {
		t.Fatal("a normal update allowed an invalid checksum")
	}
	if !up.checksumError.Visible() || up.status.Visible() || up.details.Visible() {
		t.Fatal("a failed checksum must offer the details, closed")
	}

	relayout(up)
	word := fyne.CurrentApp().Driver().AbsolutePositionForObject(up.detailsWord)
	afterWord := word.AddXY(up.detailsWord.MinSize().Width+10, 5)

	test.MoveMouse(window.Canvas(), afterWord)
	test.TapCanvas(window.Canvas(), afterWord)
	if up.detailsWord.hovered || up.details.Visible() {
		t.Fatal("the empty space after the word reacts to the mouse")
	}

	normalColor := up.detailsWord.text.Color
	test.MoveMouse(window.Canvas(), word.AddXY(5, 5))
	if !up.detailsWord.hovered || up.detailsWord.text.Color == normalColor {
		t.Error("the word does not change color when the mouse is over it")
	}

	test.TapCanvas(window.Canvas(), word.AddXY(5, 5))
	if !up.details.Visible() || up.detailsText.Text != "expected a, got b" {
		t.Fatalf("details not shown, text = %q", up.detailsText.Text)
	}

	up.unverifiedLink.OnTapped()
	install := findInOverlay(t, window, func(b *widget.Button) bool { return b.Text == "Install unverified file" })
	accept := findInOverlay(t, window, func(*widget.Check) bool { return true })

	if !install.Disabled() {
		t.Fatal("install enabled before accepting the risk")
	}
	test.Tap(install)
	if len(calls) != 0 {
		t.Fatal("disabled button started the install")
	}

	setCountdownTick(t, 10*time.Millisecond)
	accept.SetChecked(true)
	if !install.Disabled() || install.Text != "Install unverified file (3)" {
		t.Fatalf("no countdown after accepting the risk, text = %q", install.Text)
	}
	waitEnabled(t, install)

	if !runAndWaitFailure(t, up, calls, func() { test.Tap(install) }) {
		t.Error("accepting the risk did not allow the invalid checksum")
	}

	if runAndWaitFailure(t, up, calls, func() { test.Tap(up.btnUpdate) }) {
		t.Error("Retry kept allowing an invalid checksum")
	}
	if up.details.Visible() {
		t.Error("details still open after a new failure")
	}
}

func TestUnverifiedInstallHiddenForOtherFailures(t *testing.T) {
	up, _, calls := newTestUpdatePopup(t, errors.New("download failed"))

	runAndWaitFailure(t, up, calls, func() { test.Tap(up.btnUpdate) })
	if up.checksumError.Visible() || up.details.Visible() {
		t.Error("unverified install offered for an unrelated failure")
	}
}

func TestEnableAfterCountdownStops(t *testing.T) {
	test.NewTempApp(t)
	setCountdownTick(t, 5*time.Millisecond)

	cancelled, finished := widget.NewButton("Install", nil), widget.NewButton("Install", nil)
	cancelled.Disable()
	finished.Disable()

	stop := enableAfterCountdown(cancelled, 3)
	stop()
	if cancelled.Text != "Install" {
		t.Errorf("text = %q after the cancel, want %q", cancelled.Text, "Install")
	}

	// Started later with more steps, so the cancelled one had the time to finish
	stopFinished := enableAfterCountdown(finished, 5)
	waitEnabled(t, finished)

	if !cancelled.Disabled() {
		t.Error("a cancelled countdown enabled the button")
	}

	stopFinished()
	if !finished.Disabled() {
		t.Error("the button stays enabled after the approval was removed")
	}
}
