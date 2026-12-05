package pipeline

import "errors"

// ErrInvalidRunInput marks a run request that is refused as the caller's
// mistake (HTTP 400): for example a raw-YAML run that uses source: local,
// or a rerun whose template version was deleted. Errors built with
// InvalidRunInput match it with errors.Is and keep their own message, which
// is shown to the user as-is.
var ErrInvalidRunInput = errors.New("invalid run input")

// InvalidRunInput marks err as an ErrInvalidRunInput without changing its
// message.
func InvalidRunInput(err error) error { return invalidRunInput{err} }

type invalidRunInput struct{ err error }

func (e invalidRunInput) Error() string        { return e.err.Error() }
func (e invalidRunInput) Unwrap() error        { return e.err }
func (e invalidRunInput) Is(target error) bool { return target == ErrInvalidRunInput }
