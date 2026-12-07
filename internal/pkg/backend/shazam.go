package backend

import (
	"context"

	"github.com/electric-saw/pg-shazam/internal/pkg/config"
	"github.com/electric-saw/pg-shazam/internal/pkg/log"
	"github.com/electric-saw/pg-shazam/internal/pkg/state"
	"github.com/electric-saw/pg-shazam/pkg/parser"
	"github.com/jackc/pgx/v5"
)

type Shazam struct {
	Cfg         *config.Shazam
	StateServer state.StateServer
	Clusters    []*Cluster
	ring        partitioner
}

// partitioner is implemented by both *Ring and *EnhancedRing
type partitioner interface {
	GetPartition(qry *parser.Query, shardColumns []string) *Partition
}

func NewShazam(shazamCfg *config.Shazam) (*Shazam, error) {
	stateServer, err := state.NewStateServer(shazamCfg)
	if err != nil {
		return nil, err
	}
	log.Infof("Initializing shazam backend...")

	c := &Shazam{
		Cfg:         shazamCfg,
		StateServer: stateServer,
	}

	for i, clusterCfg := range shazamCfg.Clusters {
		cluster, err := NewCluster(clusterCfg, shazamCfg.Pool)
		if err != nil {
			return nil, err
		}

		cluster.ID = i
		c.Clusters = append(c.Clusters, cluster)
	}

	// Warm up connection pools if enabled
	if shazamCfg.Pool != nil && shazamCfg.Pool.WarmUpEnabled {
		log.Infof("[WarmUp] Connection pool warming enabled: RW=%d, RO=%d per cluster",
			shazamCfg.Pool.WarmUpRWConns, shazamCfg.Pool.WarmUpROConns)

		ctx := context.Background()
		for _, cluster := range c.Clusters {
			if err := cluster.WarmUp(ctx, shazamCfg.Pool.WarmUpRWConns, shazamCfg.Pool.WarmUpROConns); err != nil {
				log.Warnf("[WarmUp] Failed to warm up cluster %d: %v (continuing anyway)", cluster.ID, err)
			}
		}
	}

	r, err := NewEnhancedRing(c.Clusters...)
	if err != nil {
		return nil, err
	}

	c.ring = r
	if err := InitShazamCatalog(c); err != nil {
		return nil, err
	}

	return c, nil
}

func (s *Shazam) GetStateManager() state.StateStore {
	return s.StateServer.GetClient(&shazamAdapter{s})
}

// shazamAdapter adapts Shazam to satisfy state.ShazamDB interface
type shazamAdapter struct {
	*Shazam
}

func (sa *shazamAdapter) GetROConnection(ctx context.Context) (state.ShazamConn, error) {
	conn, err := sa.Shazam.GetROConnection(ctx)
	if err != nil {
		return nil, err
	}
	return &connAdapter{conn}, nil
}

// connAdapter adapts backend.Conn to satisfy state.ShazamConn interface
type connAdapter struct {
	*Conn
}

func (ca *connAdapter) Query(ctx context.Context, sql string, args ...interface{}) (interface{}, error) {
	return ca.Conn.Query(ctx, sql, args...)
}

func (s *Shazam) ClusterByHash(qry *parser.Query, shardColumns []string) *Cluster {
	return s.ring.GetPartition(qry, shardColumns).Value
}

// GetRing returns the sharding ring for monitoring and statistics
func (s *Shazam) GetRing() interface{} {
	return s.ring
}

func (s *Shazam) RunAllPrimaryHosts(qry string) []error {
	var txs []pgx.Tx
	var errs []error

	for _, cluster := range s.Clusters {
		conn, err := cluster.rw.Acquire(context.Background())
		if err != nil {
			return []error{err}
		}
		defer conn.Release()

		tx, err := conn.Begin(context.Background())
		if err != nil {
			return []error{err}
		}
		_, err = tx.Exec(context.Background(), qry)
		if err != nil {
			errs = append(errs, err)
		}

		txs = append(txs, tx)
	}

	for _, tx := range txs {
		if len(errs) > 0 {
			// Any cluster failed: roll everything back and never commit.
			if err := tx.Rollback(context.Background()); err != nil {
				errs = append(errs, err)
			}
			continue
		}
		if err := tx.Commit(context.Background()); err != nil {
			errs = append(errs, err)
		}
	}

	return errs
}

func (s *Shazam) GetROConnection(ctx context.Context) (*Conn, error) {
	var client *Client
	var count = float32(9999999)

	for _, cluster := range s.Clusters {
		c, clientCount := cluster.byLowConnectionsWithMetrics()
		if clientCount < count {
			client = c
			count = clientCount
		}
	}

	return client.Acquire(ctx)
}

func (s *Shazam) GetRandomCluster() *Cluster {
	// TODO: adjust with metrics
	return s.Clusters[0]
}
