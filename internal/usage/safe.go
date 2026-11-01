package usage

import (
	"errors"
	"fmt"
	"reflect"

	"github.com/es94111/vidora/internal/admin"
)

// HTTPFailure is an error that carries the provider's HTTP status.
//
// The reference implementation found it by walking __cause__ for
// urllib.error.HTTPError. That dependency cannot be mirrored: internal/ai calls
// back into this package to capture tokens, so this package must not import it.
// The status is therefore discovered structurally, and the provider client
// reports it through this interface.
type HTTPFailure interface {
	HTTPStatus() int
}

// SafeError describes a failed AI request without quoting the request or the
// provider's answer, both of which routinely contain user content and secrets.
func SafeError(err error) string {
	for current := err; current != nil; current = errors.Unwrap(current) {
		failure, ok := current.(HTTPFailure)
		if !ok {
			continue
		}
		if code := failure.HTTPStatus(); code > 0 {
			return fmt.Sprintf("AI 供應商回應 HTTP %d；未保存供應商回應內容。", code)
		}
	}
	var refused *admin.Error
	if errors.As(err, &refused) {
		return refused.Message
	}
	return fmt.Sprintf("AI 請求失敗（%s）；未保存請求或回應內容。", errorName(err))
}

// errorName is type(error).__name__: the bare type without its package.
func errorName(err error) string {
	name := reflect.TypeOf(err)
	if name == nil {
		return "error"
	}
	for name.Kind() == reflect.Pointer {
		name = name.Elem()
	}
	return name.Name()
}
