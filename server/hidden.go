package main

import (
	"errors"
	"net/http"
	"sync"
	"time"
)

const hiddenStaysOpen = 5 * time.Minute

var errHiddenIsLocked = errors.New("Hidden is locked. Open it again")

// openHidden remembers on which devices Hidden is open, and until when. Every look at it adds time.
type openHidden struct {
	sync.Mutex
	until map[string]time.Time // by session
}

func (o *openHidden) open(session string) {
	o.Lock()
	defer o.Unlock()
	if o.until == nil {
		o.until = map[string]time.Time{}
	}
	o.until[session] = time.Now().Add(hiddenStaysOpen)
}

func (o *openHidden) isOpen(session string) bool {
	o.Lock()
	defer o.Unlock()
	if time.Now().After(o.until[session]) {
		delete(o.until, session)
		return false
	}
	o.until[session] = time.Now().Add(hiddenStaysOpen)
	return true
}

func (o *openHidden) lock(session string) {
	o.Lock()
	defer o.Unlock()
	delete(o.until, session)
}

// showHidden decides whether hidden photos may be listed on this device.
func (a Account) showHidden(f Filter) (Filter, error) {
	f.withHidden = a.hidden.isOpen(a.session)
	if f.View == "hidden" && !f.withHidden {
		return f, errHiddenIsLocked
	}
	return f, nil
}

func (a API) hiddenState(w http.ResponseWriter, r *http.Request) {
	respond(w, http.StatusOK, map[string]bool{"isOpen": a.library.hidden.isOpen(me(r).session)}, nil)
}

func (a API) openHidden(w http.ResponseWriter, r *http.Request) {
	who := visitor(r)
	if !a.library.passwordGuesses.allow(who) {
		fail(w, ErrTooManyPasswords)
		return
	}
	a.requirePassword(func(w http.ResponseWriter, r *http.Request) {
		a.library.passwordGuesses.forgive(who)
		a.library.hidden.open(me(r).session)
		w.WriteHeader(http.StatusNoContent)
	})(w, r)
}

// openHiddenOnPhone is asked by the app with its own key, after the phone recognized its owner.
// It only opens Hidden in that app, so the key of a Shortcut opens nothing.
func (a API) openHiddenOnPhone(w http.ResponseWriter, r *http.Request) {
	session, err := a.library.sessionOfPhone(me(r).session)
	if err == nil {
		a.library.hidden.open(session)
	}
	finish(w, err)
}

func (a API) lockHidden(w http.ResponseWriter, r *http.Request) {
	a.library.hidden.lock(me(r).session)
	w.WriteHeader(http.StatusNoContent)
}
