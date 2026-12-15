//go:build integration

package trip_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	domaintrip "github.com/deadOk-core/GoTemplate/internal/domain/trip"
	"github.com/deadOk-core/GoTemplate/internal/model"
)

func TestListPositionsFiltersInPostgres(t *testing.T) {
	pool, repo := newTestRepository(t)
	trip := newTestTrip(t, pool)
	_, err := repo.Create(t.Context(), trip)
	require.NoError(t, err)
	at := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)
	middle, end, after := at.Add(time.Second), at.Add(2*time.Second), at.Add(time.Hour)
	saved := make([]model.TripPosition, 0, 4)
	for _, recorded := range []time.Time{at, middle, middle, end} {
		point, err := repo.InsertPosition(t.Context(), model.TripPosition{TripID: trip.ID, PositionParams: domaintrip.PositionParams{Latitude: 55, Longitude: 37, RecordedAt: recorded}})
		require.NoError(t, err)
		saved = append(saved, point)
	}
	for _, test := range []struct {
		name    string
		filter  domaintrip.PositionFilter
		indexes []int
	}{
		{"all", domaintrip.PositionFilter{}, []int{0, 1, 2, 3}},
		{"from inclusive", domaintrip.PositionFilter{From: &middle}, []int{1, 2, 3}},
		{"to inclusive", domaintrip.PositionFilter{To: &middle}, []int{0, 1, 2}},
		{"equal bounds", domaintrip.PositionFilter{From: &middle, To: &middle}, []int{1, 2}},
		{"range then limit", domaintrip.PositionFilter{From: &middle, To: &end, Limit: 1}, []int{1}},
		{"stable equal time order", domaintrip.PositionFilter{From: &middle, Limit: 2}, []int{1, 2}},
		{"limit only", domaintrip.PositionFilter{Limit: 2}, []int{0, 1}},
		{"no matches", domaintrip.PositionFilter{From: &after}, nil},
	} {
		t.Run(test.name, func(t *testing.T) {
			got, err := repo.ListPositions(t.Context(), trip.ID, test.filter)
			require.NoError(t, err)
			require.Len(t, got, len(test.indexes))
			for i, index := range test.indexes {
				require.Equal(t, saved[index].ID, got[i].ID)
			}
		})
	}
}
