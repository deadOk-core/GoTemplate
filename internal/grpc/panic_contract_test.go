//go:generate go tool mockgen -source=panic_contract_test.go -destination=panic_mocks_test.go -package=grpc_test
package grpc_test

import "log/slog"

type logHandler interface{ slog.Handler }

var _ logHandler = (*MocklogHandler)(nil)
