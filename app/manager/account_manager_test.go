package manager

import (
	"errors"
	"io"
	"log/slog"
	"path/filepath"
	"sync"
	"testing"

	"github.com/LEX0RE/rockpload/app/constant"
	"github.com/LEX0RE/rockpload/app/tools/logger"
	"github.com/dank/rlapi"
)

func useTempVersionCache(t *testing.T) {
	t.Helper()

	previousPaths := constant.Paths
	previousLogger := logger.Rlogger
	constant.Paths = &constant.AppPaths{LastCachedGameVersion: filepath.Join(t.TempDir(), "last_game_version.json")}
	logger.Rlogger = slog.New(slog.NewTextHandler(io.Discard, nil))
	t.Cleanup(func() {
		constant.Paths = previousPaths
		logger.Rlogger = previousLogger
	})
}

func TestTryRotatingPsyNetConcurrent(t *testing.T) {
	useTempVersionCache(t)

	failing := rlapi.NewPsyNet()
	working := rlapi.NewPsyNet()
	working.SetVersion("working", "working")

	am := &AccountManager{psyNetList: []*rlapi.PsyNet{failing, working}}

	var wg sync.WaitGroup
	errs := make(chan error, 20)

	for range 20 {
		wg.Go(func() {
			_, err := tryRotatingPsyNet(am, func(psyNet *rlapi.PsyNet) (struct{}, error) {
				if psyNet == failing {
					return struct{}{}, errors.New("bad version")
				}

				return struct{}{}, nil
			})
			errs <- err
		})
	}

	wg.Wait()
	close(errs)

	for err := range errs {
		if err != nil {
			t.Fatalf("tryRotatingPsyNet() error = %v, want the working PsyNet to be used", err)
		}
	}

	if am.currentPsyNet() != working {
		t.Fatal("the working PsyNet should be first after the rotation")
	}
}
