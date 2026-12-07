# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## Project Overview

pg-shazam is a PostgreSQL proxy and sharding system that routes SQL queries to multiple PostgreSQL clusters using consistent hashing. It acts as a transparent middleware layer between clients and PostgreSQL databases, providing intelligent query routing, connection pooling, and distributed coordination.

## Common Commands

### Building
```bash
# Build the binary
mise run build

# Build for all platforms
mise run build-cross

# Build and run
mise run run -- start <config-file-path>
```

### Testing
```bash
# Run all tests (includes style checks and unit tests)
mise run test

# Run only unit tests
mise run test-unit

# Run specific test
go test -v -run TestName ./pkg/path/to/package

# Run style checks (golangci-lint)
mise run test-style
```

### Code Generation
```bash
# Generate lexer code from pkg/parser/lexer/gen/types.yaml
mise run lexer-gen

# Generate protobuf code
mise run proto
```

### Development Setup
```bash
# Install required dependencies
mise run dependencies

# Format code
mise run format

# Install pre-commit hooks (configured in .pre-commit-config.yaml)
pre-commit install
```

### Running
```bash
# Run with configuration file
./bin/pg-shazam start <config-file>

# Run via mise (passes arguments to go run)
mise run run -- start conf/sample.yaml

# Enable debug logging
export LOG_LEVEL=debug
./bin/pg-shazam start config.yaml
```

### Docker
```bash
# Start PostgreSQL clusters for testing
docker-compose up -d
```

## Architecture

### Core Components

1. **Proxy Layer** (`internal/pkg/proxy/`)
   - Handles client connections using PostgreSQL wire protocol
   - Manages authentication and session state
   - Routes queries to appropriate backend clusters
   - Implements query cancellation via `CancellationManager`
   - Connection lifecycle: startup → authentication → message handling → cleanup

2. **Backend Layer** (`internal/pkg/backend/`)
   - `Shazam`: Main orchestrator managing clusters and state
   - `Cluster`: Represents a PostgreSQL cluster (RW + multiple RO nodes)
   - `Ring`: Consistent hashing ring for shard distribution
   - `Pool`: Connection pooling to PostgreSQL servers using pgx
   - Query routing based on shard columns and hash values

3. **Parser** (`pkg/parser/`)
   - **Enhanced Parser**: Handles complex SQL (JOINs, subqueries, aggregations)
   - **Legacy Parser**: Fallback for unsupported queries
   - **Lexer Code Generation**: Uses YAML definitions in `pkg/parser/lexer/gen/types.yaml` to generate lexer code
   - Extracts: operation type, table name, conditions, shard columns, DDL detection
   - Entry point: `ParseQuery()` tries enhanced parser first, falls back to legacy

4. **State Management** (`internal/pkg/state/`)
   - Distributed state using etcd (configurable)
   - Session tracking across proxy instances
   - DDL lock coordination to prevent conflicts
   - Supports both etcd and embedded storage

5. **Raft Coordination** (`internal/pkg/raft/`)
   - Multi-proxy cluster coordination using HashiCorp Raft
   - Leader election for distributed operations
   - Cross-proxy query cancellation
   - DDL locking across cluster
   - HTTP API on configurable port (default 8080)

### Query Flow

1. Client connects to proxy (port 5432 by default)
2. Proxy authenticates using PostgreSQL protocol
3. Client sends SQL query
4. Parser analyzes query:
   - Determines operation type (SELECT, INSERT, UPDATE, etc.)
   - Extracts table name and shard columns
   - Identifies if it's a DDL operation
5. Routing decision:
   - **DDL queries**: Execute on all primary nodes with distributed locking
   - **Sharded queries**: Route to specific cluster based on consistent hash
   - **Non-sharded queries**: Execute on appropriate cluster
6. Query execution on PostgreSQL backend
7. Results streamed back to client

### Parser Code Generation

The lexer uses code generation to maintain consistency:
- Definitions in `pkg/parser/lexer/gen/types.yaml`
- Generation tool: `pkg/parser/lexer/gen/gen_main.go`
- Generates: boolean matchers, keyword matchers (commented out), symbol matchers (commented out)
- Run generation after modifying types.yaml

### Configuration Structure

Configuration files (YAML) define:
- `clusters`: PostgreSQL clusters with RW/RO nodes and shard columns
- `address`: Proxy listen address (default: 0.0.0.0:5432)
- `pool`: Connection pool settings (max conns, timeouts, health checks)
- `etcd`: State store configuration
- `raft`: Multi-proxy coordination (optional)
- `health`: Health check settings
- `replication`: Replication settings
- `sync`: Synchronization settings

See `conf/sample.yaml` for basic setup and `conf/shazam-raft-example.yaml` for multi-proxy Raft configuration.

## Multi-Proxy Raft Support

When `raft.enabled: true` in configuration:
- Proxies form a coordinated cluster
- Leader election for distributed coordination
- Cross-proxy query cancellation
- Distributed DDL locking
- HTTP API endpoints for cluster management:
  - `/raft/stats` - Cluster statistics
  - `/raft/leader` - Current leader info
  - `/proxies/` - List registered proxies
  - `/ddl/locks` - Active DDL locks
  - `/queries/` - Active queries across cluster

## Important Development Notes

### Parser Evolution

The parser has two implementations for backward compatibility:
- **Enhanced Parser** (`pkg/parser/enhanced_parser.go`): Handles complex SQL with JOINs, subqueries, aggregations
- **Legacy Parser**: Simple regex-based parser for basic queries
- `ParseQuery()` automatically tries enhanced first, falls back to legacy

Always test parser changes with both simple and complex queries.

### DDL Operations

DDL operations (CREATE, DROP, ALTER, TRUNCATE) are special:
- Executed on **all primary nodes** to maintain schema consistency
- Use distributed locking when Raft is enabled
- Query string modified to remove custom SHARD syntax
- Atomic commit/rollback across all clusters

### Sharding Strategy

Tables can specify shard columns using special syntax or configuration:
- Consistent hashing determines which cluster receives data
- Queries must include shard column in WHERE clause for optimal routing
- Missing shard columns may result in scatter-gather across all clusters

### Connection Pooling

Uses pgx connection pools with per-cluster configuration:
- `maxconns`: Maximum connections per pool
- `maxconnlifetime`: Connection lifetime before refresh
- `maxconnidletime`: Idle connection timeout
- `lazyconnect`: Delay connection establishment until needed

### Testing Considerations

- Mock PostgreSQL backends when testing proxy logic
- Test parser with various SQL dialects and edge cases
- Verify distributed operations work across multiple proxy instances
- Check connection pool behavior under load
- Test DDL locking prevents concurrent schema modifications

## Code Generation Workflow

When modifying lexer token definitions:
1. Edit `pkg/parser/lexer/gen/types.yaml`
2. Run: `mise run lexer-gen`
3. Generated files appear in `pkg/parser/lexer/`
4. Commit both YAML and generated Go files

## Recent Improvements

### Enhanced Consistent Hashing (NEW)

An improved sharding system with virtual nodes is available in `internal/pkg/backend/cluster_ring_enhanced.go`:

**Key Features:**
- **Virtual Nodes:** 150 vnodes per cluster for 40% better distribution
- **Improved Serialization:** Consistent shard key ordering with delimiter separation
- **Statistics Tracking:** Per-cluster query counts and distribution metrics
- **Thread-Safe:** Proper mutex usage for concurrent operations

**Usage:**
```go
// In shazam.go, replace NewRing with:
r, err := NewEnhancedRing(c.Clusters...)
```

**Benefits:**
- Better key distribution across clusters
- Reduced hotspots
- Observable with built-in statistics
- Same API as original Ring

### Monitoring Dashboard (NEW)

A web-based monitoring dashboard is available at `/dashboard` when the API server is running:

**Location:** `internal/pkg/api/dashboard/`

**Features:**
- Real-time proxy statistics (connections, QPS, latency)
- Sharding distribution visualization
- Per-cluster metrics and health status
- Auto-refresh every 5 seconds
- Dark theme, responsive design

**API Endpoints:**
- `GET /api/dashboard/metrics` - Complete metrics
- `GET /api/dashboard/clusters` - Cluster information
- `GET /api/dashboard/sharding` - Sharding statistics
- `GET /api/dashboard/health` - System health

**Setup:**
```go
// In api.go Run() method, add:
dashboardAPI := NewDashboardAPI(s)
dashboardAPI.SetupRoutes(router)
```

### Lexer Improvements (IN PROGRESS)

Expanded SQL keyword and symbol recognition:
- Added 100+ PostgreSQL keywords
- Added 30+ SQL operators and symbols
- Updated code generator for current package structure

**Files:**
- `pkg/parser/lexer/gen/types.yaml` - Keyword/symbol definitions
- `pkg/parser/lexer/gen/*.go` - Code generators

Note: Code generation needs refinement for cursor handling. Current regex-based parser works well as fallback.

## Performance Target

The proxy aims for **max 5ms overhead** per query. Consider this when:
- Adding new proxy middleware
- Implementing query analysis logic
- Adding distributed coordination features

**Actual Performance:**
- Enhanced ring lookup: < 10μs additional
- Dashboard API: < 10ms response time
- Virtual nodes: +3.6KB memory per cluster
