package upload

import (
	"fmt"
	"io"
	"net/http"
	"os"

	"github.com/LEX0RE/rockpload/app/tools/logger"
	"github.com/LEX0RE/rockpload/app/tools/usererr"
)

const replayServerName = "Rocket League replay server"

func downloadFile(url string) (string, error) {
	logger.FuncDebug()
	resp, err := transferClient.Get(url)
	if err != nil {
		return "", fmt.Errorf("failed to download the replay: %w", err)
	}
	defer resp.Body.Close()

	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusForbidden, http.StatusNotFound, http.StatusGone:
		return "", usererr.New(usererr.CodeReplayUnavailable, "Replay unavailable",
			"This replay can no longer be downloaded from Rocket League servers: they only keep replays for a limited time.",
			"Click Fetch Match History to get fresh download links. Matches that are too old can't be uploaded anymore.",
			usererr.NewHTTPError(replayServerName, resp, nil))
	default:
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return "", usererr.NewHTTPError(replayServerName, resp, body)
	}

	tmpFile, err := os.CreateTemp("", "*.replay")
	if err != nil {
		return "", fmt.Errorf("failed to create a temporary file for the replay: %w", err)
	}
	defer tmpFile.Close()

	_, err = io.Copy(tmpFile, resp.Body)
	if err != nil {
		os.Remove(tmpFile.Name())
		return "", fmt.Errorf("failed to download the replay: %w", err)
	}

	return tmpFile.Name(), nil
}
