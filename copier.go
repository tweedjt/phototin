package main

import (
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

const (
	copyMarker    = ".phototin-copy"
	copyInterval  = time.Minute
	keepDeleted   = "-30 days" // how long the second copy keeps what was deleted
	recheckCopies = "-60 days"
)

// The second copy is a folder on another drive, with the same layout as the photo
// folder, so it can take its place. A marker file tells whether the right drive is
// there: without it nothing is written, or an unplugged drive would fill the server's disk.
const (
	copyUnavailable  = "unavailable"  // no folder was set up for it
	copyReady        = "ready"        // there is a folder, but it is not in use
	copyOn           = "on"           //
	copyDisconnected = "disconnected" // the drive is gone
	copyDifferent    = "different"    // another drive is in its place
)

var (
	errDamagedSource = errors.New("the original does not match its hash")
	errNoCopyFolder  = errors.New("there is no drive for a second copy")
)

type CopyStatus struct {
	State      string `json:"state"`
	Total      int    `json:"total"`
	Copied     int    `json:"copied"`
	Free       int64  `json:"free"`
	IsFull     bool   `json:"isFull"`
	IsSameDisk bool   `json:"isSameDisk"`
}

func (l *Library) setting(key string) (value string, err error) {
	err = l.db.QueryRow(`SELECT value FROM settings WHERE key = ?`, key).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return value, err
}

func (l *Library) copyState() (string, error) {
	info, err := os.Stat(l.copyFolder)
	if err != nil || !info.IsDir() {
		return copyUnavailable, nil
	}
	expected, err := l.setting("copy_id")
	if err != nil {
		return "", err
	}
	if expected == "" {
		return copyReady, nil
	}
	found, err := os.ReadFile(filepath.Join(l.copyFolder, copyMarker))
	switch {
	case err != nil:
		return copyDisconnected, nil
	case strings.TrimSpace(string(found)) != expected:
		return copyDifferent, nil
	}
	return copyOn, nil
}

// StartCopy uses the drive that is there now. One that PhotoTin used before is picked up where it was.
func (l *Library) StartCopy() error {
	state, err := l.copyState()
	if err != nil {
		return err
	}
	if state == copyUnavailable {
		return errNoCopyFolder
	}
	marker := filepath.Join(l.copyFolder, copyMarker)
	found, _ := os.ReadFile(marker)
	id := strings.TrimSpace(string(found))
	if id == "" {
		id = rand.Text()
		if err := os.WriteFile(marker, []byte(id+"\n"), 0o644); err != nil {
			return err
		}
	}
	if _, err := l.db.Exec(`DELETE FROM copies`); err != nil {
		return err
	}
	return l.set("copy_id", id)
}

// StopCopy leaves the files where they are.
func (l *Library) StopCopy() error {
	_, err := l.db.Exec(`DELETE FROM settings WHERE key = 'copy_id'`)
	return err
}

func (l *Library) CopyStatus() (CopyStatus, error) {
	state, err := l.copyState()
	if err != nil {
		return CopyStatus{}, err
	}
	status := CopyStatus{State: state, IsFull: l.copyIsFull.Load()}
	err = l.db.QueryRow(`SELECT count(*), count(copies.path) FROM assets LEFT JOIN copies USING (path, hash)`).
		Scan(&status.Total, &status.Copied)
	if err != nil || state == copyUnavailable {
		return status, err
	}
	status.IsSameDisk = isSameDisk(l.photos, l.copyFolder)
	status.Free, _, err = diskSpace(l.copyFolder)
	return status, err
}

func isSameDisk(a, b string) bool {
	first, errA := os.Stat(a)
	second, errB := os.Stat(b)
	if errA != nil || errB != nil {
		return false
	}
	return first.Sys().(*syscall.Stat_t).Dev == second.Sys().(*syscall.Stat_t).Dev
}

func (l *Library) CopyEverything() {
	for {
		if err := l.copyAll(); err != nil {
			log.Printf("second copy: %v", err)
		}
		select {
		case <-l.wakeCopier:
		case <-time.After(copyInterval):
		}
	}
}

func (l *Library) copyAll() error {
	state, err := l.copyState()
	if err != nil || state != copyOn {
		return err
	}
	waiting, err := l.withoutCopy()
	if err != nil {
		return err
	}
	for _, asset := range waiting {
		err := l.copyAsset(asset)
		l.copyIsFull.Store(errors.Is(err, syscall.ENOSPC))
		if errors.Is(err, errDamagedSource) || errors.Is(err, os.ErrNotExist) {
			log.Printf("not copied: %s: %v", asset.Path, err)
			continue // the file check deals with these
		}
		if err != nil {
			return err
		}
	}
	return errors.Join(l.copyBackups(), l.forgetDeleted(), l.recheckOldestCopy())
}

func (l *Library) withoutCopy() ([]Asset, error) {
	rows, err := l.db.Query(`SELECT ` + columns + ` FROM items
		WHERE NOT EXISTS (SELECT 1 FROM copies WHERE copies.path = items.path AND copies.hash = items.hash)
		ORDER BY created_at DESC`)
	if err != nil {
		return nil, err
	}
	return collect(rows, scanAsset)
}

func (l *Library) copyAsset(asset Asset) error {
	target := filepath.Join(l.copyFolder, asset.Path)
	if found, err := inspect(target); err != nil || found.hash != asset.Hash {
		if err := copyVerified(l.OriginalPath(asset), target, l.copyFolder, asset.Hash); err != nil {
			return err
		}
	}
	_, err := l.db.Exec(`INSERT INTO copies (path, hash, checked_at) VALUES (?, ?, datetime('now'))
		ON CONFLICT DO UPDATE SET hash = excluded.hash, checked_at = excluded.checked_at, deleted_at = NULL`,
		asset.Path, asset.Hash)
	return err
}

// copyVerified never leaves a partial or damaged file under its final name.
func copyVerified(from, to, root, hash string) error {
	source, err := os.Open(from)
	if err != nil {
		return err
	}
	defer source.Close()
	temporary := filepath.Join(root, incoming)
	if err := os.MkdirAll(temporary, 0o755); err != nil {
		return err
	}
	file, err := os.CreateTemp(temporary, "copy-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	defer file.Close()

	sum := sha256.New()
	if _, err := io.Copy(io.MultiWriter(file, sum), source); err != nil {
		return err
	}
	if hex.EncodeToString(sum.Sum(nil)) != hash {
		return errDamagedSource
	}
	file.Chmod(0o644) // not every drive's format knows permissions
	if err := errors.Join(file.Sync(), file.Close()); err != nil {
		return err
	}
	return moveInto(file.Name(), to)
}

// copyBackups keeps the database copies on the drive too, so it can restore everything.
func (l *Library) copyBackups() error {
	backups, err := l.backups()
	if err != nil {
		return err
	}
	for _, backup := range backups {
		target := filepath.Join(l.copyFolder, backupFolder, filepath.Base(backup))
		if _, err := os.Stat(target); err == nil {
			continue
		}
		found, err := inspect(backup)
		if err != nil {
			return err
		}
		if err := copyVerified(backup, target, l.copyFolder, found.hash); err != nil {
			return err
		}
	}
	return removeOldBackups(l.copyFolder)
}

func (l *Library) forgetDeleted() error {
	_, err := l.db.Exec(`UPDATE copies SET deleted_at = CASE
		WHEN path IN (SELECT path FROM assets) THEN NULL ELSE COALESCE(deleted_at, datetime('now')) END`)
	if err != nil {
		return err
	}
	rows, err := l.db.Query(`SELECT path FROM copies WHERE deleted_at < datetime('now', ?)`, keepDeleted)
	if err != nil {
		return err
	}
	expired, err := collect(rows, func(row scanner) (path string, err error) { return path, row.Scan(&path) })
	if err != nil {
		return err
	}
	for _, path := range expired {
		err := os.Remove(filepath.Join(l.copyFolder, path))
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if _, err := l.db.Exec(`DELETE FROM copies WHERE path = ?`, path); err != nil {
			return err
		}
	}
	return nil
}

// recheckOldestCopy reads back one file at a time. A damaged one is forgotten, and so copied again.
func (l *Library) recheckOldestCopy() error {
	var path, hash string
	err := l.db.QueryRow(`SELECT path, hash FROM copies WHERE deleted_at IS NULL AND checked_at < datetime('now', ?)
		ORDER BY checked_at LIMIT 1`, recheckCopies).Scan(&path, &hash)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	found, err := inspect(filepath.Join(l.copyFolder, path))
	if err != nil || found.hash != hash {
		log.Printf("second copy: %s was damaged and will be copied again", path)
		_, err = l.db.Exec(`DELETE FROM copies WHERE path = ?`, path)
		return err
	}
	_, err = l.db.Exec(`UPDATE copies SET checked_at = datetime('now') WHERE path = ?`, path)
	return err
}

// repairFromCopy replaces a missing or damaged original.
func (l *Library) repairFromCopy(asset Asset) bool {
	state, err := l.copyState()
	if err != nil || state != copyOn {
		return false
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	err = copyVerified(filepath.Join(l.copyFolder, asset.Path), l.OriginalPath(asset), l.photos, asset.Hash)
	if err != nil {
		return false
	}
	log.Printf("file check: repaired %s from the second copy", asset.Path)
	return true
}

func (a API) copyStatus(w http.ResponseWriter, _ *http.Request) {
	status, err := a.library.CopyStatus()
	respond(w, http.StatusOK, status, err)
}

func (a API) startCopy(w http.ResponseWriter, _ *http.Request) {
	err := a.library.StartCopy()
	if err == nil {
		select {
		case a.library.wakeCopier <- struct{}{}:
		default:
		}
	}
	finish(w, err)
}

func (a API) stopCopy(w http.ResponseWriter, _ *http.Request) {
	finish(w, a.library.StopCopy())
}
