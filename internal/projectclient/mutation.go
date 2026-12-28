package projectclient

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/loykin/piper/internal/httpx"
	"github.com/loykin/piper/internal/nameid"
	"github.com/loykin/piper/internal/project"
	"github.com/loykin/piper/internal/security"
)

// IdempotencyKeyHeader names the request header that makes a project
// mutation replayable. The Home adds one to every non-GET project request
// that lacks one before relaying it.
const IdempotencyKeyHeader = "Idempotency-Key"

// MaxIdempotencyKeyLen is the longest key RecordMutations accepts.
const MaxIdempotencyKeyLen = 128

// StaleClaimWindow is how long an idempotency claim may sit incomplete
// (the process crashed, or the Complete write itself failed) before a
// retry carrying the same key and request body is allowed to reclaim it
// and re-run the mutation, instead of the key being stuck returning 409
// forever.
const StaleClaimWindow = 30 * time.Second

// MutationRetention is how long a record is kept. MutationRepository.Claim
// deletes older records, so after it the key is new.
const MutationRetention = 24 * time.Hour

type Mutation struct {
	ProjectID   string `db:"project_id"`
	Key         string `db:"idempotency_key"`
	RequestHash string `db:"request_hash"`
	// OperationID identifies the operation the key stands for. It is set
	// when the key is first claimed and kept when a stale claim is
	// reclaimed.
	OperationID string    `db:"operation_id"`
	Status      int       `db:"response_status"`
	HeaderJSON  []byte    `db:"response_headers"`
	Body        []byte    `db:"response_body"`
	Completed   bool      `db:"completed"`
	CreatedAt   time.Time `db:"created_at"`
}

// MutationRepository owns project_mutations. Every time bound is measured
// from the claiming Mutation's CreatedAt.
type MutationRepository interface {
	// Claim first deletes every record older than MutationRetention, then
	// records the mutation under (ProjectID, Key). It reports true when the
	// caller holds the claim and must run the mutation: the key is new, or
	// its record has the same RequestHash and stayed incomplete for
	// StaleClaimWindow. The returned Mutation is always the stored record,
	// so a reclaim returns the first claim's OperationID.
	Claim(context.Context, *Mutation) (*Mutation, bool, error)
	Complete(context.Context, *Mutation) error
}

type operationIDKey struct{}

// OperationID is the id of the recorded mutation ctx runs under, or "" when
// the request is not recorded. It is a UUID and the same on every attempt of
// the operation. Every route that starts runs passes it to the run lifecycle,
// which derives the runs' ids from it, so the same operation run again after
// a crash finds the runs the first attempt created.
func OperationID(ctx context.Context) string {
	id, _ := ctx.Value(operationIDKey{}).(string)
	return id
}

// RecordMutations is the Member project router's idempotency middleware.
// A non-GET request that carries an Idempotency-Key is recorded in
// project_mutations under (project, key) with a hash of the request: the
// caller's actor id, method, path, query and body. A key therefore belongs
// to the actor who used it: another actor's request under it is a different
// request. The actor's role is not part of it: the route's role check runs
// before this middleware (project.NewRoleRoutes), on a retry like on a first
// request, and a refused request never gets here. Within MutationRetention:
//
//   - the first request runs and its response (status, headers, body) is
//     stored, whatever its status;
//   - a retry with the same key and request replays the stored response, a
//     5xx included: a key stands for one attempt, and a new attempt takes a
//     new key (Stripe's rule for the same header);
//   - the same key with a different request answers 409;
//   - the same key while the first request is still running (or its outcome
//     is unknown, until StaleClaimWindow) answers 409. After the window the
//     same request runs again under the first attempt's OperationID.
//
// The operation does not depend on its caller's connection. From the claim
// on it runs under a context that keeps the request's values but not its
// cancellation, so when the client, the Home or the tunnel goes away it
// still finishes and its real result is stored for the retry. Only
// lifetime, the execution plane's own context, ends it: a shutdown cancels
// the operation and leaves the claim incomplete, as a crash would, because
// how far it got is unknown.
//
// A key longer than MaxIdempotencyKeyLen answers 400.
// The response echoes the key. Routes that must not be recorded (uploads,
// which are write-once by name; MCP, whose creating tools carry their own
// idempotency_key; the browser proxies and the event stream) are registered
// outside the group that uses it. The request body is already bounded by
// the router's body limit.
func RecordMutations(lifetime context.Context, repo MutationRepository) gin.HandlerFunc {
	return func(c *gin.Context) {
		key := c.GetHeader(IdempotencyKeyHeader)
		if key == "" || c.Request.Method == http.MethodGet || c.Request.Method == http.MethodHead {
			c.Next()
			return
		}
		if len(key) > MaxIdempotencyKeyLen {
			httpx.AbortError(c, http.StatusBadRequest, fmt.Sprintf("%s must be at most %d characters", IdempotencyKeyHeader, MaxIdempotencyKeyLen))
			return
		}
		body, ok := httpx.ReadBody(c)
		if !ok {
			return
		}
		c.Request.Body = io.NopCloser(bytes.NewReader(body))
		ctx, cancel := context.WithCancel(context.WithoutCancel(c.Request.Context()))
		defer cancel()
		defer context.AfterFunc(lifetime, cancel)()
		var actorID string
		if identity, ok := security.IdentityFromContext(ctx); ok {
			actorID = identity.ID
		}
		hashInput, err := json.Marshal(struct {
			Actor, Method, Path, Query string
			Body                       []byte
		}{actorID, c.Request.Method, c.Request.URL.Path, c.Request.URL.RawQuery, body})
		if err != nil {
			httpx.InternalError(c, err)
			return
		}
		sum := sha256.Sum256(hashInput)
		projectContext, _ := project.FromContext(ctx)
		mutation := &Mutation{ProjectID: projectContext.ID, Key: key, RequestHash: base64.RawURLEncoding.EncodeToString(sum[:]), OperationID: nameid.New(), CreatedAt: time.Now().UTC()}
		existing, claimed, err := repo.Claim(ctx, mutation)
		if err != nil {
			httpx.InternalError(c, err)
			return
		}
		c.Header(IdempotencyKeyHeader, key)
		if existing.RequestHash != mutation.RequestHash {
			httpx.AbortError(c, http.StatusConflict, "idempotency key was already used for a different request")
			return
		}
		if !claimed {
			if !existing.Completed {
				httpx.AbortError(c, http.StatusConflict, "request is already in progress or its outcome is unknown; retry later or reconcile before issuing a new mutation")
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
		c.Request = c.Request.WithContext(context.WithValue(ctx, operationIDKey{}, existing.OperationID))
		c.Next()
		mutation.Status = recorder.Status()
		mutation.Body = recorder.body.Bytes()
		mutation.Completed = true
		mutation.HeaderJSON, _ = json.Marshal(recorder.Header())
		// Under ctx: after a shutdown cancelled the operation this fails and
		// the claim stays incomplete.
		completeCtx, cancelComplete := context.WithTimeout(ctx, 5*time.Second)
		defer cancelComplete()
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
