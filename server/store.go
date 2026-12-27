package main

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

var ErrNotFound = errors.New("not found")

// migrations run once each, in order. Only ever add to the end.
var migrations = []string{`
CREATE TABLE IF NOT EXISTS assets (
	id         TEXT PRIMARY KEY,
	name       TEXT NOT NULL,
	path       TEXT NOT NULL,
	mime       TEXT NOT NULL,
	size       INTEGER NOT NULL,
	taken_at   TEXT NOT NULL,
	duration   REAL NOT NULL DEFAULT 0,
	camera     TEXT NOT NULL DEFAULT '',
	latitude   REAL,
	longitude  REAL,
	favorite   INTEGER NOT NULL DEFAULT 0,
	trashed    INTEGER NOT NULL DEFAULT 0,
	created_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX IF NOT EXISTS assets_taken ON assets (trashed, taken_at DESC);

CREATE TABLE IF NOT EXISTS albums (
	id   INTEGER PRIMARY KEY,
	name TEXT NOT NULL UNIQUE
);
CREATE TABLE IF NOT EXISTS album_assets (
	album_id INTEGER NOT NULL REFERENCES albums ON DELETE CASCADE,
	asset_id TEXT NOT NULL REFERENCES assets ON DELETE CASCADE,
	PRIMARY KEY (album_id, asset_id)
) WITHOUT ROWID;
CREATE INDEX IF NOT EXISTS album_assets_asset ON album_assets (asset_id);

CREATE TABLE IF NOT EXISTS checks (
	asset_id   TEXT PRIMARY KEY REFERENCES assets ON DELETE CASCADE,
	checked_at TEXT NOT NULL,
	problem    TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS settings (
	key   TEXT PRIMARY KEY,
	value TEXT NOT NULL
);`,
	`ALTER TABLE assets ADD COLUMN place TEXT NOT NULL DEFAULT '';
	ALTER TABLE assets ADD COLUMN live_id TEXT;
	CREATE INDEX assets_live ON assets (live_id);`,
	`CREATE TABLE shares (
		token      TEXT PRIMARY KEY,
		name       TEXT NOT NULL,
		expires_at TEXT NOT NULL
	);
	CREATE TABLE share_assets (
		token    TEXT NOT NULL REFERENCES shares ON DELETE CASCADE,
		asset_id TEXT NOT NULL REFERENCES assets ON DELETE CASCADE,
		PRIMARY KEY (token, asset_id)
	) WITHOUT ROWID;
	CREATE INDEX share_assets_asset ON share_assets (asset_id);
	CREATE TABLE fingerprints (
		asset_id TEXT PRIMARY KEY REFERENCES assets ON DELETE CASCADE,
		value    BLOB NOT NULL,
		reviewed INTEGER NOT NULL DEFAULT 0
	);`,
	`ALTER TABLE assets ADD COLUMN edited INTEGER NOT NULL DEFAULT 0;
	ALTER TABLE assets ADD COLUMN original_taken_at TEXT;
	ALTER TABLE assets ADD COLUMN original_latitude REAL;
	ALTER TABLE assets ADD COLUMN original_longitude REAL;`,
	`CREATE TABLE users (
		id          INTEGER PRIMARY KEY AUTOINCREMENT,
		name        TEXT NOT NULL UNIQUE COLLATE NOCASE,
		password    TEXT NOT NULL,
		is_admin    INTEGER NOT NULL,
		folder      TEXT NOT NULL UNIQUE,
		last_upload TEXT
	);
	CREATE TABLE sessions (
		id         INTEGER PRIMARY KEY,
		hash       TEXT NOT NULL UNIQUE,
		user_id    INTEGER NOT NULL REFERENCES users ON DELETE CASCADE,
		label      TEXT NOT NULL,
		is_key     INTEGER NOT NULL,
		created_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP,
		used_at    TEXT
	);
	CREATE INDEX sessions_user ON sessions (user_id);

	ALTER TABLE assets ADD COLUMN owner_id INTEGER NOT NULL DEFAULT 1;
	ALTER TABLE assets ADD COLUMN hash TEXT NOT NULL DEFAULT '';
	UPDATE assets SET hash = id;
	CREATE UNIQUE INDEX assets_owner_hash ON assets (owner_id, hash);
	CREATE INDEX assets_owner_taken ON assets (owner_id, trashed, taken_at DESC);
	DROP INDEX assets_taken;
	ALTER TABLE shares ADD COLUMN owner_id INTEGER NOT NULL DEFAULT 1;

	ALTER TABLE album_assets RENAME TO old_album_assets;
	ALTER TABLE albums RENAME TO old_albums;
	CREATE TABLE albums (
		id       INTEGER PRIMARY KEY,
		owner_id INTEGER NOT NULL,
		name     TEXT NOT NULL,
		UNIQUE (owner_id, name)
	);
	CREATE TABLE album_assets (
		album_id INTEGER NOT NULL REFERENCES albums ON DELETE CASCADE,
		asset_id TEXT NOT NULL REFERENCES assets ON DELETE CASCADE,
		PRIMARY KEY (album_id, asset_id)
	) WITHOUT ROWID;
	INSERT INTO albums SELECT id, 1, name FROM old_albums;
	INSERT INTO album_assets SELECT * FROM old_album_assets;
	DROP TABLE old_album_assets;
	DROP TABLE old_albums;
	CREATE INDEX album_assets_asset ON album_assets (asset_id);
	CREATE TABLE album_members (
		album_id INTEGER NOT NULL REFERENCES albums ON DELETE CASCADE,
		user_id  INTEGER NOT NULL REFERENCES users ON DELETE CASCADE,
		PRIMARY KEY (album_id, user_id)
	) WITHOUT ROWID;`,
	`ALTER TABLE users ADD COLUMN totp_secret TEXT;
	ALTER TABLE users ADD COLUMN totp_pending TEXT;
	ALTER TABLE users ADD COLUMN totp_last_step INTEGER NOT NULL DEFAULT 0;
	CREATE TABLE recovery_codes (
		user_id INTEGER NOT NULL REFERENCES users ON DELETE CASCADE,
		hash    TEXT NOT NULL,
		PRIMARY KEY (user_id, hash)
	) WITHOUT ROWID;
	CREATE TABLE passkeys (
		id            INTEGER PRIMARY KEY,
		user_id       INTEGER NOT NULL REFERENCES users ON DELETE CASCADE,
		credential_id BLOB NOT NULL UNIQUE,
		credential    TEXT NOT NULL,
		label         TEXT NOT NULL,
		created_at    TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP,
		used_at       TEXT
	);
	CREATE INDEX passkeys_user ON passkeys (user_id);`,
	`ALTER TABLE users ADD COLUMN storage_limit INTEGER;`,
	`CREATE TABLE tickets (
		id            INTEGER PRIMARY KEY,
		hash          TEXT NOT NULL UNIQUE,
		kind          TEXT NOT NULL,
		user_id       INTEGER NOT NULL REFERENCES users ON DELETE CASCADE,
		storage_limit INTEGER,
		expires_at    TEXT NOT NULL,
		used_at       TEXT
	);`,
	`ALTER TABLE sessions ADD COLUMN key_id INTEGER REFERENCES sessions ON DELETE CASCADE;`,
	`CREATE TABLE copies (
		path       TEXT PRIMARY KEY,
		hash       TEXT NOT NULL,
		checked_at TEXT NOT NULL,
		deleted_at TEXT
	);
	CREATE TABLE import_notes (
		user_id   INTEGER NOT NULL REFERENCES users ON DELETE CASCADE,
		key       TEXT NOT NULL,
		taken_at  TEXT NOT NULL,
		latitude  REAL,
		longitude REAL,
		favorite  INTEGER NOT NULL,
		PRIMARY KEY (user_id, key)
	) WITHOUT ROWID;
	CREATE TABLE import_albums (
		user_id    INTEGER NOT NULL REFERENCES users ON DELETE CASCADE,
		key        TEXT NOT NULL,
		album      TEXT NOT NULL,
		created_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP,
		PRIMARY KEY (user_id, key, album)
	) WITHOUT ROWID;
	CREATE TABLE import_files (
		user_id    INTEGER NOT NULL REFERENCES users ON DELETE CASCADE,
		key        TEXT NOT NULL,
		asset_id   TEXT NOT NULL REFERENCES assets ON DELETE CASCADE,
		rank       INTEGER NOT NULL,
		needs_date INTEGER NOT NULL,
		is_new     INTEGER NOT NULL,
		is_done    INTEGER NOT NULL DEFAULT 0,
		PRIMARY KEY (user_id, key, asset_id)
	) WITHOUT ROWID;
	CREATE INDEX import_files_asset ON import_files (asset_id);`,
	`CREATE TABLE looks (
		asset_id TEXT PRIMARY KEY REFERENCES assets ON DELETE CASCADE,
		value    BLOB NOT NULL
	);`,
	`ALTER TABLE users ADD COLUMN finds_faces INTEGER NOT NULL DEFAULT 0;
	CREATE TABLE face_people (
		id       INTEGER PRIMARY KEY AUTOINCREMENT,
		owner_id INTEGER NOT NULL REFERENCES users ON DELETE CASCADE,
		name     TEXT NOT NULL DEFAULT '',
		hidden   INTEGER NOT NULL DEFAULT 0
	);
	CREATE TABLE faces (
		id        INTEGER PRIMARY KEY,
		asset_id  TEXT NOT NULL REFERENCES assets ON DELETE CASCADE,
		person_id INTEGER NOT NULL REFERENCES face_people ON DELETE CASCADE,
		left REAL NOT NULL, top REAL NOT NULL, right REAL NOT NULL, bottom REAL NOT NULL,
		value     BLOB NOT NULL
	);
	CREATE INDEX faces_asset ON faces (asset_id);
	CREATE INDEX faces_person ON faces (person_id);
	CREATE TABLE face_scans (asset_id TEXT PRIMARY KEY REFERENCES assets ON DELETE CASCADE);`,
	`CREATE TABLE texts (asset_id TEXT PRIMARY KEY REFERENCES assets ON DELETE CASCADE, value TEXT NOT NULL);
	CREATE TABLE face_differences (
		one   INTEGER NOT NULL REFERENCES face_people ON DELETE CASCADE,
		other INTEGER NOT NULL REFERENCES face_people ON DELETE CASCADE,
		PRIMARY KEY (one, other)
	) WITHOUT ROWID;`,
	`CREATE TABLE cloud_copies (
		hash       TEXT PRIMARY KEY,
		checked_at TEXT NOT NULL,
		deleted_at TEXT
	) WITHOUT ROWID;`,
	`CREATE TABLE linked_accounts (
		provider TEXT NOT NULL,
		subject  TEXT NOT NULL,
		user_id  INTEGER NOT NULL REFERENCES users ON DELETE CASCADE,
		email    TEXT NOT NULL,
		PRIMARY KEY (provider, subject),
		UNIQUE (user_id, provider)
	) WITHOUT ROWID;`,
	`ALTER TABLE assets ADD COLUMN is_hidden INTEGER NOT NULL DEFAULT 0;`,
	// What is in the trash already gets the full time from now on.
	`ALTER TABLE assets ADD COLUMN trashed_at TEXT;
	UPDATE assets SET trashed_at = datetime('now') WHERE trashed;
	CREATE TRIGGER assets_trashed AFTER UPDATE OF trashed ON assets WHEN NEW.trashed <> OLD.trashed BEGIN
		UPDATE assets SET trashed_at = CASE WHEN NEW.trashed THEN datetime('now') END WHERE id = NEW.id;
	END;`,
}

const dropViews = `DROP VIEW IF EXISTS items; DROP VIEW IF EXISTS album_people;`

// album_people is everyone who can see an album. items adds the video half of
// each Live Photo to its photo, and marks that video so it is not listed twice.
const createViews = `
CREATE VIEW album_people AS
	SELECT id AS album_id, owner_id AS user_id FROM albums
	UNION SELECT album_id, user_id FROM album_members;
CREATE VIEW items AS SELECT a.*,
	(SELECT v.id FROM assets v WHERE a.mime LIKE 'image/%' AND a.live_id != ''
		AND v.live_id = a.live_id AND v.owner_id = a.owner_id AND v.mime LIKE 'video/%' LIMIT 1) AS motion,
	a.mime LIKE 'video/%' AND a.live_id != '' AND EXISTS (SELECT 1 FROM assets p
		WHERE p.live_id = a.live_id AND p.owner_id = a.owner_id AND p.mime LIKE 'image/%') AS is_motion,
	(SELECT name FROM users WHERE users.id = a.owner_id) AS owner
FROM assets a`

const columns = `id, name, path, mime, size, taken_at, duration, camera, latitude, longitude, favorite, trashed, trashed_at, is_hidden, place, motion, edited, hash, owner_id, COALESCE(owner, '')`

// Asset is one photo or video in someone's library. Hash is the SHA-256 of the
// original file. TakenAt is the local time where it was taken, without a zone.
type Asset struct {
	ID        string   `json:"id"`
	Name      string   `json:"name"`
	Path      string   `json:"-"`
	Mime      string   `json:"mime"`
	Size      int64    `json:"size"`
	TakenAt   string   `json:"takenAt"`
	Duration  float64  `json:"duration"`
	Camera    string   `json:"camera"`
	Latitude  *float64 `json:"latitude"`
	Longitude *float64 `json:"longitude"`
	Favorite  bool     `json:"favorite"`
	Trashed   bool     `json:"trashed"`
	DaysLeft  *int     `json:"daysLeft"` // in the trash
	Hidden    bool     `json:"hidden"`
	Place     string   `json:"place"`
	Motion    *string  `json:"motion"`
	Edited    bool     `json:"edited"`
	Hash      string   `json:"hash"`
	OwnerID   int64    `json:"ownerId"`
	Owner     string   `json:"owner"`
	LiveID    string   `json:"-"`

	hasOwnDate bool // from the file itself, known only right after importing
}

type Month struct {
	Month string `json:"month"`
	Count int    `json:"count"`
}

type Changes struct {
	Favorite *bool `json:"favorite"`
	Trashed  *bool `json:"trashed"`
	Hidden   *bool `json:"hidden"`
}

type Store struct{ db *sql.DB }

func OpenStore(path string) (*Store, error) {
	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)&_txlock=immediate")
	if err != nil {
		return nil, err
	}
	if err := waitFor(db); err != nil {
		return nil, err
	}
	if err := migrate(db, path); err != nil {
		return nil, err
	}
	_, err = db.Exec("BEGIN IMMEDIATE;" + dropViews + createViews + "; COMMIT")
	return &Store{db}, err
}

// waitFor tries for a while, because SQLite doesn't wait when two programs open a new database at the same time.
func waitFor(db *sql.DB) (err error) {
	for range 100 {
		if err = db.Ping(); err == nil || !strings.Contains(err.Error(), "SQLITE_BUSY") {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	return err
}

// migrate keeps a copy of the database as it was before an upgrade.
func migrate(db *sql.DB, path string) error {
	var version int
	if err := db.QueryRow(`PRAGMA user_version`).Scan(&version); err != nil {
		return err
	}
	copied := fmt.Sprintf("%s.before-upgrade-%d", path, version)
	isUpgrade := version > 0 && version < len(migrations)
	if _, err := os.Stat(copied); isUpgrade && errors.Is(err, os.ErrNotExist) {
		if _, err := db.Exec(`VACUUM INTO ?`, copied); err != nil {
			return fmt.Errorf("copying the database before upgrading: %w", err)
		}
	}
	for ; version < len(migrations); version++ {
		_, err := db.Exec(fmt.Sprintf("BEGIN; "+dropViews+"%s; PRAGMA user_version = %d; COMMIT", migrations[version], version+1))
		if err != nil {
			return fmt.Errorf("migration %d: %w", version+1, err)
		}
	}
	return nil
}

// find looks up an asset for the server itself, whoever owns it.
func (s *Store) find(id string) (Asset, error) {
	asset, err := scanAsset(s.db.QueryRow(`SELECT `+columns+` FROM items WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return asset, ErrNotFound
	}
	return asset, err
}

func (s *Store) Add(a Asset) error {
	_, err := s.db.Exec(`INSERT INTO assets
		(id, name, path, mime, size, taken_at, duration, camera, latitude, longitude, place, live_id, hash, owner_id)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		a.ID, a.Name, a.Path, a.Mime, a.Size, a.TakenAt, a.Duration, a.Camera,
		a.Latitude, a.Longitude, a.Place, a.LiveID, a.Hash, a.OwnerID)
	if err != nil {
		return err
	}
	return s.trashMotionWithPhoto(a.ID)
}

func (a Account) Update(id string, c Changes) (Asset, error) {
	err := changedOne(a.db.Exec(`UPDATE assets SET
		favorite = COALESCE(?, favorite),
		trashed = COALESCE(?, trashed),
		is_hidden = COALESCE(?, is_hidden) WHERE id = ? AND owner_id = ?`, c.Favorite, c.Trashed, c.Hidden, id, a.User.ID))
	if err != nil {
		return Asset{}, err
	}
	if err := a.trashMotionWithPhoto(id); err != nil {
		return Asset{}, err
	}
	return a.Get(id)
}

// Get finds an asset this user may see: their own, or one in an album shared
// with them. The id can also be the file's SHA-256.
func (a Account) Get(id string) (Asset, error) {
	asset, err := scanAsset(a.db.QueryRow(`SELECT `+columns+` FROM items
		WHERE (owner_id = ? AND (id = ? OR hash = ?))
		OR (id = ? AND trashed = 0 AND is_hidden = 0 AND id IN (
			SELECT asset_id FROM album_assets JOIN album_people USING (album_id) WHERE user_id = ?
			UNION SELECT motion FROM items JOIN album_assets ON asset_id = id
			JOIN album_people USING (album_id) WHERE user_id = ? AND is_hidden = 0))`,
		a.User.ID, id, id, id, a.User.ID, a.User.ID))
	if errors.Is(err, sql.ErrNoRows) {
		return asset, ErrNotFound
	}
	return a.asSeen(asset), err
}

// asSeen hides what only the owner should know.
func (a Account) asSeen(asset Asset) Asset {
	asset.Favorite = asset.Favorite && asset.OwnerID == a.User.ID
	return asset
}

// changedOne turns a statement that matched nothing into ErrNotFound.
func changedOne(result sql.Result, err error) error {
	if err != nil {
		return err
	}
	if changed, _ := result.RowsAffected(); changed == 0 {
		return ErrNotFound
	}
	return nil
}

// trashMotionWithPhoto keeps a Live Photo's video for as long as any photo
// uses it. Edited copies share one video.
func (s *Store) trashMotionWithPhoto(id string) error {
	_, err := s.db.Exec(`UPDATE assets SET trashed = NOT EXISTS (SELECT 1 FROM assets p
			WHERE p.live_id = assets.live_id AND p.owner_id = assets.owner_id AND p.mime LIKE 'image/%' AND p.trashed = 0)
		WHERE id IN (SELECT id FROM items WHERE is_motion AND (live_id, owner_id) =
			(SELECT live_id, owner_id FROM assets WHERE id = ?))`, id)
	return err
}

// Trashed includes the videos of trashed Live Photos.
func (a Account) Trashed() ([]Asset, error) {
	rows, err := a.db.Query(`SELECT `+columns+` FROM items WHERE trashed = 1 AND owner_id = ?`, a.User.ID)
	if err != nil {
		return nil, err
	}
	return collect(rows, scanAsset)
}

// WithoutMetadata lists assets saved before places and Live Photos were read.
func (s *Store) WithoutMetadata() ([]Asset, error) {
	rows, err := s.db.Query(`SELECT ` + columns + ` FROM items WHERE live_id IS NULL`)
	if err != nil {
		return nil, err
	}
	return collect(rows, scanAsset)
}

func (s *Store) SetMetadata(id, place, liveID string) error {
	_, err := s.db.Exec(`UPDATE assets SET place = ?, live_id = ? WHERE id = ?`, place, liveID, id)
	if err != nil {
		return err
	}
	return s.trashMotionWithPhoto(id)
}

func (s *Store) Delete(id string) error {
	_, err := s.db.Exec(`DELETE FROM assets WHERE id = ?`, id)
	return err
}

func (a Account) Months(f Filter) ([]Month, error) {
	f, err := a.showHidden(f)
	if err != nil {
		return nil, err
	}
	f, err = a.withShowing(f)
	if err != nil {
		return nil, err
	}
	where, args := f.where(a.User.ID)
	rows, err := a.db.Query(`SELECT substr(taken_at, 1, 7) AS month, count(*)
		FROM items WHERE `+where+` GROUP BY month ORDER BY month DESC`, args...)
	if err != nil {
		return nil, err
	}
	return collect(rows, func(row scanner) (m Month, err error) {
		err = row.Scan(&m.Month, &m.Count)
		return m, err
	})
}

// List returns the matching assets, newest first.
func (a Account) List(f Filter) ([]Asset, error) {
	f, err := a.showHidden(f)
	if err != nil {
		return nil, err
	}
	f, err = a.withShowing(f)
	if err != nil {
		return nil, err
	}
	where, args := f.where(a.User.ID)
	rows, err := a.db.Query(`SELECT `+columns+` FROM items
		WHERE `+where+` ORDER BY taken_at DESC, id`, args...)
	if err != nil {
		return nil, err
	}
	return collect(rows, func(row scanner) (Asset, error) {
		asset, err := scanAsset(row)
		return a.asSeen(asset), err
	})
}

type scanner interface{ Scan(...any) error }

func scanAsset(row scanner) (a Asset, err error) {
	var trashedAt *string
	err = row.Scan(&a.ID, &a.Name, &a.Path, &a.Mime, &a.Size, &a.TakenAt, &a.Duration,
		&a.Camera, &a.Latitude, &a.Longitude, &a.Favorite, &a.Trashed, &trashedAt, &a.Hidden, &a.Place, &a.Motion, &a.Edited, &a.Hash, &a.OwnerID, &a.Owner)
	if trashedAt != nil {
		if since, err := time.Parse(time.DateTime, *trashedAt); err == nil {
			a.DaysLeft = daysLeft(&since, trashDays())
		}
	}
	return a, err
}

func collect[T any](rows *sql.Rows, scan func(scanner) (T, error)) ([]T, error) {
	defer rows.Close()
	items := []T{}
	for rows.Next() {
		item, err := scan(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}
