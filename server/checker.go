package main

import (
	"database/sql"
	"errors"
	"log"
	"os"
	"time"
)

const checkInterval = time.Hour

// unchecked matches assets not read back in 30 days, or since a check was requested.
const unchecked = ` FROM items LEFT JOIN checks ON asset_id = id
	WHERE datetime(COALESCE(checked_at, created_at)) < max(datetime('now', '-30 days'),
		COALESCE((SELECT value FROM settings WHERE key = 'check_requested'), ''))`

// Checker re-reads originals and compares them with the hash taken on arrival.
type Checker struct {
	library *Library
	wake    chan struct{}
}

func NewChecker(library *Library) *Checker {
	return &Checker{library, make(chan struct{}, 1)}
}

func (c *Checker) Run() {
	for {
		if err := c.checkAll(); err != nil {
			log.Printf("file check: %v", err)
		}
		select {
		case <-c.wake:
		case <-time.After(checkInterval):
		}
	}
}

func (c *Checker) Request() error {
	if err := c.library.set("check_requested", time.Now().UTC().Format(time.DateTime)); err != nil {
		return err
	}
	select {
	case c.wake <- struct{}{}:
	default:
	}
	return nil
}

func (c *Checker) checkAll() error {
	for {
		if c.library.isReturning() { // what is missing now is still on its way
			return nil
		}
		asset, err := c.library.NextUnchecked()
		if errors.Is(err, ErrNotFound) {
			return nil
		}
		if err != nil {
			return err
		}

		started := time.Now()
		problem := c.library.findProblem(asset)
		if problem != "" && (c.library.repairFromCopy(asset) || c.library.repairFromCloud(asset)) {
			problem = ""
		}
		if err := c.library.RecordCheck(asset.ID, problem); err != nil {
			return err
		}
		if problem != "" {
			log.Printf("file check: %s: %s", asset.Path, problem)
		}
		time.Sleep(time.Since(started)) // leave the disk idle half the time
	}
}

func (l *Library) findProblem(asset Asset) string {
	file, err := inspect(l.OriginalPath(asset))
	switch {
	case errors.Is(err, os.ErrNotExist):
		current, err := l.find(asset.ID)
		if err == nil && current.Path != asset.Path {
			return l.findProblem(current) // its date was corrected a moment ago
		}
		return "missing"
	case err != nil:
		return "unreadable"
	case file.hash != asset.Hash:
		return "damaged"
	}
	return ""
}

func (s *Store) NextUnchecked() (Asset, error) {
	asset, err := scanAsset(s.db.QueryRow(`SELECT ` + columns + unchecked + ` LIMIT 1`))
	if errors.Is(err, sql.ErrNoRows) {
		return asset, ErrNotFound
	}
	return asset, err
}

func (a Account) CountUnchecked() (count int, err error) {
	err = a.db.QueryRow(`SELECT count(*)`+unchecked+` AND owner_id = ?`, a.User.ID).Scan(&count)
	return count, err
}

// RecordCheck selects from assets so that one deleted mid-check is ignored.
func (s *Store) RecordCheck(id, problem string) error {
	_, err := s.db.Exec(`INSERT INTO checks (asset_id, checked_at, problem)
		SELECT id, datetime('now'), ? FROM assets WHERE id = ?
		ON CONFLICT DO UPDATE SET checked_at = excluded.checked_at, problem = excluded.problem`, problem, id)
	return err
}

func (s *Store) Problem(id string) (problem string, err error) {
	err = s.db.QueryRow(`SELECT problem FROM checks WHERE asset_id = ?`, id).Scan(&problem)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return problem, err
}

func (a Account) Problems() ([]Problem, error) {
	rows, err := a.db.Query(`SELECT name, path, problem FROM checks
		JOIN assets ON id = asset_id WHERE problem != '' AND owner_id = ? ORDER BY path`, a.User.ID)
	if err != nil {
		return nil, err
	}
	return collect(rows, func(row scanner) (p Problem, err error) {
		err = row.Scan(&p.Name, &p.Path, &p.Problem)
		return p, err
	})
}
