package listpositions_test

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	domaintrip "github.com/deadOk-core/GoTemplate/internal/domain/trip"
	"github.com/deadOk-core/GoTemplate/internal/model"
	"github.com/deadOk-core/GoTemplate/internal/usecase/trip/listpositions"
)

func TestListFiltersValidatedBeforeIOAndPassedUnchanged(t *testing.T) {
	at := time.Now().UTC()
	before := at.Add(-time.Hour)
	for _, test := range []struct {
		name    string
		filter  domaintrip.PositionFilter
		invalid bool
	}{
		{"all", domaintrip.PositionFilter{}, false},
		{"range and limit", domaintrip.PositionFilter{From: &before, To: &at, Limit: 1}, false},
		{"equal bounds", domaintrip.PositionFilter{From: &at, To: &at}, false},
		{"negative limit", domaintrip.PositionFilter{Limit: -1}, true},
		{"reversed range", domaintrip.PositionFilter{From: &at, To: &before}, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			repo := NewMocktripRepository(gomock.NewController(t))
			id := uuid.New()
			points := []model.TripPosition{{ID: 5, TripID: id}}
			if !test.invalid {
				get := repo.EXPECT().GetByID(t.Context(), id).Return(model.Trip{ID: id}, nil)
				repo.EXPECT().ListPositions(t.Context(), id, test.filter).Return(points, nil).After(get)
			}
			got, err := listpositions.NewUseCase(repo).List(t.Context(), id, test.filter)
			if test.invalid {
				var validation *domaintrip.ValidationError
				require.ErrorAs(t, err, &validation)
				require.Nil(t, got)
				return
			}
			require.NoError(t, err)
			require.Equal(t, points, got)
		})
	}
}
