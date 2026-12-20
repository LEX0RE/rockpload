package usererr

import (
	"errors"
	"net/http"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/LEX0RE/rockpload/app/tools/logger"
)

type Code string

const (
	CodeUnknown Code = "unknown"
	CodeBusy    Code = "busy"

	CodeNetwork        Code = "network"
	CodeNetworkDNS     Code = "network.dns"
	CodeNetworkTimeout Code = "network.timeout"
	CodeNetworkRefused Code = "network.refused"
	CodeNetworkTLS     Code = "network.tls"

	CodeLoginCodeInvalid    Code = "login.code_invalid"
	CodeLoginExpired        Code = "login.expired"
	CodeLoginActionRequired Code = "login.action_required"
	CodeLoginThrottled      Code = "login.throttled"
	CodeLoginRequired       Code = "login.required"
	CodeLoginBrowserMissing Code = "login.browser_missing"
	CodeLoginTimeout        Code = "login.timeout"
	CodeLoginFailed         Code = "login.failed"
	CodeBrowserOpen         Code = "browser.open"

	CodeRLServers Code = "rl.servers"

	CodeHTTPBadRequest   Code = "http.bad_request"
	CodeHTTPUnauthorized Code = "http.unauthorized"
	CodeHTTPNotFound     Code = "http.not_found"
	CodeHTTPTooLarge     Code = "http.too_large"
	CodeHTTPRateLimited  Code = "http.rate_limited"
	CodeHTTPServer       Code = "http.server"
	CodeHTTPOther        Code = "http.other"

	CodeDiskPermission Code = "disk.permission"
	CodeDiskFull       Code = "disk.full"
	CodeDiskReadOnly   Code = "disk.read_only"

	CodeStorageNone          Code = "storage.none"
	CodeStorageTokenMissing  Code = "storage.token_missing"
	CodeStoragePathMissing   Code = "storage.path_missing"
	CodeStorageRejected      Code = "storage.rejected"
	CodeReplayUnavailable    Code = "replay.unavailable"
	CodeSettingsUnreadable   Code = "settings.unreadable"
	CodeSettingsNotSaved     Code = "settings.not_saved"
	CodeUploadCacheNotSaved  Code = "upload.cache_not_saved"
	CodeStatsAPIUnavailable  Code = "statsapi.unavailable"
	CodeAutoStart            Code = "autostart"
	CodeRLWatcher            Code = "rl.watcher"
	CodeAppLock              Code = "app.lock"
	CodeUpdatePermission     Code = "update.permission"
	CodeUpdateChecksum       Code = "update.checksum"
	CodeNoAccountLoggedIn    Code = "account.none_logged_in"
	CodeNoAccountSelected    Code = "account.none_selected"
	CodeMatchHistoryNotFresh Code = "match_history.not_fetched"

	maxBodyLength = 300

	genericFix = "Try again. If it keeps happening, export your logs (Behavior Settings → Export Logs) and share them when reporting the problem."
)

type Error struct {
	Code    Code
	Title   string
	Message string
	Fix     string
	Err     error
}

func New(code Code, title, message, fix string, err error) *Error {
	return &Error{Code: code, Title: title, Message: message, Fix: fix, Err: err}
}

func (e *Error) Error() string {
	if e.Err != nil {
		return e.Message + ": " + e.Err.Error()
	}

	return e.Message
}

func (e *Error) Unwrap() error {
	return e.Err
}

type HTTPError struct {
	Service    string
	StatusCode int
	Status     string
	Body       string
}

func NewHTTPError(service string, resp *http.Response, body []byte) *HTTPError {
	logger.FuncDebug()

	return &HTTPError{Service: service, StatusCode: resp.StatusCode, Status: resp.Status, Body: ShortBody(body)}
}

func (e *HTTPError) Error() string {
	text := e.Status
	if e.Service != "" {
		text = e.Service + " answered " + e.Status
	}

	if e.Body != "" {
		text += ": " + e.Body
	}

	return text
}

var (
	htmlTagRegexp    = regexp.MustCompile(`(?s)<(script|style)[^>]*>.*?</(script|style)>|<[^>]+>`)
	whitespaceRegexp = regexp.MustCompile(`\s+`)
)

func ShortBody(body []byte) string {
	logger.FuncDebug()

	text := htmlTagRegexp.ReplaceAllString(string(body), " ")
	text = strings.TrimSpace(whitespaceRegexp.ReplaceAllString(text, " "))

	if utf8.RuneCountInString(text) > maxBodyLength {
		text = string([]rune(text)[:maxBodyLength]) + "…"
	}

	return text
}

func Is(err error, code Code) bool {
	explained := Explain(err)
	return explained != nil && explained.Code == code
}

func Details(err error) string {
	if err == nil {
		return ""
	}

	return err.Error()
}

func Explain(err error) *Error {
	logger.FuncDebug()

	if err == nil {
		return nil
	}

	var contextErr *Error
	errors.As(err, &contextErr)

	if cause := explainCause(err); cause != nil {
		if contextErr != nil && !contextErr.keepsOwnMessage() {
			cause.Title = contextErr.Title
		} else if contextErr != nil {
			return contextErr
		}

		cause.Err = err
		return cause
	}

	if contextErr != nil {
		return contextErr
	}

	return &Error{
		Code:    CodeUnknown,
		Title:   "Something went wrong",
		Message: firstLine(err.Error()),
		Fix:     genericFix,
		Err:     err,
	}
}

func (e *Error) keepsOwnMessage() bool {
	switch e.Code {
	case CodeStorageRejected, CodeReplayUnavailable, CodeLoginBrowserMissing, CodeBrowserOpen, CodeSettingsUnreadable, CodeUpdatePermission:
		return true
	}

	return false
}

func firstLine(text string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(text), "\n")
	if utf8.RuneCountInString(line) > maxBodyLength {
		line = string([]rune(line)[:maxBodyLength]) + "…"
	}

	return line
}
