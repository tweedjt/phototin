package main

import (
	"errors"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const staleAfter = 3 * 24 * time.Hour

type Status struct {
	Photos      int          `json:"photos"`
	Videos      int          `json:"videos"`
	Bytes       int64        `json:"bytes"`
	PhotoBytes  int64        `json:"photoBytes"`
	VideoBytes  int64        `json:"videoBytes"`
	TrashBytes  int64        `json:"trashBytes"`
	Free        int64        `json:"free"`
	Total       int64        `json:"total"` // the storage limit, or else the whole disk
	Limit       *int64       `json:"limit"`
	Plan        *Plan        `json:"plan"`
	LastUpload  *time.Time   `json:"lastUpload"`
	Stale       bool         `json:"stale"`
	LastBackup  *time.Time   `json:"lastBackup"`
	Unchecked   int          `json:"unchecked"`
	Problems    []Problem    `json:"problems"`
	Unseen      int          `json:"unseen"`      // not yet found by what is in them
	Copy        string       `json:"copy"`        // the state of the second copy
	WithoutCopy int          `json:"withoutCopy"` // how many still have only one
	Cloud       *CloudStatus `json:"cloud"`       // nil without one, and for everyone but admins
	Returning   *Returning   `json:"returning"`   // while photos come back to a new server
}

type Problem struct {
	Name    string `json:"name"`
	Path    string `json:"path"`
	Problem string `json:"problem"`
}

func (a Account) Status() (Status, error) {
	var status Status
	err := a.db.QueryRow(`SELECT count(*) FILTER (WHERE mime NOT LIKE 'video/%'),
		count(*) FILTER (WHERE mime LIKE 'video/%' AND NOT is_motion),
		COALESCE(sum(size), 0),
		COALESCE(sum(size) FILTER (WHERE NOT trashed AND (mime NOT LIKE 'video/%' OR is_motion)), 0),
		COALESCE(sum(size) FILTER (WHERE NOT trashed AND mime LIKE 'video/%' AND NOT is_motion), 0),
		COALESCE(sum(size) FILTER (WHERE trashed), 0)
		FROM items WHERE owner_id = ?`, a.User.ID).
		Scan(&status.Photos, &status.Videos, &status.Bytes, &status.PhotoBytes, &status.VideoBytes, &status.TrashBytes)
	if err != nil {
		return status, err
	}

	status.Free, status.Total, err = diskSpace(a.photos)
	if err != nil {
		return status, err
	}
	status.Limit, err = a.storageLimit()
	if err != nil {
		return status, err
	}
	if status.Limit != nil {
		status.Free = max(0, min(status.Free, *status.Limit-status.Bytes))
		status.Total = max(*status.Limit, status.Bytes)
	}
	if err := a.applyPlan(&status); err != nil {
		return status, err
	}
	status.LastUpload, err = a.lastUpload()
	if err != nil {
		return status, err
	}
	status.Stale = status.LastUpload != nil && time.Since(*status.LastUpload) > staleAfter

	status.LastBackup, err = a.lastBackup()
	if err != nil {
		return status, err
	}
	status.Unchecked, err = a.CountUnchecked()
	if err != nil {
		return status, err
	}
	status.Unseen, err = a.countUnseen()
	if err != nil {
		return status, err
	}
	unread, err := a.countUnread()
	if err != nil {
		return status, err
	}
	status.Unseen = max(status.Unseen, unread)
	status.Problems, err = a.Problems()
	if err != nil {
		return status, err
	}
	status.Returning = a.returningStatus()
	status.Copy, err = a.copyState()
	if err != nil {
		return status, err
	}
	err = a.db.QueryRow(`SELECT count(*) FROM assets LEFT JOIN copies USING (path, hash)
		WHERE owner_id = ? AND copies.path IS NULL`, a.User.ID).Scan(&status.WithoutCopy)
	if err != nil || !a.User.IsAdmin {
		return status, err
	}
	cloud, err := a.CloudStatus()
	if cloud.State != cloudOff && !a.isPhone {
		status.Cloud = &cloud
	}
	return status, err
}

// diskSpace asks df, because statfs block sizes are unreliable on shared mounts.
func diskSpace(path string) (free, total int64, err error) {
	if _, isServer := tools.(programs); !isServer {
		var disk syscall.Statfs_t
		err := syscall.Statfs(path, &disk)
		return int64(disk.Bavail) * int64(disk.Bsize), int64(disk.Blocks) * int64(disk.Bsize), err
	}
	output, err := exec.Command("df", "-Pk", path).Output()
	if err != nil {
		return 0, 0, err
	}
	lines := strings.Split(string(output), "\n")
	fields := strings.Fields(lines[1])
	used, usedErr := strconv.ParseInt(fields[2], 10, 64)
	available, availableErr := strconv.ParseInt(fields[3], 10, 64)
	return available * 1024, (used + available) * 1024, errors.Join(usedErr, availableErr)
}

// RecordUpload notes that a client got through, even if it sent nothing new.
func (a Account) RecordUpload() error {
	_, err := a.db.Exec(`UPDATE users SET last_upload = ? WHERE id = ?`, time.Now().UTC().Format(time.RFC3339), a.User.ID)
	return err
}

func (a Account) lastUpload() (*time.Time, error) {
	var value *string
	err := a.db.QueryRow(`SELECT last_upload FROM users WHERE id = ?`, a.User.ID).Scan(&value)
	if err != nil || value == nil {
		return nil, err
	}
	uploaded, err := time.Parse(time.RFC3339, *value)
	return &uploaded, err
}

func (s *Store) set(key, value string) error {
	_, err := s.db.Exec(`INSERT INTO settings (key, value) VALUES (?, ?)
		ON CONFLICT DO UPDATE SET value = excluded.value`, key, value)
	return err
}
