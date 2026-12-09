package upload

import (
	"bufio"
	"log/slog"
	"os"
	"strings"
	"time"

	"github.com/LEX0RE/rockpload/app/config"
	"github.com/LEX0RE/rockpload/app/constant"
	"github.com/LEX0RE/rockpload/app/tools/logger"
	"github.com/LEX0RE/rockpload/app/tools/usererr"
)

const (
	MAX_CACHE_SIZE_FACTOR = 2
	HISTORY_PER_ACCOUNT   = 20
)

type UploadCache struct {
	indexName string
	items     []string
	index     map[string]bool
	max       int
}

type UploadedCacheSet struct {
	caches []*UploadCache
}

func LoadActiveUploadedCaches(storageConfigs []*config.StorageConfig, nAccount int) *UploadedCacheSet {
	logger.FuncDebug()

	set := &UploadedCacheSet{}
	for _, storageConfig := range storageConfigs {
		if !storageConfig.Enabled {
			continue
		}

		set.caches = append(set.caches, LoadUploadedCache(storageConfig.Name, nAccount))
	}

	return set
}

func (s *UploadedCacheSet) IsUploadedEverywhere(matchGUID string) bool {
	logger.FuncDebug()

	if s == nil || len(s.caches) == 0 {
		return false
	}

	for _, c := range s.caches {
		if !c.index[matchGUID] {
			return false
		}
	}

	return true
}

func LoadUploadedCache(indexName string, nAccount int) *UploadCache {
	logger.FuncDebug()
	c := &UploadCache{
		indexName: indexName,
		items:     []string{},
		index:     make(map[string]bool),
		max:       nAccount * HISTORY_PER_ACCOUNT * MAX_CACHE_SIZE_FACTOR,
	}

	file, err := os.Open(c.cachePath())
	if err != nil {
		if !os.IsNotExist(err) {
			logger.Rlogger.Error("Failed to read the upload cache, starting empty", slog.String("Path", c.cachePath()), slog.Any("err", err))
		}

		return c
	}
	defer file.Close()

	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		id := strings.TrimSpace(scanner.Text())
		if id == "" {
			continue
		}

		c.items = append(c.items, id)
		c.index[id] = true
	}

	if err := scanner.Err(); err != nil {
		logger.Rlogger.Error("Error while loading uploaded cache file", slog.Any("err", err))
	}

	return c
}

func (c *UploadCache) cachePath() string {
	return constant.Paths.UploadedCache + "_" + c.indexName
}

func (c *UploadCache) Add(id string) error {
	logger.FuncDebug()
	if c.index[id] {
		return nil
	}

	c.items = append(c.items, id)
	c.index[id] = true

	return c.Save()
}

func (c *UploadCache) ensureCapacity() {
	logger.FuncDebug()

	for len(c.items) > c.max {
		old := c.items[0]
		c.items = c.items[1:]
		delete(c.index, old)
	}
}

func (c *UploadCache) Save() error {
	logger.FuncDebug()

	c.ensureCapacity()

	f, err := os.OpenFile(c.cachePath(), os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0600)
	if err != nil {
		return cacheSaveError(err)
	}

	for _, id := range c.items {
		if _, err := f.WriteString(id + "\n"); err != nil {
			f.Close()
			return cacheSaveError(err)
		}
	}

	return cacheSaveError(f.Close())
}

func cacheSaveError(err error) error {
	if err == nil {
		return nil
	}

	return usererr.New(usererr.CodeUploadCacheNotSaved, "Upload list not saved",
		"Rockpload could not record which replays were uploaded, so they may be sent again later.",
		"Check that the disk is not full and that the Rockpload cache folder is writable.", err)
}

func (c *UploadCache) Clear() error {
	logger.FuncDebug()

	c.items = []string{}
	c.index = make(map[string]bool)

	err := os.Remove(c.cachePath())
	if err != nil && !os.IsNotExist(err) {
		return err
	}

	return nil
}

func (c *UploadCache) Touch() error {
	logger.FuncDebug()

	currentTime := time.Now()
	err := os.Chtimes(c.cachePath(), currentTime, currentTime)
	if err != nil {
		if os.IsNotExist(err) {
			file, createErr := os.Create(c.cachePath())
			if createErr != nil {
				return createErr
			}

			file.Close()
			return nil
		}
		return err
	}

	return nil
}
