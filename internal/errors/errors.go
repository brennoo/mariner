package errors

import (
	"fmt"
	"strings"
)

// AggregateError represents multiple errors collected during an operation.
type AggregateError struct {
	Message string
	Errors  []error
}

func (e *AggregateError) Error() string {
	if len(e.Errors) == 0 {
		return e.Message
	}
	msgs := make([]string, len(e.Errors))
	for i, err := range e.Errors {
		msgs[i] = err.Error()
	}
	return fmt.Sprintf("%s: %s", e.Message, strings.Join(msgs, "; "))
}

// Unwrap returns the underlying errors for errors.Is and errors.As compatibility.
func (e *AggregateError) Unwrap() []error {
	return e.Errors
}

func NewAggregateError(message string, errs []error) *AggregateError {
	return &AggregateError{
		Message: message,
		Errors:  errs,
	}
}
