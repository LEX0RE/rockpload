package usererr

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io/fs"
	"net"
	"net/http"
	"strings"
	"syscall"

	"github.com/LEX0RE/rockpload/app/tools/logger"
)

func explainCause(err error) *Error {
	logger.FuncDebug()

	if e := explainHTTP(err); e != nil {
		return e
	}

	if e := explainEpic(err); e != nil {
		return e
	}

	if e := explainNetwork(err); e != nil {
		return e
	}

	return explainDisk(err)
}

func explainHTTP(err error) *Error {
	var httpErr *HTTPError
	if !errors.As(err, &httpErr) {
		return nil
	}

	service := httpErr.Service
	if service == "" {
		service = "The server"
	}

	settingsHint := "Storage Settings"
	if httpErr.Service != "" {
		settingsHint = "Storage Settings → " + httpErr.Service
	}

	switch code := httpErr.StatusCode; {
	case code == http.StatusUnauthorized || code == http.StatusForbidden:
		return &Error{
			Code:    CodeHTTPUnauthorized,
			Title:   "Access refused",
			Message: service + " refused the token (" + httpErr.Status + ").",
			Fix:     "The token is wrong, expired or was revoked. Copy a new token from the website, paste it in " + settingsHint + ", then click Test Ping.",
		}
	case code == http.StatusNotFound:
		return &Error{
			Code:    CodeHTTPNotFound,
			Title:   "Address not found",
			Message: service + " has nothing at this address (" + httpErr.Status + ").",
			Fix:     "Check the URL and the paths in " + settingsHint + ". If you imported the storage, import it again from the website.",
		}
	case code == http.StatusRequestEntityTooLarge:
		return &Error{
			Code:    CodeHTTPTooLarge,
			Title:   "File too large",
			Message: service + " refused the file because it is too large.",
			Fix:     "This replay can't be uploaded to this website. Other replays are not affected.",
		}
	case code == http.StatusTooManyRequests:
		return &Error{
			Code:    CodeHTTPRateLimited,
			Title:   "Too many requests",
			Message: service + " is limiting how fast replays can be sent.",
			Fix:     "Wait a few minutes. The next upload will continue where it stopped.",
		}
	case code >= 500:
		return &Error{
			Code:    CodeHTTPServer,
			Title:   "Website problem",
			Message: service + " has a problem right now (" + httpErr.Status + ").",
			Fix:     "This is on the website's side. Wait a while and try again; replays not sent yet will be sent by the next upload.",
		}
	case code >= 400:
		return &Error{
			Code:    CodeHTTPBadRequest,
			Title:   "Request refused",
			Message: service + " refused the request (" + httpErr.Status + ").",
			Fix:     "Check the settings in " + settingsHint + ". The details below contain the website's answer, which often says what is wrong.",
		}
	}

	return &Error{
		Code:    CodeHTTPOther,
		Title:   "Unexpected answer",
		Message: service + " gave an unexpected answer (" + httpErr.Status + ").",
		Fix:     genericFix,
	}
}

func explainEpic(err error) *Error {
	text := err.Error()

	switch {
	case strings.Contains(text, "authorization_code_not_found"), strings.Contains(text, "exchange_code_not_found"), strings.Contains(text, "invalid_exchange_code"):
		return &Error{
			Code:    CodeLoginCodeInvalid,
			Title:   "Login code not accepted",
			Message: "Epic Games did not accept this code. Codes work only once and only for a few minutes.",
			Fix:     "Click Authenticate again, log in, then copy only the authorizationCode value (without the quotes) and paste it right away.",
		}
	case strings.Contains(text, "invalid_refresh_token"), strings.Contains(text, "invalid_grant"), strings.Contains(text, "token_verification_failed"), strings.Contains(text, "auth_token.invalid"):
		return &Error{
			Code:    CodeLoginExpired,
			Title:   "Login expired",
			Message: "Your saved Epic Games login expired or was revoked (for example after a password change).",
			Fix:     "Click Authenticate to log in again.",
		}
	case strings.Contains(text, "corrective_action_required"), strings.Contains(text, "account_not_active"):
		return &Error{
			Code:    CodeLoginActionRequired,
			Title:   "Action needed on your Epic account",
			Message: "Epic Games needs you to do something on your account before it can be used (accept new terms, verify the email...).",
			Fix:     "Log in on epicgames.com in your browser, complete what it asks, then log in to Rockpload again.",
		}
	case strings.Contains(text, "common.throttled"), strings.Contains(text, "too_many_requests"):
		return &Error{
			Code:    CodeLoginThrottled,
			Title:   "Too many login attempts",
			Message: "Epic Games is temporarily limiting login requests.",
			Fix:     "Wait a few minutes, then try again.",
		}
	}

	return nil
}

func explainNetwork(err error) *Error {
	var certErr *tls.CertificateVerificationError
	var unknownAuthority x509.UnknownAuthorityError
	var invalidCert x509.CertificateInvalidError
	var hostnameErr x509.HostnameError

	if errors.As(err, &certErr) || errors.As(err, &unknownAuthority) || errors.As(err, &invalidCert) || errors.As(err, &hostnameErr) || strings.Contains(err.Error(), "x509:") {
		return &Error{
			Code:    CodeNetworkTLS,
			Title:   "Secure connection failed",
			Message: "The secure (HTTPS) connection could not be verified.",
			Fix:     "Check that your computer's date and time are correct. An antivirus, VPN or company proxy that inspects HTTPS can also cause this: try without it.",
		}
	}

	var dnsErr *net.DNSError
	if errors.As(err, &dnsErr) {
		return &Error{
			Code:    CodeNetworkDNS,
			Title:   "Server not found",
			Message: "Could not find the server \"" + dnsErr.Name + "\".",
			Fix:     "Check your internet connection. If it works for other sites, check the URL in the settings, or your DNS, VPN or firewall.",
		}
	}

	var netErr net.Error
	if errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &netErr) && netErr.Timeout()) {
		return &Error{
			Code:    CodeNetworkTimeout,
			Title:   "No answer",
			Message: "The server took too long to answer.",
			Fix:     "Check your internet connection, then try again. A slow or busy server can also cause this.",
		}
	}

	text := strings.ToLower(err.Error())
	if errors.Is(err, syscall.ECONNREFUSED) || strings.Contains(text, "connection refused") || strings.Contains(text, "actively refused") {
		return &Error{
			Code:    CodeNetworkRefused,
			Title:   "Connection refused",
			Message: "The server refused the connection.",
			Fix:     "Check the URL in the settings. The service may be down, or a firewall may block Rockpload.",
		}
	}

	var opErr *net.OpError
	if errors.As(err, &opErr) || errors.Is(err, syscall.ENETUNREACH) || errors.Is(err, syscall.EHOSTUNREACH) || errors.Is(err, syscall.ECONNRESET) ||
		strings.Contains(text, "network is unreachable") || strings.Contains(text, "connection reset") {
		return &Error{
			Code:    CodeNetwork,
			Title:   "Connection problem",
			Message: "The connection to the server failed.",
			Fix:     "Check your internet connection, then try again. A VPN or firewall blocking Rockpload can also cause this.",
		}
	}

	return nil
}

func explainDisk(err error) *Error {
	text := strings.ToLower(err.Error())

	switch {
	case errors.Is(err, fs.ErrPermission):
		return &Error{
			Code:    CodeDiskPermission,
			Title:   "Permission denied",
			Message: "Rockpload is not allowed to use this file or folder.",
			Fix:     "Pick a folder your user owns (for example in your Documents), or give your user write access to it.",
		}
	case errors.Is(err, syscall.ENOSPC), strings.Contains(text, "no space left"), strings.Contains(text, "not enough space"), strings.Contains(text, "disk is full"):
		return &Error{
			Code:    CodeDiskFull,
			Title:   "Disk full",
			Message: "There is no space left on the disk.",
			Fix:     "Free some disk space, then try again.",
		}
	case errors.Is(err, syscall.EROFS), strings.Contains(text, "read-only file system"):
		return &Error{
			Code:    CodeDiskReadOnly,
			Title:   "Read-only location",
			Message: "This location can't be written to (read-only).",
			Fix:     "Pick another folder. On NixOS or with a read-only home, make sure the Rockpload config folder is writable.",
		}
	}

	return nil
}
