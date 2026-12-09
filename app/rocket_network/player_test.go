package rocket_network

import (
	"encoding/json"
	"io"
	"log/slog"
	"sync"
	"testing"

	"github.com/LEX0RE/rockpload/app/tools/logger"
	"github.com/dank/rlapi"
)

func TestPlayerMarshalKeepsConfigKeys(t *testing.T) {
	playerID := rlapi.NewPlayerID(rlapi.PlatformEpic, "id")
	p := &Player{PlayerName: "Name", Auth: &Auth{ProfileId: 3}, PlayerID: &playerID}
	p.SetLastCheckOnline(true)

	data, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}

	var got map[string]any
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}

	for _, key := range []string{"player_name", "auth", "player_id"} {
		if _, ok := got[key]; !ok {
			t.Errorf("marshaled player %s misses key %q", data, key)
		}
	}

	if len(got) != 3 {
		t.Errorf("marshaled player %s has unexpected keys", data)
	}
}

func TestPlayerConcurrentAccess(t *testing.T) {
	previousLogger := logger.Rlogger
	logger.Rlogger = slog.New(slog.NewTextHandler(io.Discard, nil))
	t.Cleanup(func() { logger.Rlogger = previousLogger })

	p := &Player{PlayerName: "Name", Auth: &Auth{ProfileId: 1}}

	var wg sync.WaitGroup
	for range 10 {
		wg.Go(func() { p.SetProfile(rlapi.PlayerData{PlayerName: "Other"}) })
		wg.Go(func() { _ = p.Name() })
		wg.Go(func() { _, _ = json.Marshal(p) })
		wg.Go(func() { p.LinkPlatform("Steam|1|0", "Steam") })
		wg.Go(func() { _ = p.KnownPlayerIDs() })
	}

	wg.Wait()
}

func TestAccountJSONKeepsUnused(t *testing.T) {
	previousLogger := logger.Rlogger
	logger.Rlogger = slog.New(slog.NewTextHandler(io.Discard, nil))
	t.Cleanup(func() { logger.Rlogger = previousLogger })

	ac := &Account{Player: &Player{PlayerName: "Name", Auth: &Auth{ProfileId: 2}}}
	ac.SetUnused(true)

	data, err := json.Marshal(ac)
	if err != nil {
		t.Fatal(err)
	}

	var raw map[string]any
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatal(err)
	}
	if raw["is_unused"] != true {
		t.Fatalf("marshaled account %s, want is_unused true", data)
	}

	var decoded Account
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatal(err)
	}
	if !decoded.IsUnused() || decoded.Player == nil || decoded.Player.Name() != "Name" {
		t.Fatalf("decoded account = unused %v, player %+v", decoded.IsUnused(), decoded.Player)
	}
}

func TestCleanAuthCode(t *testing.T) {
	tests := map[string]string{
		"abc123":     "abc123",
		` "abc123" `: "abc123",
		`{"redirectUrl":"https://x","authorizationCode":"abc123","exchangeCode":null}`: "abc123",
		`"authorizationCode": "abc123"`: "abc123",
	}

	for input, want := range tests {
		if got := cleanAuthCode(input); got != want {
			t.Errorf("cleanAuthCode(%q) = %q, want %q", input, got, want)
		}
	}
}
