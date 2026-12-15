package push

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	pb "github.com/deadOk-core/GoTemplate/internal/generated/push/v1"
)

func TestGRPCGatewayRequest(t *testing.T) {
	for _, code := range []codes.Code{codes.OK, codes.Unavailable, codes.DeadlineExceeded, codes.ResourceExhausted} {
		t.Run(code.String(), func(t *testing.T) {
			client := NewMockpushClient(gomock.NewController(t))
			driverID, tripID := uuid.New(), uuid.New()
			var requestID string
			client.EXPECT().SendPush(gomock.Any(), gomock.Any()).DoAndReturn(func(ctx context.Context, request *pb.SendPushRequest, _ ...grpc.CallOption) (*pb.SendPushResponse, error) {
				deadline, ok := ctx.Deadline()
				require.True(t, ok)
				assert.LessOrEqual(t, time.Until(deadline), time.Second)
				assert.Equal(t, driverID.String(), request.GetRecipientId())
				assert.Equal(t, pb.PushKind_PUSH_KIND_REQUEST_POSITION, request.GetKind())
				assert.Equal(t, map[string]string{"trip_id": tripID.String()}, request.GetData())
				_, err := uuid.Parse(request.GetRequestId())
				require.NoError(t, err)
				if requestID != "" {
					assert.NotEqual(t, requestID, request.GetRequestId())
				}
				requestID = request.GetRequestId()
				return &pb.SendPushResponse{}, status.Error(code, "dependency response")
			}).Times(2)
			gateway := &GRPCGateway{client: client, timeout: time.Second}
			for range 2 {
				err := gateway.RequestPosition(t.Context(), driverID, tripID)
				assert.Equal(t, code, status.Code(err))
			}
		})
	}
}

func TestGRPCGatewayDeadlineAndCancellation(t *testing.T) {
	for _, cancelParent := range []bool{false, true} {
		client := NewMockpushClient(gomock.NewController(t))
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		if cancelParent {
			cancel()
		}
		client.EXPECT().SendPush(gomock.Any(), gomock.Any()).DoAndReturn(func(ctx context.Context, _ *pb.SendPushRequest, _ ...grpc.CallOption) (*pb.SendPushResponse, error) {
			<-ctx.Done()
			return nil, status.FromContextError(ctx.Err()).Err()
		})
		gateway := &GRPCGateway{client: client, timeout: time.Millisecond}
		err := gateway.RequestPosition(ctx, uuid.New(), uuid.New())
		want := codes.DeadlineExceeded
		if cancelParent {
			want = codes.Canceled
		}
		assert.Equal(t, want, status.Code(err))
	}
}
