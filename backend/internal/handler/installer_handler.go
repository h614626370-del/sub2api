package handler

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"slices"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/pkg/pagination"
	"github.com/Wei-Shaw/sub2api/internal/pkg/redissession"
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

func RegisterInstallerAdmin(group *gin.RouterGroup, settings *service.SettingService) {
	group.GET("", func(c *gin.Context) {
		cfg, err := settings.InstallerConfig(c.Request.Context())
		if err != nil {
			response.ErrorFrom(c, err)
			return
		}
		response.Success(c, gin.H{"config": cfg, "defaults": service.DefaultInstallerScripts()})
	})
	group.PUT("", func(c *gin.Context) {
		var cfg service.InstallerConfig
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 1<<20)
		if err := c.ShouldBindJSON(&cfg); err != nil {
			response.BadRequest(c, "Invalid installer configuration")
			return
		}
		if err := cfg.Validate(); err != nil {
			response.BadRequest(c, err.Error())
			return
		}
		if err := settings.SaveInstallerConfig(c.Request.Context(), cfg); err != nil {
			response.ErrorFrom(c, err)
			return
		}
		response.Success(c, cfg)
	})
}

// Private options expose key IDs and names only. Generation reloads both the
// settings and the key so a stale browser cannot bypass revocation or unpublishing.
func (h *APIKeyHandler) RegisterInstallers(group *gin.RouterGroup, settings *service.SettingService, cache *redissession.Store) {
	group.Use(func(c *gin.Context) {
		c.Header("Cache-Control", "private, no-store")
		cfg, err := settings.InstallerConfig(c.Request.Context())
		if err != nil {
			response.ErrorFrom(c, err)
			c.Abort()
			return
		}
		role, _ := middleware.GetUserRoleFromContext(c)
		adminPreview := role == service.RoleAdmin && c.Query("preview") == "true"
		if !cfg.Enabled && !adminPreview {
			response.Forbidden(c, "Installer access is disabled")
			c.Abort()
			return
		}
		tools := cfg.PublicTools
		if adminPreview {
			tools = []string{"codex", "claude"}
		}
		c.Set("installerTools", tools)
		c.Set("installerAdminPreview", adminPreview)
		c.Set("installerConfig", cfg)
	})
	group.GET("/options", h.installerOptions)
	group.POST("/generate", h.generateInstaller(nil, false))
	group.POST("/command", h.generateInstaller(cache, true))
}

func installerTools(key *service.APIKey) []string {
	if !key.IsActive() || key.IsExpired() || key.IsQuotaExhausted() || key.Group == nil || key.Group.Status != service.StatusActive {
		return nil
	}
	switch key.Group.Platform {
	case service.PlatformOpenAI:
		return []string{"codex"}
	case service.PlatformAnthropic:
		return []string{"claude"}
	case service.PlatformComposite:
		return []string{"codex", "claude"}
	}
	return nil
}

func (h *APIKeyHandler) installerOptions(c *gin.Context) {
	subject, ok := middleware.GetAuthSubjectFromContext(c)
	if !ok {
		response.Unauthorized(c, "User not authenticated")
		return
	}
	page, size := response.ParsePagination(c)
	keys, result, err := h.apiKeyService.List(c.Request.Context(), subject.UserID, pagination.PaginationParams{Page: page, PageSize: size, SortBy: "id", SortOrder: "asc"}, service.APIKeyListFilters{Status: service.StatusAPIKeyActive})
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	available := c.GetStringSlice("installerTools")
	items := make([]gin.H, 0, len(keys))
	for i := range keys {
		tools := slices.DeleteFunc(installerTools(&keys[i]), func(tool string) bool { return !slices.Contains(available, tool) })
		if len(tools) > 0 {
			items = append(items, gin.H{"id": keys[i].ID, "name": keys[i].Name, "tools": tools})
		}
	}
	response.Success(c, gin.H{"tools": available, "keys": items, "has_more": int64(page)*int64(size) < result.Total})
}

type installerSelection struct {
	KeyID    int64  `json:"key_id" binding:"gt=0"`
	Tool     string `json:"tool" binding:"oneof=codex claude"`
	Platform string `json:"platform" binding:"oneof=windows macos linux"`
}

type installerGrant struct {
	installerSelection
	UserID       int64 `json:"user_id"`
	AdminPreview bool  `json:"admin_preview,omitempty"`
}

func installerGrantKey(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func (h *APIKeyHandler) generateInstaller(cache *redissession.Store, forCommand bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		subject, ok := middleware.GetAuthSubjectFromContext(c)
		if !ok {
			response.Unauthorized(c, "User not authenticated")
			return
		}
		var req installerSelection
		if err := c.ShouldBindJSON(&req); err != nil {
			response.BadRequest(c, "Invalid installer selection")
			return
		}
		if !slices.Contains(c.GetStringSlice("installerTools"), req.Tool) {
			response.Forbidden(c, "Installer access is disabled for this client")
			return
		}
		key, err := h.apiKeyService.GetByID(c.Request.Context(), req.KeyID)
		if err != nil {
			response.ErrorFrom(c, err)
			return
		}
		if key.UserID != subject.UserID {
			response.NotFound(c, "API key not found")
			return
		}
		if !slices.Contains(installerTools(key), req.Tool) {
			response.BadRequest(c, "This key is unavailable for the selected client")
			return
		}
		cfg, ok := c.MustGet("installerConfig").(service.InstallerConfig)
		if !ok {
			response.Error(c, 503, "Installer configuration is unavailable")
			return
		}
		if !forCommand {
			writeInstaller(c, cfg, req, key, false)
			return
		}
		if cfg.BaseURL == "" {
			response.BadRequest(c, "Configure the API base URL first")
			return
		}
		if cache == nil {
			response.Error(c, 503, "Installer commands are unavailable")
			return
		}
		var random [32]byte
		if _, err := rand.Read(random[:]); err != nil {
			response.Error(c, 503, "Could not issue installer command")
			return
		}
		token := hex.EncodeToString(random[:])
		err = cache.Set(c.Request.Context(), installerGrantKey(token), installerGrant{
			installerSelection: req,
			UserID:             subject.UserID,
			AdminPreview:       c.GetBool("installerAdminPreview"),
		})
		if err != nil {
			response.Error(c, 503, "Could not issue installer command")
			return
		}
		response.Success(c, gin.H{"ticket": token, "expires_in": int(service.InstallerGrantTTL.Seconds())})
	}
}

func writeInstaller(c *gin.Context, cfg service.InstallerConfig, req installerSelection, key *service.APIKey, raw bool) {
	script, err := cfg.Render(req.Tool, req.Platform, key.Key)
	if err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	if raw {
		c.Data(200, "text/plain; charset=utf-8", []byte(script))
		return
	}
	response.Success(c, gin.H{"script": script})
}

// The terminal redeems a short-lived grant. Redis holds only the selection and owner ID.
func (h *APIKeyHandler) RedeemInstaller(settings *service.SettingService, cache *redissession.Store) gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Header("Cache-Control", "private, no-store")
		c.Header("X-Content-Type-Options", "nosniff")
		token, ok := strings.CutPrefix(c.GetHeader("Authorization"), "Bearer ")
		if !ok || len(token) != 64 {
			response.Unauthorized(c, "Invalid installer command")
			return
		}
		if cache == nil {
			response.Error(c, 503, "Installer commands are unavailable")
			return
		}
		ctx := c.Request.Context()
		var grant installerGrant
		found, err := cache.Take(ctx, installerGrantKey(token), &grant)
		if err != nil {
			response.Error(c, 503, "Could not redeem installer command")
			return
		}
		if !found {
			response.Unauthorized(c, "Command expired or already used. Generate a new command.")
			return
		}
		key, err := h.apiKeyService.GetByID(ctx, grant.KeyID)
		if err != nil {
			response.ErrorFrom(c, err)
			return
		}
		if key.UserID != grant.UserID || key.User == nil || !key.User.IsActive() || !slices.Contains(installerTools(key), grant.Tool) {
			response.Forbidden(c, "Installer key is unavailable")
			return
		}
		cfg, err := settings.InstallerConfig(ctx)
		if err != nil {
			response.ErrorFrom(c, err)
			return
		}
		adminPreview := grant.AdminPreview && key.User.Role == service.RoleAdmin
		if !adminPreview && (!slices.Contains(cfg.PublicTools, grant.Tool) || settings.IsBackendModeEnabled(ctx)) {
			response.Forbidden(c, "Installer access is disabled")
			return
		}
		writeInstaller(c, cfg, grant.installerSelection, key, true)
	}
}
