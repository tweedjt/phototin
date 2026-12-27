package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
)

const (
	cookieName     = "phototin"
	sessionSeconds = 365 * 24 * 60 * 60
)

var ErrWrongPassword = errors.New("That password isn’t right")

type accountKey struct{}

// me is the signed-in account. Only routes behind requireLogin may call it.
func me(r *http.Request) Account {
	return r.Context().Value(accountKey{}).(Account)
}

// secretFrom accepts the browser's cookie, or an upload key as a bearer token.
func secretFrom(r *http.Request) string {
	if token, isBearer := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer "); isBearer {
		return token
	}
	cookie, err := r.Cookie(cookieName)
	if err != nil {
		return ""
	}
	return cookie.Value
}

func (a API) requireLogin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		account, err := a.library.accountFor(secretFrom(r))
		if err != nil {
			http.Error(w, "sign in first", http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), accountKey{}, account)))
	})
}

// requireBrowser keeps upload keys away from anything about signing in.
func requireBrowser(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if me(r).ViaKey {
			http.Error(w, "upload keys cannot do that", http.StatusForbidden)
			return
		}
		next(w, r)
	}
}

// requirePassword asks again before a change that could lock someone out or let someone in.
func (a API) requirePassword(next http.HandlerFunc) http.HandlerFunc {
	return requireBrowser(func(w http.ResponseWriter, r *http.Request) {
		hasPassword, err := a.library.hasPassword(me(r).User.ID)
		if err == nil && !hasPassword {
			err = ErrNeedsPassword
		}
		if err != nil {
			fail(w, err)
			return
		}
		_, err = a.library.checkPassword(me(r).User.Name, r.PostFormValue("current"))
		if errors.Is(err, ErrBadLogin) {
			err = ErrWrongPassword
		}
		if err != nil {
			fail(w, err)
			return
		}
		next(w, r)
	})
}

func requireAdmin(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !me(r).IsAdmin || me(r).ViaKey {
			http.Error(w, "only an admin can do that", http.StatusForbidden)
			return
		}
		next(w, r)
	}
}

// session tells the page whether to show the library, the login or the first-run setup.
func (a API) session(w http.ResponseWriter, r *http.Request) {
	needsSetup, err := a.library.NeedsSetup()
	if err != nil {
		fail(w, err)
		return
	}
	var signedIn *User
	var address string
	copyState, err := a.library.copyState()
	if err != nil {
		fail(w, err)
		return
	}
	var plan *Plan
	hasPassword := true
	if account, err := a.library.accountFor(secretFrom(r)); err == nil {
		plan, _ = a.library.Plan()
		hasPassword, _ = a.library.hasPassword(account.User.ID)
		signedIn = &account.User
		address, err = a.library.PublicAddress()
		if err != nil {
			fail(w, err)
			return
		}
	}
	respond(w, http.StatusOK, map[string]any{"app": "phototin", "needsSetup": needsSetup, "user": signedIn, "address": address, "plan": plan, "hasPassword": hasPassword, "trashDays": trashDays(), "hasCopyDrive": signedIn != nil && copyState != copyUnavailable, "version": version, "isOnPhone": a.library.isPhone}, nil)
}

func (a API) setUp(w http.ResponseWriter, r *http.Request) {
	if err := a.library.checkSetupCode(visitor(r), r.PostFormValue("code")); err != nil {
		fail(w, err)
		return
	}
	user, err := a.library.SetUp(r.PostFormValue("name"), r.PostFormValue("password"))
	if err == nil && r.PostFormValue("generated") != "" { // by the app, so its owner still has to choose one
		err = a.library.hasNoPassword(user.ID)
	}
	a.signIn(w, r, user, err)
}

func (a API) logIn(w http.ResponseWriter, r *http.Request) {
	who := visitor(r)
	if !a.library.passwordGuesses.allow(who) {
		fail(w, ErrTooManyPasswords)
		return
	}
	user, err := a.library.LogIn(r.PostFormValue("name"), r.PostFormValue("password"), r.PostFormValue("code"))
	if !errors.Is(err, ErrBadLogin) {
		a.library.passwordGuesses.forgive(who)
	}
	if errors.Is(err, ErrNeedsCode) {
		respond(w, http.StatusAccepted, map[string]bool{"needsCode": true}, nil)
		return
	}
	if device := strings.TrimSpace(r.PostFormValue("device")); err == nil && device != "" {
		a.welcomeApp(w, user, device)
		return
	}
	a.signIn(w, r, user, err)
}

// welcomeApp gives a phone's app its own access, which its owner can take away again.
func (a API) welcomeApp(w http.ResponseWriter, user User, device string) {
	key, session, err := a.library.startPhone(user.ID, device)
	respond(w, http.StatusCreated, map[string]string{"key": key, "session": session, "name": user.Name}, err)
}

func (a API) signIn(w http.ResponseWriter, r *http.Request, user User, err error) {
	if err != nil {
		fail(w, err)
		return
	}
	secret, err := a.library.startSession(user.ID, deviceName(r.UserAgent()), false)
	if err != nil {
		fail(w, err)
		return
	}
	setCookie(w, r, secret, sessionSeconds)
	w.WriteHeader(http.StatusNoContent)
}

func (a API) logOut(w http.ResponseWriter, r *http.Request) {
	setCookie(w, r, "", -1)
	finish(w, a.library.endSession(secretFrom(r)))
}

func setCookie(w http.ResponseWriter, r *http.Request, value string, maxAge int) {
	http.SetCookie(w, &http.Cookie{
		Name:     cookieName,
		Value:    value,
		Path:     "/",
		MaxAge:   maxAge,
		HttpOnly: true,
		Secure:   r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https",
		SameSite: http.SameSiteStrictMode,
	})
}

func (a API) changePassword(w http.ResponseWriter, r *http.Request) {
	user := me(r).User
	a.signIn(w, r, user, a.library.SetPassword(user.ID, r.PostFormValue("password")))
}

func (a API) chooseFirstPassword(w http.ResponseWriter, r *http.Request) {
	finish(w, me(r).ChooseFirstPassword(r.PostFormValue("name"), r.PostFormValue("password")))
}

func (a API) rename(w http.ResponseWriter, r *http.Request) {
	finish(w, me(r).Rename(r.PostFormValue("name")))
}

func (a API) createKey(w http.ResponseWriter, r *http.Request) {
	var body struct{ Label string }
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, "invalid JSON", http.StatusBadRequest)
		return
	}
	label := cmp.Or(strings.TrimSpace(body.Label), "Shortcut")
	secret, err := a.library.startSession(me(r).User.ID, label, true)
	respond(w, http.StatusCreated, map[string]string{"key": secret}, err)
}

func (a API) resetPassword(w http.ResponseWriter, r *http.Request) {
	finish(w, a.library.ResetSignIn(pathNumber(r), r.PostFormValue("password")))
}

func (a API) deletePerson(w http.ResponseWriter, r *http.Request) {
	finish(w, me(r).DeleteUser(pathNumber(r)))
}
