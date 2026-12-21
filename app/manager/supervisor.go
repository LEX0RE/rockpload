package manager

import (
	"github.com/LEX0RE/rockpload/app/rocket_network"
	"github.com/LEX0RE/rockpload/app/tools"
)

const (
	EVENT_ON_RL_DETECTED        tools.EventType = "rl_detected"
	EVENT_ON_RL_PLAYER_DETECTED tools.EventType = "rl_player_detected"
	EVENT_ON_RL_CLOSED          tools.EventType = "rl_closed"
	EVENT_ON_RL_WATCH_FAILED    tools.EventType = "rl_watch_failed"
)

type RLVersionInfo struct {
	GameVersion string `json:"game_version"`
	FeatureSet  string `json:"feature_set"`
	BuildSecret string `json:"build_secret,omitempty"`
}

func (v RLVersionInfo) isComplete() bool {
	return v.GameVersion != "" && v.FeatureSet != ""
}

type RLLogInfo struct {
	VersionInfo  *RLVersionInfo
	AccountFound *rocket_network.Account

	PlatformPlayerID   string
	PlatformPlayerName string
}
