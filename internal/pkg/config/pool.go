package config

import (
	"time"

	"github.com/electric-saw/pg-shazam/internal/pkg/log"

	"github.com/jackc/pgx/v5/pgxpool"
)

type Pool struct {
	// MaxConnLifetime is the duration since creation after which a connection will be automatically closed.
	MaxConnLifetime string

	// MaxConnIdleTime is the duration after which an idle connection will be automatically closed by the health check.
	MaxConnIdleTime string

	// MaxConns is the maximum size of the pool.
	MaxConns int32

	// HealthCheckPeriod is the duration between checks of the health of idle connections.
	HealthCheckPeriod string

	// If set to true, pool doesn't do any I/O operation on initialization.
	// And connects to the server only when the pool starts to be used.
	// The default is false.
	LazyConnect bool

	// WarmUpEnabled enables connection pool warming on startup
	WarmUpEnabled bool `yaml:"warmUpEnabled"`

	// WarmUpRWConns is the number of RW connections to pre-establish during warmup
	WarmUpRWConns int `yaml:"warmUpRWConns"`

	// WarmUpROConns is the number of RO connections to pre-establish during warmup
	WarmUpROConns int `yaml:"warmUpROConns"`

	// QueryTimeout is the per-query statement timeout applied by the proxy
	// (Go duration string, e.g. "30s"). "0" disables it.
	QueryTimeout string `yaml:"queryTimeout"`
}

func NewPoolConfig() *Pool {
	return &Pool{
		MaxConnLifetime:   "1h",
		MaxConnIdleTime:   "20m",
		MaxConns:          500,
		HealthCheckPeriod: "20s",
		LazyConnect:       true,
		WarmUpEnabled:     false, // Disabled by default to maintain backward compatibility
		WarmUpRWConns:     2,     // Warm up 2 RW connections by default
		WarmUpROConns:     5,     // Warm up 5 RO connections by default
	}
}

func parseDurationDef(val string, def time.Duration) time.Duration {
	d, err := time.ParseDuration(val)
	if err != nil {
		log.Warnf("Value %s is not duration supported format! check your config file \n %s", val, err.Error())
		return def
	} else {
		return d
	}
}

func (p *Pool) EnsureParams(conf *pgxpool.Config) {
	conf.MaxConnLifetime = parseDurationDef(p.MaxConnLifetime, 1*time.Hour)
	conf.MaxConnIdleTime = parseDurationDef(p.MaxConnIdleTime, 20*time.Minute)
	conf.MaxConns = p.MaxConns
	conf.HealthCheckPeriod = parseDurationDef(p.HealthCheckPeriod, 20*time.Second)
}

// QueryTimeoutDuration parses QueryTimeout; empty or invalid means disabled (0).
func (p *Pool) QueryTimeoutDuration() time.Duration {
	if p.QueryTimeout == "" {
		return 0
	}
	d, err := time.ParseDuration(p.QueryTimeout)
	if err != nil {
		log.Warnf("Invalid pool.queryTimeout %q: %s (statement timeout disabled)", p.QueryTimeout, err.Error())
		return 0
	}
	return d
}
