//go:build !android && !ios

package app

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"

	"github.com/LEX0RE/rockpload/app/tools/logger"
	"github.com/inconshreveable/go-update"
)

func (u *Updater) ApplyUpdate(onProgress UpdateProgress) error {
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

	if !verifyChecksum(data, u.UpdateInfo.Checksum) {
		return fmt.Errorf("invalid checksum")
	}

	err = update.Apply(bytes.NewReader(data), update.Options{})
	if errors.Is(err, fs.ErrPermission) {
		logger.Rlogger.Info("No write access to the install folder, retrying the update with elevated permissions", slog.Any("err", err))
		return applyUpdateElevated(data, err)
	}

	return err
}
