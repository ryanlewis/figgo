package parser

import "errors"

// ErrBadFormat matches every error that means the font itself is not valid, as
// opposed to a failure to read it. figgo exports it as ErrBadFontFormat.
var ErrBadFormat = errors.New("bad font format")

// formatError makes an error match ErrBadFormat and leaves its text alone.
type formatError struct {
	error
}

// BadFormat returns err so that it also matches ErrBadFormat.
func BadFormat(err error) error {
	return &formatError{err}
}

func (e *formatError) Unwrap() error { return e.error }

func (e *formatError) Is(target error) bool { return target == ErrBadFormat }
