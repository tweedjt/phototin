package main

import (
	"database/sql"
	"errors"
	"net/http"
	"strconv"
	"strings"
)

const gigabyte = 1_000_000_000

var (
	ErrOverLimit = errors.New("this does not fit in your storage limit. Empty your trash, or ask an admin for more")
	ErrBadLimit  = errors.New("a storage limit is a number of GB above 0, or empty for none")
)

// Person is what an admin sees about someone: how much they store, never what.
type Person struct {
	User
	Used  int64  `json:"used"`
	Limit *int64 `json:"limit"`
}

const usage = `(SELECT COALESCE(sum(size), 0) FROM assets WHERE owner_id = users.id)`

func (l *Library) People() ([]Person, error) {
	rows, err := l.db.Query(`SELECT id, name, is_admin, folder, storage_limit, ` + usage + ` FROM users ORDER BY id`)
	if err != nil {
		return nil, err
	}
	return collect(rows, func(row scanner) (p Person, err error) {
		err = row.Scan(&p.ID, &p.Name, &p.IsAdmin, &p.Folder, &p.Limit, &p.Used)
		return p, err
	})
}

// SetLimit changes what can be added from now on. It never removes anything.
func (l *Library) SetLimit(userID int64, limit *int64) error {
	return changedOne(l.db.Exec(`UPDATE users SET storage_limit = ? WHERE id = ? AND NOT is_admin`, limit, userID))
}

// DefaultLimit is what new accounts start with, or nil for no limit.
func (l *Library) DefaultLimit() (*int64, error) {
	var limit int64
	err := l.db.QueryRow(`SELECT value FROM settings WHERE key = 'default_limit'`).Scan(&limit)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return &limit, err
}

func (l *Library) SetDefaultLimit(limit *int64) error {
	if limit == nil {
		_, err := l.db.Exec(`DELETE FROM settings WHERE key = 'default_limit'`)
		return err
	}
	return l.set("default_limit", strconv.FormatInt(*limit, 10))
}

func (a Account) storageLimit() (limit *int64, err error) {
	err = a.db.QueryRow(`SELECT storage_limit FROM users WHERE id = ?`, a.User.ID).Scan(&limit)
	return limit, err
}

// hasRoomFor counts everything on disk, including the trash.
func (a Account) hasRoomFor(size int64) (hasRoom bool, err error) {
	err = a.db.QueryRow(`SELECT storage_limit IS NULL OR `+usage+` + ? <= storage_limit
		FROM users WHERE id = ?`, size, a.User.ID).Scan(&hasRoom)
	if err != nil || !hasRoom {
		return false, err
	}
	return a.planHasRoomFor(size)
}

// parseLimit reads a number of GB. Empty means no limit.
func parseLimit(text string) (*int64, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil, nil
	}
	gigabytes, err := strconv.ParseFloat(text, 64)
	isSensible := gigabytes > 0 && gigabytes <= 1_000_000
	if err != nil || !isSensible {
		return nil, ErrBadLimit
	}
	limit := int64(gigabytes * gigabyte)
	return &limit, nil
}

func (a API) people(w http.ResponseWriter, r *http.Request) {
	if !me(r).IsAdmin {
		users, err := a.library.Users()
		respond(w, http.StatusOK, users, err)
		return
	}
	people, err := a.library.People()
	respond(w, http.StatusOK, people, err)
}

func (a API) addPerson(w http.ResponseWriter, r *http.Request) {
	limit, err := a.limitForNewPerson(r)
	if err != nil {
		fail(w, err)
		return
	}
	user, err := a.library.AddUser(r.PostFormValue("name"), r.PostFormValue("password"))
	if err == nil {
		err = a.library.SetLimit(user.ID, limit)
	}
	respond(w, http.StatusCreated, user, err)
}

// limitForNewPerson uses the default unless the form says otherwise.
func (a API) limitForNewPerson(r *http.Request) (*int64, error) {
	text := r.PostFormValue("limit")
	if _, isGiven := r.PostForm["limit"]; !isGiven {
		return a.library.DefaultLimit()
	}
	return parseLimit(text)
}

func (a API) defaultLimit(w http.ResponseWriter, _ *http.Request) {
	limit, err := a.library.DefaultLimit()
	respond(w, http.StatusOK, map[string]*int64{"limit": limit}, err)
}

func (a API) setDefaultLimit(w http.ResponseWriter, r *http.Request) {
	limit, err := parseLimit(r.PostFormValue("limit"))
	if err != nil {
		fail(w, err)
		return
	}
	finish(w, a.library.SetDefaultLimit(limit))
}

func (a API) setLimit(w http.ResponseWriter, r *http.Request) {
	limit, err := parseLimit(r.PostFormValue("limit"))
	if err != nil {
		fail(w, err)
		return
	}
	finish(w, a.library.SetLimit(pathNumber(r), limit))
}
