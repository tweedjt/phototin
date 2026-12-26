# The server

One Go program that serves the pages in `web/`. It keeps the photos as files, and everything else in SQLite.

| About | Files |
|---|---|
| Starting, the database and the API | `main.go`, `store.go`, `http.go`, `setup.go`, `limits.go` |
| People and signing in | `auth.go`, `users.go`, `sessions.go`, `passkeys.go`, `twofactor.go`, `linked.go`, `tickets.go`, `setupcode.go` |
| Photos and albums | `library.go`, `media.go`, `albums.go`, `edit.go`, `share.go`, `download.go`, `filter.go`, `memories.go`, `recap.go` |
| Importing and exporting | `importer.go`, `takeout.go`, `archives.go`, `export.go` |
| Places, search and faces | `places.go`, `look.go`, `read.go`, `faces.go`, `similar.go`, `models/` |
| Keeping photos safe | `checker.go`, `copier.go`, `backups.go`, `cloud.go`, `bringback.go`, `status.go` |

Run the tests with `docker build --target test .` in the folder above.
