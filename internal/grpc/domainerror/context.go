package domainerror

import (
	"context"
	"errors"

	"google.golang.org/grpc/status"
)

type operationError struct {
	cause  error
	mapped *status.Status
}

func (e *operationError) Error() string              { return e.mapped.Err().Error() }
func (e *operationError) Unwrap() error              { return e.cause }
func (e *operationError) GRPCStatus() *status.Status { return e.mapped }

func ErrorContext(_ context.Context, err error) error {
	mapped := Error(err)
	if mapped == nil {
		return nil
	}
	return &operationError{cause: err, mapped: status.Convert(mapped)}
}

func Cause(err error) error {
	var operation *operationError
	if errors.As(err, &operation) {
		return operation.cause
	}
	return err
}
