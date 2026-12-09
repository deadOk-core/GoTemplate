package container

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/metric"

	"github.com/deadOk-core/GoTemplate/internal/config"
	"github.com/deadOk-core/GoTemplate/internal/consumer/tripcommands"
	api "github.com/deadOk-core/GoTemplate/internal/generated"
	grpcapi "github.com/deadOk-core/GoTemplate/internal/grpc"
	grpcadd "github.com/deadOk-core/GoTemplate/internal/grpc/trip/addposition"
	grpccreate "github.com/deadOk-core/GoTemplate/internal/grpc/trip/create"
	grpcfinish "github.com/deadOk-core/GoTemplate/internal/grpc/trip/finish"
	grpcget "github.com/deadOk-core/GoTemplate/internal/grpc/trip/get"
	grpclist "github.com/deadOk-core/GoTemplate/internal/grpc/trip/listpositions"
	grpcwatch "github.com/deadOk-core/GoTemplate/internal/grpc/trip/watchpositions"
	httpapi "github.com/deadOk-core/GoTemplate/internal/http"
	httpmiddleware "github.com/deadOk-core/GoTemplate/internal/http/middleware"
	createhandler "github.com/deadOk-core/GoTemplate/internal/http/trip/create"
	createpositionhandler "github.com/deadOk-core/GoTemplate/internal/http/trip/createposition"
	finishhandler "github.com/deadOk-core/GoTemplate/internal/http/trip/finish"
	gethandler "github.com/deadOk-core/GoTemplate/internal/http/trip/get"
	listpositionshandler "github.com/deadOk-core/GoTemplate/internal/http/trip/listpositions"
	"github.com/deadOk-core/GoTemplate/internal/infra/kafka"
	"github.com/deadOk-core/GoTemplate/internal/infra/postgres"
	"github.com/deadOk-core/GoTemplate/internal/infra/postgres/transaction"
	"github.com/deadOk-core/GoTemplate/internal/infra/telemetry"
	"github.com/deadOk-core/GoTemplate/internal/producer/tripcompleted"
	"github.com/deadOk-core/GoTemplate/internal/repository/processedcommands"
	triprepository "github.com/deadOk-core/GoTemplate/internal/repository/trip"
	createusecase "github.com/deadOk-core/GoTemplate/internal/usecase/trip/create"
	"github.com/deadOk-core/GoTemplate/internal/usecase/trip/createcommand"
	createpositionusecase "github.com/deadOk-core/GoTemplate/internal/usecase/trip/createposition"
	finishusecase "github.com/deadOk-core/GoTemplate/internal/usecase/trip/finish"
	getusecase "github.com/deadOk-core/GoTemplate/internal/usecase/trip/get"
	listpositionsusecase "github.com/deadOk-core/GoTemplate/internal/usecase/trip/listpositions"
	"github.com/deadOk-core/GoTemplate/internal/usecase/trip/watchpositions"
	"github.com/deadOk-core/GoTemplate/internal/worker/positions"
)

type Container struct {
	Server            *http.Server
	GRPCServer        *grpcapi.Server
	CommandCreator    *createcommand.UseCase
	commandConsumer   *tripcommands.Consumer
	pool              *pgxpool.Pool
	Logger            *slog.Logger
	shutdownTelemetry func(context.Context) error
	closePush         func() error
	closeBroker       func() error
	closeLag          func()
	stopScanner       context.CancelFunc
	stopWorkers       context.CancelFunc
	positionsDone     <-chan struct{}
}

func NewContainer(ctx context.Context, cfg config.Config) (*Container, error) {
	logger := telemetry.NewLogger(
		os.Stdout,
		cfg.LogLevel,
		cfg.ServiceName,
	)

	shutdownTelemetry, err := telemetry.Setup(ctx, cfg, logger)
	if err != nil {
		return nil, fmt.Errorf("setup telemetry: %w", err)
	}
	var pool *pgxpool.Pool
	var closePush func() error
	var closeBroker func() error
	var closeLag func()
	initialized := false
	defer func() {
		if !initialized {
			if closeBroker != nil {
				_ = closeBroker()
			}
			if closePush != nil {
				_ = closePush()
			}
			cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cfg.ShutdownTimeout)
			defer cancel()
			if err := shutdownTelemetry(cleanupCtx); err != nil {
				logger.WarnContext(cleanupCtx, "cleanup telemetry", "error", err)
			}
			if closeLag != nil {
				closeLag()
			}
			if pool != nil {
				pool.Close()
			}
		}
	}()
	pool, err = postgres.NewPool(ctx, cfg.Database)
	if err != nil {
		return nil, fmt.Errorf("create postgres pool: %w", err)
	}
	meter := otel.Meter("trip-service/trips")
	created, err := meter.Int64Counter("tripgo.trips.created", metric.WithUnit("{trip}"))
	if err != nil {
		return nil, fmt.Errorf("create trips created metric: %w", err)
	}
	completed, err := meter.Int64Counter("tripgo.trips.completed", metric.WithUnit("{trip}"))
	if err != nil {
		return nil, fmt.Errorf("create trips completed metric: %w", err)
	}
	created.Add(ctx, 0)
	completed.Add(ctx, 0)
	repository := triprepository.NewRepository(pool, cfg.Database.QueryTimeout)
	if err := telemetry.RegisterActiveTrips(repository, meter); err != nil {
		return nil, err
	}

	pushGateway, closeGateway, err := newPushGateway(cfg.Push, logger)
	if err != nil {
		return nil, err
	}
	closePush = closeGateway
	positionsMeter := otel.Meter("trip-service/positions")
	savedPositions, err := positionsMeter.Int64Counter("tripgo.positions.saved", metric.WithUnit("{position}"))
	if err != nil {
		return nil, fmt.Errorf("create positions saved metric: %w", err)
	}
	savedPositions.Add(ctx, 0)
	requester, err := positions.NewRequester(pushGateway, logger, positionsMeter)
	if err != nil {
		return nil, err
	}
	positionPool, err := positions.NewPool(repository, requester, logger, positionsMeter,
		otel.Tracer("trip-service/positions"), cfg.Positions, cfg.Push.RequestTimeout)
	if err != nil {
		return nil, err
	}

	lagReader := kafka.NewLagReader(cfg.Broker)
	closeLag = lagReader.Close
	if err := telemetry.RegisterConsumerLag(lagReader, otel.Meter("trip-service/commands")); err != nil {
		return nil, err
	}
	writer := kafka.NewWriter(cfg.Broker)
	dlqWriter := kafka.NewTopicWriter(cfg.Broker, cfg.Broker.CommandsDLQTopic)
	closeBroker = func() error { return errors.Join(writer.Close(), dlqWriter.Close()) }
	publisher, err := tripcompleted.NewPublisher(ctx, writer, cfg.Broker.EventsTopic, cfg.Broker.RequestTimeout, logger, otel.Meter("trip-service/events"), otel.Tracer("trip-service/events"))
	if err != nil {
		return nil, err
	}
	txManager := transaction.NewTransactionManager(pool, cfg.Database.QueryTimeout)

	createUseCase := createusecase.NewUseCase(repository, txManager, logger, created)
	commandRepository := processedcommands.NewRepository(pool, cfg.Database.QueryTimeout)
	commandCreator := createcommand.NewUseCase(createUseCase, commandRepository)
	getUseCase := getusecase.NewUseCase(repository)
	finishUseCase := finishusecase.NewUseCase(repository, txManager, logger, completed, publisher)
	createPositionUseCase := createpositionusecase.NewUseCase(repository, txManager, positionPool, savedPositions)
	positionUpdates := watchpositions.NewUseCase(createPositionUseCase, finishUseCase, getUseCase, cfg.WatchBufferSize)
	listPositionsUseCase := listpositionsusecase.NewUseCase(repository)

	createHandler := createhandler.NewHandler(createUseCase, logger)
	getHandler := gethandler.NewHandler(getUseCase, logger)
	finishHandler := finishhandler.NewHandler(positionUpdates, logger)
	createPositionHandler := createpositionhandler.NewHandler(positionUpdates)
	listPositionsHandler := listpositionshandler.NewHandler(listPositionsUseCase)

	handler := httpapi.NewHandler(
		createHandler,
		getHandler,
		finishHandler,
		createPositionHandler,
		listPositionsHandler,
		pool,
		cfg.Database.QueryTimeout,
		logger,
	)

	router := chi.NewRouter()

	api.HandlerWithOptions(
		handler,
		api.ChiServerOptions{
			BaseRouter:       router,
			ErrorHandlerFunc: handler.HandleRequestError,
		},
	)
	middleware, err := httpmiddleware.New(router, logger, otel.GetMeterProvider(), otel.GetTracerProvider())
	if err != nil {
		return nil, err
	}

	server := &http.Server{
		Addr:              cfg.HTTPAddr,
		Handler:           middleware.Handler(),
		ReadTimeout:       cfg.ShutdownTimeout,
		ReadHeaderTimeout: cfg.ShutdownTimeout,
		WriteTimeout:      cfg.ShutdownTimeout,
		IdleTimeout:       cfg.ShutdownTimeout,
		ErrorLog:          slog.NewLogLogger(logger.Handler(), slog.LevelError),
	}

	grpcServer, err := grpcapi.NewServer(
		grpccreate.NewHandler(createUseCase), grpcget.NewHandler(getUseCase),
		grpcfinish.NewHandler(positionUpdates), grpcadd.NewHandler(positionUpdates),
		grpclist.NewHandler(listPositionsUseCase), grpcwatch.NewHandler(positionUpdates, cfg.ShutdownTimeout), logger, otel.Meter("trip-service/grpc"), otel.Tracer("trip-service/grpc"),
	)
	if err != nil {
		return nil, err
	}

	processor, err := tripcommands.NewProcessor(ctx, commandCreator, dlqWriter, cfg.Broker.CommandsDLQTopic, cfg.Broker.RequestTimeout, logger, otel.Meter("trip-service/commands"), otel.Tracer("trip-service/commands"))
	if err != nil {
		return nil, err
	}
	commandConsumer, err := tripcommands.NewConsumer(ctx, cfg.Broker, processor, logger)
	if err != nil {
		return nil, err
	}
	go commandConsumer.Run()

	pollingCtx := context.WithoutCancel(ctx)
	scanCtx, stopScanner := context.WithCancel(pollingCtx)
	workerCtx, stopWorkers := context.WithCancel(pollingCtx)
	positionsDone := make(chan struct{})
	go func() {
		defer close(positionsDone)
		positionPool.Run(scanCtx, workerCtx)
	}()

	initialized = true
	return &Container{
		Server:            server,
		GRPCServer:        grpcServer,
		CommandCreator:    commandCreator,
		commandConsumer:   commandConsumer,
		pool:              pool,
		Logger:            logger,
		shutdownTelemetry: shutdownTelemetry,
		closePush:         closePush,
		closeBroker:       closeBroker,
		closeLag:          closeLag,
		stopScanner:       stopScanner,
		stopWorkers:       stopWorkers,
		positionsDone:     positionsDone,
	}, nil
}

func (c *Container) Close(ctx context.Context) error {
	consumerErr := c.commandConsumer.Shutdown(ctx)
	c.stopScanner()
	defer c.stopWorkers()
	select {
	case <-c.positionsDone:
	case <-ctx.Done():
		c.stopWorkers()
		<-c.positionsDone
	}
	pushErr := errors.Join(consumerErr, c.closePush(), c.closeBroker())

	// The final metric collection still needs the pool for the active trips gauge.
	defer c.closeLag()
	defer c.pool.Close()
	if err := c.shutdownTelemetry(ctx); err != nil {
		return errors.Join(pushErr, fmt.Errorf("shutdown telemetry: %w", err))
	}
	return errors.Join(pushErr, ctx.Err())
}
