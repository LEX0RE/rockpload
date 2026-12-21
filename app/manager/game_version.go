package manager

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"time"

	"github.com/LEX0RE/rockpload/app/tools/logger"
)

const (
	rlapiVersionURL       = "https://raw.githubusercontent.com/dank/rlapi/master/psynet.go"
	gameVersionServiceURL = "https://lexore.ca/rocky/api/rockpload/game-version"

	gameVersionTimeout  = 15 * time.Second
	gameVersionMaxBytes = 1 << 20
)

var (
	gameVersionClient = &http.Client{Timeout: gameVersionTimeout}

	errIncompleteGameVersion = errors.New("game version or feature set is missing")

	rlapiConstantRegex = regexp.MustCompile(`(?m)^\s*(?:const\s+)?(gameVersion|featureSet|buildSecret)\s*=\s*"([^"\s]+)"`)
)

type gameVersionSource struct {
	name  string
	fetch func() (RLVersionInfo, error)
}

// defaultGameVersionSources are tried in order, only once every known version has failed
func defaultGameVersionSources() []gameVersionSource {
	return []gameVersionSource{
		{name: "RLAPI repository", fetch: func() (RLVersionInfo, error) { return fetchRLAPIGameVersion(rlapiVersionURL) }},
		{name: "Rocky website", fetch: func() (RLVersionInfo, error) { return fetchWebsiteGameVersion(gameVersionServiceURL) }},
	}
}

func fetchRLAPIGameVersion(url string) (RLVersionInfo, error) {
	logger.FuncDebug()

	body, err := fetchGameVersionBody(url)
	if err != nil {
		return RLVersionInfo{}, err
	}

	return parseRLAPIGameVersion(body)
}

// parseRLAPIGameVersion reads the version constants from the RLAPI source code
func parseRLAPIGameVersion(source []byte) (RLVersionInfo, error) {
	logger.FuncDebug()

	var info RLVersionInfo
	for _, match := range rlapiConstantRegex.FindAllSubmatch(source, -1) {
		value := string(match[2])

		switch string(match[1]) {
		case "gameVersion":
			info.GameVersion = value
		case "featureSet":
			info.FeatureSet = value
		case "buildSecret":
			info.BuildSecret = value
		}
	}

	if !info.isComplete() {
		return RLVersionInfo{}, errIncompleteGameVersion
	}

	return info, nil
}

func fetchWebsiteGameVersion(url string) (RLVersionInfo, error) {
	logger.FuncDebug()

	body, err := fetchGameVersionBody(url)
	if err != nil {
		return RLVersionInfo{}, err
	}

	var info RLVersionInfo
	if err := json.Unmarshal(body, &info); err != nil {
		return RLVersionInfo{}, err
	}

	if !info.isComplete() {
		return RLVersionInfo{}, errIncompleteGameVersion
	}

	return info, nil
}

func fetchGameVersionBody(url string) ([]byte, error) {
	logger.FuncDebug()

	resp, err := gameVersionClient.Get(url)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("game version request failed with status %d", resp.StatusCode)
	}

	return io.ReadAll(io.LimitReader(resp.Body, gameVersionMaxBytes))
}
