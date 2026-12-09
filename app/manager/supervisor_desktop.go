//go:build !android && !ios

package manager

import (
	"bufio"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/LEX0RE/rockpload/app/config"
	"github.com/LEX0RE/rockpload/app/rlgame"
	"github.com/LEX0RE/rockpload/app/tools"
	"github.com/LEX0RE/rockpload/app/tools/logger"
	"github.com/LEX0RE/rockpload/app/tools/rtime"
	"github.com/LEX0RE/rockpload/app/tools/usererr"

	"github.com/dank/rlapi"
	"github.com/fsnotify/fsnotify"
	ps "github.com/mitchellh/go-ps"
)

const (
	ProcessSupervisorCheckTime = time.Second * 5
	MinFlickerSameState        = 3
)

type RLSupervisor struct {
	*rtime.Looper

	LastRLRunningState bool

	EventManager *tools.EventManager
	RLLogInfo    *RLLogInfo

	appConfig      *config.AppConfig
	accountManager *AccountManager

	rlLogsFolder     []string
	rlLogReader      map[string]*rlLogReader
	positionLogMutex sync.Mutex

	stateFlickerCount int
}

type rlLogReader struct {
	lastReadPosition int64
	isInit           bool
}

type RLPlayerLogInfo struct {
	Name      string
	ID        string
	IsPrimary bool
}

func NewRLSupervisor(appConfig *config.AppConfig, accountManager *AccountManager) *RLSupervisor {
	logger.FuncDebug()

	rls := &RLSupervisor{
		LastRLRunningState: false,
		EventManager:       tools.NewEventManager(),
		RLLogInfo:          &RLLogInfo{},
		appConfig:          appConfig,
		accountManager:     accountManager,
		rlLogsFolder:       []string{},
		rlLogReader:        make(map[string]*rlLogReader),
		positionLogMutex:   sync.Mutex{},
	}

	rls.Looper = rtime.NewLooper(ProcessSupervisorCheckTime, rls.Supervise, rls.Supervise, nil, 0, 0)

	go rls.superviseLog()

	return rls
}

func (rls *RLSupervisor) Supervise() {
	logger.FuncDebug()

	running := rls.isRLRunning()

	if running != rls.LastRLRunningState {
		rls.stateFlickerCount++

		if rls.stateFlickerCount >= MinFlickerSameState {
			rls.LastRLRunningState = running
			rls.stateFlickerCount = 0

			if running {
				rls.onRLDetected()
			} else {
				rls.onRLClose()
			}
		}
	} else {
		rls.stateFlickerCount = 0
	}

	if rls.LastRLRunningState {
		rls.checkLogsFallback()
	}
}

func (rls *RLSupervisor) isRLRunning() bool {
	logger.FuncDebug()

	processes, err := ps.Processes()
	if err != nil {
		return false
	}

	for _, p := range processes {
		rawName := p.Executable()

		if len(rawName) == 0 || (rawName[0] != 'R' && rawName[0] != 'r') {
			continue
		}

		ext := filepath.Ext(rawName)
		nameWithoutExt := strings.TrimSuffix(rawName, ext)
		cleanName := strings.ToLower(nameWithoutExt)

		if cleanName == "rocketleague" || cleanName == "rocket league" {
			return true
		}
	}

	return false
}

func (rls *RLSupervisor) checkLogsFallback() {
	if len(rls.rlLogsFolder) == 0 {
		return
	}

	for _, logFolder := range rls.rlLogsFolder {
		filePath := filepath.Join(logFolder, rlgame.LaunchLogName)
		stat, err := os.Stat(filePath)

		if err == nil {
			rls.positionLogMutex.Lock()
			lastPos := rls.rlLogReader[filePath].lastReadPosition
			rls.positionLogMutex.Unlock()

			if stat.Size() != lastPos {
				logger.Rlogger.Debug("Fallback triggered: Missed log write detected")
				rls.processLogFile(filePath)
			}
		}
	}
}

func (rls *RLSupervisor) onRLDetected() {
	logger.FuncDebug()

	logger.Rlogger.Debug("Rocket League program detected")
	rls.linkPlatformsFromLogs()
	rls.EventManager.Notify(EVENT_ON_RL_DETECTED, nil)
}

func (rls *RLSupervisor) verifyRLPlayerDetected(logInfo *RLPlayerLogInfo) {
	logger.FuncDebug()

	if byIDFound := rls.accountManager.GetByPlayerID(logInfo.ID); byIDFound != nil {
		if rls.RLLogInfo.AccountFound != nil && rls.RLLogInfo.AccountFound.Id() != byIDFound.Id() {
			rls.RLLogInfo.AccountFound.Player.SetLastCheckOnline(false)
		}

		rls.RLLogInfo.AccountFound = byIDFound
	}

	if rls.RLLogInfo.AccountFound == nil {
		return
	}

	if rls.RLLogInfo.PlatformPlayerID != "" {
		rls.accountManager.LinkPlatform(rls.RLLogInfo.AccountFound, rls.RLLogInfo.PlatformPlayerID, rls.RLLogInfo.PlatformPlayerName)
	}

	if !rls.LastRLRunningState {
		return
	}

	if !rls.RLLogInfo.AccountFound.Player.IsLastCheckOnline() {
		rls.RLLogInfo.AccountFound.Player.SetLastCheckOnline(true)

		logger.Rlogger.Debug("Rocket League Player Account Online detected", slog.Any("Player", rls.RLLogInfo.AccountFound.AccountName()))
		rls.EventManager.Notify(EVENT_ON_RL_PLAYER_DETECTED, rls.RLLogInfo.AccountFound)
	}
}

func (rls *RLSupervisor) onRLClose() {
	logger.FuncDebug()

	if rls.RLLogInfo.AccountFound != nil {
		rls.RLLogInfo.AccountFound.Player.SetLastCheckOnline(false)
	}

	rls.resetMemory()
	rls.linkPlatformsFromLogs()
	rls.EventManager.Notify(EVENT_ON_RL_CLOSED, nil)
}

func (rls *RLSupervisor) superviseLog() {
	logger.FuncDebug()

	rls.resetMemory()
	rls.updateRLLogsFolder()
	rls.linkPlatformsFromLogs()

	if len(rls.rlLogsFolder) == 0 {
		return
	}

	watcher, err := fsnotify.NewWatcher()
	if err != nil {
		logger.Rlogger.Error("Failed to watch the Rocket League logs", slog.Any("err", err))
		rls.EventManager.Notify(EVENT_ON_RL_WATCH_FAILED, usererr.New(usererr.CodeRLWatcher, "Can't follow Rocket League",
			"Rockpload can't watch the Rocket League log files, so it won't see the game being used or closed.",
			"Restart Rockpload. On Linux, this happens when the inotify limit is reached: raise fs.inotify.max_user_instances, or close other apps watching many files.", err))
		return
	}
	defer watcher.Close()

	for _, logFolder := range rls.rlLogsFolder {
		if err := watcher.Add(logFolder); err != nil {
			logger.Rlogger.Warn("Failed to watch a Rocket League log folder", slog.String("Folder", logFolder), slog.Any("err", err))
		}
	}

	for {
		select {
		case event, ok := <-watcher.Events:
			if !ok {
				return
			}

			if !rls.LastRLRunningState {
				continue
			}

			if strings.Contains(event.Name, rlgame.LaunchLogName) {
				if event.Op&(fsnotify.Write|fsnotify.Create|fsnotify.Chmod) != 0 {
					rls.processLogFile(event.Name)
				}
			}

		case err, ok := <-watcher.Errors:
			if !ok {
				return
			}

			logger.Rlogger.Debug("Error got while watching RL logs file", slog.Any("err", err))
			return
		}
	}
}

func (rls *RLSupervisor) resetMemory() {
	logger.FuncDebug()

	for key := range rls.rlLogReader {
		rls.rlLogReader[key].lastReadPosition = -1
		rls.rlLogReader[key].isInit = false
	}

	rls.RLLogInfo = &RLLogInfo{}
}

func (rls *RLSupervisor) updateRLLogsFolder() {
	logger.FuncDebug()

	rls.rlLogsFolder = []string{}

	for _, path := range rlgame.LogsFolders() {
		rls.rlLogsFolder = append(rls.rlLogsFolder, path)
		rls.rlLogReader[filepath.Join(path, rlgame.LaunchLogName)] = &rlLogReader{lastReadPosition: -1, isInit: false}
	}

	if len(rls.rlLogsFolder) == 0 {
		logger.Rlogger.Debug("No logs folder found for Rocket League on the system")
	}
}

func (rls *RLSupervisor) processLogFile(filePath string) {
	logger.FuncDebug()

	rls.positionLogMutex.Lock()
	defer rls.positionLogMutex.Unlock()

	file, err := os.Open(filePath)
	if err != nil {
		return
	}
	defer file.Close()

	stat, err := file.Stat()
	if err != nil {
		return
	}

	doAnalyze := true
	if rls.rlLogReader[filePath].lastReadPosition < 0 {
		rls.rlLogReader[filePath].lastReadPosition = 0
		doAnalyze = false
	}

	if stat.Size() < rls.rlLogReader[filePath].lastReadPosition {
		rls.rlLogReader[filePath].lastReadPosition = 0
	}

	if !rls.rlLogReader[filePath].isInit && doAnalyze {
		rls.rlLogReader[filePath].isInit = true
		rls.rlLogReader[filePath].lastReadPosition = 0
	}

	_, err = file.Seek(rls.rlLogReader[filePath].lastReadPosition, io.SeekStart)
	if err != nil {
		return
	}

	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		line := scanner.Text()

		if doAnalyze {
			rls.analyzeLogLine(line)
		}
	}

	if err := scanner.Err(); err != nil {
		logger.Rlogger.Error("Error while scanning RL logs file", slog.Any("err", err))
	}

	if newPos, err := file.Seek(0, io.SeekCurrent); err == nil {
		rls.rlLogReader[filePath].lastReadPosition = newPos
	}
}

func (rls *RLSupervisor) analyzeLogLine(line string) {
	logger.FuncDebug()

	if strings.Contains(line, "GPsyonixBuildID") {
		rls.updateGameVersion(line)
	}

	if strings.Contains(line, "Using feature set") {
		rls.updateFeatureSet(line)
	}

	rls.updateLoginPlayerInfo(line)
	rls.updateEpicLoginPlayerInfo(line)
}

func (rls *RLSupervisor) updateEpicLoginPlayerInfo(logLine string) {
	logger.FuncDebug()

	epicID := parseEpicConnectLine(logLine)
	if epicID == "" {
		return
	}

	rls.verifyRLPlayerDetected(&RLPlayerLogInfo{ID: epicID})
}

func (rls *RLSupervisor) updateLoginPlayerInfo(logLine string) {
	logger.FuncDebug()

	logInfo := parseLoginPlayerLine(logLine)
	if logInfo == nil {
		return
	}

	if !isEpicPlayerID(logInfo.ID) && logInfo.IsPrimary {
		if rls.RLLogInfo == nil {
			rls.RLLogInfo = &RLLogInfo{}
		}

		rls.RLLogInfo.PlatformPlayerID = logInfo.ID
		rls.RLLogInfo.PlatformPlayerName = logInfo.Name
	}

	if isEpicPlayerID(logInfo.ID) {
		rls.verifyRLPlayerDetected(logInfo)
	}
}

func (rls *RLSupervisor) linkPlatformsFromLogs() {
	logger.FuncDebug()

	for _, logFolder := range rls.rlLogsFolder {
		logFiles, err := filepath.Glob(filepath.Join(logFolder, "Launch*.log"))
		if err != nil {
			continue
		}

		sort.SliceStable(logFiles, func(i, j int) bool {
			return fileModTime(logFiles[i]).Before(fileModTime(logFiles[j]))
		})

		for _, logFile := range logFiles {
			rls.linkPlatformsFromLog(logFile)
		}
	}
}

func (rls *RLSupervisor) linkPlatformsFromLog(filePath string) {
	logger.FuncDebug()

	file, err := os.Open(filePath)
	if err != nil {
		return
	}
	defer file.Close()

	var platformInfo *RLPlayerLogInfo

	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		line := scanner.Text()

		if logInfo := parseLoginPlayerLine(line); logInfo != nil && logInfo.IsPrimary && !isEpicPlayerID(logInfo.ID) {
			platformInfo = logInfo
			continue
		}

		if platformInfo == nil {
			continue
		}

		if epicID := parseEpicConnectLine(line); epicID != "" {
			if ac := rls.accountManager.GetByPlayerID(epicID); ac != nil {
				rls.accountManager.LinkPlatform(ac, platformInfo.ID, platformInfo.Name)
			}

			platformInfo = nil
		}
	}

	if err := scanner.Err(); err != nil {
		logger.Rlogger.Debug("Error while scanning RL logs file for linked platforms", slog.Any("file", filePath), slog.Any("err", err))
	}
}

func fileModTime(filePath string) time.Time {
	stat, err := os.Stat(filePath)
	if err != nil {
		return time.Time{}
	}

	return stat.ModTime()
}

func isEpicPlayerID(playerID string) bool {
	return strings.HasPrefix(playerID, string(rlapi.PlatformEpic)+"|")
}

func parseEpicConnectLine(logLine string) string {
	if !strings.Contains(logLine, "Connect login result") {
		return ""
	}

	_, after, ok := strings.Cut(logLine, "'EOS_Success' for player '")
	if !ok {
		return ""
	}

	playerID, _, ok := strings.Cut(after, "'")
	if !ok || playerID == "" {
		return ""
	}

	return rlapi.NewPlayerID(rlapi.PlatformEpic, playerID).String()
}

func parseLoginPlayerLine(logLine string) *RLPlayerLogInfo {
	if !strings.Contains(logLine, "HandleLocalPlayerLoginStatusChanged") || !strings.Contains(logLine, "LS_LoggedIn") || !strings.Contains(logLine, "PlayerName=") {
		return nil
	}

	logInfo := &RLPlayerLogInfo{}

	words := strings.FieldsSeq(logLine)
	for word := range words {
		if after, ok := strings.CutPrefix(word, "PlayerName="); ok {
			logInfo.Name = after
		}

		if after, ok := strings.CutPrefix(word, "PlayerID="); ok {
			parts := strings.Split(after, "|")

			if len(parts) >= 2 && parts[0] != "" && parts[1] != "" {
				logInfo.ID = parts[0] + "|" + parts[1] + "|0"
			}
		}

		if after, ok := strings.CutPrefix(word, "IsPrimary="); ok {
			logInfo.IsPrimary = strings.ToLower(after) == "true"
		}
	}

	if logInfo.ID == "" || strings.HasPrefix(logInfo.ID, "Unknown") {
		return nil
	}

	return logInfo
}

func (rls *RLSupervisor) updateGameVersion(logLine string) {
	logger.FuncDebug()

	splitted := strings.Split(logLine, " ")

	if len(splitted) != 3 || splitted[1] != "GPsyonixBuildID" {
		return
	}

	if rls.RLLogInfo == nil {
		rls.RLLogInfo = &RLLogInfo{}
	}

	if rls.RLLogInfo.VersionInfo == nil {
		rls.RLLogInfo.VersionInfo = &RLVersionInfo{}
	}

	if rls.RLLogInfo.VersionInfo.GameVersion != splitted[2] {
		rls.RLLogInfo.VersionInfo.GameVersion = splitted[2]

		logger.Rlogger.Debug("Rocket League Game Version detected", slog.Any("Version", rls.RLLogInfo.VersionInfo.GameVersion))
		rls.accountManager.AddPsyNetVersion(*rls.RLLogInfo.VersionInfo)
	}
}

func (rls *RLSupervisor) updateFeatureSet(logLine string) {
	logger.FuncDebug()

	splitted := strings.Split(logLine, " ")

	if len(splitted) != 6 || splitted[3] != "feature" || splitted[4] != "set" {
		return
	}

	if rls.RLLogInfo == nil {
		rls.RLLogInfo = &RLLogInfo{}
	}

	if rls.RLLogInfo.VersionInfo == nil {
		rls.RLLogInfo.VersionInfo = &RLVersionInfo{}
	}

	if rls.RLLogInfo.VersionInfo.FeatureSet != splitted[5] {
		rls.RLLogInfo.VersionInfo.FeatureSet = splitted[5]

		logger.Rlogger.Debug("Rocket League Feature Set detected", slog.Any("FeatureSet", rls.RLLogInfo.VersionInfo.FeatureSet))
		rls.accountManager.AddPsyNetVersion(*rls.RLLogInfo.VersionInfo)
	}
}
