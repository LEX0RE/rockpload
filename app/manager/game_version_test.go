package manager

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/LEX0RE/rockpload/app/constant"
	"github.com/LEX0RE/rockpload/app/rocket_network"
	"github.com/LEX0RE/rockpload/app/tools"
	"github.com/dank/rlapi"
)

const rlapiSource = `package rlapi

const (
	baseURL      = "https://example.com/rpc"
	gameVersion  = "261215.33795.537503"
	featureSet   = "PrimeUpdate61_ABC"
	buildSecret  = "secret"
	pingInterval = 20 * time.Second
)

func NewPsyNet() *PsyNet {
	return &PsyNet{
		gameVersion: gameVersion,
		featureSet:  featureSet,
	}
}
`

func TestFetchGameVersion(t *testing.T) {
	useTempVersionCache(t)

	full := RLVersionInfo{GameVersion: "261215.33795.537503", FeatureSet: "PrimeUpdate61_ABC", BuildSecret: "secret"}
	noSecret := RLVersionInfo{GameVersion: "1", FeatureSet: "A"}

	tests := []struct {
		name    string
		fetch   func(string) (RLVersionInfo, error)
		status  int
		body    string
		want    RLVersionInfo
		wantErr bool
	}{
		{"rlapi valid", fetchRLAPIGameVersion, 200, rlapiSource, full, false},
		{"rlapi without build secret", fetchRLAPIGameVersion, 200, "const gameVersion = \"1\"\nconst featureSet = \"A\"\n", noSecret, false},
		{"rlapi without feature set", fetchRLAPIGameVersion, 200, "const gameVersion = \"1\"\n", RLVersionInfo{}, true},
		{"rlapi empty value", fetchRLAPIGameVersion, 200, "const gameVersion = \"\"\nconst featureSet = \"A\"\n", RLVersionInfo{}, true},
		{"rlapi unrelated content", fetchRLAPIGameVersion, 200, "<html></html>", RLVersionInfo{}, true},
		{"rlapi not found", fetchRLAPIGameVersion, 404, rlapiSource, RLVersionInfo{}, true},
		{"website valid", fetchWebsiteGameVersion, 200, `{"game_version":"1","feature_set":"A"}`, noSecret, false},
		{"website incomplete", fetchWebsiteGameVersion, 200, `{"game_version":"1"}`, RLVersionInfo{}, true},
		{"website not json", fetchWebsiteGameVersion, 200, "<html></html>", RLVersionInfo{}, true},
		{"website error", fetchWebsiteGameVersion, 500, `{"game_version":"1","feature_set":"A"}`, RLVersionInfo{}, true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tt.status)
				_, _ = w.Write([]byte(tt.body))
			}))
			defer server.Close()

			got, err := tt.fetch(server.URL)
			if (err != nil) != tt.wantErr {
				t.Fatalf("error = %v, wantErr %v", err, tt.wantErr)
			}

			if got != tt.want {
				t.Fatalf("got %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestTryRotatingPsyNetRemoteFallback(t *testing.T) {
	builtIn := RLVersionInfo{GameVersion: "old", FeatureSet: "old", BuildSecret: "old"}
	good := RLVersionInfo{GameVersion: "new", FeatureSet: "new", BuildSecret: "new"}
	goodNoSecret := RLVersionInfo{GameVersion: "new", FeatureSet: "new"}
	goodOldSecret := RLVersionInfo{GameVersion: "new", FeatureSet: "new", BuildSecret: "old"}
	wrongSecret := RLVersionInfo{GameVersion: "new", FeatureSet: "new", BuildSecret: "wrong"}
	wrongVersion := RLVersionInfo{GameVersion: "wrong", FeatureSet: "wrong", BuildSecret: "wrong"}

	errVersion := errors.New("bad version")
	errFetch := errors.New("unreachable")

	type source struct {
		info RLVersionInfo
		err  error
	}

	tests := []struct {
		name         string
		rlapi        source
		website      source
		accepted     RLVersionInfo
		requestErr   error
		wantFetched  []string
		wantRequests int
		wantErr      error
	}{
		{"built-in works", source{info: good}, source{info: good}, builtIn, errVersion, nil, 1, nil},
		{"rlapi works", source{info: good}, source{info: good}, good, errVersion, []string{"rlapi"}, 2, nil},
		{"rlapi unreachable", source{err: errFetch}, source{info: good}, good, errVersion, []string{"rlapi", "website"}, 2, nil},
		{"rlapi incomplete", source{info: RLVersionInfo{GameVersion: "new"}}, source{info: good}, good, errVersion, []string{"rlapi", "website"}, 2, nil},
		{"rlapi outdated", source{info: builtIn}, source{info: good}, good, errVersion, []string{"rlapi", "website"}, 2, nil},
		{"rlapi wrong version", source{info: wrongVersion}, source{info: good}, good, errVersion, []string{"rlapi", "website"}, 3, nil},
		{"rlapi wrong build secret", source{info: wrongSecret}, source{info: good}, good, errVersion, []string{"rlapi", "website"}, 3, nil},
		{"rlapi without build secret", source{info: goodNoSecret}, source{info: good}, good, errVersion, []string{"rlapi", "website"}, 3, nil},
		{"rlapi wrong secret does not leak to website", source{info: wrongSecret}, source{info: goodNoSecret}, goodOldSecret, errVersion, []string{"rlapi", "website"}, 3, nil},
		{"both the same", source{info: wrongVersion}, source{info: wrongVersion}, good, errVersion, []string{"rlapi", "website"}, 2, errVersion},
		{"both unreachable", source{err: errFetch}, source{err: errFetch}, good, errVersion, []string{"rlapi", "website"}, 1, errVersion},
		{"not a version error", source{info: good}, source{info: good}, good, rocket_network.ErrBusy, nil, 1, rocket_network.ErrBusy},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			useTempVersionCache(t)

			var fetched []string
			newSource := func(name string, s source) gameVersionSource {
				return gameVersionSource{name: name, fetch: func() (RLVersionInfo, error) {
					fetched = append(fetched, name)
					return s.info, s.err
				}}
			}

			am := &AccountManager{
				buildSecret:        builtIn.BuildSecret,
				gameVersionSources: []gameVersionSource{newSource("rlapi", tt.rlapi), newSource("website", tt.website)},
			}
			am.AddPsyNetVersion(builtIn)

			requests := 0
			_, err := tryRotatingPsyNet(am, func(psyNet *rlapi.PsyNet) (struct{}, error) {
				requests++
				if toRLVersionInfo(psyNet) == tt.accepted {
					return struct{}{}, nil
				}

				return struct{}{}, tt.requestErr
			})

			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("error = %v, want %v", err, tt.wantErr)
			}

			if !slices.Equal(fetched, tt.wantFetched) {
				t.Fatalf("fetched = %v, want %v", fetched, tt.wantFetched)
			}

			if requests != tt.wantRequests {
				t.Fatalf("requests = %d, want %d", requests, tt.wantRequests)
			}

			if tt.wantErr != nil {
				return
			}

			var cached RLVersionInfo
			if err := tools.LoadJSONFilePath(constant.Paths.LastCachedGameVersion, &cached, false); err != nil {
				t.Fatal(err)
			}

			if cached != tt.accepted {
				t.Fatalf("cached = %+v, want %+v", cached, tt.accepted)
			}
		})
	}
}
