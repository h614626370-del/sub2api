package handler

import (
	"log/slog"
	"net/http"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

func (h *PelicanShowcaseHandler) externalSource(c *gin.Context) *service.PelicanExternalSource {
	source := h.showcase.ExternalSource()
	if source == nil {
		response.InternalError(c, "External Pelican source is unavailable")
	}
	return source
}

func (h *PelicanShowcaseHandler) GetExternalSource(c *gin.Context) {
	source := h.externalSource(c)
	if source == nil {
		return
	}
	settings, err := source.GetSettings(c.Request.Context())
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, settings)
}

func (h *PelicanShowcaseHandler) SaveExternalSource(c *gin.Context) {
	source := h.externalSource(c)
	if source == nil {
		return
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 32<<10)
	var input service.PelicanExternalSourceInput
	if c.ShouldBindJSON(&input) != nil {
		response.BadRequest(c, "Invalid external source settings")
		return
	}
	settings, err := source.Save(c.Request.Context(), input)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	subject, _ := middleware.GetAuthSubjectFromContext(c)
	slog.Info("settings updated", "audit", true, "user_id", subject.UserID, "changed", []string{service.SettingKeyPelicanExternalSource})
	response.Success(c, settings)
}

func (h *PelicanShowcaseHandler) TestExternalSource(c *gin.Context) {
	source := h.externalSource(c)
	if source == nil {
		return
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 32<<10)
	var input service.PelicanExternalSourceInput
	if c.ShouldBindJSON(&input) != nil {
		response.BadRequest(c, "Invalid external source settings")
		return
	}
	groups, err := source.Test(c.Request.Context(), input)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, gin.H{"groups": groups})
}
