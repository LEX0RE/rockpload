package rocket_network

import (
	"encoding/json"
	"strconv"

	"github.com/LEX0RE/rockpload/app/tools/logger"
)

type Account struct {
	Player   *Player `json:"player"`
	IsUnused bool    `json:"is_unused,omitempty"`
}

func NewAccount(profileId int) *Account {
	logger.FuncDebug()

	ac := &Account{IsUnused: false, Player: NewPlayer(profileId)}
	return ac
}

func (ac *Account) UnmarshalJSON(data []byte) error {
	logger.FuncDebug()

	type Alias Account
	aux := (*Alias)(ac)

	return json.Unmarshal(data, &aux)
}

func (ac *Account) AccountName() string {
	if ac.Player == nil || ac.Player.Auth == nil {
		return "Unknown"
	}

	idName := ""
	if ac.Player.Auth.ProfileId >= 0 {
		idName = " (ID: " + strconv.Itoa(ac.Player.Auth.ProfileId) + ")"
	}

	playerName := ac.Player.Name()
	if playerName == "" {
		return "Player" + idName
	}

	return playerName + " (ID: " + strconv.Itoa(ac.Player.Auth.ProfileId) + ")"
}

func (ac *Account) IsConnected() bool {
	return ac.ConnectionState() == AuthStateConnected
}

func (ac *Account) ConnectionState() AuthState {
	logger.FuncDebug()

	state := ac.Player.Auth.State()
	if state != AuthStateUnknown {
		return state
	}

	if ac.Player.Auth.HasTokens() {
		return AuthStateConnecting
	}

	return AuthStateDisconnected
}

func (ac *Account) EnsureConnected() bool {
	logger.FuncDebug()

	return ac.Player.Auth.EnsureConnected()
}

func (ac *Account) Id() int {
	logger.FuncDebug()

	return ac.Player.Auth.ProfileId
}
