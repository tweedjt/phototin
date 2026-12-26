package main

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestHidden(t *testing.T) {
	t.Parallel()
	library, handler := newServer(t)
	send := browser(t, library, handler)
	sam, asSam := family(t, library, handler)
	yearAgo := time.Now().AddDate(-1, 0, 0).Format("2006:01:02 12:00:00")
	photo := uploadAsset(t, handler, makeMedia(t, "secret.jpg", "-Model=Secret", "-DateTimeOriginal="+yearAgo,
		"-GPSLatitude=39.7", "-GPSLatitudeRef=N", "-GPSLongitude=105", "-GPSLongitudeRef=W"))
	path := "/api/assets/" + photo.ID
	expect(t, call(handler, "POST", "/api/albums", strings.NewReader(`{"name":"Trip"}`)), http.StatusCreated)
	expect(t, call(handler, "PUT", "/api/albums/1/assets/"+photo.ID, nil), http.StatusNoContent)
	expect(t, call(handler, "PUT", "/api/albums/1/people", strings.NewReader(`{"ids":[2]}`)), http.StatusNoContent)
	share, err := alex(library).CreateShare("", []string{photo.ID}, 1)
	if err != nil {
		t.Fatal(err)
	}
	today := time.Now().Format(time.DateOnly)
	places := []string{"/api/months", "/api/assets", "/api/assets?view=trash", "/api/assets?album=1", "/api/assets?search=secret", "/api/albums", "/api/map",
		"/api/suggestions", "/api/memories?today=" + today, "/api/widget?today=" + today, "/shared/" + share.Token}
	shownIn := func() (found []string) {
		for _, place := range places {
			body := send("GET", place, "", true).Body.String()
			if strings.Contains(body, photo.ID) || strings.Contains(body, "Secret") || strings.Contains(body, yearAgo[:4]+"-") && !strings.HasPrefix(place, "/shared") {
				found = append(found, place)
			}
		}
		return found
	}
	if found := shownIn(); len(found) != len(places)-1 { // all but the trash
		t.Fatalf("the test looks in the wrong places, it was only in %v", found)
	}

	expect(t, asSam("PATCH", path, `{"hidden":true}`), http.StatusNotFound)
	expect(t, asSam("GET", path, ""), http.StatusOK)
	expect(t, call(handler, "PATCH", path, strings.NewReader(`{"hidden":true}`)), http.StatusOK)
	if found := shownIn(); found != nil {
		t.Errorf("hidden, but still in %v", found)
	}
	expect(t, asSam("GET", path, ""), http.StatusNotFound)
	expect(t, call(handler, "GET", "/shared/"+share.Token+"/"+photo.ID+"/view", nil), http.StatusNotFound)

	hidden := func() string { return send("GET", "/api/assets?view=hidden", "", true).Body.String() }
	expect(t, send("GET", "/api/assets?view=hidden", "", true), http.StatusLocked)
	expect(t, send("GET", "/api/months?view=hidden", "", true), http.StatusLocked)
	expect(t, send("POST", "/api/hidden", "current=wrong", true), http.StatusForbidden)
	expect(t, send("GET", "/api/assets?view=hidden", "", true), http.StatusLocked)
	expect(t, send("POST", "/api/hidden", "current="+url.QueryEscape(testPassword), true), http.StatusNoContent)
	if !strings.Contains(hidden(), photo.ID) {
		t.Error("not in Hidden")
	}
	expect(t, call(handler, "GET", "/api/assets?view=hidden", nil), http.StatusLocked) // another device
	if seen, _ := (Account{Library: library, User: sam, session: hashSecret("browser")}).List(Filter{View: "hidden", Album: 1}); len(seen) != 0 {
		t.Error("hidden photos of someone else are in a shared album")
	}

	expect(t, send("DELETE", "/api/hidden", "", true), http.StatusNoContent)
	expect(t, send("GET", "/api/assets?view=hidden", "", true), http.StatusLocked)
	expect(t, call(handler, "PATCH", path, strings.NewReader(`{"trashed":true}`)), http.StatusOK)
	trash := func() string { return send("GET", "/api/assets?view=trash", "", true).Body.String() }
	if strings.Contains(trash(), photo.ID) {
		t.Error("the trash shows a hidden photo")
	}
	library.hidden.open(hashSecret("browser"))
	if !strings.Contains(trash(), photo.ID) {
		t.Error("a hidden photo can't be restored")
	}
	library.hidden.until[hashSecret("browser")] = time.Now().Add(-time.Second)
	expect(t, send("GET", "/api/assets?view=hidden", "", true), http.StatusLocked)

	expect(t, call(handler, "PATCH", path, strings.NewReader(`{"trashed":false,"hidden":false}`)), http.StatusOK)
	if found := shownIn(); len(found) != len(places)-1 {
		t.Errorf("shown again, but only in %v", found)
	}
}

func TestPhoneOpensHidden(t *testing.T) {
	t.Parallel()
	library, handler := newServer(t)
	key, session, err := library.startPhone(1, "Alex's iPhone")
	if err != nil {
		t.Fatal(err)
	}
	expect(t, call(handler, "POST", "/api/hidden/phone", nil), http.StatusNotFound) // the key of a Shortcut
	ask := func(method, path, secret string) int {
		return callAs(handler, secret, method, path)
	}
	if status := ask("POST", "/api/hidden/phone", session); status != http.StatusNotFound {
		t.Errorf("the pages opened it by themselves: %d", status)
	}
	if status := ask("GET", "/api/assets?view=hidden", session); status != http.StatusLocked {
		t.Errorf("not locked: %d", status)
	}
	if status := ask("POST", "/api/hidden/phone", key); status != http.StatusNoContent {
		t.Errorf("the app could not open it: %d", status)
	}
	if status := ask("GET", "/api/assets?view=hidden", session); status != http.StatusOK {
		t.Errorf("not open: %d", status)
	}
}

func callAs(handler http.Handler, secret, method, path string) int {
	request := httptest.NewRequest(method, path, nil)
	request.Header.Set("Authorization", "Bearer "+secret)
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	return recorder.Code
}
