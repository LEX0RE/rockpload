package ui

import (
	_ "embed"
	"fmt"
	"image/color"
	"strconv"
	"strings"

	"github.com/LEX0RE/rockpload/app/tools"
	"github.com/LEX0RE/rockpload/app/tools/logger"
	"github.com/LEX0RE/rockpload/app/tools/notify"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
)

//go:embed icons/bell.svg
var bellSVG []byte

var bellIcon = theme.NewThemedResource(fyne.NewStaticResource("bell.svg", bellSVG))

const (
	notificationTimeFormat = "2006-01-02 15:04:05"
	bannerBackgroundAlpha  = 60
)

func levelIcon(level notify.Level) fyne.Resource {
	switch level {
	case notify.LevelError:
		return theme.NewErrorThemedResource(theme.ErrorIcon())
	case notify.LevelWarning:
		return theme.NewWarningThemedResource(theme.WarningIcon())
	default:
		return theme.InfoIcon()
	}
}

func levelColor(level notify.Level) color.Color {
	name := theme.ColorNamePrimary
	switch level {
	case notify.LevelError:
		name = theme.ColorNameError
	case notify.LevelWarning:
		name = theme.ColorNameWarning
	}

	r, g, b, _ := theme.Color(name).RGBA()

	return color.NRGBA{R: uint8(r >> 8), G: uint8(g >> 8), B: uint8(b >> 8), A: bannerBackgroundAlpha}
}

func notificationText(n notify.Notification) string {
	var b strings.Builder

	fmt.Fprintf(&b, "%s [%s] %s\n", n.Time.Format(notificationTimeFormat), n.Level, n.Source)
	fmt.Fprintf(&b, "%s\n%s\n", n.Title, n.Message)

	if n.Fix != "" {
		fmt.Fprintf(&b, "How to fix: %s\n", n.Fix)
	}

	if n.Count > 1 {
		fmt.Fprintf(&b, "Happened %d times\n", n.Count)
	}

	if n.Details != "" {
		fmt.Fprintf(&b, "Details: %s\n", n.Details)
	}

	return b.String()
}

func wrappedLabel(text string, style fyne.TextStyle) *widget.Label {
	label := widget.NewLabelWithStyle(text, fyne.TextAlignLeading, style)
	label.Wrapping = fyne.TextWrapWord

	return label
}

func notificationDetail(n notify.Notification) fyne.CanvasObject {
	logger.FuncDebug()

	title := container.NewBorder(nil, nil, widget.NewIcon(levelIcon(n.Level)), nil, wrappedLabel(n.Title, fyne.TextStyle{Bold: true}))

	meta := n.Source + " • " + n.Time.Format(notificationTimeFormat)
	if n.Count > 1 {
		meta += " • happened " + strconv.Itoa(n.Count) + " times"
	}

	metaLabel := wrappedLabel(meta, fyne.TextStyle{Italic: true})

	objects := []fyne.CanvasObject{title, metaLabel, wrappedLabel(n.Message, fyne.TextStyle{})}

	if n.Fix != "" {
		objects = append(objects, wrappedLabel("How to fix", fyne.TextStyle{Bold: true}), wrappedLabel(n.Fix, fyne.TextStyle{}))
	}

	if n.Details != "" {
		details := widget.NewLabel(n.Details)
		details.Wrapping = fyne.TextWrapBreak
		details.Selectable = true
		details.TextStyle = fyne.TextStyle{Monospace: true}

		accordion := widget.NewAccordion(widget.NewAccordionItem("Details", details))
		objects = append(objects, accordion)
	}

	copyBtn := widget.NewButtonWithIcon("Copy details", theme.ContentCopyIcon(), func() {
		fyne.CurrentApp().Clipboard().SetContent(notificationText(n))
	})
	copyBtn.Importance = widget.LowImportance
	objects = append(objects, container.NewHBox(layout.NewSpacer(), copyBtn))

	return container.NewVBox(objects...)
}

func ShowNotificationDialog(window fyne.Window, n notify.Notification) {
	logger.FuncDebug()

	d := dialog.NewCustom(n.Source, "Close", container.NewVScroll(notificationDetail(n)), window)
	d.Resize(fyne.NewSize(520, 360))
	d.Show()
}

type NotificationBanner struct {
	Container *fyne.Container

	center     *notify.Center
	window     fyne.Window
	openAll    func()
	background *canvas.Rectangle
	icon       *widget.Icon
	title      *widget.Label
	message    *widget.Label
	moreBtn    *widget.Button
	current    notify.Notification
}

func NewNotificationBanner(window fyne.Window, center *notify.Center, openAll func()) *NotificationBanner {
	logger.FuncDebug()

	nb := &NotificationBanner{center: center, window: window, openAll: openAll}

	nb.background = canvas.NewRectangle(color.Transparent)
	nb.background.CornerRadius = theme.InputRadiusSize()
	nb.icon = widget.NewIcon(theme.InfoIcon())
	nb.title = wrappedLabel("", fyne.TextStyle{Bold: true})
	nb.message = wrappedLabel("", fyne.TextStyle{})

	detailsBtn := widget.NewButton("Details", func() {
		nb.center.MarkRead(nb.current.ID)
		ShowNotificationDialog(nb.window, nb.current)
	})

	dismissBtn := widget.NewButtonWithIcon("", theme.CancelIcon(), func() {
		nb.center.MarkRead(nb.current.ID)
	})
	dismissBtn.Importance = widget.LowImportance

	nb.moreBtn = widget.NewButton("", func() {
		if nb.openAll != nil {
			nb.openAll()
		}
	})
	nb.moreBtn.Importance = widget.LowImportance

	buttons := container.NewHBox(nb.moreBtn, detailsBtn, dismissBtn)
	text := container.NewVBox(nb.title, nb.message)
	content := container.NewBorder(nil, nil, container.NewCenter(nb.icon), container.NewCenter(buttons), text)

	nb.Container = container.NewStack(nb.background, container.NewPadded(content))
	nb.Update()

	return nb
}

func (nb *NotificationBanner) Update() {
	logger.FuncDebug()

	n, ok := nb.center.LatestUnread()
	if !ok {
		nb.Container.Hide()
		return
	}

	nb.current = n
	nb.background.FillColor = levelColor(n.Level)
	nb.background.Refresh()
	nb.icon.SetResource(levelIcon(n.Level))

	title := n.Source + ": " + n.Title
	if n.Count > 1 {
		title += " (×" + strconv.Itoa(n.Count) + ")"
	}
	nb.title.SetText(title)

	message := n.Message
	if n.Fix != "" {
		message += "\n" + n.Fix
	}
	nb.message.SetText(message)

	if unread := nb.center.UnreadCount(); unread > 1 {
		nb.moreBtn.SetText("+" + strconv.Itoa(unread-1) + " more")
		nb.moreBtn.Show()
	} else {
		nb.moreBtn.Hide()
	}

	nb.Container.Show()
	nb.Container.Refresh()
}

type NotificationsPopup struct {
	*Popup

	center       *notify.Center
	items        []notify.Notification
	emptyLabel   *widget.Label
	unreadAtOpen map[int64]bool
	list         *widget.List
	detail       *fyne.Container
}

func NewNotificationsPopup(p *Popup, center *notify.Center) *NotificationsPopup {
	logger.FuncDebug()

	np := &NotificationsPopup{Popup: p, center: center, unreadAtOpen: map[int64]bool{}}

	np.list = widget.NewList(
		func() int { return len(np.items) },
		func() fyne.CanvasObject {
			label := widget.NewLabel("")
			label.Truncation = fyne.TextTruncateEllipsis
			return container.NewBorder(nil, nil, widget.NewIcon(theme.InfoIcon()), nil, label)
		},
		func(i widget.ListItemID, o fyne.CanvasObject) {
			n := np.items[i]
			row := o.(*fyne.Container)
			label := row.Objects[0].(*widget.Label)
			icon := row.Objects[1].(*widget.Icon)

			text := n.Time.Format("01-02 15:04") + " • " + n.Source + " • " + n.Title
			if n.Count > 1 {
				text += " (×" + strconv.Itoa(n.Count) + ")"
			}

			icon.SetResource(levelIcon(n.Level))
			label.TextStyle = fyne.TextStyle{Bold: np.unreadAtOpen[n.ID]}
			label.SetText(text)
		},
	)

	np.list.OnSelected = func(id widget.ListItemID) {
		if id < 0 || id >= len(np.items) {
			return
		}

		np.detail.Objects = []fyne.CanvasObject{container.NewVScroll(notificationDetail(np.items[id]))}
		np.detail.Refresh()
	}

	np.detail = container.NewStack()

	np.emptyLabel = widget.NewLabelWithStyle("Nothing to show: the app has not reported anything yet.", fyne.TextAlignCenter, fyne.TextStyle{Italic: true})

	clearBtn := widget.NewButtonWithIcon("Clear history", theme.DeleteIcon(), func() {
		dialog.ShowConfirm("Clear history", "Delete all notifications from the history?", func(confirmed bool) {
			if confirmed {
				np.center.Clear()
			}
		}, np.parentWindow)
	})
	clearBtn.Importance = widget.DangerImportance

	exportHint := widget.NewLabel("Tip: \"Copy details\" gives text you can paste when asking for help.")
	exportHint.Importance = widget.LowImportance
	exportHint.Wrapping = fyne.TextWrapWord

	split := container.NewHSplit(container.NewStack(np.emptyLabel, np.list), np.detail)
	split.Offset = 0.45

	np.SetContent(container.NewBorder(nil, container.NewBorder(nil, nil, nil, clearBtn, exportHint), nil, nil, split))
	np.popup.Resize(fyne.NewSize(760, 440))

	np.center.EventManager.Subscribe(notify.EventChanged, tools.Listener{Mode: tools.ListenerUI, Callback: func(any) {
		if np.popup.Visible() {
			np.reload()
		}
	}})

	np.reload()

	return np
}

func (np *NotificationsPopup) reload() {
	logger.FuncDebug()

	np.items = np.center.List()
	np.list.UnselectAll()
	np.list.Refresh()

	np.detail.Objects = nil
	if len(np.items) > 0 {
		np.emptyLabel.Hide()
		np.list.Select(0)
	} else {
		np.emptyLabel.Show()
	}
	np.detail.Refresh()
}

func (np *NotificationsPopup) Show() {
	logger.FuncDebug()

	np.unreadAtOpen = map[int64]bool{}
	for _, n := range np.center.List() {
		if !n.Read {
			np.unreadAtOpen[n.ID] = true
		}
	}

	np.reload()
	np.Popup.Show()

	np.center.MarkAllRead()
}
