package upload

import (
	"errors"
	"fmt"
	"log/slog"
	"os"
	"sort"
	"sync"
	"time"

	"github.com/LEX0RE/rockpload/app/config"
	"github.com/LEX0RE/rockpload/app/manager"
	"github.com/LEX0RE/rockpload/app/rocket_network"
	"github.com/LEX0RE/rockpload/app/tools"
	"github.com/LEX0RE/rockpload/app/tools/logger"
	"github.com/LEX0RE/rockpload/app/tools/rtime"
	"github.com/LEX0RE/rockpload/app/tools/usererr"
	"github.com/dank/rlapi"
)

const (
	EventUploadPreparing       tools.EventType = "upload_preparing"
	EventUploadStarted         tools.EventType = "upload_started"
	EventUploadCompleted       tools.EventType = "upload_completed"
	EventUploadPlayerCompleted tools.EventType = "upload_player_completed"
	EventUploadProgress        tools.EventType = "upload_progress"
	EventReplayUploaded        tools.EventType = "replay_uploaded"
	EventSingleUploadCompleted tools.EventType = "single_upload_completed"
	EventMatchUploadCompleted  tools.EventType = "match_upload_completed"

	uploadSleep = time.Second // Ballchasing PATCH is 2 req/sec max, so don't go below that
)

type uploadCtx struct {
	matchIndex            int
	matchList             []rlapi.MatchEntry
	accountIndex          int
	accountList           []*rocket_network.Account
	storageIndex          int
	storageList           []UploadStorage
	currentAllReplayIndex int
	allReplaysLength      int

	report  *UploadReport
	blocked map[string]error
}

type UploadStorage interface {
	UploadReplay(filePath string, replayUpload ReplayUpload) error
	UploadLive(liveStats *rocket_network.LiveStats) error
	Ping() error
	GetConfig() *config.StorageConfig
}

type Uploader struct {
	*rtime.Looper

	lockInUpload       sync.Mutex
	lockInLiveUpload   sync.Mutex
	lockInAutoUpload   sync.Mutex
	lockInRunRLAPI     sync.Mutex
	lockInSingleUpload sync.Mutex

	version        string
	appConfig      *config.AppConfig
	accountManager *manager.AccountManager

	EventManager *tools.EventManager
}

func NewUploader(version string, appConfig *config.AppConfig, accountManager *manager.AccountManager) *Uploader {
	logger.FuncDebug()

	u := &Uploader{version: version, appConfig: appConfig, EventManager: tools.NewEventManager(), accountManager: accountManager}

	autoUploadTime := appConfig.BehaviorConfig.AutoUploadTime.Get()
	autoUploadRandomTime := appConfig.BehaviorConfig.AutoUploadRandomTime.Get()

	if appConfig.BehaviorConfig.UploadOnLaunch.Get() {
		u.Looper = rtime.NewLooper(autoUploadTime, u.Run, u.Run, nil, 0, autoUploadRandomTime)
	} else {
		u.Looper = rtime.NewLooper(autoUploadTime, u.Run, nil, nil, 0, autoUploadRandomTime)
	}

	return u
}

func (u *Uploader) Run() {
	logger.FuncDebug()

	if !u.lockInRunRLAPI.TryLock() {
		logger.Rlogger.Debug("Duplicate Run at the same time, skipping")
		return
	}

	go func() {
		defer u.lockInRunRLAPI.Unlock()

		logger.Rlogger.Info("Start Upload Replays Process")

		u.EventManager.Notify(EventUploadPreparing, nil)
		u.EventManager.Notify(EventUploadStarted, nil)
		u.EventManager.Notify(EventUploadProgress, 0)

		report := u.runUpload()

		logger.Rlogger.Info("Upload Replays Process done", slog.Int("Uploaded", report.Uploaded), slog.Int("Failed", report.Failed()), slog.Any("Skipped", report.Skipped))

		u.EventManager.Notify(EventUploadCompleted, report)
	}()
}

func (u *Uploader) runUpload() *UploadReport {
	logger.FuncDebug()

	report := &UploadReport{}

	refresh := u.accountManager.RefreshInfo()
	u.appConfig.Save()

	report.SkippedOnline = refresh.SkippedOnline
	for _, failed := range refresh.Failed {
		report.add(FailureAccount, failed.Account, failed.Err)
	}

	storages := u.getStorages()
	if len(storages) == 0 {
		report.Skipped = ErrNoStorage
		return report
	}

	if len(refresh.Refreshed) == 0 && len(refresh.Failed) == 0 && len(refresh.SkippedOnline) == 0 {
		report.Skipped = ErrNoAccount
		return report
	}

	if !u.lockInUpload.TryLock() {
		logger.Rlogger.Debug("Duplicate upload request at the same time, skipping")
		report.Skipped = ErrUploadBusy
		return report
	}
	defer u.lockInUpload.Unlock()

	accountList := u.accountManager.GetAll()

	allReplaysLength := 0
	for _, ac := range accountList {
		allReplaysLength += len(ac.Player.Matches())
	}

	uploadCtx := &uploadCtx{
		matchIndex:            -1,
		matchList:             nil,
		accountIndex:          -1,
		accountList:           accountList,
		storageList:           storages,
		currentAllReplayIndex: 0,
		allReplaysLength:      allReplaysLength,
		report:                report,
		blocked:               map[string]error{},
	}

	nAccount := len(u.appConfig.AccountSettings.Get())
	for _, storage := range storages {
		if err := LoadUploadedCache(storage.GetConfig().Name, nAccount).Touch(); err != nil {
			logger.Rlogger.Error("Error while updating the upload cache file:", slog.Any("err", err))
			u.storageFailed(uploadCtx, storage.GetConfig().Name, cacheSaveError(err))
		}
	}

	for i := range accountList {
		uploadCtx.accountIndex = i
		u.upload(uploadCtx)
	}

	return report
}

func (u *Uploader) storageFailed(uploadCtx *uploadCtx, storageName string, err error) {
	logger.FuncDebug()

	uploadCtx.report.add(FailureStorage, storageName, err)

	if blocksStorage(err) {
		uploadCtx.blocked[storageName] = err
	}
}

func (u *Uploader) UploadLiveStats(liveStats *rocket_network.LiveStats) error {
	logger.FuncDebug()

	if !u.lockInLiveUpload.TryLock() {
		logger.Rlogger.Debug("Duplicate live stat upload request at the same time, skipping")
		return nil
	}

	defer u.lockInLiveUpload.Unlock()

	if liveStats != nil {
		seconds, _ := liveStats.TimeSeconds()
		logger.Rlogger.Info("Start Upload Live Stats Process", slog.Int("TimeSeconds", seconds), slog.Bool("Overtime", liveStats.Overtime()))
	} else {
		logger.Rlogger.Info("Start Upload Live Stats Process")
	}

	if !u.appConfig.BehaviorConfig.SendLiveStat.Get() {
		return nil
	}

	if liveStats == nil || liveStats.MatchGuid() == "" {
		logger.Rlogger.Debug("Skipping live stat upload, no matchGuid")
		return nil
	}

	var errs []error
	for _, storage := range u.getStorages() {
		if storage.GetConfig().LiveStyle == config.LiveDisabled {
			continue
		}

		if err := storage.UploadLive(liveStats); err != nil {
			logger.Rlogger.Error("Live stats upload error:", slog.Any("storage", storage.GetConfig().Name), slog.Any("err", err))
			errs = append(errs, fmt.Errorf("%s: %w", storage.GetConfig().Name, err))
		}
	}

	return errors.Join(errs...)
}

func (u *Uploader) UploadLocalFile(filePath string) {
	logger.FuncDebug()

	if !u.lockInSingleUpload.TryLock() {
		logger.Rlogger.Debug("Duplicate single replay upload request at the same time, skipping")
		u.EventManager.Notify(EventSingleUploadCompleted, ErrUploadBusy)
		return
	}

	go func() {
		defer u.lockInSingleUpload.Unlock()
		defer os.Remove(filePath)

		logger.Rlogger.Info("Start Single Replay Upload", slog.Any("filePath", filePath))

		storages := u.getStorages()
		if len(storages) == 0 {
			u.EventManager.Notify(EventSingleUploadCompleted, ErrNoStorage)
			return
		}

		var uploadErrors []error
		for _, storage := range storages {
			if err := storage.UploadReplay(filePath, ReplayUpload{}); err != nil {
				logger.Rlogger.Error("Single replay upload error:", slog.Any("storage", storage.GetConfig().Name), slog.Any("err", err))
				uploadErrors = append(uploadErrors, fmt.Errorf("%s: %w", storage.GetConfig().Name, err))
			}
		}

		u.EventManager.Notify(EventSingleUploadCompleted, errors.Join(uploadErrors...))
	}()
}

func (u *Uploader) UploadMatchEntry(ac *rocket_network.Account, match rlapi.MatchEntry) {
	logger.FuncDebug()

	if !u.lockInSingleUpload.TryLock() {
		logger.Rlogger.Debug("Duplicate single replay upload request at the same time, skipping")
		u.EventManager.Notify(EventMatchUploadCompleted, ErrUploadBusy)
		return
	}

	go func() {
		defer u.lockInSingleUpload.Unlock()

		logger.Rlogger.Info("Start Single Match Upload", slog.Any("matchGUID", match.Match.MatchGUID))

		storages := u.getStorages()
		if len(storages) == 0 {
			u.EventManager.Notify(EventMatchUploadCompleted, ErrNoStorage)
			return
		}

		filePath, err := downloadFile(match.ReplayUrl)
		if err != nil {
			u.EventManager.Notify(EventMatchUploadCompleted, err)
			return
		}
		defer os.Remove(filePath)

		replayUpload := ReplayUpload{PlayerName: ac.Player.Name(), PlayerIDs: ac.Player.KnownPlayerIDs(), Replay: match}

		var uploadErrors []error

		for _, storage := range storages {
			if !u.storageAllowsPlaylist(storage.GetConfig(), storages, match.Match.Playlist) {
				continue
			}

			err := storage.UploadReplay(filePath, replayUpload)
			if err != nil {
				logger.Rlogger.Error("Single match upload error:", slog.Any("storage", storage.GetConfig().Name), slog.Any("err", err))
				uploadErrors = append(uploadErrors, fmt.Errorf("%s: %w", storage.GetConfig().Name, err))

				if !usererr.Is(err, usererr.CodeStorageRejected) {
					continue
				}
			}

			cache := LoadUploadedCache(storage.GetConfig().Name, len(u.appConfig.AccountSettings.Get()))
			if err := cache.Add(match.Match.MatchGUID); err != nil {
				uploadErrors = append(uploadErrors, fmt.Errorf("%s: %w", storage.GetConfig().Name, err))
			}
		}

		u.EventManager.Notify(EventMatchUploadCompleted, errors.Join(uploadErrors...))
	}()
}

func (u *Uploader) upload(uploadCtx *uploadCtx) {
	logger.FuncDebug()

	ac := uploadCtx.accountList[uploadCtx.accountIndex]

	matchHistoryOrdered := []rlapi.MatchEntry{}
	for _, replay := range ac.Player.Matches() {
		matchHistoryOrdered = append(matchHistoryOrdered, replay)
	}

	sort.Slice(matchHistoryOrdered, func(i, j int) bool {
		if u.appConfig.BehaviorConfig.UploadOlderFirst.Get() {
			return matchHistoryOrdered[i].Match.RecordStartTimestamp < matchHistoryOrdered[j].Match.RecordStartTimestamp
		} else {
			return matchHistoryOrdered[i].Match.RecordStartTimestamp > matchHistoryOrdered[j].Match.RecordStartTimestamp
		}
	})

	uploadCtx.matchList = matchHistoryOrdered

	for i, replay := range uploadCtx.matchList {
		var filePath string
		var isDownloaded bool
		var downloadErr error

		uploadCtx.matchIndex = i
		uploadCtx.currentAllReplayIndex += 1

		// Downloaded once for all the storages, and a failed download is reported once
		lazyDownload := func() (string, error) {
			if isDownloaded {
				return filePath, nil
			}

			if downloadErr != nil {
				return "", downloadErr
			}

			logger.Rlogger.Debug("Downloading file", slog.Any("url", replay.ReplayUrl))
			path, err := downloadFile(replay.ReplayUrl)
			if err != nil {
				logger.Rlogger.Error("Download error before upload:", slog.Any("err", err))
				downloadErr = err
				uploadCtx.report.add(FailureDownload, ac.AccountName(), err)
				return "", err
			}

			filePath = path
			isDownloaded = true
			return filePath, nil
		}

		for wi := range uploadCtx.storageList {
			uploadCtx.storageIndex = wi
			u.singleUpload(uploadCtx, lazyDownload)
		}

		if isDownloaded && filePath != "" {
			os.Remove(filePath)
		}

		u.EventManager.Notify(EventReplayUploaded, nil)
	}

	logger.Rlogger.Info("Upload complete", slog.Any("Player", ac.AccountName()))

	u.EventManager.Notify(EventUploadProgress, float64(-1))
	u.EventManager.Notify(EventUploadPlayerCompleted, nil)
}

func (u *Uploader) singleUpload(uploadCtx *uploadCtx, getFilePath func() (string, error)) {
	logger.FuncDebug()

	storage := uploadCtx.storageList[uploadCtx.storageIndex]
	ac := uploadCtx.accountList[uploadCtx.accountIndex]
	match := uploadCtx.matchList[uploadCtx.matchIndex]

	currentProgress := float64((uploadCtx.currentAllReplayIndex * len(uploadCtx.storageList)) + uploadCtx.storageIndex)
	maxProgress := float64(uploadCtx.allReplaysLength * len(uploadCtx.storageList))

	u.EventManager.Notify(EventUploadProgress, max(0, currentProgress-1)/maxProgress)

	cfg := storage.GetConfig()
	if !cfg.Enabled {
		return
	}

	if !u.storageAllowsPlaylist(cfg, uploadCtx.storageList, match.Match.Playlist) {
		return
	}

	uploadCache := LoadUploadedCache(cfg.Name, len(u.appConfig.AccountSettings.Get()))
	if uploadCache.index[match.Match.MatchGUID] {
		logger.Rlogger.Debug("Skipping replay as it was already uploaded", slog.Any("Storage", cfg.Name))
		return
	}

	if blockedErr := uploadCtx.blocked[cfg.Name]; blockedErr != nil {
		uploadCtx.report.add(FailureStorage, cfg.Name, blockedErr)
		return
	}

	if os.Getenv("FAKE_UPLOAD") == "true" {
		logger.Rlogger.Debug("FAKE UPLOAD - ", slog.Any("Account", ac.AccountName()), slog.Any("Storage", cfg.Name), slog.Any("matchGUID", match.Match.MatchGUID))
		if err := uploadCache.Add(match.Match.MatchGUID); err != nil {
			u.storageFailed(uploadCtx, cfg.Name, err)
		}
		return
	}

	filePath, err := getFilePath()
	if err != nil {
		// Already reported once by the download
		return
	}

	logger.Rlogger.Debug("Uploading replay", slog.Any("matchGUID", match.Match.MatchGUID), slog.Any("filePath", filePath))

	err = storage.UploadReplay(filePath, ReplayUpload{PlayerName: ac.Player.Name(), PlayerIDs: ac.Player.KnownPlayerIDs(), Replay: match})
	switch {
	case err == nil:
		uploadCtx.report.Uploaded++
	case usererr.Is(err, usererr.CodeStorageRejected):
		logger.Rlogger.Error("Upload refused:", slog.Any("err", err))
		uploadCtx.report.add(FailureStorage, cfg.Name, err)
	default:
		logger.Rlogger.Error("Upload error:", slog.Any("err", err))
		u.storageFailed(uploadCtx, cfg.Name, err)
	}

	if err == nil || usererr.Is(err, usererr.CodeStorageRejected) {
		if cacheErr := uploadCache.Add(match.Match.MatchGUID); cacheErr != nil {
			u.storageFailed(uploadCtx, cfg.Name, cacheErr)
		}
	}

	time.Sleep(uploadSleep)
}

func (u *Uploader) getStorages() []UploadStorage {
	logger.FuncDebug()

	var storages []UploadStorage

	knownPlaylists := u.appConfig.BehaviorConfig.KnownPlaylists.Get()

	for _, storageConfig := range u.appConfig.StorageSettings.Get() {
		if !storageConfig.Enabled {
			continue
		}

		var backend UploadStorage

		switch storageConfig.UploadStyle {
		case config.LocalFileCopy:
			backend = NewFileSystem(storageConfig, knownPlaylists)
		default:
			fallthrough
		case config.MultipartUpload, config.PresignedSessionUpload:
			backend = NewWebsite(storageConfig, u.version, knownPlaylists)
		}

		storages = append(storages, backend)
	}

	return storages
}

func (u *Uploader) storageAllowsPlaylist(cfg *config.StorageConfig, storages []UploadStorage, playlist int) bool {
	if cfg.PlaylistFilterStyle != config.PlaylistFilterFollowAny {
		return cfg.AllowsPlaylist(playlist)
	}

	return u.followAnyAllowsPlaylist(cfg, storages, playlist)
}

func (u *Uploader) followAnyAllowsPlaylist(self *config.StorageConfig, storages []UploadStorage, playlist int) bool {
	others := 0

	for _, s := range storages {
		cfg := s.GetConfig()
		if cfg == self || cfg.PlaylistFilterStyle == config.PlaylistFilterFollowAny {
			continue
		}

		others++
		if cfg.AllowsPlaylist(playlist) {
			return true
		}
	}

	return others == 0
}
