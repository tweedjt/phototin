package main

import (
	"encoding/json"
	"errors"
	"net/http"
)

var ErrNameTaken = errors.New("there is already an album with that name")

// Album belongs to one user. Its members can see it and add their own photos.
type Album struct {
	ID      int64           `json:"id"`
	Name    string          `json:"name"`
	Owner   string          `json:"owner"`
	IsMine  bool            `json:"isMine"`
	Members json.RawMessage `json:"members"`
	Count   int             `json:"count"`
	Cover   *string         `json:"cover"`
}

func (a Account) Albums() ([]Album, error) {
	rows, err := a.db.Query(`SELECT albums.id, albums.name, users.name, albums.owner_id = ?,
			(SELECT json_group_array(user_id) FROM album_members WHERE album_id = albums.id),
			count(items.id),
			(SELECT i.id FROM items i JOIN album_assets m ON m.asset_id = i.id
			WHERE m.album_id = albums.id AND i.trashed = 0 AND i.is_hidden = 0 AND i.is_motion = 0 ORDER BY i.taken_at DESC, i.id LIMIT 1)
		FROM albums
		JOIN users ON users.id = albums.owner_id
		JOIN album_people ON album_people.album_id = albums.id AND album_people.user_id = ?
		LEFT JOIN album_assets ON album_assets.album_id = albums.id
		LEFT JOIN items ON items.id = asset_id AND trashed = 0 AND is_hidden = 0 AND is_motion = 0
		GROUP BY albums.id ORDER BY max(items.taken_at) DESC, albums.name`, a.User.ID, a.User.ID)
	if err != nil {
		return nil, err
	}
	return collect(rows, func(row scanner) (album Album, err error) {
		var members string
		err = row.Scan(&album.ID, &album.Name, &album.Owner, &album.IsMine, &members, &album.Count, &album.Cover)
		album.Members = json.RawMessage(members)
		return album, err
	})
}

// CreateAlbum returns the existing album when this user already has one by that name.
func (a Account) CreateAlbum(name string) (Album, error) {
	album := Album{Name: name, Owner: a.User.Name, IsMine: true, Members: json.RawMessage("[]")}
	_, err := a.db.Exec(`INSERT INTO albums (owner_id, name) VALUES (?, ?) ON CONFLICT DO NOTHING`, a.User.ID, name)
	if err != nil {
		return album, err
	}
	err = a.db.QueryRow(`SELECT id FROM albums WHERE owner_id = ? AND name = ?`, a.User.ID, name).Scan(&album.ID)
	return album, err
}

func (a Account) RenameAlbum(id int64, name string) error {
	var isTaken bool
	err := a.db.QueryRow(`SELECT EXISTS (SELECT 1 FROM albums WHERE owner_id = ? AND name = ? AND id != ?)`,
		a.User.ID, name, id).Scan(&isTaken)
	if err != nil {
		return err
	}
	if isTaken {
		return ErrNameTaken
	}
	return changedOne(a.db.Exec(`UPDATE albums SET name = ? WHERE id = ? AND owner_id = ?`, name, id, a.User.ID))
}

func (a Account) DeleteAlbum(id int64) error {
	return changedOne(a.db.Exec(`DELETE FROM albums WHERE id = ? AND owner_id = ?`, id, a.User.ID))
}

// AddToAlbum adds one of this user's own photos to an album they can see.
func (a Account) AddToAlbum(albumID int64, assetID string) error {
	return changedOne(a.db.Exec(`INSERT INTO album_assets (album_id, asset_id)
		SELECT album_id, assets.id FROM album_people, assets
		WHERE album_id = ? AND user_id = ? AND assets.id = ? AND owner_id = ?
		ON CONFLICT DO UPDATE SET asset_id = excluded.asset_id`, albumID, a.User.ID, assetID, a.User.ID))
}

func (a Account) AddToAlbumNamed(name, assetID string) error {
	album, err := a.CreateAlbum(name)
	if err != nil {
		return err
	}
	return a.AddToAlbum(album.ID, assetID)
}

// RemoveFromAlbum lets people take out their own photos, and an album's owner take out any.
func (a Account) RemoveFromAlbum(albumID int64, assetID string) error {
	_, err := a.db.Exec(`DELETE FROM album_assets WHERE album_id = ? AND asset_id = ? AND (
		asset_id IN (SELECT id FROM assets WHERE owner_id = ?) OR
		album_id IN (SELECT id FROM albums WHERE owner_id = ?))`, albumID, assetID, a.User.ID, a.User.ID)
	return err
}

// SetMembers replaces who an album is shared with. People who lose access take their photos with them.
func (a Account) SetMembers(albumID int64, userIDs []int64) error {
	list, err := json.Marshal(userIDs)
	if err != nil {
		return err
	}
	tx, err := a.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	var isMine bool
	err = tx.QueryRow(`SELECT EXISTS (SELECT 1 FROM albums WHERE id = ? AND owner_id = ?)`, albumID, a.User.ID).Scan(&isMine)
	if err != nil {
		return err
	}
	if !isMine {
		return ErrNotFound
	}
	if _, err := tx.Exec(`DELETE FROM album_members WHERE album_id = ?`, albumID); err != nil {
		return err
	}
	_, err = tx.Exec(`INSERT INTO album_members SELECT ?, id FROM users
		WHERE id != ? AND id IN (SELECT value FROM json_each(?))`, albumID, a.User.ID, string(list))
	if err != nil {
		return err
	}
	if _, err := tx.Exec(dropStrangersPhotos, albumID, albumID); err != nil {
		return err
	}
	return tx.Commit()
}

const dropStrangersPhotos = `DELETE FROM album_assets WHERE album_id = ? AND asset_id IN (
	SELECT id FROM assets WHERE owner_id NOT IN (SELECT user_id FROM album_people WHERE album_id = ?))`

func (a Account) LeaveAlbum(id int64) error {
	err := changedOne(a.db.Exec(`DELETE FROM album_members WHERE album_id = ? AND user_id = ?`, id, a.User.ID))
	if err != nil {
		return err
	}
	_, err = a.db.Exec(dropStrangersPhotos, id, id)
	return err
}

func (a API) albums(w http.ResponseWriter, r *http.Request) {
	albums, err := me(r).Albums()
	respond(w, http.StatusOK, albums, err)
}

func (a API) createAlbum(w http.ResponseWriter, r *http.Request) {
	name, ok := albumName(w, r)
	if !ok {
		return
	}
	album, err := me(r).CreateAlbum(name)
	respond(w, http.StatusCreated, album, err)
}

func (a API) renameAlbum(w http.ResponseWriter, r *http.Request) {
	name, ok := albumName(w, r)
	if !ok {
		return
	}
	finish(w, me(r).RenameAlbum(pathNumber(r), name))
}

func (a API) deleteAlbum(w http.ResponseWriter, r *http.Request) {
	finish(w, me(r).DeleteAlbum(pathNumber(r)))
}

func (a API) addToAlbum(w http.ResponseWriter, r *http.Request) {
	finish(w, me(r).AddToAlbum(pathNumber(r), r.PathValue("asset")))
}

func (a API) removeFromAlbum(w http.ResponseWriter, r *http.Request) {
	finish(w, me(r).RemoveFromAlbum(pathNumber(r), r.PathValue("asset")))
}

func (a API) setMembers(w http.ResponseWriter, r *http.Request) {
	var body struct{ IDs []int64 }
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, "invalid JSON", http.StatusBadRequest)
		return
	}
	finish(w, me(r).SetMembers(pathNumber(r), body.IDs))
}

func (a API) leaveAlbum(w http.ResponseWriter, r *http.Request) {
	finish(w, me(r).LeaveAlbum(pathNumber(r)))
}
