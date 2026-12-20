//go:build !android && !ios

package app

import (
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"runtime"
	"strings"
	"testing"

	"github.com/LEX0RE/rockpload/app/tools/logger"
	"github.com/LEX0RE/rockpload/app/tools/usererr"
)

type roundTripper func(*http.Request) (*http.Response, error)

func (f roundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func fakeResponses(t *testing.T, client *http.Client, body string) {
	t.Helper()

	previousTransport, previousLogger := client.Transport, logger.Rlogger
	t.Cleanup(func() { client.Transport, logger.Rlogger = previousTransport, previousLogger })

	logger.Rlogger = slog.New(slog.DiscardHandler)
	client.Transport = roundTripper(func(req *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body)), ContentLength: int64(len(body)), Request: req}, nil
	})
}

func TestCheckGitHubUpdateChecksum(t *testing.T) {
	checksum := strings.Repeat("ab", 32)
	suffix := map[string]string{"windows": ".exe"}[runtime.GOOS]

	cases := []struct {
		name   string
		digest string
		want   string
	}{
		{"sha256", `"sha256:` + checksum + `"`, checksum},
		{"uppercase", `"sha256:` + strings.ToUpper(checksum) + `"`, checksum},
		{"null", `null`, ""},
		{"other algorithm", `"sha512:abcd"`, ""},
	}

	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			fakeResponses(t, updateCheckClient, fmt.Sprintf(
				`{"tag_name":"v2.0.0","assets":[{"name":"rockpload_2.0.0-%s%s","browser_download_url":"https://example.invalid/file","digest":%s}]}`,
				runtime.GOOS, suffix, tt.digest))

			info, needUpdate, err := checkGitHubUpdate("1.0.0")
			if err != nil || !needUpdate {
				t.Fatalf("checkGitHubUpdate = (%v, %v), want an update", needUpdate, err)
			}
			if info.Checksum != tt.want {
				t.Errorf("Checksum = %q, want %q", info.Checksum, tt.want)
			}
		})
	}
}

func TestApplyUpdateRejectsWrongFile(t *testing.T) {
	fakeResponses(t, updateDownloadClient, "not the published file")

	updater := &Updater{UpdateInfo: &UpdateInfo{URL: "https://example.invalid/file", Checksum: strings.Repeat("ab", 32)}}
	if err := updater.ApplyUpdate(nil, false); !usererr.Is(err, usererr.CodeUpdateChecksum) {
		t.Fatalf("ApplyUpdate error = %v, want %s", err, usererr.CodeUpdateChecksum)
	}
}

func TestCheckDownloadAllowsInvalidChecksumOnlyWhenAccepted(t *testing.T) {
	previousLogger := logger.Rlogger
	t.Cleanup(func() { logger.Rlogger = previousLogger })
	logger.Rlogger = slog.New(slog.DiscardHandler)

	wrong := strings.Repeat("ab", 32)

	if err := checkDownload([]byte("file"), wrong, false); err == nil {
		t.Error("mismatch accepted without the user's approval")
	}
	if err := checkDownload([]byte("file"), wrong, true); err != nil {
		t.Errorf("mismatch refused after the user's approval: %v", err)
	}
}
