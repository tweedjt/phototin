package main

import (
	"net/http"
	"strings"
)

// Device is anything signed in to an account: a browser, the iPhone app or a Shortcut.
type Device struct {
	ID         int64  `json:"id"`
	Name       string `json:"name"`
	Kind       string `json:"kind"`
	SignedInAt string `json:"signedInAt"`
	UsedAt     string `json:"usedAt"`
	IsThis     bool   `json:"isThis"`
}

// An app has a key for uploading and a session for browsing, which count as one device.
const devices = ` FROM sessions device WHERE user_id = ? AND key_id IS NULL`

const isThisDevice = `id IN (SELECT COALESCE(key_id, id) FROM sessions WHERE hash = ?)`

// Devices lists the one asking first, then the most recently used.
func (a Account) Devices(secret string) ([]Device, error) {
	rows, err := a.db.Query(`SELECT id, label,
			CASE WHEN NOT is_key THEN 'browser'
				WHEN EXISTS (SELECT 1 FROM sessions WHERE key_id = device.id) THEN 'app' ELSE 'shortcut' END,
			strftime('%Y-%m-%dT%H:%M:%SZ', created_at),
			strftime('%Y-%m-%dT%H:%M:%SZ', (SELECT max(COALESCE(used_at, created_at)) FROM sessions
				WHERE id = device.id OR key_id = device.id)) AS used,
			`+isThisDevice+` AS is_this`+devices+` ORDER BY is_this DESC, used DESC`, hashSecret(secret), a.User.ID)
	if err != nil {
		return nil, err
	}
	return collect(rows, func(row scanner) (d Device, err error) {
		err = row.Scan(&d.ID, &d.Name, &d.Kind, &d.SignedInAt, &d.UsedAt, &d.IsThis)
		return d, err
	})
}

func (a Account) SignOutDevice(id int64) error {
	return changedOne(a.db.Exec(`DELETE FROM sessions WHERE id = ? AND user_id = ?`, id, a.User.ID))
}

func (a Account) SignOutOthers(secret string) error {
	_, err := a.db.Exec(`DELETE FROM sessions WHERE id IN (SELECT id`+devices+`) AND NOT `+isThisDevice,
		a.User.ID, hashSecret(secret))
	return err
}

// deviceName turns what a browser says about itself into something like "Safari on iPhone".
func deviceName(userAgent string) string {
	browser := firstMatch(userAgent, "Browser", [][2]string{
		{"Edg", "Edge"}, {"OPR/", "Opera"}, {"Firefox/", "Firefox"}, {"FxiOS", "Firefox"},
		{"CriOS", "Chrome"}, {"Chrome/", "Chrome"}, {"Safari/", "Safari"},
	})
	system := firstMatch(userAgent, "", [][2]string{
		{"iPhone", "iPhone"}, {"iPad", "iPad"}, {"Android", "Android"},
		{"Macintosh", "Mac"}, {"Windows", "Windows"}, {"CrOS", "Chromebook"}, {"Linux", "Linux"},
	})
	if system == "" {
		return browser
	}
	return browser + " on " + system
}

func firstMatch(text, otherwise string, names [][2]string) string {
	for _, name := range names {
		if strings.Contains(text, name[0]) {
			return name[1]
		}
	}
	return otherwise
}

func (a API) devices(w http.ResponseWriter, r *http.Request) {
	devices, err := me(r).Devices(secretFrom(r))
	respond(w, http.StatusOK, devices, err)
}

func (a API) signOutDevice(w http.ResponseWriter, r *http.Request) {
	finish(w, me(r).SignOutDevice(pathNumber(r)))
}

func (a API) signOutOthers(w http.ResponseWriter, r *http.Request) {
	finish(w, me(r).SignOutOthers(secretFrom(r)))
}
