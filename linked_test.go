package main

import (
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

const host = "photos.example.com"

// pretendApple signs who someone is, like the real one.
type pretendApple struct{ key *rsa.PrivateKey }

func newPretendApple(t *testing.T) pretendApple {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		encode := base64.RawURLEncoding.EncodeToString
		json.NewEncoder(w).Encode(map[string]any{"keys": []map[string]string{
			{"kid": "k1", "kty": "RSA", "n": encode(key.N.Bytes()), "e": encode(big.NewInt(int64(key.E)).Bytes())}}})
	}))
	t.Cleanup(server.Close)
	real := providers["apple"].keysAt
	providers["apple"].keysAt = server.URL
	t.Cleanup(func() { providers["apple"].keysAt = real })
	return pretendApple{key}
}

func (p pretendApple) token(person, nonce string, changes map[string]any) string {
	claims := jwt.MapClaims{"iss": "https://appleid.apple.com", "aud": "homelab.phototin.app", "sub": person, "email": person + "@example.com",
		"nonce": nonce, "exp": time.Now().Add(5 * time.Minute).Unix()}
	for name, value := range changes {
		claims[name] = value
	}
	token := jwt.NewWithClaims(jwt.SigningMethodRS256, claims)
	token.Header["kid"] = "k1"
	text, _ := token.SignedString(p.key)
	return text
}

func TestLinkedAccounts(t *testing.T) {
	apple := newPretendApple(t)
	library, err := OpenLibrary(t.TempDir(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	handler := NewHandler(library, NewChecker(library))
	post := func(path, session string, form url.Values) *httptest.ResponseRecorder {
		request := httptest.NewRequest("POST", "https://"+host+path, strings.NewReader(form.Encode()))
		request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if session != "" {
			request.AddCookie(&http.Cookie{Name: cookieName, Value: session})
		}
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, request)
		return recorder
	}
	challenge := func() string {
		var answer struct{ Challenge string }
		json.NewDecoder(post("/api/linked/challenge", "", nil).Body).Decode(&answer)
		return answer.Challenge
	}
	signIn := func(person string, more url.Values, changes map[string]any) *httptest.ResponseRecorder {
		text := challenge()
		form := url.Values{"provider": {"apple"}, "challenge": {text}, "token": {apple.token(person, nonceFor(host, text), changes)}, "device": {"iPhone"}}
		for name, values := range more {
			form[name] = values
		}
		return post("/api/linked/sign-in", "", form)
	}
	code, err := library.SetupCode()
	if err != nil {
		t.Fatal(err)
	}

	// A new server, and someone else who is on the same Wi-Fi.
	expect(t, signIn("mallory", nil, nil), http.StatusForbidden)
	expect(t, signIn("mallory", url.Values{"code": {"AAAA-AAAA"}}, nil), http.StatusForbidden)
	expect(t, post("/api/setup", "", url.Values{"name": {"Mallory"}, "password": {testPassword}}), http.StatusForbidden)
	expect(t, signIn("alex", url.Values{"code": {strings.ToLower(strings.ReplaceAll(code, "-", " "))}, "name": {"Alex"}}, nil), http.StatusCreated)
	expect(t, signIn("mallory", url.Values{"code": {code}}, nil), http.StatusConflict)

	// Alex's next phone.
	response := signIn("alex", nil, nil)
	expect(t, response, http.StatusCreated)
	var phone struct{ Name, Session string }
	json.NewDecoder(response.Body).Decode(&phone)
	owner, err := library.accountFor(phone.Session)
	if err != nil || phone.Name != "Alex" || !owner.User.IsAdmin {
		t.Fatalf("got %+v, %+v (%v)", phone, owner.User, err)
	}

	for name, changes := range map[string]map[string]any{
		"another app":     {"aud": "com.example.other"},
		"another company": {"iss": "https://example.com"},
		"too old":         {"exp": time.Now().Add(-time.Hour).Unix()},
		"another server":  {"nonce": nonceFor("evil.example.com", "x")},
		"no nonce":        {"nonce": ""},
	} {
		if response := signIn("alex", nil, changes); response.Code != http.StatusForbidden {
			t.Errorf("%s: got %d", name, response.Code)
		}
	}
	text := challenge()
	form := url.Values{"provider": {"apple"}, "challenge": {text}, "token": {newPretendAppleKey(t).token("alex", nonceFor(host, text), nil)}}
	expect(t, post("/api/linked/sign-in", "", form), http.StatusForbidden) // signed by a forger
	text = challenge()
	form = url.Values{"provider": {"apple"}, "challenge": {text}, "token": {apple.token("alex", nonceFor(host, text), nil)}, "device": {"iPhone"}}
	expect(t, post("/api/linked/sign-in", "", form), http.StatusCreated)
	expect(t, post("/api/linked/sign-in", "", form), http.StatusForbidden) // the same one again
	form.Set("provider", "google")
	expect(t, post("/api/linked/sign-in", "", form), http.StatusForbidden) // not registered there yet

	// Someone is invited, and never needs a password here.
	_, invite, err := owner.createTicket(inviteTicket, inviteTime, nil)
	if err != nil {
		t.Fatal(err)
	}
	expect(t, signIn("kim", url.Values{"invite": {"WRONG"}, "name": {"Kim"}}, nil), http.StatusGone)
	expect(t, signIn("kim", url.Values{"invite": {invite}, "name": {"Kim"}}, nil), http.StatusCreated)
	expect(t, signIn("kim", nil, nil), http.StatusCreated)
	expect(t, signIn("lee", url.Values{"invite": {invite}, "name": {"Lee"}}, nil), http.StatusGone)
	kim, err := library.userByName("Kim")
	if hasPassword, _ := library.hasPassword(kim.ID); err != nil || hasPassword || kim.IsAdmin {
		t.Errorf("got %+v (%v)", kim, err)
	}
	if err := library.SetPassword(kim.ID, testPassword); err != nil {
		t.Fatal(err)
	}
	if hasPassword, _ := library.hasPassword(owner.User.ID); hasPassword {
		t.Error("Kim's password counted for Alex")
	}

	// Someone who already has a password links an account.
	if err := owner.Unlink("apple"); !errors.Is(err, errOnlyWayIn) {
		t.Errorf("locked out: %v", err)
	}
	sam, err := library.AddUser("Sam", testPassword)
	if err != nil {
		t.Fatal(err)
	}
	library.saveSession("sams", sam.ID, "", false)
	expect(t, signIn("sam", nil, nil), http.StatusConflict)
	link := func(person string) *httptest.ResponseRecorder {
		text := challenge()
		return post("/api/linked", "sams", url.Values{"provider": {"apple"}, "challenge": {text}, "token": {apple.token(person, nonceFor(host, text), nil)}})
	}
	expect(t, link("alex"), http.StatusConflict)
	expect(t, link("sam"), http.StatusNoContent)
	expect(t, signIn("sam", nil, nil), http.StatusCreated)
	account := Account{Library: library, User: sam}
	if security, err := account.Security(); err != nil || len(security.Linked) != 1 || security.Linked[0].Email != "sam@example.com" {
		t.Errorf("got %+v (%v)", security, err)
	}
	if err := account.Unlink("apple"); err != nil {
		t.Fatal(err)
	}
	expect(t, signIn("sam", nil, nil), http.StatusConflict)
}

func newPretendAppleKey(t *testing.T) pretendApple {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	return pretendApple{key}
}

func TestSetupCode(t *testing.T) {
	t.Parallel()
	library, err := OpenLibrary(t.TempDir(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	handler := NewHandler(library, NewChecker(library))
	setUp := func(code string) int {
		request := httptest.NewRequest("POST", "/api/setup", strings.NewReader(url.Values{"name": {"Alex"}, "password": {testPassword}, "code": {code}}.Encode()))
		request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, request)
		io.Copy(io.Discard, recorder.Body)
		return recorder.Code
	}
	code, _ := library.SetupCode()
	if again, _ := library.SetupCode(); again != code || len(code) != 9 {
		t.Errorf("the code changed from %q to %q", code, again)
	}
	for range maxWrongPasswords {
		if got := setUp("WRONG"); got != http.StatusForbidden {
			t.Fatalf("got %d", got)
		}
	}
	if got := setUp(code); got != http.StatusTooManyRequests {
		t.Errorf("guessing went on: %d", got)
	}
	library.passwordGuesses.clear("192.0.2.1")
	if got := setUp(strings.NewReplacer("O", "0", "I", "1", "-", "").Replace(code)); got != http.StatusNoContent {
		t.Errorf("the right code gave %d", got)
	}
	if hasPassword, _ := library.hasPassword(1); !hasPassword {
		t.Error("a chosen password was forgotten")
	}
	if left, _ := library.setting("setup_code"); left != "" {
		t.Error("the code still works")
	}
}
