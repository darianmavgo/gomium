// Package store defines the persistence interfaces and data types used by
// Gomium's web engine packages (cookies, localStorage, IndexedDB, OPFS files,
// service workers, CacheStorage, site icons, passkeys, and package KV tables),
// along with a real pure-Go SQLite implementation backed by ncruces/go-sqlite3.
package store

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/darianmavgo/gomium/web/idb"
)

// IconCache is the cache namespace used for site favicons.
const IconCache = "gomium.icons"

// CacheEntry is one cached blob.
type CacheEntry struct {
	Value   []byte
	Meta    json.RawMessage
	Updated time.Time // when it was Put
}

// Cache is one namespace of the blob cache table, evicted least recently used first.
type Cache interface {
	Get(ctx context.Context, key string) (CacheEntry, bool, error)
	Put(ctx context.Context, key string, value []byte, meta any) error
	Delete(ctx context.Context, key string) error
	Keys(ctx context.Context) ([]string, error)
	Clear(ctx context.Context) error
	Prune(ctx context.Context, maxBytes int64) (int, error)
}

// CookiePriority is what a site says of a cookie's worth, with Priority=.
type CookiePriority int

const (
	CookieMedium CookiePriority = iota // if it says nothing
	CookieLow
	CookieHigh
)

// WebCookie is one persisted cookie.
type WebCookie struct {
	Domain    string // without a dot before it
	Path      string
	Name      string
	Value     string
	HostOnly  bool
	Secure    bool
	HttpOnly  bool
	SameSite  int
	ExpiresMS int64
	CreatedMS int64

	PartitionKey string // of a Partitioned cookie: web/cookies PartitionKey

	Priority     CookiePriority
	LastAccessMS int64 // 0: when it was made
	LastUpdateMS int64 // 0: when it was made
	SourceScheme int   // 0 not known, 1 http, 2 https
	SourcePort   int   // 0: not known
	SourceType   int   // 0 not known, 1 server, 2 script, 3 else
}

// WebPasskey is a stored WebAuthn passkey credential.
type WebPasskey struct {
	CredentialID   []byte
	RPID           string
	UserHandle     []byte
	UserName       string
	UserDisplay    string
	Algorithm      int    // COSE algorithm identifier (-7, -8, -35, -257, etc.)
	PrivateKey     []byte // PKCS#8 DER private key (nil from metadata-only listings)
	PRFSecret      []byte // optional 64-byte PRF secret (32B unverified + 32B verified)
	LargeBlob      []byte // optional largeBlob payload
	SignCount      uint32
	Resident       bool
	BackupEligible bool
	BackedUp       bool
	CreatedAt      int64 // Unix seconds
	LastUsed       int64 // Unix milliseconds
}

// WebFile is a file or directory that a site keeps (navigator.storage.getDirectory).
type WebFile struct {
	Path     string
	Dir      bool
	Modified int64 // milliseconds since 1970
	Size     int64
	Data     []byte
}

// WebWorkerSite is whose service workers and caches they are.
type WebWorkerSite struct{ Top, Origin string }

// Key is how the other tables name it: the origin, with the site around it
// after a "^", which neither can have.
func (s WebWorkerSite) Key() string {
	if s.Top == "" {
		return s.Origin
	}
	return s.Origin + "^" + s.Top
}

// WebWorkerSiteOf is the site with that key.
func WebWorkerSiteOf(key string) WebWorkerSite {
	origin, top, _ := strings.Cut(key, "^")
	return WebWorkerSite{Origin: origin, Top: top}
}

// WebWorkerUse is how much a site has in its caches, and when it was last used.
type WebWorkerUse struct {
	WebWorkerSite
	Bytes, Used int64 // Used: milliseconds since 1970
}

// WebServiceWorker is a registration; Data is for the browser to read.
type WebServiceWorker struct{ Scope, Data string }

// WebCache is a cache of a site, by the name its scripts gave it.
type WebCache struct {
	ID      int64
	Name    string
	Entries []WebCacheEntry // in the order they were put
}

// WebCacheEntry is a request and its answer. Its body is read by itself.
type WebCacheEntry struct {
	ID        int64
	URL, Meta string
	Size      int64
}

// WorkerTx is a write transaction for service workers and CacheStorage.
// After an error, subsequent calls on the transaction are no-ops and the
// transaction rolls back.
type WorkerTx interface {
	Used(of WebWorkerSite, ms int64)
	PutWorker(of WebWorkerSite, scope, data string)
	PutCache(of WebWorkerSite, id int64, name string)
	HideCache(id int64)
	DeleteCache(id int64)
	PutEntry(cache int64, e WebCacheEntry, body []byte)
	DeleteEntry(id int64)
	DropHidden(of WebWorkerSite)
	Forget(of WebWorkerSite)
}

// Store is the persistence contract for a browser profile.
// Implementations include SQLiteStore (in this package) and host-provided
// stores such as godeep/pkg/settings.Store.
type Store interface {
	// Package-scoped JSON key-value storage (used by ForPackage[T]).
	PkgGet(ctx context.Context, pkg, key string, v any) (bool, error)
	PkgSet(ctx context.Context, pkg, key string, v any) error
	PkgDelete(ctx context.Context, pkg, key string) error
	PkgList(ctx context.Context, pkg string) (map[string]json.RawMessage, error)

	// Namespaced LRU blob cache (e.g. IconCache).
	WebCache(ns string) Cache

	// IndexedDB persistence.
	IDB(ctx context.Context) idb.Saver

	// Cookies.
	WebCookiesLoad(ctx context.Context, nowMS int64) ([]WebCookie, error)
	WebCookiePut(ctx context.Context, c WebCookie) error
	WebCookieDelete(ctx context.Context, c WebCookie) error
	WebCookiesDelete(ctx context.Context, all []WebCookie) error
	WebCookiesUsed(ctx context.Context, used []WebCookie) error
	WebCookiePrune(ctx context.Context, nowMS int64) error

	// localStorage.
	WebStorageGet(ctx context.Context, origin, key string) (string, bool, error)
	WebStorageSet(ctx context.Context, origin, key, value string) error
	WebStorageList(ctx context.Context, origin string) (map[string]string, error)
	WebStorageDelete(ctx context.Context, origin, key string) error
	WebStorageClear(ctx context.Context, origin string) error

	// Origin Private File System (OPFS).
	WebFiles(ctx context.Context, origin string) ([]WebFile, error)
	WebFileData(ctx context.Context, origin, path string) ([]byte, error)
	SaveWebFiles(ctx context.Context, origin string, gone []string, files []WebFile) error

	// Service workers and CacheStorage.
	WebWorkerSites(ctx context.Context) (all []WebWorkerUse, last int64, err error)
	WebWorkers(ctx context.Context, of WebWorkerSite) (workers []WebServiceWorker, caches []WebCache, err error)
	WebCacheBody(ctx context.Context, id int64) ([]byte, error)
	SaveWebWorkersTx(ctx context.Context, fn func(WorkerTx)) error

	// Site icons.
	WebIconPage(ctx context.Context, page, icon string) error
	WebIcons(ctx context.Context, page string) ([]string, error)
	WebIconsOfHost(ctx context.Context, host string) ([]string, error)

	// Origin modification tracking (Clear browsing data).
	WebOrigins(ctx context.Context, t time.Time) ([]string, error)
	WebOriginsForget(ctx context.Context, t time.Time) error

	// WebAuthn / passkeys.
	WebPasskeySave(ctx context.Context, p WebPasskey) error
	WebPasskeysOf(ctx context.Context, rpID string) ([]WebPasskey, error)
	WebPasskeyUse(ctx context.Context, rpID string, credID []byte, signCount uint32, largeBlob []byte, updateBlob bool) error
	WebPasskeyDeleteForRP(ctx context.Context, rpID string, credID []byte) error
	WebPasskeyUpdateUser(ctx context.Context, rpID string, userHandle []byte, name, displayName string) error
	WebPasskeyKeepOnly(ctx context.Context, rpID string, userHandle []byte, accepted [][]byte) error

	// Storage disk quota (returns errors.ErrUnsupported when disk size is unknown).
	Room(ctx context.Context) (total, left int64, err error)
}

// IsNil reports whether s is nil or wraps a typed nil pointer (for example,
// a (*settings.Store)(nil) passed as a Store interface).
func IsNil(s Store) bool {
	if s == nil {
		return true
	}
	v := reflect.ValueOf(s)
	switch v.Kind() {
	case reflect.Pointer, reflect.Interface, reflect.Map, reflect.Slice, reflect.Chan, reflect.Func:
		return v.IsNil()
	}
	return false
}

// Table is a typed view over one package namespace in a Store.
type Table[T any] struct {
	s   Store
	pkg string
}

// ForPackage returns a typed Table for package import path pkg inside s.
func ForPackage[T any](s Store, pkg string) Table[T] {
	return Table[T]{s: s, pkg: pkg}
}

// Namespace returns the package identifier for t.
func (t Table[T]) Namespace() string { return t.pkg }

// Get returns key's decoded value, or false if absent.
func (t Table[T]) Get(ctx context.Context, key string) (T, bool, error) {
	var v T
	if IsNil(t.s) {
		return v, false, nil
	}
	ok, err := t.s.PkgGet(ctx, t.pkg, key, &v)
	return v, ok, err
}

// Put stores v under key.
func (t Table[T]) Put(ctx context.Context, key string, v T) error {
	if IsNil(t.s) {
		return nil
	}
	return t.s.PkgSet(ctx, t.pkg, key, v)
}

// Delete removes key.
func (t Table[T]) Delete(ctx context.Context, key string) error {
	if IsNil(t.s) {
		return nil
	}
	return t.s.PkgDelete(ctx, t.pkg, key)
}

// Map returns every decoded value in t keyed by key.
func (t Table[T]) Map(ctx context.Context) (map[string]T, error) {
	if IsNil(t.s) {
		return nil, nil
	}
	raw, err := t.s.PkgList(ctx, t.pkg)
	if err != nil {
		return nil, err
	}
	out := make(map[string]T, len(raw))
	for k, b := range raw {
		var v T
		if err := json.Unmarshal(b, &v); err != nil {
			return nil, fmt.Errorf("store: %s/%s: %w", t.pkg, k, err)
		}
		out[k] = v
	}
	return out, nil
}

// All returns every decoded value in t in key order.
func (t Table[T]) All(ctx context.Context) ([]T, error) {
	m, err := t.Map(ctx)
	if err != nil {
		return nil, err
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	out := make([]T, len(keys))
	for i, k := range keys {
		out[i] = m[k]
	}
	return out, nil
}
