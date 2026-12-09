package watchpositions

import (
	"context"
	"errors"
	"fmt"
	"runtime/debug"
	"sync"
	"time"

	"github.com/google/uuid"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	pb "github.com/deadOk-core/GoTemplate/internal/generated/trip/v1"
	"github.com/deadOk-core/GoTemplate/internal/grpc/domainerror"
	"github.com/deadOk-core/GoTemplate/internal/grpc/trip/convert"
	watch "github.com/deadOk-core/GoTemplate/internal/usecase/trip/watchpositions"
)

type subscriber interface {
	Subscribe(context.Context, uuid.UUID) (*watch.Subscription, error)
	Close()
}

type Handler struct {
	useCase      subscriber
	drainTimeout time.Duration
	stopped      chan struct{}
	stopOnce     sync.Once
}

func NewHandler(useCase subscriber, drainTimeout time.Duration) *Handler {
	return &Handler{useCase: useCase, drainTimeout: drainTimeout, stopped: make(chan struct{})}
}
func (h *Handler) Close() { h.stopOnce.Do(func() { close(h.stopped); h.useCase.Close() }) }

func streamError(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, watch.ErrSlowSubscriber):
		return status.Error(codes.ResourceExhausted, "position subscriber buffer is full")
	case errors.Is(err, watch.ErrStopped):
		return status.Error(codes.Unavailable, "service is stopping")
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return status.FromContextError(err).Err()
	default:
		return err
	}
}

func (h *Handler) WatchTripPositions(req *pb.WatchTripPositionsRequest, stream grpc.ServerStreamingServer[pb.Position]) error {
	id, err := convert.UUID(req.GetTripId(), "trip_id")
	if err != nil {
		return domainerror.ErrorContext(stream.Context(), err)
	}
	sub, err := h.useCase.Subscribe(stream.Context(), id)
	if err != nil {
		if errors.Is(err, watch.ErrStopped) || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return streamError(err)
		}
		return domainerror.ErrorContext(stream.Context(), err)
	}
	defer sub.Close()
	if err := stream.SendHeader(metadata.MD{}); err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(stream.Context())
	defer cancel()
	sent := make(chan error, 1)
	go func() { sent <- sendPositions(ctx, stream, sub) }()
	select {
	case <-h.stopped:
		return streamError(watch.ErrStopped)
	case <-stream.Context().Done():
		return streamError(stream.Context().Err())
	case <-sub.Done():
		if err := sub.Err(); err != nil {
			return streamError(err)
		}
		return h.drain(stream.Context(), sent)
	case err := <-sent:
		return err
	}
}

func (h *Handler) drain(ctx context.Context, sent <-chan error) error {
	drainCtx, cancel := context.WithTimeout(ctx, h.drainTimeout)
	defer cancel()
	select {
	case <-h.stopped:
		return streamError(watch.ErrStopped)
	case err := <-sent:
		return err
	case <-drainCtx.Done():
		if ctx.Err() != nil {
			return streamError(ctx.Err())
		}
		return status.Error(codes.ResourceExhausted, "position subscriber did not drain")
	}
}

func sendPositions(ctx context.Context, stream grpc.ServerStreamingServer[pb.Position], sub *watch.Subscription) (err error) {
	defer func() {
		if value := recover(); value != nil {
			err = domainerror.ErrorContext(ctx, fmt.Errorf("position stream panic: %v; stack: %s", value, debug.Stack()))
		}
	}()
	for {
		select {
		case <-ctx.Done():
			return streamError(ctx.Err())
		case position, ok := <-sub.Positions():
			if !ok {
				return streamError(sub.Err())
			}
			if err := stream.Send(convert.Position(position)); err != nil {
				return err
			}
		}
	}
}
