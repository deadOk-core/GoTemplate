package convert

import (
	domaintrip "github.com/deadOk-core/GoTemplate/internal/domain/trip"
	pb "github.com/deadOk-core/GoTemplate/internal/generated/trip/v1"
)

func PositionFilter(request *pb.ListPositionsRequest) (domaintrip.PositionFilter, error) {
	from, err := optionalTime(request.GetFrom(), "from")
	if err != nil {
		return domaintrip.PositionFilter{}, err
	}
	to, err := optionalTime(request.GetTo(), "to")
	if err != nil {
		return domaintrip.PositionFilter{}, err
	}
	return domaintrip.PositionFilter{From: from, To: to, Limit: request.GetLimit()}, nil
}
