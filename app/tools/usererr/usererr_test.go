package usererr

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"syscall"
	"testing"
)

func TestExplainCodes(t *testing.T) {
	dnsErr := &url.Error{Op: "Post", URL: "https://example.invalid", Err: &net.OpError{Op: "dial", Net: "tcp", Err: &net.DNSError{Err: "no such host", Name: "example.invalid"}}}
	refusedErr := &url.Error{Op: "Get", URL: "http://localhost:1", Err: &net.OpError{Op: "dial", Net: "tcp", Err: os.NewSyscallError("connect", syscall.ECONNREFUSED)}}

	tests := []struct {
		name string
		err  error
		want Code
	}{
		{"epic code not found", fmt.Errorf("authentication failed: 400, errors.com.epicgames.account.oauth.authorization_code_not_found - Sorry the authorization code you supplied was not found."), CodeLoginCodeInvalid},
		{"epic refresh token invalid", fmt.Errorf("authentication failed: 400, errors.com.epicgames.account.auth_token.invalid_refresh_token - Sorry the refresh token is invalid"), CodeLoginExpired},
		{"epic corrective action", fmt.Errorf("authentication failed: 400, errors.com.epicgames.oauth.corrective_action_required - Corrective action is required"), CodeLoginActionRequired},
		{"epic throttled", fmt.Errorf("authentication failed: 429, errors.com.epicgames.common.throttled - Too many requests"), CodeLoginThrottled},
		{"dns", fmt.Errorf("failed to send request: %w", dnsErr), CodeNetworkDNS},
		{"timeout", fmt.Errorf("failed: %w", context.DeadlineExceeded), CodeNetworkTimeout},
		{"refused", refusedErr, CodeNetworkRefused},
		{"tls string", errors.New("tls: failed to verify certificate: x509: certificate signed by unknown authority"), CodeNetworkTLS},
		{"http 401", &HTTPError{Service: "Ballchasing", StatusCode: 401, Status: "401 Unauthorized"}, CodeHTTPUnauthorized},
		{"http 403 wrapped", fmt.Errorf("Ballchasing: %w", &HTTPError{Service: "Ballchasing", StatusCode: 403, Status: "403 Forbidden"}), CodeHTTPUnauthorized},
		{"http 404", &HTTPError{StatusCode: 404, Status: "404 Not Found"}, CodeHTTPNotFound},
		{"http 413", &HTTPError{StatusCode: 413, Status: "413 Request Entity Too Large"}, CodeHTTPTooLarge},
		{"http 429", &HTTPError{StatusCode: 429, Status: "429 Too Many Requests"}, CodeHTTPRateLimited},
		{"http 502", &HTTPError{StatusCode: 502, Status: "502 Bad Gateway"}, CodeHTTPServer},
		{"http 400", &HTTPError{StatusCode: 400, Status: "400 Bad Request"}, CodeHTTPBadRequest},
		{"permission", &fs.PathError{Op: "open", Path: "/root/x", Err: fs.ErrPermission}, CodeDiskPermission},
		{"disk full", &fs.PathError{Op: "write", Path: "/tmp/x", Err: syscall.ENOSPC}, CodeDiskFull},
		{"read only", &fs.PathError{Op: "open", Path: "/nix/store/x", Err: syscall.EROFS}, CodeDiskReadOnly},
		{"context error kept", New(CodeRLServers, "Couldn't connect", "Refused", "Update", errors.New("failed to authenticate player: unexpected status: 400 Bad Request")), CodeRLServers},
		{"unknown", errors.New("something odd"), CodeUnknown},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := Explain(tt.err)
			if got == nil {
				t.Fatal("Explain() = nil")
			}

			if got.Code != tt.want {
				t.Errorf("Explain().Code = %q, want %q (message: %q)", got.Code, tt.want, got.Message)
			}

			if got.Title == "" || got.Message == "" || got.Fix == "" {
				t.Errorf("Explain() has an empty field: %+v", got)
			}
		})
	}
}

func TestExplainNil(t *testing.T) {
	if Explain(nil) != nil {
		t.Error("Explain(nil) != nil")
	}
}

func TestExplainKeepsContextTitleWithKnownCause(t *testing.T) {
	cause := &url.Error{Op: "Get", URL: "https://x", Err: &net.OpError{Op: "dial", Net: "tcp", Err: &net.DNSError{Err: "no such host", Name: "x"}}}
	err := New(CodeRLServers, "Couldn't connect to Rocket League servers", "Refused", "Update", cause)

	got := Explain(err)
	if got.Code != CodeNetworkDNS {
		t.Fatalf("Code = %q, want %q", got.Code, CodeNetworkDNS)
	}

	if got.Title != "Couldn't connect to Rocket League servers" {
		t.Errorf("Title = %q, want the context title", got.Title)
	}
}

func TestExplainKeepsOwnMessage(t *testing.T) {
	err := New(CodeReplayUnavailable, "Replay unavailable", "Gone", "Fetch again", &HTTPError{StatusCode: 404, Status: "404 Not Found"})

	if got := Explain(err); got.Code != CodeReplayUnavailable {
		t.Errorf("Code = %q, want %q", got.Code, CodeReplayUnavailable)
	}
}

func TestShortBody(t *testing.T) {
	body := []byte("<html><head><style>a{}</style></head><body>\n<h1>Bad   token</h1>\n</body></html>")
	if got := ShortBody(body); got != "Bad token" {
		t.Errorf("ShortBody() = %q", got)
	}

	long := ShortBody([]byte(strings.Repeat("a", maxBodyLength+50)))
	if len([]rune(long)) != maxBodyLength+1 {
		t.Errorf("ShortBody() length = %d", len([]rune(long)))
	}
}

func TestNewHTTPError(t *testing.T) {
	err := NewHTTPError("Site", &http.Response{StatusCode: 401, Status: "401 Unauthorized"}, []byte(`{"error":"bad token"}`))
	if !strings.Contains(err.Error(), "Site answered 401 Unauthorized") || !strings.Contains(err.Error(), "bad token") {
		t.Errorf("Error() = %q", err.Error())
	}
}
