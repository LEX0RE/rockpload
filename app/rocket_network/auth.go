package rocket_network

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/LEX0RE/rockpload/app/constant"
	"github.com/LEX0RE/rockpload/app/tools"
	"github.com/LEX0RE/rockpload/app/tools/logger"

	"github.com/dank/rlapi"
)

const (
	EventUserAuthenticated tools.EventType = "user_authenticated"
	EventAuthStateChanged  tools.EventType = "auth_state_changed"

	TokenFilePrefix = "token_profile_"

	REFRESH_MARGIN = 15 * time.Minute
)

var AuthEventManager *tools.EventManager

type AuthState int32

const (
	AuthStateUnknown AuthState = iota
	AuthStateConnecting
	AuthStateConnected
	AuthStateDisconnected
)

type Auth struct {
	ProfileId  int                       `json:"profile_id"`
	egsToken   *rlapi.TokenResponse      `json:"-"`
	eosToken   *rlapi.EOSTokenResponse   `json:"-"`
	deviceAuth *rlapi.DeviceAuthResponse `json:"-"`
	egs        *rlapi.EGS                `json:"-"`
	logger     *slog.Logger              `json:"-"`

	fileEOSMu sync.Mutex `json:"-"`
	fileEGSMu sync.Mutex `json:"-"`
	eosMu     sync.Mutex `json:"-"`
	egsMu     sync.Mutex `json:"-"`

	state atomic.Int32
}

type AuthTokenPath struct {
	EGS string
	EOS string
}

func NewAuth(profileId int) (a *Auth) {
	logger.FuncDebug()

	if AuthEventManager == nil {
		AuthEventManager = tools.NewEventManager()
	}

	a = &Auth{ProfileId: profileId, egs: rlapi.NewEGS(), logger: logger.Rlogger.With("profileId", profileId)}
	_ = a.isAuthenticated()

	return a
}

func (a *Auth) UnmarshalJSON(data []byte) error {
	logger.FuncDebug()

	type Alias Auth

	aux := (*Alias)(a)

	if err := json.Unmarshal(data, &aux); err != nil {
		return err
	}

	a.logger = logger.Rlogger.With("profileId", a.ProfileId)

	if AuthEventManager == nil {
		AuthEventManager = tools.NewEventManager()
	}

	a.egs = rlapi.NewEGS()

	return nil
}

func (a *Auth) State() AuthState {
	return AuthState(a.state.Load())
}

func (a *Auth) setState(state AuthState) {
	logger.FuncDebug()

	previous := AuthState(a.state.Swap(int32(state)))
	if previous != state && AuthEventManager != nil {
		AuthEventManager.Notify(EventAuthStateChanged, a.ProfileId)
	}
}

func (a *Auth) EnsureConnected() bool {
	logger.FuncDebug()

	if a.State() != AuthStateConnected && a.HasTokens() {
		a.setState(AuthStateConnecting)
	}

	return a.getValidToken() != nil
}

func (a *Auth) HasTokens() bool {
	logger.FuncDebug()

	if a.State() == AuthStateConnected {
		return true
	}

	tokenPath := a.tokenPath()
	if _, err := os.Stat(tokenPath.EGS); err == nil {
		return true
	}

	if _, err := os.Stat(tokenPath.EOS); err == nil {
		return true
	}

	return false
}

func (a *Auth) OpenDeviceAuth() {
	logger.FuncDebug()

	tools.OpenBrowser(a.deviceAuth.VerificationURI)
}

func (a *Auth) OpenAuth() {
	logger.FuncDebug()

	defer func() {
		if r := recover(); r != nil {
			a.logger.Error("Recovered from panic:", r)
		}
	}()

	if runtime.GOOS != "android" && runtime.GOOS != "ios" {
		if err := a.openAutoAuth(); err != nil {
			a.logger.Error("Failed to retrieve token from auto browser (will try manually):", slog.Any("err", err))
			a.openAuthURL()
		}
	} else {
		a.openAuthURL()
	}
}

func (a *Auth) AuthenticateWithAuthCode(authCode string) (err error) {
	logger.FuncDebug()

	auth, err := a.egs.AuthenticateWithCode(strings.TrimSpace(strings.ReplaceAll(authCode, "\"", "")))
	if err != nil {
		a.logger.Error("Failed to authenticate with code:", slog.Any("err", err))
		return err
	}

	a.setEGSToken(auth)

	if err = a.refreshEGSAccess(); err != nil {
		a.logger.Error("Failed to exchange to EOS Token:", slog.Any("err", err))
		return err
	}

	AuthEventManager.Notify(EventUserAuthenticated, nil)

	return nil
}

func (a *Auth) AuthenticateWithDeviceCode(ctx context.Context) error {
	logger.FuncDebug()

	if a.deviceAuth == nil {
		return fmt.Errorf("no device code, get one first")
	}

	device := *a.deviceAuth
	interval := max(device.Interval, 1)
	deadline := time.Now().Add(time.Duration(device.ExpiresIn) * time.Second)

	singlePoll := device
	singlePoll.Interval = interval
	singlePoll.ExpiresIn = interval

	for time.Now().Before(deadline) {
		if err := ctx.Err(); err != nil {
			return err
		}

		eosToken, err := a.egs.WaitForDeviceAuthorization(&singlePoll)
		if err != nil {
			continue
		}

		a.setEOSToken(eosToken)
		AuthEventManager.Notify(EventUserAuthenticated, nil)

		return nil
	}

	err := fmt.Errorf("the device code expired before it was authorized")
	a.logger.Error("Failed to authenticate with device code", slog.Any("err", err))

	return err
}

func (a *Auth) GetDeviceCode() (deviceAuth *rlapi.DeviceAuthResponse, err error) {
	logger.FuncDebug()

	a.deviceAuth, err = a.egs.AuthenticateWithDevice()
	if err != nil {
		a.logger.Error("Failed to get device code", slog.Any("err", err))
		return nil, err
	}

	return a.deviceAuth, nil
}

func (a *Auth) isAuthenticated() bool {
	logger.FuncDebug()

	if a.getValidToken() != nil {
		return true
	}

	return false
}

func (a *Auth) clearToken() {
	logger.FuncDebug()

	a.eosMu.Lock()
	a.egsMu.Lock()
	a.egsToken = nil
	a.eosToken = nil
	a.egsMu.Unlock()
	a.eosMu.Unlock()
	a.setState(AuthStateDisconnected)

	tokenPath := a.tokenPath()
	if err := os.Remove(tokenPath.EGS); err != nil && !os.IsNotExist(err) {
		a.logger.Error("Failed to clear EGS token file", slog.Any("err", err))
	}

	if err := os.Remove(tokenPath.EOS); err != nil && !os.IsNotExist(err) {
		a.logger.Error("Failed to clear EOS token file", slog.Any("err", err))
	}

	tools.ClearBrowserProfile(a.ProfileId)
}

func (a *Auth) getValidToken() *rlapi.EOSTokenResponse {
	logger.FuncDebug()

	a.eosMu.Lock()
	defer a.eosMu.Unlock()

	token := a.loadValidToken()
	if token != nil {
		a.setState(AuthStateConnected)
	} else {
		a.setState(AuthStateDisconnected)
	}

	return token
}

func (a *Auth) loadValidToken() *rlapi.EOSTokenResponse {
	logger.FuncDebug()

	if a.eosToken == nil && a.egsToken == nil {
		a.readTokens()

		if a.eosToken == nil && a.egsToken == nil {
			a.logger.Debug("No Token available to authenticate")
			return nil
		}
	}

	if a.eosToken != nil {
		if a.isAccessTokenValid() {
			return a.eosToken
		}

		refreshTokenExpireAt, err := time.Parse(time.RFC3339, a.eosToken.RefreshExpiresAt)
		if err != nil {
			a.logger.Debug("Failed to parse expire date:", slog.Any("err", err))
			refreshTokenExpireAt = time.Now()
		}

		if time.Now().Before(refreshTokenExpireAt.Add(-REFRESH_MARGIN)) {
			newRefreshToken, err := a.egs.RefreshEOSToken(a.eosToken.RefreshToken)

			if err == nil {
				a.setEOSToken(newRefreshToken)
				return a.eosToken
			} else {
				a.logger.Error("Failed to refresh EOS token", slog.Any("err", err))
			}
		}
	}

	if err := a.refreshEGSAccess(); err != nil {
		a.logger.Error("Failed to refresh EGS token", slog.Any("err", err))
		return nil
	}

	return a.eosToken
}

func (a *Auth) setEGSToken(token *rlapi.TokenResponse) {
	logger.FuncDebug()

	a.egsToken = token
	a.saveEGSToken()
}

func (a *Auth) setEOSToken(token *rlapi.EOSTokenResponse) {
	logger.FuncDebug()

	a.eosToken = token
	a.saveEOSToken()
	a.setState(AuthStateConnected)
}

func (a *Auth) tokenPath() AuthTokenPath {
	logger.FuncDebug()

	basePath := filepath.Join(constant.Paths.TokensPath, TokenFilePrefix+fmt.Sprint(a.ProfileId))
	return AuthTokenPath{
		EGS: basePath + "_egs",
		EOS: basePath + "_eos",
	}
}

// User interaction, but any browser
func (a *Auth) openAuthURL() {
	logger.FuncDebug()

	tools.OpenBrowser(a.egs.GetAuthURL())
}

// No user interaction, but chrome
func (a *Auth) openAutoAuth() (err error) {
	logger.FuncDebug()

	tokenEntry, err := tools.OpenAutoChromiumBrowser(a.egs.GetAuthURL(), a.ProfileId)
	if err != nil {
		a.logger.Error("Failed to retrieve token:", slog.Any("err", err))
		return err
	}

	err = a.AuthenticateWithAuthCode(tokenEntry)
	if err != nil {
		a.logger.Error("Authentication failed:", slog.Any("err", err))
		return err
	}

	return nil
}

func (a *Auth) readTokens() {
	logger.FuncDebug()

	tokenPath := a.tokenPath()

	if refreshTokenData, err := os.ReadFile(tokenPath.EGS); err == nil && len(strings.TrimSpace(string(refreshTokenData))) > 0 {
		refreshToken := strings.TrimSpace(string(refreshTokenData))
		token, err := a.egs.AuthenticateWithRefreshToken(refreshToken)

		if err != nil {
			a.logger.Error("Failed to authenticate with EGS refresh token", slog.Any("err", err))
			return
		}

		a.setEGSToken(token)
		a.refreshEGSAccess()
		AuthEventManager.Notify(EventUserAuthenticated, nil)

		return
	}

	if refreshTokenData, err := os.ReadFile(tokenPath.EOS); err == nil && len(strings.TrimSpace(string(refreshTokenData))) > 0 {
		refreshToken := strings.TrimSpace(string(refreshTokenData))
		token, err := a.egs.RefreshEOSToken(refreshToken)

		if err != nil {
			a.logger.Error("Failed to authenticate with EOS refresh token", slog.Any("err", err))
			return
		}

		a.setEOSToken(token)
		AuthEventManager.Notify(EventUserAuthenticated, nil)

		return
	}

	a.logger.Error("no valid authentication token")
}

func (a *Auth) refreshEGSAccess() (err error) {
	logger.FuncDebug()

	a.egsMu.Lock()
	defer a.egsMu.Unlock()

	if a.egsToken == nil {
		a.readTokens()

		if a.egsToken == nil {
			return fmt.Errorf("no valid authentication token")
		}
	}

	tokenExpireAt, err := time.Parse(time.RFC3339, a.egsToken.ExpiresAt)
	if err != nil {
		a.logger.Debug("Failed to parse expire date:", slog.Any("err", err))
		tokenExpireAt = time.Now()
	}

	if !time.Now().Before(tokenExpireAt.Add(-REFRESH_MARGIN)) {
		newEGSToken, err := a.egs.AuthenticateWithRefreshToken(a.egsToken.RefreshToken)
		if err != nil {
			a.logger.Error("Failed to authenticate with EGS refresh token", slog.Any("err", err))
			return err
		}

		a.setEGSToken(newEGSToken)
	}

	code, err := a.egs.GetExchangeCode(a.egsToken.AccessToken)
	if err != nil {
		a.logger.Error("Failed to get exchange code from EGS token:", slog.Any("err", err))
		return err
	}

	eosToken, err := a.egs.ExchangeEOSToken(code)
	if err != nil {
		a.logger.Error("Failed to exchange to EOS token:", slog.Any("err", err))
		return err
	}

	a.setEOSToken(eosToken)

	return nil
}

func (a *Auth) saveEGSToken() {
	logger.FuncDebug()

	a.fileEGSMu.Lock()
	defer a.fileEGSMu.Unlock()

	if a.egsToken != nil {
		if err := tools.SaveFilePath(a.tokenPath().EGS, []byte(a.egsToken.RefreshToken)); err != nil {
			a.logger.Error("Failed to save EGS refresh token", slog.Any("err", err))
		}
	} else {
		a.logger.Error("Failed to save nil EGS refresh token")
	}

	a.logger.Info("EGS token saved successfully")
}

func (a *Auth) saveEOSToken() {
	logger.FuncDebug()

	a.fileEOSMu.Lock()
	defer a.fileEOSMu.Unlock()

	if a.eosToken != nil {
		if err := tools.SaveFilePath(a.tokenPath().EOS, []byte(a.eosToken.RefreshToken)); err != nil {
			a.logger.Error("Failed to save EOS refresh token", slog.Any("err", err))
		}
	} else {
		a.logger.Error("Failed to save nil EOS refresh token")
	}

	a.logger.Info("EOS token saved successfully")
}

func (a *Auth) isAccessTokenValid() bool {
	logger.FuncDebug()

	tokenExpireAt, err := time.Parse(time.RFC3339, a.eosToken.ExpiresAt)
	if err != nil {
		a.logger.Debug("Failed to parse expire date:", slog.Any("err", err))
		tokenExpireAt = time.Now()
	}

	return time.Now().Before(tokenExpireAt.Add(-REFRESH_MARGIN))
}
