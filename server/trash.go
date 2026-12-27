package main

import (
	"log"
	"os"
	"strconv"
	"time"
)

const (
	usualTrashDays = 30
	trashInterval  = time.Hour
)

// trashDays is how long things stay in the trash, or 0 for as long as people like.
func trashDays() int {
	days, err := strconv.Atoi(os.Getenv("PHOTOTIN_TRASH_DAYS"))
	if err != nil || days < 0 {
		return usualTrashDays
	}
	return days
}

func (l *Library) ClearOldTrash() {
	for !l.isClosed.Load() {
		if count, err := l.clearOldTrash(trashDays()); err != nil {
			log.Printf("clearing the trash: %v", err)
		} else if count > 0 {
			log.Printf("deleted %d files that were in the trash for %d days", count, trashDays())
		}
		time.Sleep(trashInterval)
	}
}

func (l *Library) clearOldTrash(days int) (count int, err error) {
	if days == 0 {
		return 0, nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	rows, err := l.db.Query(`SELECT `+columns+` FROM items WHERE trashed = 1 AND trashed_at < datetime('now', ?)`, "-"+strconv.Itoa(days)+" days")
	if err != nil {
		return 0, err
	}
	old, err := collect(rows, scanAsset)
	if err != nil {
		return 0, err
	}
	for _, asset := range old {
		if err := l.remove(asset); err != nil {
			return count, err
		}
		count++
	}
	return count, nil
}

// daysLeft counts the day it is deleted as 1, and is nil for what stays.
func daysLeft(trashedAt *time.Time, days int) *int {
	if trashedAt == nil || days == 0 {
		return nil
	}
	left := max(1, days-int(time.Since(*trashedAt).Hours()/24))
	return &left
}
