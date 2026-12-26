package main

import (
	"cmp"
	"crypto/hmac"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

const (
	minPasswordLength = 12
	maxNameLength     = 40
	passwordRounds    = 600_000
)

var (
	ErrHasPassword   = errors.New("you already have a password. Change it with the current one")
	ErrNeedsPassword = errors.New("choose a password first")
	ErrBadLogin      = errors.New("that name and password do not match")
	ErrBadAccount    = fmt.Errorf("an account needs a name and a password of at least %d characters", minPasswordLength)
	ErrBadName       = fmt.Errorf("a name needs 1 to %d characters", maxNameLength)
	ErrUserExists    = errors.New("there is already an account with that name")
	ErrOwnAccount    = errors.New("you cannot delete your own account")
	ErrSetupDone     = errors.New("phototin is already set up")
)

var notInFolder = regexp.MustCompile(`[^a-z0-9]+`)

// User is a person with their own library. The first one keeps it at the top of
// the photo folder, so a single-person setup is just photos/<year>.
type User struct {
	ID      int64  `json:"id"`
	Name    string `json:"name"`
	IsAdmin bool   `json:"isAdmin"`
	Folder  string `json:"-"`
}

// Account is the library as one user may see and change it. ViaKey means the
// request came with an upload key, which cannot change how people sign in.
type Account struct {
	*Library
	User
	ViaKey  bool
	session string // which sign-in this is
}

func (l *Library) Users() ([]User, error) {
	rows, err := l.db.Query(`SELECT id, name, is_admin, folder FROM users ORDER BY id`)
	if err != nil {
		return nil, err
	}
	return collect(rows, func(row scanner) (u User, err error) {
		err = row.Scan(&u.ID, &u.Name, &u.IsAdmin, &u.Folder)
		return u, err
	})
}

func (l *Library) NeedsSetup() (bool, error) {
	users, err := l.Users()
	return len(users) == 0, err
}

// SetUp creates the first account, which owns anything stored before accounts existed.
func (l *Library) SetUp(name, password string) (User, error) {
	user, err := l.createUser(name, password, true)
	if err != nil {
		return user, err
	}
	return user, l.forgetSetupCode()
}

func (l *Library) AddUser(name, password string) (User, error) {
	return l.createUser(name, password, false)
}

func (l *Library) createUser(name, password string, isFirst bool) (User, error) {
	name = strings.TrimSpace(name)
	if !isValidName(name) || len(password) < minPasswordLength {
		return User{}, ErrBadAccount
	}
	hash := hashPassword(password)

	l.mu.Lock()
	defer l.mu.Unlock()
	users, err := l.Users()
	if err != nil {
		return User{}, err
	}
	if isFirst && len(users) > 0 {
		return User{}, ErrSetupDone
	}

	user := User{Name: name, IsAdmin: isFirst}
	if !isFirst {
		user.Folder = l.unusedFolder(name)
	}
	result, err := l.db.Exec(`INSERT INTO users (name, password, is_admin, folder)
		VALUES (?, ?, ?, ?) ON CONFLICT DO NOTHING`, user.Name, hash, user.IsAdmin, user.Folder)
	if err != nil {
		return User{}, err
	}
	if added, _ := result.RowsAffected(); added == 0 {
		return User{}, ErrUserExists
	}
	user.ID, err = result.LastInsertId()
	return user, errors.Join(err, os.MkdirAll(l.importsFolder(user), 0o755))
}

func isValidName(name string) bool {
	return name != "" && utf8.RuneCountInString(name) <= maxNameLength
}

// Rename changes how a user signs in and is shown. Their folder stays where it is.
func (a Account) Rename(name string) error {
	name = strings.TrimSpace(name)
	if !isValidName(name) {
		return ErrBadName
	}
	existing, err := a.userByName(name)
	if err == nil && existing.ID != a.User.ID {
		return ErrUserExists
	}
	if err != nil && !errors.Is(err, ErrNotFound) {
		return err
	}
	return changedOne(a.db.Exec(`UPDATE users SET name = ? WHERE id = ?`, name, a.User.ID))
}

// unusedFolder never returns an existing folder, which may hold a deleted user's photos.
func (l *Library) unusedFolder(name string) string {
	base := cmp.Or(strings.Trim(notInFolder.ReplaceAllString(strings.ToLower(name), "-"), "-"), "user")
	folder := filepath.Join("users", base)
	for n := 2; l.folderExists(folder); n++ {
		folder = filepath.Join("users", fmt.Sprintf("%s-%d", base, n))
	}
	return folder
}

func (l *Library) folderExists(folder string) bool {
	_, err := os.Stat(filepath.Join(l.photos, folder))
	return err == nil
}

func (l *Library) importsFolder(user User) string {
	return filepath.Join(l.photos, user.Folder, imports)
}

// DeleteUser forgets a user and everything known about their photos. The files stay on disk.
func (a Account) DeleteUser(id int64) error {
	if id == a.User.ID {
		return ErrOwnAccount
	}
	a.mu.Lock()
	defer a.mu.Unlock()

	tx, err := a.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, statement := range []string{
		`DELETE FROM assets WHERE owner_id = ?`,
		`DELETE FROM albums WHERE owner_id = ?`,
		`DELETE FROM shares WHERE owner_id = ?`,
		`DELETE FROM users WHERE id = ?`,
	} {
		if _, err := tx.Exec(statement, id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// LogIn checks the password, then the second step for those who use one.
func (l *Library) LogIn(name, password, code string) (User, error) {
	user, err := l.checkPassword(name, password)
	if err != nil {
		return User{}, err
	}
	return user, l.checkCode(user.ID, code)
}

func (l *Library) checkPassword(name, password string) (User, error) {
	l.logins <- struct{}{}
	defer func() { <-l.logins }()

	var user User
	var hash string
	err := l.db.QueryRow(`SELECT id, name, is_admin, folder, password FROM users WHERE name = ?`,
		strings.TrimSpace(name)).Scan(&user.ID, &user.Name, &user.IsAdmin, &user.Folder, &hash)
	if errors.Is(err, sql.ErrNoRows) {
		hashPassword(password) // takes as long as a real check, so names cannot be guessed
		return User{}, ErrBadLogin
	}
	if err != nil {
		return User{}, err
	}
	if !passwordMatches(password, hash) {
		return User{}, ErrBadLogin
	}
	return user, nil
}

// SetPassword also signs the user out everywhere. Upload keys keep working.
func (l *Library) SetPassword(userID int64, password string) error {
	if len(password) < minPasswordLength {
		return ErrBadAccount
	}
	result, err := l.db.Exec(`UPDATE users SET password = ? WHERE id = ?`, hashPassword(password), userID)
	if err != nil {
		return err
	}
	if changed, _ := result.RowsAffected(); changed == 0 {
		return ErrNotFound
	}
	if err := l.passwordWasChosen(userID); err != nil {
		return err
	}
	_, err = l.db.Exec(`DELETE FROM sessions WHERE user_id = ? AND NOT is_key`, userID)
	return err
}

// Some people never chose a password, because the app did, or because they sign in with a linked account.
// They are remembered under this name and their number. The first ones had the number as the value.
const noPassword = "no_password"

func (l *Library) hasNoPassword(userID int64) error {
	return l.set(noPassword+":"+strconv.FormatInt(userID, 10), "yes")
}

func (l *Library) hasPassword(userID int64) (hasPassword bool, err error) {
	err = l.db.QueryRow(`SELECT NOT EXISTS (SELECT 1 FROM settings WHERE key = ?1 AND value = ?2 OR key = ?1 || ':' || ?2)`,
		noPassword, strconv.FormatInt(userID, 10)).Scan(&hasPassword)
	return hasPassword, err
}

func (l *Library) passwordWasChosen(userID int64) error {
	_, err := l.db.Exec(`DELETE FROM settings WHERE key = ?1 AND value = ?2 OR key = ?1 || ':' || ?2`, noPassword, strconv.FormatInt(userID, 10))
	return err
}

// ChooseFirstPassword works once. Nobody is signed out, since nobody could have used the old one.
func (a Account) ChooseFirstPassword(name, password string) error {
	hasPassword, err := a.hasPassword(a.User.ID)
	if err != nil {
		return err
	}
	if hasPassword {
		return ErrHasPassword
	}
	if len(password) < minPasswordLength {
		return ErrBadAccount
	}
	if err := a.Rename(name); err != nil {
		return err
	}
	if _, err := a.db.Exec(`UPDATE users SET password = ? WHERE id = ?`, hashPassword(password), a.User.ID); err != nil {
		return err
	}
	return a.passwordWasChosen(a.User.ID)
}

// ResetSignIn is the way back in after a lost phone: a new password, without codes, passkeys or linked accounts.
func (l *Library) ResetSignIn(userID int64, password string) error {
	if err := l.SetPassword(userID, password); err != nil {
		return err
	}
	if err := l.removeCodes(userID); err != nil {
		return err
	}
	_, err := l.db.Exec(`DELETE FROM passkeys WHERE user_id = ?1; DELETE FROM linked_accounts WHERE user_id = ?1`, userID)
	return err
}

func (l *Library) userByID(id int64) (User, error) {
	return l.findUser(func(user User) bool { return user.ID == id })
}

func (l *Library) userByName(name string) (User, error) {
	return l.findUser(func(user User) bool { return strings.EqualFold(user.Name, name) })
}

func (l *Library) findUser(matches func(User) bool) (User, error) {
	users, err := l.Users()
	if err != nil {
		return User{}, err
	}
	index := slices.IndexFunc(users, matches)
	if index < 0 {
		return User{}, ErrNotFound
	}
	return users[index], nil
}

func hashPassword(password string) string {
	salt := rand.Text()
	return salt + "$" + derive(password, salt)
}

func passwordMatches(password, stored string) bool {
	salt, hash, _ := strings.Cut(stored, "$")
	return hmac.Equal([]byte(derive(password, salt)), []byte(hash))
}

func derive(password, salt string) string {
	key, err := pbkdf2.Key(sha256.New, password, []byte(salt), passwordRounds, 32)
	if err != nil {
		panic(err) // only for invalid lengths, which are fixed above
	}
	return hex.EncodeToString(key)
}
