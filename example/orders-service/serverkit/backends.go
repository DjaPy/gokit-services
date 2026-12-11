package serverkit

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/DjaPy/gokit-services/example/orders-service"
	"github.com/DjaPy/gokit-services/example/orders-service/store"
	"github.com/DjaPy/gokit-services/pkg/core/service"
	"github.com/DjaPy/gokit-services/pkg/dbservice"
	"github.com/DjaPy/gokit-services/pkg/kafka/consumer"
	"github.com/DjaPy/gokit-services/pkg/kafka/producer"
	"github.com/DjaPy/gokit-services/pkg/redisservice"
)

const (
	defaultPostgresDSN = "postgresql://gokit:gokit@localhost:5432/gokit_test" //nolint:gosec // non-secret local dev default

	defaultRedisDSN     = "redis://localhost:6379/0"
	defaultKafkaBrokers = "localhost:9092"
	cacheTTL            = 30 * time.Second

	appName = "orders-service"
)

type lifecycleService interface {
	service.ReadyService
	service.Shutdown
}

type backendService interface {
	lifecycleService
	service.Prober
}

type Backends struct {
	Store    orders.Store
	Consumer *consumer.Consumer

	resources []*backendResource
}

type backendResource struct {
	backendService
	initialize func(context.Context) error
	ready      chan struct{}
}

func (r *backendResource) Start(ctx context.Context) error {
	return r.StartWithReady(ctx, func() {})
}

func (r *backendResource) StartWithReady(ctx context.Context, ready func()) error {
	serviceCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	var initErr error
	err := r.backendService.StartWithReady(serviceCtx, func() {
		if r.initialize != nil {
			initErr = r.initialize(serviceCtx)
			if initErr != nil {
				cancel()
				return
			}
		}
		close(r.ready)
		ready()
	})
	if initErr != nil {
		return fmt.Errorf("initialize backend: %w", initErr)
	}
	if err != nil {
		return fmt.Errorf("start backend: %w", err)
	}
	return nil
}

// NewBackends composes the order store from its base backend (ORDERS_STORE)
// and optional decorators: a Redis read-through cache (ORDERS_REDIS=on) and
// Kafka event publishing plus a consumer that echoes events back (ORDERS_KAFKA=on).
// With no flags set it returns the dependency-free in-memory store, so
// `go run` works out of the box.
func NewBackends(registry prometheus.Registerer) *Backends {
	b := &Backends{}

	if os.Getenv("ORDERS_STORE") == "postgres" {
		dsn := envOr("ORDERS_POSTGRES_DSN", defaultPostgresDSN)
		db := dbservice.New(dsn,
			dbservice.WithAppName(appName),
			dbservice.WithPrometheusRegisterer(registry),
		)
		pg := store.NewPostgresStore(db)
		b.Store = pg
		b.addResource(db, pg.EnsureSchema)
		slog.Info("orders-service store backend", "backend", "postgres")
	} else {
		b.Store = orders.NewInMemoryStore()
		slog.Info("orders-service store backend", "backend", "in-memory")
	}

	if os.Getenv("ORDERS_REDIS") == "on" {
		dsn := envOr("ORDERS_REDIS_DSN", defaultRedisDSN)
		redis := redisservice.New(dsn,
			redisservice.WithAppName(appName),
			redisservice.WithPrometheusRegisterer(registry),
		)
		b.Store = store.NewCachingStore(b.Store, redis, cacheTTL)
		b.addResource(redis, nil)
		slog.Info("orders-service cache backend", "backend", "redis")
	}

	if os.Getenv("ORDERS_KAFKA") == "on" {
		brokers := strings.Split(envOr("ORDERS_KAFKA_BROKERS", defaultKafkaBrokers), ",")
		prod := producer.New(brokers,
			producer.WithAppName(appName),
			producer.WithPrometheusRegisterer(registry),
		)
		b.Store = orders.NewPublishingStore(b.Store, store.NewKafkaPublisher(prod, orders.OrdersEventsTopic))

		cons := consumer.New(brokers, appName,
			consumer.WithAppName(appName),
			consumer.WithPrometheusRegisterer(registry),
		)
		cons.Handle(orders.OrdersEventsTopic, logOrderEvent)
		b.addResource(prod, nil)
		b.Consumer = cons
		slog.Info("orders-service event backend", "backend", "kafka")
	}

	return b
}

func (b *Backends) addResource(svc backendService, initialize func(context.Context) error) {
	b.resources = append(b.resources, &backendResource{
		backendService: svc,
		initialize:     initialize,
		ready:          make(chan struct{}),
	})
}

func (b *Backends) Resources() []service.Service {
	resources := make([]service.Service, 0, len(b.resources))
	for _, resource := range b.resources {
		resources = append(resources, resource)
	}
	return resources
}

func (b *Backends) Probers() []service.Prober {
	probers := make([]service.Prober, 0, len(b.resources)+1)
	for _, resource := range b.resources {
		probers = append(probers, resource)
	}
	if b.Consumer != nil {
		probers = append(probers, b.Consumer)
	}
	return probers
}

func (b *Backends) WaitReady(ctx context.Context) error {
	for _, resource := range b.resources {
		select {
		case <-resource.ready:
		case <-ctx.Done():
			return fmt.Errorf("wait for backend readiness: %w", ctx.Err())
		}
	}
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("wait for backend readiness: %w", err)
	}
	return nil
}

type afterReadyService struct {
	lifecycleService
	backends *Backends
}

func (b *Backends) AfterReady(svc lifecycleService) service.ReadyService {
	return &afterReadyService{lifecycleService: svc, backends: b}
}

func (s *afterReadyService) Start(ctx context.Context) error {
	return s.StartWithReady(ctx, func() {})
}

func (s *afterReadyService) StartWithReady(ctx context.Context, ready func()) error {
	if err := s.backends.WaitReady(ctx); err != nil {
		return err
	}
	if err := s.lifecycleService.StartWithReady(ctx, ready); err != nil {
		return fmt.Errorf("start dependent service: %w", err)
	}
	return nil
}

func logOrderEvent(_ context.Context, msg consumer.Message) error {
	var ev orders.OrderEvent
	if err := json.Unmarshal(msg.Value, &ev); err != nil {
		return fmt.Errorf("decode order event: %w", err)
	}
	slog.Info("orders-service event consumed",
		"type", ev.Type, "order_id", ev.OrderID, "status", ev.Status)
	return nil
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
