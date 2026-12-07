package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/red-copilot/harness/platform/protocol"
	platformstore "github.com/red-copilot/harness/platform/store"
	sqlitestore "github.com/red-copilot/harness/platform/store/sqlite"
)

func TestHTTPPackCatalogIsSortedAndReadableByAllRoles(t *testing.T) {
	lister := PackListerFunc(func(context.Context) ([]protocol.PackCatalogEntry, error) {
		return []protocol.PackCatalogEntry{
			{ID: "pentest", Version: "1", Actions: []protocol.PackActionView{
				{Name: "explore", RequiredCapabilities: []string{"pentest"}},
			}},
			{ID: "generic", Version: "1", Actions: []protocol.PackActionView{
				{Name: "bootstrap"},
				{Name: "explore", RequiredCapabilities: []string{"search"}},
			}},
		}, nil
	})
	api := newPackCatalogServer(t, WithPackLister(lister))

	if recorder := packCatalogRequest(api, ""); recorder.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous packs status = %d body=%s", recorder.Code, recorder.Body.String())
	}
	for _, token := range []string{adminToken, consumerToken, workerToken, readToken} {
		recorder := packCatalogRequest(api, token)
		if recorder.Code != http.StatusOK {
			t.Fatalf("%s packs status = %d body=%s", token, recorder.Code, recorder.Body.String())
		}
		var catalog protocol.PackCatalog
		if err := json.Unmarshal(recorder.Body.Bytes(), &catalog); err != nil {
			t.Fatal(err)
		}
		want := []protocol.PackCatalogEntry{
			{ID: "generic", Version: "1", Actions: []protocol.PackActionView{
				{Name: "bootstrap", RequiredCapabilities: []string{}},
				{Name: "explore", RequiredCapabilities: []string{"search"}},
			}},
			{ID: "pentest", Version: "1", Actions: []protocol.PackActionView{
				{Name: "explore", RequiredCapabilities: []string{"pentest"}},
			}},
		}
		if !reflect.DeepEqual(catalog.Packs, want) {
			t.Fatalf("%s catalog = %+v, want %+v", token, catalog.Packs, want)
		}
	}
}

func TestHTTPPackCatalogReturnsEmptyWhenUnconfigured(t *testing.T) {
	api := newPackCatalogServer(t)
	recorder := packCatalogRequest(api, readToken)
	if recorder.Code != http.StatusOK || recorder.Body.String() != "{\"packs\":[]}\n" {
		t.Fatalf("unconfigured packs = %d %q", recorder.Code, recorder.Body.String())
	}
}

func newPackCatalogServer(t *testing.T, options ...Option) *Server {
	t.Helper()
	database, err := sqlitestore.OpenFresh(filepath.Join(t.TempDir(), "packs.db"))
	if err != nil {
		t.Fatal(err)
	}
	store, err := sqlitestore.NewStore(database)
	if err != nil {
		_ = database.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	base := []Option{
		WithToken(adminToken, platformstore.Principal{Actor: "admin-1", Role: protocol.RoleAdmin}),
		WithToken(consumerToken, platformstore.Principal{Actor: "consumer-1", Role: protocol.RoleConsumer}),
		WithToken(workerToken, platformstore.Principal{Actor: "worker-1", Role: protocol.RoleWorker}),
		WithToken(readToken, platformstore.Principal{Actor: "read-1", Role: protocol.RoleRead}),
	}
	api, err := New(store, append(base, options...)...)
	if err != nil {
		t.Fatal(err)
	}
	return api
}

func packCatalogRequest(api http.Handler, token string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(http.MethodGet, "/v1/packs", nil)
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	recorder := httptest.NewRecorder()
	api.ServeHTTP(recorder, request)
	return recorder
}
