package notify

import (
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/LEX0RE/rockpload/app/tools/logger"
	"github.com/LEX0RE/rockpload/app/tools/usererr"
)

func TestMain(m *testing.M) {
	logger.Rlogger = slog.New(slog.DiscardHandler)
	os.Exit(m.Run())
}

func TestPostMergesUnreadWithSameKey(t *testing.T) {
	c := NewCenter("")

	err := &usererr.HTTPError{Service: "Site", StatusCode: 401, Status: "401 Unauthorized"}
	c.Post(FromError("Upload", err, DisplayBanner))
	merged := c.Post(FromError("Upload", err, DisplayBanner))

	if merged.Count != 2 {
		t.Errorf("Count = %d, want 2", merged.Count)
	}

	if got := len(c.List()); got != 1 {
		t.Fatalf("len(List()) = %d, want 1", got)
	}

	if c.UnreadCount() != 1 {
		t.Errorf("UnreadCount() = %d, want 1", c.UnreadCount())
	}
}

func TestPostAfterReadMakesNewEntry(t *testing.T) {
	c := NewCenter("")

	first := c.Post(FromError("Upload", errors.New("x"), DisplayBanner))
	c.MarkRead(first.ID)
	c.Post(FromError("Upload", errors.New("x"), DisplayBanner))

	if got := len(c.List()); got != 2 {
		t.Errorf("len(List()) = %d, want 2", got)
	}
}

func TestDialogIsReadBannerIsNot(t *testing.T) {
	c := NewCenter("")

	c.Post(FromError("Login", errors.New("a"), DisplayDialog))
	if _, ok := c.LatestUnread(); ok {
		t.Error("a dialog notification should be read")
	}

	banner := c.Post(FromError("Upload", errors.New("b"), DisplayBanner))
	latest, ok := c.LatestUnread()
	if !ok || latest.ID != banner.ID {
		t.Errorf("LatestUnread() = %+v, %v, want the banner notification", latest, ok)
	}

	c.MarkAllRead()
	if c.UnreadCount() != 0 {
		t.Errorf("UnreadCount() = %d after MarkAllRead", c.UnreadCount())
	}
}

func TestHistoryIsSavedAndCapped(t *testing.T) {
	path := filepath.Join(t.TempDir(), "notifications.json")

	c := NewCenter(path)
	for i := range MaxHistory + 10 {
		c.Post(Notification{Level: LevelInfo, Title: "n", Key: string(rune('a' + i%26)), Display: DisplayHistory})
	}

	reloaded := NewCenter(path)
	list := reloaded.List()
	if len(list) != MaxHistory {
		t.Fatalf("len(List()) = %d, want %d", len(list), MaxHistory)
	}

	next := reloaded.Post(Notification{Title: "next", Display: DisplayHistory})
	if next.ID <= list[0].ID {
		t.Errorf("new ID %d is not after the newest saved ID %d", next.ID, list[0].ID)
	}

	reloaded.Clear()
	if len(NewCenter(path).List()) != 0 {
		t.Error("Clear() was not saved")
	}
}

func TestNilCenterIsSafe(t *testing.T) {
	var c *Center
	c.Report("x", errors.New("y"), DisplayDialog)
	c.MarkAllRead()

	if c.UnreadCount() != 0 || c.List() != nil {
		t.Error("nil center should be empty")
	}
}

func TestResolvePrefix(t *testing.T) {
	c := NewCenter("")

	c.Post(FromError("Login: Player (ID: 0)", errors.New("a"), DisplayBanner))
	c.Post(FromError("Upload to Site", errors.New("b"), DisplayBanner))

	c.ResolvePrefix("Login")

	latest, ok := c.LatestUnread()
	if c.UnreadCount() != 1 || !ok || latest.Source != "Upload to Site" {
		t.Errorf("after ResolvePrefix, unread = %d, latest = %+v", c.UnreadCount(), latest)
	}
}
