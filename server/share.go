package main

import (
	"crypto/rand"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const maxShareDays = 365

type Share struct {
	Token     string `json:"token"`
	Name      string `json:"name"`
	ExpiresAt string `json:"expiresAt"`
	Count     int    `json:"count"`
}

// SharedAsset is all a visitor learns: no names, places or cameras.
type SharedAsset struct {
	ID       string  `json:"id"`
	Video    bool    `json:"video"`
	Duration float64 `json:"duration"`
}

const activeShares = `SELECT token, name, expires_at, (SELECT count(*) FROM share_assets
		JOIN assets ON id = asset_id WHERE share_assets.token = shares.token AND trashed = 0 AND is_hidden = 0)
	FROM shares WHERE datetime(expires_at) > datetime('now')`

func scanShare(row scanner) (share Share, err error) {
	err = row.Scan(&share.Token, &share.Name, &share.ExpiresAt, &share.Count)
	return share, err
}

func (a Account) Shares() ([]Share, error) {
	rows, err := a.db.Query(activeShares+` AND owner_id = ? ORDER BY expires_at`, a.User.ID)
	if err != nil {
		return nil, err
	}
	return collect(rows, scanShare)
}

func (a Account) CreateShare(name string, ids []string, days int) (Share, error) {
	share := Share{
		Token:     rand.Text(),
		Name:      name,
		ExpiresAt: time.Now().UTC().AddDate(0, 0, days).Format(time.RFC3339),
		Count:     len(ids),
	}
	list, err := json.Marshal(ids)
	if err != nil {
		return share, err
	}

	tx, err := a.db.Begin()
	if err != nil {
		return share, err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`DELETE FROM shares WHERE datetime(expires_at) <= datetime('now')`); err != nil {
		return share, err
	}
	if _, err := tx.Exec(`INSERT INTO shares (token, name, expires_at, owner_id) VALUES (?, ?, ?, ?)`,
		share.Token, share.Name, share.ExpiresAt, a.User.ID); err != nil {
		return share, err
	}
	_, err = tx.Exec(`INSERT INTO share_assets SELECT ?, id FROM assets
		WHERE owner_id = ? AND id IN (SELECT value FROM json_each(?))`, share.Token, a.User.ID, string(list))
	if err != nil {
		return share, err
	}
	return share, tx.Commit()
}

func (a Account) DeleteShare(token string) error {
	_, err := a.db.Exec(`DELETE FROM shares WHERE token = ? AND owner_id = ?`, token, a.User.ID)
	return err
}

// Shared returns an active share, or ErrNotFound once it has expired.
func (s *Store) Shared(token string) (Share, []SharedAsset, error) {
	rows, err := s.db.Query(activeShares+` AND token = ?`, token)
	if err != nil {
		return Share{}, nil, err
	}
	shares, err := collect(rows, scanShare)
	if err != nil {
		return Share{}, nil, err
	}
	if len(shares) == 0 {
		return Share{}, nil, ErrNotFound
	}

	rows, err = s.db.Query(`SELECT id, mime LIKE 'video/%', duration FROM assets
		JOIN share_assets ON asset_id = id WHERE token = ? AND trashed = 0 AND is_hidden = 0 ORDER BY taken_at, id`, token)
	if err != nil {
		return Share{}, nil, err
	}
	assets, err := collect(rows, func(row scanner) (a SharedAsset, err error) {
		err = row.Scan(&a.ID, &a.Video, &a.Duration)
		return a, err
	})
	return shares[0], assets, err
}

func (l *Library) sharedVideoPath(a Asset) string {
	return filepath.Join(l.data, "cache/shared", a.ID+".mov")
}

// SharedVideo returns a copy without location, camera or other metadata.
// The picture and sound are copied as they are.
func (l *Library) SharedVideo(a Asset) (string, error) {
	shared := l.sharedVideoPath(a)
	if _, err := os.Stat(shared); err == nil {
		return shared, nil
	}
	l.media <- struct{}{}
	defer func() { <-l.media }()

	work, err := os.MkdirTemp(filepath.Join(l.data, "tmp"), "shared-*")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(work)

	clean := filepath.Join(work, "clean.mov")
	err = run("ffmpeg", "-v", "error", "-i", l.OriginalPath(a), "-map", "0:v:0", "-map", "0:a:0?",
		"-map_metadata", "-1", "-map_chapters", "-1", "-c", "copy", "-movflags", "+faststart", clean)
	if err != nil {
		return "", err
	}
	return shared, os.Rename(clean, shared)
}

func (a API) shares(w http.ResponseWriter, r *http.Request) {
	shares, err := me(r).Shares()
	respond(w, http.StatusOK, shares, err)
}

func (a API) createShare(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name string
		IDs  []string
		Days int
	}
	err := json.NewDecoder(r.Body).Decode(&body)
	if err != nil || len(body.IDs) == 0 || body.Days < 1 || body.Days > maxShareDays {
		http.Error(w, "a link needs photos and between 1 and 365 days", http.StatusBadRequest)
		return
	}
	share, err := me(r).CreateShare(strings.TrimSpace(body.Name), body.IDs, body.Days)
	respond(w, http.StatusCreated, share, err)
}

func (a API) deleteShare(w http.ResponseWriter, r *http.Request) {
	finish(w, me(r).DeleteShare(r.PathValue("token")))
}

func (a API) shared(w http.ResponseWriter, r *http.Request) {
	share, assets, err := a.library.Shared(r.PathValue("token"))
	respond(w, http.StatusOK, map[string]any{"name": share.Name, "expiresAt": share.ExpiresAt, "assets": assets}, err)
}

// sharedFile serves metadata-free copies: a JPEG for photos, a clean video for videos.
func (a API) sharedFile(w http.ResponseWriter, r *http.Request) {
	path, err := a.sharedPath(r.PathValue("token"), r.PathValue("id"), r.PathValue("size"))
	if err != nil {
		fail(w, err)
		return
	}
	w.Header().Set("X-Robots-Tag", "noindex")
	http.ServeFile(w, r, path)
}

func (a API) sharedPath(token, id, size string) (string, error) {
	isShared, err := a.library.isShared(token, id)
	if err != nil {
		return "", err
	}
	if !isShared {
		return "", ErrNotFound
	}
	asset, err := a.library.find(id)
	if err != nil {
		return "", err
	}
	if size == "video" && strings.HasPrefix(asset.Mime, "video/") {
		return a.library.SharedVideo(asset)
	}
	if previewSizes[size] == 0 {
		return "", ErrNotFound
	}
	return a.library.Preview(asset, size)
}

func (s *Store) isShared(token, id string) (shared bool, err error) {
	err = s.db.QueryRow(`SELECT EXISTS (SELECT 1 FROM shares JOIN share_assets USING (token)
		JOIN assets ON id = asset_id WHERE token = ? AND asset_id = ? AND trashed = 0 AND is_hidden = 0
		AND datetime(expires_at) > datetime('now'))`, token, id).Scan(&shared)
	return shared, err
}
