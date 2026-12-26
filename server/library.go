package main

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/go-webauthn/webauthn/webauthn"
)

var ErrUnsupported = errors.New("not a photo or video")

const timeLayout = "2006-01-02T15:04:05"

// incoming sits inside the photo root so finished uploads can be renamed into
// place even when photos and data are on different disks.
const incoming = ".incoming"

// Library keeps originals as ordinary files in a folder for each year, so they stay
// usable without this app. The cache in data can be deleted at any time.
type Library struct {
	*Store
	isPhone bool // runs inside the app, with the originals in the cloud
	looker  *Looker
	photos  string
	data    string
	mu      sync.Mutex
	media   chan struct{}
	logins  chan struct{}

	copyFolder  string
	copyIsFull  atomic.Bool
	wakeCopier  chan struct{}
	cloudNews   atomic.Pointer[CloudStatus] // nil until the cloud was asked
	cloudIsFull atomic.Bool
	isClosed    atomic.Bool
	returned    atomic.Pointer[Returning] // see bringback.go
	wakeCloud   chan struct{}
	sendingList sync.Mutex
	wakeFaces   chan struct{}
	archives    archiveBoard
	arrived     chan string

	codeGuesses     *guesses
	passwordGuesses *guesses
	challenges      challenges
	hidden          openHidden
	ceremonies      ceremonies
}

func OpenLibrary(photos, data string) (*Library, error) {
	err := errors.Join(
		os.MkdirAll(filepath.Join(photos, incoming), 0o755),
		os.MkdirAll(filepath.Join(data, "cache/thumb"), 0o755),
		os.MkdirAll(filepath.Join(data, "cache/view"), 0o755),
		os.MkdirAll(filepath.Join(data, "cache/shared"), 0o755),
		os.MkdirAll(filepath.Join(data, "tmp"), 0o755),
	)
	if err != nil {
		return nil, err
	}
	store, err := OpenStore(filepath.Join(data, "phototin.db"))
	if err != nil {
		return nil, err
	}
	return &Library{
		Store:           store,
		looker:          newLooker(),
		photos:          photos,
		data:            data,
		media:           make(chan struct{}, 4),
		logins:          make(chan struct{}, 2),
		wakeCopier:      make(chan struct{}, 1),
		wakeCloud:       make(chan struct{}, 1),
		wakeFaces:       make(chan struct{}, 1),
		archives:        archiveBoard{users: map[int64]*ArchiveProgress{}},
		arrived:         make(chan string, 100),
		codeGuesses:     newGuesses(maxWrongCodes),
		passwordGuesses: newGuesses(maxWrongPasswords),
		challenges:      challenges{made: map[string]time.Time{}},
		ceremonies:      ceremonies{sessions: map[string]*webauthn.SessionData{}},
	}, nil
}

func (l *Library) OriginalPath(a Asset) string {
	return filepath.Join(l.photos, a.Path)
}

// Upload stores a request body and reports whether it was new.
func (a Account) Upload(body io.Reader, name string, modified time.Time) (Asset, bool, error) {
	file, err := a.receive(body)
	if err != nil {
		return Asset{}, false, err
	}
	defer os.Remove(file.path)
	return a.store(file, name, modified)
}

// store moves a file into the library. A copy of something already stored is
// removed, or takes the place of an original that is missing or damaged.
func (a Account) store(file source, name string, modified time.Time) (Asset, bool, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	existing, err := a.Get(file.hash)
	if err == nil {
		return existing, false, a.settle(file, existing)
	}
	if !errors.Is(err, ErrNotFound) {
		return Asset{}, false, err
	}

	hasRoom, err := a.hasRoomFor(file.size)
	if err != nil {
		return Asset{}, false, err
	}
	if !hasRoom {
		return Asset{}, false, ErrOverLimit
	}
	asset, err := describe(file, a.User, name, modified)
	if err != nil {
		return Asset{}, false, err
	}
	if err := a.Add(asset); err != nil {
		return Asset{}, false, err
	}
	if err := moveInto(file.path, a.OriginalPath(asset)); err != nil {
		return Asset{}, false, errors.Join(err, a.Delete(asset.ID))
	}
	return asset, true, nil
}

func (l *Library) settle(file source, existing Asset) error {
	original := l.OriginalPath(existing)
	_, err := os.Stat(original)
	isMissing := errors.Is(err, os.ErrNotExist)
	if err != nil && !isMissing {
		return err
	}
	problem, err := l.Problem(existing.ID)
	if err != nil {
		return err
	}
	if !isMissing && problem == "" {
		return os.Remove(file.path)
	}
	return errors.Join(moveInto(file.path, original), l.RecordCheck(existing.ID, ""))
}

func describe(file source, owner User, name string, modified time.Time) (Asset, error) {
	meta, err := readMetadata(file.path)
	if err != nil {
		return Asset{}, err
	}
	if !meta.supported() {
		return Asset{}, ErrUnsupported
	}

	taken, hasOwnDate := meta.takenAt(modified)
	extension := strings.ToLower(meta.FileTypeExtension)
	path := datedPath(owner.Folder, taken, file.hash, "."+extension)
	return Asset{
		ID:        assetID(owner, file.hash),
		Hash:      file.hash,
		OwnerID:   owner.ID,
		Owner:     owner.Name,
		Name:      cmp.Or(name, filepath.Base(path)),
		Path:      path,
		Mime:      meta.MIMEType,
		Size:      file.size,
		TakenAt:   taken.Format(timeLayout),
		Duration:  meta.Duration,
		Camera:    string(meta.Model),
		Latitude:  meta.GPSLatitude,
		Longitude: meta.GPSLongitude,
		Place:     placeName(meta.GPSLatitude, meta.GPSLongitude),
		LiveID:    string(meta.ContentIdentifier),

		hasOwnDate: hasOwnDate,
	}, nil
}

// datedPath files originals by year, named so that they sort by time.
func datedPath(folder string, taken time.Time, hash, extension string) string {
	return filepath.Join(folder, taken.Format("2006"), taken.Format("20060102-150405")+"_"+hash[:12]+extension)
}

// assetID differs between people, so that each can keep their own copy of a file.
func assetID(owner User, hash string) string {
	return hashSecret(fmt.Sprintf("%d:%s", owner.ID, hash))
}

// FillMetadata reads places and Live Photo links for assets that predate them.
func (l *Library) FillMetadata() error {
	assets, err := l.WithoutMetadata()
	if err != nil {
		return err
	}
	for _, asset := range assets {
		meta, err := readMetadata(l.OriginalPath(asset))
		if err != nil {
			log.Printf("could not read %s: %v", asset.Path, err)
			continue
		}
		place := placeName(asset.Latitude, asset.Longitude)
		if err := l.SetMetadata(asset.ID, place, string(meta.ContentIdentifier)); err != nil {
			return err
		}
	}
	return nil
}

func (a Account) EmptyTrash() error {
	a.mu.Lock()
	defer a.mu.Unlock()

	trash, err := a.Trashed()
	if err != nil {
		return err
	}
	for _, asset := range trash {
		if err := a.remove(asset); err != nil {
			return err
		}
	}
	return nil
}

func (l *Library) remove(a Asset) error {
	err := os.Remove(l.OriginalPath(a))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	os.Remove(l.previewPath(a, "thumb"))
	os.Remove(l.previewPath(a, "view"))
	os.Remove(l.sharedVideoPath(a))
	return l.Delete(a.ID)
}

// source is a file on its way into the library.
type source struct {
	path string
	hash string
	size int64
}

func (l *Library) receive(body io.Reader) (source, error) {
	file, err := os.CreateTemp(filepath.Join(l.photos, incoming), "upload-*")
	if err != nil {
		return source{}, err
	}
	defer file.Close()

	hash := sha256.New()
	size, err := io.Copy(io.MultiWriter(file, hash), body)
	if err = errors.Join(err, file.Chmod(0o644), file.Sync()); err != nil {
		os.Remove(file.Name())
		return source{}, err
	}
	return source{file.Name(), hex.EncodeToString(hash.Sum(nil)), size}, nil
}

func moveInto(from, to string) error {
	if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
		return err
	}
	return os.Rename(from, to)
}
