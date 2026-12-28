package store

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/ncruces/go-sqlite3"

	"github.com/darianmavgo/gomium/web/idb"
)

var _ Store = (*SQLiteStore)(nil)

const pkgPrefix = "pkg."

// schema creates all web persistence tables with the exact column names and
// constraints used by godeep.db so databases are wire-compatible.
const schema = `
CREATE TABLE IF NOT EXISTS settings (
	ns      TEXT NOT NULL,
	key     TEXT NOT NULL,
	value   TEXT NOT NULL CHECK (json_valid(value)),
	updated TEXT NOT NULL,
	PRIMARY KEY (ns, key)
) WITHOUT ROWID;

CREATE TABLE IF NOT EXISTS cache (
	ns      TEXT NOT NULL,
	key     TEXT NOT NULL,
	value   BLOB NOT NULL,
	meta    TEXT NOT NULL DEFAULT '{}' CHECK (json_valid(meta)),
	size    INTEGER NOT NULL,
	used    INTEGER NOT NULL,
	updated TEXT NOT NULL,
	PRIMARY KEY (ns, key)
) WITHOUT ROWID;
CREATE INDEX IF NOT EXISTS cache_lru ON cache (ns, used);

CREATE TABLE IF NOT EXISTS web_cookies (
	domain      TEXT NOT NULL,
	path        TEXT NOT NULL,
	name        TEXT NOT NULL,
	value       TEXT NOT NULL,
	host_only   INTEGER NOT NULL,
	secure      INTEGER NOT NULL,
	http_only   INTEGER NOT NULL,
	same_site   INTEGER NOT NULL,
	expires_ms  INTEGER NOT NULL,
	created_ms  INTEGER NOT NULL,
	PRIMARY KEY (domain, path, name)
) WITHOUT ROWID;

CREATE TABLE IF NOT EXISTS web_cookies_partitioned (
	partition_key TEXT NOT NULL,
	domain        TEXT NOT NULL,
	path          TEXT NOT NULL,
	name          TEXT NOT NULL,
	value         TEXT NOT NULL,
	host_only     INTEGER NOT NULL,
	secure        INTEGER NOT NULL,
	http_only     INTEGER NOT NULL,
	same_site     INTEGER NOT NULL,
	expires_ms    INTEGER NOT NULL,
	created_ms    INTEGER NOT NULL,
	PRIMARY KEY (partition_key, domain, path, name)
) WITHOUT ROWID;

CREATE TABLE IF NOT EXISTS web_cookie_jar (
	host_key                TEXT NOT NULL,
	top_frame_site_key      TEXT NOT NULL,
	has_cross_site_ancestor INTEGER NOT NULL,
	name                    TEXT NOT NULL,
	path                    TEXT NOT NULL,
	source_scheme           INTEGER NOT NULL,
	source_port             INTEGER NOT NULL,
	value                   TEXT NOT NULL,
	created_ms              INTEGER NOT NULL,
	expires_ms              INTEGER NOT NULL,
	last_access_ms          INTEGER NOT NULL,
	last_update_ms          INTEGER NOT NULL,
	is_secure               INTEGER NOT NULL,
	is_httponly             INTEGER NOT NULL,
	samesite                INTEGER NOT NULL,
	priority                INTEGER NOT NULL,
	source_type             INTEGER NOT NULL,
	PRIMARY KEY (host_key, top_frame_site_key, has_cross_site_ancestor, name, path, source_scheme, source_port)
) WITHOUT ROWID;

CREATE TABLE IF NOT EXISTS web_local_storage (
	origin TEXT NOT NULL,
	key    TEXT NOT NULL,
	value  TEXT NOT NULL,
	PRIMARY KEY (origin, key)
) WITHOUT ROWID;

CREATE TABLE IF NOT EXISTS web_idb_stores (
	origin     TEXT NOT NULL,
	db_name    TEXT NOT NULL,
	store_name TEXT NOT NULL,
	key_path   TEXT NOT NULL DEFAULT '',
	version    INTEGER NOT NULL DEFAULT 1,
	PRIMARY KEY (origin, db_name, store_name)
) WITHOUT ROWID;

CREATE TABLE IF NOT EXISTS web_idb_records (
	origin     TEXT NOT NULL,
	db_name    TEXT NOT NULL,
	store_name TEXT NOT NULL,
	key        TEXT NOT NULL,
	value      TEXT NOT NULL,
	PRIMARY KEY (origin, db_name, store_name, key)
) WITHOUT ROWID;

CREATE TABLE IF NOT EXISTS web_indexeddb (
	origin  TEXT NOT NULL,
	name    BLOB NOT NULL,
	version INTEGER NOT NULL,
	meta    TEXT NOT NULL,
	PRIMARY KEY (origin, name)
) WITHOUT ROWID;

CREATE TABLE IF NOT EXISTS web_indexeddb_records (
	origin     TEXT NOT NULL,
	name       BLOB NOT NULL,
	store      INTEGER NOT NULL,
	key        BLOB NOT NULL,
	value      BLOB NOT NULL,
	index_keys BLOB NOT NULL,
	PRIMARY KEY (origin, name, store, key)
) WITHOUT ROWID;

CREATE TABLE IF NOT EXISTS web_indexeddb_carried (
	origin TEXT NOT NULL,
	name   BLOB NOT NULL,
	PRIMARY KEY (origin, name)
) WITHOUT ROWID;

CREATE TABLE IF NOT EXISTS web_files (
	origin   TEXT NOT NULL,
	path     TEXT NOT NULL,
	dir      INTEGER NOT NULL,
	modified INTEGER NOT NULL,
	data     BLOB NOT NULL,
	PRIMARY KEY (origin, path)
);

CREATE TABLE IF NOT EXISTS web_service_workers (
	top    TEXT NOT NULL,
	origin TEXT NOT NULL,
	scope  TEXT NOT NULL,
	data   TEXT NOT NULL,
	PRIMARY KEY (top, origin, scope)
);

CREATE TABLE IF NOT EXISTS web_caches (
	id     INTEGER PRIMARY KEY,
	top    TEXT NOT NULL,
	origin TEXT NOT NULL,
	name   TEXT
);
CREATE INDEX IF NOT EXISTS web_caches_site ON web_caches(origin, top);

CREATE TABLE IF NOT EXISTS web_cache_entries (
	id    INTEGER PRIMARY KEY,
	cache INTEGER NOT NULL,
	url   TEXT NOT NULL,
	meta  TEXT NOT NULL,
	size  INTEGER NOT NULL,
	body  BLOB NOT NULL
);
CREATE INDEX IF NOT EXISTS web_cache_entries_cache ON web_cache_entries(cache, size);

CREATE TABLE IF NOT EXISTS web_worker_sites (
	top    TEXT NOT NULL,
	origin TEXT NOT NULL,
	used   INTEGER NOT NULL,
	PRIMARY KEY (top, origin)
);

CREATE TABLE IF NOT EXISTS web_icon_pages (
	page TEXT NOT NULL,
	icon TEXT NOT NULL,
	PRIMARY KEY (page, icon)
) WITHOUT ROWID;

CREATE TABLE IF NOT EXISTS web_site_changed (
	origin  TEXT PRIMARY KEY,
	changed INTEGER NOT NULL
) WITHOUT ROWID;

CREATE TABLE IF NOT EXISTS web_vault_keys (
	id         INTEGER PRIMARY KEY,
	kind       TEXT NOT NULL,
	key        BLOB NOT NULL,
	created_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS web_passkeys (
	credential_id   BLOB PRIMARY KEY,
	rp_id           TEXT NOT NULL,
	user_handle     BLOB NOT NULL,
	user_name       TEXT NOT NULL DEFAULT '',
	user_display    TEXT NOT NULL DEFAULT '',
	algorithm       INTEGER NOT NULL,
	nonce           BLOB NOT NULL,
	private_key_enc BLOB NOT NULL,
	prf_nonce       BLOB,
	prf_secret_enc  BLOB,
	blob_nonce      BLOB,
	large_blob_enc  BLOB,
	sign_count      INTEGER NOT NULL DEFAULT 0,
	resident        INTEGER NOT NULL DEFAULT 1,
	backup_eligible INTEGER NOT NULL DEFAULT 1,
	backed_up       INTEGER NOT NULL DEFAULT 0,
	created_at      INTEGER NOT NULL,
	last_used       INTEGER NOT NULL DEFAULT 0
) WITHOUT ROWID;
CREATE INDEX IF NOT EXISTS web_passkeys_rp ON web_passkeys(rp_id, last_used DESC, created_at DESC);
CREATE INDEX IF NOT EXISTS web_passkeys_user ON web_passkeys(rp_id, user_handle);
`

// SQLiteStore implements Store using real pure-Go SQLite (github.com/ncruces/go-sqlite3).
type SQLiteStore struct {
	mu     sync.Mutex
	db     *sqlite3.Conn
	path   string
	memory bool
	closed bool
}

// Open opens (or creates) a SQLite-backed browser profile store at path.
func Open(path string) (*SQLiteStore, error) {
	if path == "" {
		return nil, errors.New("store: empty path")
	}
	mem := path == ":memory:"
	if !mem {
		if dir := filepath.Dir(path); dir != "" && dir != "." {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				return nil, fmt.Errorf("store: mkdir %s: %w", dir, err)
			}
		}
	}
	db, err := sqlite3.Open(path)
	if err != nil {
		return nil, fmt.Errorf("store: open %s: %w", path, err)
	}
	if err := db.BusyTimeout(10 * time.Second); err != nil {
		_ = db.Close()
		return nil, err
	}
	if err := db.Exec(schema); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("store: init schema: %w", err)
	}
	return &SQLiteStore{db: db, path: path, memory: mem}, nil
}

// OpenMemory opens a real in-memory SQLite database (":memory:") implementing Store.
func OpenMemory() *SQLiteStore {
	s, err := Open(":memory:")
	if err != nil {
		panic("store: open :memory:: " + err.Error())
	}
	return s
}

// Close closes the underlying SQLite connection.
func (s *SQLiteStore) Close() error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	s.closed = true
	return s.db.Close()
}

// Exec executes raw SQL statements inside a write transaction.
func (s *SQLiteStore) Exec(ctx context.Context, sql string) error {
	return s.tx(ctx, true, func(db *sqlite3.Conn) error {
		return db.Exec(sql)
	})
}

func (s *SQLiteStore) tx(ctx context.Context, write bool, fn func(*sqlite3.Conn) error) error {
	if s == nil {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return errors.New("store: closed")
	}
	oldCtx := s.db.SetInterrupt(ctx)
	defer s.db.SetInterrupt(oldCtx)

	begin := "BEGIN"
	if write {
		begin = "BEGIN IMMEDIATE"
	}
	if err := s.db.Exec(begin); err != nil {
		return fmt.Errorf("store: %w", err)
	}
	err := fn(s.db)
	if err != nil {
		_ = s.db.Exec("ROLLBACK")
		return err
	}
	if err := s.db.Exec("COMMIT"); err != nil {
		_ = s.db.Exec("ROLLBACK")
		return fmt.Errorf("store: commit: %w", err)
	}
	return nil
}

func eachRow(db *sqlite3.Conn, sql string, row func(*sqlite3.Stmt), args ...any) error {
	st, _, err := db.Prepare(sql)
	if err != nil {
		return err
	}
	defer st.Close()
	for i, a := range args {
		switch v := a.(type) {
		case string:
			err = st.BindText(i+1, v)
		case []byte:
			if v == nil {
				v = []byte{}
			}
			err = st.BindBlob(i+1, v)
		case int:
			err = st.BindInt64(i+1, int64(v))
		case int64:
			err = st.BindInt64(i+1, v)
		case bool:
			n := 0
			if v {
				n = 1
			}
			err = st.BindInt(i+1, n)
		}
		if err != nil {
			return err
		}
	}
	for st.Step() {
		if row != nil {
			row(st)
		}
	}
	return st.Err()
}

func execText(db *sqlite3.Conn, sql string, args ...string) error {
	st, _, err := db.Prepare(sql)
	if err != nil {
		return err
	}
	defer st.Close()
	for i, a := range args {
		if err := st.BindText(i+1, a); err != nil {
			return err
		}
	}
	return st.Exec()
}

func siteChanged(db *sqlite3.Conn, origin string) error {
	now := time.Now().Unix()
	return eachRow(db, `INSERT INTO web_site_changed(origin, changed) VALUES(?1, ?2)
		ON CONFLICT(origin) DO UPDATE SET changed = ?2 WHERE changed NOT BETWEEN ?2 - 30 AND ?2`, nil, origin, now)
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// --- Package KV (settings table) ---

func (s *SQLiteStore) PkgGet(ctx context.Context, pkg, key string, v any) (bool, error) {
	var raw string
	found := false
	err := s.tx(ctx, false, func(db *sqlite3.Conn) error {
		return eachRow(db, `SELECT value FROM settings WHERE ns = ? AND key = ?`, func(st *sqlite3.Stmt) {
			found = true
			raw = st.ColumnText(0)
		}, pkgPrefix+pkg, key)
	})
	if !found || err != nil {
		return false, err
	}
	if err := json.Unmarshal([]byte(raw), v); err != nil {
		return true, fmt.Errorf("store: %s/%s: %w", pkg, key, err)
	}
	return true, nil
}

func (s *SQLiteStore) PkgSet(ctx context.Context, pkg, key string, v any) error {
	if pkg == "" || key == "" {
		return errors.New("store: empty package or key")
	}
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	now := time.Now().UTC().Format(time.RFC3339)
	return s.tx(ctx, true, func(db *sqlite3.Conn) error {
		return eachRow(db, `INSERT OR REPLACE INTO settings(ns, key, value, updated) VALUES(?, ?, ?, ?)`,
			nil, pkgPrefix+pkg, key, string(b), now)
	})
}

func (s *SQLiteStore) PkgDelete(ctx context.Context, pkg, key string) error {
	return s.tx(ctx, true, func(db *sqlite3.Conn) error {
		return execText(db, `DELETE FROM settings WHERE ns = ? AND key = ?`, pkgPrefix+pkg, key)
	})
}

func (s *SQLiteStore) PkgList(ctx context.Context, pkg string) (map[string]json.RawMessage, error) {
	out := map[string]json.RawMessage{}
	err := s.tx(ctx, false, func(db *sqlite3.Conn) error {
		return eachRow(db, `SELECT key, value FROM settings WHERE ns = ? ORDER BY key`, func(st *sqlite3.Stmt) {
			out[st.ColumnText(0)] = json.RawMessage(st.ColumnText(1))
		}, pkgPrefix+pkg)
	})
	return out, err
}

// --- Blob Cache (cache table) ---

var lastUse = make(chan int64, 1)

func init() { lastUse <- 0 }

func useStamp() int64 {
	last := <-lastUse
	n := time.Now().UnixNano()
	if n <= last {
		n = last + 1
	}
	lastUse <- n
	return n
}

type sqliteCache struct {
	s  *SQLiteStore
	ns string
}

// WebCache returns namespace ns of the blob cache table.
func (s *SQLiteStore) WebCache(ns string) Cache { return sqliteCache{s: s, ns: ns} }

func (c sqliteCache) Get(ctx context.Context, key string) (CacheEntry, bool, error) {
	var e CacheEntry
	found := false
	err := c.s.tx(ctx, true, func(db *sqlite3.Conn) error {
		st, _, err := db.Prepare(`UPDATE cache SET used = ? WHERE ns = ? AND key = ? RETURNING value, meta, updated`)
		if err != nil {
			return err
		}
		defer st.Close()
		st.BindInt64(1, useStamp())
		st.BindText(2, c.ns)
		st.BindText(3, key)
		if st.Step() {
			found = true
			e.Value = append([]byte{}, st.ColumnRawBlob(0)...)
			e.Meta = json.RawMessage(st.ColumnText(1))
			e.Updated, _ = time.Parse(time.RFC3339Nano, st.ColumnText(2))
		}
		return st.Err()
	})
	return e, found, err
}

func (c sqliteCache) Put(ctx context.Context, key string, value []byte, meta any) error {
	if c.ns == "" || key == "" {
		return errors.New("store: cache: empty namespace or key")
	}
	m := []byte("{}")
	if meta != nil {
		var err error
		if m, err = json.Marshal(meta); err != nil {
			return err
		}
	}
	if value == nil {
		value = []byte{}
	}
	return c.s.tx(ctx, true, func(db *sqlite3.Conn) error {
		st, _, err := db.Prepare(`INSERT OR REPLACE INTO cache (ns, key, value, meta, size, used, updated) VALUES (?, ?, ?, ?, ?, ?, ?)`)
		if err != nil {
			return err
		}
		defer st.Close()
		st.BindText(1, c.ns)
		st.BindText(2, key)
		st.BindBlob(3, value)
		st.BindText(4, string(m))
		st.BindInt64(5, int64(len(value)))
		st.BindInt64(6, useStamp())
		st.BindText(7, time.Now().UTC().Format(time.RFC3339Nano))
		if err := st.Exec(); err != nil {
			return fmt.Errorf("store: cache %s/%s: %w", c.ns, key, err)
		}
		return nil
	})
}

func (c sqliteCache) Delete(ctx context.Context, key string) error {
	return c.s.tx(ctx, true, func(db *sqlite3.Conn) error {
		return execText(db, `DELETE FROM cache WHERE ns = ? AND key = ?`, c.ns, key)
	})
}

func (c sqliteCache) Keys(ctx context.Context) ([]string, error) {
	var keys []string
	err := c.s.tx(ctx, false, func(db *sqlite3.Conn) error {
		return eachRow(db, `SELECT key FROM cache WHERE ns = ? ORDER BY key`, func(st *sqlite3.Stmt) {
			keys = append(keys, st.ColumnText(0))
		}, c.ns)
	})
	return keys, err
}

func (c sqliteCache) Clear(ctx context.Context) error {
	return c.s.tx(ctx, true, func(db *sqlite3.Conn) error {
		return execText(db, `DELETE FROM cache WHERE ns = ?`, c.ns)
	})
}

func (c sqliteCache) Prune(ctx context.Context, maxBytes int64) (int, error) {
	n := 0
	err := c.s.tx(ctx, true, func(db *sqlite3.Conn) error {
		st, _, err := db.Prepare(`DELETE FROM cache WHERE ns = ?1 AND key IN (
			SELECT key FROM (
				SELECT key, sum(size) OVER (ORDER BY used DESC, key ROWS UNBOUNDED PRECEDING) AS total
				FROM cache WHERE ns = ?1)
			WHERE total > ?2)`)
		if err != nil {
			return err
		}
		defer st.Close()
		st.BindText(1, c.ns)
		st.BindInt64(2, maxBytes)
		if err := st.Exec(); err != nil {
			return err
		}
		n = int(db.Changes())
		return nil
	})
	return n, err
}

// --- IndexedDB ---

type sqliteIDB struct {
	s   *SQLiteStore
	ctx context.Context
}

// IDB returns an idb.Saver backed by s.
func (s *SQLiteStore) IDB(ctx context.Context) idb.Saver { return sqliteIDB{s: s, ctx: ctx} }

func carriedIDB(db *sqlite3.Conn, origin, name string) error {
	return eachRow(db, `INSERT OR IGNORE INTO web_indexeddb_carried(origin, name) SELECT origin, ? FROM web_idb_stores WHERE origin = ? AND db_name = ? LIMIT 1`,
		nil, []byte(name), origin, name)
}

func (b sqliteIDB) LoadIDB(origin, name string) (*idb.Saved, error) {
	var out *idb.Saved
	err := b.s.tx(b.ctx, false, func(db *sqlite3.Conn) error {
		err := eachRow(db, `SELECT version, meta FROM web_indexeddb WHERE origin = ? AND name = ?`, func(st *sqlite3.Stmt) {
			out = &idb.Saved{Version: uint64(st.ColumnInt64(0)), Meta: st.ColumnText(1)}
		}, origin, []byte(name))
		if err != nil || out == nil {
			return err
		}
		return eachRow(db, `SELECT store, key, value, index_keys FROM web_indexeddb_records WHERE origin = ? AND name = ?`, func(st *sqlite3.Stmt) {
			out.Records = append(out.Records, idb.Record{
				Store:     st.ColumnInt(0),
				Key:       string(st.ColumnBlob(1, nil)),
				Value:     string(st.ColumnBlob(2, nil)),
				IndexKeys: string(st.ColumnBlob(3, nil)),
			})
		}, origin, []byte(name))
	})
	return out, err
}

func (b sqliteIDB) SaveIDB(origin, name string, c idb.Change) error {
	return b.s.tx(b.ctx, true, func(db *sqlite3.Conn) error {
		n := []byte(name)
		err := eachRow(db, `INSERT INTO web_indexeddb(origin, name, version, meta) VALUES(?, ?, ?, ?) ON CONFLICT(origin, name) DO UPDATE SET version = excluded.version, meta = excluded.meta`,
			nil, origin, n, int64(c.Version), c.Meta)
		if err == nil {
			err = siteChanged(db, origin)
		}
		if err == nil {
			err = carriedIDB(db, origin, name)
		}
		for _, s := range c.Dropped {
			if err == nil {
				err = eachRow(db, `DELETE FROM web_indexeddb_records WHERE origin = ? AND name = ? AND store = ?`, nil, origin, n, s)
			}
		}
		for _, r := range c.Deleted {
			if err == nil {
				err = eachRow(db, `DELETE FROM web_indexeddb_records WHERE origin = ? AND name = ? AND store = ? AND key = ?`, nil, origin, n, r.Store, []byte(r.Key))
			}
		}
		if err != nil || len(c.Put) == 0 {
			return err
		}
		st, _, err := db.Prepare(`INSERT OR REPLACE INTO web_indexeddb_records(origin, name, store, key, value, index_keys) VALUES(?, ?, ?, ?, ?, ?)`)
		if err != nil {
			return err
		}
		defer st.Close()
		for _, r := range c.Put {
			st.BindText(1, origin)
			st.BindBlob(2, n)
			st.BindInt(3, r.Store)
			st.BindBlob(4, []byte(r.Key))
			st.BindBlob(5, []byte(r.Value))
			st.BindBlob(6, []byte(r.IndexKeys))
			if err := st.Exec(); err != nil {
				return err
			}
		}
		return nil
	})
}

func (b sqliteIDB) OldIDB(origin, name string) (map[string][]idb.Row, error) {
	var out map[string][]idb.Row
	err := b.s.tx(b.ctx, false, func(db *sqlite3.Conn) error {
		over := false
		if err := eachRow(db, `SELECT 1 FROM web_indexeddb_carried WHERE origin = ? AND name = ?`, func(*sqlite3.Stmt) { over = true }, origin, []byte(name)); err != nil || over {
			return err
		}
		return eachRow(db, `SELECT store_name, key, value FROM web_idb_records WHERE origin = ? AND db_name = ?`, func(st *sqlite3.Stmt) {
			if out == nil {
				out = map[string][]idb.Row{}
			}
			sn := st.ColumnText(0)
			out[sn] = append(out[sn], idb.Row{Key: st.ColumnText(1), Value: st.ColumnText(2)})
		}, origin, name)
	})
	return out, err
}

func (b sqliteIDB) DeleteIDB(origin, name string) error {
	old, err := b.OldIDB(origin, name)
	if err != nil {
		return err
	}
	have := len(old) > 0
	if err := b.s.tx(b.ctx, false, func(db *sqlite3.Conn) error {
		return eachRow(db, `SELECT 1 FROM web_indexeddb WHERE origin = ? AND name = ?`, func(*sqlite3.Stmt) { have = true }, origin, []byte(name))
	}); err != nil || !have {
		return err
	}
	return b.s.tx(b.ctx, true, func(db *sqlite3.Conn) error {
		if err := carriedIDB(db, origin, name); err != nil {
			return err
		}
		if err := eachRow(db, `DELETE FROM web_indexeddb_records WHERE origin = ? AND name = ?`, nil, origin, []byte(name)); err != nil {
			return err
		}
		return eachRow(db, `DELETE FROM web_indexeddb WHERE origin = ? AND name = ?`, nil, origin, []byte(name))
	})
}

func (b sqliteIDB) SizeIDB(origin string) (n int64, err error) {
	err = b.s.tx(b.ctx, false, func(db *sqlite3.Conn) error {
		return eachRow(db, `SELECT total(length(key) + length(value)) FROM web_indexeddb_records WHERE origin = ?`, func(st *sqlite3.Stmt) { n = st.ColumnInt64(0) }, origin)
	})
	return n, err
}

func (b sqliteIDB) ListIDB(origin string) (map[string]uint64, error) {
	out := map[string]uint64{}
	err := b.s.tx(b.ctx, false, func(db *sqlite3.Conn) error {
		return eachRow(db, `SELECT name, version FROM web_indexeddb WHERE origin = ?`, func(st *sqlite3.Stmt) {
			out[string(st.ColumnBlob(0, nil))] = uint64(st.ColumnInt64(1))
		}, origin)
	})
	return out, err
}

// --- Cookies ---

const crossSiteSuffix = " cross-site"

const (
	olderCookies = `(SELECT CASE WHEN host_only THEN '' ELSE '.' END || domain AS host_key, '' AS top, 0 AS crossed, *, '' AS partition_key FROM web_cookies
		UNION ALL
		SELECT CASE WHEN host_only THEN '' ELSE '.' END || domain, replace(partition_key, '` + crossSiteSuffix + `', ''), partition_key LIKE '%` + crossSiteSuffix + `',
			domain, path, name, value, host_only, secure, http_only, same_site, expires_ms, created_ms, partition_key FROM web_cookies_partitioned)`
	sameCookie = `ltrim(jar.host_key, '.') = older.domain AND jar.top_frame_site_key = older.top AND jar.has_cross_site_ancestor = older.crossed AND jar.name = older.name AND jar.path = older.path`
)

func (p CookiePriority) column() int {
	return [...]int{CookieLow: 0, CookieMedium: 1, CookieHigh: 2}[p]
}

func priorityOfColumn(column int) CookiePriority {
	switch column {
	case 0:
		return CookieLow
	case 2:
		return CookieHigh
	}
	return CookieMedium
}

func (c *WebCookie) place() (host, top string, crossed bool) {
	host, top = c.Domain, c.PartitionKey
	if !c.HostOnly {
		host = "." + host
	}
	if n := len(top) - len(crossSiteSuffix); n >= 0 && top[n:] == crossSiteSuffix {
		return host, top[:n], true
	}
	return host, top, false
}

func (s *SQLiteStore) adoptCookies(ctx context.Context, nowMS int64) error {
	return s.tx(ctx, true, func(db *sqlite3.Conn) error {
		if err := eachRow(db, `DELETE FROM web_cookie_jar AS jar WHERE NOT EXISTS (SELECT 1 FROM `+olderCookies+` AS older WHERE `+sameCookie+`)`, nil); err != nil {
			return err
		}
		if err := eachRow(db, `
			UPDATE web_cookie_jar AS jar SET value = older.value, created_ms = older.created_ms, expires_ms = older.expires_ms, last_access_ms = ?1,
				last_update_ms = older.created_ms, is_secure = older.secure, is_httponly = older.http_only, samesite = older.same_site
			FROM `+olderCookies+` AS older WHERE `+sameCookie+` AND jar.host_key = older.host_key AND
				(jar.value, jar.expires_ms, jar.is_secure, jar.is_httponly, jar.samesite) IS NOT (older.value, older.expires_ms, older.secure, older.http_only, older.same_site)`, nil, nowMS); err != nil {
			return err
		}
		return eachRow(db, `
			INSERT INTO web_cookie_jar(host_key, top_frame_site_key, has_cross_site_ancestor, name, path, source_scheme, source_port, value,
				created_ms, expires_ms, last_access_ms, last_update_ms, is_secure, is_httponly, samesite, priority, source_type)
			SELECT host_key, top, crossed, name, path, 0, -1, value, created_ms, expires_ms, ?1, created_ms, secure, http_only, same_site, 1, 0
			FROM `+olderCookies+` AS older WHERE NOT EXISTS (SELECT 1 FROM web_cookie_jar AS jar WHERE `+sameCookie+` AND jar.host_key = older.host_key)`, nil, nowMS)
	})
}

func (s *SQLiteStore) WebCookiesLoad(ctx context.Context, nowMS int64) ([]WebCookie, error) {
	if err := s.adoptCookies(ctx, nowMS); err != nil {
		return nil, err
	}
	var out []WebCookie
	err := s.tx(ctx, false, func(db *sqlite3.Conn) error {
		return eachRow(db, `
			SELECT ltrim(host_key, '.'), path, name, value, substr(host_key, 1, 1) <> '.', is_secure, is_httponly, samesite, expires_ms, created_ms,
				top_frame_site_key || CASE WHEN has_cross_site_ancestor THEN '`+crossSiteSuffix+`' ELSE '' END,
				priority, last_access_ms, last_update_ms, source_scheme, max(source_port, 0), source_type
			FROM web_cookie_jar WHERE expires_ms = 0 OR expires_ms > ?`, func(st *sqlite3.Stmt) {
			out = append(out, WebCookie{
				Domain:       st.ColumnText(0),
				Path:         st.ColumnText(1),
				Name:         st.ColumnText(2),
				Value:        st.ColumnText(3),
				HostOnly:     st.ColumnInt(4) != 0,
				Secure:       st.ColumnInt(5) != 0,
				HttpOnly:     st.ColumnInt(6) != 0,
				SameSite:     st.ColumnInt(7),
				ExpiresMS:    st.ColumnInt64(8),
				CreatedMS:    st.ColumnInt64(9),
				PartitionKey: st.ColumnText(10),
				Priority:     priorityOfColumn(st.ColumnInt(11)),
				LastAccessMS: st.ColumnInt64(12),
				LastUpdateMS: st.ColumnInt64(13),
				SourceScheme: st.ColumnInt(14),
				SourcePort:   st.ColumnInt(15),
				SourceType:   st.ColumnInt(16),
			})
		}, nowMS)
	})
	return out, err
}

func putOlderCookie(db *sqlite3.Conn, c *WebCookie) error {
	table, column, value := "web_cookies", "", ""
	args := []any{c.Domain, c.Path, c.Name, c.Value, c.HostOnly, c.Secure, c.HttpOnly, c.SameSite, c.ExpiresMS, c.CreatedMS}
	if c.PartitionKey != "" {
		table, column, value = "web_cookies_partitioned", ", partition_key", ", ?"
		args = append(args, c.PartitionKey)
	}
	return eachRow(db, `INSERT OR REPLACE INTO `+table+`(domain, path, name, value, host_only, secure, http_only, same_site, expires_ms, created_ms`+column+`)
		VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?`+value+`)`, nil, args...)
}

func deleteFromCookieJar(db *sqlite3.Conn, c *WebCookie) error {
	host, top, crossed := c.place()
	return eachRow(db, `DELETE FROM web_cookie_jar WHERE host_key = ? AND top_frame_site_key = ? AND has_cross_site_ancestor = ? AND name = ? AND path = ?`,
		nil, host, top, crossed, c.Name, c.Path)
}

func (s *SQLiteStore) WebCookiePut(ctx context.Context, c WebCookie) error {
	return s.tx(ctx, true, func(db *sqlite3.Conn) error {
		if err := deleteFromCookieJar(db, &c); err != nil {
			return err
		}
		host, top, crossed := c.place()
		access, update, port := c.LastAccessMS, c.LastUpdateMS, c.SourcePort
		if access == 0 {
			access = c.CreatedMS
		}
		if update == 0 {
			update = c.CreatedMS
		}
		if port == 0 {
			port = -1
		}
		err1 := eachRow(db, `
			INSERT INTO web_cookie_jar(host_key, top_frame_site_key, has_cross_site_ancestor, name, path, source_scheme, source_port, value,
				created_ms, expires_ms, last_access_ms, last_update_ms, is_secure, is_httponly, samesite, priority, source_type)
			VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			nil,
			host, top, crossed, c.Name, c.Path, c.SourceScheme, port, c.Value, c.CreatedMS, c.ExpiresMS, access, update,
			c.Secure, c.HttpOnly, c.SameSite, c.Priority.column(), c.SourceType)
		err2 := putOlderCookie(db, &c)
		return errors.Join(err1, err2)
	})
}

func (s *SQLiteStore) WebCookieDelete(ctx context.Context, c WebCookie) error {
	return s.WebCookiesDelete(ctx, []WebCookie{c})
}

func (s *SQLiteStore) WebCookiesDelete(ctx context.Context, all []WebCookie) error {
	return s.tx(ctx, true, func(db *sqlite3.Conn) error {
		for _, c := range all {
			if err := deleteOneCookie(db, c); err != nil {
				return err
			}
		}
		return nil
	})
}

func deleteOneCookie(db *sqlite3.Conn, c WebCookie) error {
	if err := deleteFromCookieJar(db, &c); err != nil {
		return err
	}
	q, args := `DELETE FROM web_cookies WHERE domain = ? AND path = ? AND name = ?`, []any{c.Domain, c.Path, c.Name}
	if c.PartitionKey != "" {
		q, args = `DELETE FROM web_cookies_partitioned WHERE domain = ? AND path = ? AND name = ? AND partition_key = ?`, append(args, c.PartitionKey)
	}
	if err := eachRow(db, q, nil, args...); err != nil {
		return err
	}
	other := c
	other.HostOnly = !c.HostOnly
	host, top, crossed := other.place()
	found := false
	err := eachRow(db, `SELECT value, is_secure, is_httponly, samesite, expires_ms, created_ms FROM web_cookie_jar
		WHERE host_key = ? AND top_frame_site_key = ? AND has_cross_site_ancestor = ? AND name = ? AND path = ?`,
		func(st *sqlite3.Stmt) {
			found = true
			other.Value = st.ColumnText(0)
			other.Secure = st.ColumnInt(1) != 0
			other.HttpOnly = st.ColumnInt(2) != 0
			other.SameSite = st.ColumnInt(3)
			other.ExpiresMS = st.ColumnInt64(4)
			other.CreatedMS = st.ColumnInt64(5)
		}, host, top, crossed, c.Name, c.Path)
	if err != nil || !found {
		return err
	}
	return putOlderCookie(db, &other)
}

func (s *SQLiteStore) WebCookiesUsed(ctx context.Context, used []WebCookie) error {
	return s.tx(ctx, true, func(db *sqlite3.Conn) error {
		for i := range used {
			host, top, crossed := used[i].place()
			if err := eachRow(db, `UPDATE web_cookie_jar SET last_access_ms = ? WHERE host_key = ? AND top_frame_site_key = ? AND has_cross_site_ancestor = ? AND name = ? AND path = ?`,
				nil, used[i].LastAccessMS, host, top, crossed, used[i].Name, used[i].Path); err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *SQLiteStore) WebCookiePrune(ctx context.Context, nowMS int64) error {
	return s.tx(ctx, true, func(db *sqlite3.Conn) error {
		for _, table := range []string{"web_cookies", "web_cookies_partitioned", "web_cookie_jar"} {
			if err := eachRow(db, `DELETE FROM `+table+` WHERE expires_ms > 0 AND expires_ms <= ?`, nil, nowMS); err != nil {
				return err
			}
		}
		return nil
	})
}

// --- localStorage ---

func (s *SQLiteStore) WebStorageGet(ctx context.Context, origin, key string) (string, bool, error) {
	var val string
	found := false
	err := s.tx(ctx, false, func(db *sqlite3.Conn) error {
		return eachRow(db, `SELECT value FROM web_local_storage WHERE origin = ? AND key = ?`, func(st *sqlite3.Stmt) {
			found = true
			val = st.ColumnText(0)
		}, origin, key)
	})
	return val, found, err
}

func (s *SQLiteStore) WebStorageSet(ctx context.Context, origin, key, value string) error {
	return s.tx(ctx, true, func(db *sqlite3.Conn) error {
		if err := eachRow(db, `INSERT INTO web_local_storage(origin, key, value) VALUES(?, ?, ?)
			ON CONFLICT(origin, key) DO UPDATE SET value = excluded.value`, nil, origin, key, value); err != nil {
			return err
		}
		return siteChanged(db, origin)
	})
}

func (s *SQLiteStore) WebStorageList(ctx context.Context, origin string) (map[string]string, error) {
	out := map[string]string{}
	err := s.tx(ctx, false, func(db *sqlite3.Conn) error {
		return eachRow(db, `SELECT key, value FROM web_local_storage WHERE origin = ?`, func(st *sqlite3.Stmt) {
			out[st.ColumnText(0)] = st.ColumnText(1)
		}, origin)
	})
	return out, err
}

func (s *SQLiteStore) WebStorageDelete(ctx context.Context, origin, key string) error {
	return s.tx(ctx, true, func(db *sqlite3.Conn) error {
		return execText(db, `DELETE FROM web_local_storage WHERE origin = ? AND key = ?`, origin, key)
	})
}

func (s *SQLiteStore) WebStorageClear(ctx context.Context, origin string) error {
	return s.tx(ctx, true, func(db *sqlite3.Conn) error {
		return execText(db, `DELETE FROM web_local_storage WHERE origin = ?`, origin)
	})
}

// --- OPFS Files ---

func (s *SQLiteStore) WebFiles(ctx context.Context, origin string) ([]WebFile, error) {
	var out []WebFile
	err := s.tx(ctx, false, func(db *sqlite3.Conn) error {
		return eachRow(db, `SELECT path, dir, modified, length(data) FROM web_files WHERE origin = ? ORDER BY path`, func(st *sqlite3.Stmt) {
			out = append(out, WebFile{
				Path:     st.ColumnText(0),
				Dir:      st.ColumnInt(1) != 0,
				Modified: st.ColumnInt64(2),
				Size:     st.ColumnInt64(3),
			})
		}, origin)
	})
	return out, err
}

func (s *SQLiteStore) WebFileData(ctx context.Context, origin, path string) ([]byte, error) {
	var out []byte
	err := s.tx(ctx, false, func(db *sqlite3.Conn) error {
		return eachRow(db, `SELECT data FROM web_files WHERE origin = ? AND path = ?`, func(st *sqlite3.Stmt) {
			out = st.ColumnBlob(0, nil)
		}, origin, path)
	})
	return out, err
}

func (s *SQLiteStore) SaveWebFiles(ctx context.Context, origin string, gone []string, files []WebFile) error {
	return s.tx(ctx, true, func(db *sqlite3.Conn) error {
		for _, p := range gone {
			if err := eachRow(db, `DELETE FROM web_files WHERE origin = ? AND path = ?`, nil, origin, p); err != nil {
				return err
			}
		}
		for _, f := range files {
			if err := eachRow(db, `INSERT OR REPLACE INTO web_files(origin, path, dir, modified, data) VALUES(?, ?, ?, ?, ?)`,
				nil, origin, f.Path, boolInt(f.Dir), f.Modified, f.Data); err != nil {
				return err
			}
		}
		if len(files) == 0 {
			return nil
		}
		return siteChanged(db, origin)
	})
}

// --- Service Workers & CacheStorage ---

func (s *SQLiteStore) WebWorkerSites(ctx context.Context) (all []WebWorkerUse, last int64, err error) {
	err = s.tx(ctx, false, func(db *sqlite3.Conn) error {
		if err := eachRow(db, `SELECT max(coalesce((SELECT max(id) FROM web_caches), 0), coalesce((SELECT max(id) FROM web_cache_entries), 0))`, func(st *sqlite3.Stmt) {
			last = st.ColumnInt64(0)
		}); err != nil {
			return err
		}
		return eachRow(db, `SELECT u.top, u.origin, u.used,
				coalesce((SELECT sum(e.size) FROM web_caches c JOIN web_cache_entries e ON e.cache = c.id WHERE c.origin = u.origin AND c.top = u.top), 0)
			FROM web_worker_sites u ORDER BY u.used`, func(st *sqlite3.Stmt) {
			all = append(all, WebWorkerUse{
				WebWorkerSite: WebWorkerSite{Top: st.ColumnText(0), Origin: st.ColumnText(1)},
				Bytes:         st.ColumnInt64(3),
				Used:          st.ColumnInt64(2),
			})
		})
	})
	return all, last, err
}

func (s *SQLiteStore) WebWorkers(ctx context.Context, of WebWorkerSite) (workers []WebServiceWorker, caches []WebCache, err error) {
	err = s.tx(ctx, false, func(db *sqlite3.Conn) error {
		if err := eachRow(db, `SELECT scope, data FROM web_service_workers WHERE origin = ? AND top = ? ORDER BY rowid`, func(st *sqlite3.Stmt) {
			workers = append(workers, WebServiceWorker{Scope: st.ColumnText(0), Data: st.ColumnText(1)})
		}, of.Origin, of.Top); err != nil {
			return err
		}
		at := map[int64]int{}
		if err := eachRow(db, `SELECT id, name FROM web_caches WHERE origin = ? AND top = ? AND name IS NOT NULL ORDER BY id`, func(st *sqlite3.Stmt) {
			at[st.ColumnInt64(0)] = len(caches)
			caches = append(caches, WebCache{ID: st.ColumnInt64(0), Name: st.ColumnText(1)})
		}, of.Origin, of.Top); err != nil || len(caches) == 0 {
			return err
		}
		return eachRow(db, `SELECT e.id, e.cache, e.url, e.meta, e.size FROM web_caches c JOIN web_cache_entries e ON e.cache = c.id
			WHERE c.origin = ? AND c.top = ? AND c.name IS NOT NULL ORDER BY e.id`, func(st *sqlite3.Stmt) {
			c := &caches[at[st.ColumnInt64(1)]]
			c.Entries = append(c.Entries, WebCacheEntry{
				ID:   st.ColumnInt64(0),
				URL:  st.ColumnText(2),
				Meta: st.ColumnText(3),
				Size: st.ColumnInt64(4),
			})
		}, of.Origin, of.Top)
	})
	return workers, caches, err
}

func (s *SQLiteStore) WebCacheBody(ctx context.Context, id int64) (body []byte, err error) {
	err = s.tx(ctx, false, func(db *sqlite3.Conn) error {
		return eachRow(db, `SELECT body FROM web_cache_entries WHERE id = ?`, func(st *sqlite3.Stmt) {
			body = st.ColumnBlob(0, nil)
		}, id)
	})
	return body, err
}

type sqliteWorkerTx struct {
	db  *sqlite3.Conn
	err error
}

func (s *SQLiteStore) SaveWebWorkersTx(ctx context.Context, fn func(WorkerTx)) error {
	return s.tx(ctx, true, func(db *sqlite3.Conn) error {
		t := &sqliteWorkerTx{db: db}
		fn(t)
		return t.err
	})
}

func (t *sqliteWorkerTx) do(sql string, args ...any) {
	if t.err == nil {
		t.err = eachRow(t.db, sql, nil, args...)
	}
}

func (t *sqliteWorkerTx) changed(key string) {
	if t.err == nil {
		t.err = siteChanged(t.db, key)
	}
}

func (t *sqliteWorkerTx) Used(of WebWorkerSite, ms int64) {
	t.do(`INSERT INTO web_worker_sites(top, origin, used) VALUES(?, ?, ?) ON CONFLICT(top, origin) DO UPDATE SET used = excluded.used`, of.Top, of.Origin, ms)
}

func (t *sqliteWorkerTx) PutWorker(of WebWorkerSite, scope, data string) {
	if data == "" {
		t.do(`DELETE FROM web_service_workers WHERE top = ? AND origin = ? AND scope = ?`, of.Top, of.Origin, scope)
		return
	}
	t.do(`INSERT INTO web_service_workers(top, origin, scope, data) VALUES(?, ?, ?, ?) ON CONFLICT(top, origin, scope) DO UPDATE SET data = excluded.data`, of.Top, of.Origin, scope, data)
	t.changed(of.Key())
}

func (t *sqliteWorkerTx) PutCache(of WebWorkerSite, id int64, name string) {
	t.do(`INSERT INTO web_caches(id, top, origin, name) VALUES(?, ?, ?, ?)`, id, of.Top, of.Origin, name)
	t.changed(of.Key())
}

func (t *sqliteWorkerTx) HideCache(id int64) {
	t.do(`UPDATE web_caches SET name = NULL WHERE id = ?`, id)
}

func (t *sqliteWorkerTx) DeleteCache(id int64) {
	t.do(`DELETE FROM web_cache_entries WHERE cache = ?`, id)
	t.do(`DELETE FROM web_caches WHERE id = ?`, id)
}

func (t *sqliteWorkerTx) PutEntry(cache int64, e WebCacheEntry, body []byte) {
	if body == nil {
		body = []byte{}
	}
	t.do(`INSERT INTO web_cache_entries(id, cache, url, meta, size, body) VALUES(?, ?, ?, ?, ?, ?)`, e.ID, cache, e.URL, e.Meta, e.Size, body)
	if t.err == nil {
		var of string
		t.err = eachRow(t.db, `SELECT iif(top = '', origin, origin || '^' || top) FROM web_caches WHERE id = ?`, func(st *sqlite3.Stmt) {
			of = st.ColumnText(0)
		}, cache)
		if of != "" {
			t.changed(of)
		}
	}
}

func (t *sqliteWorkerTx) DeleteEntry(id int64) {
	t.do(`DELETE FROM web_cache_entries WHERE id = ?`, id)
}

func (t *sqliteWorkerTx) DropHidden(of WebWorkerSite) {
	t.do(`DELETE FROM web_cache_entries WHERE cache IN (SELECT id FROM web_caches WHERE origin = ? AND top = ? AND name IS NULL)`, of.Origin, of.Top)
	t.do(`DELETE FROM web_caches WHERE origin = ? AND top = ? AND name IS NULL`, of.Origin, of.Top)
}

func (t *sqliteWorkerTx) Forget(of WebWorkerSite) {
	t.do(`DELETE FROM web_cache_entries WHERE cache IN (SELECT id FROM web_caches WHERE origin = ? AND top = ?)`, of.Origin, of.Top)
	t.do(`DELETE FROM web_caches WHERE origin = ? AND top = ?`, of.Origin, of.Top)
	t.do(`DELETE FROM web_service_workers WHERE origin = ? AND top = ?`, of.Origin, of.Top)
	t.do(`DELETE FROM web_worker_sites WHERE origin = ? AND top = ?`, of.Origin, of.Top)
}

// --- Site Icons ---

func (s *SQLiteStore) WebIconPage(ctx context.Context, page, icon string) error {
	return s.tx(ctx, true, func(db *sqlite3.Conn) error {
		return execText(db, `INSERT OR IGNORE INTO web_icon_pages(page, icon) VALUES(?, ?)`, page, icon)
	})
}

func (s *SQLiteStore) WebIcons(ctx context.Context, page string) ([]string, error) {
	var icons []string
	err := s.tx(ctx, false, func(db *sqlite3.Conn) error {
		return eachRow(db, `SELECT icon FROM web_icon_pages WHERE page = ? ORDER BY icon`, func(st *sqlite3.Stmt) {
			icons = append(icons, st.ColumnText(0))
		}, page)
	})
	return icons, err
}

func (s *SQLiteStore) WebIconsOfHost(ctx context.Context, host string) ([]string, error) {
	var icons []string
	err := s.tx(ctx, false, func(db *sqlite3.Conn) error {
		return eachRow(db, `SELECT DISTINCT icon FROM web_icon_pages
			WHERE substr(page, 1, length(?1) + 8) = 'http://' || ?1 || '/' OR substr(page, 1, length(?1) + 9) = 'https://' || ?1 || '/' ORDER BY icon`, func(st *sqlite3.Stmt) {
			icons = append(icons, st.ColumnText(0))
		}, host)
	})
	return icons, err
}

// --- Origin Tracking ---

func (s *SQLiteStore) WebOrigins(ctx context.Context, t time.Time) (out []string, err error) {
	err = s.tx(ctx, false, func(db *sqlite3.Conn) error {
		row := func(st *sqlite3.Stmt) { out = append(out, st.ColumnText(0)) }
		if !t.IsZero() {
			return eachRow(db, `SELECT origin FROM web_site_changed WHERE changed >= ? - 30 ORDER BY origin`, row, t.Unix())
		}
		return eachRow(db, `SELECT origin FROM web_local_storage UNION SELECT origin FROM web_indexeddb UNION SELECT origin FROM web_idb_stores
			UNION SELECT origin FROM web_idb_records UNION SELECT origin FROM web_files UNION SELECT iif(top = '', origin, origin || '^' || top) FROM web_service_workers
			UNION SELECT iif(top = '', origin, origin || '^' || top) FROM web_caches UNION SELECT iif(top = '', origin, origin || '^' || top) FROM web_worker_sites ORDER BY 1`, row)
	})
	return out, err
}

func (s *SQLiteStore) WebOriginsForget(ctx context.Context, t time.Time) error {
	return s.tx(ctx, true, func(db *sqlite3.Conn) error {
		if t.IsZero() {
			return execText(db, `DELETE FROM web_site_changed`)
		}
		return eachRow(db, `DELETE FROM web_site_changed WHERE changed >= ? - 30`, nil, t.Unix())
	})
}

// --- Passkeys (AES-256-GCM encrypted with per-DB vault key) ---

func passkeyVaultCipher(key []byte, info string) (cipher.AEAD, error) {
	sub, err := hkdf.Key(sha256.New, key, []byte("godeep-web-secrets-v1"), info, 32)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(sub)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

func passkeySeal(key []byte, rpID string, credID []byte, kind string, plain []byte) (nonce, ct []byte, err error) {
	if len(plain) == 0 {
		return nil, nil, nil
	}
	gcm, err := passkeyVaultCipher(key, "passkey:"+rpID)
	if err != nil {
		return nil, nil, err
	}
	nonce = make([]byte, gcm.NonceSize())
	_, _ = rand.Read(nonce)
	aad := []byte(rpID + "\x00" + hex.EncodeToString(credID) + "\x00" + kind)
	return nonce, gcm.Seal(nil, nonce, plain, aad), nil
}

func passkeyUnseal(keys [][]byte, rpID string, credID []byte, kind string, nonce, ct []byte) ([]byte, bool) {
	if len(ct) == 0 {
		return nil, true
	}
	aad := []byte(rpID + "\x00" + hex.EncodeToString(credID) + "\x00" + kind)
	for _, k := range keys {
		gcm, err := passkeyVaultCipher(k, "passkey:"+rpID)
		if err != nil || len(nonce) != gcm.NonceSize() {
			continue
		}
		if p, err := gcm.Open(nil, nonce, ct, aad); err == nil {
			return p, true
		}
	}
	return nil, false
}

func localVaultKeys(db *sqlite3.Conn) ([][]byte, error) {
	var keys [][]byte
	err := eachRow(db, `SELECT key FROM web_vault_keys WHERE kind = 'local' ORDER BY id DESC`, func(st *sqlite3.Stmt) {
		k := st.ColumnBlob(0, nil)
		if len(k) == 32 {
			keys = append(keys, k)
		}
	})
	return keys, err
}

func ensureLocalVaultKey(db *sqlite3.Conn) ([]byte, error) {
	keys, err := localVaultKeys(db)
	if err != nil {
		return nil, err
	}
	if len(keys) > 0 {
		return keys[0], nil
	}
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return nil, err
	}
	if err := eachRow(db, `INSERT INTO web_vault_keys(kind, key, created_at) VALUES('local', ?, ?)`, nil, key, time.Now().Unix()); err != nil {
		return nil, err
	}
	return key, nil
}

func (s *SQLiteStore) WebPasskeySave(ctx context.Context, p WebPasskey) error {
	p.RPID = strings.ToLower(strings.TrimSpace(p.RPID))
	if p.RPID == "" || len(p.CredentialID) == 0 || len(p.PrivateKey) == 0 {
		return errors.New("store: passkey rp_id, credential_id and private_key required")
	}
	if p.CreatedAt == 0 {
		p.CreatedAt = time.Now().Unix()
	}
	return s.tx(ctx, true, func(db *sqlite3.Conn) error {
		key, err := ensureLocalVaultKey(db)
		if err != nil {
			return err
		}
		nonce, pkCT, err := passkeySeal(key, p.RPID, p.CredentialID, "pk", p.PrivateKey)
		if err != nil {
			return err
		}
		prfNonce, prfCT, err := passkeySeal(key, p.RPID, p.CredentialID, "prf", p.PRFSecret)
		if err != nil {
			return err
		}
		blobNonce, blobCT, err := passkeySeal(key, p.RPID, p.CredentialID, "blob", p.LargeBlob)
		if err != nil {
			return err
		}
		if p.Resident && len(p.UserHandle) > 0 {
			if err := eachRow(db, `DELETE FROM web_passkeys WHERE rp_id = ? AND user_handle = ? AND resident = 1 AND credential_id != ?`,
				nil, p.RPID, p.UserHandle, p.CredentialID); err != nil {
				return err
			}
		}
		return eachRow(db, `INSERT INTO web_passkeys(
			credential_id, rp_id, user_handle, user_name, user_display, algorithm,
			nonce, private_key_enc, prf_nonce, prf_secret_enc, blob_nonce, large_blob_enc,
			sign_count, resident, backup_eligible, backed_up, created_at, last_used
		) VALUES(?1,?2,?3,?4,?5,?6,?7,?8,?9,?10,?11,?12,?13,?14,?15,?16,?17,?18)
		ON CONFLICT(credential_id) DO UPDATE SET
			rp_id = excluded.rp_id,
			user_handle = excluded.user_handle,
			user_name = excluded.user_name,
			user_display = excluded.user_display,
			algorithm = excluded.algorithm,
			nonce = excluded.nonce,
			private_key_enc = excluded.private_key_enc,
			prf_nonce = excluded.prf_nonce,
			prf_secret_enc = excluded.prf_secret_enc,
			blob_nonce = excluded.blob_nonce,
			large_blob_enc = excluded.large_blob_enc,
			sign_count = excluded.sign_count,
			resident = excluded.resident,
			backup_eligible = excluded.backup_eligible,
			backed_up = excluded.backed_up,
			last_used = excluded.last_used`,
			nil,
			p.CredentialID, p.RPID, p.UserHandle, p.UserName, p.UserDisplay, p.Algorithm,
			nonce, pkCT, prfNonce, prfCT, blobNonce, blobCT,
			int64(p.SignCount), boolInt(p.Resident), boolInt(p.BackupEligible), boolInt(p.BackedUp), p.CreatedAt, p.LastUsed)
	})
}

func (s *SQLiteStore) WebPasskeysOf(ctx context.Context, rpID string) ([]WebPasskey, error) {
	rpID = strings.ToLower(strings.TrimSpace(rpID))
	if rpID == "" {
		return nil, nil
	}
	var out []WebPasskey
	err := s.tx(ctx, false, func(db *sqlite3.Conn) error {
		keys, err := localVaultKeys(db)
		if err != nil || len(keys) == 0 {
			return err
		}
		return eachRow(db, `SELECT credential_id, rp_id, user_handle, user_name, user_display, algorithm,
			nonce, private_key_enc, prf_nonce, prf_secret_enc, blob_nonce, large_blob_enc,
			sign_count, resident, backup_eligible, backed_up, created_at, last_used
			FROM web_passkeys WHERE rp_id = ? ORDER BY last_used DESC, created_at DESC`,
			func(st *sqlite3.Stmt) {
				credID := st.ColumnBlob(0, nil)
				rp := st.ColumnText(1)
				pk, ok := passkeyUnseal(keys, rp, credID, "pk", st.ColumnBlob(6, nil), st.ColumnBlob(7, nil))
				if !ok || len(pk) == 0 {
					return
				}
				prf, _ := passkeyUnseal(keys, rp, credID, "prf", st.ColumnBlob(8, nil), st.ColumnBlob(9, nil))
				blob, _ := passkeyUnseal(keys, rp, credID, "blob", st.ColumnBlob(10, nil), st.ColumnBlob(11, nil))
				out = append(out, WebPasskey{
					CredentialID:   credID,
					RPID:           rp,
					UserHandle:     st.ColumnBlob(2, nil),
					UserName:       st.ColumnText(3),
					UserDisplay:    st.ColumnText(4),
					Algorithm:      st.ColumnInt(5),
					PrivateKey:     pk,
					PRFSecret:      prf,
					LargeBlob:      blob,
					SignCount:      uint32(st.ColumnInt64(12)),
					Resident:       st.ColumnInt(13) != 0,
					BackupEligible: st.ColumnInt(14) != 0,
					BackedUp:       st.ColumnInt(15) != 0,
					CreatedAt:      st.ColumnInt64(16),
					LastUsed:       st.ColumnInt64(17),
				})
			}, rpID)
	})
	return out, err
}

func (s *SQLiteStore) WebPasskeyUse(ctx context.Context, rpID string, credID []byte, signCount uint32, largeBlob []byte, updateBlob bool) error {
	rpID = strings.ToLower(strings.TrimSpace(rpID))
	now := time.Now().UnixMilli()
	return s.tx(ctx, true, func(db *sqlite3.Conn) error {
		if !updateBlob {
			return eachRow(db, `UPDATE web_passkeys SET sign_count = ?, last_used = ? WHERE credential_id = ?`,
				nil, int64(signCount), now, credID)
		}
		key, err := ensureLocalVaultKey(db)
		if err != nil {
			return err
		}
		bn, bct, err := passkeySeal(key, rpID, credID, "blob", largeBlob)
		if err != nil {
			return err
		}
		return eachRow(db, `UPDATE web_passkeys SET sign_count = ?, last_used = ?, blob_nonce = ?, large_blob_enc = ? WHERE credential_id = ?`,
			nil, int64(signCount), now, bn, bct, credID)
	})
}

func (s *SQLiteStore) WebPasskeyDeleteForRP(ctx context.Context, rpID string, credID []byte) error {
	rpID = strings.ToLower(strings.TrimSpace(rpID))
	return s.tx(ctx, true, func(db *sqlite3.Conn) error {
		return eachRow(db, `DELETE FROM web_passkeys WHERE rp_id = ? AND credential_id = ?`, nil, rpID, credID)
	})
}

func (s *SQLiteStore) WebPasskeyUpdateUser(ctx context.Context, rpID string, userHandle []byte, name, displayName string) error {
	rpID = strings.ToLower(strings.TrimSpace(rpID))
	return s.tx(ctx, true, func(db *sqlite3.Conn) error {
		return eachRow(db, `UPDATE web_passkeys SET user_name = ?, user_display = ? WHERE rp_id = ? AND user_handle = ?`,
			nil, name, displayName, rpID, userHandle)
	})
}

func (s *SQLiteStore) WebPasskeyKeepOnly(ctx context.Context, rpID string, userHandle []byte, accepted [][]byte) error {
	rpID = strings.ToLower(strings.TrimSpace(rpID))
	return s.tx(ctx, true, func(db *sqlite3.Conn) error {
		var gone [][]byte
		if err := eachRow(db, `SELECT credential_id FROM web_passkeys WHERE rp_id = ? AND user_handle = ?`, func(st *sqlite3.Stmt) {
			id := st.ColumnBlob(0, nil)
			keep := false
			for _, a := range accepted {
				if bytes.Equal(a, id) {
					keep = true
					break
				}
			}
			if !keep {
				gone = append(gone, id)
			}
		}, rpID, userHandle); err != nil {
			return err
		}
		for _, id := range gone {
			if err := eachRow(db, `DELETE FROM web_passkeys WHERE credential_id = ?`, nil, id); err != nil {
				return err
			}
		}
		return nil
	})
}

// --- Disk Room ---

// Room reports the disk size and free bytes available to a file-backed store.
// For :memory: stores it returns errors.ErrUnsupported.
func (s *SQLiteStore) Room(ctx context.Context) (total, left int64, err error) {
	if s == nil || s.memory {
		return 0, 0, errors.ErrUnsupported
	}
	dir := filepath.Dir(s.path)
	total, left, err = diskSpace(dir)
	if err != nil {
		return 0, 0, err
	}
	var unused, size int64
	err = s.tx(ctx, false, func(db *sqlite3.Conn) error {
		if err := eachRow(db, "PRAGMA freelist_count", func(st *sqlite3.Stmt) { unused = st.ColumnInt64(0) }); err != nil {
			return err
		}
		return eachRow(db, "PRAGMA page_size", func(st *sqlite3.Stmt) { size = st.ColumnInt64(0) })
	})
	if err != nil {
		return 0, 0, err
	}
	return total, left + unused*size, nil
}
