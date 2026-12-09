package watchpositions

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"go.uber.org/goleak"
	"go.uber.org/mock/gomock"

	domaintrip "github.com/deadOk-core/GoTemplate/internal/domain/trip"
	"github.com/deadOk-core/GoTemplate/internal/model"
)

func fixture(t *testing.T, size int) (*UseCase, *MockpositionCreator, *MocktripFinisher, *MocktripGetter) {
	t.Helper()
	ctrl := gomock.NewController(t)
	creator, finisher, getter := NewMockpositionCreator(ctrl), NewMocktripFinisher(ctrl), NewMocktripGetter(ctrl)
	u := NewUseCase(creator, finisher, getter, size)
	t.Cleanup(u.Close)
	return u, creator, finisher, getter
}

func receive(t *testing.T, sub *Subscription) model.TripPosition {
	t.Helper()
	select {
	case got := <-sub.Positions():
		return got
	case <-t.Context().Done():
		t.Fatal("subscription timed out")
		return model.TripPosition{}
	}
}

func TestSubscribeBroadcastFinishAndIsolation(t *testing.T) {
	u, creator, finisher, getter := fixture(t, 2)
	id, other := uuid.New(), uuid.New()
	getter.EXPECT().GetByID(gomock.Any(), id).Return(model.Trip{ID: id, Status: domaintrip.StatusActive}, nil).Times(2)
	getter.EXPECT().GetByID(gomock.Any(), other).Return(model.Trip{ID: other, Status: domaintrip.StatusActive}, nil)
	first, err := u.Subscribe(t.Context(), id)
	require.NoError(t, err)
	second, err := u.Subscribe(t.Context(), id)
	require.NoError(t, err)
	isolated, err := u.Subscribe(t.Context(), other)
	require.NoError(t, err)
	position := model.TripPosition{ID: 1, TripID: id}
	creator.EXPECT().Create(gomock.Any(), id, gomock.Any()).Return(position, nil)
	got, err := u.Create(t.Context(), id, domaintrip.PositionParams{})
	require.NoError(t, err)
	require.Equal(t, position, got)
	require.Equal(t, position, receive(t, first))
	require.Equal(t, position, receive(t, second))
	select {
	case <-isolated.Positions():
		t.Fatal("another trip received a position")
	default:
	}
	cause := errors.New("save failed")
	creator.EXPECT().Create(gomock.Any(), id, gomock.Any()).Return(model.TripPosition{}, cause)
	_, err = u.Create(t.Context(), id, domaintrip.PositionParams{})
	require.ErrorIs(t, err, cause)
	select {
	case <-first.Positions():
		t.Fatal("failed save was published")
	default:
	}
	finisher.EXPECT().Finish(gomock.Any(), id).Return(model.Trip{}, cause)
	_, err = u.Finish(t.Context(), id)
	require.ErrorIs(t, err, cause)
	select {
	case <-first.Done():
		t.Fatal("failed finish closed stream")
	default:
	}
	finisher.EXPECT().Finish(gomock.Any(), id).Return(model.Trip{ID: id, Status: domaintrip.StatusCompleted}, nil)
	completed, err := u.Finish(t.Context(), id)
	require.NoError(t, err)
	require.Equal(t, domaintrip.StatusCompleted, completed.Status)
	require.NoError(t, first.Err())
	require.NoError(t, second.Err())
	select {
	case <-isolated.Done():
		t.Fatal("finish closed another trip")
	default:
	}
	first.Close()
	second.Close()
	isolated.Close()
	require.Empty(t, u.trips)
}

func TestSlowSubscriberDoesNotBlockOthers(t *testing.T) {
	u, creator, _, getter := fixture(t, 1)
	id := uuid.New()
	getter.EXPECT().GetByID(gomock.Any(), id).Return(model.Trip{ID: id}, nil).Times(2)
	slow, err := u.Subscribe(t.Context(), id)
	require.NoError(t, err)
	fast, err := u.Subscribe(t.Context(), id)
	require.NoError(t, err)
	for i := int64(1); i <= 3; i++ {
		point := model.TripPosition{ID: i, TripID: id}
		creator.EXPECT().Create(gomock.Any(), id, gomock.Any()).Return(point, nil)
		_, err := u.Create(t.Context(), id, domaintrip.PositionParams{})
		require.NoError(t, err)
		require.Equal(t, point, receive(t, fast))
	}
	require.ErrorIs(t, slow.Err(), ErrSlowSubscriber)
	slow.Close()
	require.Len(t, u.trips[id].subscribers, 1)
	fast.Close()
	require.Empty(t, u.trips)
}

func TestCompletedMissingAndStoppedSubscriptions(t *testing.T) {
	u, _, _, getter := fixture(t, 1)
	id := uuid.New()
	getter.EXPECT().GetByID(gomock.Any(), id).Return(model.Trip{}, domaintrip.ErrTripNotFound)
	sub, err := u.Subscribe(t.Context(), id)
	require.ErrorIs(t, err, domaintrip.ErrTripNotFound)
	require.Nil(t, sub)
	getter.EXPECT().GetByID(gomock.Any(), id).Return(model.Trip{Status: domaintrip.StatusCompleted}, nil)
	sub, err = u.Subscribe(t.Context(), id)
	require.NoError(t, err)
	require.NoError(t, sub.Err())
	sub.Close()
	getter.EXPECT().GetByID(gomock.Any(), id).Return(model.Trip{}, nil)
	sub, err = u.Subscribe(t.Context(), id)
	require.NoError(t, err)
	u.Close()
	u.Close()
	require.ErrorIs(t, sub.Err(), ErrStopped)
	sub.Close()
	getter.EXPECT().GetByID(gomock.Any(), id).Return(model.Trip{}, nil)
	sub, err = u.Subscribe(t.Context(), id)
	require.ErrorIs(t, err, ErrStopped)
	require.Nil(t, sub)
	require.Empty(t, u.trips)
}

func TestConcurrentSubscribeUnsubscribeAndShutdown(t *testing.T) {
	defer goleak.VerifyNone(t)
	u, creator, _, getter := fixture(t, 2)
	getter.EXPECT().GetByID(gomock.Any(), gomock.Any()).Return(model.Trip{}, nil).AnyTimes()
	creator.EXPECT().Create(gomock.Any(), gomock.Any(), gomock.Any()).Return(model.TripPosition{}, nil).AnyTimes()
	var workers sync.WaitGroup
	for range 20 {
		workers.Go(func() {
			for range 20 {
				id := uuid.New()
				sub, err := u.Subscribe(t.Context(), id)
				if err != nil {
					require.ErrorIs(t, err, ErrStopped)
					continue
				}
				_, err = u.Create(t.Context(), id, domaintrip.PositionParams{})
				require.NoError(t, err)
				sub.Close()
				sub.Close()
			}
		})
	}
	workers.Go(u.Close)
	workers.Wait()
	u.mu.Lock()
	defer u.mu.Unlock()
	require.Empty(t, u.trips)
}

func TestPerTripOrderingAndCancellation(t *testing.T) {
	defer goleak.VerifyNone(t)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	u, creator, finisher, getter := fixture(t, 2)
	id := uuid.New()
	started, release := make(chan struct{}), make(chan struct{})
	creator.EXPECT().Create(gomock.Any(), id, gomock.Any()).DoAndReturn(func(context.Context, uuid.UUID, domaintrip.PositionParams) (model.TripPosition, error) {
		close(started)
		<-release
		return model.TripPosition{ID: 1, TripID: id}, nil
	})
	created := make(chan error, 1)
	go func() { _, err := u.Create(ctx, id, domaintrip.PositionParams{}); created <- err }()
	<-started
	waiting, stopWaiting := context.WithCancel(ctx)
	stopWaiting()
	_, err := u.Subscribe(waiting, id)
	require.ErrorIs(t, err, context.Canceled)
	other := uuid.New()
	getter.EXPECT().GetByID(gomock.Any(), other).Return(model.Trip{}, nil)
	sub, err := u.Subscribe(ctx, other)
	require.NoError(t, err)
	sub.Close()
	finisher.EXPECT().Finish(gomock.Any(), id).Return(model.Trip{ID: id, Status: domaintrip.StatusCompleted}, nil)
	finished := make(chan error, 1)
	go func() { _, err := u.Finish(ctx, id); finished <- err }()
	close(release)
	require.NoError(t, <-created)
	require.NoError(t, <-finished)
	require.Empty(t, u.trips)
}
