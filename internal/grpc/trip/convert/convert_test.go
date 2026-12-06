package convert_test

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	domaintrip "github.com/deadOk-core/GoTemplate/internal/domain/trip"
	pb "github.com/deadOk-core/GoTemplate/internal/generated/trip/v1"
	"github.com/deadOk-core/GoTemplate/internal/grpc/trip/convert"
	"github.com/deadOk-core/GoTemplate/internal/model"
)

const malformedUUID = "bad"

func TestTripRoundTrip(t *testing.T) {
	at := time.Date(2026, 12, 4, 10, 0, 0, 123, time.UTC)
	zero := time.Time{}
	tests := []struct {
		name     string
		state    domaintrip.Status
		started  time.Time
		finished *time.Time
		last     *time.Time
		want     pb.TripStatus
	}{
		{"active", domaintrip.StatusActive, at, nil, nil, pb.TripStatus_TRIP_STATUS_ACTIVE},
		{"completed", domaintrip.StatusCompleted, at, &at, &at, pb.TripStatus_TRIP_STATUS_COMPLETED},
		{"zero times", "", zero, &zero, &zero, pb.TripStatus_TRIP_STATUS_UNSPECIFIED},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			value := model.Trip{
				ID: uuid.New(), UserID: uuid.New(), DriverID: uuid.New(),
				StartLatitude: 55, StartLongitude: 37, EndLatitude: 56, EndLongitude: 38, Price: 1500,
				Status: tt.state, StartedAt: tt.started, FinishedAt: tt.finished, LastPositionAt: tt.last,
			}
			encoded := convert.Trip(value)
			assert.Equal(t, tt.want, encoded.GetStatus())
			decoded, err := convert.TripModel(encoded)
			require.NoError(t, err)
			assert.Equal(t, value.ID, decoded.ID)
			assert.Equal(t, value.UserID, decoded.UserID)
			assert.Equal(t, value.DriverID, decoded.DriverID)
			assert.Equal(t, value.StartLatitude, decoded.StartLatitude)
			assert.Equal(t, value.StartLongitude, decoded.StartLongitude)
			assert.Equal(t, value.EndLatitude, decoded.EndLatitude)
			assert.Equal(t, value.EndLongitude, decoded.EndLongitude)
			assert.Equal(t, value.Price, decoded.Price)
			assert.Equal(t, value.Status, decoded.Status)
			assert.True(t, value.StartedAt.Equal(decoded.StartedAt))
			assert.Equal(t, value.FinishedAt == nil, decoded.FinishedAt == nil)
			if value.FinishedAt != nil {
				require.NotNil(t, decoded.FinishedAt)
				assert.True(t, value.FinishedAt.Equal(*decoded.FinishedAt))
			}
			assert.Equal(t, value.LastPositionAt == nil, decoded.LastPositionAt == nil)
			if value.LastPositionAt != nil {
				require.NotNil(t, decoded.LastPositionAt)
				assert.True(t, value.LastPositionAt.Equal(*decoded.LastPositionAt))
			}
			assert.True(t, proto.Equal(encoded, convert.Trip(decoded)))
		})
	}
}

func TestTripModelRejectsMalformedData(t *testing.T) {
	base := convert.Trip(model.Trip{ID: uuid.New(), UserID: uuid.New(), DriverID: uuid.New()})
	tests := []struct {
		name   string
		change func(*pb.Trip)
	}{
		{"id", func(v *pb.Trip) { v.Id = malformedUUID }},
		{"user", func(v *pb.Trip) { v.UserId = malformedUUID }},
		{"driver", func(v *pb.Trip) { v.DriverId = malformedUUID }},
		{"start", func(v *pb.Trip) { v.StartPoint = nil }},
		{"end", func(v *pb.Trip) { v.EndPoint = nil }},
		{"status", func(v *pb.Trip) { v.Status = 99 }},
		{"started", func(v *pb.Trip) { v.StartedAt = &timestamppb.Timestamp{Nanos: -1} }},
		{"finished", func(v *pb.Trip) { v.FinishedAt = &timestamppb.Timestamp{Nanos: -1} }},
		{"last", func(v *pb.Trip) { v.LastPositionAt = &timestamppb.Timestamp{Nanos: -1} }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			value := proto.Clone(base).(*pb.Trip)
			tt.change(value)
			_, err := convert.TripModel(value)
			var validation *domaintrip.ValidationError
			require.ErrorAs(t, err, &validation)
		})
	}
}

func TestPositionRoundTrip(t *testing.T) {
	for _, at := range []time.Time{{}, time.Date(2026, 12, 4, 10, 0, 0, 123, time.UTC)} {
		value := model.TripPosition{ID: 7, TripID: uuid.New(), PositionParams: domaintrip.PositionParams{Latitude: 55, Longitude: 37, RecordedAt: at}}
		encoded := convert.Position(value)
		decoded, err := convert.PositionModel(encoded)
		require.NoError(t, err)
		assert.Equal(t, value.ID, decoded.ID)
		assert.Equal(t, value.TripID, decoded.TripID)
		assert.Equal(t, value.Latitude, decoded.Latitude)
		assert.Equal(t, value.Longitude, decoded.Longitude)
		assert.True(t, value.RecordedAt.Equal(decoded.RecordedAt))
		assert.True(t, proto.Equal(encoded, convert.Position(decoded)))
	}
}

func TestPositionModelRejectsMalformedData(t *testing.T) {
	tests := []*pb.Position{
		{TripId: malformedUUID},
		{TripId: uuid.NewString()},
		{TripId: uuid.NewString(), Coordinates: &pb.Coordinates{}, RecordedAt: &timestamppb.Timestamp{Nanos: -1}},
	}
	for _, value := range tests {
		_, err := convert.PositionModel(value)
		var validation *domaintrip.ValidationError
		require.ErrorAs(t, err, &validation)
	}
}

func TestNilConversions(t *testing.T) {
	trip, err := convert.TripModel(nil)
	require.NoError(t, err)
	assert.Empty(t, trip)
	position, err := convert.PositionModel(nil)
	require.NoError(t, err)
	assert.Empty(t, position)
	at, err := convert.Time(nil, "time")
	require.NoError(t, err)
	assert.True(t, at.IsZero())
}

func TestTimeAndUUID(t *testing.T) {
	_, err := convert.UUID(uuid.Nil.String(), "id")
	require.Error(t, err)
	for _, value := range []*timestamppb.Timestamp{{Nanos: -1}, {Seconds: 253402300800}} {
		_, err = convert.Time(value, "time")
		require.Error(t, err)
	}
	at := time.Date(2026, 12, 4, 10, 0, 0, 123, time.FixedZone("offset", 5*60*60))
	decoded, err := convert.Time(timestamppb.New(at), "time")
	require.NoError(t, err)
	assert.True(t, at.Equal(decoded))
}
