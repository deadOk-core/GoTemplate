//go:generate go tool mockgen -source=grpc_contract.go -destination=grpc_mocks_test.go -package=push
package push

import (
	"context"

	"google.golang.org/grpc"

	pb "github.com/deadOk-core/GoTemplate/internal/generated/push/v1"
)

type pushClient interface {
	SendPush(context.Context, *pb.SendPushRequest, ...grpc.CallOption) (*pb.SendPushResponse, error)
}
