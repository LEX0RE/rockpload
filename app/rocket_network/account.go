package rocket_network

import (
	"encoding/json"
	"strconv"
	"sync/atomic"

	"github.com/LEX0RE/rockpload/app/tools/logger"
)

type Account struct {
	Player *Player `json:"player"`

	unused atomic.Bool
}

type accountJSON struct {
	Player   *Player `json:"player"`
	IsUnused bool    `json:"is_unused,omitempty"`
}

func NewAccount(profileId int) *Account {
	logger.FuncDebug()

	ac := &Account{Player: NewPlayer(profileId)}
	return ac
}

func (ac *Account) MarshalJSON() ([]byte, error) {
	logger.FuncDebug()

	return json.Marshal(accountJSON{Player: ac.Player, IsUnused: ac.IsUnused()})
}

func (ac *Account) UnmarshalJSON(data []byte) error {
	logger.FuncDebug()

	aux := accountJSON{Player: ac.Player}
	if err := json.Unmarshal(data, &aux); err != nil {
		return err
	}

	ac.Player = aux.Player
	ac.unused.Store(aux.IsUnused)

	return nil
}

func (ac *Account) IsUnused() bool {
	return ac.unused.Load()
}

func (ac *Account) SetUnused(unused bool) {
	ac.unused.Store(unused)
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
