package main

import (
	"cmp"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"net/http"
	"strings"
	"time"

	"rsc.io/qr"
)

const (
	phoneTicket  = "phone"
	inviteTicket = "invite"
	phoneTime    = 10 * time.Minute
	inviteTime   = 7 * 24 * time.Hour
)

var (
	ErrTicketUsed = errors.New("this link has expired or was already used. Ask for a new one")
	ErrBadAddress = errors.New("that address does not look right. It should start with http:// or https://")
)

// Ticket is a one-time link: either a phone joining its owner's account, or a
// new person joining the server.
type Ticket struct {
	ID        int64     `json:"id"`
	Kind      string    `json:"kind"`
	From      string    `json:"from"`
	ExpiresAt time.Time `json:"expiresAt"`
	userID    int64
	limit     *int64
}

type TicketLink struct {
	ID   int64  `json:"id"`
	Link string `json:"link"`
	QR   string `json:"qr"`
}

func (a Account) createTicket(kind string, lasts time.Duration, limit *int64) (id int64, code string, err error) {
	code = rand.Text()
	if _, err := a.db.Exec(`DELETE FROM tickets WHERE datetime(expires_at) < datetime('now', '-1 day')`); err != nil {
		return 0, "", err
	}
	result, err := a.db.Exec(`INSERT INTO tickets (hash, kind, user_id, storage_limit, expires_at) VALUES (?, ?, ?, ?, ?)`,
		hashSecret(code), kind, a.User.ID, limit, time.Now().UTC().Add(lasts).Format(time.RFC3339))
	if err != nil {
		return 0, "", err
	}
	id, err = result.LastInsertId()
	return id, code, err
}

const validTicket = ` used_at IS NULL AND datetime(expires_at) > datetime('now')`

func (l *Library) findTicket(code string) (Ticket, error) {
	rows, err := l.db.Query(`SELECT tickets.id, kind, name, expires_at, user_id, tickets.storage_limit
		FROM tickets JOIN users ON users.id = user_id WHERE hash = ? AND`+validTicket, hashSecret(code))
	if err != nil {
		return Ticket{}, err
	}
	tickets, err := collect(rows, scanTicket)
	if err != nil {
		return Ticket{}, err
	}
	if len(tickets) == 0 {
		return Ticket{}, ErrTicketUsed
	}
	return tickets[0], nil
}

func scanTicket(row scanner) (ticket Ticket, err error) {
	var expires string
	if err := row.Scan(&ticket.ID, &ticket.Kind, &ticket.From, &expires, &ticket.userID, &ticket.limit); err != nil {
		return ticket, err
	}
	ticket.ExpiresAt, err = time.Parse(time.RFC3339, expires)
	return ticket, err
}

func (l *Library) useTicket(code, kind string) (Ticket, error) {
	ticket, err := l.findTicket(code)
	if err != nil {
		return ticket, err
	}
	if ticket.Kind != kind {
		return ticket, ErrTicketUsed
	}
	err = changedOne(l.db.Exec(`UPDATE tickets SET used_at = datetime('now') WHERE id = ? AND`+validTicket, ticket.ID))
	if errors.Is(err, ErrNotFound) {
		return ticket, ErrTicketUsed
	}
	return ticket, err
}

// AcceptInvite creates the account. The invite stays good if the name or password is refused.
func (l *Library) AcceptInvite(code, name, password string) (User, error) {
	ticket, err := l.useTicket(code, inviteTicket)
	if err != nil {
		return User{}, err
	}
	user, err := l.AddUser(name, password)
	if err != nil {
		_, undo := l.db.Exec(`UPDATE tickets SET used_at = NULL WHERE id = ?`, ticket.ID)
		return User{}, errors.Join(err, undo)
	}
	return user, l.SetLimit(user.ID, ticket.limit)
}

func (a Account) Invites() ([]Ticket, error) {
	rows, err := a.db.Query(`SELECT tickets.id, kind, name, expires_at, user_id, tickets.storage_limit
		FROM tickets JOIN users ON users.id = user_id WHERE kind = 'invite' AND` + validTicket + ` ORDER BY tickets.id`)
	if err != nil {
		return nil, err
	}
	return collect(rows, scanTicket)
}

// linkTo builds a link with the code after the #, which browsers never send to a server or its logs.
func (l *Library) linkTo(r *http.Request, page, code string) (string, error) {
	public, err := l.PublicAddress()
	if err != nil {
		return "", err
	}
	address, err := cleanAddress(cmp.Or(strings.TrimSpace(r.PostFormValue("address")), public, r.Header.Get("Origin")))
	return address + "/#" + page + "/" + code, err
}

func (a API) sendTicket(w http.ResponseWriter, r *http.Request, kind string, lasts time.Duration, limit *int64) {
	if _, err := a.library.linkTo(r, kind, ""); err != nil {
		fail(w, err)
		return
	}
	id, code, err := me(r).createTicket(kind, lasts, limit)
	if err != nil {
		fail(w, err)
		return
	}
	link, err := a.library.linkTo(r, kind, code)
	if err != nil {
		fail(w, err)
		return
	}
	image, err := qr.Encode(link, qr.M)
	if err != nil {
		fail(w, err)
		return
	}
	respond(w, http.StatusCreated, TicketLink{id, link, "data:image/png;base64," + base64.StdEncoding.EncodeToString(image.PNG())}, nil)
}

func (a API) addPhone(w http.ResponseWriter, r *http.Request) {
	a.sendTicket(w, r, phoneTicket, phoneTime, nil)
}

func (a API) invite(w http.ResponseWriter, r *http.Request) {
	limit, err := a.limitForNewPerson(r)
	if err != nil {
		fail(w, err)
		return
	}
	a.sendTicket(w, r, inviteTicket, inviteTime, limit)
}

func (a API) invites(w http.ResponseWriter, r *http.Request) {
	invites, err := me(r).Invites()
	respond(w, http.StatusOK, invites, err)
}

func (a API) cancelInvite(w http.ResponseWriter, r *http.Request) {
	finish(w, changedOne(a.library.db.Exec(`DELETE FROM tickets WHERE id = ? AND kind = 'invite'`, pathNumber(r))))
}

// phoneStatus lets the screen showing the code notice that the phone has arrived.
func (a API) phoneStatus(w http.ResponseWriter, r *http.Request) {
	var isAdded bool
	err := a.library.db.QueryRow(`SELECT EXISTS (SELECT 1 FROM tickets
		WHERE id = ? AND user_id = ? AND used_at IS NOT NULL)`, pathNumber(r), me(r).User.ID).Scan(&isAdded)
	respond(w, http.StatusOK, map[string]bool{"added": isAdded}, err)
}

func (a API) lookAtTicket(w http.ResponseWriter, r *http.Request) {
	ticket, err := a.library.findTicket(r.PostFormValue("code"))
	respond(w, http.StatusOK, ticket, err)
}

// connectPhone signs in a browser, or gives an app that names its device a key of its own.
func (a API) connectPhone(w http.ResponseWriter, r *http.Request) {
	ticket, err := a.library.useTicket(r.PostFormValue("code"), phoneTicket)
	if err != nil {
		fail(w, err)
		return
	}
	user, err := a.library.userByID(ticket.userID)
	device := strings.TrimSpace(r.PostFormValue("device"))
	if err != nil || device == "" {
		a.signIn(w, r, user, err)
		return
	}
	a.welcomeApp(w, user, device)
}

// enter signs an app's web view in with its session, then shows the pages. Without a
// valid one the pages ask for a password as usual.
func (a API) enter(w http.ResponseWriter, r *http.Request) {
	session := r.Header.Get("X-PhotoTin-Session")
	if account, err := a.library.accountFor(session); err == nil && !account.ViaKey {
		setCookie(w, r, session, sessionSeconds)
	}
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

// disconnectPhone is an app removing its own key.
func (a API) disconnectPhone(w http.ResponseWriter, r *http.Request) {
	finish(w, a.library.endPhone(secretFrom(r)))
}

func (a API) acceptInvite(w http.ResponseWriter, r *http.Request) {
	user, err := a.library.AcceptInvite(r.PostFormValue("code"), r.PostFormValue("name"), r.PostFormValue("password"))
	if err == nil && r.PostFormValue("generated") != "" { // by the app
		err = a.library.hasNoPassword(user.ID)
	}
	a.signIn(w, r, user, err)
}
