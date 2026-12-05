package notebook

import "errors"

var (
	ErrNotFound = errors.New("notebook resource not found")
	ErrConflict = errors.New("notebook resource conflict")
	// ErrRuntimeMismatch: a runtime reported on a notebook another runtime
	// owns.
	ErrRuntimeMismatch = errors.New("notebook owned by another runtime")
)
