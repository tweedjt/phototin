package main

import (
	"crypto/rand"
	"crypto/subtle"
	"errors"
	"fmt"
	"log"
	"strings"
	"unicode"
)

var ErrWrongSetupCode = errors.New("that is not the setup code. It is in PhotoTin's log on your server")

// SetupCode proves that someone runs this server, before they become its admin. It is only
// shown in the log, and stays the same until it is used.
func (l *Library) SetupCode() (string, error) {
	code, err := l.setting("setup_code")
	if err != nil || code != "" {
		return code, err
	}
	letters := rand.Text()
	code = letters[:4] + "-" + letters[4:8]
	return code, l.set("setup_code", code)
}

func (l *Library) announceSetupCode() error {
	needsSetup, err := l.NeedsSetup()
	if err != nil || !needsSetup {
		return err
	}
	code, err := l.SetupCode()
	log.Printf("This PhotoTin has no owner yet. Open it, and enter this setup code: %s", code)
	return err
}

func setupCodeCommand(library *Library) error {
	needsSetup, err := library.NeedsSetup()
	if err != nil {
		return err
	}
	if !needsSetup {
		return ErrSetupDone
	}
	code, err := library.SetupCode()
	fmt.Println(code)
	return err
}

func (l *Library) checkSetupCode(who, typed string) error {
	needsSetup, err := l.NeedsSetup()
	if err != nil {
		return err
	}
	if !needsSetup {
		return ErrSetupDone
	}
	if !l.passwordGuesses.allow(who) {
		return ErrTooManyPasswords
	}
	code, err := l.SetupCode()
	if err != nil {
		return err
	}
	if subtle.ConstantTimeCompare([]byte(plainCode(typed)), []byte(plainCode(code))) != 1 {
		return ErrWrongSetupCode
	}
	l.passwordGuesses.forgive(who)
	return nil
}

// plainCode forgives lower case, spaces and a missing dash. Codes have no 0 or 1, so those were meant as letters.
func plainCode(text string) string {
	text = strings.NewReplacer("0", "O", "1", "I").Replace(text)
	return strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return unicode.ToUpper(r)
		}
		return -1
	}, text)
}

func (l *Library) forgetSetupCode() error {
	_, err := l.db.Exec(`DELETE FROM settings WHERE key = 'setup_code'`)
	return err
}
