package main

import (
	"errors"
	"log"
	"os"
	"path/filepath"
	"time"
)

const (
	backupFolder  = "phototin-backups"
	backupsToKeep = 14
	backupPrefix  = "phototin-"
)

// BackUpDaily copies the database next to the photos, so one backup of the
// photo folder is enough to restore everything.
func (l *Library) BackUpDaily() {
	for {
		if err := l.backUp(time.Now()); err != nil {
			log.Printf("database backup: %v", err)
		}
		time.Sleep(time.Hour)
	}
}

func (l *Library) backUp(now time.Time) error {
	folder := filepath.Join(l.photos, backupFolder)
	if err := os.MkdirAll(folder, 0o700); err != nil {
		return err
	}
	backup := filepath.Join(folder, backupPrefix+now.Format(time.DateOnly)+".db")
	if _, err := os.Stat(backup); err == nil {
		return nil
	}

	unfinished := filepath.Join(folder, ".unfinished")
	os.Remove(unfinished)
	if _, err := l.db.Exec(`VACUUM INTO ?`, unfinished); err != nil {
		return err
	}
	if err := errors.Join(os.Chmod(unfinished, 0o600), os.Rename(unfinished, backup)); err != nil {
		return err
	}
	return removeOldBackups(l.photos)
}

func removeOldBackups(root string) error {
	backups, err := backupsIn(root)
	if err != nil || len(backups) <= backupsToKeep {
		return err
	}
	for _, old := range backups[:len(backups)-backupsToKeep] {
		if err := os.Remove(old); err != nil {
			return err
		}
	}
	return nil
}

// backups lists the daily copies, oldest first. Other files are never touched.
func (l *Library) backups() ([]string, error) { return backupsIn(l.photos) }

func backupsIn(root string) ([]string, error) {
	return filepath.Glob(filepath.Join(root, backupFolder, backupPrefix+"[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9].db"))
}

func (l *Library) lastBackup() (*time.Time, error) {
	backups, err := l.backups()
	if err != nil || len(backups) == 0 {
		return nil, err
	}
	info, err := os.Stat(backups[len(backups)-1])
	if err != nil {
		return nil, err
	}
	made := info.ModTime()
	return &made, nil
}
