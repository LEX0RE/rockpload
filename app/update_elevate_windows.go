//go:build windows

package app

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"

	"github.com/LEX0RE/rockpload/app/tools/logger"
	"github.com/inconshreveable/go-update"
	"golang.org/x/sys/windows"
)

const (
	updateHelperFlag      = "--apply-update"
	seeMaskNoCloseProcess = 0x00000040
)

var procShellExecuteExW = windows.NewLazySystemDLL("shell32.dll").NewProc("ShellExecuteExW")

// Mirrors SHELLEXECUTEINFOW, the field order and types must match the Win32 layout.
type shellExecuteInfo struct {
	cbSize         uint32
	fMask          uint32
	hwnd           windows.Handle
	lpVerb         *uint16
	lpFile         *uint16
	lpParameters   *uint16
	lpDirectory    *uint16
	nShow          int32
	hInstApp       windows.Handle
	lpIDList       uintptr
	lpClass        *uint16
	hkeyClass      windows.Handle
	dwHotKey       uint32
	hIconOrMonitor windows.Handle
	hProcess       windows.Handle
}

// applyUpdateElevated is used when the executable lives in a folder the user can't write to
// (e.g. C:\Program Files). It relaunches the current executable with a UAC prompt so it can
// replace itself, then waits for it to finish.
func applyUpdateElevated(data []byte, cause error) error {
	logger.FuncDebug()

	logger.Rlogger.Info("No write access to the install folder, retrying the update with elevated permissions", slog.Any("err", cause))

	exe, err := os.Executable()
	if err != nil {
		return cause
	}

	tmp, err := os.CreateTemp("", "rockpload-update-*.exe")
	if err != nil {
		return fmt.Errorf("failed to stage update: %w", err)
	}
	tmpPath := tmp.Name()
	errPath := tmpPath + ".err"
	defer os.Remove(tmpPath)
	defer os.Remove(errPath)

	_, err = tmp.Write(data)
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return fmt.Errorf("failed to stage update: %w", err)
	}

	hash := sha256.Sum256(data)
	params := strings.Join([]string{updateHelperFlag, syscall.EscapeArg(tmpPath), hex.EncodeToString(hash[:])}, " ")

	exitCode, err := runElevated(exe, params)
	if errors.Is(err, windows.ERROR_CANCELLED) {
		return fmt.Errorf("administrator permission is required to update Rockpload in %s: %w", filepath.Dir(exe), cause)
	}
	if err != nil {
		return fmt.Errorf("failed to start elevated updater: %w", err)
	}

	if exitCode != 0 {
		if msg, readErr := os.ReadFile(errPath); readErr == nil && len(msg) > 0 {
			return fmt.Errorf("elevated updater failed: %s", strings.TrimSpace(string(msg)))
		}
		return fmt.Errorf("elevated updater failed with exit code %d", exitCode)
	}

	return nil
}

func runElevated(file string, params string) (uint32, error) {
	logger.FuncDebug()

	verbPtr, err := windows.UTF16PtrFromString("runas")
	if err != nil {
		return 0, err
	}
	filePtr, err := windows.UTF16PtrFromString(file)
	if err != nil {
		return 0, err
	}
	paramsPtr, err := windows.UTF16PtrFromString(params)
	if err != nil {
		return 0, err
	}

	info := shellExecuteInfo{
		fMask:        seeMaskNoCloseProcess,
		lpVerb:       verbPtr,
		lpFile:       filePtr,
		lpParameters: paramsPtr,
		nShow:        windows.SW_HIDE,
	}
	info.cbSize = uint32(unsafe.Sizeof(info))

	ret, _, callErr := procShellExecuteExW.Call(uintptr(unsafe.Pointer(&info)))
	if ret == 0 {
		return 0, callErr
	}
	if info.hProcess == 0 {
		return 0, errors.New("elevated process handle unavailable")
	}
	defer windows.CloseHandle(info.hProcess)

	if _, err := windows.WaitForSingleObject(info.hProcess, windows.INFINITE); err != nil {
		return 0, err
	}

	var exitCode uint32
	if err := windows.GetExitCodeProcess(info.hProcess, &exitCode); err != nil {
		return 0, err
	}

	return exitCode, nil
}

// RunUpdateHelper handles the elevated relaunch started by applyUpdateElevated.
// It returns true when the process was started as the helper and must exit with the returned code.
func RunUpdateHelper(args []string) (bool, int) {
	if len(args) != 4 || args[1] != updateHelperFlag {
		return false, 0
	}

	if err := applyUpdateFile(args[2], args[3]); err != nil {
		_ = os.WriteFile(args[2]+".err", []byte(err.Error()), 0644)
		return true, 1
	}

	return true, 0
}

func applyUpdateFile(path string, checksum string) error {
	if checksum == "" {
		return errors.New("missing checksum")
	}

	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}

	if !verifyChecksum(data, checksum) {
		return errors.New("invalid checksum")
	}

	return update.Apply(bytes.NewReader(data), update.Options{})
}
