package container

import (
	"context"
	"errors"
)

func (c *Container) Shutdown(ctx context.Context) error {
	done := make(chan error, 3)
	go func() {
		err := c.Server.Shutdown(ctx)
		if err != nil {
			err = errors.Join(err, c.Server.Close())
		}
		done <- err
	}()
	go func() { c.GRPCServer.GracefulStop(); done <- nil }()
	go func() { done <- c.commandConsumer.Shutdown(ctx) }()
	var result error
	for range 3 {
		select {
		case err := <-done:
			result = errors.Join(result, err)
		case <-ctx.Done():
			return errors.Join(result, ctx.Err())
		}
	}
	return result
}
