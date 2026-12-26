package main

import (
	"archive/zip"
	"errors"
	"log"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

const spareRoom = 1 * gigabyte

var (
	ErrNotAZip   = errors.New("that file is not a complete zip. Download it again and retry")
	ErrDiskSpace = errors.New("there is not enough free space on the server for that file")
)

// ArchiveProgress is what someone sees while their zips are being imported.
type ArchiveProgress struct {
	Name      string `json:"name"`
	IsRunning bool   `json:"isRunning"`
	Waiting   int    `json:"waiting"`
	Total     int    `json:"total"`
	Done      int    `json:"done"`
	Saved     int    `json:"saved"`
	Duplicate int    `json:"duplicate"`
	Failed    int    `json:"failed"`
	Problem   string `json:"problem"`
}

type archiveBoard struct {
	sync.Mutex
	users map[int64]*ArchiveProgress
}

func (b *archiveBoard) update(userID int64, change func(*ArchiveProgress)) {
	b.Lock()
	defer b.Unlock()
	if b.users[userID] == nil {
		b.users[userID] = &ArchiveProgress{}
	}
	change(b.users[userID])
}

func (b *archiveBoard) read(userID int64) ArchiveProgress {
	b.Lock()
	defer b.Unlock()
	if b.users[userID] == nil {
		return ArchiveProgress{}
	}
	return *b.users[userID]
}

func isArchive(name string) bool { return strings.EqualFold(filepath.Ext(name), ".zip") }

var deletedFolder = regexp.MustCompile(`(?i)(^|/)(trash|bin|papierkorb|corbeille|papelera|recently deleted)/`)

func isJunk(name string) bool {
	return strings.HasPrefix(path.Base(name), ".") || strings.HasPrefix(name, "__MACOSX/") || deletedFolder.MatchString(name)
}

var catchAllFolder = regexp.MustCompile(`(?i)^(photos|google photos|icloud photos.*|camera roll|dcim|all photos|albums)$`)

// albumInZip uses folder names for ordinary zips. Exports from Google say which folders are albums.
func albumInZip(name string) string {
	folder := path.Base(path.Dir(name))
	isExport := strings.HasPrefix(strings.ToLower(name), "takeout/")
	if isExport || folder == "." || yearFolder.MatchString(folder) || catchAllFolder.MatchString(folder) {
		return ""
	}
	return albumFor(folder)
}

// importArchive takes the photos out of a zip, and removes it when nothing was left behind.
func (a Account) importArchive(file string) error {
	archive, err := zip.OpenReader(file)
	if err != nil {
		a.archives.update(a.User.ID, func(p *ArchiveProgress) { p.Problem = ErrNotAZip.Error() })
		return errors.Join(ErrUnsupported, err)
	}
	defer archive.Close()

	photos := []*zip.File{}
	for _, entry := range archive.File {
		if entry.FileInfo().IsDir() || isJunk(entry.Name) {
			continue
		}
		if !isNote(entry.Name) {
			photos = append(photos, entry)
			continue
		}
		notes, albums, err := readNotes(entry)
		if err := errors.Join(err, a.saveNotes(notes, albums)); err != nil {
			return err
		}
	}

	failedBefore := 0
	a.archives.update(a.User.ID, func(p *ArchiveProgress) {
		if !p.IsRunning {
			*p = ArchiveProgress{Waiting: p.Waiting}
		}
		p.Name, p.IsRunning = filepath.Base(file), true
		p.Total += len(photos)
		failedBefore = p.Failed
	})
	for _, entry := range photos {
		a.importEntry(entry)
	}
	err = a.applyNotes()
	progress := a.archives.read(a.User.ID)
	if err != nil || progress.Failed > failedBefore {
		return errors.Join(ErrUnsupported, err) // the zip stays, and is not tried again until it changes
	}
	return os.Remove(file)
}

func (a Account) importEntry(entry *zip.File) {
	isNew, err := a.storeEntry(entry)
	if err != nil && !errors.Is(err, ErrUnsupported) {
		log.Printf("not imported: %s: %v", entry.Name, err)
	}
	a.archives.update(a.User.ID, func(p *ArchiveProgress) {
		p.Done++
		switch {
		case errors.Is(err, ErrUnsupported): // web pages and other extras
		case err != nil:
			p.Failed++
			if errors.Is(err, ErrOverLimit) {
				p.Problem = ErrOverLimit.Error()
			}
		case isNew:
			p.Saved++
		default:
			p.Duplicate++
		}
	})
}

// entryDate ignores the 1980 that zips use when they do not know.
func entryDate(entry *zip.File) time.Time {
	if entry.Modified.Year() <= 1980 {
		return time.Now()
	}
	return entry.Modified
}

func (a Account) storeEntry(entry *zip.File) (isNew bool, err error) {
	hasRoom, err := a.hasRoomFor(int64(entry.UncompressedSize64))
	if err != nil {
		return false, err
	}
	if !hasRoom {
		return false, ErrOverLimit
	}
	content, err := entry.Open()
	if err != nil {
		return false, err
	}
	defer content.Close()
	asset, isNew, err := a.Upload(content, path.Base(entry.Name), entryDate(entry))
	if err != nil {
		return false, err
	}
	if _, err := a.Preview(asset, "thumb"); err != nil {
		log.Printf("%s imported without a thumbnail: %v", asset.Name, err)
	}
	if album := albumInZip(entry.Name); album != "" {
		if err := a.AddToAlbumNamed(album, asset.ID); err != nil {
			return false, err
		}
	}
	return isNew, a.rememberKeys(asset, entry.Name, isNew)
}

// uploadArchive puts a zip in the person's imports folder, where the importer finds it.
func (a API) uploadArchive(w http.ResponseWriter, r *http.Request) {
	account := me(r)
	free, _, err := diskSpace(account.photos)
	if err != nil {
		fail(w, err)
		return
	}
	if r.ContentLength > free-spareRoom {
		fail(w, ErrDiskSpace)
		return
	}
	file, err := account.receive(r.Body)
	if err != nil {
		fail(w, err)
		return
	}
	defer os.Remove(file.path)
	archive, err := zip.OpenReader(file.path)
	if err != nil {
		fail(w, ErrNotAZip)
		return
	}
	archive.Close()

	name := strings.TrimSuffix(filepath.Base(r.URL.Query().Get("name")), ".zip") + "-" + file.hash[:8] + ".zip"
	target := filepath.Join(account.importsFolder(account.User), strings.TrimLeft(name, "./\\"))
	if err := moveInto(file.path, target); err != nil {
		fail(w, err)
		return
	}
	account.archives.update(account.User.ID, func(p *ArchiveProgress) {
		if !p.IsRunning && p.Waiting == 0 {
			*p = ArchiveProgress{}
		}
		p.Waiting++
	})
	select {
	case account.arrived <- target:
	default: // the regular scan picks it up
	}
	w.WriteHeader(http.StatusAccepted)
}

func (a API) archiveProgress(w http.ResponseWriter, r *http.Request) {
	respond(w, http.StatusOK, me(r).archives.read(me(r).User.ID), nil)
}
