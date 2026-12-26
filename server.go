//go:build server

package main

import "net/http"

// Docker builds with the tag "server". The apps have their own versions of these, because a phone doesn't have room
// for every original. A server does, so here there is little to do.

func (l *Library) original(a Asset) (string, error) { return l.OriginalPath(a), nil }

func (l *Library) previewFromCloud(Asset, string, string) bool { return false }

func (l *Library) sendPreviews(*Cloud, Asset) error { return nil }

func (l *Library) isInCloud(string) (bool, error) { return true, nil }

func (l *Library) keepInCloud(Asset) error { return nil }

func (l *Library) tidyPhone() error { return nil }

func (l *Library) useThisPhone(bool) (*Cloud, error) { return l.cloud() }

func (l *Library) signOutPhone(error) error { return nil }

func (a API) finishBackup(w http.ResponseWriter, _ *http.Request) { finish(w, nil) }
