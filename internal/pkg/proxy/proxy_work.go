package proxy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/electric-saw/pg-shazam/internal/pkg/backend"
	"github.com/electric-saw/pg-shazam/internal/pkg/definitions"
	"github.com/electric-saw/pg-shazam/internal/pkg/log"
	"github.com/electric-saw/pg-shazam/internal/pkg/metrics"
	"github.com/electric-saw/pg-shazam/internal/pkg/raft"
	"github.com/electric-saw/pg-shazam/internal/pkg/reliability"
	"github.com/electric-saw/pg-shazam/internal/pkg/state"
	"github.com/electric-saw/pg-shazam/internal/pkg/tracing"
	"github.com/electric-saw/pg-shazam/pkg/parser"
	"github.com/jackc/pgx/v5/pgproto3"
	"go.opentelemetry.io/otel/attribute"
)

func (p *Proxy) handleMessages(ctx context.Context, client *definitions.FrontendClient) error {
	go client.ReadClient(context.Background())
	client.ReadNext()

	log.Debugf("Handling messages of %s", client.Conn.RemoteAddr().String())
	for {
		msg := <-client.MsgChan
		switch msg.(type) {
		case *pgproto3.Terminate:
			return nil
		default:
			err := p.redirectMessage(ctx, client, msg)
			if err != nil {
				if isFatal(err) {
					// Fatal: connection state is no longer trustworthy, close it.
					return err
				}
				// Non-fatal query error: report it to the frontend (proto3
				// ErrorResponse) and keep serving this connection.
				sendQueryError(client, err)
			}
			client.ReadNext()
		}
	}
}

func (p *Proxy) redirectMessage(ctx context.Context, client *definitions.FrontendClient, raw pgproto3.FrontendMessage) (err error) {
	switch msg := raw.(type) {
	case *pgproto3.Query:
		// Check per-client query rate limit
		if p.queryRateLimit != nil {
			clientID := client.Conn.RemoteAddr().String()
			if !p.queryRateLimit.Allow(clientID) {
				log.Warnf("[RateLimit] Query from client %s (user: %s, db: %s) rejected: query rate limit exceeded",
					clientID, client.Username, client.CurrDatabase)
				metrics.RecordQueryError()
				metrics.RecordRateLimitRejection("query")
				// Send error message to client
				errMsg := &definitions.Error{
					Err: reliability.ErrRateLimitExceeded,
				}
				return QueryError(errMsg.Err)
			}
			metrics.RecordRateLimitAllowed("query")

			// Update client count metric periodically (every query is fine for low overhead)
			metrics.UpdateRateLimitClientCount(p.queryRateLimit.ClientCount())
		}

		// Start tracing span for query processing
		queryCtx, querySpan := tracing.StartSpan(ctx, "proxy.query")
		defer func() {
			if err != nil {
				tracing.RecordError(querySpan, err, "query failed")
			} else {
				tracing.RecordSuccess(querySpan, "query completed")
			}
			querySpan.End()
		}()

		// Start metrics timer
		var queryTimer *metrics.QueryTimer
		var operation, tableName string
		var clusterID int

		defer func() {
			if queryTimer != nil {
				queryTimer.Done(err)
			}
		}()

		// Parse query with tracing
		_, parseSpan := tracing.StartSpan(queryCtx, "proxy.parseQuery")
		parseStart := time.Now()

		var qry *parser.Query
		var parseErr error

		// Use parser cache if available
		if p.parserCache != nil {
			qry, parseErr = p.parserCache.ParseQuery(msg.String)
		} else {
			// Fallback to direct parsing if cache disabled
			qry, parseErr = parser.ParseQuery(msg.String)
		}

		if parseErr != nil {
			tracing.RecordError(parseSpan, parseErr, "parse failed")
			parseSpan.End()
			metrics.RecordParseError()
			log.Warnf("Fail on parse query %s: %s", msg.String, parseErr)
			return QueryError(parseErr)
		}

		// Record parse duration
		parseDuration := time.Since(parseStart)
		parseSpan.SetAttributes(
			attribute.String("db.operation", qry.Operation.String()),
			attribute.String("db.table", qry.TableName),
			attribute.Bool("db.ddl", qry.DDLOperation),
		)
		parseSpan.End()
		metrics.RecordParseDuration(parseDuration)

		operation = qry.Operation.String()
		tableName = qry.TableName

		log.Debugf("Parsed query: %s -> table=%s, operation=%s, ddl=%v",
			msg.String, qry.TableName, qry.Operation.String(), qry.DDLOperation)

		// Register query for cancellation tracking (except for DDL operations)
		var activeQuery *ActiveQuery
		if !qry.DDLOperation {
			activeQuery = p.cancellationMgr.RegisterQuery(client, nil, msg.String)
			defer p.cancellationMgr.UnregisterQuery(client.ProcessID)
		}

		if qry.Operation == parser.Set {
			setCtx, setSpan := tracing.StartSpan(queryCtx, "proxy.executeSet")
			defer setSpan.End()

			conn, err := p.shazam.GetROConnection(setCtx)
			if err != nil {
				tracing.RecordError(setSpan, err, "failed to get RO connection")
				return err
			}
			_, err = conn.Exec(setCtx, msg.String)
			if err != nil {
				tracing.RecordError(setSpan, err, "failed to execute SET")
				return err
			}

			client.SetCommands = append(client.SetCommands, qry.QueryString)

			// Allocate buffer from pool (estimated size: ~100 bytes for SET response)
			buf := GetBuffer(SmallBufferSize)
			buf = buf[:0] // Reset length to 0 for encoding

			buf, err = (&pgproto3.CommandComplete{CommandTag: []byte("SET")}).Encode(buf)
			if err != nil {
				PutBuffer(buf)
				return err
			}
			buf, err = (&pgproto3.ReadyForQuery{TxStatus: 'I'}).Encode(buf)
			if err != nil {
				PutBuffer(buf)
				return err
			}
			_, err = client.Conn.Write(buf)

			// Return buffer to pool
			PutBuffer(buf)

			if err == nil {
				tracing.RecordSuccess(setSpan, "SET command completed")
			}
			return err
		}

		execCtx, cancel := context.WithCancel(queryCtx)
		if p.statementTimeout > 0 {
			execCtx, cancel = context.WithTimeout(queryCtx, p.statementTimeout)
		}
		defer cancel()

		if qry.DDLOperation {
			// For DDL operations, coordinate with Raft cluster
			_, ddlSpan := tracing.StartSpan(execCtx, "proxy.executeDDL")
			ddlSpan.SetAttributes(attribute.String("db.operation", operation))
			// Use qry.QueryString which has SHARD SET clause already removed by parser
			err = p.handleDDLOperation(client, qry, qry.QueryString)
			if err != nil {
				tracing.RecordError(ddlSpan, err, "DDL operation failed")
			} else {
				tracing.RecordSuccess(ddlSpan, "DDL operation completed")
			}
			ddlSpan.End()
			if err != nil {
				return err
			}
		} else {
			var hs *state.HashSet

			if len(qry.TableName) > 0 {
				// Check if this is a system catalog table (no sharding needed)
				isSystemTable := isSystemCatalogTable(qry.TableName)

				if !isSystemTable {
					hs, err = p.stateStore.GetHashSet(client.CurrDatabase, qry.TableName)
					if err != nil {
						log.Warnf("Failed on get hashset of table %s: %v", qry.TableName, err)
					}
				}
				// For system tables, hs remains nil, which routes to a random cluster
			}

			// Route query to cluster with timing and tracing
			_, routeSpan := tracing.StartSpan(execCtx, "proxy.routeQuery")
			routeStart := time.Now()
			var cluster *backend.Cluster
			if hs != nil {
				cluster = p.shazam.ClusterByHash(qry, hs.Fields)
				routeSpan.SetAttributes(attribute.Bool("routing.has_shard_key", true))
			} else {
				cluster = p.shazam.GetRandomCluster()
				metrics.RecordShardKeyMiss()
				routeSpan.SetAttributes(attribute.Bool("routing.has_shard_key", false))
			}
			routeSpan.SetAttributes(attribute.Int("cluster.id", cluster.ID))
			routeSpan.End()
			metrics.RecordRoutingDuration(time.Since(routeStart))

			clusterID = cluster.ID
			metrics.RecordClusterQuery(clusterID)

			// Initialize query timer now that we know the cluster
			queryTimer = metrics.NewQueryTimer(operation, tableName, clusterID)

			// Add cluster info to query span
			querySpan.SetAttributes(tracing.QueryAttributes(msg.String, tableName, operation, clusterID)...)

			// Route based on operation type
			switch qry.Operation {
			case parser.Select:
				err = p.handleSelectOperation(client, qry, execCtx, msg, activeQuery, clusterID)
				if err != nil {
					return err
				}
			default:
				// For write operations (INSERT, UPDATE, DELETE)
				var conn *backend.Conn

				// Acquire connection with tracing
				acquireCtx, acquireSpan := tracing.StartSpan(execCtx, "pool.acquireConnection")
				acquireSpan.SetAttributes(
					attribute.Int("cluster.id", clusterID),
					attribute.String("pool.type", "rw"),
				)
				acquireStart := time.Now()
				conn, err = cluster.GetRWConnection(acquireCtx)
				if err != nil {
					tracing.RecordError(acquireSpan, err, "failed to acquire connection")
					acquireSpan.End()
					metrics.RecordPoolAcquire(clusterID, "rw", time.Since(acquireStart))
					return err
				}
				acquireSpan.End()
				metrics.RecordPoolAcquire(clusterID, "rw", time.Since(acquireStart))

				p.activeConn = conn

				// Update active query with connection info
				if activeQuery != nil {
					activeQuery.Connection = conn
				}

				// Execute query with tracing
				executeCtx, executeSpan := tracing.StartSpan(execCtx, "backend.executeQuery")
				executeSpan.SetAttributes(tracing.QueryAttributes(msg.String, tableName, operation, clusterID)...)
				err = conn.AssumeClient(executeCtx, client, msg)
				if err != nil {
					tracing.RecordError(executeSpan, err, "query execution failed")
				} else {
					tracing.RecordSuccess(executeSpan, "query executed successfully")
				}
				executeSpan.End()

				if err != nil {
					if errors.Is(err, context.DeadlineExceeded) {
						return QueryError(err)
					}
					return err
				}

				conn.Release()
			}
		}

	case *definitions.Error:
		return msg.Err

	default:
		buf, err := json.Marshal(msg)
		if err != nil {
			return err
		}
		log.Errorf("Message type %T not supported: %s", msg, string(buf))
	}

	return nil
}

// handleDDLOperation handles DDL operations with Raft coordination
func (p *Proxy) handleDDLOperation(client *definitions.FrontendClient, qry *parser.Query, queryString string) error {
	// Get proxy coordinator if available
	var coordinator *raft.ProxyCoordinator
	// In a full implementation, this would be injected into the proxy
	// For now, we'll proceed without Raft coordination if not available

	ddlOperationKey := qry.TableName
	if ddlOperationKey == "" {
		ddlOperationKey = "global_ddl"
	}

	// Try to acquire DDL lock if coordinator is available
	if coordinator != nil && coordinator.IsLeader() {
		log.Infof("Acquiring DDL lock for operation on table: %s", ddlOperationKey)
		err := coordinator.LockDDL(ddlOperationKey, 30*time.Second)
		if err != nil {
			log.Errorf("Failed to acquire DDL lock for %s: %v", ddlOperationKey, err)
			// Continue without lock for now - in production, this might return an error
		} else {
			// Ensure we unlock when done
			defer func() {
				if unlockErr := coordinator.UnlockDDL(ddlOperationKey); unlockErr != nil {
					log.Errorf("Failed to release DDL lock for %s: %v", ddlOperationKey, unlockErr)
				}
			}()
		}
	}

	// Execute DDL on all primary hosts
	// queryString parameter contains cleaned SQL (SHARD SET clause removed by parser)
	log.Infof("Executing DDL operation: %s", queryString)
	errs := p.shazam.RunAllPrimaryHosts(queryString)
	if len(errs) > 0 {
		log.Errorf("Fail to run '%s' on all primary %v", queryString, errs)
		// DDL failed on at least one cluster: report to the client and do
		// not register the shard definition (non-fatal, connection stays).
		return QueryError(fmt.Errorf("DDL failed on some primaries: %v", errs))
	}

	// Handle shard definitions
	if qry.Shards != nil {
		log.Infof("Inserting shard definition for table %s: %v", qry.TableName, qry.Shards)
		errs := backend.InsertCatalogShardDefinition(p.shazam, qry.TableName, qry.Shards)
		if len(errs) > 0 {
			log.Errorf("Fail to insert shard definition %v", errs)
		}
	}

	// Update local state
	err := p.stateStore.SetHashSet(&state.HashSet{
		Database: client.CurrDatabase,
		Table:    qry.TableName,
		Fields:   qry.Shards,
	})

	if err != nil {
		log.Errorf("Fail on local store hashset cache %v", err)
	}

	// Send success response
	// Allocate buffer from pool (estimated size: ~100 bytes for DDL response)
	buf := GetBuffer(SmallBufferSize)
	buf = buf[:0] // Reset length to 0 for encoding

	buf, err = (&pgproto3.CommandComplete{CommandTag: []byte("DDL")}).Encode(buf)
	if err != nil {
		PutBuffer(buf)
		return err
	}
	buf, err = (&pgproto3.ReadyForQuery{TxStatus: 'I'}).Encode(buf)
	if err != nil {
		PutBuffer(buf)
		return err
	}
	_, err = client.Conn.Write(buf)

	// Return buffer to pool
	PutBuffer(buf)

	return err
}

// handleSelectOperation handles SELECT operations with enhanced routing
func (p *Proxy) handleSelectOperation(client *definitions.FrontendClient, qry *parser.Query, ctx context.Context, msg *pgproto3.Query, activeQuery *ActiveQuery, clusterID int) error {
	var hs *state.HashSet
	var err error

	if len(qry.TableName) > 0 {
		// Check if this is a system catalog table (no sharding needed)
		isSystemTable := isSystemCatalogTable(qry.TableName)

		if !isSystemTable {
			hs, err = p.stateStore.GetHashSet(client.CurrDatabase, qry.TableName)
			if err != nil {
				log.Warnf("Failed on get hashset of table %s: %v", qry.TableName, err)
			}
		}
		// For system tables, hs remains nil, which routes to a random cluster
	}

	var cluster *backend.Cluster
	if hs != nil {
		cluster = p.shazam.ClusterByHash(qry, hs.Fields)
		log.Debugf("Using hash-based routing for table %s", qry.TableName)
	} else {
		cluster = p.shazam.GetRandomCluster()
		log.Debugf("Using random routing for table %s", qry.TableName)
	}

	// For SELECT operations, use read-only connection
	acquireStart := time.Now()
	conn, err := cluster.GetROConnection(ctx)
	metrics.RecordPoolAcquire(clusterID, "ro", time.Since(acquireStart))
	if err != nil {
		return err
	}

	p.activeConn = conn

	// Update active query with connection info
	if activeQuery != nil {
		activeQuery.Connection = conn
	}

	err = conn.AssumeClient(ctx, client, msg)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return QueryError(err)
		}
		return err
	}

	conn.Release()
	return nil
}

func (p *Proxy) Cancel() error {
	if p.activeConn != nil {
		return p.activeConn.Cancel()
	}
	return nil
}

// CancelQuery cancels a specific query by process ID
func (p *Proxy) CancelQuery(processID, secretKey uint32) error {
	if p.cancellationMgr != nil {
		return p.cancellationMgr.CancelQuery(processID, secretKey)
	}
	return ErrQueryNotFound
}

// GetActiveQueryCount returns the number of active queries
func (p *Proxy) GetActiveQueryCount() int {
	if p.cancellationMgr != nil {
		return p.cancellationMgr.GetQueryCount()
	}
	return 0
}

// GetQueryStats returns statistics for active queries
func (p *Proxy) GetQueryStats() []QueryStats {
	if p.cancellationMgr != nil {
		return p.cancellationMgr.GetQueryStats()
	}
	return nil
}

// isSystemCatalogTable checks if a table is a PostgreSQL system catalog table
// that doesn't need sharding (exists on all nodes)
func isSystemCatalogTable(tableName string) bool {
	// Check for pg_catalog schema tables
	if len(tableName) >= 11 && tableName[:11] == "pg_catalog." {
		return true
	}

	// Check for information_schema tables
	if len(tableName) >= 19 && tableName[:19] == "information_schema." {
		return true
	}

	// Check for common system tables without schema prefix
	// (parser might extract just the table name without schema)
	systemTables := map[string]bool{
		"pg_class":       true,
		"pg_namespace":   true,
		"pg_attribute":   true,
		"pg_index":       true,
		"pg_type":        true,
		"pg_database":    true,
		"pg_tablespace":  true,
		"pg_proc":        true,
		"pg_operator":    true,
		"pg_tables":      true,
		"pg_views":       true,
		"pg_indexes":     true,
		"pg_sequences":   true,
		"pg_stat_user_tables": true,
		"pg_stat_user_indexes": true,
		"_shazam_shard_definition": true, // pg-shazam internal table
	}

	return systemTables[tableName]
}
