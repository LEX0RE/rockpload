package rocket_network

import (
	"encoding/json"
	"log/slog"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/LEX0RE/rockpload/app/tools/logger"
	"github.com/LEX0RE/rockpload/app/tools/usererr"

	"github.com/dank/rlapi"
)

var ErrBusy = usererr.New(usererr.CodeBusy, "Already running", "This account is already being refreshed.", "Wait a few seconds, then try again.", nil)

type PlayerList []*Player

func (pl PlayerList) ToPlayerIDs() []rlapi.PlayerID {
	logger.FuncDebug()

	playerIds := make([]rlapi.PlayerID, 0, len(pl))
	for _, player := range pl {
		if playerID := player.ID(); playerID != nil {
			playerIds = append(playerIds, *playerID)
		}
	}

	return playerIds
}

type CachedMatchEntry struct {
	MatchGUID            string `json:"match_guid"`
	RecordStartTimestamp int64  `json:"record_start_timestamp"`
	Playlist             int    `json:"playlist"`
	Team0Score           int    `json:"team0_score"`
	Team1Score           int    `json:"team1_score"`
}

type LinkedPlatform struct {
	PlayerID   string `json:"player_id"`
	PlayerName string `json:"player_name"`
}

type Player struct {
	PlayerName         string             `json:"player_name"`
	Auth               *Auth              `json:"auth"`
	PlayerID           *rlapi.PlayerID    `json:"player_id,omitempty"`
	LinkedPlatforms    []LinkedPlatform   `json:"linked_platforms,omitempty"`
	MatchHistory       []rlapi.MatchEntry `json:"-"`
	CachedMatchHistory []CachedMatchEntry `json:"cached_match_history,omitempty"`

	lastCheckOnline atomic.Bool

	dataMu sync.RWMutex `json:"-"`
	rpcMu  sync.Mutex   `json:"-"`
	authMu sync.Mutex   `json:"-"`
}

func (p *Player) MarshalJSON() ([]byte, error) {
	logger.FuncDebug()

	type Alias Player

	p.dataMu.RLock()
	defer p.dataMu.RUnlock()

	return json.Marshal((*Alias)(p))
}

func (p *Player) Name() string {
	p.dataMu.RLock()
	defer p.dataMu.RUnlock()

	return p.PlayerName
}

func (p *Player) ID() *rlapi.PlayerID {
	p.dataMu.RLock()
	defer p.dataMu.RUnlock()

	return p.PlayerID
}

func (p *Player) Matches() []rlapi.MatchEntry {
	p.dataMu.RLock()
	defer p.dataMu.RUnlock()

	return p.MatchHistory
}

func (p *Player) CachedMatches() []CachedMatchEntry {
	p.dataMu.RLock()
	defer p.dataMu.RUnlock()

	return p.CachedMatchHistory
}

func (p *Player) MatchEntry(matchGUID string) (rlapi.MatchEntry, bool) {
	logger.FuncDebug()

	matches := p.Matches()

	index := slices.IndexFunc(matches, func(m rlapi.MatchEntry) bool {
		return m.Match.MatchGUID == matchGUID
	})
	if index == -1 {
		return rlapi.MatchEntry{}, false
	}

	return matches[index], true
}

func (p *Player) IsLastCheckOnline() bool {
	return p.lastCheckOnline.Load()
}

func (p *Player) SetLastCheckOnline(online bool) {
	p.lastCheckOnline.Store(online)
}

func NewPlayer(profileId int) *Player {
	logger.FuncDebug()

	p := &Player{PlayerName: "Player", Auth: NewAuth(profileId)}

	return p
}

func (p *Player) SetProfile(profile rlapi.PlayerData) {
	p.dataMu.Lock()
	defer p.dataMu.Unlock()

	p.PlayerName = profile.PlayerName
}

func (p *Player) Reset() {
	logger.FuncDebug()

	p.dataMu.Lock()
	p.PlayerName = "Player"
	p.PlayerID = nil
	p.LinkedPlatforms = nil
	p.MatchHistory = nil
	p.CachedMatchHistory = nil
	p.dataMu.Unlock()

	p.Auth.clearToken()
}

func (p *Player) GetInfo(psyNet *rlapi.PsyNet) (err error) {
	logger.FuncDebug()

	if !p.rpcMu.TryLock() {
		logger.Rlogger.Debug("Duplicate request at the same time, skipping")
		return ErrBusy
	}
	defer p.rpcMu.Unlock()

	var rpc *rlapi.PsyNetRPC
	rpc, playerId, err := GetRPC(psyNet, p)
	if err != nil {
		return err
	}
	p.setPlayerID(playerId)

	defer rpc.Close()

	playerData, err := GetProfiles(rpc, []rlapi.PlayerID{*playerId})
	if err != nil {
		logger.Rlogger.Error("Failed to get profiles:", slog.Any("err", err))
		return err
	}

	p.SetProfile(playerData[0])

	matchHistory, err := GetReplays(rpc)
	if err != nil {
		logger.Rlogger.Error("Failed to get replays:", slog.Any("err", err))
		return err
	}

	sort.Slice(matchHistory, func(i, j int) bool {
		return matchHistory[i].Match.RecordStartTimestamp > matchHistory[j].Match.RecordStartTimestamp
	})

	cachedMatchHistory := make([]CachedMatchEntry, 0, len(matchHistory))
	for _, entry := range matchHistory {
		cachedMatchHistory = append(cachedMatchHistory, CachedMatchEntry{
			MatchGUID:            entry.Match.MatchGUID,
			RecordStartTimestamp: entry.Match.RecordStartTimestamp,
			Playlist:             entry.Match.Playlist,
			Team0Score:           entry.Match.Team0Score,
			Team1Score:           entry.Match.Team1Score,
		})
	}

	p.dataMu.Lock()
	p.MatchHistory = matchHistory
	p.CachedMatchHistory = cachedMatchHistory
	p.dataMu.Unlock()

	return nil
}

func (p *Player) setPlayerID(playerID *rlapi.PlayerID) {
	p.dataMu.Lock()
	defer p.dataMu.Unlock()

	p.PlayerID = playerID
}

func (p *Player) UpdateProfile(psyNet *rlapi.PsyNet) (err error) {
	logger.FuncDebug()

	if !p.rpcMu.TryLock() {
		logger.Rlogger.Debug("Duplicate request at the same time, skipping")
		return ErrBusy
	}
	defer p.rpcMu.Unlock()

	rpc, playerID, err := GetRPC(psyNet, p)
	if err != nil {
		return err
	}
	p.setPlayerID(playerID)

	defer rpc.Close()

	playerData, err := GetProfiles(rpc, []rlapi.PlayerID{*playerID})
	if err != nil {
		logger.Rlogger.Error("Failed to get profiles:", slog.Any("err", err))
		return err
	}

	p.SetProfile(playerData[0])
	return nil
}

func (p *Player) GetProfiles(psyNet *rlapi.PsyNet, playersIds []rlapi.PlayerID) ([]rlapi.PlayerData, error) {
	logger.FuncDebug()

	if !p.rpcMu.TryLock() {
		logger.Rlogger.Debug("Duplicate request at the same time, skipping")
		return nil, nil
	}
	defer p.rpcMu.Unlock()

	var rpc *rlapi.PsyNetRPC
	rpc, _, err := GetRPC(psyNet, p)
	if err != nil {
		return nil, err
	}

	defer rpc.Close()
	profiles, err := GetProfiles(rpc, playersIds)
	if err != nil {
		logger.Rlogger.Error("Failed to get online statuses:", slog.Any("err", err))
		return nil, err
	}

	return profiles, nil
}

func (p *Player) GetRanks(psyNet *rlapi.PsyNet, playersIds []rlapi.PlayerID) ([]rlapi.PlayerWithSkills, error) {
	logger.FuncDebug()

	if !p.rpcMu.TryLock() {
		logger.Rlogger.Debug("Duplicate request at the same time, skipping")
		return nil, nil
	}
	defer p.rpcMu.Unlock()

	var rpc *rlapi.PsyNetRPC
	rpc, _, err := GetRPC(psyNet, p)
	if err != nil {
		return nil, err
	}

	defer rpc.Close()

	platersSkills, err := GetPlayersSkills(rpc, playersIds)
	if err != nil {
		logger.Rlogger.Error("Failed to get online statuses:", slog.Any("err", err))
		return nil, err
	}

	return platersSkills, nil
}

func (p *Player) IsAuthenticated() bool {
	logger.FuncDebug()

	p.authMu.Lock()
	defer p.authMu.Unlock()

	if p.Auth != nil && p.Auth.isAuthenticated() {
		return true
	}

	return false
}

func (p *Player) Equal(otherPlayer *Player) bool {
	logger.FuncDebug()

	if otherPlayer == nil {
		return false
	}

	return p.EqualID(otherPlayer.ID())
}

func (p *Player) EqualID(otherPlayerID *rlapi.PlayerID) bool {
	logger.FuncDebug()

	if otherPlayerID == nil {
		return false
	}

	return p.EqualStringID(otherPlayerID.String())
}

func (p *Player) EqualStringID(otherPlayerStringID string) bool {
	logger.FuncDebug()

	playerID := p.ID()
	if playerID == nil {
		return false
	}

	return strings.EqualFold(playerID.String(), otherPlayerStringID)
}

func (p *Player) LinkPlatform(playerID string, playerName string) bool {
	logger.FuncDebug()

	platform, _, err := rlapi.ParsePlayerID(playerID)
	if err != nil || platform == rlapi.PlatformEpic {
		return false
	}

	linked := LinkedPlatform{PlayerID: playerID, PlayerName: playerName}

	p.dataMu.Lock()
	defer p.dataMu.Unlock()

	for i, existing := range p.LinkedPlatforms {
		existingPlatform, _, _ := rlapi.ParsePlayerID(existing.PlayerID)
		if existingPlatform != platform {
			continue
		}

		if existing == linked {
			return false
		}

		p.LinkedPlatforms[i] = linked
		return true
	}

	p.LinkedPlatforms = append(p.LinkedPlatforms, linked)
	return true
}

func (p *Player) UnlinkPlatform(playerID string) bool {
	logger.FuncDebug()

	p.dataMu.Lock()
	defer p.dataMu.Unlock()

	count := len(p.LinkedPlatforms)
	p.LinkedPlatforms = slices.DeleteFunc(p.LinkedPlatforms, func(l LinkedPlatform) bool {
		return strings.EqualFold(l.PlayerID, playerID)
	})

	return len(p.LinkedPlatforms) != count
}

func (p *Player) KnownPlayerIDs() []string {
	logger.FuncDebug()

	p.dataMu.RLock()
	defer p.dataMu.RUnlock()

	ids := make([]string, 0, len(p.LinkedPlatforms)+1)
	if p.PlayerID != nil {
		ids = append(ids, p.PlayerID.String())
	}

	for _, linked := range p.LinkedPlatforms {
		ids = append(ids, linked.PlayerID)
	}

	return ids
}
