//go:build !windows

package app

import (
	"os"
	"path/filepath"

	"github.com/LEX0RE/rockpload/app/tools/logger"
	"github.com/LEX0RE/rockpload/app/tools/usererr"
)

// applyUpdateElevated never asks for more permissions outside Windows, it only explains what to do.
func applyUpdateElevated(_ []byte, cause error) error {
	logger.FuncDebug()

	exe, err := os.Executable()
	if err != nil {
		return cause
	}

	return usererr.New(usererr.CodeUpdatePermission, "Update not installed",
		"Rockpload can't write to its folder ("+filepath.Dir(exe)+").",
		"Update it the same way you installed it, or move Rockpload to a folder you own.", cause)
}

func RunUpdateHelper(_ []string) (bool, int) {
	return false, 0
}
