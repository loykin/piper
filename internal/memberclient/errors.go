package memberclient

import (
	"encoding/json"
	"errors"
	"fmt"
)

const (
	ErrorCodeInternal          = "internal"
	ErrorCodeMemberUnavailable = "member_unavailable"
)

// RPCErrorEnvelope is the encoded error of one Member RPC. The code restores
// the sentinel the Home branches on (ErrMemberUnavailable → 503).
type RPCErrorEnvelope struct {
	Code      string `json:"code"`
	Message   string `json:"message"`
	Retryable bool   `json:"retryable"`
}

func EncodeRPCError(err error) string {
	envelope := RPCErrorEnvelope{Code: ErrorCodeInternal, Message: err.Error()}
	if errors.Is(err, ErrMemberUnavailable) {
		envelope.Code = ErrorCodeMemberUnavailable
		envelope.Retryable = true
	}
	encoded, marshalErr := json.Marshal(envelope)
	if marshalErr != nil {
		return err.Error()
	}
	return string(encoded)
}

func DecodeRPCError(encoded string) error {
	var envelope RPCErrorEnvelope
	if err := json.Unmarshal([]byte(encoded), &envelope); err != nil || envelope.Message == "" {
		return errors.New(encoded)
	}
	if envelope.Code == ErrorCodeMemberUnavailable {
		return fmt.Errorf("%w: %s", ErrMemberUnavailable, envelope.Message)
	}
	return errors.New(envelope.Message)
}
