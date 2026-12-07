package ui

import (
	"context"
	"errors"
	"image/color"
	"io"
	"log/slog"
	"os"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/LEX0RE/rockpload/app/config"
	"github.com/LEX0RE/rockpload/app/constant"
	"github.com/LEX0RE/rockpload/app/manager"
	"github.com/LEX0RE/rockpload/app/rlgame"
	"github.com/LEX0RE/rockpload/app/rocket_network"
	"github.com/LEX0RE/rockpload/app/tools"
	"github.com/LEX0RE/rockpload/app/tools/logger"
	"github.com/LEX0RE/rockpload/app/tools/notify"
	"github.com/LEX0RE/rockpload/app/tools/usererr"
	"github.com/LEX0RE/rockpload/app/upload"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/storage"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
)

const (
	EVENT_CLICK_UPLOAD        tools.EventType = "click_upload"
	EVENT_CLICK_UPLOAD_FILE   tools.EventType = "click_upload_file"
	EVENT_CLICK_FETCH_HISTORY tools.EventType = "click_fetch_history"
	EVENT_CLICK_UPLOAD_MATCH  tools.EventType = "click_upload_match"

	waitBeforeOpenBrowser = 5 * time.Second

	fetchHistoryResultDisplayDuration = 3 * time.Second
)

type matchHistoryRow struct {
	label     string
	matchGUID string
	uploaded  bool
}

type GUI struct {
	window         fyne.Window
	appConfig      *config.AppConfig
	accountManager *manager.AccountManager
	rlSupervisor   *manager.RLSupervisor
	notifier       *notify.Center

	notificationsBtn   *widget.Button
	notificationsPopup *NotificationsPopup
	banner             *NotificationBanner

	loginBox           *fyne.Container
	loginErrorLabel    *widget.Label
	manualLoginHint    *widget.Label
	connectingBox      *fyne.Container
	connectingLabel    *widget.Label
	retryConnectionBtn *widget.Button
	playerBox          *fyne.Container

	tokenEntry         *widget.Entry
	connectedLabel     *widget.Label
	matchHistoryData   []matchHistoryRow
	matchHistoryList   *widget.List
	fetchHistoryBtn    *widget.Button
	fetchHistoryGen    int
	uploadBtn          *widget.Button
	uploadFileBtn      *widget.Button
	uploadingMatchGUID string
	uploadStatus       *widget.Label
	uploadProgress     *widget.ProgressBar
	rlDetectedLabel    *fyne.Container
	rlConnectedWarning *fyne.Container

	EventManager *tools.EventManager

	Clipboard func() fyne.Clipboard
}

func NewGUI(window fyne.Window, version string, appConfig *config.AppConfig, accountManager *manager.AccountManager, rlSupervisor *manager.RLSupervisor, rlLocator *rlgame.Locator, bridgeStatus func() (string, bool), bridgePort func() int, clipboard func() fyne.Clipboard, notifier *notify.Center) (g *GUI, err error) {
	logger.FuncDebug()
	g = &GUI{
		window:         window,
		appConfig:      appConfig,
		accountManager: accountManager,
		rlSupervisor:   rlSupervisor,
		notifier:       notifier,
		EventManager:   tools.NewEventManager(),
		Clipboard:      clipboard,
	}

	centeredLabel := container.NewCenter(widget.NewLabelWithStyle("Rockpload ("+version+")", fyne.TextAlignCenter, fyne.TextStyle{Bold: true}))

	g.notificationsPopup = NewNotificationsPopup(g.newPopup("Notifications"), notifier)
	g.notificationsBtn = widget.NewButtonWithIcon("", bellIcon, g.ShowNotifications)
	g.notificationsBtn.Importance = widget.LowImportance

	accountPopup := NewAccountSettingsPopup(g.newPopup("Account Settings"))
	accountBtn := widget.NewButtonWithIcon("", theme.AccountIcon(), func() { accountPopup.Show() })
	accountBtn.Importance = widget.LowImportance

	StorageSettingsPopup := NewStorageSettingsPopup(g.newPopup("Storage Settings"), version, bridgePort)
	storageSettingsBtn := widget.NewButtonWithIcon("", theme.StorageIcon(), func() { StorageSettingsPopup.Show() })
	storageSettingsBtn.Importance = widget.LowImportance

	behaviorSettingsPopup := NewBehaviorSettingPopup(g.newPopup("Behavior Settings"), rlLocator, bridgeStatus)
	settingsBtn := widget.NewButtonWithIcon("", theme.SettingsIcon(), func() { behaviorSettingsPopup.Show() })
	settingsBtn.Importance = widget.LowImportance

	warningRLDetectedLabel := container.NewCenter(widget.NewLabel("⚠️ Rocket League instance detected"))
	warningBackground := canvas.NewRectangle(color.RGBA{R: 200, G: 100, B: 0, A: 255})
	g.rlDetectedLabel = container.NewStack(warningBackground, warningRLDetectedLabel)
	g.rlDetectedLabel.Hide()

	leftAlignedBtn := container.NewHBox(g.notificationsBtn, layout.NewSpacer())
	rightAlignedBtn := container.NewHBox(layout.NewSpacer(), accountBtn, storageSettingsBtn, settingsBtn)

	g.banner = NewNotificationBanner(g.window, notifier, g.ShowNotifications)

	header := container.NewStack(centeredLabel, leftAlignedBtn, rightAlignedBtn)

	descriptionLabel := widget.NewLabel("This program will fetch your Rocket League match history and upload replays to any website you want.")
	descriptionLabel.Wrapping = fyne.TextWrapWord

	infoBox := container.NewVBox(
		header,
		descriptionLabel,
		widget.NewSeparator(),
		g.rlDetectedLabel,
		g.banner.Container,
	)

	g.createLoginUI()
	g.createPlayerUI()

	contentBox := container.NewBorder(container.NewVBox(g.connectingBox, g.loginBox), nil, nil, nil, g.playerBox)

	g.window.SetContent(container.NewBorder(infoBox, nil, nil, nil, contentBox))
	g.UpdateState()

	notifier.EventManager.Subscribe(notify.EventPosted, tools.Listener{Mode: tools.ListenerUI, Callback: func(data any) {
		if n, ok := data.(notify.Notification); ok && n.Display == notify.DisplayDialog {
			ShowNotificationDialog(g.window, n)
		}
	}})

	notifier.EventManager.Subscribe(notify.EventChanged, tools.Listener{Mode: tools.ListenerUI, Callback: func(any) {
		g.refreshNotifications()
	}})
	g.refreshNotifications()

	return g, nil
}

func (g *GUI) newPopup(title string) *Popup {
	logger.FuncDebug()

	p := NewPopup(title, g.window, g.appConfig, g.accountManager)
	p.notifier = g.notifier

	return p
}

func (g *GUI) ShowNotifications() {
	logger.FuncDebug()

	g.notificationsPopup.Show()
}

func (g *GUI) refreshNotifications() {
	logger.FuncDebug()

	g.banner.Update()

	if unread := g.notifier.UnreadCount(); unread > 0 {
		g.notificationsBtn.SetText(strconv.Itoa(unread))
		g.notificationsBtn.Importance = widget.WarningImportance
	} else {
		g.notificationsBtn.SetText("")
		g.notificationsBtn.Importance = widget.LowImportance
	}

	g.notificationsBtn.Refresh()
}

func (g *GUI) reportError(source string, err error) {
	logger.FuncDebug()

	reportError(g.window, g.notifier, source, err)
}

func (g *GUI) UpdateState() {
	logger.FuncDebug()

	selectedAccount := g.accountManager.GetSelected()

	g.RefreshConnectedAccount()

	if g.rlDetectedLabel != nil && g.rlSupervisor.LastRLRunningState {
		g.rlDetectedLabel.Show()
	} else {
		g.rlDetectedLabel.Hide()
	}

	if selectedAccount != nil && selectedAccount.IsConnected() {
		g.manualLoginHint.Hide()
		g.loginBox.Hide()
		g.connectingBox.Hide()
		g.playerBox.Show()

		if selectedAccount.Player.IsLastCheckOnline() && g.appConfig.BehaviorConfig.NoUploadOnline.Get() {
			g.rlConnectedWarning.Show()
		} else {
			g.rlConnectedWarning.Hide()
		}

		cachedMatches := selectedAccount.Player.CachedMatches()

		if len(cachedMatches) > 0 {
			g.matchHistoryData = []matchHistoryRow{}

			cacheSet := upload.LoadActiveUploadedCaches(g.appConfig.StorageSettings.Get(), len(g.appConfig.AccountSettings.Get()))
			knownPlaylists := g.appConfig.BehaviorConfig.KnownPlaylists.Get()

			for _, match := range cachedMatches {
				matchLabel := "[" + match.MatchGUID[:2] + "..." + match.MatchGUID[len(match.MatchGUID)-2:] + "] "
				matchLabel += config.PlaylistDisplayName(match.Playlist, knownPlaylists) + " • "

				matchDate := time.Unix(match.RecordStartTimestamp, 0).Format("2006-01-02 15:04")
				matchScore := strconv.Itoa(match.Team0Score) + " - " + strconv.Itoa(match.Team1Score)
				matchLabel += matchDate + " • " + matchScore

				g.matchHistoryData = append(g.matchHistoryData, matchHistoryRow{
					label:     matchLabel,
					matchGUID: match.MatchGUID,
					uploaded:  cacheSet.IsUploadedEverywhere(match.MatchGUID),
				})
			}
			g.matchHistoryList.Refresh()
		} else {
			g.matchHistoryData = []matchHistoryRow{}
			g.matchHistoryList.Refresh()
		}
	} else {
		g.playerBox.Hide()

		if g.rlConnectedWarning != nil {
			g.rlConnectedWarning.Hide()
		}

		state := selectedAccount.ConnectionState()

		if state == rocket_network.AuthStateConnecting {
			g.connectingLabel.SetText("Connecting to " + selectedAccount.AccountName() + "...")
			g.loginBox.Hide()
			g.connectingBox.Show()
		} else {
			g.connectingBox.Hide()
			g.loginBox.Show()
		}

		g.refreshLoginError(selectedAccount, state)

		g.matchHistoryData = []matchHistoryRow{}
		g.matchHistoryList.Refresh()
	}
}

func (g *GUI) refreshLoginError(account *rocket_network.Account, state rocket_network.AuthState) {
	logger.FuncDebug()

	hasSavedLogin := state == rocket_network.AuthStateDisconnected && account.Player.Auth.HasTokens()
	lastErr := account.Player.Auth.LastError()

	if !hasSavedLogin || lastErr == nil || usererr.Is(lastErr, usererr.CodeLoginRequired) {
		g.loginErrorLabel.Hide()

		if hasSavedLogin {
			g.retryConnectionBtn.Show()
		} else {
			g.retryConnectionBtn.Hide()
		}

		return
	}

	explained := usererr.Explain(lastErr)
	g.loginErrorLabel.SetText("Couldn't reconnect " + account.AccountName() + ": " + explained.Message + "\n" + explained.Fix)
	g.loginErrorLabel.Show()

	switch explained.Code {
	case usererr.CodeLoginExpired, usererr.CodeLoginActionRequired:
		g.retryConnectionBtn.Hide()
	default:
		g.retryConnectionBtn.Show()
	}
}

func (g *GUI) showManualLoginHint(reason error) {
	logger.FuncDebug()

	text := "A login page was opened in your browser. Log in, then copy the authorizationCode value it shows (without the quotes), paste it in the field above and click Connect."
	if reason != nil {
		explained := usererr.Explain(reason)
		text = explained.Message + "\n" + text

		g.notifier.Post(notify.Warning("Login", reason, notify.DisplayHistory))
	}

	g.manualLoginHint.SetText(text)
	g.manualLoginHint.Show()
}

func (g *GUI) createLoginUI() {
	logger.FuncDebug()

	g.connectingLabel = widget.NewLabelWithStyle("", fyne.TextAlignCenter, fyne.TextStyle{Italic: true})
	g.connectingBox = container.NewVBox(g.connectingLabel, widget.NewProgressBarInfinite())
	g.connectingBox.Hide()

	// Auth with device code
	deviceCodeEntry := widget.NewEntry()
	deviceCodeEntry.Disable()
	deviceCodeEntry.Hide()

	deviceUserCode := ""

	copyBtn := widget.NewButtonWithIcon("", theme.ContentCopyIcon(), func() {
		if deviceUserCode != "" {
			g.Clipboard().SetContent(deviceUserCode)
		}
	})
	copyBtn.Hide()

	var cancelDeviceAuth context.CancelFunc

	var cancelDeviceBtn *widget.Button
	cancelDeviceBtn = widget.NewButtonWithIcon("Cancel", theme.CancelIcon(), func() {
		if cancelDeviceAuth != nil {
			cancelDeviceAuth()
		}

		cancelDeviceBtn.Disable()
		cancelDeviceBtn.SetText("Cancelling...")
	})
	cancelDeviceBtn.Hide()

	var AuthWithDeviceCodeBtn *widget.Button
	AuthWithDeviceCodeBtn = widget.NewButton("Temporary Authenticate", func() {
		auth := g.accountManager.GetSelected().Player.Auth

		ctx, cancel := context.WithCancel(context.Background())
		cancelDeviceAuth = cancel

		cancelDeviceBtn.SetText("Cancel")
		cancelDeviceBtn.Enable()
		cancelDeviceBtn.Show()

		runBusy(AuthWithDeviceCodeBtn, "Waiting for authorization...", func() error {
			deviceAuth, err := auth.GetDeviceCode()
			if err != nil {
				return err
			}

			fyne.Do(func() {
				deviceUserCode = deviceAuth.UserCode
				deviceCodeEntry.SetText("Copy this code to the browser that will open: " + deviceAuth.UserCode)
				deviceCodeEntry.Show()
				copyBtn.Show()
			})

			select {
			case <-time.After(waitBeforeOpenBrowser):
			case <-ctx.Done():
				return ctx.Err()
			}

			if err := auth.OpenDeviceAuth(); err != nil {
				fyne.Do(func() { g.reportError("Login", err) })
			}

			return auth.AuthenticateWithDeviceCode(ctx)
		}, func(err error) {
			cancel()
			cancelDeviceAuth = nil

			deviceUserCode = ""
			deviceCodeEntry.Hide()
			copyBtn.Hide()
			cancelDeviceBtn.Hide()

			if err != nil && !errors.Is(err, context.Canceled) {
				logger.Rlogger.Error("Authentication failed:", slog.Any("err", err))
				g.reportError("Login", err)
			}
		})
	})
	deviceAuthBorder := container.NewBorder(nil, nil, AuthWithDeviceCodeBtn, container.NewHBox(copyBtn, cancelDeviceBtn), deviceCodeEntry)

	// Auth with Auth Code
	g.tokenEntry = widget.NewPasswordEntry()
	g.tokenEntry.SetPlaceHolder("Paste your OAuth token here if needed")

	var ConnectBtn *widget.Button
	ConnectBtn = widget.NewButton("Connect", func() {
		auth := g.accountManager.GetSelected().Player.Auth
		authCode := g.tokenEntry.Text

		runBusy(ConnectBtn, "Connecting...", func() error {
			return auth.AuthenticateWithAuthCode(authCode)
		}, func(err error) {
			if err != nil {
				logger.Rlogger.Error("Authentication failed:", slog.Any("err", err))
				g.reportError("Login", err)
			} else {
				g.tokenEntry.SetText("")
				g.manualLoginHint.Hide()
			}

			g.tokenEntry.OnChanged(g.tokenEntry.Text)
		})
	})

	ConnectBtn.Disable()

	g.tokenEntry.OnChanged = func(s string) {
		if strings.TrimSpace(s) != "" {
			ConnectBtn.Enable()
		} else {
			ConnectBtn.Disable()
		}
	}

	authStatus := widget.NewLabel("Log in with the browser window that opened. Close it to cancel.")
	authStatus.Wrapping = fyne.TextWrapWord
	authStatus.Hide()

	g.manualLoginHint = widget.NewLabel("")
	g.manualLoginHint.Wrapping = fyne.TextWrapWord
	g.manualLoginHint.Importance = widget.HighImportance
	g.manualLoginHint.Hide()

	var LoginBtn *widget.Button
	LoginBtn = widget.NewButton("Authenticate", func() {
		auth := g.accountManager.GetSelected().Player.Auth
		mobile := runtime.GOOS == "android" || runtime.GOOS == "ios"

		g.manualLoginHint.Hide()
		if !mobile {
			authStatus.Show()
		}

		var attempt rocket_network.AuthAttempt

		runBusy(LoginBtn, "Waiting for login...", func() (err error) {
			attempt, err = auth.OpenAuth()
			return err
		}, func(err error) {
			authStatus.Hide()

			if attempt.Manual {
				g.showManualLoginHint(attempt.Reason)
			}

			if err != nil && !errors.Is(err, context.Canceled) {
				logger.Rlogger.Error("Authentication failed:", slog.Any("err", err))
				g.reportError("Login", err)
			}
		})
	})

	var actionButtonBorder *fyne.Container
	if runtime.GOOS != "android" && runtime.GOOS != "ios" {
		var resetBrowserBtn *widget.Button
		resetBrowserBtn = widget.NewButton("Reset Browser", func() {
			runBusy(resetBrowserBtn, "Resetting...", func() error {
				tools.ClearBrowserSession()
				return nil
			}, nil)
		})
		actionButtonBorder = container.NewBorder(nil, nil, LoginBtn, nil, resetBrowserBtn)
	} else {
		actionButtonBorder = container.NewBorder(nil, nil, LoginBtn, nil)
	}

	authContainer := container.NewBorder(nil, nil, actionButtonBorder, nil, g.tokenEntry)

	g.retryConnectionBtn = widget.NewButton("Retry Last Connection", func() {
		selectedAccount := g.accountManager.GetSelected()

		runBusy(g.retryConnectionBtn, "Connecting...", func() error {
			if !selectedAccount.EnsureConnected() {
				if err := selectedAccount.Player.Auth.LastError(); err != nil {
					return err
				}

				return rocket_network.ErrNotLoggedIn
			}

			return nil
		}, func(err error) {
			g.reportError("Login", err)
			g.UpdateState()
		})
	})
	g.retryConnectionBtn.Hide()

	g.loginErrorLabel = widget.NewLabel("")
	g.loginErrorLabel.Wrapping = fyne.TextWrapWord
	g.loginErrorLabel.Importance = widget.WarningImportance
	g.loginErrorLabel.Hide()

	g.loginBox = container.NewVBox(g.loginErrorLabel, deviceAuthBorder, authContainer, authStatus, g.manualLoginHint, ConnectBtn, g.retryConnectionBtn)
}

func (g *GUI) createPlayerUI() {
	logger.FuncDebug()
	g.connectedLabel = widget.NewLabel("")
	g.RefreshConnectedAccount()

	g.uploadStatus = widget.NewLabel(g.lastUploadStatusText())
	g.uploadProgress = widget.NewProgressBar()
	g.uploadProgress.Hide()

	warningRLConnectedLabel := container.NewCenter(widget.NewLabel("⚠️ The player could be connected or unused during the last check.\nNo refresh will be done for this player while 'No Upload if Online' is checked."))
	warningBackground := canvas.NewRectangle(color.RGBA{R: 200, G: 100, B: 0, A: 255})
	g.rlConnectedWarning = container.NewStack(warningBackground, warningRLConnectedLabel)
	g.rlConnectedWarning.Hide()

	g.matchHistoryData = []matchHistoryRow{}
	g.matchHistoryList = widget.NewList(
		func() int {
			return len(g.matchHistoryData)
		},
		func() fyne.CanvasObject {
			label := widget.NewLabel("")

			uploadedIcon := widget.NewIcon(theme.ConfirmIcon())
			uploadedIcon.Hide()

			rowUploadBtn := widget.NewButtonWithIcon("", theme.UploadIcon(), nil)
			rowUploadBtn.Importance = widget.LowImportance

			rightBox := container.NewHBox(uploadedIcon, rowUploadBtn)
			return container.NewBorder(nil, nil, nil, rightBox, label)
		},
		func(i widget.ListItemID, o fyne.CanvasObject) {
			row := o.(*fyne.Container)
			label := row.Objects[0].(*widget.Label)
			rightBox := row.Objects[1].(*fyne.Container)
			uploadedIcon := rightBox.Objects[0].(*widget.Icon)
			rowUploadBtn := rightBox.Objects[1].(*widget.Button)

			data := g.matchHistoryData[i]
			label.SetText(data.label)

			if data.uploaded {
				uploadedIcon.Show()
			} else {
				uploadedIcon.Hide()
			}

			if g.uploadingMatchGUID == data.matchGUID {
				rowUploadBtn.SetIcon(theme.ViewRefreshIcon())
			} else {
				rowUploadBtn.SetIcon(theme.UploadIcon())
			}

			if g.uploadingMatchGUID != "" {
				rowUploadBtn.Disable()
			} else {
				rowUploadBtn.Enable()
			}

			rowUploadBtn.OnTapped = func() {
				g.EventManager.Notify(EVENT_CLICK_UPLOAD_MATCH, data.matchGUID)
			}
		},
	)

	g.fetchHistoryBtn = widget.NewButton("Fetch Match History", func() {
		g.EventManager.Notify(EVENT_CLICK_FETCH_HISTORY, nil)
	})

	g.uploadBtn = widget.NewButton("Upload Now", func() {
		g.EventManager.Notify(EVENT_CLICK_UPLOAD, nil)
	})

	g.uploadFileBtn = widget.NewButton("Upload File", func() {
		g.showUploadReplayFileDialog()
	})

	var disconnectBtn *widget.Button
	disconnectBtn = widget.NewButton("Disconnect", func() {
		dialog.ShowConfirm("Disconnect", "Are you sure you want to disconnect this account ?", func(confirmed bool) {
			if !confirmed {
				return
			}

			selectedAccount := g.accountManager.GetSelected()

			runBusy(disconnectBtn, "Disconnecting...", func() error {
				selectedAccount.Player.Reset()
				return nil
			}, func(error) {
				g.UpdateState()
			})
		}, g.window)
	})

	var connectionContainer *fyne.Container
	if runtime.GOOS == "android" || runtime.GOOS == "ios" {
		buttonContainer := container.New(NewCenterWrapLayout(), disconnectBtn, g.uploadFileBtn, g.uploadBtn)
		connectionContainer = container.NewBorder(nil, buttonContainer, g.connectedLabel, nil, nil)
	} else {
		loadInGameBtn := widget.NewButton("Load In Game", g.showLoadReplayInGameDialog)
		rightButtons := container.NewHBox(loadInGameBtn, g.uploadFileBtn, g.uploadBtn)
		buttonContainer := container.NewBorder(nil, nil, disconnectBtn, rightButtons)
		connectionContainer = container.NewBorder(nil, nil, g.connectedLabel, buttonContainer, nil)
	}

	matchHistoryBox := container.NewBorder(g.fetchHistoryBtn, nil, nil, nil, g.matchHistoryList)
	matchHistoryAccordion := widget.NewAccordionItem("Match History", matchHistoryBox)
	matchHistoryAccordion.Open = false

	uploadProgressBox := container.NewBorder(nil, nil, g.uploadStatus, nil, g.uploadProgress)
	centerTopBox := container.NewVBox(g.rlConnectedWarning, uploadProgressBox)

	g.playerBox = container.NewBorder(
		connectionContainer,
		nil,
		nil,
		nil,
		container.NewBorder(centerTopBox, nil, nil, nil, widget.NewAccordion(matchHistoryAccordion)),
	)
}

func (g *GUI) showUploadReplayFileDialog() {
	logger.FuncDebug()

	fileDialog := dialog.NewFileOpen(func(reader fyne.URIReadCloser, err error) {
		if err != nil {
			g.reportError("Upload File", err)
			return
		}

		if reader == nil {
			return
		}

		g.SetUploadFileBusy(true)

		go func() {
			tmpPath, err := copyToTempReplay(reader)
			if err != nil {
				fyne.Do(func() {
					g.SetUploadFileBusy(false)
					g.reportError("Upload File", err)
				})
				return
			}

			g.EventManager.Notify(EVENT_CLICK_UPLOAD_FILE, tmpPath)
		}()
	}, g.window)

	fileDialog.SetFilter(storage.NewExtensionFileFilter([]string{".replay"}))
	fileDialog.Show()
}

func copyToTempReplay(reader fyne.URIReadCloser) (string, error) {
	logger.FuncDebug()

	defer reader.Close()

	tmpFile, err := os.CreateTemp("", "*.replay")
	if err != nil {
		return "", err
	}
	tmpPath := tmpFile.Name()

	_, err = io.Copy(tmpFile, reader)
	tmpFile.Close()
	if err != nil {
		os.Remove(tmpPath)
		return "", err
	}

	return tmpPath, nil
}

func (g *GUI) SetUploadFileBusy(busy bool) {
	logger.FuncDebug()

	if busy {
		g.uploadFileBtn.Disable()
		g.uploadFileBtn.SetText("Uploading file...")
		return
	}

	g.uploadFileBtn.SetText("Upload File")
	g.uploadFileBtn.Enable()
}

func (g *GUI) SetUploadRunning(running bool) {
	logger.FuncDebug()

	if running {
		g.uploadBtn.Disable()
		g.uploadBtn.SetText("Uploading...")
		return
	}

	g.uploadBtn.SetText("Upload Now")
	g.uploadBtn.Enable()
}

func (g *GUI) SetMatchUploading(matchGUID string) {
	logger.FuncDebug()

	g.uploadingMatchGUID = matchGUID
	g.matchHistoryList.Refresh()
}

func (g *GUI) UpdateUploadProgress(progress float64) {
	logger.FuncDebug()

	if g.uploadStatus == nil || g.uploadProgress == nil {
		return
	}

	if progress == -1 {
		// The status text is set by SetUploadResult, once every account is done
		g.uploadProgress.Hide()
		return
	}

	value := float64(max(0, min(progress, 1)))
	g.uploadProgress.SetValue(value)
	g.uploadProgress.Show()
	g.setUploadStatus("Uploading replays...", widget.MediumImportance)
}

func (g *GUI) SetUploadResult(report *upload.UploadReport) {
	logger.FuncDebug()

	g.uploadProgress.Hide()

	if report == nil {
		g.setUploadStatus(g.lastUploadStatusText(), widget.MediumImportance)
		return
	}

	if report.Skipped != nil {
		g.setUploadStatus("Upload skipped: "+usererr.Explain(report.Skipped).Title, widget.WarningImportance)
		return
	}

	text := "Last upload: " + time.Now().Format("2006-01-02 15:04:05")
	if failed := report.Failed(); failed > 0 {
		g.setUploadStatus(text+" ("+strconv.Itoa(failed)+" failed, see notifications)", widget.WarningImportance)
		return
	}

	g.setUploadStatus(text, widget.MediumImportance)
}

func (g *GUI) setUploadStatus(text string, importance widget.Importance) {
	g.uploadStatus.Importance = importance
	g.uploadStatus.SetText(text)
}

func (g *GUI) SetUploadPreparing() {
	logger.FuncDebug()

	if g.uploadStatus == nil || g.uploadProgress == nil {
		return
	}

	g.uploadProgress.SetValue(0)
	g.uploadProgress.Show()
	g.setUploadStatus("Refreshing match history...", widget.MediumImportance)
	g.SetUploadRunning(true)
}

func (g *GUI) SetFetchHistoryBusy() int {
	logger.FuncDebug()

	g.fetchHistoryGen++
	gen := g.fetchHistoryGen

	g.fetchHistoryBtn.Importance = widget.MediumImportance
	g.fetchHistoryBtn.SetIcon(theme.ViewRefreshIcon())
	g.fetchHistoryBtn.SetText("Fetching...")
	g.fetchHistoryBtn.Disable()

	return gen
}

func (g *GUI) SetFetchHistoryResult(gen int, err error) {
	logger.FuncDebug()

	if gen != g.fetchHistoryGen {
		return
	}

	if err != nil {
		g.fetchHistoryBtn.Importance = widget.DangerImportance
		g.fetchHistoryBtn.SetIcon(theme.ErrorIcon())
		g.fetchHistoryBtn.SetText("Fetch Failed")
	} else {
		g.fetchHistoryBtn.Importance = widget.SuccessImportance
		g.fetchHistoryBtn.SetIcon(theme.ConfirmIcon())
		g.fetchHistoryBtn.SetText("Match History Refreshed")
	}

	g.fetchHistoryBtn.Enable()

	time.AfterFunc(fetchHistoryResultDisplayDuration, func() {
		fyne.Do(func() {
			if gen != g.fetchHistoryGen {
				return
			}

			g.fetchHistoryBtn.Importance = widget.MediumImportance
			g.fetchHistoryBtn.SetIcon(nil)
			g.fetchHistoryBtn.SetText("Fetch Match History")
		})
	})
}

func (g *GUI) lastUploadStatusText() string {
	lastUploadAt, ok := g.lastUploadAt()
	if !ok {
		return "Last upload: Never"
	}

	return "Last upload: " + lastUploadAt.Format("2006-01-02 15:04:05")
}

func (g *GUI) lastUploadAt() (time.Time, bool) {
	var lastUploadAt time.Time

	for _, storage := range g.appConfig.StorageSettings.Get() {
		info, err := os.Stat(constant.Paths.UploadedCache + "_" + storage.Name)
		if err != nil {
			continue
		}

		if info.ModTime().After(lastUploadAt) {
			lastUploadAt = info.ModTime()
		}
	}

	return lastUploadAt, !lastUploadAt.IsZero()
}

func (g *GUI) RefreshConnectedAccount() {
	logger.FuncDebug()

	allAccount := len(g.appConfig.AccountSettings.Get())
	authenticatedAccount := len(g.accountManager.GetConnectedAccount())
	connectedText := "Connected (" + strconv.Itoa(authenticatedAccount) + "/" + strconv.Itoa(allAccount) + ")"

	selectedAccount := g.accountManager.GetSelected()
	if selectedAccount != nil && selectedAccount.IsConnected() {
		g.connectedLabel.SetText(connectedText + ": " + selectedAccount.AccountName())
	} else {
		g.connectedLabel.SetText(connectedText)
	}
}
