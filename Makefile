.PHONY: build generate run test lint test-integration migrate migrate-down migrate-status

PROTOC ?= protoc

generate:
	go tool oapi-codegen \
	-generate types,chi-server \
	-include-operation-ids createTrip,getTrip,finishTrip,createTripPosition,listTripPositions,health,ready \
	-package api \
	-o internal/generated/api.gen.go \
	contracts/openapi/trip-service.openapi.yaml
	go generate ./internal/...
	mkdir -p internal/generated
	$(PROTOC) \
	--plugin=protoc-gen-go="$$(go tool -n protoc-gen-go)" \
	--plugin=protoc-gen-go-grpc="$$(go tool -n protoc-gen-go-grpc)" \
	--go_out=internal/generated --go_opt=paths=source_relative \
	--go_opt=Mpush/v1/push.proto=github.com/deadOk-core/GoTemplate/internal/generated/push/v1 \
	--go-grpc_out=internal/generated --go-grpc_opt=paths=source_relative \
	--go-grpc_opt=Mpush/v1/push.proto=github.com/deadOk-core/GoTemplate/internal/generated/push/v1 \
	-I contracts/proto \
	contracts/proto/trip/v1/trip_service.proto \
	contracts/proto/push/v1/push.proto

build:
	go build -o bin/trip-service ./cmd/trip-service

run:
	@set -a; . ./.env; set +a; go run ./cmd/trip-service

test:
	go test -race -count=2 -cover ./...

migrate:
	@set -a; . ./.env; set +a; go tool goose -dir migrations postgres "$$DATABASE_URL" up

migrate-down:
	@set -a; . ./.env; set +a; go tool goose -dir migrations postgres "$$DATABASE_URL" down

migrate-status:
	@set -a; . ./.env; set +a; go tool goose -dir migrations postgres "$$DATABASE_URL" status

lint:
	golangci-lint run ./...

test-integration:
	@set -a; . ./.env; set +a; \
	TEST_DATABASE_URL="$$DATABASE_URL" go test -tags=integration -race -count=2 ./internal/repository/... ./internal/producer/... ./internal/consumer/... ./internal/infra/postgres/transaction/...
