package watchpositions

import (
	"context"
	"errors"
	"sync"

	"github.com/google/uuid"

	domaintrip "github.com/deadOk-core/GoTemplate/internal/domain/trip"
	"github.com/deadOk-core/GoTemplate/internal/model"
)

var (
	ErrSlowSubscriber = errors.New("position subscriber buffer is full")
	ErrStopped        = errors.New("position subscriptions stopped")
)

type UseCase struct {
	creator    positionCreator
	finisher   tripFinisher
	getter     tripGetter
	bufferSize int
	mu         sync.Mutex
	trips      map[uuid.UUID]*tripState
	stopped    bool
}

type tripState struct {
	gate        chan struct{}
	references  int
	subscribers map[*Subscription]struct{}
}

type Subscription struct {
	positions chan model.TripPosition
	done      chan struct{}
	err       error
	close     func()
}

func NewUseCase(creator positionCreator, finisher tripFinisher, getter tripGetter, bufferSize int) *UseCase {
	return &UseCase{creator: creator, finisher: finisher, getter: getter, bufferSize: bufferSize, trips: make(map[uuid.UUID]*tripState)}
}

func (s *Subscription) Positions() <-chan model.TripPosition { return s.positions }
func (s *Subscription) Done() <-chan struct{}                { return s.done }
func (s *Subscription) Err() error                           { <-s.done; return s.err }
func (s *Subscription) Close()                               { s.close() }

func (u *UseCase) acquire(ctx context.Context, id uuid.UUID) (*tripState, func(), error) {
	u.mu.Lock()
	state := u.trips[id]
	if state == nil {
		state = &tripState{gate: make(chan struct{}, 1), subscribers: make(map[*Subscription]struct{})}
		state.gate <- struct{}{}
		u.trips[id] = state
	}
	state.references++
	u.mu.Unlock()
	select {
	case <-ctx.Done():
		u.mu.Lock()
		u.releaseLocked(id, state)
		u.mu.Unlock()
		return nil, nil, ctx.Err()
	case <-state.gate:
		return state, func() {
			state.gate <- struct{}{}
			u.mu.Lock()
			u.releaseLocked(id, state)
			u.mu.Unlock()
		}, nil
	}
}

func (u *UseCase) releaseLocked(id uuid.UUID, state *tripState) {
	state.references--
	if state.references == 0 {
		delete(u.trips, id)
	}
}

func (u *UseCase) Subscribe(ctx context.Context, id uuid.UUID) (*Subscription, error) {
	state, release, err := u.acquire(ctx, id)
	if err != nil {
		return nil, err
	}
	defer release()
	trip, err := u.getter.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.stopped {
		return nil, ErrStopped
	}
	sub := &Subscription{positions: make(chan model.TripPosition, u.bufferSize), done: make(chan struct{})}
	sub.close = func() {
		u.mu.Lock()
		defer u.mu.Unlock()
		u.removeLocked(id, state, sub, nil)
	}
	state.subscribers[sub] = struct{}{}
	state.references++
	if trip.Status == domaintrip.StatusCompleted {
		u.removeLocked(id, state, sub, nil)
	}
	return sub, nil
}

func (u *UseCase) Create(ctx context.Context, id uuid.UUID, params domaintrip.PositionParams) (model.TripPosition, error) {
	state, release, err := u.acquire(ctx, id)
	if err != nil {
		return model.TripPosition{}, err
	}
	defer release()
	position, err := u.creator.Create(ctx, id, params)
	if err != nil {
		return model.TripPosition{}, err
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	for sub := range state.subscribers {
		select {
		case sub.positions <- position:
		default:
			u.removeLocked(id, state, sub, ErrSlowSubscriber)
		}
	}
	return position, nil
}

func (u *UseCase) Finish(ctx context.Context, id uuid.UUID) (model.Trip, error) {
	state, release, err := u.acquire(ctx, id)
	if err != nil {
		return model.Trip{}, err
	}
	defer release()
	trip, err := u.finisher.Finish(ctx, id)
	if err != nil {
		return model.Trip{}, err
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	for sub := range state.subscribers {
		u.removeLocked(id, state, sub, nil)
	}
	return trip, nil
}

func (u *UseCase) removeLocked(id uuid.UUID, state *tripState, sub *Subscription, err error) {
	if _, exists := state.subscribers[sub]; !exists {
		return
	}
	delete(state.subscribers, sub)
	sub.err = err
	close(sub.done)
	close(sub.positions)
	u.releaseLocked(id, state)
}

func (u *UseCase) Close() {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.stopped = true
	for id, state := range u.trips {
		for sub := range state.subscribers {
			u.removeLocked(id, state, sub, ErrStopped)
		}
	}
}
