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
	up, window, calls := newTestUpdatePopup(t, usererr.New(usererr.CodeUpdateChecksum, "title", "message", "fix", nil))

	if up.btnUnverified.Visible() {
		t.Fatal("unverified install offered before any failure")
	}
	if runAndWaitFailure(t, up, calls, func() { test.Tap(up.btnUpdate) }) {
		t.Fatal("a normal update allowed an invalid checksum")
	}
	if !up.btnUnverified.Visible() {
		t.Fatal("unverified install not offered after a failed checksum")
	}

	test.Tap(up.btnUnverified)
	install := findInOverlay(t, window, func(b *widget.Button) bool { return b.Text == "Install unverified file" })
	accept := findInOverlay(t, window, func(*widget.Check) bool { return true })

	if !install.Disabled() {
		t.Fatal("install enabled before accepting the risk")
	}
	test.Tap(install)
	if len(calls) != 0 {
		t.Fatal("disabled button started the install")
	}

	accept.SetChecked(true)
	if !runAndWaitFailure(t, up, calls, func() { test.Tap(install) }) {
		t.Error("accepting the risk did not allow the invalid checksum")
	}

	if runAndWaitFailure(t, up, calls, func() { test.Tap(up.btnUpdate) }) {
		t.Error("Retry kept allowing an invalid checksum")
	}
}

func TestUnverifiedInstallHiddenForOtherFailures(t *testing.T) {
	up, _, calls := newTestUpdatePopup(t, errors.New("download failed"))

	runAndWaitFailure(t, up, calls, func() { test.Tap(up.btnUpdate) })
	if up.btnUnverified.Visible() {
		t.Error("unverified install offered for an unrelated failure")
	}
}
