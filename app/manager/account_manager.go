package manager

import (
	"cmp"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"sync"

	"github.com/LEX0RE/rockpload/app/config"
	"github.com/LEX0RE/rockpload/app/constant"
	"github.com/LEX0RE/rockpload/app/rocket_network"
	"github.com/LEX0RE/rockpload/app/tools"
	"github.com/LEX0RE/rockpload/app/tools/logger"
	"github.com/LEX0RE/rockpload/app/tools/usererr"
	"github.com/dank/rlapi"
)

const (
	EVENT_SELECT_ACCOUNT tools.EventType = "select_account"
	EVENT_UNUSED_ACCOUNT tools.EventType = "unused_account"
	EVENT_ADD_ACCOUNT    tools.EventType = "add_account"
	EVENT_DELETE_ACCOUNT tools.EventType = "delete_account"
)

type AccountError struct {
	Account string
	Err     error
}

type RefreshReport struct {
	Refreshed     []string
	SkippedOnline []string
	Failed        []AccountError
}

type AccountManager struct {
	appConfig *config.AppConfig

	psyNetMu          sync.Mutex
	psyNetList        []*rlapi.PsyNet
	lastWorkingPsynet *rlapi.PsyNet
	buildSecret       string

	gameVersionSources []gameVersionSource

	playlistMu sync.Mutex

	EventManager *tools.EventManager
}

func NewAccountManager(appConfig *config.AppConfig) *AccountManager {
	logger.FuncDebug()

	am := &AccountManager{
		appConfig:    appConfig,
		EventManager: tools.NewEventManager(),
		psyNetList:   []*rlapi.PsyNet{},
		buildSecret:  rlapi.NewPsyNet().GetBuildSecret(),

		gameVersionSources: defaultGameVersionSources(),
	}

	var lastWorkingVersion RLVersionInfo
	if err := tools.LoadJSONFilePath(constant.Paths.LastCachedGameVersion, &lastWorkingVersion, false); err != nil {
		logger.Rlogger.Warn("Failed to load PsyNet version info from cache", slog.Any("err", err))
	}

	am.AddPsyNetVersion(toRLVersionInfo(rlapi.NewPsyNet()))
	am.AddPsyNetVersion(lastWorkingVersion)
	am.setBuildSecret(lastWorkingVersion.BuildSecret)

	am.seedKnownPlaylists()

	return am
}

func (am *AccountManager) GetByPlayerName(playerName string) *rocket_network.Account {
	logger.FuncDebug()

	allAccount := am.GetAll()
	for _, a := range allAccount {
		if a != nil && a.Player != nil && a.Player.Name() == playerName {
			return a
		}
	}

	return nil
}

func (am *AccountManager) GetByPlayerID(playerID string) *rocket_network.Account {
	logger.FuncDebug()

	allAccount := am.GetAll()
	for _, a := range allAccount {
		if a == nil || a.Player == nil || a.Player.ID() == nil {
			continue
		}

		if a.Player.EqualStringID(playerID) {
			return a
		}
	}

	return nil
}

func (am *AccountManager) LinkPlatform(ac *rocket_network.Account, playerID string, playerName string) {
	logger.FuncDebug()

	if ac == nil || ac.Player == nil {
		return
	}

	changed := false

	for _, other := range am.GetAll() {
		if other == nil || other.Player == nil || other.Id() == ac.Id() {
			continue
		}

		if other.Player.UnlinkPlatform(playerID) {
			logger.Rlogger.Info("Unlinked platform identity from account", slog.Any("Account", other.AccountName()), slog.Any("PlatformPlayerID", playerID))
			changed = true
		}
	}

	if ac.Player.LinkPlatform(playerID, playerName) {
		logger.Rlogger.Info("Linked platform identity to account", slog.Any("Account", ac.AccountName()), slog.Any("PlatformPlayerID", playerID), slog.Any("PlatformPlayerName", playerName))
		changed = true
	}

	if changed {
		am.appConfig.Save()
	}
}

func (am *AccountManager) GetSelected() *rocket_network.Account {
	logger.FuncDebug()

	if ac, ok := am.appConfig.AccountSettings.Get()[am.appConfig.BehaviorConfig.SelectedAccountId.Get()]; ok {
		return ac
	} else {
		minProfileId := -1

		for _, a := range am.appConfig.AccountSettings.Get() {
			if a.Id() < minProfileId || minProfileId == -1 {
				minProfileId = a.Id()
			}
		}

		if ac, ok := am.appConfig.AccountSettings.Get()[minProfileId]; ok {
			am.appConfig.BehaviorConfig.SelectedAccountId.Set(minProfileId)
			am.EventManager.Notify(EVENT_SELECT_ACCOUNT, minProfileId)
			return ac
		} else {
			newAc := am.Add()
			am.appConfig.BehaviorConfig.SelectedAccountId.Set(newAc.Id())
			am.EventManager.Notify(EVENT_SELECT_ACCOUNT, newAc.Id())
			return newAc
		}
	}
}

func (am *AccountManager) GetUnused() *rocket_network.Account {
	logger.FuncDebug()

	for _, ac := range am.appConfig.AccountSettings.Get() {
		if ac.IsUnused() {
			return ac
		}
	}

	return nil
}

func (am *AccountManager) SetSelected(accountId int) {
	logger.FuncDebug()

	if _, ok := am.appConfig.AccountSettings.Get()[accountId]; ok {
		am.appConfig.BehaviorConfig.SelectedAccountId.Set(accountId)
	} else {
		am.appConfig.BehaviorConfig.SelectedAccountId.Set(0)
	}

	am.EventManager.Notify(EVENT_SELECT_ACCOUNT, am.GetSelected().Id())
	am.appConfig.Save()
}

func (am *AccountManager) SetUnused(accountId int) {
	logger.FuncDebug()

	for _, ac := range am.appConfig.AccountSettings.Get() {
		if ac.IsUnused() {
			ac.Player.SetLastCheckOnline(false)
		}

		ac.SetUnused(false)
	}

	if _, ok := am.appConfig.AccountSettings.Get()[accountId]; ok {
		am.appConfig.AccountSettings.Get()[accountId].SetUnused(true)
	}

	nextUnused := am.GetUnused()
	nextId := -1
	if nextUnused != nil {
		nextId = nextUnused.Id()
	}

	am.EventManager.Notify(EVENT_UNUSED_ACCOUNT, nextId)
	am.appConfig.Save()
}

func (am *AccountManager) GetActives() []*rocket_network.Account {
	logger.FuncDebug()

	actives := make([]*rocket_network.Account, 0, len(am.appConfig.AccountSettings.Get()))
	for _, ac := range am.appConfig.AccountSettings.Get() {
		if ac.IsUnused() || !ac.Player.IsAuthenticated() {
			continue
		}

		actives = append(actives, ac)
	}

	return actives
}

func (am *AccountManager) GetConnectedAccount() []*rocket_network.Account {
	logger.FuncDebug()

	connected := make([]*rocket_network.Account, 0, len(am.appConfig.AccountSettings.Get()))
	for _, ac := range am.appConfig.AccountSettings.Get() {
		if ac.IsConnected() {
			connected = append(connected, ac)
		}
	}

	return connected
}

func (am *AccountManager) GetAll() []*rocket_network.Account {
	logger.FuncDebug()

	all := make([]*rocket_network.Account, 0, len(am.appConfig.AccountSettings.Get()))
	for _, ac := range am.appConfig.AccountSettings.Get() {
		all = append(all, ac)
	}

	slices.SortFunc(all, func(a, b *rocket_network.Account) int {
		return cmp.Compare(a.Id(), b.Id())
	})

	return all
}

func (am *AccountManager) Add() *rocket_network.Account {
	logger.FuncDebug()

	for i := 0; ; i++ {
		if _, ok := am.appConfig.AccountSettings.Get()[i]; !ok {
			temp := maps.Clone(am.appConfig.AccountSettings.Get())
			temp[i] = rocket_network.NewAccount(i)
			am.appConfig.AccountSettings.Set(temp)

			am.EventManager.Notify(EVENT_ADD_ACCOUNT, temp[i].Id())

			return temp[i]
		}
	}
}

func (am *AccountManager) Delete(accountId int) {
	logger.FuncDebug()

	if len(am.appConfig.AccountSettings.Get()) <= 1 {
		return
	}

	if _, ok := am.appConfig.AccountSettings.Get()[accountId]; ok {
		temp := maps.Clone(am.appConfig.AccountSettings.Get())
		accountDeleted := temp[accountId]
		accountDeleted.Player.Reset()

		deletedId := accountDeleted.Id()

		delete(temp, accountId)
		am.appConfig.AccountSettings.Set(temp)

		am.GetSelected()

		am.EventManager.Notify(EVENT_DELETE_ACCOUNT, deletedId)
	}
}

func (am *AccountManager) RefreshMatchHistory(ac *rocket_network.Account) error {
	logger.FuncDebug()

	if ac == nil {
		return fmt.Errorf("no account selected")
	}

	_, err := tryRotatingPsyNet(am, func(psyNet *rlapi.PsyNet) (struct{}, error) {
		return struct{}{}, ac.Player.GetInfo(psyNet)
	})
	if err != nil {
		return err
	}

	am.recordKnownPlaylists(ac.Player.Matches())

	return nil
}

func (am *AccountManager) RefreshInfo() RefreshReport {
	logger.FuncDebug()

	var report RefreshReport

	uploadActiveMap := am.uploadStatusMap()
	for _, ac := range am.GetAll() {
		active, known := uploadActiveMap[ac.Id()]
		if !known {
			if !ac.IsUnused() && ac.Player.Auth.HasTokens() {
				err := ac.Player.Auth.LastError()
				if err == nil {
					err = rocket_network.ErrNotLoggedIn
				}

				report.Failed = append(report.Failed, AccountError{Account: ac.AccountName(), Err: err})
			}

			continue
		}

		if !active {
			report.SkippedOnline = append(report.SkippedOnline, ac.AccountName())
			continue
		}

		_, err := tryRotatingPsyNet(am, func(psyNet *rlapi.PsyNet) (struct{}, error) {
			return struct{}{}, ac.Player.GetInfo(psyNet)
		})

		switch {
		case errors.Is(err, rocket_network.ErrBusy):
			report.Refreshed = append(report.Refreshed, ac.AccountName())
			continue
		case err != nil:
			report.Failed = append(report.Failed, AccountError{Account: ac.AccountName(), Err: err})
			continue
		}

		report.Refreshed = append(report.Refreshed, ac.AccountName())
		am.recordKnownPlaylists(ac.Player.Matches())
	}

	return report
}

func (am *AccountManager) recordKnownPlaylists(matchHistory []rlapi.MatchEntry) {
	logger.FuncDebug()

	ids := make([]int, 0, len(matchHistory))
	for _, entry := range matchHistory {
		ids = append(ids, entry.Match.Playlist)
	}

	am.mergeKnownPlaylistIDs(ids)
}

func (am *AccountManager) seedKnownPlaylists() {
	logger.FuncDebug()

	am.mergeKnownPlaylistIDs(constant.PredefinedPlaylistIDs)
}

func (am *AccountManager) mergeKnownPlaylistIDs(ids []int) {
	logger.FuncDebug()

	am.playlistMu.Lock()
	defer am.playlistMu.Unlock()

	known := slices.Clone(am.appConfig.BehaviorConfig.KnownPlaylists.Get())

	knownSet := make(map[int]bool, len(known))
	for _, entry := range known {
		knownSet[entry.ID] = true
	}

	changed := false
	for _, id := range ids {
		if knownSet[id] {
			continue
		}

		knownSet[id] = true
		known = append(known, config.PlaylistFilterEntry{ID: id, Name: constant.PlaylistName(id)})
		changed = true
	}

	if !changed {
		return
	}

	slices.SortFunc(known, func(a, b config.PlaylistFilterEntry) int { return a.ID - b.ID })
	am.appConfig.BehaviorConfig.KnownPlaylists.Set(known)
}

func (am *AccountManager) RefreshProfile() error {
	logger.FuncDebug()

	unusedAccount := am.GetUnused()
	if unusedAccount != nil || am.appConfig.BehaviorConfig.NoUploadOnline.Get() {
		if unusedAccount != nil {
			_, err := am.onlineStatusFromAccount(unusedAccount)
			return accountError(unusedAccount, err)
		}

		return nil
	}

	var errs []error
	for _, ac := range am.GetAll() {
		if !ac.IsConnected() {
			continue
		}

		_, err := tryRotatingPsyNet(am, func(psyNet *rlapi.PsyNet) (struct{}, error) {
			return struct{}{}, ac.Player.UpdateProfile(psyNet)
		})
		if errors.Is(err, rocket_network.ErrBusy) {
			continue
		}

		errs = append(errs, accountError(ac, err))
	}

	return errors.Join(errs...)
}

func accountError(ac *rocket_network.Account, err error) error {
	if err == nil {
		return nil
	}

	return fmt.Errorf("%s: %w", ac.AccountName(), err)
}

func (am *AccountManager) AddPsyNetVersion(rlVersionInfo RLVersionInfo) {
	logger.FuncDebug()

	am.psyNetMu.Lock()
	defer am.psyNetMu.Unlock()

	am.addPsyNetVersionLocked(rlVersionInfo)
}

// addPsyNetVersionLocked returns the PsyNet using this version, or nil when the version is incomplete
func (am *AccountManager) addPsyNetVersionLocked(rlVersionInfo RLVersionInfo) *rlapi.PsyNet {
	logger.FuncDebug()

	if !rlVersionInfo.isComplete() {
		return nil
	}

	if rlVersionInfo.BuildSecret == "" {
		rlVersionInfo.BuildSecret = am.buildSecret
	}

	for _, psyNet := range am.psyNetList {
		if toRLVersionInfo(psyNet) == rlVersionInfo {
			return psyNet
		}
	}

	newPsyNet := rlapi.NewPsyNet()
	newPsyNet.SetVersion(rlVersionInfo.GameVersion, rlVersionInfo.FeatureSet)
	newPsyNet.SetBuildSecret(rlVersionInfo.BuildSecret)
	am.psyNetList = append(am.psyNetList, newPsyNet)

	return newPsyNet
}

func (am *AccountManager) setBuildSecret(buildSecret string) {
	logger.FuncDebug()

	am.psyNetMu.Lock()
	defer am.psyNetMu.Unlock()

	am.setBuildSecretLocked(buildSecret)
}

func (am *AccountManager) setBuildSecretLocked(buildSecret string) {
	logger.FuncDebug()

	if buildSecret != "" {
		am.buildSecret = buildSecret
	}
}

func (am *AccountManager) uploadStatusMap() map[int]bool {
	logger.FuncDebug()

	uploadActiveMap := make(map[int]bool)
	accountMap := make(map[int]*rocket_network.Account)

	for _, ac := range am.GetActives() {
		uploadActiveMap[ac.Id()] = true
		accountMap[ac.Id()] = ac
	}

	if am.appConfig.BehaviorConfig.NoUploadOnline.Get() {
		unusedAccount := am.GetUnused()
		if unusedAccount != nil {
			if _, err := am.onlineStatusFromAccount(unusedAccount); err != nil {
				logger.Rlogger.Warn("Failed to check the online status with the unused account", slog.Any("err", err))
			}
		}

		for pid := range uploadActiveMap {
			currentAccount := accountMap[pid]

			if currentAccount.Player.ID() != nil && currentAccount.Player.IsLastCheckOnline() {
				logger.Rlogger.Debug("Account could be connected, upload is skipped", slog.Any("Account", currentAccount.AccountName()))
				uploadActiveMap[pid] = false
			}
		}
	}

	return uploadActiveMap
}

func (am *AccountManager) onlineStatusFromAccount(account *rocket_network.Account) (map[rlapi.PlayerID]bool, error) {
	logger.FuncDebug()

	onlineStatus := make(map[rlapi.PlayerID]bool)
	if account == nil || account.Player == nil {
		logger.Rlogger.Debug("Invalid Account for getting Online Status", slog.Any("Account", account))
		return onlineStatus, nil
	}

	logger.Rlogger.Debug("Account is being used to get Online Status", slog.Any("Account", account.AccountName()))

	playerList := []*rocket_network.Player{}
	for _, ac := range am.GetAll() {
		playerList = append(playerList, ac.Player)
	}

	profiles, err := tryRotatingPsyNet(am, func(psyNet *rlapi.PsyNet) ([]rlapi.PlayerData, error) {
		return account.Player.GetProfiles(psyNet, rocket_network.PlayerList(playerList).ToPlayerIDs())
	})
	for _, player := range playerList {
		playerID := player.ID()
		if playerID == nil {
			continue
		}

		for _, profile := range profiles {
			if player.EqualStringID(profile.PlayerID) {
				online := profile.PresenceState == "Online"
				player.SetProfile(profile)
				player.SetLastCheckOnline(online)
				onlineStatus[*playerID] = online
				break
			}
		}
	}

	return onlineStatus, err
}

// tryRotatingPsyNet can run from several goroutines: the requests run without the lock, only the list changes take it
func tryRotatingPsyNet[T any](am *AccountManager, request func(*rlapi.PsyNet) (T, error)) (T, error) {
	logger.FuncDebug()

	attempts := am.psyNetCount()
	tried := make(map[*rlapi.PsyNet]bool)
	var result T
	var err error

	for range attempts {
		currPsyNet := am.currentPsyNet()
		tried[currPsyNet] = true

		result, err = request(currPsyNet)
		if err == nil {
			am.updateLastWorkingPsyNet(currPsyNet)
			return result, nil
		}

		if !isPsyNetVersionError(err) {
			return result, err
		}

		if attempts < 2 {
			break
		}

		logger.Rlogger.Info("PsyNet version info seems not good, trying with another one")
		am.rotatePsyNet(currPsyNet)
	}

	for _, source := range am.gameVersionSources {
		remoteVersion, remoteErr := source.fetch()
		if remoteErr != nil {
			logger.Rlogger.Warn("Failed to fetch fallback PsyNet version", slog.String("source", source.name), slog.Any("err", remoteErr))
			continue
		}

		remotePsyNet := am.addRemotePsyNet(remoteVersion)
		if remotePsyNet == nil || tried[remotePsyNet] {
			logger.Rlogger.Info("Fallback PsyNet version is not usable or was already tried", slog.String("source", source.name), slog.String("game_version", remoteVersion.GameVersion))
			continue
		}
		tried[remotePsyNet] = true

		logger.Rlogger.Info("Trying fallback PsyNet version", slog.String("source", source.name), slog.String("game_version", remoteVersion.GameVersion))

		result, err = request(remotePsyNet)
		if err == nil {
			am.updateLastWorkingPsyNet(remotePsyNet)
			return result, nil
		}

		if !isPsyNetVersionError(err) {
			return result, err
		}
	}

	logger.Rlogger.Info("Error with current PsyNet and no other PsyNet version found")
	return result, err
}

func isPsyNetVersionError(err error) bool {
	if errors.Is(err, rocket_network.ErrBusy) {
		return false
	}

	var userErr *usererr.Error
	if errors.As(err, &userErr) && strings.HasPrefix(string(userErr.Code), "login.") {
		return false
	}

	return true
}

func (am *AccountManager) psyNetCount() int {
	logger.FuncDebug()

	am.psyNetMu.Lock()
	defer am.psyNetMu.Unlock()

	am.ensurePsyNetLocked()

	return len(am.psyNetList)
}

func (am *AccountManager) currentPsyNet() *rlapi.PsyNet {
	logger.FuncDebug()

	am.psyNetMu.Lock()
	defer am.psyNetMu.Unlock()

	am.ensurePsyNetLocked()

	return am.psyNetList[0]
}

func (am *AccountManager) ensurePsyNetLocked() {
	if len(am.psyNetList) <= 0 {
		am.addPsyNetVersionLocked(toRLVersionInfo(rlapi.NewPsyNet()))
	}
}

func (am *AccountManager) rotatePsyNet(failed *rlapi.PsyNet) {
	logger.FuncDebug()

	am.psyNetMu.Lock()
	defer am.psyNetMu.Unlock()

	if len(am.psyNetList) < 2 || am.psyNetList[0] != failed {
		return
	}

	am.psyNetList = append(am.psyNetList[1:], failed)
}

// addRemotePsyNet does not keep the fetched build secret for the other versions: it is only trusted once it worked
func (am *AccountManager) addRemotePsyNet(remoteVersion RLVersionInfo) *rlapi.PsyNet {
	logger.FuncDebug()

	am.psyNetMu.Lock()
	defer am.psyNetMu.Unlock()

	return am.addPsyNetVersionLocked(remoteVersion)
}

func (am *AccountManager) updateLastWorkingPsyNet(psynet *rlapi.PsyNet) {
	logger.FuncDebug()

	if psynet == nil {
		return
	}

	am.psyNetMu.Lock()
	defer am.psyNetMu.Unlock()

	if am.lastWorkingPsynet != nil && toRLVersionInfo(am.lastWorkingPsynet) == toRLVersionInfo(psynet) {
		return
	}

	am.lastWorkingPsynet = psynet
	am.setBuildSecretLocked(psynet.GetBuildSecret())

	if err := tools.SaveJSONFilePath(constant.Paths.LastCachedGameVersion, toRLVersionInfo(am.lastWorkingPsynet)); err != nil {
		logger.Rlogger.Warn("Failed to save PsyNet version info to cache", slog.Any("err", err))
	} else {
		newGameVersion, newFeatureSet := psynet.GetVersion()
		logger.Rlogger.Info("Last working PsyNet version cached", slog.Any("game_version", newGameVersion), slog.Any("feature_set", newFeatureSet))
	}
}

func (am *AccountManager) EnsureConnected() {
	logger.FuncDebug()

	for _, ac := range am.GetAll() {
		ac.EnsureConnected()
	}
}

func toRLVersionInfo(psyNet *rlapi.PsyNet) RLVersionInfo {
	gameVersion, featureSet := psyNet.GetVersion()
	return RLVersionInfo{
		GameVersion: gameVersion,
		FeatureSet:  featureSet,
		BuildSecret: psyNet.GetBuildSecret(),
	}
}
