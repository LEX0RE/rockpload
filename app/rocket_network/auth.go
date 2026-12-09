package rocket_network

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/LEX0RE/rockpload/app/constant"
	"github.com/LEX0RE/rockpload/app/tools"
	"github.com/LEX0RE/rockpload/app/tools/logger"
	"github.com/LEX0RE/rockpload/app/tools/usererr"

	"github.com/dank/rlapi"
)

const (
	EventUserAuthenticated tools.EventType = "user_authenticated"
	EventAuthStateChanged  tools.EventType = "auth_state_changed"

	TokenFilePrefix = "token_profile_"

	REFRESH_MARGIN = 15 * time.Minute
)

var AuthEventManager *tools.EventManager

var (
	ErrNotLoggedIn = usererr.New(usererr.CodeLoginRequired, "Not logged in", "This account is not logged in.", "Click Authenticate to log in.", nil)

	authorizationCodeRegexp = regexp.MustCompile(`"authorizationCode"\s*:\s*"([^"]+)"`)
)

type AuthAttempt struct {
	Manual bool
	Reason error
}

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

	lastErrMu sync.Mutex `json:"-"`
	lastErr   error      `json:"-"`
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

func (a *Auth) LastError() error {
	a.lastErrMu.Lock()
	defer a.lastErrMu.Unlock()

	return a.lastErr
}

func (a *Auth) setLastError(err error) {
	a.lastErrMu.Lock()
	defer a.lastErrMu.Unlock()

	a.lastErr = err
}

func (a *Auth) OpenDeviceAuth() error {
	logger.FuncDebug()

	return tools.OpenBrowser(a.deviceAuth.VerificationURI)
}

func (a *Auth) OpenAuth() (attempt AuthAttempt, err error) {
	logger.FuncDebug()

	defer func() {
		if r := recover(); r != nil {
			a.logger.Error("Recovered from panic:", slog.Any("panic", r))
			err = fmt.Errorf("unexpected error during login: %v", r)
		}
	}()

	if runtime.GOOS == "android" || runtime.GOOS == "ios" {
		return AuthAttempt{Manual: true}, a.openAuthURL()
	}

	codeReceived, autoErr := a.openAutoAuth()
	switch {
	case autoErr == nil:
		return AuthAttempt{}, nil
	case errors.Is(autoErr, tools.ErrBrowserClosed):
		return AuthAttempt{}, context.Canceled
	case codeReceived:
		return AuthAttempt{}, autoErr
	}

	a.logger.Error("Failed to retrieve token from auto browser (will try manually):", slog.Any("err", autoErr))

	return AuthAttempt{Manual: true, Reason: autoErr}, a.openAuthURL()
}

func (a *Auth) AuthenticateWithAuthCode(authCode string) (err error) {
	logger.FuncDebug()

	auth, err := a.egs.AuthenticateWithCode(cleanAuthCode(authCode))
	if err != nil {
		a.logger.Error("Failed to authenticate with code:", slog.Any("err", err))
		return loginError(err)
	}

	a.setEGSToken(auth)

	if err = a.refreshEGSAccess(); err != nil {
		a.logger.Error("Failed to exchange to EOS Token:", slog.Any("err", err))
		return loginError(err)
	}

	a.setLastError(nil)
	AuthEventManager.Notify(EventUserAuthenticated, nil)

	return nil
}

func cleanAuthCode(authCode string) string {
	if match := authorizationCodeRegexp.FindStringSubmatch(authCode); match != nil {
		return match[1]
	}

	return strings.TrimSpace(strings.ReplaceAll(authCode, "\"", ""))
}

func loginError(err error) error {
	return usererr.New(usererr.CodeLoginFailed, "Couldn't log in", "Epic Games refused the login.", "Click Authenticate to try again.", err)
}

func reconnectError(err error) error {
	if err == nil {
		return ErrNotLoggedIn
	}

	var userErr *usererr.Error
	if errors.As(err, &userErr) && userErr.Code == usererr.CodeLoginRequired {
		return err
	}

	return usererr.New(usererr.CodeLoginFailed, "Couldn't reconnect to Epic Games", "The saved login could not be used.",
		"Click Retry Last Connection. If it still fails, click Authenticate to log in again.", err)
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

	err := usererr.New(usererr.CodeLoginTimeout, "Login code expired", "The code was not confirmed on the Epic Games page before it expired.",
		"Click Temporary Authenticate again. In the page that opens, log in and enter the code shown in Rockpload before it expires.", nil)
	a.logger.Error("Failed to authenticate with device code", slog.Any("err", err))

	return err
}

func (a *Auth) GetDeviceCode() (deviceAuth *rlapi.DeviceAuthResponse, err error) {
	logger.FuncDebug()

	a.deviceAuth, err = a.egs.AuthenticateWithDevice()
	if err != nil {
		a.logger.Error("Failed to get device code", slog.Any("err", err))
		return nil, usererr.New(usererr.CodeLoginFailed, "Couldn't start the login", "Epic Games did not give a login code.", "Try again in a moment.", err)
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

	token, err := a.loadValidToken()
	a.setLastError(err)

	if token != nil {
		a.setState(AuthStateConnected)
	} else {
		a.setState(AuthStateDisconnected)
	}

	return token
}

func (a *Auth) loadValidToken() (*rlapi.EOSTokenResponse, error) {
	logger.FuncDebug()

	if a.eosToken == nil && a.egsToken == nil {
		readErr := a.readTokens()

		if a.eosToken == nil && a.egsToken == nil {
			a.logger.Debug("No Token available to authenticate")
			return nil, reconnectError(readErr)
		}
	}

	if a.eosToken != nil {
		if a.isAccessTokenValid() {
			return a.eosToken, nil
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
				return a.eosToken, nil
			} else {
				a.logger.Error("Failed to refresh EOS token", slog.Any("err", err))
			}
		}
	}

	if err := a.refreshEGSAccess(); err != nil {
		a.logger.Error("Failed to refresh EGS token", slog.Any("err", err))
		return nil, reconnectError(err)
	}

	return a.eosToken, nil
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
func (a *Auth) openAuthURL() error {
	logger.FuncDebug()

	return tools.OpenBrowser(a.egs.GetAuthURL())
}

// No user interaction, but chrome
func (a *Auth) openAutoAuth() (codeReceived bool, err error) {
	logger.FuncDebug()

	tokenEntry, err := tools.OpenAutoChromiumBrowser(a.egs.GetAuthURL(), a.ProfileId)
	if err != nil {
		a.logger.Error("Failed to retrieve token:", slog.Any("err", err))
		return false, err
	}

	err = a.AuthenticateWithAuthCode(tokenEntry)
	if err != nil {
		a.logger.Error("Authentication failed:", slog.Any("err", err))
		return true, err
	}

	return true, nil
}

func (a *Auth) readTokens() error {
	logger.FuncDebug()

	tokenPath := a.tokenPath()

	if refreshTokenData, err := os.ReadFile(tokenPath.EGS); err == nil && len(strings.TrimSpace(string(refreshTokenData))) > 0 {
		refreshToken := strings.TrimSpace(string(refreshTokenData))
		token, err := a.egs.AuthenticateWithRefreshToken(refreshToken)

		if err != nil {
			a.logger.Error("Failed to authenticate with EGS refresh token", slog.Any("err", err))
			return err
		}

		a.setEGSToken(token)
		if err := a.refreshEGSAccess(); err != nil {
			return err
		}

		AuthEventManager.Notify(EventUserAuthenticated, nil)

		return nil
	}

	if refreshTokenData, err := os.ReadFile(tokenPath.EOS); err == nil && len(strings.TrimSpace(string(refreshTokenData))) > 0 {
		refreshToken := strings.TrimSpace(string(refreshTokenData))
		token, err := a.egs.RefreshEOSToken(refreshToken)

		if err != nil {
			a.logger.Error("Failed to authenticate with EOS refresh token", slog.Any("err", err))
			return err
		}

		a.setEOSToken(token)
		AuthEventManager.Notify(EventUserAuthenticated, nil)

		return nil
	}

	a.logger.Error("no valid authentication token")

	return ErrNotLoggedIn
}

func (a *Auth) refreshEGSAccess() (err error) {
	logger.FuncDebug()

	a.egsMu.Lock()
	defer a.egsMu.Unlock()

	if a.egsToken == nil {
		readErr := a.readTokens()

		if a.egsToken == nil {
			if readErr == nil {
				readErr = ErrNotLoggedIn
			}

			return readErr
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
