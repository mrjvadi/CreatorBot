// Package api یک REST API ساده برای کوئری لاگ‌های ذخیره‌شده فراهم می‌کند.
package api

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/mrjvadi/creatorbot/log-collector/internal/store"
)

type Handler struct {
	store  *store.Store
	apiKey string
}

func New(st *store.Store, apiKey string) *Handler {
	return &Handler{store: st, apiKey: apiKey}
}

func (h *Handler) Register(r *gin.Engine) {
	// Real readiness: ok only when the store answers (LAW-OBS-01).
	r.GET("/health", func(c *gin.Context) {
		ctx, cancel := context.WithTimeout(c.Request.Context(), 2*time.Second)
		defer cancel()
		if err := h.store.Ping(ctx); err != nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"ok": false, "service": "log-collector"})
			return
		}
		c.JSON(http.StatusOK, gin.H{"ok": true, "service": "log-collector"})
	})

	logs := r.Group("/logs", h.auth)
	logs.GET("", h.query)
}

// auth یک X-API-Key ساده — fail-closed اگر LOG_API_KEY تنظیم نشده باشد
// (یعنی هیچ کوئری‌ای بدون کلید پذیرفته نمی‌شود، نه اینکه به‌طور پیش‌فرض باز بماند).
func (h *Handler) auth(c *gin.Context) {
	got := sha256.Sum256([]byte(c.GetHeader("X-API-Key")))
	want := sha256.Sum256([]byte(h.apiKey))
	if h.apiKey == "" || subtle.ConstantTimeCompare(got[:], want[:]) != 1 {
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"ok": false, "message": "unauthorized"})
		return
	}
	c.Next()
}

// GET /logs?service=&level=&q=&from=&to=&limit=&skip=
func (h *Handler) query(c *gin.Context) {
	// Invalid parameters are 400, never silently ignored (LAW-MONITOR-01).
	bad := func(msg string) {
		c.JSON(http.StatusBadRequest, gin.H{"ok": false, "message": msg})
	}
	f := store.QueryFilter{
		Service: c.Query("service"),
		Level:   c.Query("level"),
		Query:   c.Query("q"),
	}
	switch f.Level {
	case "", "warn", "error", "fatal":
	default:
		bad("level must be warn, error or fatal")
		return
	}
	if len(f.Service) > 64 || len(f.Query) > 200 {
		bad("parameter too long")
		return
	}
	if v := c.Query("limit"); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n < 1 || n > 500 {
			bad("limit must be 1..500")
			return
		}
		f.Limit = n
	}
	if v := c.Query("skip"); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n < 0 || n > 10000 {
			bad("skip must be 0..10000")
			return
		}
		f.Skip = n
	}
	if v := c.Query("from"); v != "" {
		t, err := time.Parse(time.RFC3339, v)
		if err != nil {
			bad("from must be RFC3339")
			return
		}
		f.From = &t
	}
	if v := c.Query("to"); v != "" {
		t, err := time.Parse(time.RFC3339, v)
		if err != nil {
			bad("to must be RFC3339")
			return
		}
		f.To = &t
	}
	if f.From != nil && f.To != nil && f.From.After(*f.To) {
		bad("from is after to")
		return
	}

	results, err := h.store.QueryLogs(c.Request.Context(), f)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"ok": false, "message": "query failed"})
		return
	}
	if results == nil {
		results = []store.LogEntry{}
	}
	c.JSON(http.StatusOK, gin.H{"ok": true, "count": len(results), "logs": results})
}
