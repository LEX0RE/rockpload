//go:build !android && !ios

package tools

import (
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"

	"github.com/LEX0RE/rockpload/app/constant"
	"github.com/LEX0RE/rockpload/app/tools/logger"
	"github.com/LEX0RE/rockpload/app/tools/usererr"

	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/chromedp/chromedp"
)

const (
	BrowserProfilePrefix = "rockpload_profile_"

	autoLoginTimeout = 5 * time.Minute
)

var ErrBrowserClosed = errors.New("the login browser was closed")

type EpicAuthResponse struct {
	AuthorizationCode string `json:"authorizationCode"`
}

func OpenBrowser(url string) error {
	logger.FuncDebug()

	var cmd string
	var args []string

	switch runtime.GOOS {
	case "linux":
		cmd = "xdg-open"
	case "windows":
		cmd = "rundll32"
		args = append(args, "url.dll,FileProtocolHandler")
	case "darwin":
		cmd = "open"
	}
	args = append(args, url)

	if err := exec.Command(cmd, args...).Start(); err != nil {
		logger.Rlogger.Error("Failed to open the browser", slog.Any("err", err))
		return browserOpenError(url, err)
	}

	return nil
}

func browserOpenError(url string, err error) error {
	return usererr.New(usererr.CodeBrowserOpen, "Couldn't open your web browser",
		"Open this link in your browser: "+url,
		"Use \"Copy details\" to copy the link and paste it in your browser. On Linux, installing xdg-utils lets Rockpload open links.", err)
}

func OpenAutoChromiumBrowser(url string, profileId int) (authCode string, err error) {
	logger.FuncDebug()

	opts := append(chromedp.DefaultExecAllocatorOptions[:],
		chromedp.Flag("headless", false), // TODO Check when profile folder exist and make it headless so user dont see navigator
		chromedp.Flag("user-data-dir", constant.Paths.BrowserSession),
		chromedp.Flag("profile-directory", getBrowserProfilePath(profileId)),
		chromedp.Flag("disable-restore-session-state", true),
		chromedp.Flag("disable-blink-features", "AutomationControlled"),
	)

	allocCtx, cancelAlloc := chromedp.NewExecAllocator(context.Background(), opts...)
	defer cancelAlloc()

	ctx, cancelCtx := chromedp.NewContext(allocCtx)
	defer cancelCtx()

	ctx, cancelTimeout := context.WithTimeout(ctx, autoLoginTimeout)
	defer cancelTimeout()

	var pageContent string

	logger.Rlogger.Debug("Opening browser for Epic Games authentication...")

	err = chromedp.Do(ctx,
		chromedp.Navigate(url),

		chromedp.Func(func(ctx context.Context, t *chromedp.Target) error {
			for {
				if ctx.Err() != nil {
					return ctx.Err()
				}

				text, evaluateErr := chromedp.Evaluate[string](`document.body.innerText`)(ctx, t)

				if evaluateErr != nil {
					if strings.Contains(evaluateErr.Error(), "target closed") || strings.Contains(evaluateErr.Error(), "session deleted") {
						logger.Rlogger.Warn("User has closed the browser.")
						return ErrBrowserClosed
					}

				} else if strings.Contains(text, `"authorizationCode"`) {
					pageContent = text
					logger.Rlogger.Debug("Auth retrieved, waiting for browser to save profile.")

					return nil
				}

				select {
				case <-time.After(500 * time.Millisecond):
				case <-ctx.Done():
					return ctx.Err()
				}
			}
		}),
	)

	if err != nil {
		logger.Rlogger.Error("Error or expiration of the delay for authentification", slog.Any("err", err))
		return "", autoLoginError(err)
	}

	if pageContent == "" {
		logger.Rlogger.Error("Page is empty, unable to extract the code")
		return "", ErrBrowserClosed
	}

	var authResp EpicAuthResponse
	if err := json.Unmarshal([]byte(pageContent), &authResp); err != nil {
		logger.Rlogger.Error("Unable to parse the JSON response", slog.Any("pageContent", pageContent), slog.Any("err", err))
		return "", err
	}

	return authResp.AuthorizationCode, nil
}

func autoLoginError(err error) error {
	logger.FuncDebug()

	switch {
	case errors.Is(err, ErrBrowserClosed), errors.Is(err, context.Canceled):
		return ErrBrowserClosed
	case errors.Is(err, context.DeadlineExceeded):
		return usererr.New(usererr.CodeLoginTimeout, "Login timed out",
			"The login was not finished within "+autoLoginTimeout.String()+".",
			"Click Authenticate again and complete the login in the window that opens.", err)
	case errors.Is(err, exec.ErrNotFound), errors.Is(err, fs.ErrNotExist), strings.Contains(err.Error(), "executable file not found"):
		return usererr.New(usererr.CodeLoginBrowserMissing, "Automatic login unavailable",
			"Automatic login needs Google Chrome, Chromium or Microsoft Edge, and none was found.",
			"Install one of them for automatic login, or use the login page opened in your default browser and paste the code it shows.", err)
	}

	return err
}

func ClearBrowserSession() {
	logger.FuncDebug()

	if err := os.RemoveAll(constant.Paths.BrowserSession); err != nil {
		logger.Rlogger.Error("Failed to clear browser session", slog.Any("err", err))
	}
}

func ClearBrowserProfile(profileId int) {
	logger.FuncDebug()

	profileFolderName := getBrowserProfilePath(profileId)
	fullProfilePath := filepath.Join(constant.Paths.BrowserSession, profileFolderName)

	if err := os.RemoveAll(fullProfilePath); err != nil {
		logger.Rlogger.Error("Failed to clear browser profile", slog.Any("err", err))
	}
}

func getBrowserProfilePath(profileId int) string {
	logger.FuncDebug()

	return BrowserProfilePrefix + strconv.Itoa(profileId)
}
