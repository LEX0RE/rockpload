package upload

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/LEX0RE/rockpload/app/config"
	"github.com/LEX0RE/rockpload/app/constant"
	"github.com/LEX0RE/rockpload/app/rocket_network"
	"github.com/LEX0RE/rockpload/app/tools"
	"github.com/LEX0RE/rockpload/app/tools/usererr"
	"github.com/dank/rlapi"
)

type fakeStorage struct {
	config *config.StorageConfig
	err    error
	calls  int
}

func (f *fakeStorage) UploadReplay(string, ReplayUpload) error    { f.calls++; return f.err }
func (f *fakeStorage) UploadLive(*rocket_network.LiveStats) error { return nil }
func (f *fakeStorage) Ping() error                                { return nil }
func (f *fakeStorage) GetConfig() *config.StorageConfig           { return f.config }

func withTempUploadCache(t *testing.T) {
	t.Helper()

	dir := t.TempDir()
	previous := constant.Paths
	constant.Paths = &constant.AppPaths{
		UploadedCache:        filepath.Join(dir, ".uploaded"),
		AccountSettingsFile:  filepath.Join(dir, "account.json"),
		StorageSettingsFile:  filepath.Join(dir, "storage.json"),
		BehaviorSettingsFile: filepath.Join(dir, "behavior.json"),
		SecretSettingsFile:   filepath.Join(dir, ".secrets.json"),
		TokensPath:           filepath.Join(dir, ".tokens"),
	}
	t.Cleanup(func() { constant.Paths = previous })
}

func testUploader(ac *rocket_network.Account) *Uploader {
	cfg := config.NewAppConfig()
	cfg.AccountSettings.Set(config.AccountMapConfig{ac.Id(): ac})

	return &Uploader{appConfig: cfg, EventManager: tools.NewEventManager()}
}

func testUploadCtx(t *testing.T, storages []UploadStorage, matchCount int) *uploadCtx {
	t.Helper()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("replay"))
	}))
	t.Cleanup(server.Close)

	ac := rocket_network.NewAccount(0)
	for i := range matchCount {
		ac.Player.MatchHistory = append(ac.Player.MatchHistory, rlapi.MatchEntry{
			ReplayUrl: server.URL,
			Match:     rlapi.Match{MatchGUID: string(rune('A' + i))},
		})
	}

	return &uploadCtx{
		accountIndex:     0,
		accountList:      []*rocket_network.Account{ac},
		storageList:      storages,
		allReplaysLength: matchCount,
		report:           &UploadReport{},
		blocked:          map[string]error{},
	}
}

func TestUploadGroupsAndStopsOnRefusedToken(t *testing.T) {
	withTempUploadCache(t)

	refused := &fakeStorage{
		config: &config.StorageConfig{Name: "Refused", Enabled: true},
		err:    &usererr.HTTPError{Service: "Refused", StatusCode: 401, Status: "401 Unauthorized"},
	}

	ctx := testUploadCtx(t, []UploadStorage{refused}, 3)
	u := testUploader(ctx.accountList[0])

	u.upload(ctx)

	if refused.calls != 1 {
		t.Errorf("storage called %d times, want 1: a refused token fails every replay", refused.calls)
	}

	if len(ctx.report.Failures) != 1 {
		t.Fatalf("got %d failure groups, want 1", len(ctx.report.Failures))
	}

	if got := ctx.report.Failures[0]; got.Count != 3 || got.Name != "Refused" || !usererr.Is(got.Err, usererr.CodeHTTPUnauthorized) {
		t.Errorf("failure = %+v, want 3 unauthorized failures for Refused", got)
	}
}

func TestUploadRejectedReplayIsCachedAndReported(t *testing.T) {
	withTempUploadCache(t)

	rejecting := &fakeStorage{
		config: &config.StorageConfig{Name: "Rejecting", Enabled: true},
		err:    usererr.New(usererr.CodeStorageRejected, "Replay refused", "refused", "fix", nil),
	}

	ctx := testUploadCtx(t, []UploadStorage{rejecting}, 1)
	u := testUploader(ctx.accountList[0])

	u.upload(ctx)

	if ctx.report.Failed() != 1 {
		t.Errorf("Failed() = %d, want 1", ctx.report.Failed())
	}

	if !LoadUploadedCache("Rejecting", 1).index["A"] {
		t.Error("a refused replay must be remembered so it is not sent again")
	}
}

func TestUploadCountsSuccess(t *testing.T) {
	withTempUploadCache(t)

	ok := &fakeStorage{config: &config.StorageConfig{Name: "OK", Enabled: true}}

	ctx := testUploadCtx(t, []UploadStorage{ok}, 1)
	u := testUploader(ctx.accountList[0])

	u.upload(ctx)

	if ctx.report.Uploaded != 1 || ctx.report.Failed() != 0 {
		t.Errorf("report = %+v, want 1 uploaded and no failure", ctx.report)
	}
}

func TestReportGroupsByCause(t *testing.T) {
	r := &UploadReport{}
	r.add(FailureStorage, "A", &usererr.HTTPError{StatusCode: 500, Status: "500"})
	r.add(FailureStorage, "A", &usererr.HTTPError{StatusCode: 502, Status: "502"})
	r.add(FailureStorage, "A", errors.New("other"))
	r.add(FailureStorage, "B", errors.New("other"))

	if len(r.Failures) != 3 || r.Failed() != 4 {
		t.Errorf("got %d groups and %d failures, want 3 groups and 4 failures", len(r.Failures), r.Failed())
	}
}
