package api

import (
	"context"
	"fmt"
	"net"
	"path/filepath"

	"github.com/electric-saw/pg-shazam/internal/pkg/backend"
	"github.com/electric-saw/pg-shazam/internal/pkg/config"
	"github.com/electric-saw/pg-shazam/internal/pkg/log"
	"github.com/electric-saw/pg-shazam/internal/pkg/proxy"
	"github.com/electric-saw/pg-shazam/internal/pkg/raft"
	"github.com/electric-saw/pg-shazam/internal/pkg/tracing"
	"github.com/gin-gonic/gin"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

type Api struct {
	shazam      *backend.Shazam
	conf        *config.Shazam
	proxyPool   *proxy.ProxyPool
	coordinator *raft.ProxyCoordinator
	raftAPI     *raft.CoordinatorAPI
}

func NewAPI(configFile string) (*Api, error) {
	conf := config.NewShazam()
	err := conf.LoadFromFile(configFile)
	if err != nil {
		return nil, err
	}

	shazam, err := backend.NewShazam(conf)
	if err != nil {
		return nil, fmt.Errorf("Failed on create cluster: %w", err)
	}

	var coordinator *raft.ProxyCoordinator
	var raftAPI *raft.CoordinatorAPI

	// Initialize Raft coordinator only if enabled
	if conf.Raft != nil && conf.Raft.Enabled {
		raftDataDir := conf.Raft.DataDir
		if raftDataDir == "" {
			raftDataDir = filepath.Join(".", "raft-data", conf.NodeID)
		}

		raftAddress := conf.Raft.BindAddress
		if raftAddress == "" {
			raftAddress = fmt.Sprintf("%s:9090", extractHost(conf.ListenAddress))
		}

		coordinator, err = raft.NewProxyCoordinator(conf, conf.NodeID, raftAddress, raftDataDir)
		if err != nil {
			return nil, fmt.Errorf("Failed to create proxy coordinator: %w", err)
		}

		// Compute the raft API address (used for peer-to-peer forwarding)
		raftAPIAddress := conf.Raft.APIAddress
		if raftAPIAddress == "" {
			raftAPIAddress = fmt.Sprintf("%s:8080", extractHost(conf.ListenAddress))
		}

		// Create Raft API
		raftAPI = raft.NewCoordinatorAPI(coordinator)

		// Register this proxy instance (with its own API address for forwarding)
		if err := coordinator.RegisterProxy(conf.NodeID, conf.ListenAddress, raftAPIAddress); err != nil {
			log.Warnf("Failed to register proxy on startup: %v", err)
		}

		// Replicate shard definitions across proxies: local HashSet writes
		// go through raft, and entries replicated from other proxies come
		// back through the hook into each proxy's local store.
		shazam.StateServer.EnableKVReplication(coordinator)
		store := shazam.GetStateManager()
		coordinator.SetKVHook(func(key string, value []byte) {
			if err := store.ApplyReplicatedKV(key, value); err != nil {
				log.Warnf("Failed to apply replicated KV %s: %v", key, err)
			}
		})

		// Wire cross-proxy query cancellation into the Raft coordinator API
		cancellationMgr := proxy.NewCancellationManager(store)
		raftAPI.SetCancelHandler(func(processID, secretKey uint32) bool {
			return cancellationMgr.CancelQuery(processID, secretKey) == nil
		})

		log.Infof("Raft multi-proxy support enabled for node %s", conf.NodeID)
	} else {
		log.Infof("Raft multi-proxy support disabled")
	}

	return &Api{
		conf:        conf,
		shazam:      shazam,
		proxyPool:   proxy.NewProxyPool(shazam, coordinator),
		coordinator: coordinator,
		raftAPI:     raftAPI,
	}, nil
}

func (s *Api) Close() {
	if s.coordinator != nil {
		s.coordinator.Shutdown()
	}
	s.shazam.StateServer.Close()
}

// extractHost extracts the host part from an address like "host:port"
func extractHost(address string) string {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return "localhost"
	}
	if host == "" {
		return "localhost"
	}
	return host
}

// monitorRaftEvents monitors events from the Raft coordinator
func (s *Api) monitorRaftEvents() {
	if s.coordinator == nil {
		return
	}
	for event := range s.coordinator.Events() {
		switch event.Type {
		case raft.EventProxyJoined:
			log.Infof("Proxy joined: %s", event.Source)
		case raft.EventProxyLeft:
			log.Infof("Proxy left: %s", event.Source)
		case raft.EventProxyFailed:
			log.Warnf("Proxy failed: %s", event.Source)
		case raft.EventLeaderChanged:
			log.Infof("Leadership changed, new leader: %s", event.Source)
		case raft.EventDDLLocked:
			log.Infof("DDL operation locked: %v", event.Data)
		case raft.EventDDLUnlocked:
			log.Infof("DDL operation unlocked: %v", event.Data)
		default:
			log.Debugf("Raft event: %s from %s", event.Type, event.Source)
		}
	}
}

// updateLoadMetrics periodically updates load metrics for this proxy
func (s *Api) updateLoadMetrics() {
	if s.coordinator == nil {
		return
	}
	// Get actual connection count from proxy pool
	go func() {
		currentLoad := s.proxyPool.GetActiveConnections()
		if err := s.coordinator.UpdateLoad(s.conf.NodeID, currentLoad); err != nil {
			log.Debugf("Failed to update load metrics: %v", err)
		}
	}()
}

func (s *Api) Run() error {
	PrintHead()

	// Initialize OpenTelemetry tracer
	// By default, tracing is disabled. To enable, set JAEGER_ENDPOINT environment variable
	// or update the configuration in config file (future enhancement)
	tracerConfig := tracing.DefaultTracerConfig()
	// For now, tracing is disabled by default for backward compatibility
	// To enable: tracerConfig.Enabled = true
	tp, err := tracing.InitTracer(tracerConfig)
	if err != nil {
		log.Warnf("Failed to initialize tracer: %v (continuing without tracing)", err)
	} else if tracerConfig.Enabled {
		log.Infof("OpenTelemetry tracing enabled (endpoint: %s)", tracerConfig.JaegerEndpoint)
		defer func() {
			if err := tracing.Shutdown(context.Background(), tp); err != nil {
				log.Errorf("Failed to shutdown tracer: %v", err)
			}
		}()
	}

	// Start Raft API server in a goroutine if Raft is enabled
	if s.raftAPI != nil {
		go func() {
			raftAPIAddress := s.conf.Raft.APIAddress
			if raftAPIAddress == "" {
				raftAPIAddress = fmt.Sprintf("%s:8080", extractHost(s.conf.ListenAddress))
			}
			log.Infof("Starting Raft API server on %s", raftAPIAddress)
			if err := s.raftAPI.Start(raftAPIAddress); err != nil {
				log.Errorf("Raft API server failed: %v", err)
			}
		}()
	}

	// Start monitoring dashboard and metrics on separate port
	go func() {
		metricsPort := ":9090"
		if s.conf.Raft != nil && s.conf.Raft.BindAddress != "" {
			// Use different port from Raft
			metricsPort = ":9091"
		}

		// Create Gin router
		gin.SetMode(gin.ReleaseMode)
		router := gin.New()
		router.Use(gin.Recovery())
		router.Use(gin.Logger())

		// Prometheus metrics endpoint
		router.GET("/metrics", gin.WrapH(promhttp.Handler()))

		// Health endpoints
		router.GET("/health", gin.WrapF(s.HealthHandler))
		router.GET("/health/live", gin.WrapF(s.LivenessHandler))
		router.GET("/health/ready", gin.WrapF(s.ReadinessHandler))

		// Cache management endpoints
		router.POST("/cache/clear", gin.WrapF(s.ClearCacheHandler))
		router.GET("/cache/stats", gin.WrapF(s.CacheStatsHandler))

		// Setup dashboard routes
		dashboardAPI := NewDashboardAPI(s)
		dashboardAPI.SetupRoutes(router)

		log.Infof("Starting monitoring server on %s", metricsPort)
		log.Infof("Dashboard available at http://localhost%s/dashboard", metricsPort)
		log.Infof("Metrics endpoint: http://localhost%s/metrics", metricsPort)
		log.Infof("Health endpoints: /health, /health/live, /health/ready")
		log.Infof("Cache endpoints: POST /cache/clear, GET /cache/stats")

		if err := router.Run(metricsPort); err != nil {
			log.Errorf("Monitoring server failed: %v", err)
		}
	}()

	ln, err := net.Listen("tcp", s.conf.ListenAddress)
	if err != nil {
		log.Fatalf("%v", err)
	}

	log.Infof("Listening on %s", ln.Addr())
	if err != nil {
		log.Fatalf("%v", err)
	}

	// Monitor Raft events if coordinator is available
	if s.coordinator != nil {
		go s.monitorRaftEvents()
	}

	for {
		conn, err := ln.Accept()
		if err != nil {
			log.Fatalf("%v", err)
		}
		log.Infof("Accepted connection from %s", conn.RemoteAddr())

		err = s.proxyPool.AddJob(conn)
		if err != nil {
			log.Errorf("%v", err)
		}

		// Update load information in Raft cluster if coordinator is available
		if s.coordinator != nil {
			s.updateLoadMetrics()
		}
	}
}
