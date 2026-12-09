package tripcommands

import (
	"context"
	"errors"
	"fmt"
)

type dlqWriteError struct{ cause error }

func (e *dlqWriteError) Error() string { return fmt.Sprintf("write command to DLQ: %v", e.cause) }
func (e *dlqWriteError) Unwrap() error { return e.cause }

func (c *Consumer) logPartitionFailure(ctx context.Context, partition int, err error) {
	var logged *dlqWriteError
	if errors.As(err, &logged) {
		return
	}
	c.logger.ErrorContext(ctx, "command partition stopped without commit", "partition", partition, "error", err)
}
