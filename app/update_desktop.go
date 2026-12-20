//go:build !android && !ios

package app

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"syscall"

	"github.com/LEX0RE/rockpload/app/tools/logger"
	"github.com/LEX0RE/rockpload/app/tools/usererr"
	"github.com/inconshreveable/go-update"
)

// ApplyUpdate installs the update. allowInvalidChecksum must only be true when the user explicitly accepted
// to install a file that doesn't match the published one.
func (u *Updater) ApplyUpdate(onProgress UpdateProgress, allowInvalidChecksum bool) error {
	logger.FuncDebug()

	resp, err := updateDownloadClient.Get(u.UpdateInfo.URL)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("download failed with status %d", resp.StatusCode)
	}

	data, err := io.ReadAll(&progressReader{reader: resp.Body, total: resp.ContentLength, onProgress: onProgress})
	if err != nil {
		return err
	}

	if err := checkDownload(data, u.UpdateInfo.Checksum, allowInvalidChecksum); err != nil {
		return err
	}

	err = update.Apply(bytes.NewReader(data), update.Options{})
	if errors.Is(err, fs.ErrPermission) || errors.Is(err, syscall.EROFS) {
		return applyUpdateElevated(data, err)
	}

	return err
}

func checkDownload(data []byte, checksum string, allowInvalidChecksum bool) error {
	logger.FuncDebug()

	if verifyChecksum(data, checksum) {
		return nil
	}

	mismatch := fmt.Errorf("invalid checksum: expected %s, got %x", checksum, sha256.Sum256(data))

	if allowInvalidChecksum {
		logger.Rlogger.Warn("Installing an unverified update, the user accepted the risk", slog.Any("err", mismatch))
		return nil
	}

	return usererr.New(usererr.CodeUpdateChecksum, "Update not verified",
		"The downloaded file is not the one that was published. It may be damaged or modified, so it was not installed.",
		"Click Retry, or choose Later to keep using your current version.", mismatch)
}
