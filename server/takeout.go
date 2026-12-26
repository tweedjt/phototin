package main

import (
	"archive/zip"
	"encoding/csv"
	"encoding/json"
	"errors"
	"io"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Google and Apple keep dates, places and albums next to the photos instead of inside
// them, and split large libraries over several zips. So notes and photos are remembered
// under the same keys, and matched whenever both have arrived.

const appleKey = "icloud/"

var (
	copyNumber   = regexp.MustCompile(`\((\d+)\)$`)
	editedSuffix = regexp.MustCompile(`(?i)-(edited|bearbeitet|modifié|editado|editada|modificato|bewerkt)$`)
	yearFolder   = regexp.MustCompile(`(?i)^(photos from|fotos von|photos de|fotos de|foto dal|foto's uit) \d{4}$`)
)

type Note struct {
	Key        string
	TakenAt    string
	Latitude   *float64
	Longitude  *float64
	IsFavorite bool
}

type googleNote struct {
	Title          string
	PhotoTakenTime struct{ Timestamp string }
	GeoData        struct{ Latitude, Longitude float64 }
	Favorited      bool
}

func isNote(name string) bool {
	extension := strings.ToLower(path.Ext(name))
	return extension == ".json" || extension == ".csv"
}

// googleFolder drops the part of the path that differs between zips.
func googleFolder(name string) string {
	folder := path.Dir(name)
	if first, rest, found := strings.Cut(folder, "/"); found && strings.EqualFold(first, "takeout") {
		return rest
	}
	return folder
}

// photoNameFor turns "IMG_1.jpg.supplemental-metadata(2).json" into "IMG_1(2).jpg".
// Google cuts long names short, often in the middle of "supplemental-metadata".
func photoNameFor(note string) string {
	name := strings.TrimSuffix(note, path.Ext(note))
	number := copyNumber.FindString(name)
	name = strings.TrimSuffix(name, number)
	last := strings.TrimPrefix(path.Ext(name), ".")
	if last != "" && strings.HasPrefix("supplemental-metadata", last) {
		name = strings.TrimSuffix(name, "."+last)
	}
	extension := path.Ext(name)
	return strings.TrimSuffix(name, extension) + number + extension
}

// noteKeys lists where a photo's note may be, best match first.
func noteKeys(name string) []string {
	folder, base := googleFolder(name), path.Base(name)
	extension := path.Ext(base)
	stem := strings.TrimSuffix(base, extension)
	unedited := editedSuffix.ReplaceAllString(stem, "")

	names := []string{base, unedited + extension}
	for _, still := range []string{".HEIC", ".heic", ".JPG", ".jpg", ".jpeg"} {
		names = append(names, stem+still) // the video of a Live Photo shares the note of its still
	}
	if len(base) > 46 {
		names = append(names, base[:46])
	}
	keys := []string{}
	for _, name := range names {
		keys = append(keys, folder+"/"+name)
	}
	return append(keys, appleKey+base)
}

// readNotes finds notes in one file of a zip, and albums as pairs of key and name.
// A key ending in a slash stands for the whole folder.
func readNotes(file *zip.File) (notes []Note, albums [][2]string, err error) {
	content, err := file.Open()
	if err != nil {
		return nil, nil, err
	}
	defer content.Close()
	limited := io.LimitReader(content, 64<<20)

	if strings.EqualFold(path.Ext(file.Name), ".csv") {
		notes, albums = readAppleList(file.Name, limited)
		return notes, albums, nil
	}
	var note googleNote
	if json.NewDecoder(limited).Decode(&note) != nil {
		return nil, nil, nil // some other JSON
	}
	folder := googleFolder(file.Name)
	seconds, err := strconv.ParseInt(note.PhotoTakenTime.Timestamp, 10, 64)
	if err != nil {
		if note.Title != "" && !yearFolder.MatchString(note.Title) {
			albums = append(albums, [2]string{folder + "/", note.Title})
		}
		return nil, albums, nil
	}
	found := Note{
		Key:        folder + "/" + photoNameFor(path.Base(file.Name)),
		TakenAt:    time.Unix(seconds, 0).Format(timeLayout),
		IsFavorite: note.Favorited,
	}
	if note.GeoData.Latitude != 0 || note.GeoData.Longitude != 0 {
		found.Latitude, found.Longitude = &note.GeoData.Latitude, &note.GeoData.Longitude
	}
	return []Note{found}, nil, nil
}

// readAppleList reads "Photo Details.csv", or a list of names for each album.
func readAppleList(name string, content io.Reader) (notes []Note, albums [][2]string) {
	reader := csv.NewReader(content)
	reader.FieldsPerRecord = -1
	reader.LazyQuotes = true
	rows, err := reader.ReadAll()
	if err != nil || len(rows) == 0 {
		return nil, nil
	}
	isAlbum := strings.EqualFold(path.Base(path.Dir(name)), "albums")
	columns := map[string]int{}
	for i, title := range rows[0] {
		columns[strings.TrimPrefix(title, "\ufeff")] = i
	}
	nameColumn, isDetails := columns["imgName"]
	field := func(row []string, title string) string {
		i, exists := columns[title]
		if !exists || i >= len(row) {
			return ""
		}
		return row[i]
	}

	for _, row := range rows[1:] {
		if isAlbum && !isDetails {
			albums = append(albums, [2]string{appleKey + row[0], strings.TrimSuffix(path.Base(name), path.Ext(name))})
			continue
		}
		if !isDetails || nameColumn >= len(row) {
			continue
		}
		note := Note{Key: appleKey + row[nameColumn], IsFavorite: strings.EqualFold(field(row, "favorite"), "yes")}
		if taken, err := time.Parse("Monday January 2,2006 3:04 PM MST", field(row, "originalCreationDate")); err == nil {
			note.TakenAt = taken.Local().Format(timeLayout)
		}
		notes = append(notes, note)
	}
	return notes, albums
}

func (a Account) saveNotes(notes []Note, albums [][2]string) error {
	if len(notes)+len(albums) == 0 {
		return nil
	}
	tx, err := a.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, note := range notes {
		_, err := tx.Exec(`INSERT OR REPLACE INTO import_notes (user_id, key, taken_at, latitude, longitude, favorite)
			VALUES (?, ?, ?, ?, ?, ?)`, a.User.ID, note.Key, note.TakenAt, note.Latitude, note.Longitude, note.IsFavorite)
		if err != nil {
			return err
		}
	}
	for _, album := range albums {
		_, err := tx.Exec(`INSERT OR IGNORE INTO import_albums (user_id, key, album) VALUES (?, ?, ?)`, a.User.ID, album[0], album[1])
		if err != nil {
			return err
		}
	}
	return tx.Commit()
}

// rememberKeys notes under which names a photo arrived. Folders are included, for their albums.
// The same photo often comes twice, in a year and in an album, and either may have the note.
func (a Account) rememberKeys(asset Asset, name string, isNew bool) error {
	needsDate, isDone := isNew && !asset.hasOwnDate, false
	if !isNew {
		err := a.db.QueryRow(`SELECT COALESCE(max(is_new), 0), COALESCE(max(needs_date), 0), COALESCE(max(is_done), 0)
			FROM import_files WHERE user_id = ? AND asset_id = ?`, a.User.ID, asset.ID).Scan(&isNew, &needsDate, &isDone)
		if err != nil {
			return err
		}
	}
	keys := append(noteKeys(name), googleFolder(name)+"/")
	for rank, key := range keys {
		_, err := a.db.Exec(`INSERT OR REPLACE INTO import_files (user_id, key, asset_id, rank, needs_date, is_new, is_done)
			VALUES (?, ?, ?, ?, ?, ?, ?)`, a.User.ID, key, asset.ID, rank, needsDate, isNew, isDone)
		if err != nil {
			return err
		}
	}
	return nil
}

type match struct {
	assetID   string
	needsDate bool
	note      Note
}

// applyNotes brings photos and notes together, whichever zip they came in.
func (a Account) applyNotes() error {
	rows, err := a.db.Query(`SELECT asset_id, needs_date, taken_at, latitude, longitude, favorite
		FROM import_files JOIN import_notes USING (user_id, key)
		WHERE user_id = ? AND is_new AND NOT is_done ORDER BY asset_id, rank`, a.User.ID)
	if err != nil {
		return err
	}
	matches, err := collect(rows, func(row scanner) (m match, err error) {
		err = row.Scan(&m.assetID, &m.needsDate, &m.note.TakenAt, &m.note.Latitude, &m.note.Longitude, &m.note.IsFavorite)
		return m, err
	})
	if err != nil {
		return err
	}
	previous := ""
	for _, found := range matches {
		if found.assetID == previous {
			continue // a better match was used
		}
		previous = found.assetID
		if err := a.applyNote(found); err != nil {
			return err
		}
	}
	return a.applyAlbums()
}

func (a Account) applyNote(found match) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	asset, err := a.Get(found.assetID)
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	improved := asset
	if found.needsDate && found.note.TakenAt != "" && !asset.Edited {
		improved.TakenAt = found.note.TakenAt
	}
	if asset.Latitude == nil && !asset.Edited {
		improved.Latitude, improved.Longitude = found.note.Latitude, found.note.Longitude
		improved.Place = placeName(improved.Latitude, improved.Longitude)
	}
	if err := a.refile(asset, improved); err != nil {
		return err
	}
	_, err = a.db.Exec(`UPDATE assets SET favorite = favorite OR ? WHERE id = ?`, found.note.IsFavorite, asset.ID)
	if err != nil {
		return err
	}
	_, err = a.db.Exec(`UPDATE import_files SET is_done = 1 WHERE user_id = ? AND asset_id = ?`, a.User.ID, asset.ID)
	return err
}

func (a Account) applyAlbums() error {
	rows, err := a.db.Query(`SELECT DISTINCT album, asset_id FROM import_files JOIN import_albums USING (user_id, key)
		WHERE user_id = ? ORDER BY album`, a.User.ID)
	if err != nil {
		return err
	}
	pairs, err := collect(rows, func(row scanner) (pair [2]string, err error) {
		err = row.Scan(&pair[0], &pair[1])
		return pair, err
	})
	if err != nil {
		return err
	}
	for _, pair := range pairs {
		if err := a.AddToAlbumNamed(pair[0], pair[1]); err != nil && !errors.Is(err, ErrNotFound) {
			return err
		}
	}
	_, err = a.db.Exec(`DELETE FROM import_albums WHERE user_id = ? AND created_at < datetime('now', '-90 days')`, a.User.ID)
	return err
}
