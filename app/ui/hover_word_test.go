package ui

import (
	"strings"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
)

func TestErrorTextWithWordNeverOverflows(t *testing.T) {
	test.NewTempApp(t)

	const width = 442

	for length := 1; length < 150; length++ {
		word := newHoverWord("Details", func() {})
		text := strings.TrimSpace(strings.Repeat("abc ", length/4) + strings.Repeat("x", length%4))

		rich := widget.NewRichText(errorTextWithWord(text, word, width)...)
		rich.Wrapping = fyne.TextWrapWord
		rich.Resize(fyne.NewSize(width, 0))
		rich.Resize(fyne.NewSize(width, rich.MinSize().Height))

		if right := word.Position().X + word.MinSize().Width; right > width-theme.InnerPadding()+1 {
			t.Errorf("length %d: word ends at %v, outside of %v", length, right, width)
		}
		if bottom := word.Position().Y + word.MinSize().Height; bottom > rich.MinSize().Height {
			t.Errorf("length %d: word ends at height %v, outside of %v", length, bottom, rich.MinSize().Height)
		}
	}
}
