package main

import (
	"archive/zip"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"
)

// download streams the chosen originals as one zip. Ids arrive as a form field
// so that the browser can save the response straight to disk.
func (a API) download(w http.ResponseWriter, r *http.Request) {
	assets, err := me(r).withMotion(strings.Split(r.PostFormValue("ids"), ","))
	if err != nil {
		fail(w, err)
		return
	}
	filename := "phototin-" + time.Now().Format("2006-01-02") + ".zip"
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", `attachment; filename="`+filename+`"`)
	if err := a.library.writeZip(w, assets); err != nil {
		log.Printf("zip download stopped: %v", err)
		panic(http.ErrAbortHandler) // so the browser reports a failed download
	}
}

// withMotion looks up assets and adds the videos of any Live Photos, each once.
func (a Account) withMotion(ids []string) ([]Asset, error) {
	assets := []Asset{}
	seen := map[string]bool{}
	for len(ids) > 0 {
		id := ids[0]
		ids = ids[1:]
		if seen[id] {
			continue
		}
		seen[id] = true

		asset, err := a.Get(id)
		if err != nil {
			return nil, err
		}
		assets = append(assets, asset)
		if asset.Motion != nil {
			ids = append([]string{*asset.Motion}, ids...)
		}
	}
	return assets, nil
}

func (l *Library) writeZip(w io.Writer, assets []Asset) error {
	archive := zip.NewWriter(w)
	used := map[string]int{}
	for _, asset := range assets {
		if err := l.addToZip(archive, asset, uniqueName(asset, used)); err != nil {
			return err
		}
	}
	return archive.Close()
}

func (l *Library) addToZip(archive *zip.Writer, asset Asset, name string) error {
	path, err := l.original(asset)
	if err != nil {
		return err
	}
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()

	taken, _ := time.Parse(timeLayout, asset.TakenAt)
	entry, err := archive.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Store, Modified: taken})
	if err != nil {
		return err
	}
	_, err = io.Copy(entry, file)
	return err
}

func uniqueName(asset Asset, used map[string]int) string {
	name := path.Base(strings.ReplaceAll(asset.Name, `\`, "/"))
	if name == "." || name == ".." || name == "/" {
		name = filepath.Base(asset.Path)
	}
	key := strings.ToLower(name)
	used[key]++
	if used[key] == 1 {
		return name
	}
	// The stored name is unique, so a second IMG_1.HEIC becomes IMG_1 20240601-120000_ab12cd34ef56.heic.
	return fmt.Sprintf("%s %s", strings.TrimSuffix(name, path.Ext(name)), filepath.Base(asset.Path))
}
