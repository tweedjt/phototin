package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"time"
)

var ErrInvalidEdit = errors.New("that date or location is not valid")

// Edit corrects dates and places. Originals are never rewritten: corrections
// live in the database, next to the values they replace.
type Edit struct {
	IDs           []string
	TakenAt       string // for the earliest asset
	KeepSpacing   bool   // moves the others by the same amount, instead of to the same time
	Latitude      *float64
	Longitude     *float64
	ClearLocation bool
	Revert        bool
}

func (e Edit) valid() bool {
	taken, err := time.Parse(timeLayout, e.TakenAt)
	hasValidDate := e.TakenAt == "" || err == nil && taken.Year() >= 1800 && taken.Year() <= 2200
	hasBothOrNeither := (e.Latitude == nil) == (e.Longitude == nil)
	return hasValidDate && hasBothOrNeither && within(e.Latitude, 90) && within(e.Longitude, 180)
}

func within(value *float64, limit float64) bool {
	return value == nil || *value >= -limit && *value <= limit
}

func (a Account) Edit(e Edit) error {
	if !e.valid() {
		return ErrInvalidEdit
	}
	a.mu.Lock()
	defer a.mu.Unlock()

	assets, err := a.withMotion(e.IDs)
	if err != nil || len(assets) == 0 {
		return err
	}
	if slices.ContainsFunc(assets, func(asset Asset) bool { return asset.OwnerID != a.User.ID }) {
		return ErrNotFound
	}
	earliest := assets[0].TakenAt
	for _, asset := range assets {
		if slices.Contains(e.IDs, asset.ID) { // not the video of a Live Photo
			earliest = min(earliest, asset.TakenAt)
		}
	}
	for _, asset := range assets {
		if err := a.editAsset(asset, e, earliest); err != nil {
			return err
		}
	}
	return nil
}

func (l *Library) editAsset(asset Asset, e Edit, earliest string) error {
	edited := asset
	if e.Revert {
		original, err := l.originalValues(asset)
		if err != nil {
			return err
		}
		edited = original
	}
	if e.TakenAt != "" {
		edited.TakenAt = e.dateFor(asset, earliest)
	}
	if e.Latitude != nil || e.ClearLocation {
		edited.Latitude, edited.Longitude = e.Latitude, e.Longitude
	}
	edited.Edited = !e.Revert
	edited.Place = placeName(edited.Latitude, edited.Longitude)

	taken, err := time.Parse(timeLayout, edited.TakenAt)
	if err != nil {
		return err
	}
	edited.Path = pathFor(asset, taken)
	return l.moveAndSave(asset, edited)
}

func pathFor(asset Asset, taken time.Time) string {
	return datedPath(filepath.Dir(filepath.Dir(asset.Path)), taken, asset.Hash, filepath.Ext(asset.Path))
}

// refile saves a better date or place found outside the file, which does not count as an edit.
func (l *Library) refile(before, after Asset) error {
	taken, err := time.Parse(timeLayout, after.TakenAt)
	if err != nil {
		return err
	}
	after.Path = pathFor(before, taken)
	return l.moveAndSave(before, after)
}

func (e Edit) dateFor(asset Asset, earliest string) string {
	if !e.KeepSpacing {
		return e.TakenAt
	}
	target, _ := time.Parse(timeLayout, e.TakenAt)
	first, _ := time.Parse(timeLayout, earliest)
	taken, _ := time.Parse(timeLayout, asset.TakenAt)
	return target.Add(taken.Sub(first)).Format(timeLayout)
}

func (l *Library) moveAndSave(before, after Asset) error {
	if before.Path == after.Path {
		return l.SaveEdit(after)
	}
	err := moveInto(l.OriginalPath(before), l.OriginalPath(after))
	if l.isPhone && errors.Is(err, os.ErrNotExist) { // it is only in the cloud, under a name that stays
		return l.SaveEdit(after)
	}
	if err != nil {
		return err
	}
	if err := l.SaveEdit(after); err != nil {
		return errors.Join(err, moveInto(l.OriginalPath(after), l.OriginalPath(before)))
	}
	return nil
}

func (s *Store) originalValues(a Asset) (Asset, error) {
	if !a.Edited {
		return a, nil
	}
	err := s.db.QueryRow(`SELECT original_taken_at, original_latitude, original_longitude
		FROM assets WHERE id = ?`, a.ID).Scan(&a.TakenAt, &a.Latitude, &a.Longitude)
	return a, err
}

// SaveEdit sets the original values aside the first time an asset is edited.
func (s *Store) SaveEdit(a Asset) error {
	_, err := s.db.Exec(`UPDATE assets SET
		original_taken_at = CASE WHEN edited THEN original_taken_at ELSE taken_at END,
		original_latitude = CASE WHEN edited THEN original_latitude ELSE latitude END,
		original_longitude = CASE WHEN edited THEN original_longitude ELSE longitude END,
		taken_at = ?, latitude = ?, longitude = ?, place = ?, path = ?, edited = ?
		WHERE id = ?`, a.TakenAt, a.Latitude, a.Longitude, a.Place, a.Path, a.Edited, a.ID)
	return err
}

func (a API) edit(w http.ResponseWriter, r *http.Request) {
	var edit Edit
	if err := json.NewDecoder(r.Body).Decode(&edit); err != nil {
		http.Error(w, "invalid JSON", http.StatusBadRequest)
		return
	}
	finish(w, me(r).Edit(edit))
}

func (a API) places(w http.ResponseWriter, r *http.Request) {
	respond(w, http.StatusOK, findPlaces(r.FormValue("search")), nil)
}
