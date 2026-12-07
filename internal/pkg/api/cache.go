package api

import (
	"encoding/json"
	"net/http"

	"github.com/electric-saw/pg-shazam/internal/pkg/log"
)

// ClearCacheHandler clears parser caches for all proxy instances
func (s *Api) ClearCacheHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		json.NewEncoder(w).Encode(map[string]string{
			"error": "Method not allowed. Use POST.",
		})
		return
	}

	cleared := s.proxyPool.ClearParserCaches()

	log.Infof("[Cache] Cleared parser caches for %d proxy instances", cleared)

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	json.NewEncoder(w).Encode(map[string]interface{}{
		"status":         "success",
		"message":        "Parser caches cleared",
		"proxies_cleared": cleared,
	})
}

// CacheStatsHandler returns parser cache statistics
func (s *Api) CacheStatsHandler(w http.ResponseWriter, r *http.Request) {
	stats := s.proxyPool.GetParserCacheStats()

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	json.NewEncoder(w).Encode(map[string]interface{}{
		"status": "success",
		"cache":  stats,
	})
}
