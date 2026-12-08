package routes

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/handler"
	"github.com/Wei-Shaw/sub2api/internal/pkg/pagination"
	"github.com/Wei-Shaw/sub2api/internal/pkg/redissession"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/alicebob/miniredis/v2"
	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

type installerSettingsRepo struct {
	service.SettingRepository
	values map[string]string
}

func (r *installerSettingsRepo) GetValue(_ context.Context, key string) (string, error) {
	return r.values[key], nil
}

func (r *installerSettingsRepo) GetMultiple(_ context.Context, keys []string) (map[string]string, error) {
	values := make(map[string]string, len(keys))
	for _, key := range keys {
		values[key] = r.values[key]
	}
	return values, nil
}

type installerKeyRepo struct {
	service.APIKeyRepository
	key service.APIKey
}

func (r *installerKeyRepo) GetByID(_ context.Context, id int64) (*service.APIKey, error) {
	if id != r.key.ID {
		return nil, service.ErrAPIKeyNotFound
	}
	return &r.key, nil
}
func (r *installerKeyRepo) ListByUserID(_ context.Context, uid int64, _ pagination.PaginationParams, _ service.APIKeyListFilters) ([]service.APIKey, *pagination.PaginationResult, error) {
	if uid != r.key.UserID {
		return nil, &pagination.PaginationResult{}, nil
	}
	return []service.APIKey{r.key}, &pagination.PaginationResult{Total: 1}, nil
}
func TestInstallerAccessAndGeneration(t *testing.T) {
	repo := &installerKeyRepo{key: service.APIKey{ID: 4, UserID: 12, Key: "private-fixture-key", Name: "work", Status: "active", Group: &service.Group{Platform: "openai", Status: "active"}}}
	settings := &installerSettingsRepo{values: map[string]string{"installer_config": `{"base_url":"https://relay.example"}`}}
	keys := handler.NewAPIKeyHandler(service.NewAPIKeyService(repo, nil, nil, nil, nil, nil, &config.Config{}))
	router := gin.New()
	uid := repo.key.UserID
	role := service.RoleUser
	router.Use(func(c *gin.Context) {
		c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: uid})
		c.Set(string(middleware.ContextKeyUserRole), role)
	})
	store := miniredis.RunT(t)
	cache := redis.NewClient(&redis.Options{Addr: store.Addr()})
	t.Cleanup(func() { require.NoError(t, cache.Close()) })
	svc := service.NewSettingService(settings, &config.Config{})
	grants := redissession.New(cache, "installer:grant", service.InstallerGrantTTL)
	keys.RegisterInstallers(router.Group("/install"), svc, grants)
	router.POST("/redeem", keys.RedeemInstaller(svc, grants))
	selected := "codex"
	preview := false
	call := func(method, path string) *httptest.ResponseRecorder {
		body := ""
		if method == "POST" {
			body = `{"key_id":4,"tool":"` + selected + `","platform":"macos"}`
		}
		requestPath := "/install/" + path
		if preview {
			requestPath += "?preview=true"
		}
		req := httptest.NewRequest(method, requestPath, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		return w
	}
	require.Equal(t, 403, call("GET", "options").Code)
	require.Equal(t, 403, call("POST", "generate").Code)
	role = service.RoleAdmin
	require.Equal(t, 403, call("POST", "generate").Code)
	preview = true
	require.Equal(t, 200, call("POST", "generate").Code)
	preview = false
	role = service.RoleUser
	settings.values[service.SettingKeyInstallersEnabled] = "true"
	opts := call("GET", "options")
	require.Equal(t, 200, opts.Code)
	require.Contains(t, opts.Body.String(), "work")
	require.NotContains(t, opts.Body.String(), repo.key.Key)
	script := call("POST", "generate")
	require.Equal(t, 200, script.Code)
	require.Contains(t, script.Body.String(), repo.key.Key)
	require.Contains(t, script.Header().Get("Cache-Control"), "no-store")
	repo.key.User = &service.User{Status: service.StatusActive, Role: service.RoleUser}
	issue := func() string {
		res := call("POST", "command")
		require.Equal(t, 200, res.Code)
		require.NotContains(t, res.Body.String(), repo.key.Key)
		var result struct {
			Data struct {
				Ticket string `json:"ticket"`
			} `json:"data"`
		}
		require.NoError(t, json.Unmarshal(res.Body.Bytes(), &result))
		require.Len(t, result.Data.Ticket, 64)
		return result.Data.Ticket
	}
	redeem := func(ticket string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("POST", "/redeem", nil)
		req.Header.Set("Authorization", "Bearer "+ticket)
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		return w
	}
	ticket := issue()
	raw := redeem(ticket)
	require.Equal(t, 200, raw.Code)
	require.Contains(t, raw.Body.String(), repo.key.Key)
	require.Equal(t, 401, redeem(ticket).Code)
	ticket = issue()
	store.FastForward(service.InstallerGrantTTL)
	require.Equal(t, 401, redeem(ticket).Code)
	ticket = issue()
	settings.values[service.SettingKeyInstallersEnabled] = "false"
	require.Equal(t, 403, redeem(ticket).Code)
	settings.values[service.SettingKeyInstallersEnabled] = "true"
	ticket = issue()
	repo.key.Status = "disabled"
	require.Equal(t, 403, redeem(ticket).Code)
	repo.key.Status = service.StatusActive
	uid++
	foreign := call("POST", "generate")
	require.Equal(t, 404, foreign.Code)
	require.NotContains(t, foreign.Body.String(), repo.key.Key)
	uid--
	past := time.Now().Add(-time.Hour)
	repo.key.ExpiresAt = &past
	require.Equal(t, 400, call("POST", "generate").Code)
	repo.key.ExpiresAt = nil
	repo.key.Group.Platform = "anthropic"
	require.Equal(t, 400, call("POST", "generate").Code)
	settings.values[service.SettingKeyInstallersEnabled] = "false"
	require.Equal(t, 403, call("POST", "generate").Code)
	settings.values[service.SettingKeyInstallersEnabled] = "true"
	repo.key.Group.Platform = service.PlatformComposite
	for _, published := range []string{"codex", "claude"} {
		role = service.RoleUser
		settings.values["installer_config"] = `{"base_url":"https://relay.example","public_tools":["` + published + `"]}`
		opts := call("GET", "options")
		require.Equal(t, 200, opts.Code)
		require.Contains(t, opts.Body.String(), `"tools":["`+published+`"]`)
		for _, selected = range []string{"codex", "claude"} {
			if selected == published {
				require.Equal(t, 200, call("POST", "generate").Code)
			} else {
				require.NotContains(t, opts.Body.String(), `"`+selected+`"`)
				require.Equal(t, 403, call("POST", "generate").Code)
				role = service.RoleAdmin
				require.Equal(t, 403, call("POST", "generate").Code)
				adminOptions := call("GET", "options")
				require.Contains(t, adminOptions.Body.String(), `"tools":["`+published+`"]`)
				require.NotContains(t, adminOptions.Body.String(), `"`+selected+`"`)
				preview = true
				require.Equal(t, 200, call("POST", "generate").Code)
				require.Contains(t, call("GET", "options").Body.String(), `"tools":["codex","claude"]`)
				role = service.RoleUser
				require.Equal(t, 403, call("POST", "generate").Code)
				preview = false
			}
		}
	}

	// Admin commands from the user console obey publication changes too.
	role = service.RoleAdmin
	repo.key.User.Role = service.RoleAdmin
	selected = "codex"
	settings.values["installer_config"] = `{"base_url":"https://relay.example","public_tools":["codex"]}`
	ticket = issue()
	settings.values["installer_config"] = `{"base_url":"https://relay.example","public_tools":["claude"]}`
	require.Equal(t, 403, redeem(ticket).Code)
	preview = true
	ticket = issue()
	require.Equal(t, 200, redeem(ticket).Code)
	ticket = issue()
	repo.key.User.Role = service.RoleUser
	require.Equal(t, 403, redeem(ticket).Code)
}
