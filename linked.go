package main

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log"
	"math/big"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

// People can link their Apple or Google account, and then sign in with that. This server checks the company's
// signature itself. PhotoTin Cloud has no part in it, so it can never open someone's server.

var (
	errNotLinked    = errors.New("this account is not linked to your PhotoTin yet")
	errBadIdentity  = errors.New("that account could not be checked. Please try again")
	errLinkedOther  = errors.New("this account is already linked to someone else here")
	errOnlyWayIn    = errors.New("choose a password first, or you could not sign in anymore")
	challengeLength = 10 * time.Minute
)

// Provider is a company that vouches for who someone is.
type Provider struct {
	Name     string
	issuers  []string
	keysAt   string
	audience []string // the apps it may vouch for. Without any, it is not available yet

	sync.Mutex
	keys    map[string]*rsa.PublicKey
	fetched time.Time
}

// Google needs PhotoTin to be registered there first.
var providers = map[string]*Provider{
	"apple":  {Name: "Apple", issuers: []string{"https://appleid.apple.com"}, keysAt: "https://appleid.apple.com/auth/keys", audience: []string{"homelab.phototin.app"}},
	"google": {Name: "Google", issuers: []string{"https://accounts.google.com", "accounts.google.com"}, keysAt: "https://www.googleapis.com/oauth2/v3/certs"},
}

type identity struct {
	provider string
	subject  string
	email    string
}

type LinkedAccount struct {
	Provider string `json:"provider"`
	Name     string `json:"name"`
	Email    string `json:"email"`
}

// verify reads a token that the company signed for our app, just now and for this server.
func (p *Provider) verify(token, nonce string) (identity, error) {
	var claims struct {
		jwt.RegisteredClaims
		Nonce string `json:"nonce"`
		Email string `json:"email"`
	}
	_, err := jwt.ParseWithClaims(token, &claims, func(token *jwt.Token) (any, error) {
		id, _ := token.Header["kid"].(string)
		return p.key(id)
	}, jwt.WithValidMethods([]string{"RS256"}), jwt.WithExpirationRequired(), jwt.WithLeeway(time.Minute))
	if err != nil {
		return identity{}, err
	}
	isForUs := slices.ContainsFunc(claims.Audience, func(app string) bool { return slices.Contains(p.audience, app) })
	switch {
	case !slices.Contains(p.issuers, claims.Issuer):
		return identity{}, errors.New("signed by someone else")
	case !isForUs:
		return identity{}, errors.New("meant for another app")
	case nonce == "" || claims.Nonce != nonce:
		return identity{}, errors.New("meant for another server, or used before")
	case claims.Subject == "":
		return identity{}, errors.New("without a person")
	}
	return identity{subject: claims.Subject, email: claims.Email}, nil
}

// key gets the company's keys again when there is a new one, but at most once a minute.
func (p *Provider) key(id string) (*rsa.PublicKey, error) {
	p.Lock()
	defer p.Unlock()
	if key := p.keys[id]; key != nil && time.Since(p.fetched) < 24*time.Hour {
		return key, nil
	}
	if time.Since(p.fetched) > time.Minute {
		keys, err := fetchKeys(p.keysAt)
		if err != nil {
			return nil, err
		}
		p.keys, p.fetched = keys, time.Now()
	}
	if key := p.keys[id]; key != nil {
		return key, nil
	}
	return nil, errors.New("signed with an unknown key")
}

func fetchKeys(address string) (map[string]*rsa.PublicKey, error) {
	client := http.Client{Timeout: 10 * time.Second}
	response, err := client.Get(address)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	var found struct {
		Keys []struct{ Kid, Kty, N, E string }
	}
	if err := json.NewDecoder(http.MaxBytesReader(nil, response.Body, 1<<20)).Decode(&found); err != nil {
		return nil, err
	}
	keys := map[string]*rsa.PublicKey{}
	for _, key := range found.Keys {
		n, errN := base64.RawURLEncoding.DecodeString(key.N)
		e, errE := base64.RawURLEncoding.DecodeString(key.E)
		if key.Kty != "RSA" || errors.Join(errN, errE) != nil {
			continue
		}
		keys[key.Kid] = &rsa.PublicKey{N: new(big.Int).SetBytes(n), E: int(new(big.Int).SetBytes(e).Int64())}
	}
	return keys, nil
}

// challenges make every token good for one use.
type challenges struct {
	sync.Mutex
	made map[string]time.Time
}

func (c *challenges) make() string {
	c.Lock()
	defer c.Unlock()
	for text, at := range c.made {
		if time.Since(at) > challengeLength {
			delete(c.made, text)
		}
	}
	if len(c.made) > 10_000 { // someone is only asking
		clear(c.made)
	}
	text := rand.Text()
	c.made[text] = time.Now()
	return text
}

func (c *challenges) use(text string) bool {
	c.Lock()
	defer c.Unlock()
	at, isKnown := c.made[text]
	delete(c.made, text)
	return isKnown && time.Since(at) < challengeLength
}

// nonceFor ties a token to the server the app is talking to. Another server that
// someone signs in to could not use it here.
func nonceFor(host, challenge string) string {
	sum := sha256.Sum256([]byte(strings.ToLower(host) + "|" + challenge))
	return hex.EncodeToString(sum[:])
}

func (l *Library) identify(r *http.Request) (identity, error) {
	name := r.PostFormValue("provider")
	provider := providers[name]
	if provider == nil || len(provider.audience) == 0 {
		return identity{}, errBadIdentity
	}
	challenge := r.PostFormValue("challenge")
	if !l.challenges.use(challenge) {
		return identity{}, errBadIdentity
	}
	hosts, err := l.ownHosts(r)
	if err != nil {
		return identity{}, err
	}
	var found identity
	for _, host := range hosts {
		found, err = provider.verify(r.PostFormValue("token"), nonceFor(host, challenge))
		if err == nil {
			break
		}
	}
	if err != nil {
		log.Printf("%s account not accepted: %v", provider.Name, err)
		return identity{}, errBadIdentity
	}
	found.provider = name
	return found, nil
}

// ownHosts also has the public one, because some proxies hide what the app connected to.
func (l *Library) ownHosts(r *http.Request) ([]string, error) {
	hosts := []string{r.Host}
	address, err := l.PublicAddress()
	if public, parseErr := url.Parse(address); parseErr == nil && public.Host != "" {
		hosts = append(hosts, public.Host)
	}
	return hosts, err
}

func (l *Library) userLinkedTo(who identity) (User, error) {
	var id int64
	err := l.db.QueryRow(`SELECT COALESCE(max(user_id), 0) FROM linked_accounts WHERE provider = ? AND subject = ?`, who.provider, who.subject).Scan(&id)
	if err != nil {
		return User{}, err
	}
	if id == 0 {
		return User{}, errNotLinked
	}
	return l.userByID(id)
}

func (a Account) Link(who identity) error {
	owner, err := a.userLinkedTo(who)
	if err == nil && owner.ID != a.User.ID {
		return errLinkedOther
	}
	if err != nil && !errors.Is(err, errNotLinked) {
		return err
	}
	_, err = a.db.Exec(`INSERT INTO linked_accounts (provider, subject, user_id, email) VALUES (?, ?, ?, ?)
		ON CONFLICT (user_id, provider) DO UPDATE SET subject = excluded.subject, email = excluded.email`,
		who.provider, who.subject, a.User.ID, who.email)
	return err
}

func (a Account) LinkedAccounts() ([]LinkedAccount, error) {
	rows, err := a.db.Query(`SELECT provider, email FROM linked_accounts WHERE user_id = ? ORDER BY provider`, a.User.ID)
	if err != nil {
		return nil, err
	}
	return collect(rows, func(row scanner) (linked LinkedAccount, err error) {
		err = row.Scan(&linked.Provider, &linked.Email)
		linked.Name = providers[linked.Provider].Name
		return linked, err
	})
}

func (a Account) Unlink(provider string) error {
	hasPassword, err := a.hasPassword(a.User.ID)
	if err != nil {
		return err
	}
	if !hasPassword {
		return errOnlyWayIn
	}
	_, err = a.db.Exec(`DELETE FROM linked_accounts WHERE user_id = ? AND provider = ?`, a.User.ID, provider)
	return err
}

func (a API) challenge(w http.ResponseWriter, _ *http.Request) {
	respond(w, http.StatusOK, map[string]string{"challenge": a.library.challenges.make()}, nil)
}

// signInLinked signs in a phone with a linked account. With the setup code, a new server becomes theirs.
func (a API) signInLinked(w http.ResponseWriter, r *http.Request) {
	isNew, err := a.library.NeedsSetup()
	if err == nil && isNew { // before the account, which is only good for one try
		err = a.library.checkSetupCode(visitor(r), r.PostFormValue("code"))
	}
	if err != nil {
		fail(w, err)
		return
	}
	who, err := a.library.identify(r)
	if err != nil {
		fail(w, err)
		return
	}
	user, err := a.library.userLinkedTo(who)
	if isNew && errors.Is(err, errNotLinked) {
		user, err = a.library.becomeOwner(r.PostFormValue("name"), who)
	}
	if invite := r.PostFormValue("invite"); invite != "" && errors.Is(err, errNotLinked) {
		user, err = a.library.joinLinked(invite, r.PostFormValue("name"), who)
	}
	if err != nil {
		fail(w, err)
		return
	}
	a.welcomeApp(w, user, r.PostFormValue("device"))
}

func (l *Library) becomeOwner(name string, who identity) (User, error) {
	if !isValidName(strings.TrimSpace(name)) {
		name = "Me"
	}
	owner, err := l.setUpWithoutPassword(name)
	if err != nil {
		return User{}, err
	}
	return owner, Account{Library: l, User: owner}.Link(who)
}

// joinLinked accepts an invite for someone who will sign in with a linked account.
func (l *Library) joinLinked(invite, name string, who identity) (User, error) {
	user, err := l.AcceptInvite(invite, name, rand.Text())
	if err != nil {
		return User{}, err
	}
	return user, errors.Join(l.hasNoPassword(user.ID), Account{Library: l, User: user}.Link(who))
}

// setUpWithoutPassword is for an owner who signs in another way. They can choose a password later.
func (l *Library) setUpWithoutPassword(name string) (User, error) {
	owner, err := l.SetUp(name, rand.Text())
	if err != nil {
		return User{}, err
	}
	return owner, l.hasNoPassword(owner.ID)
}

func (a API) link(w http.ResponseWriter, r *http.Request) {
	who, err := a.library.identify(r)
	if err == nil {
		err = me(r).Link(who)
	}
	finish(w, err)
}

func (a API) unlink(w http.ResponseWriter, r *http.Request) {
	finish(w, me(r).Unlink(r.PathValue("provider")))
}
