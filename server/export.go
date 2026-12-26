package main

import (
	"archive/zip"
	"encoding/csv"
	"io"
	"log"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const listName = "photos.csv"

// ExportFile is one original, named by year and date like in the photo folder.
type ExportFile struct {
	ID   string `json:"id"`
	Path string `json:"path"`
	Size int64  `json:"size"`
	Hash string `json:"hash"`
}

type ExportYear struct {
	Year  string `json:"year"`
	Count int    `json:"count"`
	Bytes int64  `json:"bytes"`
}

// everything lists this user's originals, with the videos of Live Photos and without the trash.
func (a Account) everything(year string) ([]Asset, error) {
	rows, err := a.db.Query(`SELECT `+columns+` FROM items
		WHERE owner_id = ? AND trashed = 0 AND (? = '' OR substr(taken_at, 1, 4) = ?)
		ORDER BY taken_at DESC, id`, a.User.ID, year, year)
	if err != nil {
		return nil, err
	}
	return collect(rows, scanAsset)
}

func (a Account) ExportYears() ([]ExportYear, error) {
	rows, err := a.db.Query(`SELECT substr(taken_at, 1, 4) AS year, count(*), sum(size)
		FROM items WHERE owner_id = ? AND trashed = 0 GROUP BY year ORDER BY year DESC`, a.User.ID)
	if err != nil {
		return nil, err
	}
	return collect(rows, func(row scanner) (y ExportYear, err error) {
		err = row.Scan(&y.Year, &y.Count, &y.Bytes)
		return y, err
	})
}

// exportPath leaves out the folder of accounts other than the first.
func exportPath(asset Asset) string {
	return filepath.Join(filepath.Base(filepath.Dir(asset.Path)), filepath.Base(asset.Path))
}

// writeList records what the files themselves may not know: corrected dates, places, favorites and albums.
func (a Account) writeList(w io.Writer, assets []Asset) error {
	albums, err := a.albumNames()
	if err != nil {
		return err
	}
	list := csv.NewWriter(w)
	list.Write([]string{"file", "original name", "taken", "place", "latitude", "longitude", "favorite", "albums", "hidden"})
	for _, asset := range assets {
		list.Write([]string{
			filepath.ToSlash(exportPath(asset)), asset.Name, asset.TakenAt, asset.Place,
			degrees(asset.Latitude), degrees(asset.Longitude), yesNo(asset.Favorite), strings.Join(albums[asset.ID], "; "), yesNo(asset.Hidden),
		})
	}
	list.Flush()
	return list.Error()
}

func (a Account) albumNames() (map[string][]string, error) {
	rows, err := a.db.Query(`SELECT asset_id, albums.name FROM album_assets JOIN albums ON albums.id = album_id
		JOIN assets ON assets.id = asset_id WHERE assets.owner_id = ? ORDER BY albums.name`, a.User.ID)
	if err != nil {
		return nil, err
	}
	pairs, err := collect(rows, func(row scanner) (pair [2]string, err error) {
		err = row.Scan(&pair[0], &pair[1])
		return pair, err
	})
	names := map[string][]string{}
	for _, pair := range pairs {
		names[pair[0]] = append(names[pair[0]], pair[1])
	}
	return names, err
}

func degrees(value *float64) string {
	if value == nil {
		return ""
	}
	return strconv.FormatFloat(*value, 'f', 6, 64)
}

func yesNo(value bool) string {
	if value {
		return "yes"
	}
	return "no"
}

func (a API) exportYears(w http.ResponseWriter, r *http.Request) {
	years, err := me(r).ExportYears()
	respond(w, http.StatusOK, years, err)
}

func (a API) exportFiles(w http.ResponseWriter, r *http.Request) {
	assets, err := me(r).everything("")
	files := make([]ExportFile, len(assets))
	for i, asset := range assets {
		files[i] = ExportFile{asset.ID, filepath.ToSlash(exportPath(asset)), asset.Size, asset.Hash}
	}
	respond(w, http.StatusOK, files, err)
}

func (a API) exportList(w http.ResponseWriter, r *http.Request) {
	assets, err := me(r).everything("")
	if err != nil {
		fail(w, err)
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	if err := me(r).writeList(w, assets); err != nil {
		log.Printf("photo list: %v", err)
	}
}

// exportZip streams the zip while it is made, so it needs no room on the server.
func (a API) exportZip(w http.ResponseWriter, r *http.Request) {
	year := r.FormValue("year")
	assets, err := me(r).everything(year)
	if err != nil {
		fail(w, err)
		return
	}
	name := "PhotoTin " + time.Now().Format(time.DateOnly)
	if year != "" {
		name = "PhotoTin " + filepath.Base(year)
	}
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", `attachment; filename="`+strings.ReplaceAll(name, `"`, "")+`.zip"`)
	if err := me(r).writeExport(w, assets); err != nil {
		log.Printf("export stopped: %v", err)
		panic(http.ErrAbortHandler) // so the browser reports a failed download
	}
}

func (a Account) writeExport(w io.Writer, assets []Asset) error {
	archive := zip.NewWriter(w)
	list, err := archive.Create("PhotoTin/" + listName)
	if err != nil {
		return err
	}
	if err := a.writeList(list, assets); err != nil {
		return err
	}
	for _, asset := range assets {
		if err := a.addToZip(archive, asset, "PhotoTin/"+filepath.ToSlash(exportPath(asset))); err != nil {
			return err
		}
	}
	return archive.Close()
}
