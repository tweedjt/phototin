package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

// Someone whose server is lost connects a new one in the app, and the app has the key to the copy in PhotoTin Cloud.
// The new server takes over the albums and accounts, starts again with them, and then gets the photos in the background.

const returnedDatabase = "phototin.db.returned"

// Returning is how far it is.
type Returning struct {
	Done  int `json:"done"`
	Total int `json:"total"`
}

func (a API) bringBack(w http.ResponseWriter, r *http.Request) {
	var body struct{ Code, Link, Key string }
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || a.library.isPhone {
		http.Error(w, errBadCloudLink.Error(), http.StatusBadRequest)
		return
	}
	if err := a.library.checkSetupCode(visitor(r), body.Code); err != nil {
		fail(w, err)
		return
	}
	cloud, err := newCloud(body.Link, body.Key)
	var code string
	if err == nil {
		code, err = a.library.prepareReturn(cloud)
	}
	switch {
	case errors.Is(err, errWrongKey):
		http.Error(w, err.Error(), http.StatusUnprocessableEntity)
	case errors.Is(err, errNoList), errors.Is(err, errBadCloudLink):
		http.Error(w, err.Error(), http.StatusBadRequest)
	case err != nil:
		fail(w, offline(err))
	default:
		respond(w, http.StatusOK, map[string]string{"code": code}, nil)
		time.AfterFunc(500*time.Millisecond, startAgain)
	}
}

// startAgain replaces this program by a new one, which works with and without Docker. Tests do something else.
var startAgain = func() {
	program, err := os.Executable()
	if err == nil {
		err = syscall.Exec(program, os.Args, os.Environ())
	}
	log.Fatalf("starting again: %v", err)
}

// prepareReturn puts the albums and accounts ready for the next start. The code signs in the phone after that.
func (l *Library) prepareReturn(cloud *Cloud) (code string, err error) {
	path := filepath.Join(l.data, returnedDatabase)
	unfinished := path + ".arriving"
	defer removeDatabase(unfinished)
	removeDatabase(unfinished)
	file, err := os.OpenFile(unfinished, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return "", err
	}
	_, err = cloud.newestList(file)
	if err := errors.Join(err, file.Close()); err != nil {
		return "", err
	}
	store, err := OpenStore(unfinished)
	if err != nil {
		return "", err
	}
	code, err = l.adjustReturned(store, cloud)
	if err := errors.Join(err, store.db.Close()); err != nil {
		return "", err
	}
	return code, os.Rename(unfinished, path)
}

func (l *Library) adjustReturned(store *Store, cloud *Cloud) (code string, err error) {
	var needed int64
	if err := store.db.QueryRow(`SELECT COALESCE(sum(size), 0) FROM assets`).Scan(&needed); err != nil {
		return "", err
	}
	free, _, err := diskSpace(l.photos)
	if err != nil {
		return "", err
	}
	if needed+gigabyte > free {
		return "", fmt.Errorf("%w. Your photos need %.0f GB", ErrDiskSpace, float64(needed+gigabyte)/1e9)
	}
	if _, err := store.db.Exec(`DELETE FROM sessions`); err != nil { // of phones and browsers that knew the old server
		return "", err
	}
	if err := errors.Join(store.set("cloud_link", cloud.link()), store.set("returning", "yes")); err != nil {
		return "", err
	}
	returned := &Library{Store: store}
	var owner User
	err = store.db.QueryRow(`SELECT id, name, is_admin FROM users WHERE is_admin ORDER BY id LIMIT 1`).Scan(&owner.ID, &owner.Name, &owner.IsAdmin)
	if err != nil {
		return "", err
	}
	if _, code, err = (Account{Library: returned, User: owner}).createTicket(phoneTicket, phoneTime, nil); err != nil {
		return "", err
	}
	_, err = store.db.Exec(`PRAGMA wal_checkpoint(TRUNCATE)`)
	return code, err
}

func removeDatabase(path string) {
	for _, part := range []string{"", "-wal", "-shm"} {
		os.Remove(path + part)
	}
}

// useReturnedDatabase comes before the library is opened.
func useReturnedDatabase(data string) error {
	returned := filepath.Join(data, returnedDatabase)
	if _, err := os.Stat(returned); err != nil {
		return nil // as almost always
	}
	path := filepath.Join(data, "phototin.db")
	removeDatabase(path)
	return os.Rename(returned, path)
}

// FinishReturning gets the photos, and carries on after a stop.
func (l *Library) FinishReturning() {
	for l.isReturning() {
		cloud, err := l.cloud()
		if err == nil && cloud == nil {
			err = errors.New("not connected to PhotoTin Cloud anymore")
		}
		if err == nil {
			err = l.restorePhotos(cloud)
		}
		if err == nil {
			_, err = l.db.Exec(`DELETE FROM settings WHERE key = 'returning'`)
		}
		if err == nil {
			log.Print("everything is back from PhotoTin Cloud")
			return
		}
		log.Printf("bringing photos back: %v", err)
		time.Sleep(time.Minute)
	}
}

func (l *Library) isReturning() bool {
	setting, err := l.setting("returning")
	return err == nil && setting != ""
}

// atHome is where an original is on a server. While photos are coming back, the ones someone looks at go first.
func (l *Library) atHome(a Asset) (string, error) {
	path := l.OriginalPath(a)
	if _, err := os.Stat(path); err == nil || !l.isReturning() {
		return path, nil
	}
	cloud, err := l.cloud()
	if err != nil || cloud == nil {
		return path, err
	}
	return path, offline(cloud.fetch(a, l.photos))
}

func (l *Library) returningStatus() *Returning {
	if !l.isReturning() {
		return nil
	}
	if known := l.returned.Load(); known != nil {
		return known
	}
	return &Returning{}
}
