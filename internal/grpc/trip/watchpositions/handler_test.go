package watchpositions_test

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"go.uber.org/goleak"
	"go.uber.org/mock/gomock"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	domaintrip "github.com/deadOk-core/GoTemplate/internal/domain/trip"
	pb "github.com/deadOk-core/GoTemplate/internal/generated/trip/v1"
	handler "github.com/deadOk-core/GoTemplate/internal/grpc/trip/watchpositions"
	"github.com/deadOk-core/GoTemplate/internal/model"
	watch "github.com/deadOk-core/GoTemplate/internal/usecase/trip/watchpositions"
)

func TestBlockedSendDoesNotPreventSlowClientDisconnection(t *testing.T) {
	defer goleak.VerifyNone(t)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	transportCtx, closeTransport := context.WithCancel(ctx)
	defer closeTransport()
	ctrl := gomock.NewController(t)
	getter, creator, stream := NewMocktripGetter(ctrl), NewMockpositionCreator(ctrl), NewMockpositionStream(ctrl)
	updates := watch.NewUseCase(creator, nil, getter, 1)
	defer updates.Close()
	id := uuid.New()
	getter.EXPECT().GetByID(gomock.Any(), id).Return(model.Trip{ID: id}, nil).Times(2)
	stream.EXPECT().Context().Return(transportCtx).AnyTimes()
	ready := make(chan struct{})
	stream.EXPECT().SendHeader(gomock.Any()).DoAndReturn(func(any) error { close(ready); return nil })
	blocked, left := make(chan struct{}), make(chan struct{})
	stream.EXPECT().Send(gomock.Any()).DoAndReturn(func(*pb.Position) error {
		close(blocked)
		defer close(left)
		<-transportCtx.Done()
		return status.FromContextError(transportCtx.Err()).Err()
	})
	creator.EXPECT().Create(gomock.Any(), id, gomock.Any()).Return(model.TripPosition{ID: 1, TripID: id}, nil).Times(3)
	fast, err := updates.Subscribe(ctx, id)
	require.NoError(t, err)
	defer fast.Close()
	result := make(chan error, 1)
	go func() {
		result <- handler.NewHandler(updates, time.Second).WatchTripPositions(&pb.WatchTripPositionsRequest{TripId: id.String()}, stream)
	}()
	select {
	case <-ready:
	case <-ctx.Done():
		t.Fatal("subscription was not registered")
	}
	for i := 0; i < 3; i++ {
		_, err := updates.Create(ctx, id, domaintrip.PositionParams{})
		require.NoError(t, err)
		select {
		case <-fast.Positions():
		case <-ctx.Done():
			t.Fatal("fast subscriber blocked")
		}
		if i == 0 {
			select {
			case <-blocked:
			case <-ctx.Done():
				t.Fatal("Send was not entered")
			}
		}
	}
	select {
	case err := <-result:
		require.Equal(t, codes.ResourceExhausted, status.Code(err))
	case <-ctx.Done():
		t.Fatal("full buffer did not terminate RPC")
	}
	closeTransport()
	select {
	case <-left:
	case <-ctx.Done():
		t.Fatal("sender goroutine leaked")
	}
}

func TestBlockedSendFinishDrainAndShutdown(t *testing.T) {
	const panicCase = "panic"
	for _, test := range []struct {
		name string
		code codes.Code
	}{
		{"drain", codes.OK}, {"timeout", codes.ResourceExhausted}, {"shutdown", codes.Unavailable}, {panicCase, codes.Internal},
	} {
		t.Run(test.name, func(t *testing.T) {
			defer goleak.VerifyNone(t)
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			transportCtx, closeTransport := context.WithCancel(ctx)
			defer closeTransport()
			ctrl := gomock.NewController(t)
			getter, creator, finisher, stream := NewMocktripGetter(ctrl), NewMockpositionCreator(ctrl), NewMocktripFinisher(ctrl), NewMockpositionStream(ctrl)
			updates := watch.NewUseCase(creator, finisher, getter, 2)
			defer updates.Close()
			id := uuid.New()
			getter.EXPECT().GetByID(gomock.Any(), id).Return(model.Trip{ID: id}, nil)
			stream.EXPECT().Context().Return(transportCtx).AnyTimes()
			ready, blocked, left, release := make(chan struct{}), make(chan struct{}), make(chan struct{}), make(chan struct{})
			stream.EXPECT().SendHeader(gomock.Any()).DoAndReturn(func(any) error { close(ready); return nil })
			stream.EXPECT().Send(gomock.Any()).DoAndReturn(func(*pb.Position) error {
				close(blocked)
				defer close(left)
				if test.name == panicCase {
					panic("send panic")
				}
				select {
				case <-transportCtx.Done():
					return status.FromContextError(transportCtx.Err()).Err()
				case <-release:
					return nil
				}
			})
			creator.EXPECT().Create(gomock.Any(), id, gomock.Any()).Return(model.TripPosition{ID: 1, TripID: id}, nil)
			endpoint := handler.NewHandler(updates, 100*time.Millisecond)
			result := make(chan error, 1)
			go func() {
				result <- endpoint.WatchTripPositions(&pb.WatchTripPositionsRequest{TripId: id.String()}, stream)
			}()
			select {
			case <-ready:
			case <-ctx.Done():
				t.Fatal("subscription was not registered")
			}
			_, err := updates.Create(ctx, id, domaintrip.PositionParams{})
			require.NoError(t, err)
			select {
			case <-blocked:
			case <-ctx.Done():
				t.Fatal("Send was not entered")
			}
			if test.name != panicCase {
				finisher.EXPECT().Finish(gomock.Any(), id).Return(model.Trip{ID: id}, nil)
				_, err = updates.Finish(ctx, id)
				require.NoError(t, err)
				if test.name == "drain" {
					close(release)
				}
				if test.name == "shutdown" {
					endpoint.Close()
				}
			}
			select {
			case err := <-result:
				require.Equal(t, test.code, status.Code(err))
			case <-ctx.Done():
				t.Fatal("stream did not terminate")
			}
			closeTransport()
			select {
			case <-left:
			case <-ctx.Done():
				t.Fatal("sender goroutine leaked")
			}
		})
	}
}
