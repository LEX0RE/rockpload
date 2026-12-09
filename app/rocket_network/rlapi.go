package rocket_network

import (
	"context"
	"log/slog"
	"time"

	"github.com/LEX0RE/rockpload/app/tools/logger"
	"github.com/LEX0RE/rockpload/app/tools/usererr"

	"github.com/dank/rlapi"
)

func GetRPC(psyNet *rlapi.PsyNet, p *Player) (*rlapi.PsyNetRPC, *rlapi.PlayerID, error) {
	logger.FuncDebug()

	logger.Rlogger.Info("Log in to player account", slog.Any("PlayerName", p.Name()), slog.Any("PlayerID", p.ID()), slog.Any("Online", p.IsLastCheckOnline()))

	if !p.IsAuthenticated() {
		logger.Rlogger.Error("No valid authentication token found. Please retrieve a new token.")
		return nil, nil, p.loginError()
	}

	eosToken := p.Auth.getValidToken()
	if eosToken == nil {
		return nil, nil, p.loginError()
	}

	rpc, err := psyNet.AuthPlayer(eosToken.AccessToken, eosToken.AccountID, "")
	if err != nil {
		logger.Rlogger.Error("Failed to authenticate player:", slog.Any("err", err))
		return nil, nil, usererr.New(usererr.CodeRLServers, "Couldn't connect to Rocket League servers",
			"Rocket League servers did not accept the session.",
			"This often happens right after a Rocket League update: update Rockpload, or wait a bit and try again (Rockpload looks up the new game version by itself). If it keeps happening, report it with your logs.", err)
	}

	pid := rlapi.NewPlayerID(rlapi.PlatformEpic, eosToken.AccountID)
	return rpc, &pid, nil
}

func (p *Player) loginError() error {
	if err := p.Auth.LastError(); err != nil {
		return err
	}

	return ErrNotLoggedIn
}

func rlRequestError(what string, err error) error {
	return usererr.New(usererr.CodeRLServers, "Couldn't reach Rocket League servers",
		"Rocket League servers did not send "+what+".",
		"Try again in a moment. If it keeps failing, Rocket League servers may be down or in maintenance.", err)
}

func GetReplays(rpc *rlapi.PsyNetRPC) (matchHistory []rlapi.MatchEntry, err error) {
	logger.FuncDebug()

	apiCtx, apiCancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer apiCancel()

	matchHistory, err = rpc.GetMatchHistory(apiCtx)
	if err != nil {
		logger.Rlogger.Error("Failed to get match history", slog.Any("error", err))
		return nil, rlRequestError("the match history", err)
	}

	return matchHistory, nil
}

func GetProfiles(rpc *rlapi.PsyNetRPC, playerIDs []rlapi.PlayerID) (profiles []rlapi.PlayerData, err error) {
	logger.FuncDebug()

	apiCtx, apiCancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer apiCancel()

	profiles, err = rpc.GetProfiles(apiCtx, playerIDs)
	if err != nil {
		logger.Rlogger.Error("Failed to get profiles:", slog.Any("err", err))
		return nil, rlRequestError("the player profiles", err)
	}

	return profiles, nil
}

func GetShops(rpc *rlapi.PsyNetRPC) (shops *rlapi.GetStandardShopsResponse, err error) {
	logger.FuncDebug()

	apiCtx, apiCancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer apiCancel()

	shops, err = rpc.GetStandardShops(apiCtx)
	if err != nil {
		logger.Rlogger.Error("Failed to get shops", slog.Any("error", err))
		return nil, err
	}

	return shops, nil
}

func GetPlayersSkills(rpc *rlapi.PsyNetRPC, playerIDs []rlapi.PlayerID) (playersSkills []rlapi.PlayerWithSkills, err error) {
	logger.FuncDebug()

	apiCtx, apiCancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer apiCancel()

	playersSkills, err = rpc.GetPlayersSkills(apiCtx, playerIDs)
	if err != nil {
		logger.Rlogger.Error("Failed to get players skills", slog.Any("error", err))
		return nil, err
	}

	return playersSkills, nil
}
