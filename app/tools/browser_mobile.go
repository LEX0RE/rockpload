//go:build android || ios

package tools

import (
	"context"
	"errors"
	"fmt"
	"net/url"

	"github.com/LEX0RE/rockpload/app/tools/logger"
	"github.com/LEX0RE/rockpload/app/tools/usererr"

	"fyne.io/fyne/v2"
)

const (
	BrowserProfilePrefix = "rockpload_profile_"
)

type EpicAuthResponse struct {
	AuthorizationCode string `json:"authorizationCode"`
}

var ErrBrowserClosed = errors.New("the login browser was closed")

func OpenBrowser(rawURL string) error {
	logger.FuncDebug()

	parsedURL, err := url.Parse(rawURL)
	if err != nil {
		logger.Rlogger.Error("Failed to parse URL for mobile browser", "err", err)
		return browserOpenError(rawURL, err)
	}

	if err := fyne.CurrentApp().OpenURL(parsedURL); err != nil {
		logger.Rlogger.Error("Failed to open mobile browser", "err", err)
		return browserOpenError(rawURL, err)
	}

	return nil
}

func browserOpenError(url string, err error) error {
	return usererr.New(usererr.CodeBrowserOpen, "Couldn't open your web browser",
		"Open this link in your browser: "+url,
		"Use \"Copy details\" to copy the link and paste it in your browser.", err)
}

func OpenAutoChromiumBrowser(rawURL string, profileId int) (authCode string, err error) {
	logger.FuncDebug()

	return "", fmt.Errorf("automated Chromium authentication is not supported on mobile: %w", context.Canceled)
}

func ClearBrowserSession() {
	logger.FuncDebug()
}

func ClearBrowserProfile(profileId int) {
	logger.FuncDebug()
}
