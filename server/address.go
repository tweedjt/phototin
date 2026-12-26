package main

import (
	"database/sql"
	"errors"
	"net/http"
	"net/url"
	"os"
	"strings"
)

// PublicAddress is where PhotoTin can be reached away from home, if anywhere.
// Links and phones use it. An admin sets it, or PHOTOTIN_URL does.
func (l *Library) PublicAddress() (string, error) {
	var address string
	err := l.db.QueryRow(`SELECT value FROM settings WHERE key = 'address'`).Scan(&address)
	if errors.Is(err, sql.ErrNoRows) {
		return os.Getenv("PHOTOTIN_URL"), nil
	}
	return address, err
}

func (l *Library) SetPublicAddress(text string) error {
	if strings.TrimSpace(text) == "" {
		_, err := l.db.Exec(`DELETE FROM settings WHERE key = 'address'`)
		return err
	}
	address, err := cleanAddress(text)
	if err != nil {
		return err
	}
	return l.set("address", address)
}

// cleanAddress keeps the part that names the server. Without http:// in front it assumes https.
func cleanAddress(text string) (string, error) {
	text = strings.TrimSpace(text)
	if !strings.Contains(text, "://") {
		text = "https://" + text
	}
	parsed, err := url.Parse(text)
	if err != nil || parsed.Hostname() == "" || parsed.Scheme != "http" && parsed.Scheme != "https" {
		return "", ErrBadAddress
	}
	return parsed.Scheme + "://" + parsed.Host, nil
}

func (a API) address(w http.ResponseWriter, _ *http.Request) {
	address, err := a.library.PublicAddress()
	respond(w, http.StatusOK, map[string]string{"address": address}, err)
}

func (a API) setAddress(w http.ResponseWriter, r *http.Request) {
	address := r.PostFormValue("address")
	if _, isGiven := r.PostForm["address"]; !isGiven {
		fail(w, ErrBadAddress)
		return
	}
	finish(w, a.library.SetPublicAddress(address))
}
