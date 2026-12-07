package config

import (
	"io/ioutil"

	"github.com/google/uuid"
	"gopkg.in/yaml.v3"
)

const defaultAddress = "0.0.0.0:5432"

type Shazam struct {
	ListenAddress string       `yaml:"address"`
	Clusters      []*Cluster   `yaml:"clusters"`
	Health        *Health      `yaml:"health"`
	Replication   *Replication `yaml:"replication"`
	Pool          *Pool        `yaml:"pool"`
	Sync          *Sync        `yaml:"sync"`
	NodeID        string       `yaml:"nodeId"`
	Etcd          *Etcd        `yaml:"etcd"`
	Raft          *Raft        `yaml:"raft"`
	RateLimit     *RateLimit   `yaml:"rateLimit"`
	Retry         *Retry       `yaml:"retry"`
	Performance   *Performance `yaml:"performance"`
}

// Raft configuration for multi-proxy coordination
type Raft struct {
	Enabled     bool       `yaml:"enabled"`
	DataDir     string     `yaml:"dataDir"`
	BindAddress string     `yaml:"bindAddress"`
	APIAddress  string     `yaml:"apiAddress"`
	Bootstrap   bool       `yaml:"bootstrap"`
	Peers       []RaftPeer `yaml:"peers"`
}

// RaftPeer represents a peer in the Raft cluster
type RaftPeer struct {
	ID      string `yaml:"id"`
	Address string `yaml:"address"`
}

// RateLimit configuration for connection and query rate limiting
type RateLimit struct {
	Enabled             bool    `yaml:"enabled"`              // Enable rate limiting
	ConnectionsPerSecond float64 `yaml:"connectionsPerSecond"` // Global connections per second
	ConnectionBurst     int     `yaml:"connectionBurst"`      // Max burst connections
	QueriesPerSecond    float64 `yaml:"queriesPerSecond"`     // Queries per second per client
	QueryBurst          int     `yaml:"queryBurst"`           // Max burst queries per client
	MaxClients          int     `yaml:"maxClients"`           // Max tracked clients
}

// NewRateLimit returns default rate limiting configuration
func NewRateLimit() *RateLimit {
	return &RateLimit{
		Enabled:             false, // Disabled by default
		ConnectionsPerSecond: 1000,  // 1000 connections/sec
		ConnectionBurst:     2000,  // Allow burst of 2000
		QueriesPerSecond:    100,   // 100 queries/sec per client
		QueryBurst:          200,   // Allow burst of 200 queries
		MaxClients:          10000, // Track up to 10k clients
	}
}

// Retry configuration for connection retry behavior
type Retry struct {
	Enabled      bool    `yaml:"enabled"`      // Enable retry logic
	MaxAttempts  int     `yaml:"maxAttempts"`  // Maximum retry attempts
	InitialDelay int     `yaml:"initialDelay"` // Initial delay in milliseconds
	MaxDelay     int     `yaml:"maxDelay"`     // Maximum delay in milliseconds
	Multiplier   float64 `yaml:"multiplier"`   // Backoff multiplier
	Jitter       bool    `yaml:"jitter"`       // Enable jitter
}

// NewRetry returns default retry configuration
func NewRetry() *Retry {
	return &Retry{
		Enabled:      true,  // Enabled by default for resilience
		MaxAttempts:  3,     // 3 retries (4 total attempts)
		InitialDelay: 100,   // 100ms initial delay
		MaxDelay:     5000,  // 5s max delay
		Multiplier:   2.0,   // Double the delay each retry
		Jitter:       true,  // Add jitter to prevent thundering herd
	}
}

// Performance configuration for performance optimizations
type Performance struct {
	ParserCacheEnabled   bool `yaml:"parserCacheEnabled"`   // Enable parser result caching
	ParserCacheSize      int  `yaml:"parserCacheSize"`      // LRU cache size (number of entries)
	BufferPoolingEnabled bool `yaml:"bufferPoolingEnabled"` // Enable buffer pooling
}

// NewPerformance returns default performance configuration
func NewPerformance() *Performance {
	return &Performance{
		ParserCacheEnabled:   true,  // Enabled by default for 80-90% parse speedup
		ParserCacheSize:      10000, // 10K entries (~2MB memory)
		BufferPoolingEnabled: true,  // Enabled by default for reduced allocations
	}
}

func NewShazam() *Shazam {
	return &Shazam{
		ListenAddress: defaultAddress,
		Clusters:      []*Cluster{},
		Health:        NewHealth(),
		Replication:   NewReplication(),
		Pool:          NewPoolConfig(),
		Sync:          NewSync(),
		NodeID:        uuid.New().URN(),
		RateLimit:     NewRateLimit(),
		Retry:         NewRetry(),
		Performance:   NewPerformance(),
	}
}

func (c *Shazam) LoadFromFile(file string) error {
	raw, err := ioutil.ReadFile(file)
	if err != nil {
		return err
	}

	return yaml.Unmarshal(raw, c)
}
