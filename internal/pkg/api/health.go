package api

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/electric-saw/pg-shazam/internal/pkg/log"
)

// HealthStatus represents the overall health of the system
type HealthStatus struct {
	Status    string                `json:"status"`
	Timestamp time.Time             `json:"timestamp"`
	Version   string                `json:"version,omitempty"`
	Clusters  []ClusterHealthStatus `json:"clusters"`
	Raft      *RaftHealthStatus     `json:"raft,omitempty"`
}

// ClusterHealthStatus represents the health of a single cluster
type ClusterHealthStatus struct {
	ID       int    `json:"id"`
	Status   string `json:"status"`
	RWStatus string `json:"rw_status"`
	ROCount  int    `json:"ro_count"`
	Message  string `json:"message,omitempty"`
}

// RaftHealthStatus represents Raft cluster health
type RaftHealthStatus struct {
	Enabled  bool   `json:"enabled"`
	IsLeader bool   `json:"is_leader"`
	NodeID   string `json:"node_id"`
	Peers    int    `json:"peers"`
}

// HealthCheck performs a comprehensive health check
func (s *Api) HealthCheck() *HealthStatus {
	health := &HealthStatus{
		Status:    "healthy",
		Timestamp: time.Now(),
		Clusters:  make([]ClusterHealthStatus, 0),
	}

	// Check all clusters
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	for i, cluster := range s.shazam.Clusters {
		clusterHealth := ClusterHealthStatus{
			ID:      i,
			Status:  "healthy",
			ROCount: len(cluster.GetROClients()),
		}

		// Check RW connection
		rwConn, err := cluster.GetRWConnection(ctx)
		if err != nil {
			clusterHealth.Status = "unhealthy"
			clusterHealth.RWStatus = "down"
			clusterHealth.Message = err.Error()
			health.Status = "degraded"
		} else {
			clusterHealth.RWStatus = "up"
			rwConn.Release()
		}

		health.Clusters = append(health.Clusters, clusterHealth)
	}

	// Check Raft status if enabled
	if s.coordinator != nil {
		health.Raft = &RaftHealthStatus{
			Enabled:  true,
			IsLeader: s.coordinator.IsLeader(),
			NodeID:   s.conf.NodeID,
			Peers:    len(s.coordinator.GetPeers()),
		}
	}

	return health
}

// LivenessHandler checks if the process is alive (for Kubernetes liveness probe)
func (s *Api) LivenessHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	json.NewEncoder(w).Encode(map[string]interface{}{
		"status":    "alive",
		"timestamp": time.Now(),
	})
}

// ReadinessHandler checks if the service can accept traffic (for Kubernetes readiness probe)
func (s *Api) ReadinessHandler(w http.ResponseWriter, r *http.Request) {
	health := s.HealthCheck()

	w.Header().Set("Content-Type", "application/json")

	if health.Status == "healthy" || health.Status == "degraded" {
		w.WriteHeader(http.StatusOK)
	} else {
		w.WriteHeader(http.StatusServiceUnavailable)
	}

	json.NewEncoder(w).Encode(health)
}

// HealthHandler provides detailed health information
func (s *Api) HealthHandler(w http.ResponseWriter, r *http.Request) {
	health := s.HealthCheck()

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	json.NewEncoder(w).Encode(health)
}

// StartHealthEndpoints starts health check HTTP endpoints
func (s *Api) StartHealthEndpoints(port string) {
	if port == "" {
		port = ":8081"
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/health/live", s.LivenessHandler)
	mux.HandleFunc("/health/ready", s.ReadinessHandler)
	mux.HandleFunc("/health", s.HealthHandler)

	log.Infof("Starting health check endpoints on %s", port)
	go func() {
		if err := http.ListenAndServe(port, mux); err != nil {
			log.Errorf("Health check server failed: %v", err)
		}
	}()
}
