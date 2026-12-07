package notify

import (
	"context"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/LEX0RE/rockpload/app/tools"
	"github.com/LEX0RE/rockpload/app/tools/logger"
	"github.com/LEX0RE/rockpload/app/tools/usererr"
)

const (
	EventPosted  tools.EventType = "notification_posted"
	EventChanged tools.EventType = "notifications_changed"

	MaxHistory = 200
)

type Level string

const (
	LevelError   Level = "error"
	LevelWarning Level = "warning"
	LevelInfo    Level = "info"
)

type Display uint8

const (
	DisplayBanner Display = iota
	DisplayDialog
	DisplayHistory
)

type Notification struct {
	ID      int64     `json:"id"`
	Time    time.Time `json:"time"`
	Level   Level     `json:"level"`
	Source  string    `json:"source"`
	Title   string    `json:"title"`
	Message string    `json:"message"`
	Fix     string    `json:"fix,omitempty"`
	Details string    `json:"details,omitempty"`
	Key     string    `json:"key,omitempty"`
	Count   int       `json:"count"`
	Read    bool      `json:"read"`

	Display Display `json:"-"`
}

func FromError(source string, err error, display Display) Notification {
	explained := usererr.Explain(err)

	return Notification{
		Level:   LevelError,
		Source:  source,
		Title:   explained.Title,
		Message: explained.Message,
		Fix:     explained.Fix,
		Details: usererr.Details(err),
		Key:     source + "|" + string(explained.Code),
		Display: display,
	}
}

func Warning(source string, err error, display Display) Notification {
	n := FromError(source, err, display)
	n.Level = LevelWarning

	return n
}

type Center struct {
	mu     sync.Mutex
	path   string
	items  []Notification
	nextID int64

	EventManager *tools.EventManager
}

func NewCenter(path string) *Center {
	logger.FuncDebug()

	c := &Center{path: path, EventManager: tools.NewEventManager()}

	if path != "" {
		if err := tools.LoadJSONFilePath(path, &c.items, false); err != nil {
			logger.Rlogger.Warn("Failed to load the notification history, starting a new one", slog.Any("err", err))
			c.items = nil
		}
	}

	for _, n := range c.items {
		c.nextID = max(c.nextID, n.ID)
	}

	return c
}

func (c *Center) Post(n Notification) Notification {
	logger.FuncDebug()

	if c == nil {
		return n
	}

	logLevel := slog.LevelInfo
	switch n.Level {
	case LevelError:
		logLevel = slog.LevelError
	case LevelWarning:
		logLevel = slog.LevelWarn
	}

	logger.Rlogger.Log(context.Background(), logLevel, "Notification", slog.String("Source", n.Source), slog.String("Title", n.Title), slog.String("Message", n.Message), slog.String("Details", n.Details))

	c.mu.Lock()

	n.Time = time.Now()
	n.Count = 1
	n.Read = n.Display != DisplayBanner || n.Level == LevelInfo

	if index := c.unreadIndexLocked(n.Key); index != -1 {
		previous := c.items[index]
		c.items = slices.Delete(c.items, index, index+1)

		n.ID = previous.ID
		n.Count = previous.Count + 1
	} else {
		c.nextID++
		n.ID = c.nextID
	}

	c.items = append(c.items, n)
	if len(c.items) > MaxHistory {
		c.items = slices.Clone(c.items[len(c.items)-MaxHistory:])
	}

	c.saveLocked()
	c.mu.Unlock()

	c.EventManager.Notify(EventPosted, n)
	c.EventManager.Notify(EventChanged, nil)

	return n
}

func (c *Center) Report(source string, err error, display Display) {
	logger.FuncDebug()

	if err == nil {
		return
	}

	c.Post(FromError(source, err, display))
}

func (c *Center) unreadIndexLocked(key string) int {
	if key == "" {
		return -1
	}

	for i := len(c.items) - 1; i >= 0; i-- {
		if c.items[i].Key == key && !c.items[i].Read {
			return i
		}
	}

	return -1
}

func (c *Center) List() []Notification {
	if c == nil {
		return nil
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	list := slices.Clone(c.items)
	slices.Reverse(list)

	return list
}

func (c *Center) UnreadCount() int {
	if c == nil {
		return 0
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	count := 0
	for _, n := range c.items {
		if !n.Read {
			count++
		}
	}

	return count
}

func (c *Center) LatestUnread() (Notification, bool) {
	if c == nil {
		return Notification{}, false
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	for i := len(c.items) - 1; i >= 0; i-- {
		if !c.items[i].Read {
			return c.items[i], true
		}
	}

	return Notification{}, false
}

func (c *Center) MarkRead(id int64) {
	logger.FuncDebug()

	c.update(func() bool {
		for i := range c.items {
			if c.items[i].ID == id && !c.items[i].Read {
				c.items[i].Read = true
				return true
			}
		}

		return false
	})
}

func (c *Center) MarkAllRead() {
	logger.FuncDebug()

	c.update(func() bool {
		changed := false
		for i := range c.items {
			if !c.items[i].Read {
				c.items[i].Read = true
				changed = true
			}
		}

		return changed
	})
}

func (c *Center) ResolvePrefix(prefix string) {
	logger.FuncDebug()

	c.update(func() bool {
		changed := false
		for i := range c.items {
			if !c.items[i].Read && strings.HasPrefix(c.items[i].Source, prefix) {
				c.items[i].Read = true
				changed = true
			}
		}

		return changed
	})
}

func (c *Center) Clear() {
	logger.FuncDebug()

	c.update(func() bool {
		changed := len(c.items) > 0
		c.items = nil

		return changed
	})
}

func (c *Center) update(change func() bool) {
	if c == nil {
		return
	}

	c.mu.Lock()
	changed := change()
	if changed {
		c.saveLocked()
	}
	c.mu.Unlock()

	if changed {
		c.EventManager.Notify(EventChanged, nil)
	}
}

func (c *Center) saveLocked() {
	if c.path == "" {
		return
	}

	if err := tools.SaveJSONFilePath(c.path, c.items); err != nil {
		logger.Rlogger.Warn("Failed to save the notification history", slog.Any("err", err))
	}
}
