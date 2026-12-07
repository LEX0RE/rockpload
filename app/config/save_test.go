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
