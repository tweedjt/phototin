package main

import (
	"compress/gzip"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCompressing(t *testing.T) {
	t.Parallel()
	_, handler := newServer(t)
	photo := makeMedia(t, "photo.jpg")
	asset := uploadAsset(t, handler, photo)
	ask := func(path string, headers ...string) *httptest.ResponseRecorder {
		request := httptest.NewRequest("GET", path, nil)
		request.Header.Set("Authorization", "Bearer "+testKey)
		request.Header.Set("Accept-Encoding", "gzip")
		for i := 0; i < len(headers); i += 2 {
			request.Header.Set(headers[i], headers[i+1])
		}
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		return response
	}

	list := ask("/api/assets")
	reader, err := gzip.NewReader(list.Body)
	if err != nil || list.Header().Get("Content-Encoding") != "gzip" {
		t.Fatalf("a list is not compressed: %v (%v)", list.Header(), err)
	}
	var assets []Asset
	if err := json.NewDecoder(reader).Decode(&assets); err != nil || len(assets) != 1 {
		t.Errorf("got %d photos (%v)", len(assets), err)
	}
	original := ask("/api/assets/" + asset.ID + "/original")
	if original.Header().Get("Content-Encoding") != "" || original.Body.String() != string(photo) {
		t.Error("a photo was changed on the way")
	}
	if part := ask("/world.json", "Range", "bytes=0-9"); part.Code != http.StatusPartialContent || part.Body.Len() != 10 {
		t.Errorf("part of a file: %d, %d bytes", part.Code, part.Body.Len())
	}
	if missing := ask("/api/assets/unknown"); missing.Code != http.StatusNotFound || !strings.Contains(missing.Body.String(), "not found") {
		t.Errorf("an error is unreadable: %d %q", missing.Code, missing.Body)
	}

	page := ask("/app.js")
	tag := page.Header().Get("ETag")
	if again := ask("/app.js", "If-None-Match", tag); tag == "" || again.Code != http.StatusNotModified || again.Body.Len() != 0 {
		t.Errorf("sent again although nothing changed: %d", again.Code)
	}
}
