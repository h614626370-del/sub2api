package service

import (
	"cmp"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/google/uuid"
	"golang.org/x/sync/singleflight"
)

const (
	SettingKeyPelicanExternalSource   = "pelican_showcase_external_source"
	pelicanExternalPath               = "/api/v1/public/pelican-showcase"
	pelicanExternalTimeout            = 5 * time.Second
	pelicanExternalTTL                = time.Minute
	pelicanExternalDefaultSyncMinutes = 5
	pelicanExternalMinSyncMinutes     = 1
	pelicanExternalMaxSyncMinutes     = 1440
	pelicanExternalMaxResponse        = 2 << 20
	pelicanExternalMaxCacheBytes      = 8 << 20
	pelicanExternalMaxID              = 1<<53 - 1 // JSON integers must be exact in the browser.
)

var (
	pelicanExternalHostname = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)+$`)
	pelicanExternalToken    = regexp.MustCompile(`^[!-~]{1,512}$`)
	errPelicanExternalRead  = infraerrors.New(http.StatusBadGateway, "PELICAN_EXTERNAL_READ_FAILED", "Could not read the external Pelican showcase")
	errPelicanExternalAuth  = infraerrors.New(http.StatusBadGateway, "PELICAN_EXTERNAL_ACCESS_DENIED", "The external site rejected access. Check its API key and published showcase settings.")
	errPelicanExternalOff   = infraerrors.New(http.StatusBadGateway, "PELICAN_EXTERNAL_DISABLED", "The external site has not enabled its showcase")
)

type PelicanExternalSourceSettings struct {
	Enabled             bool                          `json:"enabled"`
	Mappings            []PelicanExternalGroupMapping `json:"mappings"`
	Origin              string                        `json:"origin"`
	SyncIntervalMinutes int                           `json:"sync_interval_minutes"`
	APIKeyConfigured    bool                          `json:"api_key_configured"`
}

type PelicanExternalSourceInput struct {
	Enabled             bool                          `json:"enabled"`
	Mappings            []PelicanExternalGroupMapping `json:"mappings"`
	Origin              string                        `json:"origin"`
	SyncIntervalMinutes int                           `json:"sync_interval_minutes"`
	APIKey              *string                       `json:"api_key"` // Omit to retain for the same origin; empty clears it.
}

type PelicanExternalGroupMapping struct {
	ExternalGroupID   int64  `json:"external_group_id"`
	LocalGroupID      int64  `json:"local_group_id"`
	ExternalGroupName string `json:"external_group_name,omitempty"`
}

type PelicanExternalGroupOption struct {
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	ItemCount int    `json:"item_count"`
}

// PelicanExternalCachedItem is a successfully copied external result. The raw
// response is stored locally so gallery rendering no longer depends on the source.
type PelicanExternalCachedItem struct {
	Revision        string
	ExternalGroupID int64
	LocalGroupID    int64
	Item            PelicanShowcaseItem
}

type PelicanExternalShowcaseRepository interface {
	LastSync(context.Context, string) (time.Time, error)
	Replace(context.Context, string, []PelicanExternalCachedItem, time.Time) error
	List(context.Context, string) ([]PelicanExternalCachedItem, error)
	Get(context.Context, string, int64, int64) (*PelicanExternalCachedItem, error)
}

type pelicanExternalGroupReader interface {
	ListActive(context.Context) ([]Group, error)
	GetByIDLite(context.Context, int64) (*Group, error)
}

type pelicanExternalConfig struct {
	Enabled             bool                          `json:"enabled"`
	Mappings            []PelicanExternalGroupMapping `json:"mappings"`
	Origin              string                        `json:"origin"`
	SyncIntervalMinutes int                           `json:"sync_interval_minutes"`
	Ciphertext          string                        `json:"key_ciphertext"`
	Revision            string                        `json:"revision"`
}

func (c pelicanExternalConfig) settings() PelicanExternalSourceSettings {
	mappings := c.Mappings
	if mappings == nil {
		mappings = []PelicanExternalGroupMapping{}
	}
	interval := c.SyncIntervalMinutes
	if interval == 0 {
		interval = pelicanExternalDefaultSyncMinutes
	}
	return PelicanExternalSourceSettings{Enabled: c.Enabled, Mappings: mappings, Origin: c.Origin, SyncIntervalMinutes: interval, APIKeyConfigured: c.Ciphertext != ""}
}

type PelicanExternalSource struct {
	repo     SettingRepository
	groups   pelicanExternalGroupReader
	cache    PelicanExternalShowcaseRepository
	cipher   SecretEncryptor
	client   *http.Client
	fixedKey bool
	requests chan struct{}

	mu              sync.Mutex
	snapshot        *pelicanExternalSnapshot
	lastAttempt     time.Time
	attemptRevision string
	manifest        singleflight.Group
	sync            singleflight.Group
}

type pelicanExternalSnapshot struct {
	revision string
	expires  time.Time
	groups   []*PelicanShowcaseGroup
	err      error

	mu        sync.Mutex
	items     map[int64]PelicanShowcaseItem
	itemBytes int
	detail    singleflight.Group
}

func newPelicanExternalSource(repo SettingRepository, groups pelicanExternalGroupReader, cache PelicanExternalShowcaseRepository, cipher SecretEncryptor, fixedKey bool) *PelicanExternalSource {
	transport := newSSRFSafeHTTPTransport()
	transport.MaxConnsPerHost = 8
	transport.MaxResponseHeaderBytes = 64 << 10
	client := &http.Client{Timeout: pelicanExternalTimeout, Transport: transport}
	// Never follow a redirect carrying an upstream credential. The transport
	// resolves and dials validated addresses directly (no environment proxy).
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &PelicanExternalSource{repo: repo, groups: groups, cache: cache, cipher: cipher, client: client, fixedKey: fixedKey, requests: make(chan struct{}, 8)}
}

func (s *PelicanExternalSource) read(ctx context.Context) (pelicanExternalConfig, error) {
	var cfg pelicanExternalConfig
	values, err := s.repo.GetMultiple(ctx, []string{SettingKeyPelicanExternalSource})
	if err != nil || values[SettingKeyPelicanExternalSource] == "" {
		return cfg, err
	}
	if json.Unmarshal([]byte(values[SettingKeyPelicanExternalSource]), &cfg) != nil {
		return cfg, infraerrors.InternalServer("PELICAN_EXTERNAL_INVALID_SETTINGS", "Could not read the external source settings")
	}
	return cfg, nil
}

func (s *PelicanExternalSource) GetSettings(ctx context.Context) (PelicanExternalSourceSettings, error) {
	cfg, err := s.read(ctx)
	return cfg.settings(), err
}

func normalizePelicanExternalOrigin(raw string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	path := ""
	if err == nil {
		path = strings.TrimSuffix(u.Path, "/")
	}
	if err != nil || u.Scheme != "https" || u.User != nil || u.RawQuery != "" || u.ForceQuery ||
		u.Fragment != "" || u.RawPath != "" || (path != "" && path != pelicanExternalPath) ||
		(u.Port() != "" && u.Port() != "443") {
		return "", infraerrors.BadRequest("INVALID_PELICAN_EXTERNAL_ORIGIN", "Enter a public HTTPS site address or the full Pelican showcase API address, without a query")
	}
	host := strings.ToLower(u.Hostname())
	if len(host) > 253 || !pelicanExternalHostname.MatchString(host) || net.ParseIP(host) != nil || isBlockedHostname(host) ||
		strings.HasSuffix(host, ".local") || strings.HasSuffix(host, ".internal") {
		return "", infraerrors.BadRequest("INVALID_PELICAN_EXTERNAL_ORIGIN", "Enter a public HTTPS domain name")
	}
	return "https://" + host, nil
}

func (s *PelicanExternalSource) prepare(ctx context.Context, in PelicanExternalSourceInput) (pelicanExternalConfig, error) {
	previous, err := s.read(ctx)
	if err != nil {
		return previous, err
	}
	next := pelicanExternalConfig{Enabled: in.Enabled, Mappings: slices.Clone(in.Mappings), SyncIntervalMinutes: in.SyncIntervalMinutes}
	if next.SyncIntervalMinutes == 0 {
		next.SyncIntervalMinutes = pelicanExternalDefaultSyncMinutes
	}
	if next.SyncIntervalMinutes < pelicanExternalMinSyncMinutes || next.SyncIntervalMinutes > pelicanExternalMaxSyncMinutes {
		return next, infraerrors.BadRequest("INVALID_PELICAN_EXTERNAL_SYNC_INTERVAL", "Sync interval must be between 1 and 1440 minutes")
	}
	for i := range next.Mappings {
		name := strings.TrimSpace(next.Mappings[i].ExternalGroupName)
		if len(name) > 512 {
			return next, infraerrors.BadRequest("INVALID_PELICAN_EXTERNAL_MAPPINGS", "External group names must be 512 bytes or fewer")
		}
		next.Mappings[i].ExternalGroupName = name
	}
	if strings.TrimSpace(in.Origin) != "" {
		next.Origin, err = normalizePelicanExternalOrigin(in.Origin)
		if err != nil {
			return next, err
		}
	}
	if next.Origin != "" && next.Origin == previous.Origin {
		next.Ciphertext = previous.Ciphertext
	}
	if in.APIKey != nil {
		key := strings.TrimSpace(*in.APIKey)
		if key == "" {
			next.Ciphertext = ""
		} else {
			if next.Origin == "" || !pelicanExternalToken.MatchString(key) {
				return next, infraerrors.BadRequest("INVALID_PELICAN_EXTERNAL_KEY", "Enter the site address and a valid API key")
			}
			next.Ciphertext, err = s.cipher.Encrypt(key)
			if err != nil {
				return next, infraerrors.InternalServer("PELICAN_EXTERNAL_SECRET_ERROR", "Could not protect the external API key")
			}
		}
	}
	if next.Enabled && (next.Origin == "" || next.Ciphertext == "") {
		return next, infraerrors.BadRequest("INCOMPLETE_PELICAN_EXTERNAL_SOURCE", "Enter the HTTPS site address and API key")
	}
	return next, nil
}

func (s *PelicanExternalSource) Save(ctx context.Context, in PelicanExternalSourceInput) (PelicanExternalSourceSettings, error) {
	cfg, err := s.prepare(ctx, in)
	if err != nil {
		return cfg.settings(), err
	}
	if cfg.Ciphertext != "" && !s.fixedKey && (cfg.Enabled || in.APIKey != nil) {
		return cfg.settings(), infraerrors.BadRequest("PELICAN_EXTERNAL_ENCRYPTION_REQUIRED", "Configure a persistent TOTP_ENCRYPTION_KEY on the server before saving the external API key")
	}
	if err := s.validateMappings(ctx, cfg); err != nil {
		return cfg.settings(), err
	}
	cfg.Revision = uuid.NewString()
	body, err := json.Marshal(cfg)
	if err != nil {
		return cfg.settings(), err
	}
	return cfg.settings(), s.repo.Set(ctx, SettingKeyPelicanExternalSource, string(body))
}

func (s *PelicanExternalSource) validateMappings(ctx context.Context, cfg pelicanExternalConfig) error {
	if len(cfg.Mappings) == 0 && !cfg.Enabled {
		return nil
	}
	if len(cfg.Mappings) == 0 || len(cfg.Mappings) > 100 {
		return infraerrors.BadRequest("INVALID_PELICAN_EXTERNAL_MAPPINGS", "Map between 1 and 100 external groups to local groups")
	}
	var active map[int64]*Group
	if cfg.Enabled {
		var err error
		active, err = s.activeLocalGroups(ctx)
		if err != nil {
			return err
		}
	}
	seen := make(map[int64]bool, len(cfg.Mappings))
	for _, mapping := range cfg.Mappings {
		id := mapping.ExternalGroupID
		if id <= 0 || id > pelicanExternalMaxID || seen[id] || mapping.LocalGroupID <= 0 || mapping.LocalGroupID > pelicanExternalMaxID || (cfg.Enabled && active[mapping.LocalGroupID] == nil) {
			return infraerrors.BadRequest("INVALID_PELICAN_EXTERNAL_MAPPINGS", "Each external group must map to an active local group")
		}
		seen[id] = true
	}
	return nil
}

func (s *PelicanExternalSource) activeLocalGroups(ctx context.Context) (map[int64]*Group, error) {
	groups, err := s.groups.ListActive(ctx)
	if err != nil {
		return nil, err
	}
	byID := make(map[int64]*Group, len(groups))
	for i := range groups {
		byID[groups[i].ID] = &groups[i]
	}
	return byID, nil
}

// Test reads only the manifest, using the draft config, without saving or warming the live cache.
func (s *PelicanExternalSource) Test(ctx context.Context, in PelicanExternalSourceInput) ([]PelicanExternalGroupOption, error) {
	cfg, err := s.prepare(ctx, in)
	if err != nil {
		return nil, err
	}
	// Testing a connection must not require any group mapping or change the
	// draft's enabled state. It still needs a usable origin and API key before
	// attempting the upstream request.
	if cfg.Origin == "" || cfg.Ciphertext == "" {
		return nil, infraerrors.BadRequest("INCOMPLETE_PELICAN_EXTERNAL_SOURCE", "Enter the HTTPS site address and API key")
	}
	groups, err := s.fetchManifest(ctx, cfg)
	if err != nil {
		return nil, err
	}
	options := make([]PelicanExternalGroupOption, 0, len(groups))
	for _, group := range groups {
		options = append(options, PelicanExternalGroupOption{ID: -group.ID, Name: group.Name, ItemCount: len(group.Items)})
	}
	return options, nil
}

func (s *PelicanExternalSource) readJSON(ctx context.Context, cfg pelicanExternalConfig, path string, out any) error {
	origin, err := normalizePelicanExternalOrigin(cfg.Origin)
	if err != nil {
		return errPelicanExternalRead
	}
	key, err := s.cipher.Decrypt(cfg.Ciphertext)
	if err != nil || !pelicanExternalToken.MatchString(key) {
		return errPelicanExternalAuth
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, origin+pelicanExternalPath+path, nil)
	if err != nil {
		return errPelicanExternalRead
	}
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Accept", "application/json")
	select {
	case s.requests <- struct{}{}:
		defer func() { <-s.requests }()
	default:
		return errPelicanExternalRead
	}
	res, err := s.client.Do(req)
	if err != nil {
		return errPelicanExternalRead
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusUnauthorized || res.StatusCode == http.StatusForbidden {
		return errPelicanExternalAuth
	}
	if res.StatusCode != http.StatusOK {
		return errPelicanExternalRead
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, pelicanExternalMaxResponse+1))
	if err != nil || len(body) > pelicanExternalMaxResponse {
		return errPelicanExternalRead
	}
	var envelope struct {
		Code *int            `json:"code"`
		Data json.RawMessage `json:"data"`
	}
	if json.Unmarshal(body, &envelope) != nil || envelope.Code == nil || *envelope.Code != 0 ||
		len(envelope.Data) == 0 || string(envelope.Data) == "null" || json.Unmarshal(envelope.Data, out) != nil {
		return errPelicanExternalRead
	}
	return nil
}

func (s *PelicanExternalSource) fetchManifest(ctx context.Context, cfg pelicanExternalConfig) ([]*PelicanShowcaseGroup, error) {
	var manifest struct {
		Version int  `json:"schema_version"`
		Enabled bool `json:"enabled"`
		Groups  []struct {
			ID       int64  `json:"id"`
			Name     string `json:"name"`
			Platform string `json:"platform"`
			Items    []struct {
				PelicanShowcaseItem
				Status string `json:"status"`
			} `json:"items"`
		} `json:"groups"`
	}
	if err := s.readJSON(ctx, cfg, "", &manifest); err != nil {
		return nil, err
	}
	if manifest.Version != 1 {
		return nil, errPelicanExternalRead
	}
	if !manifest.Enabled {
		return nil, errPelicanExternalOff
	}
	groups := make([]*PelicanShowcaseGroup, 0, min(len(manifest.Groups), 100))
	seenGroups, seenItems := map[int64]bool{}, map[int64]bool{}
	for _, group := range manifest.Groups {
		if len(groups) >= 100 || len(seenItems) >= 1000 {
			break
		}
		if group.ID <= 0 || group.ID > pelicanExternalMaxID || seenGroups[group.ID] {
			continue
		}
		seenGroups[group.ID] = true
		next := &PelicanShowcaseGroup{ID: -group.ID, Name: group.Name, Platform: group.Platform, Items: []*PelicanShowcaseItem{}}
		for _, remote := range group.Items {
			if len(next.Items) >= PelicanShowcaseMaxItemsLimit || len(seenItems) >= 1000 {
				break
			}
			item := remote.PelicanShowcaseItem
			if remote.Status != "success" || item.ID <= 0 || item.ID > pelicanExternalMaxID || seenItems[item.ID] || item.GroupID != group.ID || item.GeneratedAt.IsZero() {
				continue
			}
			seenItems[item.ID] = true
			item.ID, item.GroupID, item.ResponseText = -item.ID, -item.GroupID, ""
			next.Items = append(next.Items, &item)
		}
		slices.SortFunc(next.Items, comparePelicanExternalItems)
		groups = append(groups, next)
	}
	return groups, nil
}

func comparePelicanExternalItems(a, b *PelicanShowcaseItem) int {
	if diff := b.GeneratedAt.Compare(a.GeneratedAt); diff != 0 {
		return diff
	}
	if a.ID > 0 && b.ID < 0 {
		return -1
	}
	if a.ID < 0 && b.ID > 0 {
		return 1
	}
	if a.ID < 0 && b.ID < 0 {
		return cmp.Compare(a.ID, b.ID)
	}
	return cmp.Compare(b.ID, a.ID)
}

func (s *PelicanExternalSource) current(ctx context.Context, cfg pelicanExternalConfig) (*pelicanExternalSnapshot, error) {
	val, _, _ := s.manifest.Do(cfg.Revision, func() (any, error) {
		s.mu.Lock()
		cached := s.snapshot
		s.mu.Unlock()
		if cached != nil && cached.revision == cfg.Revision && time.Now().Before(cached.expires) {
			return cached, nil
		}
		groups, err := s.fetchManifest(context.WithoutCancel(ctx), cfg) // HTTP timeout bounds shared work.
		next := &pelicanExternalSnapshot{revision: cfg.Revision, expires: time.Now().Add(pelicanExternalTTL), groups: groups, err: err, items: make(map[int64]PelicanShowcaseItem)}
		s.mu.Lock()
		s.snapshot = next
		s.mu.Unlock()
		return next, nil
	})
	snapshot := val.(*pelicanExternalSnapshot)
	return snapshot, snapshot.err
}

func externalGroupItems(group *PelicanShowcaseGroup, cfg PelicanShowcaseConfig, now time.Time) []*PelicanShowcaseItem {
	items := group.Items[:min(cfg.MaxItems, len(group.Items))]
	if cutoff := cfg.retentionCutoff(now); !cutoff.IsZero() {
		for i, item := range items {
			if item.GeneratedAt.Before(cutoff) {
				return items[:i]
			}
		}
	}
	return items
}

// SyncIfDue copies mapped artwork bodies into the local database. Existing local
// copies are reused, so a normal refresh only requests newly published works.
func (s *PelicanExternalSource) SyncIfDue(ctx context.Context, runtime PelicanShowcaseRuntime, now time.Time) error {
	if s.cache == nil || !runtime.Enabled {
		return nil
	}
	cfg, err := s.read(ctx)
	if err != nil || !cfg.Enabled || cfg.Revision == "" {
		return err
	}
	interval := cfg.SyncIntervalMinutes
	if interval < pelicanExternalMinSyncMinutes || interval > pelicanExternalMaxSyncMinutes {
		interval = pelicanExternalDefaultSyncMinutes
	}
	last, err := s.cache.LastSync(ctx, cfg.Revision)
	if err != nil || (!last.IsZero() && now.Sub(last) < time.Duration(interval)*time.Minute) {
		return err
	}
	s.mu.Lock()
	if s.attemptRevision == cfg.Revision && now.Sub(s.lastAttempt) < time.Duration(interval)*time.Minute {
		s.mu.Unlock()
		return nil
	}
	s.attemptRevision, s.lastAttempt = cfg.Revision, now
	s.mu.Unlock()
	_, err, _ = s.sync.Do(cfg.Revision, func() (any, error) {
		last, err := s.cache.LastSync(ctx, cfg.Revision)
		if err != nil || (!last.IsZero() && now.Sub(last) < time.Duration(interval)*time.Minute) {
			return nil, err
		}
		groups, err := s.fetchManifest(ctx, cfg)
		if err != nil {
			return nil, err
		}
		local, err := s.activeLocalGroups(ctx)
		if err != nil {
			return nil, err
		}
		mapping := cfg.groupMap()
		type task struct {
			groupID int64
			localID int64
			item    *PelicanShowcaseItem
		}
		tasks := make([]task, 0, 64)
		for _, group := range groups {
			externalID := -group.ID
			localID := mapping[externalID]
			if localID == 0 || local[localID] == nil {
				continue
			}
			for _, item := range externalGroupItems(group, runtime.Config, now) {
				tasks = append(tasks, task{groupID: externalID, localID: localID, item: item})
			}
		}
		if len(tasks) > 1000 {
			tasks = tasks[:1000]
		}
		cached := make([]PelicanExternalCachedItem, len(tasks))
		var wg sync.WaitGroup
		var firstErr error
		var errMu sync.Mutex
		work := make(chan int)
		workers := min(8, len(tasks))
		for worker := 0; worker < workers; worker++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for index := range work {
					task := tasks[index]
					stored, getErr := s.cache.Get(ctx, cfg.Revision, task.groupID, -task.item.ID)
					if getErr == nil && stored != nil {
						cached[index] = *stored
						cached[index].LocalGroupID = task.localID
						continue
					}
					if getErr != nil {
						errMu.Lock()
						if firstErr == nil {
							firstErr = getErr
						}
						errMu.Unlock()
						continue
					}
					snapshot := &pelicanExternalSnapshot{revision: cfg.Revision, items: make(map[int64]PelicanShowcaseItem)}
					body, fetchErr := s.fetchItem(ctx, cfg, snapshot, task.item)
					if fetchErr != nil {
						errMu.Lock()
						if firstErr == nil {
							firstErr = fetchErr
						}
						errMu.Unlock()
						continue
					}
					cached[index] = PelicanExternalCachedItem{Revision: cfg.Revision, ExternalGroupID: task.groupID, LocalGroupID: task.localID, Item: *body}
				}
			}()
		}
		for index := range tasks {
			work <- index
		}
		close(work)
		wg.Wait()
		if firstErr != nil {
			return nil, firstErr
		}
		totalBytes := 0
		for _, item := range cached {
			totalBytes += len(item.Item.ResponseText)
		}
		if totalBytes > 64<<20 {
			return nil, errPelicanExternalRead
		}
		return nil, s.cache.Replace(ctx, cfg.Revision, cached, now)
	})
	return err
}

// AppendTo adds saved external copies to the authenticated gallery and always
// uses the local mapped group name. It performs no remote calls while rendering.
func (s *PelicanExternalSource) AppendTo(ctx context.Context, view *PelicanShowcaseView, now time.Time) {
	cfg, err := s.read(ctx)
	if err != nil {
		view.ExternalUnavailable = true
		return
	}
	if !cfg.Enabled || cfg.Revision == "" {
		return
	}
	if s.cache != nil {
		cached, err := s.cache.List(ctx, cfg.Revision)
		if err != nil {
			view.ExternalUnavailable = true
			return
		}
		local, err := s.activeLocalGroups(ctx)
		if err != nil {
			view.ExternalUnavailable = true
			return
		}
		mapping := cfg.groupMap()
		byLocalID := make(map[int64]*PelicanShowcaseGroup, len(view.Groups))
		for _, group := range view.Groups {
			byLocalID[group.ID] = group
		}
		limit := PelicanShowcaseConfig{MaxItems: view.MaxItems, AutoCleanup: view.RetentionDays > 0, RetentionDays: view.RetentionDays}
		cutoff := limit.retentionCutoff(now)
		for _, saved := range cached {
			if mapping[saved.ExternalGroupID] != saved.LocalGroupID || local[saved.LocalGroupID] == nil {
				continue
			}
			if !cutoff.IsZero() && saved.Item.GeneratedAt.Before(cutoff) {
				continue
			}
			target := local[saved.LocalGroupID]
			display := byLocalID[target.ID]
			if display == nil {
				display = &PelicanShowcaseGroup{ID: target.ID, Name: target.Name, Platform: target.Platform, Items: []*PelicanShowcaseItem{}}
				byLocalID[target.ID] = display
				view.Groups = append(view.Groups, display)
			}
			copy := saved.Item
			copy.GroupID = target.ID
			display.Items = append(display.Items, &copy)
			view.ExternalRevision = cfg.Revision
		}
		for _, group := range view.Groups {
			slices.SortFunc(group.Items, comparePelicanExternalItems)
			if len(group.Items) > view.MaxItems {
				group.Items = group.Items[:view.MaxItems]
			}
		}
		return
	}
	snapshot, err := s.current(ctx, cfg)
	if err != nil {
		view.ExternalUnavailable = true
		return
	}
	local, err := s.activeLocalGroups(ctx)
	if err != nil {
		view.ExternalUnavailable = true
		return
	}
	mapping := cfg.groupMap()
	byLocalID := make(map[int64]*PelicanShowcaseGroup, len(view.Groups))
	for _, group := range view.Groups {
		byLocalID[group.ID] = group
	}
	limit := PelicanShowcaseConfig{MaxItems: view.MaxItems, AutoCleanup: view.RetentionDays > 0, RetentionDays: view.RetentionDays}
	for _, group := range snapshot.groups {
		target := local[mapping[-group.ID]]
		if target == nil {
			continue // Never fall back to an upstream group label.
		}
		display := byLocalID[target.ID]
		if display == nil {
			display = &PelicanShowcaseGroup{ID: target.ID, Name: target.Name, Platform: target.Platform, Items: []*PelicanShowcaseItem{}}
			byLocalID[target.ID] = display
			view.Groups = append(view.Groups, display)
		}
		for _, item := range externalGroupItems(group, limit, now) {
			view.ExternalRevision = cfg.Revision
			copy := *item
			copy.GroupID = target.ID
			display.Items = append(display.Items, &copy)
		}
		slices.SortFunc(display.Items, comparePelicanExternalItems)
		display.Items = display.Items[:min(view.MaxItems, len(display.Items))]
	}
}

func (c pelicanExternalConfig) groupMap() map[int64]int64 {
	out := make(map[int64]int64, len(c.Mappings))
	for _, mapping := range c.Mappings {
		out[mapping.ExternalGroupID] = mapping.LocalGroupID
	}
	return out
}

func (s *PelicanExternalSource) Item(ctx context.Context, id int64, revision string, runtime PelicanShowcaseRuntime, now time.Time) (*PelicanShowcaseItem, error) {
	cfg, err := s.read(ctx)
	if err != nil {
		return nil, err
	}
	if !cfg.Enabled || !runtime.Enabled || revision == "" || cfg.Revision != revision || id >= 0 || id < -pelicanExternalMaxID {
		return nil, ErrPelicanShowcaseItemNotFound
	}
	if s.cache != nil {
		cutoff := runtime.Config.retentionCutoff(now)
		mapping := cfg.groupMap()
		for externalGroupID, localID := range mapping {
			cached, cacheErr := s.cache.Get(ctx, cfg.Revision, externalGroupID, -id)
			if cacheErr != nil {
				return nil, cacheErr
			}
			if cached == nil || cached.LocalGroupID != localID || (!cutoff.IsZero() && cached.Item.GeneratedAt.Before(cutoff)) {
				continue
			}
			local, groupErr := s.groups.GetByIDLite(ctx, localID)
			if groupErr != nil || local == nil || !local.IsActive() {
				return nil, ErrPelicanShowcaseItemNotFound
			}
			item := cached.Item
			item.GroupID = localID
			return &item, nil
		}
		// Persisted feeds refresh only on the configured sync interval.
		return nil, ErrPelicanShowcaseItemNotFound
	}
	snapshot, err := s.current(ctx, cfg)
	if err != nil {
		return nil, err
	}
	mapping := cfg.groupMap()
	for _, group := range snapshot.groups {
		localID := mapping[-group.ID]
		if localID == 0 {
			continue
		}
		for _, item := range externalGroupItems(group, runtime.Config, now) {
			if item.ID != id {
				continue
			}
			local, err := s.groups.GetByIDLite(ctx, localID)
			if err != nil || local == nil || !local.IsActive() {
				return nil, ErrPelicanShowcaseItemNotFound
			}
			body, err := s.fetchItem(ctx, cfg, snapshot, item)
			if err != nil {
				return nil, err
			}
			copy := *body
			copy.GroupID = localID
			return &copy, nil
		}
	}
	return nil, ErrPelicanShowcaseItemNotFound
}

func (s *PelicanExternalSource) fetchItem(ctx context.Context, cfg pelicanExternalConfig, snapshot *pelicanExternalSnapshot, item *PelicanShowcaseItem) (*PelicanShowcaseItem, error) {
	key := strconv.FormatInt(-item.ID, 10)
	val, err, _ := snapshot.detail.Do(key, func() (any, error) {
		snapshot.mu.Lock()
		cached, ok := snapshot.items[item.ID]
		snapshot.mu.Unlock()
		if ok {
			return &cached, nil
		}
		var remote struct {
			ID           int64  `json:"id"`
			GroupID      int64  `json:"group_id"`
			Status       string `json:"status"`
			ResponseText string `json:"response_text"`
		}
		if err := s.readJSON(context.WithoutCancel(ctx), cfg, "/items/"+key, &remote); err != nil {
			return nil, err
		}
		if remote.ID != -item.ID || remote.GroupID != -item.GroupID || remote.Status != "success" || remote.ResponseText == "" {
			return nil, errPelicanExternalRead
		}
		result := *item
		result.ResponseText = remote.ResponseText
		snapshot.mu.Lock()
		if len(snapshot.items) < 64 && snapshot.itemBytes+len(result.ResponseText) <= pelicanExternalMaxCacheBytes {
			snapshot.items[item.ID] = result
			snapshot.itemBytes += len(result.ResponseText)
		}
		snapshot.mu.Unlock()
		return &result, nil
	})
	if err != nil {
		return nil, err
	}
	return val.(*PelicanShowcaseItem), nil
}
