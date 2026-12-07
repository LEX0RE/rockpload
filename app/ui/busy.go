package ui

import (
	"github.com/LEX0RE/rockpload/app/tools/logger"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/widget"
)

func runBusy(btn *widget.Button, busyText string, work func() error, onDone func(err error)) {
	logger.FuncDebug()

	text, icon := btn.Text, btn.Icon

	btn.Disable()
	btn.SetText(busyText)

	go func() {
		err := work()

		fyne.Do(func() {
			btn.SetText(text)
			btn.SetIcon(icon)
			btn.Enable()

			if onDone != nil {
				onDone(err)
			}
		})
	}()
}
