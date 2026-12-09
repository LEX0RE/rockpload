package config

import (
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/LEX0RE/rockpload/app/constant"
	"github.com/LEX0RE/rockpload/app/tools/logger"
	"github.com/LEX0RE/rockpload/app/tools/usererr"
)

func withTempSettings(t *testing.T) *constant.AppPaths {
	t.Helper()

	dir := t.TempDir()
	paths := &constant.AppPaths{
		AccountSettingsFile:  filepath.Join(dir, "account.json"),
		StorageSettingsFile:  filepath.Join(dir, "storage.json"),
		BehaviorSettingsFile: filepath.Join(dir, "behavior.json"),
		SecretSettingsFile:   filepath.Join(dir, ".secrets.json"),
		AppLog:               filepath.Join(dir, "app.log"),
	}

	previousPaths := constant.Paths
	previousLogger := logger.Rlogger
	constant.Paths = paths
	logger.Rlogger = slog.New(slog.NewTextHandler(io.Discard, nil))

	t.Cleanup(func() {
		constant.Paths = previousPaths
		logger.Rlogger = previousLogger
	})

	return paths
}

func TestConcurrentSavesKeepSecrets(t *testing.T) {
	paths := withTempSettings(t)

	cfg := NewAppConfig()
	cfg.StorageSettings.value = storageListConfig{{Name: "Website", Token: "my-token"}}

	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() { _ = cfg.Save() })
		wg.Go(func() {
			if token := cfg.StorageSettings.Get()[0].Token; token != "my-token" {
				t.Errorf("live token = %q during a save, want my-token", token)
			}
		})
	}
	wg.Wait()

	secrets, err := os.ReadFile(paths.SecretSettingsFile)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(secrets), "my-token") {
		t.Errorf("secrets file %s misses the token", secrets)
	}

	storages, err := os.ReadFile(paths.StorageSettingsFile)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(storages), "my-token") {
		t.Errorf("public storage file %s contains the token", storages)
	}
}

func TestSecretFieldsAreOnlyInStorages(t *testing.T) {
	var found []string
	visited := map[reflect.Type]bool{}

	var walk func(reflect.Type)
	walk = func(typ reflect.Type) {
		for typ.Kind() == reflect.Pointer || typ.Kind() == reflect.Slice || typ.Kind() == reflect.Array || typ.Kind() == reflect.Map {
			typ = typ.Elem()
		}

		if typ.Kind() != reflect.Struct || visited[typ] {
			return
		}
		visited[typ] = true

		for i := range typ.NumField() {
			field := typ.Field(i)
			if field.Tag.Get("secret") == "true" {
				found = append(found, typ.Name()+"."+field.Name)
			}

			walk(field.Type)
		}
	}

	walk(reflect.TypeFor[AppConfig]())

	if !slices.Equal(found, []string{"StorageConfig.Token"}) {
		t.Fatalf("secret fields = %v, want only StorageConfig.Token (update AppConfig.snapshot to copy the new ones)", found)
	}
}

func TestLoadSettingsFileKeepsDamagedFile(t *testing.T) {
	paths := withTempSettings(t)

	if err := os.WriteFile(paths.BehaviorSettingsFile, []byte("{not json"), 0600); err != nil {
		t.Fatal(err)
	}

	cfg := NewAppConfig()
	err := loadSettingsFile(paths.BehaviorSettingsFile, &cfg.BehaviorConfig)
	if !usererr.Is(err, usererr.CodeSettingsUnreadable) {
		t.Fatalf("loadSettingsFile() error = %v, want a settings unreadable error", err)
	}

	if _, statErr := os.Stat(paths.BehaviorSettingsFile); !os.IsNotExist(statErr) {
		t.Error("the damaged file must be moved away so the next save does not erase it")
	}

	backups, _ := filepath.Glob(paths.BehaviorSettingsFile + ".broken-*")
	if len(backups) != 1 {
		t.Fatalf("got %d backups, want 1", len(backups))
	}

	if data, _ := os.ReadFile(backups[0]); string(data) != "{not json" {
		t.Errorf("backup content = %q", data)
	}
}

func TestSaveErrorCallsHook(t *testing.T) {
	paths := withTempSettings(t)
	paths.SettingsFolder = filepath.Dir(paths.BehaviorSettingsFile)

	// A folder where the file should be makes the write fail
	if err := os.MkdirAll(paths.BehaviorSettingsFile, 0700); err != nil {
		t.Fatal(err)
	}

	cfg := NewAppConfig()

	var got error
	cfg.OnSaveError = func(err error) { got = err }

	if err := cfg.Save(); err == nil {
		t.Fatal("Save() error = nil, want an error")
	}

	if !usererr.Is(got, usererr.CodeSettingsNotSaved) {
		t.Errorf("OnSaveError got %v, want a settings not saved error", got)
	}
}
