package ui

import (
	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
)

var (
	_ fyne.Tappable          = (*hoverWord)(nil)
	_ desktop.Hoverable      = (*hoverWord)(nil)
	_ desktop.Cursorable     = (*hoverWord)(nil)
	_ widget.RichTextSegment = (*hoverWordSegment)(nil)
)

// hoverWord looks like the error text around it and only shows it can be clicked when the mouse is over it.
type hoverWord struct {
	widget.BaseWidget

	text     *canvas.Text
	hovered  bool
	onTapped func()
}

func newHoverWord(text string, onTapped func()) *hoverWord {
	w := &hoverWord{text: canvas.NewText(text, theme.Color(theme.ColorNameError)), onTapped: onTapped}
	w.ExtendBaseWidget(w)

	return w
}

func (w *hoverWord) CreateRenderer() fyne.WidgetRenderer {
	return widget.NewSimpleRenderer(w.text)
}

func (w *hoverWord) Refresh() {
	colorName := theme.ColorNameError
	if w.hovered {
		colorName = theme.ColorNameHyperlink
	}

	w.text.Color = theme.Color(colorName)
	w.text.TextSize = theme.TextSize()
	w.BaseWidget.Refresh()
}

// isOver is needed because RichText stretches the last item of a line up to the border.
func (w *hoverWord) isOver(pos fyne.Position) bool {
	size := w.MinSize()
	return pos.X >= 0 && pos.Y >= 0 && pos.X <= size.Width && pos.Y <= size.Height
}

func (w *hoverWord) setHovered(hovered bool) {
	if w.hovered == hovered {
		return
	}

	w.hovered = hovered
	w.Refresh()
}

func (w *hoverWord) Tapped(e *fyne.PointEvent) {
	if w.isOver(e.Position) {
		w.onTapped()
	}
}

func (w *hoverWord) MouseIn(e *desktop.MouseEvent) {
	w.setHovered(w.isOver(e.Position))
}

func (w *hoverWord) MouseMoved(e *desktop.MouseEvent) {
	w.setHovered(w.isOver(e.Position))
}

func (w *hoverWord) MouseOut() {
	w.setHovered(false)
}

func (w *hoverWord) Cursor() desktop.Cursor {
	if w.hovered {
		return desktop.PointerCursor
	}

	return desktop.DefaultCursor
}

type hoverWordSegment struct {
	word *hoverWord
}

func (s *hoverWordSegment) Inline() bool              { return true }
func (s *hoverWordSegment) Textual() string           { return s.word.text.Text }
func (s *hoverWordSegment) Visual() fyne.CanvasObject { return s.word }
func (s *hoverWordSegment) Update(fyne.CanvasObject)  { s.word.Refresh() }
func (s *hoverWordSegment) Select(_, _ fyne.Position) {}
func (s *hoverWordSegment) SelectedText() string      { return "" }
func (s *hoverWordSegment) Unselect()                 {}

// errorTextWithWord puts the word right after the text. RichText never wraps a custom segment,
// so the word gets its own line when the last one is too full for the given width.
func errorTextWithWord(text string, word *hoverWord, width float32) []widget.RichTextSegment {
	separator := " "
	if width > 0 && wrappedHeight(text+separator+word.text.Text, width) > wrappedHeight(text, width) {
		separator = "\n"
	}

	return []widget.RichTextSegment{
		&widget.TextSegment{Text: text + separator, Style: widget.RichTextStyle{ColorName: theme.ColorNameError, Inline: true}},
		&hoverWordSegment{word: word},
	}
}

func wrappedHeight(text string, width float32) float32 {
	label := widget.NewLabel(text)
	label.Wrapping = fyne.TextWrapWord
	label.Resize(fyne.NewSize(width, 0))

	return label.MinSize().Height
}
