//go:build unit

package service

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type pelicanExternalStore struct{ settingPublicRepoStub }

func (r *pelicanExternalStore) Set(_ context.Context, key, value string) error {
	r.values[key] = value
	return nil
}

type pelicanExternalTestGroups []Group

func (g pelicanExternalTestGroups) ListActive(context.Context) ([]Group, error) { return g, nil }
func (g pelicanExternalTestGroups) GetByIDLite(_ context.Context, id int64) (*Group, error) {
	for i := range g {
		if g[i].ID == id {
			return &g[i], nil
		}
	}
	return nil, nil
}

type pelicanExternalTransport func(*http.Request) (*http.Response, error)

func (f pelicanExternalTransport) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func pelicanExternalResponse(status int, body string) (*http.Response, error) {
	return &http.Response{StatusCode: status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}, nil
}

const pelicanExternalFixtureManifest = `{"code":0,"data":{"schema_version":1,"enabled":true,"groups":[
  {"id":7,"name":"Remote original name","platform":"other","items":[
    {"id":9,"group_id":7,"model_id":"model-a","status":"success","generated_at":"2026-12-20T12:00:00Z","content_url":"https://unused.example.test/file"},
    {"id":8,"group_id":7,"status":"failed","generated_at":"2026-12-20T12:00:00Z"}
  ]},
  {"id":4,"name":"Unmapped group","items":[{"id":1,"group_id":4,"status":"success","generated_at":"2026-12-20T12:00:00Z"}]}
]}}`

func TestPelicanExternalSourceMapsWorksAndCachesReads(t *testing.T) {
	ctx := context.Background()
	repo := &pelicanExternalStore{settingPublicRepoStub{values: map[string]string{}}}
	local := pelicanExternalTestGroups{{ID: 11, Name: "Local group", Platform: "openai", Status: "active"}}
	source := newPelicanExternalSource(repo, local, nil, reversibleEncryptor{}, true)
	token := "fixture-api-token"
	input := PelicanExternalSourceInput{Enabled: true, Origin: "https://Source.Example.test/", APIKey: &token, Mappings: []PelicanExternalGroupMapping{{ExternalGroupID: 7, LocalGroupID: 11, ExternalGroupName: "Remote original name"}}}

	snapshotCalls, itemCalls := 0, 0
	source.client.Transport = pelicanExternalTransport(func(req *http.Request) (*http.Response, error) {
		require.Equal(t, "source.example.test", req.URL.Host)
		require.Equal(t, http.MethodGet, req.Method)
		require.Equal(t, "Bearer "+token, req.Header.Get("Authorization"))
		switch req.URL.Path {
		case pelicanExternalPath:
			snapshotCalls++
			return pelicanExternalResponse(http.StatusOK, pelicanExternalFixtureManifest)
		case pelicanExternalPath + "/items/9":
			itemCalls++
			return pelicanExternalResponse(http.StatusOK, `{"code":0,"data":{"id":9,"group_id":7,"status":"success","response_text":"<svg></svg>"}}`)
		default:
			t.Fatalf("unexpected GET path %q", req.URL.Path)
			return nil, nil
		}
	})

	options, err := source.Test(ctx, input)
	require.NoError(t, err)
	require.Equal(t, []PelicanExternalGroupOption{{ID: 7, Name: "Remote original name", ItemCount: 1}, {ID: 4, Name: "Unmapped group", ItemCount: 1}}, options)
	require.Empty(t, repo.values, "testing the connection must not save a key or configure the gallery")
	settings, err := source.Save(ctx, input)
	require.NoError(t, err)
	require.Equal(t, "https://source.example.test", settings.Origin)
	require.Equal(t, []PelicanExternalGroupMapping{{ExternalGroupID: 7, LocalGroupID: 11, ExternalGroupName: "Remote original name"}}, settings.Mappings)
	require.True(t, settings.APIKeyConfigured)
	adminJSON, err := json.Marshal(settings)
	require.NoError(t, err)
	require.NotContains(t, string(adminJSON), token)
	stored, err := source.read(ctx)
	require.NoError(t, err)
	require.NotEqual(t, token, stored.Ciphertext)

	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	view := &PelicanShowcaseView{Enabled: true, MaxItems: 20, RetentionDays: 7, Groups: []*PelicanShowcaseGroup{{ID: 11, Name: "Local group", Platform: "openai", Items: []*PelicanShowcaseItem{{ID: 9, GroupID: 11, GeneratedAt: now}}}}}
	source.AppendTo(ctx, view, now)
	require.Len(t, view.Groups, 1)
	require.Equal(t, "Local group", view.Groups[0].Name)
	require.Equal(t, "openai", view.Groups[0].Platform)
	require.Len(t, view.Groups[0].Items, 2)
	imported := view.Groups[0].Items[1]
	require.EqualValues(t, -9, imported.ID)
	require.EqualValues(t, 11, imported.GroupID)
	require.Empty(t, imported.ResponseText)
	galleryJSON, err := json.Marshal(view)
	require.NoError(t, err)
	for _, private := range []string{token, "Remote original name", "Unmapped group", "source.example.test"} {
		require.NotContains(t, string(galleryJSON), private)
	}

	runtime := PelicanShowcaseRuntime{Enabled: true, Config: PelicanShowcaseConfig{MaxItems: 20}}
	for i := 0; i < 2; i++ {
		body, err := source.Item(ctx, -9, view.ExternalRevision, runtime, now)
		require.NoError(t, err)
		require.Equal(t, "<svg></svg>", body.ResponseText)
		require.EqualValues(t, 11, body.GroupID)
	}
	_, err = source.Item(ctx, -1, view.ExternalRevision, runtime, now)
	require.ErrorIs(t, err, ErrPelicanShowcaseItemNotFound)
	_, err = source.Item(ctx, -9, "previous-revision", runtime, now)
	require.ErrorIs(t, err, ErrPelicanShowcaseItemNotFound)
	require.Equal(t, 2, snapshotCalls, "one admin test request and one shared gallery refresh")
	require.Equal(t, 1, itemCalls)

	input.Enabled, input.APIKey = false, nil
	settings, err = source.Save(ctx, input)
	require.NoError(t, err)
	require.True(t, settings.APIKeyConfigured)
	_, err = source.Item(ctx, -9, view.ExternalRevision, runtime, now)
	require.ErrorIs(t, err, ErrPelicanShowcaseItemNotFound)
	input.Origin = "https://different.example.test"
	settings, err = source.Save(ctx, input)
	require.NoError(t, err)
	require.False(t, settings.APIKeyConfigured, "a stored key must never follow a change of origin")
}

func TestPelicanExternalSourceTestDoesNotRequireMappings(t *testing.T) {
	ctx := context.Background()
	repo := &pelicanExternalStore{settingPublicRepoStub{values: map[string]string{}}}
	source := newPelicanExternalSource(repo, nil, nil, reversibleEncryptor{}, true)
	token := "fixture-api-token"
	source.client.Transport = pelicanExternalTransport(func(req *http.Request) (*http.Response, error) {
		require.Equal(t, pelicanExternalPath, req.URL.Path)
		require.Equal(t, "Bearer "+token, req.Header.Get("Authorization"))
		return pelicanExternalResponse(http.StatusOK, pelicanExternalFixtureManifest)
	})

	options, err := source.Test(ctx, PelicanExternalSourceInput{
		Origin:   "https://source.example.test/api/v1/public/pelican-showcase",
		APIKey:   &token,
		Mappings: nil,
	})
	require.NoError(t, err)
	require.Len(t, options, 2)
	require.Empty(t, repo.values, "testing the connection must not save settings")
}

func TestPelicanExternalFailureKeepsLocalGallery(t *testing.T) {
	ctx := context.Background()
	repo := &pelicanExternalStore{settingPublicRepoStub{values: map[string]string{}}}
	source := newPelicanExternalSource(repo, pelicanExternalTestGroups{{ID: 1, Status: "active"}}, nil, reversibleEncryptor{}, true)
	key := "test-key"
	input := PelicanExternalSourceInput{Enabled: true, Origin: "https://sub2.example.test", APIKey: &key, Mappings: []PelicanExternalGroupMapping{{ExternalGroupID: 7, LocalGroupID: 1}}}
	_, err := source.Save(ctx, input)
	require.NoError(t, err)
	calls := 0
	source.client.Transport = pelicanExternalTransport(func(req *http.Request) (*http.Response, error) {
		calls++
		return pelicanExternalResponse(http.StatusForbidden, `{"message":"This must not be forwarded"}`)
	})
	for i := 0; i < 2; i++ {
		view := &PelicanShowcaseView{Enabled: true, MaxItems: 20, Groups: []*PelicanShowcaseGroup{{ID: 1, Name: "Local"}}}
		source.AppendTo(ctx, view, time.Now())
		require.True(t, view.ExternalUnavailable)
		require.Len(t, view.Groups, 1)
		require.Equal(t, "Local", view.Groups[0].Name)
	}
	require.Equal(t, 1, calls, "failures must also be cached to avoid hammering a failing upstream")
}

func TestPelicanExternalSourceRequiresPersistentKeyToSave(t *testing.T) {
	ctx := context.Background()
	repo := &pelicanExternalStore{settingPublicRepoStub{values: map[string]string{}}}
	source := newPelicanExternalSource(repo, nil, nil, reversibleEncryptor{}, false)
	key := "test-key"
	_, err := source.Save(ctx, PelicanExternalSourceInput{Origin: "https://sub2.example.test", APIKey: &key})
	require.ErrorContains(t, err, "TOTP_ENCRYPTION_KEY")
	require.Empty(t, repo.values)
}

type pelicanExternalCacheFake struct {
	last  map[string]time.Time
	items []PelicanExternalCachedItem
}

func (c *pelicanExternalCacheFake) LastSync(_ context.Context, revision string) (time.Time, error) {
	return c.last[revision], nil
}
func (c *pelicanExternalCacheFake) Replace(_ context.Context, revision string, items []PelicanExternalCachedItem, syncedAt time.Time) error {
	c.items = append([]PelicanExternalCachedItem(nil), items...)
	if c.last == nil {
		c.last = make(map[string]time.Time)
	}
	c.last[revision] = syncedAt
	return nil
}
func (c *pelicanExternalCacheFake) List(_ context.Context, revision string) ([]PelicanExternalCachedItem, error) {
	items := make([]PelicanExternalCachedItem, 0, len(c.items))
	for _, item := range c.items {
		if item.Revision == revision {
			items = append(items, item)
		}
	}
	return items, nil
}
func (c *pelicanExternalCacheFake) Get(_ context.Context, revision string, groupID, itemID int64) (*PelicanExternalCachedItem, error) {
	for i := range c.items {
		if c.items[i].Revision == revision && c.items[i].ExternalGroupID == groupID && -c.items[i].Item.ID == itemID {
			item := c.items[i]
			return &item, nil
		}
	}
	return nil, nil
}

func TestPelicanExternalSyncCopiesWorksLocallyAtConfiguredFrequency(t *testing.T) {
	ctx := context.Background()
	settings := &pelicanExternalStore{settingPublicRepoStub{values: map[string]string{}}}
	local := pelicanExternalTestGroups{{ID: 11, Name: "Local group", Platform: "openai", Status: "active"}}
	cache := &pelicanExternalCacheFake{last: make(map[string]time.Time)}
	source := newPelicanExternalSource(settings, local, cache, reversibleEncryptor{}, true)
	key := "fixture-api-token"
	_, err := source.Save(ctx, PelicanExternalSourceInput{
		Enabled: true, Origin: "https://source.example.test", APIKey: &key, SyncIntervalMinutes: 1,
		Mappings: []PelicanExternalGroupMapping{{ExternalGroupID: 7, LocalGroupID: 11}},
	})
	require.NoError(t, err)
	manifestCalls, itemCalls := 0, 0
	source.client.Transport = pelicanExternalTransport(func(req *http.Request) (*http.Response, error) {
		switch req.URL.Path {
		case pelicanExternalPath:
			manifestCalls++
			return pelicanExternalResponse(http.StatusOK, pelicanExternalFixtureManifest)
		case pelicanExternalPath + "/items/9":
			itemCalls++
			return pelicanExternalResponse(http.StatusOK, `{"code":0,"data":{"id":9,"group_id":7,"status":"success","response_text":"<svg data-saved=\"yes\"></svg>"}}`)
		default:
			t.Fatalf("unexpected GET path %q", req.URL.Path)
			return nil, nil
		}
	})

	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	runtime := PelicanShowcaseRuntime{Enabled: true, Config: PelicanShowcaseConfig{MaxItems: 20}}
	require.NoError(t, source.SyncIfDue(ctx, runtime, now))
	require.Len(t, cache.items, 1)
	require.Equal(t, "<svg data-saved=\"yes\"></svg>", cache.items[0].Item.ResponseText)
	require.EqualValues(t, 11, cache.items[0].LocalGroupID)

	view := &PelicanShowcaseView{Enabled: true, MaxItems: 20, Groups: []*PelicanShowcaseGroup{}}
	source.AppendTo(ctx, view, now)
	require.Len(t, view.Groups, 1)
	require.Equal(t, "Local group", view.Groups[0].Name)
	require.Len(t, view.Groups[0].Items, 1)
	require.EqualValues(t, -9, view.Groups[0].Items[0].ID)
	body, err := source.Item(ctx, -9, view.ExternalRevision, runtime, now)
	require.NoError(t, err)
	require.Equal(t, "<svg data-saved=\"yes\"></svg>", body.ResponseText)
	require.Equal(t, 1, itemCalls)
	_, err = source.Item(ctx, -999, view.ExternalRevision, runtime, now)
	require.ErrorIs(t, err, ErrPelicanShowcaseItemNotFound)
	expiringRuntime := runtime
	expiringRuntime.Config.AutoCleanup = true
	expiringRuntime.Config.RetentionDays = 1
	_, err = source.Item(ctx, -9, view.ExternalRevision, expiringRuntime, now.Add(48*time.Hour))
	require.ErrorIs(t, err, ErrPelicanShowcaseItemNotFound)
	require.Equal(t, 1, manifestCalls, "detail reads must not trigger upstream requests")
	require.Equal(t, 1, itemCalls)

	require.NoError(t, source.SyncIfDue(ctx, runtime, now.Add(30*time.Second)))
	require.Equal(t, 1, manifestCalls, "sync interval should prevent an early upstream call")
	require.NoError(t, source.SyncIfDue(ctx, runtime, now.Add(90*time.Second)))
	require.Equal(t, 2, manifestCalls, "a due sync refreshes the manifest")
	require.Equal(t, 1, itemCalls, "saved response bodies should not be fetched again")
}

func TestPelicanExternalSyncIntervalDefaultsAndBounds(t *testing.T) {
	ctx := context.Background()
	repo := &pelicanExternalStore{settingPublicRepoStub{values: map[string]string{}}}
	source := newPelicanExternalSource(repo, nil, nil, reversibleEncryptor{}, true)
	settings, err := source.Save(ctx, PelicanExternalSourceInput{})
	require.NoError(t, err)
	require.Equal(t, pelicanExternalDefaultSyncMinutes, settings.SyncIntervalMinutes)
	_, err = source.Save(ctx, PelicanExternalSourceInput{SyncIntervalMinutes: pelicanExternalMaxSyncMinutes + 1})
	require.Error(t, err)
}
