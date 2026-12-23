package alerting

import (
	"context"
	"errors"
	"time"
)

var (
	ErrNotFound      = errors.New("alert rule not found")
	ErrAlreadyExists = errors.New("alert rule already exists")
	ErrInvalid       = errors.New("invalid alert rule")
)

type Repository interface {
	Create(context.Context, *Rule) error
	Get(ctx context.Context, projectID, id string) (*Rule, error)
	List(ctx context.Context, projectID string, limit, offset int) ([]*Rule, error)
	Count(ctx context.Context, projectID string) (int, error)
	ListEnabled(context.Context) ([]*Rule, error)
	Update(context.Context, *Rule) error
	Delete(ctx context.Context, projectID, id string) error
	// RecordMatch notes that an event rule matched at now.
	RecordMatch(ctx context.Context, projectID, id string, now time.Time) error
	// TryClaimFire notes a metric rule's match at now and reports true, unless
	// the rule fired after cooldownBefore.
	TryClaimFire(ctx context.Context, projectID, id string, now, cooldownBefore time.Time) (bool, error)
	// RecordDelivery stores the outcome of one notification: the time of the
	// latest success, or the message and time of the latest failure.
	RecordDelivery(ctx context.Context, projectID, id string, at time.Time, success bool, message string) error
}
