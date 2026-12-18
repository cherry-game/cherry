// Package cherryError provides lightweight error constructors, typed framework
// errors and helpers used throughout the Cherry framework.
//
// Constructors:
//   - Errorf — create a formatted error, supporting %w wrapping
//   - Wrap / Wrapf — wrap an existing error with context
package cherryError

import (
	"errors"
	"fmt"
)

// Error creates a new error from a static string.
func Error(text string) error {
	return errors.New(text)
}

// Errorf creates a new error from a format string and args.
// It delegates to fmt.Errorf so %w wrapping is supported.
func Errorf(format string, a ...interface{}) error {
	return fmt.Errorf(format, a...)
}

// Wrap wraps an existing error with additional context text.
func Wrap(err error, text string) error {
	return Errorf("err:%v, text:%s", err, text)
}

// Wrapf wraps an existing error with formatted context text.
func Wrapf(err error, format string, a ...interface{}) error {
	text := fmt.Sprintf(format, a...)
	return Wrap(err, text)
}

// CodeError carries a non-zero remote response status code and its text
// through an error-returning infrastructure boundary.
type CodeError struct {
	Text string
	Code int32
}

func (e *CodeError) Error() string {
	return fmt.Sprintf("text = %s, code = %d", e.Text, e.Code)
}

// NewCodeError creates a CodeError.
func NewCodeError(text string, code int32) error {
	return &CodeError{Text: text, Code: code}
}
