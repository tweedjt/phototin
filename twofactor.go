package main

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"encoding/base32"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"rsc.io/qr"
)

const (
	codePeriod        = 30 // seconds
	recoveryCodeCount = 8
	maxWrongCodes     = 5
)

var (
	ErrNeedsCode    = errors.New("enter the code from your passwords app")
	ErrWrongCode    = errors.New("that code is not right, or was already used")
	ErrTooManyCodes = errors.New("too many wrong codes, try again in 15 minutes")
	base32Secret    = base32.StdEncoding.WithPadding(base32.NoPadding)
)

// checkCode passes when the user has no second step, or the code is right.
// Each code works once, and so does each recovery code.
func (l *Library) checkCode(userID int64, code string) error {
	var secret *string
	if err := l.db.QueryRow(`SELECT totp_secret FROM users WHERE id = ?`, userID).Scan(&secret); err != nil {
		return err
	}
	if secret == nil {
		return nil
	}
	code = strings.ToUpper(strings.NewReplacer(" ", "", "-", "").Replace(code))
	if code == "" {
		return ErrNeedsCode
	}
	who := strconv.FormatInt(userID, 10)
	if !l.codeGuesses.allow(who) {
		return ErrTooManyCodes
	}

	err := l.useCode(userID, *secret, code)
	if errors.Is(err, ErrNotFound) {
		err = changedOne(l.db.Exec(`DELETE FROM recovery_codes WHERE user_id = ? AND hash = ?`, userID, hashSecret(code)))
	}
	if errors.Is(err, ErrNotFound) {
		return ErrWrongCode
	}
	if err == nil {
		l.codeGuesses.clear(who)
	}
	return err
}

// useCode allows for clocks being one step apart, and never accepts a step twice.
func (l *Library) useCode(userID int64, secret, code string) error {
	now := time.Now().Unix() / codePeriod
	for step := now - 1; step <= now+1; step++ {
		if hmac.Equal([]byte(totpCode(secret, step)), []byte(code)) {
			return changedOne(l.db.Exec(`UPDATE users SET totp_last_step = ?
				WHERE id = ? AND totp_last_step < ?`, step, userID, step))
		}
	}
	return ErrNotFound
}

// totpCode follows RFC 6238, with the settings every passwords app expects.
func totpCode(secret string, step int64) string {
	key, _ := base32Secret.DecodeString(secret)
	mac := hmac.New(sha1.New, key)
	binary.Write(mac, binary.BigEndian, step)
	sum := mac.Sum(nil)
	offset := sum[len(sum)-1] & 0xf
	number := binary.BigEndian.Uint32(sum[offset:]) & 0x7fffffff
	return fmt.Sprintf("%06d", number%1_000_000)
}

type CodeSetup struct {
	Secret string `json:"secret"`
	Link   string `json:"link"`
	QR     string `json:"qr"`
}

// StartCodes prepares a secret that takes effect once a code confirms it.
func (a Account) StartCodes() (CodeSetup, error) {
	random := make([]byte, 20)
	rand.Read(random)
	secret := base32Secret.EncodeToString(random)
	_, err := a.db.Exec(`UPDATE users SET totp_pending = ? WHERE id = ?`, secret, a.User.ID)
	if err != nil {
		return CodeSetup{}, err
	}

	label := url.PathEscape("PhotoTin:" + a.User.Name)
	link := fmt.Sprintf("otpauth://totp/%s?secret=%s&issuer=PhotoTin", label, secret)
	image, err := qr.Encode(link, qr.M)
	if err != nil {
		return CodeSetup{}, err
	}
	return CodeSetup{secret, link, "data:image/png;base64," + base64.StdEncoding.EncodeToString(image.PNG())}, nil
}

// ConfirmCodes turns codes on and returns new recovery codes, shown only once.
func (a Account) ConfirmCodes(code string) ([]string, error) {
	var pending *string
	if err := a.db.QueryRow(`SELECT totp_pending FROM users WHERE id = ?`, a.User.ID).Scan(&pending); err != nil {
		return nil, err
	}
	if pending == nil {
		return nil, ErrNotFound
	}
	err := a.useCode(a.User.ID, *pending, strings.ReplaceAll(code, " ", ""))
	if errors.Is(err, ErrNotFound) {
		return nil, ErrWrongCode
	}
	if err != nil {
		return nil, err
	}

	tx, err := a.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`DELETE FROM recovery_codes WHERE user_id = ?`, a.User.ID); err != nil {
		return nil, err
	}
	codes := make([]string, recoveryCodeCount)
	for i := range codes {
		random := rand.Text()[:10]
		codes[i] = random[:5] + "-" + random[5:]
		if _, err := tx.Exec(`INSERT INTO recovery_codes VALUES (?, ?)`, a.User.ID, hashSecret(random)); err != nil {
			return nil, err
		}
	}
	_, err = tx.Exec(`UPDATE users SET totp_secret = totp_pending, totp_pending = NULL WHERE id = ?`, a.User.ID)
	if err != nil {
		return nil, err
	}
	return codes, tx.Commit()
}

func (l *Library) removeCodes(userID int64) error {
	_, err := l.db.Exec(`UPDATE users SET totp_secret = NULL, totp_pending = NULL WHERE id = ?`, userID)
	if err != nil {
		return err
	}
	_, err = l.db.Exec(`DELETE FROM recovery_codes WHERE user_id = ?`, userID)
	return err
}

type Security struct {
	HasCodes          bool            `json:"hasCodes"`
	RecoveryCodesLeft int             `json:"recoveryCodesLeft"`
	Passkeys          []Passkey       `json:"passkeys"`
	Linked            []LinkedAccount `json:"linked"`
}

func (a Account) Security() (Security, error) {
	var security Security
	err := a.db.QueryRow(`SELECT totp_secret IS NOT NULL,
		(SELECT count(*) FROM recovery_codes WHERE user_id = users.id) FROM users WHERE id = ?`, a.User.ID).
		Scan(&security.HasCodes, &security.RecoveryCodesLeft)
	if err != nil {
		return security, err
	}
	security.Passkeys, err = a.Passkeys()
	if err != nil {
		return security, err
	}
	security.Linked, err = a.LinkedAccounts()
	return security, err
}

func (a API) security(w http.ResponseWriter, r *http.Request) {
	security, err := me(r).Security()
	respond(w, http.StatusOK, security, err)
}

func (a API) startCodes(w http.ResponseWriter, r *http.Request) {
	setup, err := me(r).StartCodes()
	respond(w, http.StatusOK, setup, err)
}

func (a API) confirmCodes(w http.ResponseWriter, r *http.Request) {
	codes, err := me(r).ConfirmCodes(r.PostFormValue("code"))
	respond(w, http.StatusOK, codes, err)
}

func (a API) removeCodes(w http.ResponseWriter, r *http.Request) {
	finish(w, a.library.removeCodes(me(r).User.ID))
}
