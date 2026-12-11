package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"sync/atomic"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	grpclib "google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"

	"github.com/DjaPy/gokit-services/example/orders-service"
	ordersv1 "github.com/DjaPy/gokit-services/example/orders-service/proto"
	"github.com/DjaPy/gokit-services/example/orders-service/serverkit"
	"github.com/DjaPy/gokit-services/pkg/core/entrypoint"
	"github.com/DjaPy/gokit-services/pkg/core/service"
	grpccli "github.com/DjaPy/gokit-services/pkg/grpc/client"
	grpcsrv "github.com/DjaPy/gokit-services/pkg/grpc/server"
	"github.com/DjaPy/gokit-services/pkg/healthserver"
)

const (
	workerPoolSize    = 4
	orderProcessDelay = 300 * time.Millisecond
	cleanupInterval   = 5 * time.Second
	staleAfter        = 10 * time.Second
	startupTimeout    = 15 * time.Second
	shutdownTimeout   = 10 * time.Second
	readinessDrain    = time.Second

	bindHost = "0.0.0.0"   // servers bind all interfaces
	dialHost = "127.0.0.1" // in-process clients dial loopback

	httpPort      = 8080
	grpcPort      = 9090
	healthPort    = 8082
	dashboardPort = 8090
)

const (
	starting uint32 = iota
	serving
	draining
)

type lifecycleReadiness struct {
	state atomic.Uint32
}

func (r *lifecycleReadiness) Probe(context.Context) error {
	if r.state.Load() == serving {
		return nil
	}
	return errors.New("orders-service is starting or draining")
}

func main() {
	registry := prometheus.NewRegistry()
	backend := serverkit.NewBackends(registry)

	processor := orders.NewOrderProcessor(backend.Store, workerPoolSize, orderProcessDelay)
	cleanup := orders.NewCleanupJob(backend.Store, staleAfter, orders.WithReadyGate(backend.WaitReady))

	httpSrv := serverkit.NewHTTPServer(bindHost, httpPort, "orders-service", orders.NewHTTPAPI(backend.Store, processor).Mux(), registry)

	grpcSrv := grpcsrv.NewServer(grpcsrv.WithPort(grpcPort))
	ordersv1.RegisterOrdersServiceServer(grpcSrv.GRPCServer(), orders.NewGRPCAPI(backend.Store, processor))

	healthAddr := serverkit.Addr(dialHost, healthPort)
	grpcClient := grpccli.NewClient(serverkit.Addr(dialHost, grpcPort),
		grpccli.WithDialOptions(grpclib.WithTransportCredentials(insecure.NewCredentials())),
	)
	dashboard := orders.NewDashboard(
		serverkit.MustHTTPClient("http://"+serverkit.Addr(dialHost, httpPort)),
		serverkit.MustHTTPClient("http://"+healthAddr),
		grpcClient,
	)
	dashboardSrv := serverkit.NewHTTPServer(bindHost, dashboardPort, "orders-service-dashboard", dashboard.Mux(), registry)

	readiness := &lifecycleReadiness{}
	probers := backend.Probers()
	healthOpts := make([]healthserver.Option, 0, 6+len(probers))
	healthOpts = append(healthOpts,
		healthserver.WithHost(bindHost),
		healthserver.WithPort(healthPort),
		healthserver.WithAppName("orders-service"),
		healthserver.WithProber(readiness),
		healthserver.WithProber(cleanup),
		healthserver.WithPrometheusRegisterer(registry),
	)
	for _, prober := range probers {
		healthOpts = append(healthOpts, healthserver.WithProber(prober))
	}
	healthSrv := healthserver.New(healthOpts...)

	workers := []service.Service{processor.Pool(), cleanup.Service(cleanupInterval)}
	if backend.Consumer != nil {
		workers = append(workers, backend.Consumer)
	}
	ep := entrypoint.New(
		entrypoint.WithStartupReadiness(startupTimeout),
		entrypoint.WithFailOnUnexpectedExit(),
		entrypoint.WithShutdownTimeout(shutdownTimeout),
		entrypoint.WithShutdownGroups(
			[]service.Service{backend.AfterReady(dashboardSrv)},
			[]service.Service{backend.AfterReady(httpSrv), backend.AfterReady(grpcSrv), grpcClient},
			workers,
			backend.Resources(),
			[]service.Service{healthSrv},
		),
		entrypoint.WithPostStart(func(context.Context) error {
			if readiness.state.CompareAndSwap(starting, serving) {
				slog.Info("orders-service started",
					"dashboard", "http://"+serverkit.Addr(dialHost, dashboardPort),
					"http_addr", httpSrv.Addr(),
					"grpc_addr", grpcSrv.Addr(),
					"health_addr", "http://"+healthAddr,
				)
			}
			return nil
		}),
		entrypoint.WithPreStop(func(ctx context.Context) error {
			if readiness.state.Swap(draining) != serving {
				return nil
			}
			select {
			case <-time.After(readinessDrain):
				return nil
			case <-ctx.Done():
				return fmt.Errorf("wait for traffic to drain: %w", ctx.Err())
			}
		}),
	)
	result := ep.RunWithResult(context.Background())
	if err := errors.Join(result.Cause, result.ShutdownErr); err != nil {
		slog.Error("orders-service failed", "error", err)
		os.Exit(1)
	}
	slog.Info("orders-service stopped", "signal", result.Signal)
}
