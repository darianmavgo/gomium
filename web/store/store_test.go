package store_test

import (
	"bytes"
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/darianmavgo/gomium/web/idb"
	"github.com/darianmavgo/gomium/web/store"
)

func TestIsNil(t *testing.T) {
	if !store.IsNil(nil) {
		t.Fatal("IsNil(nil) = false")
	}
	var typedNil *store.SQLiteStore
	var iface store.Store = typedNil
	if !store.IsNil(iface) {
		t.Fatal("IsNil(typedNil) = false")
	}
	s := store.OpenMemory()
	defer s.Close()
	if store.IsNil(s) {
		t.Fatal("IsNil(open) = true")
	}
}

func TestSQLiteStoreMemoryAndFile(t *testing.T) {
	t.Run("memory", func(t *testing.T) {
		st := store.OpenMemory()
		defer st.Close()
		runStoreSuite(t, st, false)
	})
	t.Run("file", func(t *testing.T) {
		p := filepath.Join(t.TempDir(), "profile.db")
		st, err := store.Open(p)
		if err != nil {
			t.Fatal(err)
		}
		runStoreSuite(t, st, true)
		if err := st.Close(); err != nil {
			t.Fatal(err)
		}
		// Reopen to confirm real persistence on disk.
		st2, err := store.Open(p)
		if err != nil {
			t.Fatal(err)
		}
		defer st2.Close()
		ctx := context.Background()
		v, ok, err := st2.WebStorageGet(ctx, "https://persist.test", "k")
		if err != nil || !ok || v != "v1" {
			t.Fatalf("reopened storage = (%q, %v, %v), want (v1, true, nil)", v, ok, err)
		}
		total, left, err := st2.Room(ctx)
		if err != nil || total <= 0 || left <= 0 || left > total {
			t.Fatalf("Room = (%d, %d, %v)", total, left, err)
		}
	})
}

func runStoreSuite(t *testing.T, st *store.SQLiteStore, fileBacked bool) {
	t.Helper()
	ctx := context.Background()

	// 1. ForPackage KV
	type pref struct {
		Theme string `json:"theme"`
		Zoom  int    `json:"zoom"`
	}
	tab := store.ForPackage[pref](st, "github.com/darianmavgo/gomium/test")
	if err := tab.Put(ctx, "ui", pref{Theme: "dark", Zoom: 125}); err != nil {
		t.Fatal(err)
	}
	gotPref, ok, err := tab.Get(ctx, "ui")
	if err != nil || !ok || gotPref.Theme != "dark" || gotPref.Zoom != 125 {
		t.Fatalf("ForPackage Get = (%+v, %v, %v)", gotPref, ok, err)
	}
	m, err := tab.Map(ctx)
	if err != nil || len(m) != 1 || m["ui"].Zoom != 125 {
		t.Fatalf("ForPackage Map = (%+v, %v)", m, err)
	}
	if err := tab.Delete(ctx, "ui"); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := tab.Get(ctx, "ui"); err != nil || ok {
		t.Fatalf("after delete: ok=%v err=%v", ok, err)
	}

	// 2. Cookies (regular, partitioned, priority, used, prune, delete)
	now := time.Now().UnixMilli()
	c1 := store.WebCookie{
		Domain: "example.com", Path: "/", Name: "sid", Value: "abc",
		HostOnly: true, Secure: true, HttpOnly: true, SameSite: 2,
		ExpiresMS: now + 60_000, CreatedMS: now, Priority: store.CookieHigh,
		SourceScheme: 2, SourcePort: 443, SourceType: 1,
	}
	c2 := store.WebCookie{
		Domain: "cdn.example", Path: "/", Name: "p", Value: "1",
		HostOnly: false, Secure: true, PartitionKey: "https://top.example cross-site",
		ExpiresMS: now + 60_000, CreatedMS: now, Priority: store.CookieLow,
	}
	cExp := store.WebCookie{
		Domain: "old.example", Path: "/", Name: "gone", Value: "x",
		HostOnly: true, ExpiresMS: now - 1000, CreatedMS: now - 5000,
	}
	for _, c := range []store.WebCookie{c1, c2, cExp} {
		if err := st.WebCookiePut(ctx, c); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.WebCookiePrune(ctx, now); err != nil {
		t.Fatal(err)
	}
	loaded, err := st.WebCookiesLoad(ctx, now)
	if err != nil || len(loaded) != 2 {
		t.Fatalf("WebCookiesLoad = (%d, %v), want 2", len(loaded), err)
	}
	c1.LastAccessMS = now + 500
	if err := st.WebCookiesUsed(ctx, []store.WebCookie{c1}); err != nil {
		t.Fatal(err)
	}
	if err := st.WebCookieDelete(ctx, c2); err != nil {
		t.Fatal(err)
	}
	loaded, err = st.WebCookiesLoad(ctx, now)
	if err != nil || len(loaded) != 1 || loaded[0].Priority != store.CookieHigh || loaded[0].LastAccessMS != now+500 {
		t.Fatalf("after cookie delete/used = %+v, %v", loaded, err)
	}

	// 3. localStorage
	if err := st.WebStorageSet(ctx, "https://persist.test", "k", "v1"); err != nil {
		t.Fatal(err)
	}
	if err := st.WebStorageSet(ctx, "https://persist.test", "k2", "v2"); err != nil {
		t.Fatal(err)
	}
	ls, err := st.WebStorageList(ctx, "https://persist.test")
	if err != nil || len(ls) != 2 || ls["k"] != "v1" || ls["k2"] != "v2" {
		t.Fatalf("WebStorageList = (%v, %v)", ls, err)
	}
	if err := st.WebStorageDelete(ctx, "https://persist.test", "k2"); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := st.WebStorageGet(ctx, "https://persist.test", "k2"); err != nil || ok {
		t.Fatalf("deleted key still present: ok=%v err=%v", ok, err)
	}

	// 4. OPFS files
	if err := st.SaveWebFiles(ctx, "https://files.test", nil, []store.WebFile{
		{Path: "dir", Dir: true, Modified: now},
		{Path: "dir/a.txt", Dir: false, Modified: now, Data: []byte("hello opfs")},
	}); err != nil {
		t.Fatal(err)
	}
	files, err := st.WebFiles(ctx, "https://files.test")
	if err != nil || len(files) != 2 || files[1].Size != 10 {
		t.Fatalf("WebFiles = (%+v, %v)", files, err)
	}
	data, err := st.WebFileData(ctx, "https://files.test", "dir/a.txt")
	if err != nil || string(data) != "hello opfs" {
		t.Fatalf("WebFileData = (%q, %v)", data, err)
	}

	// 5. Service workers & CacheStorage
	site := store.WebWorkerSiteOf("https://sw.test^https://top.test")
	if site.Key() != "https://sw.test^https://top.test" {
		t.Fatalf("WebWorkerSite.Key = %q", site.Key())
	}
	if err := st.SaveWebWorkersTx(ctx, func(tx store.WorkerTx) {
		tx.Used(site, now)
		tx.PutWorker(site, "https://sw.test/", `{"scope":"/"}`)
		tx.PutCache(site, 10, "v1")
		tx.PutEntry(10, store.WebCacheEntry{ID: 11, URL: "https://sw.test/a", Meta: "{}", Size: 5}, []byte("hello"))
	}); err != nil {
		t.Fatal(err)
	}
	sites, last, err := st.WebWorkerSites(ctx)
	if err != nil || len(sites) != 1 || sites[0].Bytes != 5 || last != 11 {
		t.Fatalf("WebWorkerSites = (%+v, %d, %v)", sites, last, err)
	}
	ws, cs, err := st.WebWorkers(ctx, site)
	if err != nil || len(ws) != 1 || len(cs) != 1 || len(cs[0].Entries) != 1 {
		t.Fatalf("WebWorkers = (%+v, %+v, %v)", ws, cs, err)
	}
	body, err := st.WebCacheBody(ctx, 11)
	if err != nil || string(body) != "hello" {
		t.Fatalf("WebCacheBody = (%q, %v)", body, err)
	}

	// 6. Blob cache & icons
	ic := st.WebCache(store.IconCache)
	if err := ic.Put(ctx, "https://example.com/favicon.ico", []byte("ICO"), map[string]string{"ct": "image/x-icon"}); err != nil {
		t.Fatal(err)
	}
	if err := st.WebIconPage(ctx, "https://example.com/index", "https://example.com/favicon.ico"); err != nil {
		t.Fatal(err)
	}
	gotIcon, ok, err := ic.Get(ctx, "https://example.com/favicon.ico")
	if err != nil || !ok || string(gotIcon.Value) != "ICO" {
		t.Fatalf("Cache.Get = (%+v, %v, %v)", gotIcon, ok, err)
	}
	pageIcons, err := st.WebIcons(ctx, "https://example.com/index")
	if err != nil || len(pageIcons) != 1 {
		t.Fatalf("WebIcons = (%v, %v)", pageIcons, err)
	}
	hostIcons, err := st.WebIconsOfHost(ctx, "example.com")
	if err != nil || len(hostIcons) != 1 {
		t.Fatalf("WebIconsOfHost = (%v, %v)", hostIcons, err)
	}

	// 7. IndexedDB
	saver := st.IDB(ctx)
	if err := saver.SaveIDB("https://idb.test", "app", idb.Change{
		Version: 2,
		Meta:    `{"stores":[]}`,
		Put:     []idb.Record{{Store: 1, Key: "k1", Value: "v1", IndexKeys: ""}},
	}); err != nil {
		t.Fatal(err)
	}
	saved, err := saver.LoadIDB("https://idb.test", "app")
	if err != nil || saved == nil || saved.Version != 2 || len(saved.Records) != 1 {
		t.Fatalf("LoadIDB = (%+v, %v)", saved, err)
	}
	list, err := saver.ListIDB("https://idb.test")
	if err != nil || list["app"] != 2 {
		t.Fatalf("ListIDB = (%v, %v)", list, err)
	}
	sz, err := saver.SizeIDB("https://idb.test")
	if err != nil || sz != 4 {
		t.Fatalf("SizeIDB = (%d, %v)", sz, err)
	}
	if err := saver.DeleteIDB("https://idb.test", "app"); err != nil {
		t.Fatal(err)
	}

	// 8. Passkeys (encrypted round-trip)
	pk := store.WebPasskey{
		CredentialID:   []byte("cred-1"),
		RPID:           "example.com",
		UserHandle:     []byte("user-1"),
		UserName:       "alice",
		UserDisplay:    "Alice",
		Algorithm:      -7,
		PrivateKey:     []byte("secret-der-key"),
		PRFSecret:      bytes.Repeat([]byte{0x42}, 64),
		SignCount:      1,
		Resident:       true,
		BackupEligible: true,
	}
	if err := st.WebPasskeySave(ctx, pk); err != nil {
		t.Fatal(err)
	}
	pks, err := st.WebPasskeysOf(ctx, "example.com")
	if err != nil || len(pks) != 1 || string(pks[0].PrivateKey) != "secret-der-key" || len(pks[0].PRFSecret) != 64 {
		t.Fatalf("WebPasskeysOf = (%+v, %v)", pks, err)
	}
	if err := st.WebPasskeyUse(ctx, "example.com", pk.CredentialID, 2, []byte("blob-data"), true); err != nil {
		t.Fatal(err)
	}
	if err := st.WebPasskeyUpdateUser(ctx, "example.com", pk.UserHandle, "alice2", "Alice Two"); err != nil {
		t.Fatal(err)
	}
	pks, err = st.WebPasskeysOf(ctx, "example.com")
	if err != nil || len(pks) != 1 || pks[0].SignCount != 2 || string(pks[0].LargeBlob) != "blob-data" || pks[0].UserName != "alice2" {
		t.Fatalf("after Use/UpdateUser = (%+v, %v)", pks, err)
	}
	if err := st.WebPasskeyDeleteForRP(ctx, "example.com", pk.CredentialID); err != nil {
		t.Fatal(err)
	}
	pks, err = st.WebPasskeysOf(ctx, "example.com")
	if err != nil || len(pks) != 0 {
		t.Fatalf("after DeleteForRP = (%+v, %v)", pks, err)
	}

	// 9. Origins tracking
	origins, err := st.WebOrigins(ctx, time.Time{})
	if err != nil || len(origins) == 0 {
		t.Fatalf("WebOrigins = (%v, %v)", origins, err)
	}
	if err := st.WebOriginsForget(ctx, time.Time{}); err != nil {
		t.Fatal(err)
	}

	// 10. Room for memory returns ErrUnsupported
	if !fileBacked {
		if _, _, err := st.Room(ctx); !errors.Is(err, errors.ErrUnsupported) {
			t.Fatalf("memory Room err = %v, want ErrUnsupported", err)
		}
	}
}
