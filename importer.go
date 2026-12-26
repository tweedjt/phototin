package main

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"log"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

const (
	imports      = "imports"
	scanInterval = 30 * time.Second
)

var plainFolder = regexp.MustCompile(`^([\d\W_]+|\d{3}[A-Z_]+)$`)

type snapshot struct {
	size     int64
	modified time.Time
}

// Importer files whatever is dropped into an imports folder. A file must look the
// same in two scans before it is touched, so copies in progress are left alone.
type Importer struct {
	library *Library
	seen    map[string]snapshot
	skipped map[string]snapshot
	waiting map[string]bool // files over someone's storage limit, so each is logged once
}

func NewImporter(library *Library) *Importer {
	return &Importer{library, map[string]snapshot{}, map[string]snapshot{}, map[string]bool{}}
}

func (i *Importer) Run() {
	for {
		if err := i.scan(); err != nil {
			log.Printf("import scan: %v", err)
		}
		select {
		case path := <-i.library.arrived:
			i.trust(path)
		case <-time.After(scanInterval):
		}
	}
}

// trust skips the wait for a file that is known to be complete.
func (i *Importer) trust(path string) {
	if info, err := os.Stat(path); err == nil {
		i.seen[path] = snapshot{info.Size(), info.ModTime()}
	}
}

func (i *Importer) scan() error {
	users, err := i.library.Users()
	if err != nil {
		return err
	}
	found := map[string]snapshot{}
	for _, user := range users {
		files, scanErr := findFiles(i.library.importsFolder(user))
		err = errors.Join(err, scanErr)
		maps.Copy(found, files)
		i.addSettled(Account{Library: i.library, User: user}, files)
	}
	i.seen = found
	return err
}

func (i *Importer) addSettled(account Account, files map[string]snapshot) {
	for path, file := range files {
		if i.seen[path] == file && i.skipped[path] != file {
			i.add(account, path, file)
		}
	}
}

func (i *Importer) add(account Account, path string, file snapshot) {
	if isArchive(path) {
		i.addArchive(account, path, file)
		return
	}
	hasRoom, err := account.hasRoomFor(file.size)
	if err == nil && !hasRoom {
		if !i.waiting[path] {
			log.Printf("waiting for room in %s's storage limit: %s", account.User.Name, path)
		}
		i.waiting[path] = true
		return
	}
	delete(i.waiting, path)

	err = account.importFile(path, file.modified)
	if errors.Is(err, ErrUnsupported) {
		i.skipped[path] = file
	}
	if err != nil {
		log.Printf("not imported: %s: %v", path, err)
	}
}

func (i *Importer) addArchive(account Account, path string, file snapshot) {
	err := account.importArchive(path)
	if errors.Is(err, ErrUnsupported) {
		i.skipped[path] = file
	}
	if err != nil {
		log.Printf("zip not fully imported: %s: %v", path, err)
	}
	account.archives.update(account.User.ID, func(p *ArchiveProgress) {
		p.Waiting = max(0, p.Waiting-1)
		p.IsRunning = p.Waiting > 0
	})
}

func (a Account) importFile(path string, modified time.Time) error {
	file, err := inspect(path)
	if err != nil {
		return err
	}
	asset, _, err := a.store(file, filepath.Base(path), modified)
	if err != nil {
		return err
	}
	if album := albumFor(filepath.Base(filepath.Dir(path))); album != "" {
		if err := a.AddToAlbumNamed(album, asset.ID); err != nil {
			return err
		}
	}
	if asset.Trashed {
		restored := false
		_, err = a.Update(asset.ID, Changes{Trashed: &restored})
		return err
	}
	if _, err := a.Preview(asset, "thumb"); err != nil {
		log.Printf("%s imported without a thumbnail: %v", asset.Name, err)
	}
	return nil
}

// albumFor turns an import folder's name into an album name. Folders named
// after dates, camera folders and the import folder itself do not become albums.
func albumFor(folder string) string {
	if folder == imports || plainFolder.MatchString(folder) {
		return ""
	}
	return folder
}

func findFiles(root string) (map[string]snapshot, error) {
	found := map[string]snapshot{}
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		isHidden := strings.HasPrefix(entry.Name(), ".")
		if isHidden && entry.IsDir() {
			return fs.SkipDir
		}
		if isHidden || !entry.Type().IsRegular() {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		found[path] = snapshot{info.Size(), info.ModTime()}
		return nil
	})
	return found, err
}

func inspect(path string) (source, error) {
	file, err := os.Open(path)
	if err != nil {
		return source{}, err
	}
	defer file.Close()

	hash := sha256.New()
	size, err := io.Copy(hash, file)
	return source{path, hex.EncodeToString(hash.Sum(nil)), size}, err
}
