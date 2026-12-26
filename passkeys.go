package main

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"sync"
	"time"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"
)

const (
	ceremonyTime  = 5 * time.Minute
	maxCeremonies = 10_000
)

var (
	ErrPasskeyAddress = errors.New("passkeys need a domain name with HTTPS. Behind a proxy, set PHOTOTIN_URL to the address you use")
	ErrPasskeyFailed  = errors.New("that passkey did not work, please try again")
)

type Passkey struct {
	ID     int64   `json:"id"`
	Label  string  `json:"label"`
	UsedAt *string `json:"usedAt"`
}

// ceremonies remembers challenges between the two halves of using a passkey.
type ceremonies struct {
	sync.Mutex
	sessions map[string]*webauthn.SessionData
}

func (c *ceremonies) add(session *webauthn.SessionData) (string, error) {
	c.Lock()
	defer c.Unlock()
	for id, old := range c.sessions {
		if time.Now().After(old.Expires) {
			delete(c.sessions, id)
		}
	}
	if len(c.sessions) >= maxCeremonies {
		return "", ErrPasskeyFailed
	}
	id := rand.Text()
	session.Expires = time.Now().Add(ceremonyTime)
	c.sessions[id] = session
	return id, nil
}

func (c *ceremonies) take(id string) (webauthn.SessionData, error) {
	c.Lock()
	defer c.Unlock()
	session := c.sessions[id]
	delete(c.sessions, id)
	if session == nil {
		return webauthn.SessionData{}, ErrPasskeyFailed
	}
	return *session, nil
}

// passkeyOwner is a User in the form the passkey library expects.
type passkeyOwner struct {
	User
	credentials []webauthn.Credential
}

func (o passkeyOwner) WebAuthnID() []byte                         { return []byte(strconv.FormatInt(o.User.ID, 10)) }
func (o passkeyOwner) WebAuthnName() string                       { return o.User.Name }
func (o passkeyOwner) WebAuthnDisplayName() string                { return o.User.Name }
func (o passkeyOwner) WebAuthnCredentials() []webauthn.Credential { return o.credentials }

func (l *Library) passkeyOwner(user User) (passkeyOwner, error) {
	rows, err := l.db.Query(`SELECT credential FROM passkeys WHERE user_id = ?`, user.ID)
	if err != nil {
		return passkeyOwner{}, err
	}
	credentials, err := collect(rows, func(row scanner) (credential webauthn.Credential, err error) {
		var stored []byte
		if err := row.Scan(&stored); err != nil {
			return credential, err
		}
		return credential, json.Unmarshal(stored, &credential)
	})
	return passkeyOwner{user, credentials}, err
}

func (l *Library) passkeyOwnerByID(handle []byte) (webauthn.User, error) {
	id, err := strconv.ParseInt(string(handle), 10, 64)
	if err != nil {
		return nil, ErrNotFound
	}
	user, err := l.userByID(id)
	if err != nil {
		return nil, err
	}
	return l.passkeyOwner(user)
}

func (a Account) Passkeys() ([]Passkey, error) {
	rows, err := a.db.Query(`SELECT id, label, strftime('%Y-%m-%dT%H:%M:%SZ', used_at)
		FROM passkeys WHERE user_id = ? ORDER BY id`, a.User.ID)
	if err != nil {
		return nil, err
	}
	return collect(rows, func(row scanner) (passkey Passkey, err error) {
		err = row.Scan(&passkey.ID, &passkey.Label, &passkey.UsedAt)
		return passkey, err
	})
}

func (a Account) addPasskey(credential *webauthn.Credential, label string) error {
	stored, err := json.Marshal(credential)
	if err != nil {
		return err
	}
	_, err = a.db.Exec(`INSERT INTO passkeys (user_id, credential_id, credential, label) VALUES (?, ?, ?, ?)`,
		a.User.ID, credential.ID, stored, label)
	return err
}

func (l *Library) recordPasskeyUse(credential *webauthn.Credential) error {
	stored, err := json.Marshal(credential)
	if err != nil {
		return err
	}
	return changedOne(l.db.Exec(`UPDATE passkeys SET credential = ?, used_at = datetime('now')
		WHERE credential_id = ?`, stored, credential.ID))
}

func (a Account) DeletePasskey(id int64) error {
	return changedOne(a.db.Exec(`DELETE FROM passkeys WHERE id = ? AND user_id = ?`, id, a.User.ID))
}

// relyingParty ties passkeys to the address in use: PHOTOTIN_URL, or else the
// page's own origin when it matches the host that was asked for.
func relyingParty(r *http.Request) (*webauthn.WebAuthn, error) {
	configured := os.Getenv("PHOTOTIN_URL")
	address := configured
	if address == "" {
		address = r.Header.Get("Origin")
	}
	origin, err := url.Parse(address)
	if err != nil || origin.Hostname() == "" || net.ParseIP(origin.Hostname()) != nil {
		return nil, ErrPasskeyAddress
	}
	if configured == "" && origin.Host != r.Host {
		return nil, ErrPasskeyAddress
	}
	return webauthn.New(&webauthn.Config{
		RPID:          origin.Hostname(),
		RPDisplayName: "PhotoTin",
		RPOrigins:     []string{origin.Scheme + "://" + origin.Host},
	})
}

func (a API) startPasskey(w http.ResponseWriter, r *http.Request) {
	party, err := relyingParty(r)
	if err != nil {
		fail(w, err)
		return
	}
	owner, err := a.library.passkeyOwner(me(r).User)
	if err != nil {
		fail(w, err)
		return
	}
	options, session, err := party.BeginRegistration(owner,
		webauthn.WithExclusions(webauthn.Credentials(owner.credentials).CredentialDescriptors()),
		webauthn.WithAuthenticatorSelection(protocol.AuthenticatorSelection{
			ResidentKey:      protocol.ResidentKeyRequirementRequired,
			UserVerification: protocol.VerificationRequired,
		}))
	a.sendCeremony(w, options, session, err)
}

func (a API) finishPasskey(w http.ResponseWriter, r *http.Request) {
	party, err := relyingParty(r)
	if err != nil {
		fail(w, err)
		return
	}
	session, err := a.library.ceremonies.take(r.URL.Query().Get("ceremony"))
	if err != nil {
		fail(w, err)
		return
	}
	owner, err := a.library.passkeyOwner(me(r).User)
	if err != nil {
		fail(w, err)
		return
	}
	credential, err := party.FinishRegistration(owner, session, r)
	if err != nil {
		fail(w, errors.Join(ErrPasskeyFailed, err))
		return
	}
	finish(w, me(r).addPasskey(credential, "Added "+time.Now().Format("2 Jan 2006")))
}

func (a API) deletePasskey(w http.ResponseWriter, r *http.Request) {
	finish(w, me(r).DeletePasskey(pathNumber(r)))
}

func (a API) startPasskeyLogin(w http.ResponseWriter, r *http.Request) {
	party, err := relyingParty(r)
	if err != nil {
		fail(w, err)
		return
	}
	options, session, err := party.BeginDiscoverableLogin(webauthn.WithUserVerification(protocol.VerificationRequired))
	a.sendCeremony(w, options, session, err)
}

// finishPasskeyLogin needs no code: a passkey is already a device plus a face, finger or PIN.
func (a API) finishPasskeyLogin(w http.ResponseWriter, r *http.Request) {
	party, err := relyingParty(r)
	if err != nil {
		fail(w, err)
		return
	}
	session, err := a.library.ceremonies.take(r.URL.Query().Get("ceremony"))
	if err != nil {
		fail(w, err)
		return
	}
	findOwner := func(_, handle []byte) (webauthn.User, error) { return a.library.passkeyOwnerByID(handle) }
	owner, credential, err := party.FinishPasskeyLogin(findOwner, session, r)
	if err != nil {
		fail(w, errors.Join(ErrPasskeyFailed, err))
		return
	}
	a.signIn(w, r, owner.(passkeyOwner).User, a.library.recordPasskeyUse(credential))
}

func (a API) sendCeremony(w http.ResponseWriter, options any, session *webauthn.SessionData, err error) {
	if err != nil {
		fail(w, err)
		return
	}
	id, err := a.library.ceremonies.add(session)
	respond(w, http.StatusOK, map[string]any{"ceremony": id, "options": options}, err)
}
