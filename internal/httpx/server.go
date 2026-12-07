package httpx

import (
	"context"
	"crypto/subtle"
	"crypto/tls"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/prometheus/client_golang/prometheus"

	"github.com/loykin/piper/internal/security"
)

// The listener plumbing both planes share: each plane's composition root
// (internal/controlplane, internal/execplane) builds its own router with
// these and serves it on its own listener.

// MaxRequestBodyBytes bounds JSON API request bodies.
const MaxRequestBodyBytes int64 = 1 << 20

// MaxBlobRequestBodyBytes bounds artifact-transfer bodies (the store PUT and
// the project upload create), which routinely exceed MaxRequestBodyBytes.
const MaxBlobRequestBodyBytes int64 = 4 << 30 // 4 GiB

// TLSConfig is server.tls: one certificate per installation, used by every
// listener of the process.
type TLSConfig struct {
	Enabled  bool   `yaml:"enabled"   mapstructure:"enabled"`
	CertFile string `yaml:"cert_file" mapstructure:"cert_file"`
	KeyFile  string `yaml:"key_file"  mapstructure:"key_file"`
}

var (
	httpRequests = prometheus.NewCounterVec(
		prometheus.CounterOpts{Name: "piper_http_requests_total", Help: "HTTP requests handled by Piper."},
		[]string{"method", "route", "status"},
	)
	httpDuration = prometheus.NewHistogramVec(
		prometheus.HistogramOpts{Name: "piper_http_request_duration_seconds", Help: "HTTP request latency by route."},
		[]string{"method", "route"},
	)
)

func init() {
	prometheus.MustRegister(httpRequests, httpDuration)
}

// PrometheusMetrics records every request's route, status and latency in the
// process registry.
func PrometheusMetrics() gin.HandlerFunc {
	return func(c *gin.Context) {
		started := time.Now()
		c.Next()
		route := c.FullPath()
		if route == "" {
			route = "unmatched"
		}
		httpRequests.WithLabelValues(c.Request.Method, route, fmt.Sprintf("%d", c.Writer.Status())).Inc()
		httpDuration.WithLabelValues(c.Request.Method, route).Observe(time.Since(started).Seconds())
	}
}

// LimitRequestBody bounds POST, PUT and PATCH bodies to maxBytes, or to
// MaxBlobRequestBodyBytes for a route isBlob reports (by gin's FullPath;
// "" for an unmatched path).
func LimitRequestBody(maxBytes int64, isBlob func(fullPath string) bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		switch c.Request.Method {
		case http.MethodPost, http.MethodPut, http.MethodPatch:
			limit := maxBytes
			if isBlob != nil && isBlob(c.FullPath()) {
				limit = MaxBlobRequestBodyBytes
			}
			if c.Request.ContentLength > limit {
				c.JSON(http.StatusRequestEntityTooLarge, gin.H{
					"error": fmt.Sprintf("request body too large (max %d bytes)", limit),
				})
				c.Abort()
				return
			}
			if c.Request.Body != nil {
				c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, limit)
			}
		}
		c.Next()
	}
}

// RegisterHealth mounts GET /health.
func RegisterHealth(r gin.IRoutes) {
	r.GET("/health", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"status": "ok"})
	})
}

// MetricsAuth accepts only "Authorization: Bearer <token>"
// (server.metrics_token), on every listener; never a session, a storage
// token or a project token. Without a configured token /metrics is closed.
func MetricsAuth(token string) gin.HandlerFunc {
	return func(c *gin.Context) {
		if token != "" {
			if bearer, ok := strings.CutPrefix(c.GetHeader("Authorization"), "Bearer "); ok &&
				subtle.ConstantTimeCompare([]byte(bearer), []byte(token)) == 1 {
				c.Next()
				return
			}
		}
		security.RespondUnauthorized(c, "metrics token required")
	}
}

// ListenAndServe serves handler on addr until ctx ends, over TLS when
// tlsCfg is enabled. name labels the listener in logs.
func ListenAndServe(ctx context.Context, name, addr string, tlsCfg TLSConfig, handler http.Handler) error {
	srv := &http.Server{
		Addr:              addr,
		Handler:           handler,
		ReadHeaderTimeout: 30 * time.Second,
		IdleTimeout:       120 * time.Second,
		// WriteTimeout is intentionally unset: SSE streaming endpoints require
		// an unbounded write deadline.
	}
	srv.Protocols = new(http.Protocols)
	srv.Protocols.SetHTTP1(true)
	srv.Protocols.SetUnencryptedHTTP2(true)

	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdownCtx)
	}()

	if tlsCfg.Enabled {
		if tlsCfg.CertFile == "" || tlsCfg.KeyFile == "" {
			return fmt.Errorf("TLS enabled but cert_file or key_file not set")
		}
		cert, err := tls.LoadX509KeyPair(tlsCfg.CertFile, tlsCfg.KeyFile)
		if err != nil {
			return fmt.Errorf("failed to load TLS cert: %w", err)
		}
		srv.TLSConfig = &tls.Config{
			Certificates: []tls.Certificate{cert},
			MinVersion:   tls.VersionTLS12,
		}
		slog.Info("piper listener starting (HTTPS)", "listener", name, "addr", srv.Addr)
		if err := srv.ListenAndServeTLS("", ""); err != http.ErrServerClosed {
			return err
		}
		return nil
	}

	slog.Info("piper listener starting (HTTP)", "listener", name, "addr", srv.Addr)
	if err := srv.ListenAndServe(); err != http.ErrServerClosed {
		return err
	}
	return nil
}
