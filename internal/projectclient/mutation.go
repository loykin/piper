package projectclient

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/loykin/piper/internal/httpx"
	"github.com/loykin/piper/internal/project"
)

// IdempotencyKeyHeader names the request header that makes a project
// mutation replayable. The Home adds one to every non-GET project request
// that lacks one before relaying it.
const IdempotencyKeyHeader = "Idempotency-Key"

// StaleClaimWindow is how long an idempotency claim may sit incomplete
// (the process crashed, or the Complete write itself failed) before a
// retry carrying the same key and request body is allowed to reclaim it
// and re-run the mutation, instead of the key being stuck returning 409
// forever.
const StaleClaimWindow = 30 * time.Second

type Mutation struct {
	ProjectID   string    `db:"project_id"`
	Key         string    `db:"idempotency_key"`
	RequestHash string    `db:"request_hash"`
	Status      int       `db:"response_status"`
	HeaderJSON  []byte    `db:"response_headers"`
	Body        []byte    `db:"response_body"`
	Completed   bool      `db:"completed"`
	CreatedAt   time.Time `db:"created_at"`
}

type MutationRepository interface {
	Claim(context.Context, *Mutation) (*Mutation, bool, error)
	Complete(context.Context, *Mutation) error
}

// RecordMutations is the Member project router's idempotency middleware.
// A non-GET request that carries an Idempotency-Key is recorded in
// project_mutations under (project, key) with a hash of its method, path,
// query and body:
//
//   - the first request runs and its response (status, headers, body) is
//     stored;
//   - a retry with the same key and request replays the stored response;
//   - the same key with a different request answers 409;
//   - the same key while the first request is still running (or its outcome
//     is unknown, until StaleClaimWindow) answers 409.
//
// The response echoes the key. Routes that must not be recorded (uploads,
// which are write-once by name; the browser proxies and the event stream)
// are registered outside the group that uses it. The request body is
// already bounded by the router's body limit.
func RecordMutations(repo MutationRepository) gin.HandlerFunc {
	return func(c *gin.Context) {
		key := c.GetHeader(IdempotencyKeyHeader)
		if key == "" || c.Request.Method == http.MethodGet || c.Request.Method == http.MethodHead {
			c.Next()
			return
		}
		var body []byte
		if c.Request.Body != nil {
			read, err := io.ReadAll(c.Request.Body)
			if err != nil {
				var tooLarge *http.MaxBytesError
				if errors.As(err, &tooLarge) {
					c.AbortWithStatusJSON(http.StatusRequestEntityTooLarge, gin.H{"error": fmt.Sprintf("request body too large (max %d bytes)", tooLarge.Limit)})
					return
				}
				c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"error": "read request body failed"})
				return
			}
			body = read
			c.Request.Body = io.NopCloser(bytes.NewReader(body))
		}
		hashInput, err := json.Marshal(struct {
			Method, Path, Query string
			Body                []byte
		}{c.Request.Method, c.Request.URL.Path, c.Request.URL.RawQuery, body})
		if err != nil {
			httpx.InternalError(c, err)
			return
		}
		sum := sha256.Sum256(hashInput)
		projectContext, _ := project.FromContext(c.Request.Context())
		mutation := &Mutation{ProjectID: projectContext.ID, Key: key, RequestHash: base64.RawURLEncoding.EncodeToString(sum[:]), CreatedAt: time.Now().UTC()}
		existing, claimed, err := repo.Claim(c.Request.Context(), mutation)
		if err != nil {
			httpx.InternalError(c, err)
			return
		}
		c.Header(IdempotencyKeyHeader, key)
		if existing.RequestHash != mutation.RequestHash {
			c.AbortWithStatusJSON(http.StatusConflict, gin.H{"error": "idempotency key was already used for a different request"})
			return
		}
		if !claimed {
			if !existing.Completed {
				c.AbortWithStatusJSON(http.StatusConflict, gin.H{"error": "request is already in progress or its outcome is unknown; retry later or reconcile before issuing a new mutation"})
				return
			}
			var header http.Header
			_ = json.Unmarshal(existing.HeaderJSON, &header)
			for name, values := range header {
				c.Writer.Header()[name] = values
			}
			c.Status(existing.Status)
			_, _ = c.Writer.Write(existing.Body)
			c.Abort()
			return
		}

		recorder := &recordingWriter{ResponseWriter: c.Writer}
		c.Writer = recorder
		c.Next()
		mutation.Status = recorder.Status()
		mutation.Body = recorder.body.Bytes()
		mutation.Completed = true
		mutation.HeaderJSON, _ = json.Marshal(recorder.Header())
		completeCtx, cancel := context.WithTimeout(context.WithoutCancel(c.Request.Context()), 5*time.Second)
		defer cancel()
		if err := repo.Complete(completeCtx, mutation); err != nil {
			// The mutation itself already ran and its response went out;
			// only its record failed to persist. The claim stays
			// reclaimable (StaleClaimWindow), so a same-key retry can
			// still complete it later.
			slog.Warn("project mutation completed but idempotency record failed to persist", "project_id", mutation.ProjectID, "key", key, "err", err)
		}
	}
}

// recordingWriter keeps a copy of the response body it passes through.
type recordingWriter struct {
	gin.ResponseWriter
	body bytes.Buffer
}

func (w *recordingWriter) Write(p []byte) (int, error) {
	w.body.Write(p)
	return w.ResponseWriter.Write(p)
}

func (w *recordingWriter) WriteString(s string) (int, error) {
	w.body.WriteString(s)
	return w.ResponseWriter.WriteString(s)
}
